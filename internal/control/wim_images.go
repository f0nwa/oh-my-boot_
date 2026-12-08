package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"omb/internal/agent"
	"omb/internal/images"

	"github.com/jackc/pgx/v5"
)

// WindowsWIMAPI manages standalone Windows boot.wim and install.wim/esd assets in omb-agent.
type WindowsWIMAPI interface {
	PrepareBootImage(context.Context, agent.WindowsBootImageRequest) (agent.WindowsBootImageResult, error)
	RemoveBootImage(context.Context, int64) error
	PrepareInstallImage(context.Context, agent.WindowsInstallImageRequest) (agent.WindowsInstallImageResult, error)
	RemoveInstallImage(context.Context, int64) error
}

type windowsWIMStore interface {
	ListWindowsBootImages(context.Context) ([]WindowsBootImage, error)
	GetWindowsBootImage(context.Context, int64) (WindowsBootImage, error)
	UpsertFileBootImage(context.Context, WindowsBootImageSource) (WindowsBootImage, error)
	SetBootImageReady(context.Context, int64, string, bool, agent.WindowsWIMInfo) error
	SetBootImageError(context.Context, int64, string, string) error
	SetBootImageTitle(context.Context, int64, string) error
	DeleteWindowsBootImage(context.Context, int64) error
	ListWindowsInstallImages(context.Context) ([]WindowsInstallImage, error)
	GetWindowsInstallImage(context.Context, int64) (WindowsInstallImage, error)
	UpsertWindowsInstallImage(context.Context, WindowsInstallImageSource) (WindowsInstallImage, error)
	SetInstallImageReady(context.Context, int64, string, agent.WindowsWIMInfo) error
	SetInstallImageError(context.Context, int64, string, string) error
	SetInstallImageTitle(context.Context, int64, string) error
	DeleteWindowsInstallImage(context.Context, int64) error
}

func (s *Server) windowsWIMStore() (windowsWIMStore, bool) {
	st, ok := s.Store.(windowsWIMStore)
	return st, ok
}

func (s *Server) windowsWIMAPI() WindowsWIMAPI {
	if !isNilProvider(s.WindowsWIM) {
		return s.WindowsWIM
	}
	if s.Agent != nil {
		return s.Agent
	}
	return nil
}

type profileBootWIMInspector interface {
	InspectProfileBootWIM(context.Context, int64) (agent.WindowsWIMInfo, error)
}

type isoBootWIMInfoStore interface {
	SetISOBootImageWIMInfo(context.Context, int64, agent.WindowsWIMInfo) error
}

func (s *Server) profileBootWIMInspector() profileBootWIMInspector {
	if insp, ok := s.WindowsWIM.(profileBootWIMInspector); ok && !isNilProvider(insp) {
		return insp
	}
	if insp, ok := s.WindowsISO.(profileBootWIMInspector); ok && !isNilProvider(insp) {
		return insp
	}
	if s.Agent != nil {
		return s.Agent
	}
	return nil
}

func (s *Server) saveISOBootWIMInfo(ctx context.Context, profileID int64, info agent.WindowsWIMInfo) {
	if profileID <= 0 || !info.Known {
		return
	}
	if st, ok := s.Store.(isoBootWIMInfoStore); ok {
		_ = st.SetISOBootImageWIMInfo(ctx, profileID, info)
	}
}

