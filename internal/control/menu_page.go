package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"omb/internal/agent"
	"omb/internal/autoinstall"
	"omb/internal/boot"
)

type menuDraftRow struct {
	Item              MenuDraftItem
	Title             string
	Folder            string // the folder the item shows in
	Kind              string
	Available         bool
	Error             string
	Maintenance       bool
	MaintenanceReason string
}

func (row menuDraftRow) Key() string { return menuDraftItemKey(row.Item) }

var menuScreenLabel = regexp.MustCompile(`^(menu_root|folder_[0-9]+)$`)

func (s *Server) menuPage(w http.ResponseWriter, r *http.Request) {
	data := pageData{Info: requestInfo(r), Message: r.URL.Query().Get("message"), Error: pageError(r)}
	versions, err := s.Store.MenuVersions(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать версии меню", 500)
		return
	}
	data.VersionsCount = len(versions)
	for _, version := range versions {
		if version.Active {
			data.ActiveVersion = version.ID
			break
		}
	}
	data.CanClearMenuHistory, data.MenuClearConfirmSHA = menuClearMeta(versions)
	profiles, answers, configs, err := s.menuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	sources, err := s.installationMenuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	draft, active, err := s.currentDraftFromVersions(r.Context(), versions)
	if err != nil {
		http.Error(w, "Не удалось прочитать черновик меню", 500)
		return
	}
	data.Draft = draft
	data.DraftRows = menuDraftRows(draft, profiles, answers, configs, sources)
	data.MenuFolders = collectMenuFolders(sources.Installations, data.DraftRows)
	installs := installationRows(profiles, answers, configs, draft, active, sources)
	s.applyMenuStorageStatus(r.Context(), data.DraftRows, installs)
	data.Changes = diffMenuDraft(active, draft)
	// The draft bar on this page follows the same read as the page itself.
	data.Info.Draft = summarizeChanges(data.Changes)
	data.Info.Draft.Active = data.ActiveVersion
	key, screen, folderQuery := r.URL.Query().Get("item"), r.URL.Query().Get("screen"), strings.TrimSpace(r.URL.Query().Get("folder"))
	if !menuItemKey.MatchString(key) && key != "diagnostics" && key != "local" && key != "autoboot" {
		key = ""
	}
	if !menuScreenLabel.MatchString(screen) {
		screen = ""
	}
	data.Preview = buildMenuPreview(draft, data.Changes, data.DraftRows, installs, profiles, answers, configs, key, screen, folderQuery, sources)
	data.Preview.Version = formatPreviewMenuVersion(data.ActiveVersion, len(data.Changes) > 0)
	render(w, "menu", data)
}

func (s *Server) applyMenuStorageStatus(ctx context.Context, rows []menuDraftRow, installs []installationRow) {
	byID := map[int64]installationRow{}
	needsCatalog := false
	for _, inst := range installs {
		if inst.ID > 0 {
			byID[inst.ID] = inst
			if (isISOBootKind(inst.Kind) || inst.Kind == BootProfileUbuntuISO) && inst.StorageID > 0 {
				needsCatalog = true
			}
		}
	}
	maintLookup := s.loadMaintenanceLookup(ctx)
	if len(maintLookup.locks) > 0 {
		for i := range rows {
			if rows[i].Item.InstallationID <= 0 {
				continue
			}
			inst, ok := byID[rows[i].Item.InstallationID]
			if !ok || inst.StorageID <= 0 {
				continue
			}
			if lock, _, locked := maintLookup.ImageLock(inst.StorageID, inst.SourcePath); locked {
				rows[i].Maintenance = true
				rows[i].MaintenanceReason = lock.Reason
			}
		}
	}
	if s.Images == nil || !needsCatalog {
		return
	}
	catalog, err := s.Images.Catalog(ctx)
	if err != nil {
		return
	}
	storageStates := map[int64]string{}
	for _, storage := range catalog.Storages {
		storageStates[storage.ID] = storage.State
	}
	for i := range rows {
		if !rows[i].Available || rows[i].Item.InstallationID <= 0 {
			continue
		}
		inst, ok := byID[rows[i].Item.InstallationID]
		if !ok || !(isISOBootKind(inst.Kind) || inst.Kind == BootProfileUbuntuISO) || inst.StorageID <= 0 {
			continue
		}
		switch state, found := storageStates[inst.StorageID]; {
		case !found:
			rows[i].Available, rows[i].Error = false, "Хранилище ISO не найдено"
		case state == "unavailable":
			rows[i].Available, rows[i].Error = false, "Хранилище ISO недоступно"
		case state == "scanning":
			rows[i].Available, rows[i].Error = false, "Проверяется хранилище ISO"
		case state == "unknown":
			rows[i].Available, rows[i].Error = false, "Хранилище ISO не проверено"
		}
	}
}

func (s *Server) menuVersions(w http.ResponseWriter, r *http.Request) {
	versions, err := s.Store.MenuVersions(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать версии меню", 500)
		return
	}
	profiles, answers, configs, err := s.menuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	sources, err := s.installationMenuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	data := pageData{Info: requestInfo(r)}
	for _, version := range versions {
		row := menuVersionRow{MenuVersion: version, Restorable: menuVersionRestorable(version, sources, profiles, answers, configs)}
		if legacyUbuntuMenuWithoutSource(version, sources) {
			row.UnrestorableReason = "Источник Ubuntu не подтверждён"
		}
		data.Versions = append(data.Versions, row)
		if version.Active {
			data.ActiveVersion = version.ID
		}
	}
	data.CanClearMenuHistory, data.MenuClearConfirmSHA = menuClearMeta(versions)
	render(w, "menu_versions_table", data)
}

func menuClearMeta(versions []MenuVersion) (bool, string) {
	canClear := len(versions) > 1 || (len(versions) == 1 && versions[0].ID != 1)
	var targetSHA string
	for _, v := range versions {
		if v.Active {
			targetSHA = v.SHA256
			break
		}
	}
	if targetSHA == "" && len(versions) > 0 {
		targetSHA = versions[0].SHA256
	}
	return canClear, secureBootConfirmPrefix(targetSHA)
}

type menuHistoryClearStore interface {
	ClearMenuHistory(ctx context.Context, restampedScript, restampedSHA256 string) (MenuVersion, int64, error)
}

