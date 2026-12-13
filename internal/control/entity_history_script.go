package control

import (
	_ "embed"
	"net/http"
)

//go:embed entity_history.js
var entityHistoryJS []byte

func entityHistoryScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(entityHistoryJS)
}