// SyncISOBootWIMInfo backfills WIM metadata for ISO-backed boot.wim entries
// whose wim_info is still unknown by inspecting each profile's cached boot.wim
// via omb-agent.
func (s *Server) SyncISOBootWIMInfo(ctx context.Context) error {
	wimStore, ok := s.windowsWIMStore()
	if !ok {
		return nil
	}
	setter, ok := s.Store.(isoBootWIMInfoStore)
	if !ok {
		return nil
	}
	inspector := s.profileBootWIMInspector()
	if inspector == nil {
		return nil
	}
	list, err := wimStore.ListWindowsBootImages(ctx)
	if err != nil {
		return err
	}
	var firstErr error
	for _, b := range list {
		if b.SourceKind != WIMSourceKindISO || b.State != "ready" || b.WIMInfo.Known || b.WindowsProfileID <= 0 {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		info, err := inspector.InspectProfileBootWIM(ctx, b.WindowsProfileID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !info.Known {
			continue
		}
		if err := setter.SetISOBootImageWIMInfo(ctx, b.WindowsProfileID, info); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func enrichISOBootImageWIMInfo(boot WindowsBootImage, profiles []WindowsProfile) WindowsBootImage {
	if boot.SourceKind != WIMSourceKindISO || boot.WIMInfo.Known || boot.WindowsProfileID <= 0 {
		return boot
	}
	for _, p := range profiles {
		if p.ID == boot.WindowsProfileID && p.WIMInfo.Known {
			boot.WIMInfo = p.WIMInfo
			break
		}
	}
	return boot
}

func findCatalogImage(catalog images.Catalog, storageID int64, relPath string) (images.Storage, images.Image, bool) {
	var st images.Storage
	var stFound bool
	for _, candidate := range catalog.Storages {
		if candidate.ID == storageID {
			st = candidate
			stFound = true
			break
		}
	}
	if !stFound || st.State != "ready" || st.Root == "" {
		return images.Storage{}, images.Image{}, false
	}
	for _, img := range catalog.Images {
		if img.StorageID == storageID && img.Path == relPath && img.Present {
			return st, img, true
		}
	}
	return images.Storage{}, images.Image{}, false
}

func validWIMTitle(raw string) (string, bool) {
	title := strings.TrimSpace(raw)
	if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > 120 || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return "", false
	}
	return title, true
}

func safeWIMReturnURL(raw, defaultTab string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if defaultTab != "" {
			return "/images?tab=" + defaultTab
		}
		return "/images"
	}
	return safeImagesReturnURL(raw)
}

// checkWIMImageReferences reports whether a standalone boot.wim or install.wim
// is referenced by any installation, menu draft, or published menu version.
func (s *Server) checkWIMImageReferences(ctx context.Context, bootImageID, installImageID int64) (reason string, message string, err error) {
	sources, err := s.libraryMenuReferences(ctx)
	if err != nil {
		return "", "", err
	}
	comp := installationComponent{bootImageID: bootImageID, installImageID: installImageID}
	instByID := make(map[int64]Installation, len(sources.Installations))
	for _, item := range sources.Installations {
		instByID[item.ID] = item
		if comp.matches(item, sources.BootProfiles) {
			return fmt.Sprintf("used by installation %d", item.ID), fmt.Sprintf("Объект используется загрузкой № %d", item.ID), nil
		}
	}

	draft, hasDraft, err := s.Store.MenuDraft(ctx)
	if err != nil {
		return "", "", err
	}
	if hasDraft {
		for _, item := range draft.Items {
			if item.Components != nil {
				if (bootImageID > 0 && item.Components.BootImageID == bootImageID) ||
					(installImageID > 0 && item.Components.InstallImageID == installImageID) {
					return "used by menu draft", "Объект используется в черновике меню", nil
				}
			}
			if inst, ok := instByID[item.InstallationID]; ok && comp.matches(item.Components.apply(inst), sources.BootProfiles) {
				return "used by menu draft", "Объект используется в черновике меню", nil
			}
		}
	}

	versions, err := s.Store.MenuVersions(ctx)
	if err != nil {
		return "", "", err
	}
	for _, ver := range versions {
		for _, placement := range ver.Items {
			matched := false
			if placement.Components != nil {
				if (bootImageID > 0 && placement.Components.BootImageID == bootImageID) ||
					(installImageID > 0 && placement.Components.InstallImageID == installImageID) {
					matched = true
				}
			}
			if !matched {
				if inst, ok := instByID[placement.InstallationID]; ok && comp.matches(placement.Components.apply(inst), sources.BootProfiles) {
					matched = true
				}
			}
			if matched {
				if ver.Active {
					return "published", "Сначала снимите пункт с публикации меню", nil
				}
				return fmt.Sprintf("used by menu version %d", ver.ID), fmt.Sprintf("Объект используется в опубликованной версии меню № %d", ver.ID), nil
			}
		}
	}
	return "", "", nil
}

func (s *Server) inspectBootWIM(w http.ResponseWriter, r *http.Request) {
	store, ok := s.windowsWIMStore()
	api := s.windowsWIMAPI()
	if !ok || api == nil || s.Images == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Проверка boot.wim недоступна")
		return
	}
	storageID, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("storage_id")), 10, 64)
	relPath := strings.TrimSpace(r.FormValue("path"))
	if err != nil || storageID <= 0 || relPath == "" {
		writeFormOperationError(w, r, http.StatusBadRequest, "Выберите исходный файл boot.wim")
		return
	}
	if !strings.EqualFold(path.Ext(relPath), ".wim") {
		writeFormOperationError(w, r, http.StatusBadRequest, "Для boot.wim поддерживаются только файлы .wim")
		return
	}
	if _, _, locked := s.loadMaintenanceLookup(r.Context()).ImageLock(storageID, relPath); locked {
		writeFormOperationError(w, r, http.StatusConflict, "Хранилище или образ в режиме обслуживания")
		return
	}
	catalog, err := s.Images.Catalog(r.Context())
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Каталог образов недоступен")
		return
	}
	st, img, found := findCatalogImage(catalog, storageID, relPath)
	if !found {
		writeFormOperationError(w, r, http.StatusBadRequest, "Файл boot.wim не найден в хранилище")
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		title = path.Base(img.Path)
	}
	var existedBefore bool
	if existing, listErr := store.ListWindowsBootImages(r.Context()); listErr == nil {
		for _, b := range existing {
			if b.SourceKind == WIMSourceKindFile && b.StorageID == storageID && b.Path == img.Path {
				existedBefore = true
				break
			}
		}
	}
	rec, err := store.UpsertFileBootImage(r.Context(), WindowsBootImageSource{
		StorageID:   storageID,
		Path:        img.Path,
		StorageRoot: st.Root,
		Size:        img.Size,
		Modified:    img.Modified,
		Title:       title,
	})
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось сохранить запись boot.wim")
		return
	}

	actor := requestInfo(r).User
	jobReq := ImageInspectJob{
		Kind:        "boot_wim",
		StorageID:   storageID,
		StorageName: st.Name,
		Path:        img.Path,
		Title:       title,
		Author:      actor.Username,
	}
	job, added := s.imageInspectManager().Enqueue(jobReq, func(ctx context.Context) (ImageInspectResult, error) {
		res, prepErr := api.PrepareBootImage(ctx, agent.WindowsBootImageRequest{
			ID:           rec.ID,
			StorageRoot:  st.Root,
			RelativePath: img.Path,
			Size:         img.Size,
			Modified:     img.Modified,
		})
		persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer persistCancel()
		if prepErr != nil {
			isWrongType := errors.Is(prepErr, agent.ErrInvalidWIMType) || strings.Contains(prepErr.Error(), agent.ErrInvalidWIMType.Error())
			if isWrongType && !existedBefore {
				_ = store.DeleteWindowsBootImage(persistCtx, rec.ID)
			} else {
				_ = store.SetBootImageError(persistCtx, rec.ID, "error", prepErr.Error())
			}
			_ = s.Store.Audit(persistCtx, actor.ID, "boot-wim.inspect", "error", fmt.Sprintf("id=%d %v", rec.ID, prepErr))
			msg := "Не удалось проверить boot.wim. Убедитесь, что файл является загрузочным образом WinPE."
			if isWrongType {
				msg = "Файл не является загрузочным образом boot.wim (отсутствует загрузочный индекс WinPE)"
			}
			s.recordSystemEvent(persistCtx, SystemEvent{
				Severity:  "error",
				Category:  "task",
				SourceKey: fmt.Sprintf("inspect:boot_wim:%d:%s", storageID, img.Path),
				Title:     fmt.Sprintf("Ошибка проверки boot.wim «%s»", title),
				Detail:    msg,
				Link:      "/images?tab=boot",
			})
			return ImageInspectResult{}, fmt.Errorf("%s", msg)
		}
		if err := store.SetBootImageReady(persistCtx, rec.ID, res.SHA256, res.HasSetupExe, res.WIMInfo); err != nil {
			return ImageInspectResult{}, fmt.Errorf("Не удалось сохранить результат проверки boot.wim")
		}
		s.resolveSystemEventsByKey(persistCtx, fmt.Sprintf("inspect:boot_wim:%d:%s", storageID, img.Path))
		_ = s.Store.Audit(persistCtx, actor.ID, "boot-wim.inspect", "ok", fmt.Sprintf("id=%d storage=%d path=%s", rec.ID, storageID, img.Path))
		return ImageInspectResult{
			ResultKind: "ready",
			Summary:    "Образ boot.wim проверен и готов к использованию",
		}, nil
	})
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "queued": added, "job": job})
		return
	}
	msg := "Проверка boot.wim поставлена в очередь. Можно продолжать работу или закрыть окно."
	if !added {
		msg = "Проверка этого boot.wim уже выполняется или стоит в очереди."
	}
	redirectWithNotice(w, r, safeWIMReturnURL(r.FormValue("return_to"), "boot"), msg)
}

