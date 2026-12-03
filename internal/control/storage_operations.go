package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"omb/internal/images"
	"omb/internal/nfsstorage"
	"omb/internal/smbstorage"
)

func (s *Server) managedStorage(ctx context.Context, idText, kind string) (images.Storage, int, error) {
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		return images.Storage{}, http.StatusNotFound, errors.New("Хранилище не найдено")
	}
	if s.Images == nil {
		return images.Storage{}, http.StatusServiceUnavailable, errors.New("Служба хранилищ недоступна")
	}
	catalog, err := s.Images.Catalog(ctx)
	if err != nil {
		return images.Storage{}, http.StatusServiceUnavailable, errors.New("Служба хранилищ недоступна")
	}
	for _, st := range catalog.Storages {
		if st.ID != id || st.Kind != kind {
			continue
		}
		switch kind {
		case "smb":
			err = smbstorage.Validate(st.Key, st.Server, st.Share, st.Subpath)
		case "nfs":
			err = nfsstorage.Validate(st.Key, st.Server, st.ExportPath, st.NFSVersion)
		}
		if err == nil {
			return st, 0, nil
		}
		break
	}
	return images.Storage{}, http.StatusNotFound, errors.New("Хранилище не найдено")
}

func (s *Server) storageForRetry(ctx context.Context, id, kind string) (images.Storage, int, error) {
	st, status, err := s.managedStorage(ctx, id, kind)
	if err != nil {
		return images.Storage{}, status, err
	}
	if st.State == "scanning" {
		return images.Storage{}, http.StatusConflict, errors.New("Дождитесь завершения сканирования")
	}
	if s.countActiveDrainClients(ctx).byStorage[st.ID] > 0 {
		return images.Storage{}, http.StatusConflict, errors.New("Нельзя переподключить хранилище: сейчас идёт установка на клиентах. Дождитесь завершения или включите режим обслуживания.")
	}
	return st, 0, nil
}

func storageConnectionEventKey(storageID int64) string {
	return "task:storage:connect:" + strconv.FormatInt(storageID, 10)
}

func (s *Server) enqueueStorageConnection(w http.ResponseWriter, r *http.Request, kind, name, dedup string, run func(context.Context, *TaskProgress) (TaskResult, error)) {
	center := s.ops()
	actor := requestInfo(r).User
	title, message := "Подключение SMB-хранилища", "Подключение SMB запущено в фоне"
	perm := kind
	if kind == "nfs" {
		title, message = "Подключение NFS-хранилища", "Подключение NFS запущено в фоне"
	} else if kind == "local_dir" {
		title, message = "Подключение локальной папки", "Подключение локальной папки запущено в фоне"
		perm = "admin"
	}
	id, duplicate, err := center.runner.Enqueue(TaskRequest{
		Lane: "storage", DedupKey: dedup, Kind: "storage_connect", Category: "storages",
		Title: title, Object: name, Author: actor.Username, Permission: perm, Cancelable: true,
		EventLink: "/storages",
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			result, err := run(ctx, progress)
			center.NotifyExternal()
			return result, err
		},
	})
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось поставить операцию в очередь")
		return
	}
	if duplicate {
		writeFormOperationError(w, r, http.StatusConflict, "Хранилище уже подключается")
		return
	}
	writeAsyncAccepted(w, r, "/storages", message, id, center)
}

func (s *Server) auditManagedStorage(ctx context.Context, actorID int64, action, result string, storageID int64) {
	_ = s.Store.Audit(ctx, actorID, action, result, strconv.FormatInt(storageID, 10))
}

func (s *Server) storageConnectionFailure(ctx context.Context, progress *TaskProgress, actorID int64, st images.Storage, action, result, message string, mark func(context.Context, int64) error) (TaskResult, error) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = mark(saveCtx, st.ID)
	s.auditManagedStorage(saveCtx, actorID, action, result, st.ID)
	// Record the incident before releasing the mount lock so removal can resolve it.
	s.recordSystemEvent(saveCtx, SystemEvent{
		Severity: "error", Category: "task", SourceKey: storageConnectionEventKey(st.ID),
		Title: fmt.Sprintf("Хранилище «%s» недоступно", st.Name), Detail: message, Link: "/storages",
	})
	progress.MarkEventLogged()
	return TaskResult{}, errors.New(message)
}

func (s *Server) scanConnectedStorage(ctx context.Context, progress *TaskProgress, actorID int64, action string, st images.Storage) (TaskResult, error) {
	progress.SetStage("scan", "Запуск сканирования образов")
	if err := s.Images.Scan(ctx, st.ID); err != nil {
		mark := s.Images.MarkSMBScanError
		message := "SMB подключено, но поиск ISO не запущен. Повторите обновление на странице образов."
		if st.Kind == "nfs" {
			mark = s.Images.MarkNFSScanError
			message = "NFS подключено, но поиск ISO не запущен. Повторите обновление на странице образов."
		}
		return s.storageConnectionFailure(ctx, progress, actorID, st, action, "scan-error", message, mark)
	}
	s.auditManagedStorage(ctx, actorID, action, "ok", st.ID)
	s.resolveSystemEventsByKey(ctx, storageConnectionEventKey(st.ID))
	return TaskResult{
		Detail: fmt.Sprintf("Хранилище «%s» подключено. Сканирование запущено.", st.Name),
		Meta:   map[string]string{"storage_id": strconv.FormatInt(st.ID, 10)},
	}, nil
}
