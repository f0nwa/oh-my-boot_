package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"omb/internal/images"
)

type ubuntuAutoinstallDeleter interface {
	DeleteUbuntuAutoinstall(context.Context, int64) error
}

// safeSectionReturnURL validates return_to for a fixed section path, keeping
// only allowlisted query parameters and dropping any stale message param.
func safeSectionReturnURL(raw, basePath string, allowedParams ...string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, basePath) {
		return basePath
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Path != basePath {
		return basePath
	}
	allow := make(map[string]bool, len(allowedParams))
	for _, k := range allowedParams {
		allow[k] = true
	}
	clean := url.Values{}
	for key, vals := range parsed.Query() {
		if !allow[key] {
			continue
		}
		for _, v := range vals {
			if strings.TrimSpace(v) != "" {
				clean.Add(key, v)
			}
		}
	}
	if encoded := clean.Encode(); encoded != "" {
		return basePath + "?" + encoded
	}
	return basePath
}

func (s *Server) deleteSingleUbuntuAutoinstall(ctx context.Context, actorID, id int64, source InstallationMenuSources) (int, string) {
	deleter, ok := s.Store.(ubuntuAutoinstallDeleter)
	if !ok {
		return http.StatusServiceUnavailable, "Удаление скриптов Ubuntu недоступно"
	}
	active, err := s.activeMenuContains(ctx, installationComponent{autoinstallID: id})
	if err != nil {
		return http.StatusServiceUnavailable, "Не удалось проверить меню"
	}
	if active {
		_ = s.Store.Audit(ctx, actorID, "ubuntu-autoinstall.delete", "rejected", fmt.Sprintf("id=%d published", id))
		return http.StatusConflict, "Сначала снимите пункт с публикации меню"
	}
	for _, item := range source.Installations {
		if (installationComponent{autoinstallID: id}).matches(item, source.BootProfiles) {
			_ = s.Store.Audit(ctx, actorID, "ubuntu-autoinstall.delete", "rejected", fmt.Sprintf("id=%d used by installation %d", id, item.ID))
			return http.StatusConflict, fmt.Sprintf("Объект используется загрузкой № %d", item.ID)
		}
	}
	if inDraft, err := s.draftContainsComponent(ctx, installationComponent{autoinstallID: id}, source); err != nil {
		return http.StatusServiceUnavailable, "Не удалось прочитать черновик меню"
	} else if inDraft {
		return http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "ubuntu-autoinstall.delete", id, "used by menu draft", "Объект используется в черновике меню")
	}
	err = deleter.DeleteUbuntuAutoinstall(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return http.StatusNotFound, "Скрипт не найден"
	}
	if err != nil {
		_ = s.Store.Audit(ctx, actorID, "ubuntu-autoinstall.delete", "error", fmt.Sprintf("id=%d database", id))
		return http.StatusConflict, "Скрипт используется"
	}
	_ = s.Store.Audit(ctx, actorID, "ubuntu-autoinstall.delete", "ok", fmt.Sprintf("id=%d", id))
	return 0, ""
}

func (s *Server) ubuntuAutoinstallDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := deletionID(w, r)
	if !ok {
		return
	}
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	source, err := s.installationMenuSources(r.Context())
	if err != nil {
		http.Error(w, "Не удалось проверить загрузки", http.StatusServiceUnavailable)
		return
	}
	if status, msg := s.deleteSingleUbuntuAutoinstall(r.Context(), requestInfo(r).User.ID, id, source); status != 0 {
		http.Error(w, msg, status)
		return
	}
	target := safeSectionReturnURL(r.PostFormValue("return_to"), "/answers", "q", "sort", "dir")
	redirectWithNotice(w, r, target, "Скрипт Ubuntu удалён")
}

