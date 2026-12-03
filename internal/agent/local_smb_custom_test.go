package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type customSMBRunner struct {
	failOnContent string
	calls         []string
}

func (r *customSMBRunner) Run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if name == "testparm" && len(args) >= 2 && r.failOnContent != "" {
		if raw, err := os.ReadFile(args[len(args)-1]); err == nil && strings.Contains(string(raw), r.failOnContent) {
			return []byte("syntax error"), errors.New("exit status 1")
		}
	}
	return nil, nil
}

func TestLocalSMBManagerIncludesCustomConfDirVariantA(t *testing.T) {
	dir := t.TempDir()
	customDir := filepath.Join(dir, "omb-custom.d")
	os.MkdirAll(customDir, 0o755)

	winConf := filepath.Join(customDir, "10-win.conf")
	os.WriteFile(winConf, []byte("[win]\n   path = /srv/win\n   read only = yes\n   valid users = deploy\n"), 0o644)
	// Forbidden sections and nested includes must be rejected without breaking 10-win.conf
	os.WriteFile(filepath.Join(customDir, "20-bad-global.conf"), []byte("[global]\n   workgroup = HACK\n"), 0o644)
	os.WriteFile(filepath.Join(customDir, "30-bad-winpe.conf"), []byte("[ombwinpe]\n   read only = no\n"), 0o644)
	os.WriteFile(filepath.Join(customDir, "40-bad-include.conf"), []byte("[extra]\n   include = /etc/passwd\n"), 0o644)
	os.WriteFile(filepath.Join(customDir, "50-bad-syntax.conf"), []byte("[broken]\n   BAD_SYNTAX_TOKEN = 1\n"), 0o644)

	netPath := filepath.Join(dir, "network.json")
	os.WriteFile(netPath, []byte(`{"interface":"eth1","subnet":"10.30.0.0/24"}`), 0o600)
	envPath := filepath.Join(dir, "control.env")
	os.WriteFile(envPath, []byte("OMB_CONTROL_LISTEN=192.168.10.135:8443\n"), 0o600)
	smbConf := filepath.Join(dir, "smb.conf")

	runner := &customSMBRunner{failOnContent: "50-bad-syntax.conf"}
	mgr := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      filepath.Join(dir, "usermap.conf"),
		NetworkStatePath: netPath,
		StatePath:        filepath.Join(dir, "local-smb.json"),
		LocalISORoot:     filepath.Join(dir, "iso"),
		CustomConfDir:    customDir,
		ControlEnvPath:   envPath,
		Runner:           runner,
	}

	res, err := mgr.Reload(context.Background())
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if len(res.Included) != 1 || res.Included[0] != winConf {
		t.Fatalf("expected only 10-win.conf included, got %+v", res.Included)
	}
	if len(res.Warnings) != 4 {
		t.Fatalf("expected 4 warnings for rejected files, got %d: %+v", len(res.Warnings), res.Warnings)
	}

	raw, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatal(err)
	}
	conf := string(raw)
	if !strings.Contains(conf, "interfaces = lo eth1 192.168.10.135\n") {
		t.Fatalf("expected management IP in [global] interfaces, got:\n%s", conf)
	}
	if !strings.Contains(conf, "include = "+winConf+"\n") {
		t.Fatalf("expected include line for 10-win.conf, got:\n%s", conf)
	}
	// [global] must NOT have global hosts allow, while [ombwinpe] MUST keep it
	parts := strings.Split(conf, "[ombwinpe]")
	if len(parts) != 2 {
		t.Fatalf("expected [ombwinpe] section in:\n%s", conf)
	}
	if strings.Contains(parts[0], "hosts allow") {
		t.Fatalf("[global] must not restrict hosts allow when custom shares are active:\n%s", parts[0])
	}
	if !strings.Contains(parts[1], "hosts allow = 127.0.0.1 10.30.0.0/24\n") {
		t.Fatalf("[ombwinpe] must keep strict PXE hosts allow:\n%s", parts[1])
	}

	// Verify HTTP POST /local-smb/reload endpoint
	h := HandlerWithLocalSMB(http.NotFoundHandler(), mgr)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/local-smb/reload", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /local-smb/reload = %d: %s", rec.Code, rec.Body.String())
	}
	var httpRes LocalSMBReloadResult
	if err := json.Unmarshal(rec.Body.Bytes(), &httpRes); err != nil {
		t.Fatal(err)
	}
	if len(httpRes.Included) != 1 || len(httpRes.Warnings) != 4 {
		t.Fatalf("unexpected HTTP reload result: %+v", httpRes)
	}
}
