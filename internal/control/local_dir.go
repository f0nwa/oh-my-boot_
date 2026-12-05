package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"omb/internal/agent"
	"omb/internal/images"
	"omb/internal/localstorage"
)

func newLocalDirKey() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "ld_" + hex.EncodeToString(buf), nil
}

func deriveLocalDirName(hostPath, requested string) string {
	name := strings.TrimSpace(requested)
	if name != "" {
		return name
	}
	base := filepath.Base(filepath.Clean(hostPath))
	if base != "" && base != "/" && base != "." {
		return base
	}
	return hostPath
}

func (s *Server) apiLocalDisks(w http.ResponseWriter, r *http.Request) {
	if s.LocalMounts == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(agent.LocalDisksResponse{Disks: []localstorage.MountedDisk{}})
		return
	}
	resp, err := s.LocalMounts.LocalDisks(r.Context())
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(agent.LocalDisksResponse{Disks: []localstorage.MountedDisk{}})
		return
	}
	if resp.Disks == nil {
		resp.Disks = []localstorage.MountedDisk{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) imagesLocalDirCreate(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil || s.LocalMounts == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Служба хранилищ недоступна")
		return
	}
	rawPath := strings.TrimSpace(r.FormValue("host_path"))
	if rawPath == "" || !filepath.IsAbs(rawPath) {
		writeFormOperationError(w, r, http.StatusBadRequest, "Укажите абсолютный путь к каталогу на сервере")
		return
	}
	name := deriveLocalDirName(rawPath, r.FormValue("name"))
	if utf8.RuneCountInString(name) > 120 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Название хранилища слишком длинное")
		return
	}
	createIfMissing := r.FormValue("create_if_missing") == "on" || r.FormValue("create_if_missing") == "1" || r.FormValue("create_if_missing") == "true"

	key, err := newLocalDirKey()
	if err != nil {
		writeFormOperationError(w, r, http.StatusInternalServerError, "Ошибка")
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueStorageConnection(w, r, "local_dir", name, "storage:create:"+name, func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
		s.localDirMu.Lock()
		defer s.localDirMu.Unlock()
		if err := ctx.Err(); err != nil {
			return TaskResult{}, err
		}
		progress.SetStage("connect", "Подключение локальной папки")
		res, err := s.LocalMounts.MountLocalDir(ctx, agent.LocalMountRequest{
			Key:             key,
			HostPath:        rawPath,
			CreateIfMissing: createIfMissing,
		})
		if err != nil {
			_ = s.Store.Audit(ctx, actorID, "storage.local_dir.add", "error", rawPath)
			return TaskResult{}, errors.New(err.Error())
		}
		st, err := s.Images.CreateLocalDir(ctx, images.LocalDirStorageInput{
			Name:           name,
			Key:            key,
			Root:           res.MountTarget,
			HostPath:       filepath.Clean(rawPath),
			MountPoint:     res.MountPoint,
			FSType:         res.FSType,
			UploadsEnabled: res.Writable,
		})
		if err != nil {
			_ = s.LocalMounts.RemoveLocalDir(ctx, key)
			_ = s.Store.Audit(ctx, actorID, "storage.local_dir.add", "error", rawPath)
			return TaskResult{}, errors.New("Не удалось зарегистрировать хранилище (возможно, название уже занято)")
		}
		return s.scanConnectedStorage(ctx, progress, actorID, "storage.local_dir.add", st)
	})
}

func (s *Server) imagesLocalDirRemove(w http.ResponseWriter, r *http.Request) {
	s.localDirMu.Lock()
	defer s.localDirMu.Unlock()
	if s.LocalMounts == nil || s.Images == nil {
		http.Error(w, "Служба хранилищ недоступна", http.StatusServiceUnavailable)
		return
	}
	storage, _, storageErr := s.managedStorage(r.Context(), r.PathValue("id"), "local_dir")
	if storageErr != nil {
		http.Error(w, "Хранилище не найдено", http.StatusNotFound)
		return
	}
	if status, msg := s.verifyAdminConfirm(r, requestInfo(r), adminConfirmOptions{
		Action:        "local_dir.remove",
		KeycloakToken: storage.Name,
	}); status != 0 {
		http.Error(w, msg, status)
		return
	}
	if storage.State == "scanning" {
		http.Error(w, "Дождитесь завершения сканирования", http.StatusConflict)
		return
	}
	profiles, err := s.Store.WindowsProfiles(r.Context())
	if err != nil {
		http.Error(w, "Не удалось проверить профили ISO", http.StatusServiceUnavailable)
		return
	}
	for _, profile := range profiles {
		if profile.StorageID == storage.ID {
			http.Error(w, "Хранилище используется профилем Windows ISO", http.StatusConflict)
			return
		}
	}
	installations, err := s.Store.Installations(r.Context())
	if err != nil {
		http.Error(w, "Не удалось проверить загрузки", http.StatusServiceUnavailable)
		return
	}
	activeProfiles := make(map[int64]bool)
	for _, inst := range installations {
		if inst.BootProfileID > 0 {
			activeProfiles[inst.BootProfileID] = true
		}
	}
	bootProfiles, err := s.Store.BootProfiles(r.Context())
	if err != nil {
		http.Error(w, "Не удалось проверить профили загрузки", http.StatusServiceUnavailable)
		return
	}
	for _, bp := range bootProfiles {
		if (bp.Kind == BootProfileUbuntuISO || bp.Kind == BootProfileUbuntuBuiltin) && bp.UbuntuStorageID == storage.ID && activeProfiles[bp.ID] {
			http.Error(w, "Хранилище используется действующей загрузкой Ubuntu", http.StatusConflict)
			return
		}
	}
	if err := s.LocalMounts.RemoveLocalDir(r.Context(), storage.Key); err != nil {
		s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "storage.local_dir.delete", "error", storage.ID)
		http.Error(w, "Не удалось отключить локальную папку. Повторите удаление.", http.StatusServiceUnavailable)
		return
	}
	if err := s.Images.DeleteLocalDir(r.Context(), storage.ID); err != nil {
		s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "storage.local_dir.delete", "error", storage.ID)
		http.Error(w, "Подключение снято, но запись не удалена. Повторите удаление.", http.StatusServiceUnavailable)
		return
	}
	s.resolveStorageSystemEvents(r.Context(), storage.ID)
	s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "storage.local_dir.delete", "ok", storage.ID)
	http.Redirect(w, r, "/storages?message="+url.QueryEscape(fmt.Sprintf("Хранилище «%s» удалено", storage.Name)), http.StatusSeeOther)
}