func (s *Server) answersDeleteBatch(w http.ResponseWriter, r *http.Request) {
	rawItems := r.PostForm["item"]
	if len(rawItems) == 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Не выбрано ни одного скрипта")
		return
	}
	type answerItem struct {
		kind string
		id   int64
	}
	seen := make(map[answerItem]bool, len(rawItems))
	items := make([]answerItem, 0, len(rawItems))
	available := false
	_, ubuntuAvailable := s.Store.(ubuntuAutoinstallDeleter)
	for _, raw := range rawItems {
		kind, idStr, ok := strings.Cut(strings.TrimSpace(raw), ":")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if !ok || (kind != "windows" && kind != "ubuntu") || err != nil || id <= 0 {
			writeFormOperationError(w, r, http.StatusBadRequest, "Некорректный идентификатор скрипта")
			return
		}
		item := answerItem{kind: kind, id: id}
		if seen[item] {
			continue
		}
		seen[item] = true
		items = append(items, item)
		available = available || (kind == "windows" && s.Cleanup != nil) || (kind == "ubuntu" && ubuntuAvailable)
	}
	if !available {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Удаление скриптов недоступно")
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueBatchDeleteTask(w, r, batchDeleteRequest{
		title: "Пакетное удаление скриптов", category: "answers", total: len(items),
		target:   safeSectionReturnURL(r.PostFormValue("return_to"), "/answers", "q", "sort", "dir"),
		describe: func(i int) string { return fmt.Sprintf("%s:%d", items[i].kind, items[i].id) },
		remove: func(ctx context.Context, i int) error {
			item := items[i]
			if item.kind == "windows" {
				_, status, message := s.removeWindowsAnswer(ctx, actorID, item.id)
				return batchDeleteError(status, message)
			}
			s.draftMu.Lock()
			defer s.draftMu.Unlock()
			s.menuMu.Lock()
			defer s.menuMu.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			source, err := s.installationMenuSources(ctx)
			if err != nil {
				return errors.New("Не удалось проверить загрузки")
			}
			status, message := s.deleteSingleUbuntuAutoinstall(ctx, actorID, item.id, source)
			return batchDeleteError(status, message)
		},
	})
}

func (s *Server) deleteBootWIMBatch(w http.ResponseWriter, r *http.Request) {
	s.deleteWIMBatch(w, r, true)
}

func (s *Server) deleteInstallWIMBatch(w http.ResponseWriter, r *http.Request) {
	s.deleteWIMBatch(w, r, false)
}

func (s *Server) deleteWIMBatch(w http.ResponseWriter, r *http.Request, isBoot bool) {
	rawItems := r.PostForm["item"]
	if len(rawItems) == 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Не выбрано ни одного образа")
		return
	}
	type wimItem struct {
		id   int64
		file imageBatchItem
	}
	seen := make(map[wimItem]bool, len(rawItems))
	items := make([]wimItem, 0, len(rawItems))
	hasFile, hasRecord := false, false
	for _, raw := range rawItems {
		raw = strings.TrimSpace(raw)
		var item wimItem
		if value, ok := strings.CutPrefix(raw, "file:"); ok {
			file, err := parseImageBatchItem(value)
			if err != nil {
				writeFormOperationError(w, r, http.StatusBadRequest, "Некорректный путь образа")
				return
			}
			item.file, hasFile = file, true
		} else {
			value, ok := strings.CutPrefix(raw, "id:")
			id, err := strconv.ParseInt(value, 10, 64)
			if !ok || err != nil || id <= 0 {
				writeFormOperationError(w, r, http.StatusBadRequest, "Некорректный идентификатор образа")
				return
			}
			item.id, hasRecord = id, true
		}
		if !seen[item] {
			seen[item] = true
			items = append(items, item)
		}
	}
	deleteFile := r.PostFormValue("delete_file")
	if deleteFile != "" && deleteFile != "1" {
		writeFormOperationError(w, r, http.StatusBadRequest, "Некорректный запрос")
		return
	}
	store, ok := s.windowsWIMStore()
	api := s.windowsWIMAPI()
	if hasRecord && (!ok || api == nil) {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Удаление WIM-образов недоступно")
		return
	}
	var files map[string]*images.Image
	if hasFile || deleteFile == "1" {
		var err error
		files, err = s.batchImageSelections(r.Context())
		if err != nil {
			writeFormOperationError(w, r, http.StatusServiceUnavailable, err.Error())
			return
		}
	}
	var records map[int64]wimDeleteVersion
	if hasRecord {
		var err error
		records, err = batchWIMVersions(r.Context(), store, isBoot)
		if err != nil {
			writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось прочитать список WIM-образов")
			return
		}
	}
	title, tab := "Пакетное удаление install.wim", "install"
	if isBoot {
		title, tab = "Пакетное удаление boot.wim", "boot"
	}
	actorID := requestInfo(r).User.ID
	s.enqueueBatchDeleteTask(w, r, batchDeleteRequest{
		title: title, category: "images", total: len(items), target: safeWIMReturnURL(r.PostFormValue("return_to"), tab),
		describe: func(i int) string {
			if item := items[i]; item.id == 0 {
				return "file:" + item.file.key()
			}
			return fmt.Sprintf("id:%d", items[i].id)
		},
		remove: func(ctx context.Context, i int) error {
			item := items[i]
			if item.id == 0 {
				item.file.expected = files[item.file.key()]
				return s.removeBatchImage(ctx, actorID, item.file)
			}
			version, exists := records[item.id]
			selection := wimDeleteSelection{
				version: version, exists: exists, file: files[imageAuthorKey(version.storageID, version.path)],
			}
			_, status, message := s.removeWIMRecord(ctx, actorID, store, api, item.id, isBoot, deleteFile == "1", &selection)
			return batchDeleteError(status, message)
		},
	})
}

