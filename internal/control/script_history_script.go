package control

import (
	_ "embed"
	"net/http"
)

//go:embed script_history.js
var scriptHistoryJS []byte

func scriptHistoryScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(scriptHistoryJS)
}
