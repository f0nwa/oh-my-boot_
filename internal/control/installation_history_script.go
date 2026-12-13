package control

import (
	_ "embed"
	"net/http"
)

//go:embed installation_history.js
var installationHistoryJS []byte

func installationHistoryScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(installationHistoryJS)
}
