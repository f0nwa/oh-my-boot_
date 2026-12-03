package control

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"omb/internal/images"
)

// safeImagesReturnURL validates a return_to value targeting /images and keeps
// only safe list-view query parameters (show, q, sort, dir), stripping any prior message.
func safeImagesReturnURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/images"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path != "/images" {
		return "/images"
	}
	q := u.Query()
	clean := url.Values{}
	for _, key := range []string{"tab", "show", "q", "sort", "dir"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			clean.Set(key, v)
		}
	}
	if len(clean) == 0 {
		return "/images"
	}
	return "/images?" + clean.Encode()
}

type imageBatchItem struct {
	storageID int64
	path      string
	expected  *images.Image
}

func (item imageBatchItem) key() string {
	return imageAuthorKey(item.storageID, item.path)
}

func parseImageBatchItem(raw string) (imageBatchItem, error) {
	idStr, path, ok := strings.Cut(raw, ":")
	if !ok || path == "." || !fs.ValidPath(path) || strings.ContainsRune(path, 0) {
		return imageBatchItem{}, errors.New("invalid image path")
	}
	storageID, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || storageID <= 0 {
		return imageBatchItem{}, errors.New("invalid storage_id")
	}
	return imageBatchItem{storageID: storageID, path: path}, nil
}

