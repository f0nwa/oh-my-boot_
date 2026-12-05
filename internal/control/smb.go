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

	"omb/internal/agent"
	"omb/internal/images"
	"omb/internal/smbstorage"
)

type smbAccountsAPI interface {
	SMBAccounts(ctx context.Context) (map[string]agent.SMBAccountInfo, error)
}

func (s *Server) smbAccounts(ctx context.Context) map[string]agent.SMBAccountInfo {
	if api, ok := s.SMB.(smbAccountsAPI); ok && api != nil {
		if accounts, err := api.SMBAccounts(ctx); err == nil {
			return accounts
		}
	}
	if s.Agent != nil {
		if accounts, err := s.Agent.SMBAccounts(ctx); err == nil {
			return accounts
		}
	}
	return nil
}

func newSMBKey() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func smbConnectionSource(server, share, subpath string) string {
	source := "//" + server + "/" + share
	if subpath != "" {
		source += "/" + subpath
	}
	return source
}

func (s *Server) imagesSMBCreate(w http.ResponseWriter, r *http.Request) {
	if s.Images == nil || s.SMB == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Служба хранилищ недоступна")
		return
	}
	key, err := newSMBKey()
	if err != nil {
		writeFormOperationError(w, r, http.StatusInternalServerError, "Ошибка")
		return
	}
	server, share, subpath, err := smbstorage.ParsePath(r.FormValue("path"))
	if err != nil {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверный путь SMB")
		return
	}
	source := smbConnectionSource(server, share, subpath)
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = source
	}
	input := images.ManagedStorageInput{Name: name, Key: key, Server: server, Share: share, Subpath: subpath}
	username, password, domain := r.FormValue("username"), r.FormValue("password"), r.FormValue("domain")
	if len(name) > 120 || smbstorage.Validate(key, server, share, subpath) != nil || !validSMBFormCredential(username, false) || !validSMBFormCredential(password, false) || !validSMBFormCredential(domain, true) {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверные параметры SMB")
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueStorageConnection(w, r, "smb", name, "storage:create:"+name, func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		if err := ctx.Err(); err != nil {
			return TaskResult{}, err
		}
		st, err := s.Images.CreateSMB(ctx, input)
		if err != nil {
			return TaskResult{}, errors.New("Не удалось добавить хранилище")
		}
		return s.connectSMB(ctx, progress, actorID, st, username, password, domain, true)
	})
}

func (s *Server) imagesSMBRetry(w http.ResponseWriter, r *http.Request) {
	if s.SMB == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Служба хранилищ недоступна")
		return
	}
	id := r.PathValue("id")
	st, status, err := s.storageForRetry(r.Context(), id, "smb")
	if err != nil {
		writeFormOperationError(w, r, status, err.Error())
		return
	}
	username, password, domain := r.FormValue("username"), r.FormValue("password"), r.FormValue("domain")
	if !validSMBFormCredential(username, false) || !validSMBFormCredential(password, false) || !validSMBFormCredential(domain, true) {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверные учётные данные")
		return
	}
	actorID := requestInfo(r).User.ID
	s.enqueueStorageConnection(w, r, "smb", st.Name, "storage:connect:"+strconv.FormatInt(st.ID, 10), func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
		s.smbMu.Lock()
		defer s.smbMu.Unlock()
		current, status, err := s.storageForRetry(ctx, id, "smb")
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
		return s.connectSMB(ctx, progress, actorID, current, username, password, domain, false)
	})
}

func (s *Server) connectSMB(ctx context.Context, progress *TaskProgress, actorID int64, st images.Storage, username, password, domain string, create bool) (TaskResult, error) {
	action := "smb.retry"
	mountError := "Не удалось подключить SMB. Проверьте адрес и учётные данные."
	if create {
		action, mountError = "smb.create", "Не удалось подключить SMB. Хранилище сохранено для повторной попытки."
	}
	progress.SetStage("connect", "Подключение SMB-хранилища")
	if err := s.SMB.Mount(ctx, st.Key, st.Server, st.Share, st.Subpath, username, password, domain); err != nil {
		return s.storageConnectionFailure(ctx, progress, actorID, st, action, "error", mountError, s.Images.MarkSMBError)
	}
	progress.SetStage("write_access", "Проверка прав записи")
	if err := s.SMB.EnableUpload(ctx, st.Key, st.Server, st.Share, st.Subpath); err != nil {
		return s.storageConnectionFailure(ctx, progress, actorID, st, action, "error", "SMB подключено для чтения, но проверка записи не пройдена. Учётной записи нужны права чтения и записи.", s.Images.MarkSMBError)
	}
	return s.scanConnectedStorage(ctx, progress, actorID, action, st)
}

func (s *Server) imagesSMBRemove(w http.ResponseWriter, r *http.Request) {
	s.smbMu.Lock()
	defer s.smbMu.Unlock()
	if s.SMB == nil {
		http.Error(w, "Служба хранилищ недоступна", http.StatusServiceUnavailable)
		return
	}
	storage, _, storageErr := s.managedStorage(r.Context(), r.PathValue("id"), "smb")
	if storageErr != nil {
		http.Error(w, "Хранилище не найдено", http.StatusNotFound)
		return
	}
	if status, msg := s.verifyAdminConfirm(r, requestInfo(r), adminConfirmOptions{
		Action:        "smb.remove",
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
	if err := s.SMB.Remove(r.Context(), storage.Key); err != nil {
		s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "smb.remove", "error", storage.ID)
		http.Error(w, "Не удалось отключить SMB. Запись сохранена для повторной попытки.", http.StatusServiceUnavailable)
		return
	}
	if err := s.Images.DeleteSMB(r.Context(), storage.ID); err != nil {
		s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "smb.remove", "error", storage.ID)
		http.Error(w, "Подключение снято, но запись не удалена. Повторите удаление.", http.StatusServiceUnavailable)
		return
	}
	s.resolveStorageSystemEvents(r.Context(), storage.ID)
	s.auditManagedStorage(r.Context(), requestInfo(r).User.ID, "smb.remove", "ok", storage.ID)
	http.Redirect(w, r, "/storages?message="+url.QueryEscape(fmt.Sprintf("Хранилище «%s» удалено", storage.Name)), http.StatusSeeOther)
}

func validSMBFormCredential(value string, optional bool) bool {
	if value == "" {
		return optional
	}
	return len(value) <= 1024 && !strings.HasPrefix(value, " ") && !strings.ContainsAny(value, "\x00\r\n")
}
