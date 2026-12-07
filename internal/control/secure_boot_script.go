package control

import (
	_ "embed"
	"net/http"
)

//go:embed secure_boot.js
var secureBootJS []byte

func secureBootScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(secureBootJS)
}