func (s *Server) menuVersionsClear(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	clearer, ok := s.Store.(menuHistoryClearStore)
	if !ok {
		http.Error(w, "Очистка истории версий меню недоступна", http.StatusServiceUnavailable)
		return
	}
	if !s.lockIdleMenuDraft() {
		http.Error(w, errMenuPublishing.Error(), http.StatusConflict)
		return
	}
	defer s.draftMu.Unlock()

	s.menuMu.Lock()
	defer s.menuMu.Unlock()

	ctx := r.Context()
	versions, err := s.Store.MenuVersions(ctx)
	if err != nil {
		http.Error(w, "Не удалось прочитать версии меню", http.StatusServiceUnavailable)
		return
	}
	canClear, targetSHA := menuClearMeta(versions)
	if !canClear {
		http.Error(w, "История версий меню уже очищена", http.StatusBadRequest)
		return
	}
	if status, msg := s.verifyAdminDangerConfirm(r, info, "menu.history.clear", targetSHA, "Неверный отпечаток активного меню для подтверждения"); status != 0 {
		http.Error(w, msg, status)
		return
	}

	var active MenuVersion
	for _, v := range versions {
		if v.Active {
			active = v
			break
		}
	}

	var (
		restampedScript string
		restampedSHA    string
		previous        []byte
		bootRepublished bool
	)
	if active.ID > 0 {
		restampedScript = stampMenuVersion(active.Script, 1)
		sum := sha256.Sum256([]byte(restampedScript))
		restampedSHA = hex.EncodeToString(sum[:])
		if restampedScript != active.Script {
			if s.Boot == nil {
				http.Error(w, "Boot недоступен", http.StatusServiceUnavailable)
				return
			}
			previous, err = s.Boot.CurrentMenu(ctx)
			if err != nil {
				http.Error(w, "Не удалось получить текущее меню", http.StatusServiceUnavailable)
				return
			}
			hash, pubErr := s.Boot.Publish(ctx, []byte(restampedScript))
			if pubErr != nil {
				checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				state, checkErr := s.Boot.Status(checkCtx)
				cancel()
				if checkErr != nil || state.SHA256 != restampedSHA {
					_ = s.Store.Audit(ctx, info.User.ID, "menu.history.clear", "error", "boot publish")
					http.Error(w, "Не удалось обновить активное меню на Boot", http.StatusServiceUnavailable)
					return
				}
				hash = state.SHA256
			}
			if hash != restampedSHA {
				http.Error(w, "Контрольная сумма Boot не совпала", http.StatusBadGateway)
				return
			}
			bootRepublished = true
		}
	}

	_, deletedCount, err := clearer.ClearMenuHistory(ctx, restampedScript, restampedSHA)
	if err != nil {
		if bootRepublished {
			rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = s.restoreMenuScript(rollbackCtx, previous)
			cancel()
		}
		_ = s.Store.Audit(ctx, info.User.ID, "menu.history.clear", "error", "database write")
		http.Error(w, "Не удалось очистить историю версий меню", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(ctx, info.User.ID, "menu.history.clear", "ok", fmt.Sprintf("deleted=%d", deletedCount))
	http.Redirect(w, r, "/menu?message="+url.QueryEscape("История версий меню очищена; счётчик сброшен на #1"), http.StatusSeeOther)
}

func menuDraftRows(draft MenuDraft, profiles []WindowsProfile, answers []WindowsAnswerVariant, configs []DriverConfig, sources InstallationMenuSources) []menuDraftRow {
	var rows []menuDraftRow
	for _, item := range draft.Items {
		row := menuDraftRow{Item: item, Title: item.Title, Kind: "Образ", Available: true, Folder: item.Folder}
		entry, folder, err := resolveDraftItem(item, "", sources, profiles, answers, configs)
		if item.InstallationID > 0 {
			switch {
			case entry.kind == BootProfileUbuntuBuiltin || entry.kind == BootProfileUbuntuISO:
				row.Kind = "Ubuntu"
			case entry.driverConfigID > 0:
				row.Kind = "Образ с драйверами"
			case entry.answerID > 0:
				row.Kind = "Образ и файл ответов"
			}
		}
		if item.Folder == defaultMenuFolder {
			// The item follows its object's folder.
			row.Folder = folder
		}
		if err != nil {
			row.Available, row.Error = false, err.Error()
		} else if row.Title == "" {
			row.Title = entry.title
		}
		if row.Title == "" {
			row.Title = menuDraftItemKey(item)
		}
		rows = append(rows, row)
	}
	return rows
}

// installationMenuSources reads shared identities for rendering and restoration.
func (s *Server) installationMenuSources(ctx context.Context) (InstallationMenuSources, error) {
	items, err := s.Store.Installations(ctx)
	if err != nil {
		return InstallationMenuSources{}, err
	}
	profiles, err := s.Store.BootProfiles(ctx)
	if err != nil {
		return InstallationMenuSources{}, err
	}
	files, err := s.Store.UbuntuAutoinstalls(ctx)
	if err != nil {
		return InstallationMenuSources{}, err
	}
	sources := InstallationMenuSources{Installations: items, BootProfiles: profiles, Autoinstalls: files}
	if wimStore, ok := s.windowsWIMStore(); ok {
		if bootImages, err := wimStore.ListWindowsBootImages(ctx); err == nil {
			sources.BootImages = bootImages
		}
		if installImages, err := wimStore.ListWindowsInstallImages(ctx); err == nil {
			sources.InstallImages = installImages
		}
	}
	if laStore, ok := s.linuxAnswerStore(); ok {
		if answers, err := laStore.ListLinuxAnswers(ctx); err == nil {
			sources.LinuxAnswers = answers
		}
	}
	if lsStore, ok := s.Store.(interface {
		LinuxSources(context.Context) ([]LinuxSourceRecord, error)
	}); ok {
		if lsrcs, err := lsStore.LinuxSources(ctx); err == nil {
			sources.LinuxSources = lsrcs
		}
	}
	return sources, nil
}

// menuSources reads the objects menu items can point to.
func (s *Server) menuSources(ctx context.Context) ([]WindowsProfile, []WindowsAnswerVariant, []DriverConfig, error) {
	profiles, err := s.Store.WindowsProfiles(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("Не удалось прочитать профили Windows ISO")
	}
	answers, err := s.Store.WindowsAnswers(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("Не удалось прочитать скрипты Windows")
	}
	configs, err := s.Store.DriverConfigs(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("Не удалось прочитать конфигурации драйверов")
	}
	return profiles, answers, configs, nil
}

func legacyUbuntuMenuWithoutSource(version MenuVersion, sources InstallationMenuSources) bool {
	if version.ID == 0 || (!strings.Contains(version.Script, "/images/ubuntu-desktop.iso") && !strings.Contains(version.Script, "/assets/ubuntu/vmlinuz") && !strings.Contains(version.Script, "/assets/ubuntu/initrd") && !strings.Contains(version.Script, "/assets/ubuntu/bootx64.efi")) {
		return false
	}
	for _, profile := range sources.BootProfiles {
		if version.LegacyUbuntuSourceID > 0 && profile.Kind == BootProfileUbuntuBuiltin && profile.UbuntuSourceID == version.LegacyUbuntuSourceID && profile.UbuntuState == "ready" && ubuntuSourceDigest.MatchString(profile.UbuntuSHA256) {
			return false
		}
	}
	return true
}

func menuVersionRestorable(version MenuVersion, sources InstallationMenuSources, profiles []WindowsProfile, answers []WindowsAnswerVariant, configs []DriverConfig) bool {
	if version.Items == nil {
		return false
	}
	if legacyUbuntuMenuWithoutSource(version, sources) {
		return false
	}
	_, err := BuildMenuFromDraft(draftFromVersion(version), previewBaseURL, profiles, answers, configs, sources)
	return err == nil
}

// verifyMenuVersion checks immutable references and stages the selected seeds
// before a publication can change the active menu.
func (s *Server) verifyMenuVersion(ctx context.Context, version MenuVersion) error {
	entries, err := s.checkMenuVersion(ctx, version)
	if err != nil {
		return err
	}
	if err := s.stageMenuAutoinstalls(ctx, entries); err != nil {
		return err
	}
	if err := s.stageMenuMemtests(ctx, entries); err != nil {
		return err
	}
	return s.stageMenuLinux(ctx, entries)
}

// checkMenuVersion can be repeated by the worker without staging seeds twice.
func (s *Server) checkMenuVersion(ctx context.Context, version MenuVersion) ([]menuProfile, error) {
	if version.Items == nil {
		return nil, fmt.Errorf("menu version has no structural items")
	}
	sources, err := s.installationMenuSources(ctx)
	if err != nil {
		return nil, err
	}
	if legacyUbuntuMenuWithoutSource(version, sources) {
		return nil, fmt.Errorf("legacy Ubuntu menu source is not verified")
	}
	if err := s.verifyLegacyUbuntuAlias(ctx, version, sources); err != nil {
		return nil, err
	}
	profiles, answers, configs, err := s.menuSources(ctx)
	if err != nil {
		return nil, err
	}
	draft := draftFromVersion(version)
	if _, err := BuildMenuFromDraft(draft, previewBaseURL, profiles, answers, configs, sources); err != nil {
		return nil, err
	}
	entries := make([]menuProfile, 0, len(draft.Items))
	ubuntuChecked := false
	checkedSources := map[string]bool{}
	for _, item := range draft.Items {
		entry, _, err := resolveDraftItem(item, "", sources, profiles, answers, configs)
		if err != nil {
			return nil, err
		}
		if entry.kind == BootProfileUbuntuBuiltin && !ubuntuChecked {
			if err := s.checkUbuntuReadiness(ctx); err != nil {
				return nil, err
			}
			ubuntuChecked = true
		}
		if entry.kind == BootProfileUbuntuISO {
			key := fmt.Sprintf("%d/%s", entry.ubuntuSourceID, entry.ubuntuSourceSHA256)
			if !checkedSources[key] {
				if _, err := s.ubuntuSourceCatalogFor(ctx, entry.ubuntuSourceID, entry.ubuntuSourceSHA256); err != nil {
					return nil, err
				}
				checkedSources[key] = true
			}
		}
		entries = append(entries, entry)
	}
	if err := s.verifyMenuWindowsProfiles(ctx, version.Script, entries...); err != nil {
		return nil, err
	}
	if err := verifyUbuntuSourceReferences(version.Script, entries, version.LegacyUbuntuSourceID); err != nil {
		return nil, err
	}
	if err := verifyMenuAutoinstallReferences(version.Script, entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func verifyUbuntuSourceReferences(script string, entries []menuProfile, legacySourceID int64) error {
	for _, entry := range entries {
		if entry.kind != BootProfileUbuntuISO {
			continue
		}
		label := ":" + entry.id + "\n"
		endLabel := ":" + entry.id + "_failed\n"
		if strings.Count(script, label) != 1 || strings.Count(script, endLabel) != 1 {
			return fmt.Errorf("Ubuntu source snapshot labels are invalid")
		}
		start := strings.Index(script, label) + len(label)
		end := strings.Index(script[start:], endLabel)
		if end < 0 {
			return fmt.Errorf("Ubuntu source snapshot labels are invalid")
		}
		block := script[start : start+end]
		pathPart := fmt.Sprintf("%d/%s", entry.ubuntuSourceID, entry.ubuntuSourceSHA256)
		kernelPath := "/assets/ubuntu/" + pathPart + "/vmlinuz"
		isoPath := "/images/ubuntu/" + pathPart + ".iso"
		assetsPath := "/assets/ubuntu/" + pathPart
		if legacySourceID > 0 && legacySourceID == entry.ubuntuSourceID && strings.Contains(script, "/images/ubuntu-desktop.iso") {
			assetsPath = "/assets/ubuntu"
			kernelPath = assetsPath + "/vmlinuz"
			isoPath = "/images/ubuntu-desktop.iso"
		}
		var base string
		kernels := 0
		var initrds, shims []string
		for _, line := range strings.Split(block, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if fields[0] == "initrd" {
				initrds = append(initrds, line)
				continue
			}
			if fields[0] == "shim" {
				shims = append(shims, line)
				continue
			}
			if fields[0] != "kernel" {
				continue
			}
			kernels++
			if len(fields) < 3 {
				return fmt.Errorf("Ubuntu source snapshot kernel is invalid")
			}
			u, err := url.Parse(fields[1])
			if err != nil || u.Path != kernelPath || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("Ubuntu source snapshot kernel is invalid")
			}
			base, err = validatedBootURL(u.Scheme + "://" + u.Host)
			if err != nil || fields[1] != base+kernelPath {
				return fmt.Errorf("Ubuntu source snapshot kernel is invalid")
			}
			isoCount := 0
			for _, arg := range fields[2:] {
				if strings.HasPrefix(arg, "iso-url=") {
					isoCount++
					if arg != "iso-url="+base+isoPath {
						return fmt.Errorf("Ubuntu source snapshot ISO is invalid")
					}
				}
			}
			if isoCount != 1 {
				return fmt.Errorf("Ubuntu source snapshot ISO is invalid")
			}
		}
		validInitrd := len(initrds) == 1 && (initrds[0] == "initrd "+base+assetsPath+"/initrd || goto "+entry.id+"_failed" || initrds[0] == "initrd "+base+assetsPath+"/initrd")
		if kernels != 1 || !validInitrd || len(shims) != 1 || shims[0] != "shim "+base+assetsPath+"/bootx64.efi || goto "+entry.id+"_failed" {
			return fmt.Errorf("Ubuntu source snapshot assets are invalid")
		}
	}
	return nil
}

// Match saved kernel arguments to the current immutable library references.
// As with Windows component hashes, a changed digest must block restoration
// rather than stage a different seed while publishing the old snapshot URL.
func verifyMenuAutoinstallReferences(script string, entries []menuProfile) error {
	expected := map[string]bool{}
	for _, entry := range entries {
		if entry.autoinstallID > 0 {
			expected[ubuntuAutoinstallSeedPath(entry.id, entry.autoinstallSHA256)] = true
		}
	}
	for line := range strings.SplitSeq(script, "\n") {
		args := strings.Fields(line)
		if len(args) == 0 || args[0] != "kernel" {
			continue
		}
		for _, arg := range args[1:] {
			seed, ok := strings.CutPrefix(arg, "ds=nocloud-net;s=")
			if !ok {
				continue
			}
			canonicalSeed := strings.TrimSuffix(seed, "mac/${netX/mac:hexraw}/")
			u, err := url.Parse(canonicalSeed)
			if err != nil {
				return fmt.Errorf("Ubuntu Autoinstall snapshot references are invalid")
			}
			base, err := validatedBootURL(u.Scheme + "://" + u.Host)
			if err != nil || canonicalSeed != base+u.Path || !expected[u.Path] {
				return fmt.Errorf("Ubuntu Autoinstall snapshot references are invalid or changed")
			}
			delete(expected, u.Path)
		}
	}
	if len(expected) != 0 {
		return fmt.Errorf("Ubuntu Autoinstall snapshot references are missing")
	}
	return nil
}

// stageMenuAutoinstalls fetches bodies only for selected automated entries.
// Repeating this on restoration reuses (or repairs a missing) immutable pair;
// a corrupt existing pair is rejected by Boot rather than overwritten.
func (s *Server) stageMenuAutoinstalls(ctx context.Context, entries []menuProfile) error {
	for _, entry := range entries {
		if entry.autoinstallID == 0 {
			continue
		}
		if s.Boot == nil {
			return fmt.Errorf("Boot unavailable for Ubuntu Autoinstall")
		}
		file, err := s.Store.UbuntuAutoinstall(ctx, entry.autoinstallID)
		if err != nil {
			return fmt.Errorf("Ubuntu Autoinstall file %d is unavailable", entry.autoinstallID)
		}
		if file.ID != entry.autoinstallID || file.State != "validated" || file.SHA256 != entry.autoinstallSHA256 || len(file.UserData) == 0 || len(file.UserData) > boot.MaxAutoinstallUserDataSize || fmt.Sprintf("%x", sha256.Sum256(file.UserData)) != entry.autoinstallSHA256 {
			return fmt.Errorf("Ubuntu Autoinstall file %d is invalid or changed", entry.autoinstallID)
		}
		if file.IsUploaded() {
			clean, _, valErr := autoinstall.ValidateUploadedUserData(file.UserData)
			if valErr != nil || !bytes.Equal(clean, file.UserData) {
				return fmt.Errorf("Ubuntu Autoinstall file %d is invalid or changed", entry.autoinstallID)
			}
		} else {
			rendered, renderErr := autoinstall.Render(file.Values)
			if renderErr != nil || !bytes.Equal(rendered, file.UserData) {
				return fmt.Errorf("Ubuntu Autoinstall file %d is invalid or changed", entry.autoinstallID)
			}
		}
		if err := s.validateUbuntuSourceFor(ctx, file.Values, entry.ubuntuSourceID, entry.ubuntuSourceSHA256); err != nil {
			return err
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(entry.id, "install_"), 10, 64)
		if err != nil || id <= 0 {
			return fmt.Errorf("invalid Ubuntu Autoinstall installation identity")
		}
		meta := fmt.Sprintf("instance-id: omb-installation-%d-%s\n", id, file.SHA256)
		expected := boot.AssetInfo{UserDataSHA256: file.SHA256, MetaDataSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(meta)))}
		staged, err := s.Boot.StageAutoinstall(ctx, id, file.SHA256, file.UserData)
		if err != nil || staged != expected {
			return fmt.Errorf("Ubuntu Autoinstall assets for %s could not be staged", entry.id)
		}
		checked, err := s.Boot.CheckAutoinstall(ctx, id, file.SHA256)
		if err != nil || checked != expected {
			return fmt.Errorf("Ubuntu Autoinstall assets for %s could not be verified", entry.id)
		}
	}
	return nil
}

type memtestSourceReader interface {
	MemtestSourceByBootProfile(context.Context, int64) (MemtestSourceRecord, error)
}

type activeSecureBootCertStore interface {
	ActiveSecureBootCert(context.Context) (SecureBootCert, bool, error)
}

var _ activeSecureBootCertStore = Store{}

func (s *Server) activeSecureBootCertForSign(ctx context.Context) (*SecureBootCert, error) {
	certStore, ok := s.Store.(activeSecureBootCertStore)
	if !ok {
		return nil, nil
	}
	cert, found, err := certStore.ActiveSecureBootCert(ctx)
	if err != nil || !found {
		return nil, err
	}
	return &cert, nil
}

func (s *Server) populateMemtestAssetDigests(ctx context.Context, sources *InstallationMenuSources) error {
	reader, ok := s.Store.(memtestSourceReader)
	if !ok {
		return nil
	}
	var cert *SecureBootCert
	certLoaded := false
	for _, bp := range sources.BootProfiles {
		if bp.Kind != BootProfileMemtestISO || bp.MemtestState != "ready" {
			continue
		}
		if !certLoaded {
			var err error
			cert, err = s.activeSecureBootCertForSign(ctx)
			if err != nil {
				return fmt.Errorf("не удалось прочитать сертификат Secure Boot: %w", err)
			}
			certLoaded = true
		}
		rec, err := reader.MemtestSourceByBootProfile(ctx, bp.ID)
		if err != nil {
			return fmt.Errorf("Memtest86+ source %d is unavailable", bp.MemtestSourceID)
		}
		_, digest, _, err := PrepareMemtestAssetsForPublish(rec.BinaryData, cert, s.Secrets)
		if err != nil {
			return err
		}
		if sources.MemtestAssetDigests == nil {
			sources.MemtestAssetDigests = map[int64]string{}
		}
		sources.MemtestAssetDigests[bp.ID] = digest
	}
	return nil
}

func (s *Server) stageMenuMemtests(ctx context.Context, entries []menuProfile) error {
	staged := map[int64]bool{}
	var cert *SecureBootCert
	certLoaded := false
	reader, canRead := s.Store.(memtestSourceReader)
	for _, entry := range entries {
		if entry.kind != BootProfileMemtestISO || entry.memtestSourceID <= 0 || staged[entry.memtestSourceID] {
			continue
		}
		if s.Boot == nil {
			return fmt.Errorf("Boot unavailable for Memtest86+")
		}
		if !canRead {
			return fmt.Errorf("Memtest86+ store unavailable")
		}
		if !certLoaded {
			var err error
			cert, err = s.activeSecureBootCertForSign(ctx)
			if err != nil {
				return fmt.Errorf("не удалось прочитать сертификат Secure Boot: %w", err)
			}
			certLoaded = true
		}
		// Find boot_profile_id for this memtest source.
		profiles, err := s.Store.BootProfiles(ctx)
		if err != nil {
			return err
		}
		var bootProfileID int64
		for _, p := range profiles {
			if p.Kind == BootProfileMemtestISO && p.MemtestSourceID == entry.memtestSourceID {
				bootProfileID = p.ID
				break
			}
		}
		if bootProfileID <= 0 {
			return fmt.Errorf("Memtest86+ source %d not found", entry.memtestSourceID)
		}
		rec, err := reader.MemtestSourceByBootProfile(ctx, bootProfileID)
		if err != nil {
			return fmt.Errorf("Memtest86+ source %d is unavailable", entry.memtestSourceID)
		}
		efiBytes, digest, _, err := PrepareMemtestAssetsForPublish(rec.BinaryData, cert, s.Secrets)
		if err != nil {
			return err
		}
		if _, err := s.Boot.StageMemtestAsset(ctx, rec.ID, digest, rec.BinaryData, efiBytes); err != nil {
			return fmt.Errorf("Memtest86+ assets for %s could not be staged: %w", entry.id, err)
		}
		staged[entry.memtestSourceID] = true
	}
	return nil
}

const errMenuPublishing = draftError("Дождитесь завершения публикации меню")
const menuWinPEPreparingMessage = "WinPE для «%s» ещё готовится. Дождитесь окончания сборки и повторите публикацию."

// lockIdleMenuDraft serializes acceptance of a menu task with draft mutations.
func (s *Server) lockIdleMenuDraft() bool {
	runner := s.ops().runner
	if runner.LaneBusy("menu") {
		return false
	}
	s.draftMu.Lock()
	if runner.LaneBusy("menu") {
		s.draftMu.Unlock()
		return false
	}
	return true
}

func (s *Server) menuPublish(w http.ResponseWriter, r *http.Request) {
	s.submitMenuPublication(w, r, 0)
}

func (s *Server) menuRollback(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверная версия")
		return
	}
	s.submitMenuPublication(w, r, id)
}