func (s *Server) inspectInstallWIM(w http.ResponseWriter, r *http.Request) {
	store, ok := s.windowsWIMStore()
	api := s.windowsWIMAPI()
	if !ok || api == nil || s.Images == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Проверка install.wim недоступна")
		return
	}
	storageID, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("storage_id")), 10, 64)
	relPath := strings.TrimSpace(r.FormValue("path"))
	if err != nil || storageID <= 0 || relPath == "" {
		writeFormOperationError(w, r, http.StatusBadRequest, "Выберите исходный файл install.wim или install.esd")
		return
	}
	ext := strings.ToLower(path.Ext(relPath))
	if ext != ".wim" && ext != ".esd" {
		writeFormOperationError(w, r, http.StatusBadRequest, "Для install.wim поддерживаются только файлы .wim и .esd")
		return
	}
	if _, _, locked := s.loadMaintenanceLookup(r.Context()).ImageLock(storageID, relPath); locked {
		writeFormOperationError(w, r, http.StatusConflict, "Хранилище или образ в режиме обслуживания")
		return
	}
	catalog, err := s.Images.Catalog(r.Context())
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Каталог образов недоступен")
		return
	}
	st, img, found := findCatalogImage(catalog, storageID, relPath)
	if !found {
		writeFormOperationError(w, r, http.StatusBadRequest, "Файл install.wim не найден в хранилище")
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		title = path.Base(img.Path)
	}
	var existedBefore bool
	if existing, listErr := store.ListWindowsInstallImages(r.Context()); listErr == nil {
		for _, inst := range existing {
			if inst.StorageID == storageID && inst.Path == img.Path {
				existedBefore = true
				break
			}
		}
	}
	rec, err := store.UpsertWindowsInstallImage(r.Context(), WindowsInstallImageSource{
		StorageID:   storageID,
		Path:        img.Path,
		StorageRoot: st.Root,
		Size:        img.Size,
		Modified:    img.Modified,
		Title:       title,
	})
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось сохранить запись install.wim")
		return
	}

	actor := requestInfo(r).User
	jobReq := ImageInspectJob{
		Kind:        "install_wim",
		StorageID:   storageID,
		StorageName: st.Name,
		Path:        img.Path,
		Title:       title,
		Author:      actor.Username,
	}
	job, added := s.imageInspectManager().Enqueue(jobReq, func(ctx context.Context) (ImageInspectResult, error) {
		res, prepErr := api.PrepareInstallImage(ctx, agent.WindowsInstallImageRequest{
			ID:           rec.ID,
			StorageRoot:  st.Root,
			RelativePath: img.Path,
			Size:         img.Size,
			Modified:     img.Modified,
		})
		persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer persistCancel()
		if prepErr != nil {
			isWrongType := errors.Is(prepErr, agent.ErrInvalidWIMType) || strings.Contains(prepErr.Error(), agent.ErrInvalidWIMType.Error())
			if isWrongType && !existedBefore {
				_ = store.DeleteWindowsInstallImage(persistCtx, rec.ID)
			} else {
				_ = store.SetInstallImageError(persistCtx, rec.ID, "error", prepErr.Error())
			}
			_ = s.Store.Audit(persistCtx, actor.ID, "install-wim.inspect", "error", fmt.Sprintf("id=%d %v", rec.ID, prepErr))
			msg := "Не удалось проверить install.wim. Убедитесь, что файл является установочным образом Windows."
			if isWrongType {
				msg = "Файл является загрузочным образом WinPE (boot.wim), а не установочным образом install.wim"
			}
			s.recordSystemEvent(persistCtx, SystemEvent{
				Severity:  "error",
				Category:  "task",
				SourceKey: fmt.Sprintf("inspect:install_wim:%d:%s", storageID, img.Path),
				Title:     fmt.Sprintf("Ошибка проверки install.wim «%s»", title),
				Detail:    msg,
				Link:      "/images?tab=install",
			})
			return ImageInspectResult{}, fmt.Errorf("%s", msg)
		}
		if err := store.SetInstallImageReady(persistCtx, rec.ID, res.InstallFile, res.WIMInfo); err != nil {
			return ImageInspectResult{}, fmt.Errorf("Не удалось сохранить результат проверки install.wim")
		}
		s.resolveSystemEventsByKey(persistCtx, fmt.Sprintf("inspect:install_wim:%d:%s", storageID, img.Path))
		_ = s.Store.Audit(persistCtx, actor.ID, "install-wim.inspect", "ok", fmt.Sprintf("id=%d storage=%d path=%s", rec.ID, storageID, img.Path))
		return ImageInspectResult{
			ResultKind: "ready",
			Summary:    "Образ install.wim проверен и готов к использованию",
		}, nil
	})
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "queued": added, "job": job})
		return
	}
	msg := "Проверка install.wim поставлена в очередь. Можно продолжать работу или закрыть окно."
	if !added {
		msg = "Проверка этого install.wim уже выполняется или стоит в очереди."
	}
	redirectWithNotice(w, r, safeWIMReturnURL(r.FormValue("return_to"), "install"), msg)
}

