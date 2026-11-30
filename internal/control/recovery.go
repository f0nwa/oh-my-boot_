package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"omb/internal/agent"
	"omb/internal/images"
)

// StorageRecoveryAPI reads and changes Agent's automatic storage recovery.
type StorageRecoveryAPI interface {
	StorageRecoveryStatus(context.Context) (agent.RecoveryStatus, error)
	SetStorageRecovery(context.Context, agent.RecoveryConfig) (agent.RecoveryStatus, error)
	RunStorageRecovery(context.Context) (agent.RecoveryStatus, error)
}

func (c *AgentClient) StorageRecoveryStatus(ctx context.Context) (agent.RecoveryStatus, error) {
	var status agent.RecoveryStatus
	err := localCall(ctx, c.http, "GET", "/storage-recovery", nil, &status)
	return status, err
}

func (c *AgentClient) SetStorageRecovery(ctx context.Context, cfg agent.RecoveryConfig) (agent.RecoveryStatus, error) {
	var status agent.RecoveryStatus
	body, err := json.Marshal(cfg)
	if err != nil {
		return status, err
	}
	err = localCall(ctx, c.http, "PUT", "/storage-recovery", body, &status)
	return status, err
}

func (c *AgentClient) RunStorageRecovery(ctx context.Context) (agent.RecoveryStatus, error) {
	var status agent.RecoveryStatus
	err := localCall(ctx, c.http, "POST", "/storage-recovery/run", nil, &status)
	return status, err
}

// loadStorageRecovery fills the recovery block of the Images page.
func (s *Server) loadStorageRecovery(ctx context.Context, data *pageData) {
	if s.StorageRecovery == nil {
		data.RecoveryError = "Состояние восстановления недоступно"
		return
	}
	status, err := s.StorageRecovery.StorageRecoveryStatus(ctx)
	if err != nil {
		data.RecoveryError = "Состояние восстановления недоступно"
		return
	}
	data.Recovery = &status
	data.RecoveryMinutes = max(1, status.IntervalSeconds/60)

	data.HashIndexEnabled = true
	data.HashIndexRateMBps = 50
	if s.Images != nil {
		if settings, err := s.Images.CatalogSettings(ctx); err == nil {
			data.RescanSettings = &settings
			data.RescanMinutes = settings.RescanIntervalMinutes
			data.HashIndexEnabled = settings.HashIndexEnabled
			data.HashIndexRateMBps = settings.HashIndexRateMBps
		}
	}
	if data.RescanMinutes <= 0 {
		data.RescanMinutes = 30
	}
}