func batchWIMVersions(ctx context.Context, store windowsWIMStore, isBoot bool) (map[int64]wimDeleteVersion, error) {
	versions := make(map[int64]wimDeleteVersion)
	if isBoot {
		records, err := store.ListWindowsBootImages(ctx)
		if err != nil {
			return nil, err
		}
		for _, rec := range records {
			versions[rec.ID] = bootWIMDeleteVersion(rec)
		}
	} else {
		records, err := store.ListWindowsInstallImages(ctx)
		if err != nil {
			return nil, err
		}
		for _, rec := range records {
			versions[rec.ID] = installWIMDeleteVersion(rec)
		}
	}
	return versions, nil
}

func parsePositiveIDList(rawItems []string) ([]int64, error) {
	seen := make(map[int64]bool, len(rawItems))
	out := make([]int64, 0, len(rawItems))
	for _, raw := range rawItems {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid id %q", raw)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

func (s *Server) installationsMenuBatch(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Некорректный запрос", http.StatusBadRequest)
		return
	}
	action := strings.TrimSpace(r.PostFormValue("action"))
	if action != "add" && action != "remove" {
		http.Error(w, "Неизвестное действие", http.StatusBadRequest)
		return
	}
	ids, err := parsePositiveIDList(r.PostForm["item"])
	if err != nil || len(ids) == 0 {
		http.Error(w, "Не выбрано ни одной загрузки", http.StatusBadRequest)
		return
	}

	if !s.lockIdleMenuDraft() {
		writeFormOperationError(w, r, http.StatusConflict, errMenuPublishing.Error())
		return
	}
	defer s.draftMu.Unlock()

	sources, err := s.installationMenuSources(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать загрузки", http.StatusServiceUnavailable)
		return
	}
	profiles, answers, configs, err := s.menuSources(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать источники меню", http.StatusServiceUnavailable)
		return
	}
	draft, active, err := s.currentDraft(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать черновик меню", http.StatusServiceUnavailable)
		return
	}

	byID := make(map[int64]Installation, len(sources.Installations))
	for _, inst := range sources.Installations {
		byID[inst.ID] = inst
	}

	changed := 0
	skipped := 0
	var firstSkip string
	for _, id := range ids {
		if action == "add" {
			inst, ok := byID[id]
			if !ok {
				skipped++
				if firstSkip == "" {
					firstSkip = "Загрузка не найдена"
				}
				continue
			}
			if _, _, err := menuProfileForInstallation(id, "", sources, profiles, answers, configs); err != nil {
				skipped++
				if firstSkip == "" {
					firstSkip = "Загрузка не готова"
				}
				continue
			}
			if s.installationMaintenanceLocked(r.Context(), inst, sources, profiles) {
				skipped++
				if firstSkip == "" {
					firstSkip = "Хранилище или образ в режиме обслуживания"
				}
				continue
			}
			if draft.InstallationIndex(id) < 0 {
				draft.Items = insertDraftItem(draft.Items, active.Items, MenuDraftItem{
					InstallationID: id,
					Title:          inst.Title,
					Folder:         inst.Folder,
					Components:     installationComponents(inst),
					InheritsTitle:  true,
				})
				changed++
			}
		} else {
			if idx := draft.InstallationIndex(id); idx >= 0 {
				draft.Items = append(draft.Items[:idx], draft.Items[idx+1:]...)
				changed++
			}
		}
	}

	if changed > 0 {
		if err := s.Store.SaveMenuDraft(r.Context(), draft); err != nil {
			http.Error(w, "Не удалось сохранить черновик меню", http.StatusServiceUnavailable)
			return
		}
		auditAction := "menu.draft.add"
		if action == "remove" {
			auditAction = "menu.draft.remove"
		}
		_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, auditAction, "ok", fmt.Sprintf("batch=%d", changed))
	}

	target := safeSectionReturnURL(r.PostFormValue("return_to"), "/installations", "show", "q", "sort", "dir")
	if changed == 0 && skipped > 0 {
		http.Error(w, firstSkip, http.StatusConflict)
		return
	}
	var msg string
	if action == "add" {
		msg = fmt.Sprintf("Добавлено в черновик меню: %d", changed)
	} else {
		msg = fmt.Sprintf("Убрано из черновика меню: %d", changed)
	}
	if skipped > 0 {
		msg = fmt.Sprintf("%s (пропущено: %d — %s)", msg, skipped, firstSkip)
	}
	redirectWithNotice(w, r, target, msg)
}