func (s *Server) renameBootWIM(w http.ResponseWriter, r *http.Request) {
	store, ok := s.windowsWIMStore()
	if !ok {
		http.Error(w, "Переименование boot.wim недоступно", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный номер boot.wim", http.StatusBadRequest)
		return
	}
	rawTitle := r.FormValue("title")
	if strings.TrimSpace(rawTitle) == "" {
		rawTitle = r.FormValue("name")
	}
	title, valid := validWIMTitle(rawTitle)
	if !valid {
		http.Error(w, "Укажите название образа: до 120 символов без управляющих знаков", http.StatusBadRequest)
		return
	}
	rec, err := store.GetWindowsBootImage(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "Образ boot.wim не найден", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "Не удалось прочитать образ boot.wim", http.StatusServiceUnavailable)
		return
	}
	if rec.SourceKind == WIMSourceKindISO {
		http.Error(w, "Название boot.wim из ISO задаётся через исходный ISO", http.StatusBadRequest)
		return
	}
	if err := store.SetBootImageTitle(r.Context(), id, title); err != nil {
		http.Error(w, "Не удалось сохранить название boot.wim", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "boot-wim.rename", "ok", fmt.Sprintf("id=%d title=%s", id, title))
	redirectWithNotice(w, r, safeWIMReturnURL(r.FormValue("return_to"), "boot"), "Название boot.wim обновлено")
}

func (s *Server) renameInstallWIM(w http.ResponseWriter, r *http.Request) {
	store, ok := s.windowsWIMStore()
	if !ok {
		http.Error(w, "Переименование install.wim недоступно", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный номер install.wim", http.StatusBadRequest)
		return
	}
	rawTitle := r.FormValue("title")
	if strings.TrimSpace(rawTitle) == "" {
		rawTitle = r.FormValue("name")
	}
	title, valid := validWIMTitle(rawTitle)
	if !valid {
		http.Error(w, "Укажите название образа: до 120 символов без управляющих знаков", http.StatusBadRequest)
		return
	}
	if _, err := store.GetWindowsInstallImage(r.Context(), id); errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "Образ install.wim не найден", http.StatusNotFound)
		return
	} else if err != nil {
		http.Error(w, "Не удалось прочитать образ install.wim", http.StatusServiceUnavailable)
		return
	}
	if err := store.SetInstallImageTitle(r.Context(), id, title); err != nil {
		http.Error(w, "Не удалось сохранить название install.wim", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "install-wim.rename", "ok", fmt.Sprintf("id=%d title=%s", id, title))
	redirectWithNotice(w, r, safeWIMReturnURL(r.FormValue("return_to"), "install"), "Название install.wim обновлено")
}

func (s *Server) prepareWIMSourceFileDelete(ctx context.Context, actorID int64, action string, id, storageID int64, imagePath string, catalog images.Catalog) (int, string) {
	var storage images.Storage
	storageFound := false
	for _, st := range catalog.Storages {
		if st.ID == storageID {
			storage = st
			storageFound = true
			break
		}
	}
	if storageFound && storage.State != "ready" {
		return http.StatusConflict, "Хранилище недоступно"
	}
	var image images.Image
	imageFound := false
	for _, img := range catalog.Images {
		if img.StorageID == storageID && img.Path == imagePath {
			image = img
			imageFound = true
			break
		}
	}
	if !storageFound || !imageFound || (storage.Kind != "local" && storage.Kind != "mounted" && storage.Kind != "local_dir" && storage.Kind != "smb" && storage.Kind != "nfs") {
		return http.StatusNotFound, "Файл образа не найден"
	}
	if (storage.Kind == "nfs" || storage.Kind == "local_dir") && !storage.Uploads && image.Present {
		return http.StatusForbidden, "Хранилище доступно только для чтения"
	}
	if image.Present {
		if storage.Kind == "smb" {
			if s.SMB == nil {
				return http.StatusServiceUnavailable, "Служба хранилищ недоступна"
			}
			if err := s.SMB.EnableUpload(ctx, storage.Key, storage.Server, storage.Share, storage.Subpath); err != nil {
				_ = s.Store.Audit(ctx, actorID, action, "error", fmt.Sprintf("id=%d %d %s mount", id, storageID, imagePath))
				return http.StatusServiceUnavailable, "Не удалось подключить хранилище для записи. Проверьте права SMB."
			}
		}
		if storage.Kind == "nfs" {
			if s.NFS == nil {
				return http.StatusServiceUnavailable, "Служба хранилищ недоступна"
			}
			if err := s.NFS.EnableNFSUpload(ctx, storage.Key, storage.Server, storage.ExportPath, storage.NFSVersion); err != nil {
				_ = s.Store.Audit(ctx, actorID, action, "error", fmt.Sprintf("id=%d %d %s mount", id, storageID, imagePath))
				return http.StatusServiceUnavailable, "Не удалось подключить хранилище для записи. Проверьте права NFS."
			}
		}
	}
	return 0, ""
}

func (s *Server) deleteBootWIM(w http.ResponseWriter, r *http.Request) {
	s.deleteWIM(w, r, true)
}

func (s *Server) deleteInstallWIM(w http.ResponseWriter, r *http.Request) {
	s.deleteWIM(w, r, false)
}

func (s *Server) deleteWIM(w http.ResponseWriter, r *http.Request, isBoot bool) {
	kind := "install"
	if isBoot {
		kind = "boot"
	}
	store, ok := s.windowsWIMStore()
	api := s.windowsWIMAPI()
	if !ok || api == nil {
		http.Error(w, fmt.Sprintf("Удаление %s.wim недоступно", kind), http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("id")), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, fmt.Sprintf("Неверный номер %s.wim", kind), http.StatusBadRequest)
		return
	}
	title, status, message := s.removeWIMRecord(r.Context(), requestInfo(r).User.ID, store, api, id, isBoot, r.FormValue("delete_file") == "1", nil)
	if status != 0 {
		http.Error(w, message, status)
		return
	}
	redirectWithNotice(w, r, safeWIMReturnURL(r.FormValue("return_to"), kind), fmt.Sprintf("Образ %s.wim «%s» удалён", kind, title))
}

