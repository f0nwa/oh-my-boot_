package control

import (
	"encoding/json"
	"errors"
	"net/http"
)

func writeOperationsSnapshot(w http.ResponseWriter, snapshot OperationsSnapshot) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(snapshot)
}

func (s *Server) apiOperations(w http.ResponseWriter, r *http.Request) {
	user := requestInfo(r).User
	writeOperationsSnapshot(w, s.ops().Snapshot(user.Role, normalizeLanguage(user.Language)))
}

func (s *Server) apiOperationCancel(w http.ResponseWriter, r *http.Request) {
	user := requestInfo(r).User
	lang := normalizeLanguage(user.Language)
	w.Header().Set("Cache-Control", "no-store")
	err := s.ops().cancel(r.Context(), user, r.PathValue("id"))
	switch {
	case err == nil:
		writeOperationsSnapshot(w, s.ops().Snapshot(user.Role, lang))
	case errors.Is(err, errOperationForbidden):
		writeJSONError(w, http.StatusForbidden, translate(lang, "Доступ запрещён"))
	case errors.Is(err, errOperationNotFound):
		writeJSONError(w, http.StatusNotFound, translate(lang, "Операция не найдена"))
	case errors.Is(err, errOperationConflict):
		writeJSONError(w, http.StatusConflict, translate(lang, "Операцию нельзя отменить"))
	default:
		writeJSONError(w, http.StatusServiceUnavailable, translate(lang, "Сервис операции недоступен"))
	}
}
