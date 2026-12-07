package control

import (
	_ "embed"
	"net/http"
)

//go:embed admin_confirm.js
var adminConfirmJS []byte

func adminConfirmScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(adminConfirmJS)
}