type wimDeleteVersion struct {
	storageID, profileID, size    int64
	path, source, prepared, state string
	modified, created             time.Time
}

func bootWIMDeleteVersion(rec WindowsBootImage) wimDeleteVersion {
	var modified time.Time
	if rec.Modified != nil {
		modified = *rec.Modified
	}
	return wimDeleteVersion{
		storageID: rec.StorageID, profileID: rec.WindowsProfileID, size: rec.Size,
		path: rec.Path, source: rec.SourceKind, prepared: rec.SHA256, state: rec.State,
		modified: modified, created: rec.CreatedAt,
	}
}

func installWIMDeleteVersion(rec WindowsInstallImage) wimDeleteVersion {
	return wimDeleteVersion{
		storageID: rec.StorageID, size: rec.Size, path: rec.Path, prepared: rec.InstallFile,
		state: rec.State, modified: rec.Modified, created: rec.CreatedAt,
	}
}

func (v wimDeleteVersion) matches(other wimDeleteVersion) bool {
	return v.storageID == other.storageID && v.profileID == other.profileID && v.size == other.size &&
		v.path == other.path && v.source == other.source && v.prepared == other.prepared && v.state == other.state &&
		v.modified.Equal(other.modified) && v.created.Equal(other.created)
}

type wimDeleteSelection struct {
	version wimDeleteVersion
	exists  bool
	file    *images.Image
}