func (s *Server) submitMenuPublication(w http.ResponseWriter, r *http.Request, restoreID int64) {
	actor := requestInfo(r).User
	id, status, err := s.enqueueMenuPublication(r.Context(), actor, restoreID)
	if err != nil {
		writeFormOperationError(w, r, status, err.Error())
		return
	}
	message := "Публикация меню запущена в фоне"
	if restoreID > 0 {
		message = "Откат меню запущен в фоне"
	}
	writeAsyncAccepted(w, r, "/menu", message, id, s.ops())
}

func (s *Server) enqueueMenuPublication(ctx context.Context, actor User, restoreID int64) (string, int, error) {
	if !s.lockIdleMenuDraft() {
		return "", http.StatusConflict, errMenuPublishing
	}
	defer s.draftMu.Unlock()

	var version MenuVersion
	var draft MenuDraft
	kind, action, title, result := "menu_publish", "menu.publish", "Публикация меню", "Меню опубликовано"
	if restoreID > 0 {
		var err error
		version, err = s.Store.MenuByID(ctx, restoreID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", http.StatusNotFound, errors.New("Версия не найдена")
		}
		if err != nil {
			return "", http.StatusServiceUnavailable, errors.New("Не удалось прочитать версию меню")
		}
		if len(version.Script) == 0 || len(version.Script) > 256<<10 {
			return "", http.StatusBadRequest, errors.New("Недопустимый снимок меню")
		}
		draft = draftFromVersion(version)
		kind, action, title, result = "menu_rollback", "menu.rollback", "Откат меню", "Версия меню восстановлена"
	} else {
		var status int
		var err error
		version, draft, status, err = s.menuPublicationFromDraft(ctx)
		if err != nil {
			return "", status, err
		}
	}

	if s.Boot == nil {
		return "", http.StatusServiceUnavailable, errors.New("Boot недоступен")
	}
	if err := ctx.Err(); err != nil {
		return "", http.StatusServiceUnavailable, errors.New("Не удалось поставить задачу меню в очередь")
	}

	id, _, err := s.ops().runner.Enqueue(TaskRequest{
		Lane: "menu", DedupKey: kind, Kind: kind, Category: "menu", Title: title,
		Author: actor.Username, EventLink: "/menu", Permission: "menu",
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			if err := s.runMenuPublication(ctx, actor.ID, version, draft, action, progress); err != nil {
				return TaskResult{}, err
			}
			return TaskResult{Detail: result}, nil
		},
	})
	if err != nil {
		return "", http.StatusServiceUnavailable, errors.New("Не удалось поставить задачу меню в очередь")
	}
	return id, 0, nil
}

