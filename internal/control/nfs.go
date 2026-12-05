package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"omb/internal/images"
	"omb/internal/nfsstorage"
)

func newNFSKey() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Server) imagesNFSCreate(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil || s.NFS == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Служба хранилищ недоступна")
		return
	}
	key, err := newNFSKey()
	if err != nil {
		writeFormOperationError(w, r, http.StatusInternalServerError, "Ошибка")
		return
	}
	server := strings.TrimSpace(r.FormValue("server"))
	exportPath, err := nfsstorage.NormalizeExportPath(r.FormValue("export_path"))
	if err != nil {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверный путь NFS")
		return
	}
	version := strings.TrimSpace(r.FormValue("version"))
	if version == "" {
		version = "4.1"
	}
	source := nfsstorage.Source(server, exportPath)
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = source
	}
	if len(name) > 120 || nfsstorage.Validate(key, server, exportPath, version) != nil {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверные параметры NFS")
		return
	}
	input := images.NFSStorageInput{Name: name, Key: key, Server: server, ExportPath: exportPath, Version: version}
	actorID := requestInfo(r).User.ID
	s.enqueueStorageConnection(w, r, "nfs", name, "storage:create:"+name, func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
		s.nfsMu.Lock()
		defer s.nfsMu.Unlock()
		if err := ctx.Err(); err != nil {
			return TaskResult{}, err
		}
		st, err := s.Images.CreateNFS(ctx, input)
		if err != nil {
			return TaskResult{}, errors.New("Не удалось добавить хранилище")
		}
		return s.connectNFS(ctx, progress, actorID, st, true)
	})
}

func (s *Server) imagesNFSRetry(w http.ResponseWriter, r *http.Request) {
	if s.NFS == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Служба хранилищ недоступна")
		return
	}
	id := r.PathValue("id")
	st, status, err := s.storageForRetry(r.Context(), id, "nfs")
	if err != nil {
		writeFormOperationError(w, r, status, err.Error())
		return
	}
	version := strings.TrimSpace(r.FormValue("version"))
	if version != "" && version != "4.1" && version != "3" {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверная версия NFS")
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueStorageConnection(w, r, "nfs", st.Name, "storage:connect:"+strconv.FormatInt(st.ID, 10), func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
		s.nfsMu.Lock()
		defer s.nfsMu.Unlock()
		current, status, err := s.storageForRetry(ctx, id, "nfs")
		if err != nil {
			if status == http.StatusNotFound {
				progress.MarkEventLogged()
			}
			return TaskResult{}, err
		}
		if current.Key != st.Key {
			progress.MarkEventLogged()
			return TaskResult{}, errors.New("Хранилище не найдено")
		}
		if version != "" && version != current.NFSVersion {
			if err := s.Images.UpdateNFSVersion(ctx, current.ID, version); err != nil {
				return TaskResult{}, errors.New("Не удалось обновить версию NFS")
			}
			current.NFSVersion = version
		}
		return s.connectNFS(ctx, progress, actorID, current, false)
	})
}

func (s *Server) connectNFS(ctx context.Context, progress *TaskProgress, actorID int64, st images.Storage, create bool) (TaskResult, error) {
	action := "nfs.retry"
	mountError := "Не удалось подключить NFS. Проверьте адрес и параметры."
	if create {
		action, mountError = "nfs.create", "Не удалось подключить NFS. Хранилище сохранено для повторной попытки."
	}
	progress.SetStage("connect", "Подключение NFS-хранилища")
	writable, err := s.NFS.MountNFS(ctx, st.Key, st.Server, st.ExportPath, st.NFSVersion)
	if err != nil {
		return s.storageConnectionFailure(ctx, progress, actorID, st, action, "error", mountError, s.Images.MarkNFSError)
	}
	if !create || writable {
		if err := s.Images.SetNFSUploads(ctx, st.ID, writable); err != nil {
			return s.storageConnectionFailure(ctx, progress, actorID, st, action, "error", "Не удалось сохранить права записи NFS", s.Images.MarkNFSError)
		}
	}
	return s.scanConnectedStorage(ctx, progress, actorID, action, st)
}

func (s *Server) imagesNFSRemove(w http.ResponseWriter, r *http.Request) {
	s.nfsMu.Lock()
	defer s.nfsMu.Unlock()
	if s.NFS == nil {
		http.Error(w, "Служба хранилищ недоступна", http.StatusServiceUnavailable)
		return
	}
	storage, _, storageErr := s.managedStorage(r.Context(), r.PathValue("id"), "nfs")
	if storageErr != nil {
		http.Error(w, "Хранилище не найдено", http.StatusNotFound)
		return
	}
	if status, msg := s.verifyAdminConfirm(r, requestInfo(r), adminConfirmOptions{
		Action:        "nfs.remove",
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
	if err := s.NFS.RemoveNFS(r.Context(), storage.Key); err != nil {
		s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "nfs.remove", "error", storage.ID)
		http.Error(w, "Не удалось отключить NFS. Запись сохранена для повторной попытки.", http.StatusServiceUnavailable)
		return
	}
	if err := s.Images.DeleteNFS(r.Context(), storage.ID); err != nil {
		s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "nfs.remove", "error", storage.ID)
		http.Error(w, "Подключение снято, но запись не удалена. Повторите удаление.", http.StatusServiceUnavailable)
		return
	}
	s.resolveStorageSystemEvents(r.Context(), storage.ID)
	s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "nfs.remove", "ok", storage.ID)
	http.Redirect(w, r, "/storages?message="+url.QueryEscape(fmt.Sprintf("Хранилище «%s» удалено", storage.Name)), http.StatusSeeOther)
}