func (s *Server) installationsDeleteBatch(w http.ResponseWriter, r *http.Request) {
	ids, err := parsePositiveIDList(r.PostForm["item"])
	if err != nil || len(ids) == 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Не выбрано ни одной загрузки")
		return
	}
	if s.ops().runner.LaneBusy("menu") {
		writeFormOperationError(w, r, http.StatusConflict, errMenuPublishing.Error())
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueBatchDeleteTask(w, r, batchDeleteRequest{
		title: "Пакетное удаление загрузок", category: "installations", total: len(ids),
		target:   safeSectionReturnURL(r.PostFormValue("return_to"), "/installations", "show", "q", "sort", "dir"),
		describe: func(i int) string { return strconv.FormatInt(ids[i], 10) },
		remove: func(ctx context.Context, i int) error {
			return s.removeBatchInstallation(ctx, actorID, ids[i])
		},
		finalize: func(ctx context.Context) error {
			s.draftMu.Lock()
			defer s.draftMu.Unlock()
			s.menuMu.Lock()
			defer s.menuMu.Unlock()
			if err := s.SyncBootAfterInstall(ctx); err != nil {
				return errors.New("Не удалось обновить настройки загрузки после удаления")
			}
			return nil
		},
	})
}

func (s *Server) removeBatchInstallation(ctx context.Context, actorID, id int64) error {
	for !s.lockIdleMenuDraft() {
		if err := s.ops().runner.waitLaneIdle(ctx, "menu"); err != nil {
			return err
		}
	}
	defer s.draftMu.Unlock()
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	active, err := s.activeMenuContains(ctx, installationComponent{installationID: id})
	if err != nil {
		return errors.New("Не удалось проверить меню")
	}
	if !active {
		err = s.Store.DeleteInstallation(ctx, id)
	}
	switch {
	case active, errors.Is(err, errInstallationPublished):
		return errors.New(s.auditRejectedDeletion(ctx, actorID, "installation.delete", id, "published", "Сначала уберите загрузку из меню и опубликуйте изменения"))
	case errors.Is(err, pgx.ErrNoRows):
		return errors.New("Загрузка не найдена")
	case err != nil:
		_ = s.Store.Audit(ctx, actorID, "installation.delete", "error", fmt.Sprintf("id=%d database", id))
		return errors.New("Не удалось удалить загрузку")
	}
	s.installPrepareManager().CancelForInstallation(id)
	s.resolveSystemEventsByKey(ctx, fmt.Sprintf("prepare:%d", id), fmt.Sprintf("prepare-menu:%d", id))
	_ = s.Store.Audit(ctx, actorID, "installation.delete", "ok", fmt.Sprintf("id=%d", id))
	return nil
}