func (s *Server) menuPublicationFromDraft(ctx context.Context) (MenuVersion, MenuDraft, int, error) {
	profiles, answers, configs, err := s.menuSources(ctx)
	if err != nil {
		return MenuVersion{}, MenuDraft{}, http.StatusServiceUnavailable, err
	}
	draft, _, err := s.currentDraft(ctx)
	if err != nil {
		return MenuVersion{}, MenuDraft{}, http.StatusServiceUnavailable, errors.New("Не удалось прочитать черновик меню")
	}
	sources, err := s.installationMenuSources(ctx)
	if err != nil {
		return MenuVersion{}, MenuDraft{}, http.StatusServiceUnavailable, err
	}
	if err := s.populateMemtestAssetDigests(ctx, &sources); err != nil {
		return MenuVersion{}, MenuDraft{}, http.StatusInternalServerError, fmt.Errorf("Меню не собрано: %w", err)
	}
	script, err := BuildMenuFromDraft(draft, s.BootBaseURL, profiles, answers, configs, sources)
	if err != nil {
		var preparing menuWinPEPreparing
		if errors.As(err, &preparing) {
			return MenuVersion{}, MenuDraft{}, http.StatusBadRequest, fmt.Errorf(menuWinPEPreparingMessage, preparing.title)
		}
		return MenuVersion{}, MenuDraft{}, http.StatusBadRequest, fmt.Errorf("Меню не собрано: %w", err)
	}
	published := MenuVersion{Title: productMenuTitle, Label: draft.Label, Message: draft.Message, Script: string(script), NoDiagnostics: draft.NoDiagnostics, LocalTimeout: draft.LocalTimeout, NoLocalTimer: draft.NoLocalTimer, DefaultInstallationID: draft.DefaultInstallationID, Look: menuLook, Items: make([]MenuVersionItem, 0, len(draft.Items))}
	for position, item := range draft.Items {
		entry, folder, _ := resolveDraftItem(item, "", sources, profiles, answers, configs)
		if item.Title != "" {
			entry.title = item.Title
		}
		if item.Folder != defaultMenuFolder {
			folder = item.Folder
		}
		published.Items = append(published.Items, MenuVersionItem{InstallationID: item.InstallationID, Position: position, Title: entry.title, Folder: folder, Components: item.Components})
	}
	draft.Items = slices.Clone(draft.Items)
	for i := range draft.Items {
		draft.Items[i].Title = published.Items[i].Title
		draft.Items[i].Folder = published.Items[i].Folder
	}
	return published, draft, 0, nil
}

