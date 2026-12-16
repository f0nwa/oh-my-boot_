package control

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"omb/internal/agent"
	"omb/internal/drivers"
)

//go:embed driver_upload.js
var driverUploadJS []byte

func (s *Server) driverUploadScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(driverUploadJS)
}

func (s *Server) driversPage(w http.ResponseWriter, r *http.Request) {
	packages, err := s.Store.DriverPackages(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать каталог драйверов", http.StatusServiceUnavailable)
		return
	}
	authors := s.resourceAuthors(r.Context())
	for i := range packages {
		packages[i].Author = authors.Drivers[packages[i].SHA256]
	}
	profiles, err := s.Store.WindowsProfiles(r.Context())
	if err != nil {
		http.Error(w, "Профили ISO недоступны", http.StatusServiceUnavailable)
		return
	}
	configs, err := s.Store.DriverConfigs(r.Context())
	if err != nil {
		http.Error(w, "Конфигурации установки недоступны", http.StatusServiceUnavailable)
		return
	}
	usage := s.loadDriverUsage(r.Context(), profiles, configs)
	var diskReport *agent.DiskUsageReport
	diskAPI := s.DiskUsage
	if diskAPI == nil && s.Agent != nil {
		diskAPI = s.Agent
	}
	if diskAPI != nil {
		if rep, err := diskAPI.DiskUsage(r.Context()); err == nil {
			diskReport = &rep
		}
	}
	populateDriverConfigSizes(configs, diskReport)
	for i := range configs {
		if configs[i].Author != "" {
			continue
		}
		if direct := authors.DriverConfigs[configs[i].ID]; direct != "" {
			configs[i].Author = direct
			configs[i].AuthorInferred = false
			continue
		}
		for _, use := range usage.Configs[configs[i].ID] {
			if inferred := authors.Installations[use.ID]; inferred != "" {
				configs[i].Author = inferred
				configs[i].AuthorInferred = true
				break
			}
		}
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	sortBy := r.URL.Query().Get("sort")
	dir := r.URL.Query().Get("dir")
	pkgSort := r.URL.Query().Get("pkg_sort")
	pkgDir := r.URL.Query().Get("pkg_dir")
	activeTab := r.URL.Query().Get("tab")
	if activeTab != "os" {
		activeTab = "winpe"
	}
	if query != "" {
		configs = filterDriverConfigs(configs, usage, query)
	}
	if activeTab == "winpe" {
		if pkgSort != "" {
			sortDriverPackages(packages, usage, authors.DriverPackageEdited, pkgSort, pkgDir)
		}
		if sortBy != "" {
			sortDriverConfigs(configs, usage, sortBy, dir)
		}
	}
	var osPacks []OSDriverPack
	var osUsage map[int64]OSDriverPackUsage
	var osStats map[string]OSDriverPackStatView
	var knownModels []KnownMachineModel
	if osStore := s.osDriverStore(); osStore != nil {
		if list, err := osStore.ListOSDriverPacks(r.Context()); err == nil {
			osPacks = list
		}
		if activeTab == "os" && len(osPacks) > 0 {
			if installations, err := s.Store.Installations(r.Context()); err == nil {
				osUsage = buildOSDriverPackUsage(osPacks, installations)
			}
			osStats = s.loadOSDriverStatsMap(r.Context(), false)
			if sortBy != "" {
				sortOSDriverPacks(osPacks, osUsage, osStats, authors.OSDriverPackEdited, sortBy, dir)
			}
		}
		if models, err := osStore.KnownMachineModels(r.Context()); err == nil {
			knownModels = models
		}
	}
	osHasFiles := false
	for _, p := range osPacks {
		if p.FileCount > 0 {
			osHasFiles = true
			break
		}
	}
	render(w, "drivers", pageData{
		Info:                   requestInfo(r),
		Message:                r.URL.Query().Get("message"),
		Error:                  pageError(r),
		DriverPackages:         packages,
		DriverPackageEdited:    authors.DriverPackageEdited,
		WindowsProfiles:        profiles,
		DriverConfigs:          configs,
		DriverUsage:            usage,
		ActiveTab:              activeTab,
		OSDriverPacks:          osPacks,
		OSDriverUsage:          osUsage,
		OSDriverStats:          osStats,
		OSDriverEdited:         authors.OSDriverPackEdited,
		OSDriversHasFiles:      osHasFiles,
		KnownMachineModels:     knownModels,
		KnownMachineModelsJSON: marshalKnownMachineModels(knownModels),
		Query:                  query,
		Sort:                   sortBy,
		Dir:                    dir,
		PkgSort:                pkgSort,
		PkgDir:                 pkgDir,
	})
}

func filterDriverConfigs(configs []DriverConfig, usage driverUsage, query string) []DriverConfig {
	var filtered []DriverConfig
	for _, cfg := range configs {
		parts := []string{
			cfg.Title,
			fmt.Sprintf("№ %d", cfg.ID),
			strconv.FormatInt(cfg.ID, 10),
			cfg.Author,
			cfg.State,
			cfg.StateLabel(),
			translate(langEN, cfg.StateLabel()),
			cfg.Error,
			usage.Profiles[cfg.ProfileID],
			usage.ProfilePaths[cfg.ProfileID],
			usage.Answers[cfg.AnswerID],
		}
		var shas []string
		if cfg.Build.WIMSHA256 != "" {
			shas = append(shas, cfg.Build.WIMSHA256)
			parts = append(parts, cfg.Build.WIMSHA256)
		}
		for _, inf := range cfg.PackageINFs {
			parts = append(parts, inf.INFPath, inf.PackageSHA256)
			if inf.PackageSHA256 != "" {
				shas = append(shas, inf.PackageSHA256)
			}
		}
		for _, use := range usage.Configs[cfg.ID] {
			parts = append(parts, use.Title, fmt.Sprintf("№ %d", use.ID))
		}
		if matchQueryTokensWith(query, shas, nil, parts...) {
			filtered = append(filtered, cfg)
		}
	}
	return filtered
}

func sortDriverConfigs(configs []DriverConfig, usage driverUsage, sortBy, dir string) {
	desc := dir == "desc"
	titleOf := func(c DriverConfig) string {
		if c.Title != "" {
			return c.Title
		}
		return fmt.Sprintf("№ %d", c.ID)
	}
	switch sortBy {
	case "config":
		sort.SliceStable(configs, func(i, j int) bool {
			if c := compareStrings(titleOf(configs[i]), titleOf(configs[j]), desc); c != 0 {
				return c < 0
			}
			return configs[i].ID < configs[j].ID
		})
	case "created":
		sort.SliceStable(configs, func(i, j int) bool {
			if c := compareTimes(configs[i].CreatedAt, configs[j].CreatedAt, desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(configs[i].Author, configs[j].Author, desc); c != 0 {
				return c < 0
			}
			return configs[i].ID < configs[j].ID
		})
	case "author":
		sort.SliceStable(configs, func(i, j int) bool {
			if c := compareStrings(configs[i].Author, configs[j].Author, desc); c != 0 {
				return c < 0
			}
			return compareTimes(configs[i].CreatedAt, configs[j].CreatedAt, desc) < 0
		})
	case "size":
		sort.SliceStable(configs, func(i, j int) bool {
			if c := compareInt64s(configs[i].SizeBytes, configs[j].SizeBytes, desc); c != 0 {
				return c < 0
			}
			return configs[i].ID < configs[j].ID
		})
	case "drivers":
		driversKey := func(c DriverConfig) string {
			if len(c.PackageINFs) == 0 {
				return ""
			}
			parts := make([]string, 0, len(c.PackageINFs))
			for _, inf := range c.PackageINFs {
				parts = append(parts, inf.INFPath)
			}
			return strings.Join(parts, ", ")
		}
		sort.SliceStable(configs, func(i, j int) bool {
			if c := compareStrings(driversKey(configs[i]), driversKey(configs[j]), desc); c != 0 {
				return c < 0
			}
			if c := compareInts(len(configs[i].PackageINFs), len(configs[j].PackageINFs), desc); c != 0 {
				return c < 0
			}
			return configs[i].ID < configs[j].ID
		})
	case "uses":
		sort.SliceStable(configs, func(i, j int) bool {
			uI := len(usage.Configs[configs[i].ID])
			uJ := len(usage.Configs[configs[j].ID])
			if c := compareInts(uI, uJ, desc); c != 0 {
				return c < 0
			}
			return configs[i].ID < configs[j].ID
		})
	}
}

func sortDriverPackages(packages []DriverPackage, usage driverUsage, edited map[string]ResourceEdit, sortBy, dir string) {
	desc := dir == "desc"
	nameOf := func(p DriverPackage) string {
		if p.Title != "" {
			return p.Title
		}
		if len(p.Inventory.INFs) > 0 {
			return p.Inventory.INFs[0].Path
		}
		return p.SHA256
	}
	switch sortBy {
	case "package":
		sort.SliceStable(packages, func(i, j int) bool {
			if c := compareStrings(nameOf(packages[i]), nameOf(packages[j]), desc); c != 0 {
				return c < 0
			}
			return packages[i].SHA256 < packages[j].SHA256
		})
	case "size":
		sort.SliceStable(packages, func(i, j int) bool {
			if c := compareInt64s(packages[i].TotalSize(), packages[j].TotalSize(), desc); c != 0 {
				return c < 0
			}
			if c := compareInts(len(packages[i].Inventory.INFs), len(packages[j].Inventory.INFs), desc); c != 0 {
				return c < 0
			}
			if c := compareInts(len(packages[i].Inventory.Files), len(packages[j].Inventory.Files), desc); c != 0 {
				return c < 0
			}
			return packages[i].SHA256 < packages[j].SHA256
		})
	case "configs":
		sort.SliceStable(packages, func(i, j int) bool {
			uI := usage.Packages[packages[i].SHA256]
			uJ := usage.Packages[packages[j].SHA256]
			if c := compareInts(len(uI), len(uJ), desc); c != 0 {
				return c < 0
			}
			if len(uI) > 0 && len(uJ) > 0 {
				if c := compareInt64s(uI[0], uJ[0], desc); c != 0 {
					return c < 0
				}
			}
			return packages[i].SHA256 < packages[j].SHA256
		})
	case "sha":
		sort.SliceStable(packages, func(i, j int) bool {
			return compareStrings(packages[i].SHA256, packages[j].SHA256, desc) < 0
		})
	case "created":
		sort.SliceStable(packages, func(i, j int) bool {
			if c := compareTimes(packages[i].CreatedAt, packages[j].CreatedAt, desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(packages[i].Author, packages[j].Author, desc); c != 0 {
				return c < 0
			}
			return packages[i].SHA256 < packages[j].SHA256
		})
	case "updated":
		sort.SliceStable(packages, func(i, j int) bool {
			edI := edited[packages[i].SHA256]
			edJ := edited[packages[j].SHA256]
			if c := compareTimes(edI.At, edJ.At, desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(edI.Actor, edJ.Actor, desc); c != 0 {
				return c < 0
			}
			return packages[i].SHA256 < packages[j].SHA256
		})
	}
}

func sortOSDriverPacks(packs []OSDriverPack, usage map[int64]OSDriverPackUsage, stats map[string]OSDriverPackStatView, edited map[int64]ResourceEdit, sortBy, dir string) {
	desc := dir == "desc"
	nameOf := func(p OSDriverPack) string {
		if p.Title != "" {
			return p.Title
		}
		return p.Slug
	}
	modelsKey := func(p OSDriverPack) string {
		if p.IsCommon {
			return "_common"
		}
		return strings.Join(p.ModelPatterns, ", ")
	}
	switch sortBy {
	case "package":
		sort.SliceStable(packs, func(i, j int) bool {
			if c := compareStrings(nameOf(packs[i]), nameOf(packs[j]), desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	case "models":
		sort.SliceStable(packs, func(i, j int) bool {
			if c := compareStrings(modelsKey(packs[i]), modelsKey(packs[j]), desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	case "size":
		sort.SliceStable(packs, func(i, j int) bool {
			if c := compareInt64s(packs[i].SizeBytes, packs[j].SizeBytes, desc); c != 0 {
				return c < 0
			}
			if c := compareInts(packs[i].INFCount, packs[j].INFCount, desc); c != 0 {
				return c < 0
			}
			if c := compareInts(packs[i].FileCount, packs[j].FileCount, desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	case "source":
		sort.SliceStable(packs, func(i, j int) bool {
			if c := compareStrings(packs[i].SourceKind, packs[j].SourceKind, desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	case "uses":
		sort.SliceStable(packs, func(i, j int) bool {
			uI := usage[packs[i].ID]
			uJ := usage[packs[j].ID]
			totI := len(uI.Manual) + len(uI.Auto)
			totJ := len(uJ.Manual) + len(uJ.Auto)
			if c := compareInts(totI, totJ, desc); c != 0 {
				return c < 0
			}
			if c := compareInts(len(uI.Manual), len(uJ.Manual), desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	case "applied":
		sort.SliceStable(packs, func(i, j int) bool {
			sI := stats[packs[i].Slug]
			sJ := stats[packs[j].Slug]
			if c := compareInt64s(sI.AppliedCount, sJ.AppliedCount, desc); c != 0 {
				return c < 0
			}
			var tI, tJ time.Time
			if sI.LastAppliedAt != nil {
				tI = *sI.LastAppliedAt
			}
			if sJ.LastAppliedAt != nil {
				tJ = *sJ.LastAppliedAt
			}
			if c := compareTimes(tI, tJ, desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	case "created":
		sort.SliceStable(packs, func(i, j int) bool {
			if c := compareTimes(packs[i].CreatedAt, packs[j].CreatedAt, desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(packs[i].Author, packs[j].Author, desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	case "updated":
		sort.SliceStable(packs, func(i, j int) bool {
			edI := edited[packs[i].ID]
			edJ := edited[packs[j].ID]
			if c := compareTimes(edI.At, edJ.At, desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(edI.Actor, edJ.Actor, desc); c != 0 {
				return c < 0
			}
			return packs[i].ID < packs[j].ID
		})
	}
}

func normalizeDriverPackageTitle(raw string) (string, bool) {
	title := strings.TrimSpace(raw)
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) > 100 {
		return "", false
	}
	for _, r := range title {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return title, true
}

func normalizeDriverPackageDescription(raw string) (string, bool) {
	desc := strings.ReplaceAll(raw, "\r\n", "\n")
	desc = strings.ReplaceAll(desc, "\r", "\n")
	desc = strings.TrimSpace(desc)
	if !utf8.ValidString(desc) || utf8.RuneCountInString(desc) > 400 {
		return "", false
	}
	for _, r := range desc {
		if unicode.IsControl(r) && r != '\n' {
			return "", false
		}
	}
	return desc, true
}

func (s *Server) driverPackageUpdateMetadata(w http.ResponseWriter, r *http.Request) {
	hash := strings.TrimSpace(r.PathValue("sha"))
	if !validAnswerHash(hash) {
		http.Error(w, "Неверный пакет драйверов", http.StatusBadRequest)
		return
	}
	title, ok := normalizeDriverPackageTitle(r.FormValue("title"))
	if !ok {
		http.Error(w, "Название пакета: до 100 символов без управляющих знаков", http.StatusBadRequest)
		return
	}
	desc, ok := normalizeDriverPackageDescription(r.FormValue("description"))
	if !ok {
		http.Error(w, "Описание пакета: до 400 символов без управляющих знаков", http.StatusBadRequest)
		return
	}
	if err := s.Store.UpdateDriverPackageMetadata(r.Context(), hash, title, desc); err != nil {
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
			http.Error(w, "Пакет драйверов не найден", http.StatusNotFound)
			return
		}
		http.Error(w, "Не удалось сохранить свойства пакета драйверов", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "driver-package.update", "ok", fmt.Sprintf("sha256=%s title=%s", hash, title))
	s.InvalidateResourceAuthorsCache()
	http.Redirect(w, r, "/drivers?message="+url.QueryEscape("Свойства пакета драйверов обновлены"), http.StatusSeeOther)
}

type driverUploadFinishKey struct{}

var errDriverUpload = errors.New("Не удалось принять архив драйверов")

func (s *Server) driversImport(w http.ResponseWriter, r *http.Request) {
	if s.DriverPackages == nil || r.MultipartForm == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Импорт драйверов недоступен")
		return
	}
	var rawTitle, rawDesc string
	if vals := r.MultipartForm.Value["title"]; len(vals) > 0 {
		rawTitle = vals[0]
	}
	if vals := r.MultipartForm.Value["description"]; len(vals) > 0 {
		rawDesc = vals[0]
	}
	title, ok := normalizeDriverPackageTitle(rawTitle)
	if !ok {
		writeFormOperationError(w, r, http.StatusBadRequest, "Название пакета: до 100 символов без управляющих знаков")
		return
	}
	desc, ok := normalizeDriverPackageDescription(rawDesc)
	if !ok {
		writeFormOperationError(w, r, http.StatusBadRequest, "Описание пакета: до 400 символов без управляющих знаков")
		return
	}
	archive, size, digest, err := spoolDriverUpload(r)
	if err != nil {
		writeFormOperationError(w, r, http.StatusBadRequest, "Некорректный пакет: "+err.Error())
		return
	}
	name := archive.Name()
	cleanup := func() { _ = os.Remove(name) }
	if err := archive.Close(); err != nil {
		cleanup()
		writeFormOperationError(w, r, http.StatusInternalServerError, "Не удалось прочитать пакет")
		return
	}
	if finish, ok := r.Context().Value(driverUploadFinishKey{}).(func(error)); ok {
		finish(nil)
	}
	pkgName := title
	if zipFiles := r.MultipartForm.File["zip"]; pkgName == "" && len(zipFiles) > 0 {
		pkgName = zipFiles[0].Filename
	}
	actor := requestInfo(r).User
	center := s.ops()
	id, duplicate, err := center.runner.Enqueue(TaskRequest{
		Lane: "drivers", DedupKey: "driver:import:" + digest, Kind: "driver_import", Category: "drivers",
		Title: "Импорт пакета драйверов", Object: pkgName, Author: actor.Username, EventLink: "/drivers",
		Cancelable: true, Permission: "images", Cleanup: cleanup,
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			progress.SetStage("import", "Проверка пакета драйверов")
			return s.importDriverArchive(ctx, actor.ID, name, size, title, desc, pkgName)
		},
	})
	if err != nil || duplicate {
		cleanup()
	}
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось поставить операцию в очередь")
		return
	}
	writeAsyncAccepted(w, r, "/drivers?operation="+url.QueryEscape(id), "Импорт драйверов запущен в фоне", id, center)
}

func (s *Server) importDriverArchive(ctx context.Context, actorID int64, name string, size int64, title, desc, pkgName string) (TaskResult, error) {
	archive, err := os.Open(name)
	if err != nil {
		return TaskResult{}, errors.New("Не удалось прочитать пакет")
	}
	// The open descriptor owns the contents while importing. Shutdown need not
	// wait for the Agent or the Windows lock to remove the staged pathname.
	_ = os.Remove(name)
	defer archive.Close()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	if err := ctx.Err(); err != nil {
		return TaskResult{}, err
	}
	inventory, err := s.DriverPackages.ImportDriverPackage(ctx, archive, size)
	if err != nil {
		_ = s.Store.Audit(ctx, actorID, "driver.import", "error", "agent")
		return TaskResult{}, fmt.Errorf("Не удалось проверить пакет драйвера: %w", err)
	}
	created, err := s.Store.CreateDriverPackage(ctx, inventory, title, desc)
	if err != nil {
		_ = s.Store.Audit(ctx, actorID, "driver.import", "error", "database")
		return TaskResult{}, errors.New("Не удалось добавить пакет в каталог")
	}
	if pkgName == "" && len(inventory.SHA256) >= 8 {
		pkgName = inventory.SHA256[:8]
	}
	if !created {
		_ = s.Store.Audit(ctx, actorID, "driver.import", "ok", inventory.SHA256+" existing")
		if pkgName != "" {
			return TaskResult{Detail: fmt.Sprintf("Пакет «%s» уже есть в каталоге", pkgName)}, nil
		}
		return TaskResult{Detail: "Пакет уже есть в каталоге"}, nil
	}
	_ = s.Store.Audit(ctx, actorID, "driver.import", "ok", inventory.SHA256)
	s.InvalidateResourceAuthorsCache()
	if pkgName != "" {
		return TaskResult{Detail: fmt.Sprintf("Пакет драйверов «%s» добавлен", pkgName)}, nil
	}
	return TaskResult{Detail: "Пакет драйвера добавлен"}, nil
}

func spoolDriverUpload(r *http.Request) (*os.File, int64, string, error) {
	archive, err := os.CreateTemp("", "omb-driver-upload-*.zip")
	if err != nil {
		return nil, 0, "", err
	}
	if err := archive.Chmod(0600); err != nil {
		archive.Close()
		os.Remove(archive.Name())
		return nil, 0, "", err
	}
	clean := func(err error) (*os.File, int64, string, error) {
		archive.Close()
		os.Remove(archive.Name())
		return nil, 0, "", err
	}
	digest := sha256.New()
	out := io.MultiWriter(archive, digest)
	zips := r.MultipartForm.File["zip"]
	folders := r.MultipartForm.File["files[]"]
	if len(zips) == 1 && len(folders) == 0 {
		if !strings.HasSuffix(strings.ToLower(zips[0].Filename), ".zip") {
			return clean(fmt.Errorf("выберите ZIP-файл"))
		}
		input, err := zips[0].Open()
		if err != nil {
			return clean(err)
		}
		written, copyErr := io.Copy(out, io.LimitReader(input, drivers.MaxArchiveBytes+1))
		closeErr := input.Close()
		if copyErr != nil || closeErr != nil {
			return clean(fmt.Errorf("не удалось прочитать ZIP"))
		}
		if written <= 0 || written > drivers.MaxArchiveBytes {
			return clean(fmt.Errorf("ZIP превышает 256 МиБ"))
		}
		return archive, written, hex.EncodeToString(digest.Sum(nil)), nil
	}
	paths := r.MultipartForm.Value["paths[]"]
	if len(zips) != 0 || len(folders) == 0 || len(folders) != len(paths) || len(folders) > drivers.MaxFiles {
		return clean(fmt.Errorf("выберите одну папку или один ZIP"))
	}
	zw := zip.NewWriter(out)
	var total int64
	seen := map[string]bool{}
	for i, header := range folders {
		name := paths[i]
		if err := drivers.ValidateUploadPath(name); err != nil {
			zw.Close()
			return clean(err)
		}
		if seen[strings.ToLower(name)] {
			zw.Close()
			return clean(fmt.Errorf("повторяющийся путь: %s", name))
		}
		seen[strings.ToLower(name)] = true
		if header.Size < 0 || header.Size > drivers.MaxArchiveBytes-total {
			zw.Close()
			return clean(fmt.Errorf("папка превышает 256 МиБ"))
		}
		total += header.Size
		input, err := header.Open()
		if err != nil {
			zw.Close()
			return clean(err)
		}
		out, err := zw.Create(name)
		if err != nil {
			input.Close()
			zw.Close()
			return clean(err)
		}
		written, copyErr := io.Copy(out, input)
		closeErr := input.Close()
		if copyErr != nil || closeErr != nil || written != header.Size {
			zw.Close()
			return clean(fmt.Errorf("не удалось прочитать файл %s", name))
		}
	}
	if err := zw.Close(); err != nil {
		return clean(err)
	}
	size, err := archive.Seek(0, io.SeekCurrent)
	if err != nil {
		return clean(err)
	}
	if size > drivers.MaxArchiveBytes {
		return clean(fmt.Errorf("пакет превышает 256 МиБ"))
	}
	return archive, size, hex.EncodeToString(digest.Sum(nil)), nil
}