func (s *Server) storageRecoverySettings(w http.ResponseWriter, r *http.Request) {
	if s.StorageRecovery == nil {
		http.Error(w, "Восстановление подключений недоступно", http.StatusServiceUnavailable)
		return
	}
	recMinutesStr := r.FormValue("recovery_interval_minutes")
	if recMinutesStr == "" {
		recMinutesStr = r.FormValue("interval_minutes")
	}
	minutes, err := strconv.Atoi(recMinutesStr)
	if err != nil || minutes < 1 || minutes > 60 {
		http.Error(w, "Интервал должен быть от 1 до 60 минут", http.StatusBadRequest)
		return
	}
	recoveryEnabled := r.FormValue("recovery_enabled") != ""
	if r.FormValue("recovery_enabled") == "" && r.FormValue("enabled") != "" {
		recoveryEnabled = true
	}
	cfg := agent.RecoveryConfig{Enabled: recoveryEnabled, IntervalSeconds: minutes * 60}
	info := requestInfo(r)
	detail := fmt.Sprintf("enabled=%t interval=%ds", cfg.Enabled, cfg.IntervalSeconds)
	if _, err := s.StorageRecovery.SetStorageRecovery(r.Context(), cfg); err != nil {
		_ = s.Store.Audit(r.Context(), info.User.ID, "storage-recovery.update", "error", detail)
		http.Error(w, "Не удалось сохранить настройки восстановления", http.StatusServiceUnavailable)
		return
	}

	hasRescan := r.Form.Has("rescan_interval_minutes") || r.Form.Has("rescan_enabled")
	hasHash := r.Form.Has("hash_index_rate_mbps") || r.Form.Has("hash_index_enabled")
	if s.Images != nil && (hasRescan || hasHash) {
		current, err := s.Images.CatalogSettings(r.Context())
		if err != nil {
			current = images.DefaultCatalogSettings()
		}
		rescanCfg := current
		if hasRescan {
			rescanMinStr := r.FormValue("rescan_interval_minutes")
			rescanMin, err := strconv.Atoi(rescanMinStr)
			if err != nil || rescanMin < 1 || rescanMin > 1440 {
				http.Error(w, "Интервал сканирования должен быть от 1 до 1440 минут", http.StatusBadRequest)
				return
			}
			rescanCfg.RescanEnabled = r.FormValue("rescan_enabled") != ""
			rescanCfg.RescanIntervalMinutes = rescanMin
		}
		if hasHash {
			rateStr := r.FormValue("hash_index_rate_mbps")
			rateMBps, err := strconv.Atoi(rateStr)
			if err != nil || rateMBps < 0 || rateMBps > 1000 {
				http.Error(w, "Лимит скорости индексации должен быть от 0 до 1000 МБ/с", http.StatusBadRequest)
				return
			}
			rescanCfg.HashIndexEnabled = r.FormValue("hash_index_enabled") != ""
			rescanCfg.HashIndexRateMBps = rateMBps
		}
		if _, err := s.Images.SetCatalogSettings(r.Context(), rescanCfg); err != nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, "storage-recovery.update", "error", detail+" rescan=error")
			http.Error(w, "Не удалось сохранить настройки сканирования ISO", http.StatusServiceUnavailable)
			return
		}
		if hasRescan {
			detail += fmt.Sprintf(" rescan_enabled=%t rescan_interval=%dm", rescanCfg.RescanEnabled, rescanCfg.RescanIntervalMinutes)
		}
		if hasHash {
			s.ops().NotifyExternal()
			detail += fmt.Sprintf(" hash_index_enabled=%t hash_index_rate=%dMBps", rescanCfg.HashIndexEnabled, rescanCfg.HashIndexRateMBps)
		}
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "storage-recovery.update", "ok", detail)
	http.Redirect(w, r, "/storages?message=Настройки+фоновых+задач+сохранены", http.StatusSeeOther)
}

func (s *Server) storageRecoveryRun(w http.ResponseWriter, r *http.Request) {
	if s.StorageRecovery == nil || s.Images == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Восстановление подключений недоступно")
		return
	}
	const eventKey = "task:storage:recovery"
	actor := requestInfo(r).User
	center := s.ops()
	id, _, err := center.runner.Enqueue(TaskRequest{
		Lane: "storage_recovery", DedupKey: "storage:recovery", Kind: "storage_recovery", Category: "storages",
		Title: "Проверка подключений хранилищ", Author: actor.Username, Permission: "smb",
		EventKey: eventKey, EventLink: "/storages",
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			progress.SetStage("recovery", "Проверка подключений хранилищ")
			status, err := s.recoverStorageConnections(ctx)
			center.NotifyExternal()
			if err != nil {
				_ = s.Store.Audit(ctx, actor.ID, "storage-recovery.run", "error", "")
				return TaskResult{}, errors.New("Не удалось выполнить проверку подключений")
			}
			detail := fmt.Sprintf("actions=%d", len(status.Actions))
			if status.LastError != "" {
				_ = s.Store.Audit(ctx, actor.ID, "storage-recovery.run", "error", detail)
				return TaskResult{}, errors.New(status.LastError)
			}
			_ = s.Store.Audit(ctx, actor.ID, "storage-recovery.run", "ok", detail)
			s.resolveSystemEventsByKey(ctx, eventKey)
			return TaskResult{Detail: "Проверка подключений выполнена"}, nil
		},
	})
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось поставить операцию в очередь")
		return
	}
	writeAsyncAccepted(w, r, "/storages", "Проверка подключений запущена в фоне", id, center)
}

func (s *Server) recoverStorageConnections(ctx context.Context) (agent.RecoveryStatus, error) {
	s.smbMu.Lock()
	defer s.smbMu.Unlock()
	s.nfsMu.Lock()
	defer s.nfsMu.Unlock()
	if err := ctx.Err(); err != nil {
		return agent.RecoveryStatus{}, err
	}
	return s.StorageRecovery.RunStorageRecovery(ctx)
}