func (s *Server) runMenuPublication(ctx context.Context, actorID int64, version MenuVersion, draft MenuDraft, action string, progress *TaskProgress) error {
	// Admission under draftMu excludes draft writers until this lane is idle.
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	progress.SetStage("validate", "Проверка версии меню")
	if err := s.verifyMenuVersion(ctx, version); err != nil {
		return fmt.Errorf("Загрузка недоступна: %w", err)
	}
	_, err := s.publishMenuSnapshot(ctx, actorID, version, &draft, action, progress)
	return err
}

// menuDiscard throws away the unpublished draft: the draft becomes the
// active version again. Machines are not affected. The form must confirm.
func (s *Server) menuDiscard(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("confirm") != "yes" {
		http.Error(w, "Подтвердите отмену изменений", http.StatusBadRequest)
		return
	}
	if !s.lockIdleMenuDraft() {
		writeFormOperationError(w, r, http.StatusConflict, errMenuPublishing.Error())
		return
	}
	defer s.draftMu.Unlock()
	_, active, err := s.currentDraft(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать черновик меню", http.StatusServiceUnavailable)
		return
	}
	if err := s.Store.SaveMenuDraft(r.Context(), active); err != nil {
		http.Error(w, "Не удалось сохранить черновик меню", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "menu.draft.discard", "ok", "")
	http.Redirect(w, r, "/menu?message="+strings.ReplaceAll("Изменения черновика отменены", " ", "+"), http.StatusSeeOther)
}

type menuVersionIDAllocator interface {
	NextMenuVersionID(context.Context) (int64, error)
}

func (s *Server) nextMenuVersionID(ctx context.Context) (int64, error) {
	if alloc, ok := s.Store.(menuVersionIDAllocator); ok {
		return alloc.NextMenuVersionID(ctx)
	}
	versions, err := s.Store.MenuVersions(ctx)
	if err != nil {
		return 0, err
	}
	var maxID int64
	for _, v := range versions {
		if v.ID > maxID {
			maxID = v.ID
		}
	}
	return maxID + 1, nil
}

// publishMenuSnapshot commits a verified version. The caller holds menuMu.
func (s *Server) publishMenuSnapshot(ctx context.Context, actorID int64, m MenuVersion, draft *MenuDraft, action string, progress *TaskProgress) (int, error) {
	if s.Boot == nil {
		return http.StatusServiceUnavailable, errors.New("Boot недоступен")
	}
	previous, err := s.Boot.CurrentMenu(ctx)
	if err != nil {
		return http.StatusServiceUnavailable, errors.New("Не удалось получить текущее меню")
	}
	versionID, err := s.nextMenuVersionID(ctx)
	if err != nil {
		return http.StatusServiceUnavailable, errors.New("Не удалось выделить номер версии меню")
	}
	m.reservedID = versionID
	m.Script = stampMenuVersion(m.Script, versionID)
	sum := sha256.Sum256([]byte(m.Script))
	m.SHA256 = hex.EncodeToString(sum[:])
	if progress != nil {
		progress.SetStage("publish", "Передача меню в omb-boot")
	}
	hash, err := s.Boot.Publish(ctx, []byte(m.Script))
	if err != nil {
		checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		state, checkErr := s.Boot.Status(checkCtx)
		if checkErr != nil || state.SHA256 != m.SHA256 {
			_ = s.Store.Audit(checkCtx, actorID, action, "error", "boot publish")
			return http.StatusServiceUnavailable, errors.New("Публикация не подтверждена")
		}
		hash = state.SHA256
	}
	if hash != m.SHA256 {
		return http.StatusBadGateway, errors.New("Контрольная сумма Boot не совпала")
	}
	if progress != nil {
		progress.SetStage("persist", "Сохранение версии и черновика")
	}
	var saveErr error
	if draft != nil {
		saveErr = s.Store.SaveMenuPublication(ctx, actorID, m, *draft)
	} else {
		saveErr = s.Store.SaveActiveMenu(ctx, actorID, m)
	}
	if saveErr != nil {
		var uncertain *menuCommitUncertain
		if errors.As(saveErr, &uncertain) {
			// Check the exact version if the database may have committed
			// before the connection was lost.
			probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			stored, err := s.Store.MenuByID(probeCtx, versionID)
			if err == nil && stored.Active && stored.SHA256 == m.SHA256 {
				_ = s.Store.Audit(probeCtx, actorID, action, "ok", "sha256="+m.SHA256)
				cancel()
				return 0, nil
			}
			cancel()
			if !errors.Is(err, pgx.ErrNoRows) {
				return http.StatusServiceUnavailable, errors.New("Не удалось подтвердить сохранение версии меню")
			}
		}
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		rollbackErr := s.restoreMenuScript(rollbackCtx, previous)
		_ = s.Store.Audit(rollbackCtx, actorID, action, "error", "database write")
		if rollbackErr != nil {
			return http.StatusInternalServerError, fmt.Errorf("Не удалось сохранить версию и вернуть старое меню: %w", rollbackErr)
		}
		return http.StatusInternalServerError, errors.New("Не удалось сохранить версию; старое меню восстановлено")
	}
	_ = s.Store.Audit(ctx, actorID, action, "ok", "sha256="+m.SHA256)
	return 0, nil
}

func (s *Server) restoreMenuScript(ctx context.Context, script []byte) error {
	expected := fmt.Sprintf("%x", sha256.Sum256(script))
	hash, err := s.Boot.Publish(ctx, script)
	if err == nil && hash == expected {
		return nil
	}
	if state, checkErr := s.Boot.Status(ctx); checkErr == nil && state.SHA256 == expected {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("Контрольная сумма Boot не совпала")
}

func (s *Server) verifyMenuWindowsProfiles(ctx context.Context, script string, entries ...menuProfile) error {
	selected := menuWindowsProfileIDs(script)
	answerRefs := menuWindowsAnswerRefs(script)
	driverRefs := menuDriverConfigRefs(script)
	wimRefs := menuWindowsWIMRefs(script)
	answerItems := map[[2]int64]bool{}
	driverItems := map[int64]bool{}
	wimItems := map[menuWindowsWIMRef]bool{}
	for _, entry := range entries {
		if entry.windowsISOID > 0 {
			selected[entry.windowsISOID] = true
		}
		if entry.answerID > 0 {
			answerItems[[2]int64{entry.answerID, entry.windowsISOID}] = true
		}
		if entry.driverConfigID > 0 {
			driverItems[entry.driverConfigID] = true
		}
		if entry.bootImageID > 0 || entry.installImageID > 0 {
			wimItems[menuWindowsWIMRef{
				BootImageID:    entry.bootImageID,
				BootSHA256:     entry.bootImageSHA256,
				InstallImageID: entry.installImageID,
				InstallFile:    entry.installImageFile,
				BareWIM:        entry.kind == BootProfileWindowsWIM,
			}] = true
		}
	}
	answerRefMap := make(map[[2]int64]menuWindowsAnswerRef, len(answerRefs))
	for _, ref := range answerRefs {
		answerRefMap[[2]int64{ref.ID, ref.ProfileID}] = ref
		if ref.ProfileID > 0 {
			selected[ref.ProfileID] = true
		}
	}
	if len(answerItems) != len(answerRefMap) {
		return fmt.Errorf("ссылки на скрипты повреждены")
	}
	for pair := range answerItems {
		if _, ok := answerRefMap[pair]; !ok {
			return fmt.Errorf("ссылки на скрипты повреждены")
		}
	}
	if len(driverItems) != len(driverRefs) {
		return fmt.Errorf("ссылки на конфигурации драйверов повреждены")
	}
	for id := range driverItems {
		if _, ok := driverRefs[id]; !ok {
			return fmt.Errorf("ссылки на конфигурации драйверов повреждены")
		}
	}
	for _, ref := range driverRefs {
		if ref.ProfileID > 0 {
			selected[ref.ProfileID] = true
		}
		if ref.BootProfileID > 0 {
			selected[ref.BootProfileID] = true
		}
	}
	if len(wimItems) > 0 {
		wimRefSet := make(map[menuWindowsWIMRef]bool, len(wimRefs))
		for _, ref := range wimRefs {
			wimRefSet[ref] = true
		}
		if len(wimItems) != len(wimRefSet) {
			return fmt.Errorf("ссылки на WIM-компоненты повреждены")
		}
		for ref := range wimItems {
			if !wimRefSet[ref] {
				return fmt.Errorf("ссылки на WIM-компоненты повреждены")
			}
		}
	}
	if len(selected) == 0 && len(driverRefs) == 0 && len(answerRefs) == 0 && len(wimRefs) == 0 {
		return nil
	}
	if len(wimRefs) > 0 {
		wimStore, ok := s.windowsWIMStore()
		if !ok {
			return fmt.Errorf("хранилище WIM-образов недоступно")
		}
		for _, ref := range wimRefs {
			if ref.BootImageID > 0 {
				bootImg, err := wimStore.GetWindowsBootImage(ctx, ref.BootImageID)
				if err != nil || bootImg.State != "ready" {
					return fmt.Errorf("образ boot.wim %d недоступен", ref.BootImageID)
				}
				if ref.BootSHA256 != "" && bootImg.SHA256 != ref.BootSHA256 {
					return fmt.Errorf("образ boot.wim %d изменился", ref.BootImageID)
				}
				if ref.BareWIM && !bootImg.HasSetupExe {
					return fmt.Errorf("образ boot.wim %d не содержит setup.exe", ref.BootImageID)
				}
				if bootImg.SourceKind == WIMSourceKindISO && bootImg.WindowsProfileID > 0 {
					selected[bootImg.WindowsProfileID] = true
				}
			}
			if ref.InstallImageID > 0 {
				instImg, err := wimStore.GetWindowsInstallImage(ctx, ref.InstallImageID)
				if err != nil || instImg.State != "ready" {
					return fmt.Errorf("образ install.wim %d недоступен", ref.InstallImageID)
				}
				if ref.InstallFile != "" && instImg.InstallFile != ref.InstallFile {
					return fmt.Errorf("образ install.wim %d изменился", ref.InstallImageID)
				}
			}
		}
	}
	if len(driverRefs) > 0 {
		if s.DriverConfigs == nil || s.DriverPackages == nil {
			return fmt.Errorf("служба драйверов недоступна")
		}
		configs, err := s.Store.DriverConfigs(ctx)
		if err != nil {
			return err
		}
		answers, err := s.Store.WindowsAnswers(ctx)
		if err != nil {
			return err
		}
		answersByID := make(map[int64]WindowsAnswerVariant, len(answers))
		for _, answer := range answers {
			answersByID[answer.ID] = answer
		}
		checkedPackages := map[string]bool{}
		for _, config := range configs {
			ref, ok := driverRefs[config.ID]
			if !ok {
				continue
			}
			if config.State != "ready" || config.ProfileID != ref.ProfileID || config.AnswerID != ref.AnswerID || config.Build.WIMKey != ref.WIMKey || config.Build.WIMSHA256 != ref.WIMSHA256 || config.Build.ScriptSHA256 != ref.ScriptSHA256 || len(config.PackageINFs) == 0 {
				return fmt.Errorf("конфигурация драйверов %d изменилась или не подготовлена", config.ID)
			}
			if config.AnswerID > 0 {
				answer, ok := answersByID[config.AnswerID]
				if !ok || answer.State != "ready" || answer.SHA256 != ref.AnswerSHA256 || answer.Size <= 0 || s.WindowsAnswers == nil {
					return fmt.Errorf("скрипт конфигурации драйверов %d недоступен", config.ID)
				}
				if err := s.WindowsAnswers.CheckWindowsAnswer(ctx, agent.WindowsAnswerCheck{ID: answer.ID, SHA256: answer.SHA256}); err != nil {
					return fmt.Errorf("файлы скрипта %d недоступны", answer.ID)
				}
			}
			for _, inf := range config.PackageINFs {
				if checkedPackages[inf.PackageSHA256] {
					continue
				}
				if err := s.DriverPackages.CheckDriverPackage(ctx, inf.PackageSHA256); err != nil {
					return fmt.Errorf("пакет драйверов %s недоступен", inf.PackageSHA256)
				}
				checkedPackages[inf.PackageSHA256] = true
			}
			checkReq := agent.DriverBuildRequest{
				ConfigID:       config.ID,
				ProfileID:      config.ProfileID,
				BootImageID:    ref.BootImageID,
				BootProfileID:  ref.BootProfileID,
				InstallImageID: ref.InstallImageID,
				InstallFile:    ref.InstallFile,
				AnswerID:       config.AnswerID,
				PackageINFs:    config.PackageINFs,
			}
			if err := s.DriverConfigs.CheckDriverConfig(ctx, agent.DriverBuildCheck{Request: checkReq, Result: config.Build}); err != nil {
				return fmt.Errorf("файлы конфигурации драйверов %d недоступны", config.ID)
			}
			delete(driverRefs, config.ID)
		}
		if len(driverRefs) != 0 {
			return fmt.Errorf("конфигурация драйверов отсутствует")
		}
	}
	if len(answerRefs) > 0 {
		if s.WindowsAnswers == nil {
			return fmt.Errorf("служба скриптов недоступна")
		}
		answers, err := s.Store.WindowsAnswers(ctx)
		if err != nil {
			return err
		}
		answersByID := make(map[int64]WindowsAnswerVariant, len(answers))
		for _, answer := range answers {
			answersByID[answer.ID] = answer
		}
		checkedAnswers := map[int64]bool{}
		for _, ref := range answerRefs {
			answer, ok := answersByID[ref.ID]
			if !ok {
				return fmt.Errorf("скрипт отсутствует")
			}
			if answer.State != "ready" || answer.SHA256 != ref.SHA256 || answer.Size <= 0 {
				return fmt.Errorf("скрипт %d изменился или не подготовлен", answer.ID)
			}
			if !checkedAnswers[answer.ID] {
				if err := s.WindowsAnswers.CheckWindowsAnswer(ctx, agent.WindowsAnswerCheck{ID: answer.ID, SHA256: answer.SHA256}); err != nil {
					return fmt.Errorf("файлы скрипта %d недоступны", answer.ID)
				}
				checkedAnswers[answer.ID] = true
			}
		}
	}
	if len(selected) == 0 {
		return nil
	}
	if s.Images == nil || s.WindowsISO == nil {
		return fmt.Errorf("службы образов недоступны")
	}
	profiles, err := s.Store.WindowsProfiles(ctx)
	if err != nil {
		return err
	}
	catalog, err := s.Images.Catalog(ctx)
	if err != nil {
		return err
	}
	for _, p := range profiles {
		if !selected[p.ID] {
			continue
		}
		if !profileBootable(p) {
			return fmt.Errorf("профиль %d не подготовлен", p.ID)
		}
		if problem := windowsProfileSourceProblem(catalog, p); problem != nil {
			return problem
		}
		checked, err := s.WindowsISO.CheckWindowsISO(ctx, agent.WindowsISORequest{ID: p.ID, BootMode: p.BootMode, StorageRoot: p.StorageRoot, RelativePath: p.Path, Size: p.Size, Modified: p.Modified})
		if err != nil {
			return fmt.Errorf("файлы профиля %d недоступны", p.ID)
		}
		if !p.WIMInfo.Known && checked.WIMInfo.Known {
			_ = s.Store.SetWindowsProfileWIMInfo(ctx, p.ID, checked.WIMInfo)
		}
		delete(selected, p.ID)
	}
	if len(selected) != 0 {
		return fmt.Errorf("профиль отсутствует")
	}
	return nil
}
