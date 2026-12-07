package control

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"omb/internal/agent"
	"omb/internal/localstorage"
)

type DataRelocateAPI interface {
	RelocateInfo(context.Context) (agent.DataRelocateInfo, error)
	StartRelocate(context.Context, string) (localstorage.RelocateStatus, error)
	CleanupOldBackup(context.Context) error
}

func (s *Server) dataRelocateAPI() DataRelocateAPI {
	if s.DataRelocate != nil {
		return s.DataRelocate
	}
	if s.Agent != nil {
		return s.Agent
	}
	return nil
}

func (s *Server) apiRelocateInfo(w http.ResponseWriter, r *http.Request) {
	api := s.dataRelocateAPI()
	if api == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(agent.DataRelocateInfo{Candidates: []agent.RelocateDiskCandidate{}})
		return
	}
	info, err := api.RelocateInfo(r.Context())
	if err != nil {
		http.Error(w, "Не удалось получить сведения о переносе данных", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(info)
}

func (s *Server) storagesRelocateStart(w http.ResponseWriter, r *http.Request) {
	api := s.dataRelocateAPI()
	if api == nil {
		http.Error(w, "Служба агента недоступна", http.StatusServiceUnavailable)
		return
	}
	info := requestInfo(r)
	if status, msg := s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:        "storage.data_relocate",
		RequireAck:    true,
		KeycloakToken: "RELOCATE",
	}); status != 0 {
		http.Error(w, msg, status)
		return
	}
	targetDir := strings.TrimSpace(r.FormValue("target_dir"))
	if targetDir == "" {
		http.Error(w, "Укажите целевой каталог для переноса данных", http.StatusBadRequest)
		return
	}
	st, err := api.StartRelocate(r.Context(), targetDir)
	if err != nil {
		_ = s.Store.Audit(r.Context(), info.User.ID, "storage.data_relocate", "error", targetDir+": "+err.Error())
		http.Error(w, "Не удалось запустить перенос данных: "+err.Error(), http.StatusBadRequest)
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "storage.data_relocate", "ok", targetDir)
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":     true,
			"status": st,
		})
		return
	}
	http.Redirect(w, r, "/storages", http.StatusSeeOther)
}

func (s *Server) storagesRelocateCleanupOld(w http.ResponseWriter, r *http.Request) {
	api := s.dataRelocateAPI()
	if api == nil {
		http.Error(w, "Служба агента недоступна", http.StatusServiceUnavailable)
		return
	}
	info := requestInfo(r)
	if status, msg := s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:        "storage.data_cleanup",
		RequireAck:    false,
		KeycloakToken: "CLEANUP",
	}); status != 0 {
		http.Error(w, msg, status)
		return
	}
	if err := api.CleanupOldBackup(r.Context()); err != nil {
		_ = s.Store.Audit(r.Context(), info.User.ID, "storage.data_cleanup", "error", err.Error())
		http.Error(w, "Не удалось удалить прежнюю копию данных: "+err.Error(), http.StatusBadRequest)
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "storage.data_cleanup", "ok", "cleaned up previous relocation backup")
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":       true,
			"redirect": "/storages",
		})
		return
	}
	http.Redirect(w, r, "/storages", http.StatusSeeOther)
}