func parseImageBatchItems(values []string) ([]imageBatchItem, error) {
	items := make([]imageBatchItem, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, raw := range values {
		item, err := parseImageBatchItem(raw)
		if err != nil {
			return nil, err
		}
		if key := item.key(); !seen[key] {
			seen[key] = true
			items = append(items, item)
		}
	}
	return items, nil
}

func (s *Server) batchImageSelections(ctx context.Context) (map[string]*images.Image, error) {
	if s.Images == nil {
		return nil, errors.New("Сервис образов недоступен")
	}
	catalog, err := s.Images.Catalog(ctx)
	if err != nil {
		return nil, errors.New("Сервис образов недоступен")
	}
	selections := make(map[string]*images.Image, len(catalog.Images))
	for _, image := range catalog.Images {
		selections[imageAuthorKey(image.StorageID, image.Path)] = &image
	}
	return selections, nil
}

func matchesImageSelection(current images.Image, selected *images.Image) bool {
	if selected == nil || current.StorageID != selected.StorageID || current.Path != selected.Path ||
		current.Present != selected.Present || current.Size != selected.Size || !current.Modified.Equal(selected.Modified) {
		return false
	}
	if current.FirstSeenAt != nil && selected.FirstSeenAt != nil && !current.FirstSeenAt.Equal(*selected.FirstSeenAt) {
		return false
	}
	return current.SHA256 == "" || selected.SHA256 == "" || current.SHA256 == selected.SHA256
}

type imageDeleteContext struct {
	storagesByID     map[int64]images.Storage
	imagesByKey      map[string]images.Image
	maintLookup      maintenanceLookup
	profilesByKey    map[string]WindowsProfile
	bootWIMsByKey    map[string]WindowsBootImage
	installWIMsByKey map[string]WindowsInstallImage
	downloads        map[string][]imageDownload
}

func (s *Server) prepareImageDeleteContext(ctx context.Context) (*imageDeleteContext, int, string) {
	if s.Images == nil {
		return nil, http.StatusServiceUnavailable, "Сервис образов недоступен"
	}
	catalog, err := s.Images.Catalog(ctx)
	if err != nil {
		return nil, http.StatusServiceUnavailable, "Сервис образов недоступен"
	}
	return s.imageDeleteContextFromCatalog(ctx, catalog)
}

func (s *Server) imageDeleteContextFromCatalog(ctx context.Context, catalog images.Catalog) (*imageDeleteContext, int, string) {
	profiles, err := s.Store.WindowsProfiles(ctx)
	if err != nil {
		return nil, http.StatusServiceUnavailable, "Не удалось проверить профили ISO"
	}
	sources, err := s.libraryMenuReferences(ctx)
	if err != nil {
		return nil, http.StatusServiceUnavailable, "Не удалось проверить загрузки"
	}
	dctx := &imageDeleteContext{
		storagesByID:     make(map[int64]images.Storage, len(catalog.Storages)),
		imagesByKey:      make(map[string]images.Image, len(catalog.Images)),
		maintLookup:      s.loadMaintenanceLookup(ctx),
		profilesByKey:    make(map[string]WindowsProfile, len(profiles)),
		bootWIMsByKey:    make(map[string]WindowsBootImage),
		installWIMsByKey: make(map[string]WindowsInstallImage),
		downloads:        imageDownloadsBySource(profiles, sources),
	}
	for _, st := range catalog.Storages {
		dctx.storagesByID[st.ID] = st
	}
	for _, img := range catalog.Images {
		dctx.imagesByKey[imageAuthorKey(img.StorageID, img.Path)] = img
	}
	for _, p := range profiles {
		dctx.profilesByKey[imageAuthorKey(p.StorageID, p.Path)] = p
	}
	if wimStore, ok := s.windowsWIMStore(); ok {
		bootImages, err := wimStore.ListWindowsBootImages(ctx)
		if err != nil {
			return nil, http.StatusServiceUnavailable, "Не удалось проверить образы boot.wim"
		}
		installImages, err := wimStore.ListWindowsInstallImages(ctx)
		if err != nil {
			return nil, http.StatusServiceUnavailable, "Не удалось проверить образы install.wim"
		}
		for _, img := range bootImages {
			if img.SourceKind == WIMSourceKindFile && img.StorageID > 0 && img.Path != "" {
				dctx.bootWIMsByKey[imageAuthorKey(img.StorageID, img.Path)] = img
			}
		}
		for _, img := range installImages {
			if img.StorageID > 0 && img.Path != "" {
				dctx.installWIMsByKey[imageAuthorKey(img.StorageID, img.Path)] = img
			}
		}
		for k, list := range imageDownloadsByWIMSource(bootImages, installImages, sources) {
			dctx.downloads[k] = append(dctx.downloads[k], list...)
		}
	}
	return dctx, 0, ""
}

func (s *Server) deleteSingleImageItem(ctx context.Context, actorID int64, dctx *imageDeleteContext, storageID int64, imagePath string) (storageName string, imagePresent bool, status int, errMsg string) {
	if _, _, locked := dctx.maintLookup.ImageLock(storageID, imagePath); locked {
		return "", false, http.StatusConflict, "Хранилище или образ в режиме обслуживания"
	}
	storage, storageFound := dctx.storagesByID[storageID]
	if storageFound && storage.State != "ready" {
		return "", false, http.StatusConflict, "Хранилище недоступно"
	}
	key := imageAuthorKey(storageID, imagePath)
	image, imageFound := dctx.imagesByKey[key]
	if !storageFound || !imageFound || (storage.Kind != "local" && storage.Kind != "mounted" && storage.Kind != "local_dir" && storage.Kind != "smb" && storage.Kind != "nfs") {
		return "", false, http.StatusNotFound, "ISO не найден"
	}
	storageName = storage.Name
	imagePresent = image.Present
	if (storage.Kind == "nfs" || storage.Kind == "local_dir") && !storage.Uploads && imagePresent {
		return storageName, imagePresent, http.StatusForbidden, "Хранилище доступно только для чтения"
	}
	if uses := dctx.downloads[key]; len(uses) > 0 {
		_ = s.Store.Audit(ctx, actorID, "iso.delete", "rejected", fmt.Sprintf("id=%d used by installation %d", storageID, uses[0].ID))
		return storageName, imagePresent, http.StatusConflict, fmt.Sprintf("Объект используется загрузкой № %d", uses[0].ID)
	}
	if profile, hasProfile := dctx.profilesByKey[key]; hasProfile && profile.ID > 0 {
		if s.Cleanup == nil {
			return storageName, imagePresent, http.StatusServiceUnavailable, "Очистка файлов недоступна"
		}
		active, err := s.activeMenuContains(ctx, installationComponent{profileID: profile.ID})
		if err != nil {
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось проверить меню"
		}
		if active {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "rejected", fmt.Sprintf("id=%d published", storageID))
			return storageName, imagePresent, http.StatusConflict, "Сначала снимите пункт с публикации меню"
		}
		configs, err := s.Store.DriverConfigs(ctx)
		if err != nil {
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось проверить конфигурации"
		}
		for _, config := range configs {
			if config.ProfileID == profile.ID {
				_ = s.Store.Audit(ctx, actorID, "iso.delete", "rejected", fmt.Sprintf("id=%d used by driver config %d", storageID, config.ID))
				return storageName, imagePresent, http.StatusConflict, fmt.Sprintf("Сначала удалите конфигурацию драйверов № %d", config.ID)
			}
		}
		if err := s.Cleanup.RemoveWindowsProfile(ctx, profile.ID); err != nil {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s cleanup", storageID, imagePath))
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось удалить подготовленные файлы"
		}
		if err := s.Store.DeleteWindowsProfile(ctx, profile.ID); err != nil {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s database", storageID, imagePath))
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось удалить запись профиля"
		}
		delete(dctx.profilesByKey, key)
	}
	if bootImg, hasBoot := dctx.bootWIMsByKey[key]; hasBoot && bootImg.ID > 0 {
		reason, msg, err := s.checkWIMImageReferences(ctx, bootImg.ID, 0)
		if err != nil {
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось проверить использование boot.wim"
		}
		if reason != "" {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "rejected", fmt.Sprintf("id=%d boot_wim=%d %s", storageID, bootImg.ID, reason))
			return storageName, imagePresent, http.StatusConflict, msg
		}
		wimAPI := s.windowsWIMAPI()
		wimStore, ok := s.windowsWIMStore()
		if wimAPI == nil || !ok {
			return storageName, imagePresent, http.StatusServiceUnavailable, "Очистка файлов boot.wim недоступна"
		}
		if err := wimAPI.RemoveBootImage(ctx, bootImg.ID); err != nil {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s boot cleanup", storageID, imagePath))
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось удалить подготовленные файлы boot.wim"
		}
		if err := wimStore.DeleteWindowsBootImage(ctx, bootImg.ID); err != nil {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s boot database", storageID, imagePath))
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось удалить запись boot.wim"
		}
		delete(dctx.bootWIMsByKey, key)
	}
	if instImg, hasInst := dctx.installWIMsByKey[key]; hasInst && instImg.ID > 0 {
		reason, msg, err := s.checkWIMImageReferences(ctx, 0, instImg.ID)
		if err != nil {
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось проверить использование install.wim"
		}
		if reason != "" {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "rejected", fmt.Sprintf("id=%d install_wim=%d %s", storageID, instImg.ID, reason))
			return storageName, imagePresent, http.StatusConflict, msg
		}
		wimAPI := s.windowsWIMAPI()
		wimStore, ok := s.windowsWIMStore()
		if wimAPI == nil || !ok {
			return storageName, imagePresent, http.StatusServiceUnavailable, "Очистка файлов install.wim недоступна"
		}
		if err := wimAPI.RemoveInstallImage(ctx, instImg.ID); err != nil {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s install cleanup", storageID, imagePath))
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось удалить подготовленные файлы install.wim"
		}
		if err := wimStore.DeleteWindowsInstallImage(ctx, instImg.ID); err != nil {
			_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s install database", storageID, imagePath))
			return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось удалить запись install.wim"
		}
		delete(dctx.installWIMsByKey, key)
	}
	if imagePresent {
		if storage.Kind == "smb" {
			if s.SMB == nil {
				return storageName, imagePresent, http.StatusServiceUnavailable, "Служба хранилищ недоступна"
			}
			if err := s.SMB.EnableUpload(ctx, storage.Key, storage.Server, storage.Share, storage.Subpath); err != nil {
				_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s mount", storageID, imagePath))
				return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось подключить хранилище для записи. Проверьте права SMB."
			}
		}
		if storage.Kind == "nfs" {
			if s.NFS == nil {
				return storageName, imagePresent, http.StatusServiceUnavailable, "Служба хранилищ недоступна"
			}
			if err := s.NFS.EnableNFSUpload(ctx, storage.Key, storage.Server, storage.ExportPath, storage.NFSVersion); err != nil {
				_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s mount", storageID, imagePath))
				return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось подключить хранилище для записи. Проверьте права NFS."
			}
		}
	}
	if err := s.Images.DeleteImage(ctx, storageID, imagePath); err != nil {
		_ = s.Store.Audit(ctx, actorID, "iso.delete", "error", fmt.Sprintf("%d %s storage", storageID, imagePath))
		return storageName, imagePresent, http.StatusServiceUnavailable, "Не удалось удалить ISO. Проверьте доступность хранилища и права на запись."
	}
	delete(dctx.imagesByKey, key)
	if store, ok := s.Store.(interface {
		DeleteImageName(context.Context, int64, string) error
	}); ok {
		_ = store.DeleteImageName(ctx, storageID, imagePath)
	}
	if store, ok := s.Store.(interface {
		DeleteImageInspection(context.Context, int64, string) error
	}); ok {
		_ = store.DeleteImageInspection(ctx, storageID, imagePath)
	}
	s.resolveSystemEventsByKey(ctx,
		fmt.Sprintf("inspect:iso:%d:%s", storageID, imagePath),
		fmt.Sprintf("inspect:boot_wim:%d:%s", storageID, imagePath),
		fmt.Sprintf("inspect:install_wim:%d:%s", storageID, imagePath),
	)
	_ = s.Store.Audit(ctx, actorID, "iso.delete", "ok", fmt.Sprintf("%d %s", storageID, imagePath))
	return storageName, imagePresent, 0, ""
}