func (s *Server) driverPackagesDeleteBatch(w http.ResponseWriter, r *http.Request) {
	rawItems := r.PostForm["item"]
	if len(rawItems) == 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Не выбрано ни одного пакета")
		return
	}
	seen := make(map[string]bool, len(rawItems))
	hashes := make([]string, 0, len(rawItems))
	for _, raw := range rawItems {
		hash := strings.TrimSpace(raw)
		if !validAnswerHash(hash) {
			writeFormOperationError(w, r, http.StatusBadRequest, "Неверный пакет драйверов")
			return
		}
		if !seen[hash] {
			seen[hash] = true
			hashes = append(hashes, hash)
		}
	}
	if s.Cleanup == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Очистка файлов недоступна")
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueBatchDeleteTask(w, r, batchDeleteRequest{
		title: "Пакетное удаление пакетов драйверов", category: "drivers", total: len(hashes),
		target:   safeSectionReturnURL(r.PostFormValue("return_to"), "/drivers", "q", "sort", "dir"),
		describe: func(i int) string { return hashes[i] },
		remove: func(ctx context.Context, i int) error {
			status, message := s.removeDriverPackage(ctx, actorID, hashes[i])
			return batchDeleteError(status, message)
		},
		finalize: func(context.Context) error {
			s.InvalidateResourceAuthorsCache()
			return nil
		},
	})
}

func (s *Server) driverConfigsDeleteBatch(w http.ResponseWriter, r *http.Request) {
	ids, err := parsePositiveIDList(r.PostForm["item"])
	if err != nil || len(ids) == 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Не выбрано ни одной конфигурации")
		return
	}
	if s.Cleanup == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Очистка файлов недоступна")
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueBatchDeleteTask(w, r, batchDeleteRequest{
		title: "Пакетное удаление конфигураций WinPE", category: "drivers", total: len(ids),
		target:   safeSectionReturnURL(r.PostFormValue("return_to"), "/drivers", "q", "sort", "dir"),
		describe: func(i int) string { return strconv.FormatInt(ids[i], 10) },
		remove: func(ctx context.Context, i int) error {
			_, status, message := s.removeDriverConfig(ctx, actorID, ids[i])
			return batchDeleteError(status, message)
		},
		finalize: func(context.Context) error {
			s.InvalidateResourceAuthorsCache()
			return nil
		},
	})
}

func (s *Server) machinesDriverBatch(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Некорректный запрос", http.StatusBadRequest)
		return
	}
	book, ok := s.Store.(MachineBook)
	if !ok {
		http.Error(w, "Список машин недоступен", http.StatusServiceUnavailable)
		return
	}
	driver := strings.TrimSpace(r.PostFormValue("network_driver"))
	if driver != "" && driver != "ipxe" && driver != "snp" {
		http.Error(w, "Неверный сетевой драйвер", http.StatusBadRequest)
		return
	}
	rawItems := r.PostForm["item"]
	if len(rawItems) == 0 {
		http.Error(w, "Не выбрано ни одной машины", http.StatusBadRequest)
		return
	}
	allMachines, err := book.Machines(r.Context())
	if err != nil {
		http.Error(w, "Список машин недоступен", http.StatusServiceUnavailable)
		return
	}
	byID := make(map[int64]MachineInfo, len(allMachines))
	for _, m := range allMachines {
		byID[m.ID] = m
	}
	seen := make(map[string]bool, len(rawItems))
	macs := make([]string, 0, len(rawItems))
	keys := make([]string, 0, len(rawItems))
	for _, raw := range rawItems {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
			return
		}
		m, ok := byID[id]
		if !ok || !macAddress.MatchString(m.MAC) {
			continue
		}
		keys = append(keys, m.EffectiveKey())
		if seen[m.MAC] {
			continue
		}
		seen[m.MAC] = true
		macs = append(macs, m.MAC)
	}

	updated := 0
	saved, err := s.mutateBootDrivers(r.Context(), func() error {
		for _, mac := range macs {
			if err := book.SetMachineNetworkDriver(r.Context(), mac, driver); err != nil {
				return err
			}
			updated++
		}
		return nil
	})
	result, message := driverMutationResult(saved, err, fmt.Sprintf("Сетевой драйвер обновлён для машин: %d", updated))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.network_driver", result, fmt.Sprintf("batch=%d driver=%s", updated, driver))
	if !saved {
		http.Error(w, "Не удалось обновить сетевой драйвер машин", http.StatusServiceUnavailable)
		return
	}
	for _, key := range keys {
		s.bookCache.forget(key)
	}
	target := safeSectionReturnURL(r.PostFormValue("return_to"), "/machines", "q", "sort", "rule")
	redirectWithNotice(w, r, target, message)
}

