package ombcli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/agent"
)

func TestSambaReloadRequiresRoot(t *testing.T) {
	app := &App{
		Lang: "ru",
		Euid: func() int { return 1000 },
	}
	err := app.SambaReload(context.Background())
	if err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("expected root error, got %v", err)
	}
}

func TestSambaReloadCallsAgentAndPrintsResult(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "omb-smb-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	sockPath := filepath.Join(root, "run", "omb", "agent.sock")
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/local-smb/reload" {
				http.Error(w, "unexpected", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(agent.LocalSMBReloadResult{
				Included: []string{"/etc/samba/omb-custom.d/10-win.conf"},
				Warnings: []string{"99-bad.conf: forbidden section [ombwinpe]"},
			})
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	var out bytes.Buffer
	app := &App{
		RootDir: root,
		Lang:    "ru",
		Out:     &out,
		ErrOut:  &out,
		Euid:    func() int { return 0 },
	}
	if err := app.SambaReload(context.Background()); err != nil {
		t.Fatalf("SambaReload failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "/etc/samba/omb-custom.d/10-win.conf") {
		t.Fatalf("expected included path in output, got:\n%s", got)
	}
	if !strings.Contains(got, "99-bad.conf: forbidden section [ombwinpe]") {
		t.Fatalf("expected warning in output, got:\n%s", got)
	}
}