func (s *Server) imageDelete(w http.ResponseWriter, r *http.Request) {
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	s.smbMu.Lock()
	defer s.smbMu.Unlock()
	s.nfsMu.Lock()
	defer s.nfsMu.Unlock()
	if s.Images == nil {
		http.Error(w, "Сервис образов недоступен", http.StatusServiceUnavailable)
		return
	}
	storageID, err := strconv.ParseInt(r.FormValue("storage_id"), 10, 64)
	if err != nil || storageID <= 0 {
		http.Error(w, "Неверное хранилище", http.StatusBadRequest)
		return
	}
	imagePath := r.FormValue("path")
	dctx, status, errMsg := s.prepareImageDeleteContext(r.Context())
	if status != 0 {
		http.Error(w, errMsg, status)
		return
	}
	storageName, imagePresent, status, errMsg := s.deleteSingleImageItem(r.Context(), requestInfo(r).User.ID, dctx, storageID, imagePath)
	if status != 0 {
		http.Error(w, errMsg, status)
		return
	}
	target := safeImagesReturnURL(r.PostFormValue("return_to"))
	redirectWithNotice(w, r, target, imageDeletedMessage(imagePath, storageName, imagePresent))
}

func (s *Server) imageDeleteBatch(w http.ResponseWriter, r *http.Request) {
	items, err := parseImageBatchItems(r.PostForm["item"])
	if err != nil {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверный список образов")
		return
	}
	if len(items) == 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Не выбраны образы для удаления")
		return
	}
	selections, err := s.batchImageSelections(r.Context())
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, err.Error())
		return
	}
	for i := range items {
		items[i].expected = selections[items[i].key()]
	}
	actorID := requestInfo(r).User.ID
	s.enqueueBatchDeleteTask(w, r, batchDeleteRequest{
		title: "Пакетное удаление образов", category: "images", total: len(items),
		target:   safeImagesReturnURL(r.PostFormValue("return_to")),
		describe: func(i int) string { return items[i].key() },
		remove: func(ctx context.Context, i int) error {
			return s.removeBatchImage(ctx, actorID, items[i])
		},
	})
}