func (s *Server) machinesDeleteBatch(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Некорректный запрос", http.StatusBadRequest)
		return
	}
	book, ok := s.Store.(MachineBook)
	if !ok {
		http.Error(w, "Список машин недоступен", http.StatusServiceUnavailable)
		return
	}
	rawItems := r.PostForm["item"]
	if len(rawItems) == 0 {
		http.Error(w, "Не выбрано ни одной машины", http.StatusBadRequest)
		return
	}
	allMachines, _ := book.Machines(r.Context())
	byID := make(map[int64]MachineInfo, len(allMachines))
	for _, m := range allMachines {
		byID[m.ID] = m
	}
	seen := make(map[int64]bool, len(rawItems))
	ids := make([]int64, 0, len(rawItems))
	for _, raw := range rawItems {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}

	deleted := 0
	saved, err := s.mutateBootDrivers(r.Context(), func() error {
		for _, id := range ids {
			if err := book.DeleteMachine(r.Context(), id); err != nil {
				return err
			}
			deleted++
		}
		return nil
	})
	result, message := driverMutationResult(saved, err, fmt.Sprintf("Удалено машин: %d", deleted))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.delete", result, fmt.Sprintf("batch=%d", deleted))
	if !saved {
		http.Error(w, "Не удалось удалить машины", http.StatusServiceUnavailable)
		return
	}
	for _, id := range ids {
		if m, ok := byID[id]; ok {
			s.bookCache.forget(m.EffectiveKey())
		}
	}
	target := safeSectionReturnURL(r.PostFormValue("return_to"), "/machines", "q", "sort", "rule")
	redirectWithNotice(w, r, target, message)
}

func (s *Server) macRulesDeleteBatch(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Некорректный запрос", http.StatusBadRequest)
		return
	}
	book, ok := s.Store.(MacRuleBook)
	if !ok {
		http.Error(w, "Правила по префиксу MAC недоступны", http.StatusServiceUnavailable)
		return
	}
	rawItems := r.PostForm["item"]
	if len(rawItems) == 0 {
		http.Error(w, "Не выбрано ни одного правила", http.StatusBadRequest)
		return
	}
	seen := make(map[int64]bool, len(rawItems))
	ids := make([]int64, 0, len(rawItems))
	for _, raw := range rawItems {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "Неверный идентификатор правила", http.StatusBadRequest)
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}

	deleted := 0
	saved, err := s.mutateBootDrivers(r.Context(), func() error {
		for _, id := range ids {
			if err := book.DeleteMacRule(r.Context(), id); err != nil {
				return err
			}
			deleted++
		}
		return nil
	})
	result, message := driverMutationResult(saved, err, fmt.Sprintf("Удалено правил MAC: %d", deleted))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "mac_rule.delete", result, fmt.Sprintf("batch=%d", deleted))
	if !saved {
		http.Error(w, "Не удалось удалить правила", http.StatusServiceUnavailable)
		return
	}
	target := safeSectionReturnURL(r.PostFormValue("return_to"), "/machine-rules", "q")
	redirectWithNotice(w, r, target, message)
}