func (s *Server) removeWIMRecord(ctx context.Context, actorID int64, store windowsWIMStore, api WindowsWIMAPI, id int64, isBoot, deleteFile bool, selected *wimDeleteSelection) (string, int, string) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	if ctx.Err() != nil {
		return "", http.StatusServiceUnavailable, "Операция прервана"
	}

	var title, imagePath string
	var storageID int64
	kind, eventKind := "install", "install_wim"
	component := installationComponent{installImageID: id}
	removePrepared, deleteEntry := api.RemoveInstallImage, store.DeleteWindowsInstallImage
	action := "install-wim.delete"
	reject := func(reason, message string) (string, int, string) {
		_ = s.Store.Audit(ctx, actorID, action, "rejected", fmt.Sprintf("id=%d %s", id, reason))
		return "", http.StatusConflict, message
	}
	var readErr error
	var version wimDeleteVersion
	if isBoot {
		kind, eventKind, action = "boot", "boot_wim", "boot-wim.delete"
		component = installationComponent{bootImageID: id}
		removePrepared, deleteEntry = api.RemoveBootImage, store.DeleteWindowsBootImage
		rec, err := store.GetWindowsBootImage(ctx, id)
		if err == nil && rec.SourceKind == WIMSourceKindISO {
			return reject("iso-backed", "Этот boot.wim принадлежит образу ISO; удалите исходный ISO")
		}
		title, imagePath, storageID, readErr = rec.Title, rec.Path, rec.StorageID, err
		version = bootWIMDeleteVersion(rec)
	} else {
		rec, err := store.GetWindowsInstallImage(ctx, id)
		title, imagePath, storageID, readErr = rec.Title, rec.Path, rec.StorageID, err
		version = installWIMDeleteVersion(rec)
	}
	if errors.Is(readErr, pgx.ErrNoRows) {
		return "", http.StatusNotFound, fmt.Sprintf("Образ %s.wim не найден", kind)
	}
	if readErr != nil {
		return "", http.StatusServiceUnavailable, fmt.Sprintf("Не удалось прочитать образ %s.wim", kind)
	}
	if selected != nil && (!selected.exists || !version.matches(selected.version)) {
		return reject("changed", "Образ изменился после постановки задачи")
	}
	if storageID > 0 && imagePath != "" {
		if _, _, locked := s.loadMaintenanceLookup(ctx).ImageLock(storageID, imagePath); locked {
			return reject("maintenance", "Хранилище или образ в режиме обслуживания")
		}
	}
	if selected != nil {
		active, err := s.activeMenuContains(ctx, component)
		if err != nil {
			return "", http.StatusServiceUnavailable, "Не удалось проверить меню"
		}
		if active {
			return reject("published", "Сначала снимите пункт с публикации меню")
		}
	}
	reason, message, err := s.checkWIMImageReferences(ctx, component.bootImageID, component.installImageID)
	if err != nil {
		return "", http.StatusServiceUnavailable, fmt.Sprintf("Не удалось проверить использование %s.wim", kind)
	}
	if reason != "" {
		return reject(reason, message)
	}
	deleteFile = deleteFile && storageID > 0 && imagePath != ""
	if deleteFile {
		if s.Images == nil {
			return "", http.StatusServiceUnavailable, "Сервис образов недоступен"
		}
		catalog, unlock, err := s.lockImageStorage(ctx, storageID)
		if err != nil {
			return "", http.StatusServiceUnavailable, err.Error()
		}
		defer unlock()
		if selected != nil {
			current := images.Image{}
			for _, image := range catalog.Images {
				if image.StorageID == storageID && image.Path == imagePath {
					current = image
					break
				}
			}
			if !matchesImageSelection(current, selected.file) {
				return reject("source changed", "Исходный файл образа изменился после постановки задачи")
			}
		}
		if status, message := s.prepareWIMSourceFileDelete(ctx, actorID, action, id, storageID, imagePath, catalog); status != 0 {
			return "", status, message
		}
	}
	if err := removePrepared(ctx, id); err != nil {
		_ = s.Store.Audit(ctx, actorID, action, "error", fmt.Sprintf("id=%d cleanup", id))
		return "", http.StatusServiceUnavailable, fmt.Sprintf("Не удалось удалить подготовленные файлы %s.wim", kind)
	}
	if deleteFile {
		if err := s.Images.DeleteImage(ctx, storageID, imagePath); err != nil {
			_ = s.Store.Audit(ctx, actorID, action, "error", fmt.Sprintf("id=%d %d %s storage", id, storageID, imagePath))
			return "", http.StatusServiceUnavailable, "Не удалось удалить файл образа. Проверьте доступность хранилища и права на запись."
		}
	}
	if err := deleteEntry(ctx, id); err != nil {
		_ = s.Store.Audit(ctx, actorID, action, "error", fmt.Sprintf("id=%d database", id))
		if deleteFile {
			return "", http.StatusServiceUnavailable, "Файл образа удалён. Повторите удаление записи без удаления файла."
		}
		return "", http.StatusServiceUnavailable, fmt.Sprintf("Не удалось удалить запись %s.wim", kind)
	}
	if storageID > 0 && imagePath != "" {
		s.resolveSystemEventsByKey(ctx, fmt.Sprintf("inspect:%s:%d:%s", eventKind, storageID, imagePath))
	}
	_ = s.Store.Audit(ctx, actorID, action, "ok", fmt.Sprintf("id=%d delete_file=%t", id, deleteFile))
	return title, 0, ""
}