func (s *Server) removeBatchImage(ctx context.Context, actorID int64, item imageBatchItem) error {
	// Keep new installation references and draft overrides out until the
	// current image and its prepared records have been removed.
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	catalog, unlock, err := s.lockImageStorage(ctx, item.storageID)
	if err != nil {
		return err
	}
	defer unlock()
	dctx, status, message := s.imageDeleteContextFromCatalog(ctx, catalog)
	if status != 0 {
		return errors.New(message)
	}
	key := item.key()
	if item.expected == nil {
		return errors.New("ISO не найден")
	}
	if !matchesImageSelection(dctx.imagesByKey[key], item.expected) {
		return errors.New("Образ изменился после постановки задачи")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, _, status, message = s.deleteSingleImageItem(ctx, actorID, dctx, item.storageID, item.path)
	return batchDeleteError(status, message)
}

// lockImageStorage reloads a managed mount's state after taking its protocol
// lock. Local storage needs neither SMB nor NFS serialization.
func (s *Server) lockImageStorage(ctx context.Context, storageID int64) (images.Catalog, func(), error) {
	catalog, err := s.Images.Catalog(ctx)
	if err != nil {
		return images.Catalog{}, nil, errors.New("Сервис образов недоступен")
	}
	var lock *sync.Mutex
	for _, storage := range catalog.Storages {
		if storage.ID == storageID {
			switch storage.Kind {
			case "smb":
				lock = &s.smbMu
			case "nfs":
				lock = &s.nfsMu
			}
			break
		}
	}
	if lock == nil {
		return catalog, func() {}, nil
	}
	lock.Lock()
	current, err := s.Images.Catalog(ctx)
	if err != nil {
		lock.Unlock()
		return images.Catalog{}, nil, errors.New("Сервис образов недоступен")
	}
	return current, lock.Unlock, nil
}

// imageDeletedMessage names the deleted ISO and the storage it was removed from.
func imageDeletedMessage(imagePath, storageName string, present bool) string {
	if !present {
		return fmt.Sprintf("Запись образа «%s» удалена из библиотеки", imagePath)
	}
	if storageName == "" {
		return fmt.Sprintf("ISO «%s» удалён", imagePath)
	}
	return fmt.Sprintf("ISO «%s» удалён из хранилища «%s»", imagePath, storageName)
}

//go:embed image_delete.js
var imageDeleteJS []byte

func imageDeleteScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(imageDeleteJS)
}
