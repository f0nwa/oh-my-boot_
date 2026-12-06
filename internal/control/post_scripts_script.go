package control

import (
	_ "embed"
	"net/http"
)

//go:embed post_scripts.js
var postScriptsJS []byte

func postScriptsScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(postScriptsJS)
}
