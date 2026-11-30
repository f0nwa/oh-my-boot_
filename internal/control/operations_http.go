package control

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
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

func requestWantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json") ||
		r.Header.Get("X-Requested-With") == "XMLHttpRequest"
}

func writeFormOperationError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if requestWantsJSON(r) {
		writeJSONError(w, status, translate(normalizeLanguage(requestInfo(r).User.Language), message))
		return
	}
	http.Error(w, message, status)
}

func writeAsyncAccepted(w http.ResponseWriter, r *http.Request, target, message, id string, center *OperationCenter) {
	actor := requestInfo(r).User
	lang := normalizeLanguage(actor.Language)
	if !requestWantsJSON(r) {
		redirectWithNotice(w, r, target, translate(lang, message))
		return
	}
	snapshot := center.Snapshot(actor.Role, lang)
	operation := Operation{ID: id}
	for _, item := range snapshot.Items {
		if item.ID == id {
			operation = item
			break
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", noticeLocation(target, translate(lang, message)))
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(struct {
		Operation Operation          `json:"operation"`
		Snapshot  OperationsSnapshot `json:"snapshot"`
	}{Operation: operation, Snapshot: snapshot})
}

//go:embed operations.js
var operationsJS []byte

func operationsScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(operationsJS)
}

//go:embed operation_forms.js
var operationFormsJS []byte

func operationFormsScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(operationFormsJS)
}
