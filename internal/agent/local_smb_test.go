package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type fakeCommandCall struct {
	name  string
	args  []string
	input string
}

type fakeLocalSMBRunner struct {
	mu    sync.Mutex
	calls []fakeCommandCall
	runFn func(ctx context.Context, input, name string, args ...string) ([]byte, error)
}

func (f *fakeLocalSMBRunner) Run(ctx context.Context, input, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, fakeCommandCall{
		name:  name,
		args:  append([]string(nil), args...),
		input: input,
	})
	fn := f.runFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, input, name, args...)
	}
	return nil, nil
}

func (f *fakeLocalSMBRunner) findCalls(name string) []fakeCommandCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var matches []fakeCommandCall
	for _, c := range f.calls {
		if c.name == name {
			matches = append(matches, c)
		}
	}
	return matches
}

func (f *fakeLocalSMBRunner) hasCallWithArgs(name string, expectedArgs ...string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.name != name {
			continue
		}
		if len(c.args) != len(expectedArgs) {
			continue
		}
		match := true
		for i, arg := range expectedArgs {
			if c.args[i] != arg {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestLocalSMBManagerDisabledKeepsOmbisosIsolated(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json")

	netJSON := `{
		"mode": "full",
		"interface": "ens19",
		"subnet": "10.30.0.0/24",
		"server_ip": "10.30.0.10"
	}`
	if err := os.WriteFile(netState, []byte(netJSON), 0644); err != nil {
		t.Fatalf("write network state: %v", err)
	}

	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        filepath.Join(dir, "local-smb.json"),
		LocalISORoot:     "/var/lib/omb-images/iso",
		Runner:           runner,
	}

	err := manager.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled: false,
	})
	if err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	content, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	confStr := string(content)

	if !strings.Contains(confStr, "interfaces = lo ens19") {
		t.Errorf("smb.conf missing 'interfaces = lo ens19', got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "deadtime = 5") {
		t.Errorf("smb.conf missing 'deadtime = 5', got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "socket options = TCP_NODELAY SO_KEEPALIVE TCP_KEEPIDLE=60 TCP_KEEPINTVL=15 TCP_KEEPCNT=4") {
		t.Errorf("smb.conf missing TCP keepalive socket options, got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "bind interfaces only = yes") {
		t.Errorf("smb.conf missing 'bind interfaces only = yes'")
	}
	if !strings.Contains(confStr, "hosts allow = 127.0.0.1 10.30.0.0/24") {
		t.Errorf("smb.conf missing global 'hosts allow = 127.0.0.1 10.30.0.0/24'")
	}
	if !strings.Contains(confStr, "[ombwinpe]") {
		t.Errorf("smb.conf missing [ombwinpe] section")
	}
	ombwinpeIdx := strings.Index(confStr, "[ombwinpe]")
	ombwinpeSection := confStr[ombwinpeIdx:]
	if !strings.Contains(ombwinpeSection, "hosts allow = 127.0.0.1 10.30.0.0/24") {
		t.Errorf("[ombwinpe] missing 'hosts allow = 127.0.0.1 10.30.0.0/24'")
	}
	if strings.Contains(confStr, "[iso]") {
		t.Errorf("smb.conf should not contain [iso] share when disabled")
	}

	if !runner.hasCallWithArgs("smbcontrol", "smbd", "close-share", "iso") {
		t.Errorf("expected runner to call 'smbcontrol smbd close-share iso', calls: %+v", runner.calls)
	}
	if !runner.hasCallWithArgs("smbcontrol", "smbd", "reload-config") {
		t.Errorf("expected runner to call 'smbcontrol smbd reload-config', calls: %+v", runner.calls)
	}
}

func TestLocalSMBManagerEnabledRendersShareAndUserMap(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json")

	netJSON := `{
		"mode": "full",
		"interface": "ens19",
		"subnet": "10.30.0.0/24",
		"server_ip": "10.30.0.10"
	}`
	if err := os.WriteFile(netState, []byte(netJSON), 0644); err != nil {
		t.Fatalf("write network state: %v", err)
	}

	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        filepath.Join(dir, "local-smb.json"),
		LocalISORoot:     "/var/lib/omb-images/iso",
		Runner:           runner,
	}

	err := manager.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled:  true,
		ListenIP: "192.0.2.10",
		Users: []LocalSMBUser{
			{ID: 1, Username: "admin", Mode: "rw"},
			{ID: 2, Username: "engineer", Mode: "ro"},
		},
	})
	if err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	content, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	confStr := string(content)

	if !strings.Contains(confStr, "interfaces = lo ens19 192.0.2.10") {
		t.Errorf("smb.conf missing 'interfaces = lo ens19 192.0.2.10', got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "bind interfaces only = yes") {
		t.Errorf("smb.conf missing 'bind interfaces only = yes'")
	}
	if !strings.Contains(confStr, "username map = "+userMap) {
		t.Errorf("smb.conf missing 'username map = %s'", userMap)
	}

	ombwinpeIdx := strings.Index(confStr, "[ombwinpe]")
	if ombwinpeIdx == -1 {
		t.Fatalf("smb.conf missing [ombwinpe]")
	}
	isoIdx := strings.Index(confStr, "[iso]")
	if isoIdx == -1 {
		t.Fatalf("smb.conf missing [iso]")
	}
	ombwinpeSection := confStr[ombwinpeIdx:isoIdx]
	if !strings.Contains(ombwinpeSection, "hosts allow = 127.0.0.1 10.30.0.0/24") {
		t.Errorf("[ombwinpe] missing 'hosts allow = 127.0.0.1 10.30.0.0/24'")
	}

	isoSection := confStr[isoIdx:]
	expectedISOLines := []string{
		"path = /var/lib/omb-images/iso",
		"browseable = yes",
		"read only = no",
		"guest ok = no",
		"valid users = omb-fs-1 omb-fs-2",
		"read list = omb-fs-2",
		"write list = omb-fs-1",
		"force user = omb-images",
		"force group = omb-images",
		"create mask = 0664",
		"force create mode = 0664",
		"directory mask = 2770",
		"force directory mode = 2770",
		"veto files = /._*/.DS_Store/Thumbs.db/desktop.ini/",
		"delete veto files = yes",
	}
	for _, expected := range expectedISOLines {
		if !strings.Contains(isoSection, expected) {
			t.Errorf("[iso] section missing %q, got:\n%s", expected, isoSection)
		}
	}

	userMapContent, err := os.ReadFile(userMap)
	if err != nil {
		t.Fatalf("read userMap: %v", err)
	}
	userMapStr := string(userMapContent)
	if !strings.Contains(userMapStr, `!omb-fs-1 = "admin"`) {
		t.Errorf("user map missing '!omb-fs-1 = \"admin\"', got:\n%s", userMapStr)
	}
	if !strings.Contains(userMapStr, `!omb-fs-2 = "engineer"`) {
		t.Errorf("user map missing '!omb-fs-2 = \"engineer\"', got:\n%s", userMapStr)
	}

	if !runner.hasCallWithArgs("smbcontrol", "smbd", "reload-config") {
		t.Errorf("expected runner to call 'smbcontrol smbd reload-config'")
	}
}

func TestLocalSMBManagerReadOnlyAllOmitsWriteList(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json")

	netJSON := `{
		"mode": "full",
		"interface": "ens19",
		"subnet": "10.30.0.0/24",
		"server_ip": "10.30.0.10"
	}`
	if err := os.WriteFile(netState, []byte(netJSON), 0644); err != nil {
		t.Fatalf("write network state: %v", err)
	}

	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        filepath.Join(dir, "local-smb.json"),
		LocalISORoot:     "/var/lib/omb-images/iso",
		Runner:           runner,
	}

	err := manager.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled:     true,
		ListenIP:    "192.0.2.10",
		ReadOnlyAll: true,
		Users: []LocalSMBUser{
			{ID: 1, Username: "admin", Mode: "rw"},
			{ID: 2, Username: "engineer", Mode: "ro"},
		},
	})
	if err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	content, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	confStr := string(content)

	isoIdx := strings.Index(confStr, "[iso]")
	if isoIdx == -1 {
		t.Fatalf("smb.conf missing [iso]")
	}
	isoSection := confStr[isoIdx:]

	if !strings.Contains(isoSection, "read only = yes") {
		t.Errorf("[iso] missing 'read only = yes'")
	}
	if strings.Contains(isoSection, "write list") {
		t.Errorf("[iso] should omit 'write list' when ReadOnlyAll=true, got:\n%s", isoSection)
	}
	if !strings.Contains(isoSection, "valid users = omb-fs-1 omb-fs-2") {
		t.Errorf("[iso] missing 'valid users = omb-fs-1 omb-fs-2'")
	}
	if !strings.Contains(isoSection, "read list = omb-fs-1 omb-fs-2") {
		t.Errorf("[iso] missing 'read list = omb-fs-1 omb-fs-2'")
	}
}

func TestLocalSMBManagerSetPasswordUsesStdinOnly(t *testing.T) {
	dir := t.TempDir()
	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      filepath.Join(dir, "smb.conf"),
		UserMapPath:      filepath.Join(dir, "samba-usermap.conf"),
		NetworkStatePath: filepath.Join(dir, "network.json"),
		StatePath:        filepath.Join(dir, "local-smb.json"),
		Runner:           runner,
	}

	secret := "SuperSecretPassword123!"
	err := manager.SetPassword(context.Background(), LocalSMBPasswordRequest{
		ID:       2,
		Username: "engineer",
		Password: secret,
	})
	if err != nil {
		t.Fatalf("SetPassword failed: %v", err)
	}

	smbpasswdCalls := runner.findCalls("smbpasswd")
	if len(smbpasswdCalls) == 0 {
		t.Fatalf("expected smbpasswd command to be called")
	}

	call := smbpasswdCalls[0]
	expectedArgs := []string{"-a", "-s", "omb-fs-2"}
	if len(call.args) != len(expectedArgs) {
		t.Fatalf("smbpasswd called with args %v, expected %v", call.args, expectedArgs)
	}
	for i, arg := range expectedArgs {
		if call.args[i] != arg {
			t.Errorf("smbpasswd arg %d: got %s, expected %s", i, call.args[i], arg)
		}
	}

	expectedInput := fmt.Sprintf("%s\n%s\n", secret, secret)
	if call.input != expectedInput {
		t.Errorf("smbpasswd input got %q, expected %q", call.input, expectedInput)
	}

	// Verify the secret was NEVER passed in command line arguments of ANY command
	runner.mu.Lock()
	defer runner.mu.Unlock()
	for _, c := range runner.calls {
		for _, arg := range c.args {
			if strings.Contains(arg, secret) {
				t.Fatalf("password leaked into command line argument of %s: %s", c.name, arg)
			}
		}
	}
}

func TestLocalSMBHTTPHandlersValidation(t *testing.T) {
	dir := t.TempDir()
	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      filepath.Join(dir, "smb.conf"),
		UserMapPath:      filepath.Join(dir, "samba-usermap.conf"),
		NetworkStatePath: filepath.Join(dir, "network.json"),
		StatePath:        filepath.Join(dir, "local-smb.json"),
		Runner:           runner,
	}

	handler := HandlerWithLocalSMB(http.NotFoundHandler(), manager)

	// Test PUT /local-smb/config validation
	t.Run("ConfigValidation", func(t *testing.T) {
		testCases := []struct {
			name       string
			payload    any
			wantStatus int
		}{
			{
				name:       "invalid JSON",
				payload:    "invalid",
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "invalid user ID",
				payload: LocalSMBConfig{
					Enabled: true,
					Users: []LocalSMBUser{
						{ID: 0, Username: "admin", Mode: "rw"},
					},
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "empty username",
				payload: LocalSMBConfig{
					Enabled: true,
					Users: []LocalSMBUser{
						{ID: 1, Username: "", Mode: "rw"},
					},
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "invalid username characters",
				payload: LocalSMBConfig{
					Enabled: true,
					Users: []LocalSMBUser{
						{ID: 1, Username: "admin;evil", Mode: "rw"},
					},
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "username with quotes",
				payload: LocalSMBConfig{
					Enabled: true,
					Users: []LocalSMBUser{
						{ID: 1, Username: `bad"user`, Mode: "rw"},
					},
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "username with equals",
				payload: LocalSMBConfig{
					Enabled: true,
					Users: []LocalSMBUser{
						{ID: 1, Username: "bad=user", Mode: "rw"},
					},
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "valid external and short usernames",
				payload: LocalSMBConfig{
					Enabled: true,
					Users: []LocalSMBUser{
						{ID: 1, Username: "ab", Mode: "rw"},
						{ID: 2, Username: "user@corp.local", Mode: "ro"},
						{ID: 3, Username: "Ivan Petrov", Mode: "rw"},
					},
				},
				wantStatus: http.StatusNoContent,
			},
			{
				name: "invalid mode",
				payload: LocalSMBConfig{
					Enabled: true,
					Users: []LocalSMBUser{
						{ID: 1, Username: "admin", Mode: "invalid"},
					},
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "valid disabled config",
				payload: LocalSMBConfig{
					Enabled: false,
				},
				wantStatus: http.StatusNoContent,
			},
			{
				name: "valid enabled config",
				payload: LocalSMBConfig{
					Enabled:  true,
					ListenIP: "192.0.2.10",
					Users: []LocalSMBUser{
						{ID: 1, Username: "admin", Mode: "rw"},
						{ID: 2, Username: "engineer", Mode: "ro"},
					},
				},
				wantStatus: http.StatusNoContent,
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				var body []byte
				switch p := tc.payload.(type) {
				case string:
					body = []byte(p)
				default:
					b, err := json.Marshal(p)
					if err != nil {
						t.Fatalf("marshal payload: %v", err)
					}
					body = b
				}

				req := httptest.NewRequest(http.MethodPut, "/local-smb/config", bytes.NewReader(body))
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != tc.wantStatus {
					t.Errorf("PUT /local-smb/config returned status %d, want %d; body: %s", rec.Code, tc.wantStatus, rec.Body.String())
				}
			})
		}
	})

	// Test POST /local-smb/password validation
	t.Run("PasswordValidation", func(t *testing.T) {
		testCases := []struct {
			name       string
			payload    any
			wantStatus int
		}{
			{
				name:       "invalid JSON",
				payload:    "invalid",
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "invalid user ID",
				payload: LocalSMBPasswordRequest{
					ID:       0,
					Username: "engineer",
					Password: "SuperSecretPassword123!",
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "empty username",
				payload: LocalSMBPasswordRequest{
					ID:       2,
					Username: "",
					Password: "SuperSecretPassword123!",
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "short password",
				payload: LocalSMBPasswordRequest{
					ID:       2,
					Username: "engineer",
					Password: "short",
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "password with newline",
				payload: LocalSMBPasswordRequest{
					ID:       2,
					Username: "engineer",
					Password: "SuperSecret\nPassword123!",
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "password with return",
				payload: LocalSMBPasswordRequest{
					ID:       2,
					Username: "engineer",
					Password: "SuperSecret\rPassword123!",
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "invalid username characters",
				payload: LocalSMBPasswordRequest{
					ID:       2,
					Username: "engineer;spaces",
					Password: "SuperSecretPassword123!",
				},
				wantStatus: http.StatusBadRequest,
			},
			{
				name: "valid password with spaces and at-sign username",
				payload: LocalSMBPasswordRequest{
					ID:       2,
					Username: "alice@corp.local",
					Password: "SuperSecretPassword123!",
				},
				wantStatus: http.StatusNoContent,
			},
			{
				name: "valid password",
				payload: LocalSMBPasswordRequest{
					ID:       2,
					Username: "engineer",
					Password: "SuperSecretPassword123!",
				},
				wantStatus: http.StatusNoContent,
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				var body []byte
				switch p := tc.payload.(type) {
				case string:
					body = []byte(p)
				default:
					b, err := json.Marshal(p)
					if err != nil {
						t.Fatalf("marshal payload: %v", err)
					}
					body = b
				}

				req := httptest.NewRequest(http.MethodPost, "/local-smb/password", bytes.NewReader(body))
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != tc.wantStatus {
					t.Errorf("POST /local-smb/password returned status %d, want %d; body: %s", rec.Code, tc.wantStatus, rec.Body.String())
				}
			})
		}
	})

	// Test nil manager
	t.Run("NilManager", func(t *testing.T) {
		nilHandler := HandlerWithLocalSMB(http.NotFoundHandler(), nil)
		req := httptest.NewRequest(http.MethodPut, "/local-smb/config", strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		nilHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("expected 503 for nil manager, got %d", rec.Code)
		}
	})
}

func TestLocalSMBManagerZeroValidUsersClosesShare(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json")
	isoRoot := filepath.Join(dir, "iso")

	netJSON := `{
		"mode": "full",
		"interface": "ens19",
		"subnet": "10.30.0.0/24",
		"server_ip": "10.30.0.10"
	}`
	if err := os.WriteFile(netState, []byte(netJSON), 0644); err != nil {
		t.Fatalf("write network state: %v", err)
	}

	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        filepath.Join(dir, "local-smb.json"),
		LocalISORoot:     isoRoot,
		Runner:           runner,
	}

	// Enabled=true, but Users is empty (zero valid users)
	err := manager.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled:  true,
		ListenIP: "192.0.2.10",
		Users:    []LocalSMBUser{},
	})
	if err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	// Verify iso directory was created with 0770
	info, err := os.Stat(isoRoot)
	if err != nil {
		t.Fatalf("isoRoot was not created: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("isoRoot is not a directory")
	}

	content, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	confStr := string(content)

	if !strings.Contains(confStr, "available = no") {
		t.Errorf("smb.conf [iso] missing 'available = no' when validUsers is empty, got:\n%s", confStr)
	}

	// Verify runner called close-share iso AND reload-config
	if !runner.hasCallWithArgs("smbcontrol", "smbd", "close-share", "iso") {
		t.Errorf("expected close-share iso to be called when valid users is empty, calls: %+v", runner.calls)
	}
	if !runner.hasCallWithArgs("smbcontrol", "smbd", "reload-config") {
		t.Errorf("expected reload-config to be called, calls: %+v", runner.calls)
	}
}

func TestLocalSMBManagerSyncPXENetwork_DefaultDisabled(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json")
	smbState := filepath.Join(dir, "local-smb.json")

	netJSON := `{
		"mode": "full",
		"interface": "ens19",
		"subnet": "10.30.0.0/24",
		"server_ip": "10.30.0.10"
	}`
	if err := os.WriteFile(netState, []byte(netJSON), 0o644); err != nil {
		t.Fatalf("write network state: %v", err)
	}

	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        smbState,
		LocalISORoot:     filepath.Join(dir, "iso"),
		Runner:           runner,
	}

	if err := manager.SyncPXENetwork(context.Background()); err != nil {
		t.Fatalf("SyncPXENetwork failed: %v", err)
	}

	content, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	confStr := string(content)

	if !strings.Contains(confStr, "interfaces = lo ens19") {
		t.Errorf("smb.conf missing 'interfaces = lo ens19', got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "deadtime = 5") {
		t.Errorf("smb.conf missing 'deadtime = 5', got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "socket options = TCP_NODELAY SO_KEEPALIVE TCP_KEEPIDLE=60 TCP_KEEPINTVL=15 TCP_KEEPCNT=4") {
		t.Errorf("smb.conf missing TCP keepalive socket options, got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "hosts allow = 127.0.0.1 10.30.0.0/24") {
		t.Errorf("smb.conf missing 'hosts allow = 127.0.0.1 10.30.0.0/24', got:\n%s", confStr)
	}
	if !strings.Contains(confStr, "[ombwinpe]") {
		t.Errorf("smb.conf missing [ombwinpe], got:\n%s", confStr)
	}
	if strings.Contains(confStr, "[iso]") {
		t.Errorf("smb.conf should not contain [iso] when default disabled, got:\n%s", confStr)
	}

	testparmCalls := runner.findCalls("testparm")
	if len(testparmCalls) != 1 || len(testparmCalls[0].args) != 2 || testparmCalls[0].args[0] != "-s" {
		t.Errorf("expected single 'testparm -s <tmp>' call, got: %+v", testparmCalls)
	}
	if !runner.hasCallWithArgs("systemctl", "enable", "--now", "smbd") {
		t.Errorf("expected 'systemctl enable --now smbd', calls: %+v", runner.calls)
	}
	if !runner.hasCallWithArgs("systemctl", "try-restart", "smbd") {
		t.Errorf("expected 'systemctl try-restart smbd', calls: %+v", runner.calls)
	}
	if !runner.hasCallWithArgs("smbcontrol", "smbd", "reload-config") {
		t.Errorf("expected 'smbcontrol smbd reload-config', calls: %+v", runner.calls)
	}
}

func TestLocalSMBManagerSyncPXENetwork_PreservesEnabledISOShare(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json")
	smbState := filepath.Join(dir, "local-smb.json")
	isoRoot := filepath.Join(dir, "iso")

	initialNetJSON := `{
		"mode": "full",
		"interface": "ens19",
		"subnet": "10.30.0.0/24",
		"server_ip": "10.30.0.10"
	}`
	if err := os.WriteFile(netState, []byte(initialNetJSON), 0o644); err != nil {
		t.Fatalf("write initial network state: %v", err)
	}

	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        smbState,
		LocalISORoot:     isoRoot,
		Runner:           runner,
	}

	if err := manager.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled:  true,
		ListenIP: "192.0.2.10",
		Users: []LocalSMBUser{
			{ID: 7, Username: "alice", Mode: "rw"},
		},
	}); err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	updatedNetJSON := `{
		"mode": "full",
		"interface": "eth1",
		"subnet": "10.40.0.0/24",
		"server_ip": "10.40.0.10"
	}`
	if err := os.WriteFile(netState, []byte(updatedNetJSON), 0o644); err != nil {
		t.Fatalf("write updated network state: %v", err)
	}

	if err := manager.SyncPXENetwork(context.Background()); err != nil {
		t.Fatalf("SyncPXENetwork failed: %v", err)
	}

	content, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	confStr := string(content)

	if !strings.Contains(confStr, "interfaces = lo eth1 192.0.2.10") {
		t.Errorf("smb.conf missing 'interfaces = lo eth1 192.0.2.10', got:\n%s", confStr)
	}
	ombwinpeIdx := strings.Index(confStr, "[ombwinpe]")
	isoIdx := strings.Index(confStr, "[iso]")
	if ombwinpeIdx == -1 || isoIdx == -1 {
		t.Fatalf("smb.conf missing [ombwinpe] or [iso], got:\n%s", confStr)
	}
	ombwinpeSection := confStr[ombwinpeIdx:isoIdx]
	if !strings.Contains(ombwinpeSection, "hosts allow = 127.0.0.1 10.40.0.0/24") {
		t.Errorf("[ombwinpe] missing 'hosts allow = 127.0.0.1 10.40.0.0/24', got:\n%s", ombwinpeSection)
	}
	isoSection := confStr[isoIdx:]
	if !strings.Contains(isoSection, "omb-fs-7") {
		t.Errorf("[iso] missing 'omb-fs-7', got:\n%s", isoSection)
	}
}

func TestLocalSMBManagerSyncPXENetwork_RejectsInvalidTestparm(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	netState := filepath.Join(dir, "network.json")
	smbState := filepath.Join(dir, "local-smb.json")

	original := "# original smb.conf\n"
	if err := os.WriteFile(smbConf, []byte(original), 0o644); err != nil {
		t.Fatalf("write original smb.conf: %v", err)
	}
	netJSON := `{
		"mode": "full",
		"interface": "ens19",
		"subnet": "10.30.0.0/24",
		"server_ip": "10.30.0.10"
	}`
	if err := os.WriteFile(netState, []byte(netJSON), 0o644); err != nil {
		t.Fatalf("write network state: %v", err)
	}

	runner := &fakeLocalSMBRunner{
		runFn: func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
			if name == "testparm" {
				return []byte("invalid config"), fmt.Errorf("exit status 1")
			}
			return nil, nil
		},
	}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      filepath.Join(dir, "samba-usermap.conf"),
		NetworkStatePath: netState,
		StatePath:        smbState,
		LocalISORoot:     filepath.Join(dir, "iso"),
		Runner:           runner,
	}

	if err := manager.SyncPXENetwork(context.Background()); err == nil {
		t.Fatal("expected SyncPXENetwork to fail when testparm fails")
	}

	got, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	if string(got) != original {
		t.Errorf("smb.conf was overwritten despite testparm error: got %q, want %q", string(got), original)
	}
	if runner.hasCallWithArgs("systemctl", "enable", "--now", "smbd") {
		t.Errorf("systemctl should not be called when testparm fails")
	}
}

func TestLocalSMBManagerMigrateShareName(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	legacy := "[global]\n   workgroup = WORKGROUP\n\n[ombisos]\n   path = /mnt/omb-iso/profiles\n   read only = yes\n"
	if err := os.WriteFile(smbConf, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeLocalSMBRunner{}
	manager := &LocalSMBManager{
		SMBConfPath: smbConf,
		Runner:      runner,
	}
	if err := manager.MigrateShareName(context.Background()); err != nil {
		t.Fatalf("MigrateShareName: %v", err)
	}
	got, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "[ombwinpe]\n") || strings.Contains(string(got), "[ombisos]") {
		t.Fatalf("unexpected migrated smb.conf:\n%s", got)
	}
	if !runner.hasCallWithArgs("smbcontrol", "smbd", "reload-config") {
		t.Fatal("expected smbd reload-config after migration")
	}

	// Second run is a no-op.
	callsBefore := len(runner.calls)
	if err := manager.MigrateShareName(context.Background()); err != nil {
		t.Fatalf("second MigrateShareName: %v", err)
	}
	if len(runner.calls) != callsBefore {
		t.Fatalf("expected idempotent no-op on second run, got %d new calls", len(runner.calls)-callsBefore)
	}
}

func TestLocalSMBManagerApplyConfigValidatesTestparmEnablesSmbdAndSkipsExistingUser(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json")
	if err := os.WriteFile(netState, []byte(`{"mode":"full","interface":"ens19","subnet":"10.30.0.0/24","server_ip":"10.30.0.10"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(smbConf, []byte("# original\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Existing unix user skips useradd; missing unix user runs useradd; enables smbd.
	runner := &fakeLocalSMBRunner{
		runFn: func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
			if name == "id" && len(args) == 2 && args[1] == "omb-fs-2" {
				return nil, fmt.Errorf("no such user")
			}
			return nil, nil
		},
	}
	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        filepath.Join(dir, "local-smb.json"),
		LocalISORoot:     filepath.Join(dir, "iso"),
		Runner:           runner,
	}
	err := manager.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled:  true,
		ListenIP: "192.0.2.10",
		Users: []LocalSMBUser{
			{ID: 1, Username: "alice@corp.local", Mode: "rw"},
			{ID: 2, Username: "ab", Mode: "ro"},
		},
	})
	if err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}
	if len(runner.findCalls("testparm")) != 1 {
		t.Fatalf("expected 1 testparm validation call, got %+v", runner.findCalls("testparm"))
	}
	if !runner.hasCallWithArgs("systemctl", "enable", "--now", "smbd") {
		t.Fatalf("expected systemctl enable --now smbd, calls=%+v", runner.calls)
	}
	useradds := runner.findCalls("useradd")
	if len(useradds) != 1 || useradds[0].args[len(useradds[0].args)-1] != "omb-fs-2" {
		t.Fatalf("expected useradd only for missing omb-fs-2 (not existing omb-fs-1), got %+v", useradds)
	}

	// 2. testparm error preserves existing smb.conf and does not call systemctl.
	runnerFailTestparm := &fakeLocalSMBRunner{
		runFn: func(_ context.Context, _ string, name string, _ ...string) ([]byte, error) {
			if name == "testparm" {
				return []byte("syntax error"), fmt.Errorf("exit status 1")
			}
			return nil, nil
		},
	}
	manager.Runner = runnerFailTestparm
	if err := os.WriteFile(smbConf, []byte("# preserved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manager.ApplyConfig(context.Background(), LocalSMBConfig{Enabled: true}); err == nil {
		t.Fatalf("expected ApplyConfig error on testparm failure")
	}
	gotConf, _ := os.ReadFile(smbConf)
	if string(gotConf) != "# preserved\n" {
		t.Fatalf("smb.conf overwritten despite testparm error: %q", string(gotConf))
	}
	if runnerFailTestparm.hasCallWithArgs("systemctl", "enable", "--now", "smbd") {
		t.Fatalf("systemctl should not run after testparm failure")
	}

	// 3. Invalid ListenIP rejected.
	manager.Runner = &fakeLocalSMBRunner{}
	if err := manager.ApplyConfig(context.Background(), LocalSMBConfig{Enabled: true, ListenIP: "bad\nip"}); err == nil {
		t.Fatalf("expected error on invalid ListenIP")
	}
}

func TestIsValidLocalSMBUsernameRejectsWildcardsGroupsAndReserved(t *testing.T) {
	bad := []string{
		"*", "a*b", "user?", "@admins", "&group", "+nis",
		"omb-iso", "OMB-ISO", "omb-images", "root", "ROOT", "omb-fs-1", "OMB-FS-99",
	}
	for _, u := range bad {
		if IsValidLocalSMBUsername(u) {
			t.Errorf("IsValidLocalSMBUsername(%q) = true, want false", u)
		}
	}
	good := []string{"user@corp.local", "Ivan Petrov", "ab", "admin"}
	for _, u := range good {
		if !IsValidLocalSMBUsername(u) {
			t.Errorf("IsValidLocalSMBUsername(%q) = false, want true", u)
		}
	}
}

func TestLocalSMBApplyConfigRejectsDuplicateIDAndUsername(t *testing.T) {
	dir := t.TempDir()
	mgr := &LocalSMBManager{
		SMBConfPath:  filepath.Join(dir, "smb.conf"),
		UserMapPath:  filepath.Join(dir, "samba-usermap.conf"),
		StatePath:    filepath.Join(dir, "local-smb.json"),
		LocalISORoot: filepath.Join(dir, "iso"),
		Runner:       &fakeLocalSMBRunner{},
	}
	if err := mgr.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled: true,
		Users: []LocalSMBUser{
			{ID: 1, Username: "alice", Mode: "rw"},
			{ID: 1, Username: "bob", Mode: "ro"},
		},
	}); err == nil {
		t.Fatal("expected error for duplicate user ID")
	}
	if err := mgr.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled: true,
		Users: []LocalSMBUser{
			{ID: 1, Username: "Admin", Mode: "rw"},
			{ID: 2, Username: "admin", Mode: "ro"},
		},
	}); err == nil {
		t.Fatal("expected error for case-insensitive duplicate username")
	}
}

func TestLocalSMBApplyConfigRollsBackOnFailureAndPropagatesDisableError(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	statePath := filepath.Join(dir, "local-smb.json")
	if err := os.WriteFile(smbConf, []byte("# old-smb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userMap, []byte("# old-map\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte(`{"enabled":false}`), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := &LocalSMBManager{
		SMBConfPath:  smbConf,
		UserMapPath:  userMap,
		StatePath:    statePath,
		LocalISORoot: filepath.Join(dir, "iso"),
		Runner: &fakeLocalSMBRunner{
			runFn: func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
				if name == "systemctl" && len(args) > 0 && args[0] == "enable" {
					return []byte("smbd failed"), fmt.Errorf("exit status 1")
				}
				return nil, nil
			},
		},
	}
	err := mgr.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled: true,
		Users:   []LocalSMBUser{{ID: 1, Username: "alice", Mode: "rw"}},
	})
	if err == nil {
		t.Fatal("expected error when systemctl enable --now smbd fails")
	}
	if got, _ := os.ReadFile(userMap); string(got) != "# old-map\n" {
		t.Fatalf("samba-usermap.conf was not rolled back: %q", string(got))
	}
	if got, _ := os.ReadFile(smbConf); string(got) != "# old-smb\n" {
		t.Fatalf("smb.conf was not rolled back: %q", string(got))
	}
	if got, _ := os.ReadFile(statePath); string(got) != `{"enabled":false}` {
		t.Fatalf("local-smb.json was not rolled back: %q", string(got))
	}

	// Disable branch must propagate try-restart error when smbd is active.
	mgr.Runner = &fakeLocalSMBRunner{
		runFn: func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) >= 2 && args[0] == "is-active" && args[1] == "smbd" {
				return []byte("active\n"), nil
			}
			if name == "systemctl" && len(args) >= 2 && args[0] == "try-restart" && args[1] == "smbd" {
				return []byte("restart failed"), fmt.Errorf("exit status 1")
			}
			return nil, nil
		},
	}
	if err := mgr.ApplyConfig(context.Background(), LocalSMBConfig{Enabled: false}); err == nil {
		t.Fatal("expected error when smbd is active and try-restart fails during disable")
	}
}

func TestLocalSMBHTTPRejectsInvalidListenIPWith400(t *testing.T) {
	dir := t.TempDir()
	mgr := &LocalSMBManager{
		SMBConfPath:  filepath.Join(dir, "smb.conf"),
		UserMapPath:  filepath.Join(dir, "samba-usermap.conf"),
		StatePath:    filepath.Join(dir, "local-smb.json"),
		LocalISORoot: filepath.Join(dir, "iso"),
		Runner:       &fakeLocalSMBRunner{},
	}
	h := HandlerWithLocalSMB(http.NotFoundHandler(), mgr)
	req := httptest.NewRequest(http.MethodPut, "/local-smb/config", strings.NewReader(`{"enabled":true,"listen_ip":"not-an-ip"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /local-smb/config with invalid listen_ip: status=%d want 400, body=%s", rec.Code, rec.Body.String())
	}
}

func TestLocalSMBManagerWithoutNetworkStateUsesLoopbackOnly(t *testing.T) {
	dir := t.TempDir()
	smbConf := filepath.Join(dir, "smb.conf")
	userMap := filepath.Join(dir, "samba-usermap.conf")
	netState := filepath.Join(dir, "network.json") // intentionally absent

	manager := &LocalSMBManager{
		SMBConfPath:      smbConf,
		UserMapPath:      userMap,
		NetworkStatePath: netState,
		StatePath:        filepath.Join(dir, "local-smb.json"),
		LocalISORoot:     filepath.Join(dir, "iso"),
		Runner:           &fakeLocalSMBRunner{},
	}

	// Disabled local SMB before PXE network is configured must stay strictly on lo / 127.0.0.1.
	if err := manager.ApplyConfig(context.Background(), LocalSMBConfig{Enabled: false}); err != nil {
		t.Fatalf("ApplyConfig(disabled) failed: %v", err)
	}
	content, err := os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read smb.conf: %v", err)
	}
	confStr := string(content)
	if strings.Contains(confStr, "ens19") || strings.Contains(confStr, "10.30.0.0/24") {
		t.Fatalf("smb.conf leaked hardcoded PXE defaults:\n%s", confStr)
	}
	if !strings.Contains(confStr, "   interfaces = lo\n") {
		t.Errorf("smb.conf missing 'interfaces = lo', got:\n%s", confStr)
	}
	if strings.Count(confStr, "   hosts allow = 127.0.0.1\n") != 2 {
		t.Errorf("expected loopback-only hosts allow in [global] and [ombwinpe], got:\n%s", confStr)
	}

	// Enabled local SMB before PXE network is configured must keep [ombwinpe] loopback-only
	// and bind only lo + ListenIP (without hardcoded ens19).
	if err := manager.ApplyConfig(context.Background(), LocalSMBConfig{
		Enabled:  true,
		ListenIP: "192.0.2.10",
		Users:    []LocalSMBUser{{ID: 1, Username: "admin", Mode: "rw"}},
	}); err != nil {
		t.Fatalf("ApplyConfig(enabled) failed: %v", err)
	}
	content, err = os.ReadFile(smbConf)
	if err != nil {
		t.Fatalf("read enabled smb.conf: %v", err)
	}
	confStr = string(content)
	if strings.Contains(confStr, "ens19") || strings.Contains(confStr, "10.30.0.0/24") {
		t.Fatalf("enabled smb.conf leaked hardcoded PXE defaults:\n%s", confStr)
	}
	if !strings.Contains(confStr, "   interfaces = lo 192.0.2.10\n") {
		t.Errorf("enabled smb.conf missing 'interfaces = lo 192.0.2.10', got:\n%s", confStr)
	}
	ombwinpeIdx := strings.Index(confStr, "[ombwinpe]")
	isoIdx := strings.Index(confStr, "[iso]")
	if ombwinpeIdx < 0 || isoIdx < ombwinpeIdx {
		t.Fatalf("missing [ombwinpe] or [iso] section:\n%s", confStr)
	}
	ombwinpeSection := confStr[ombwinpeIdx:isoIdx]
	if !strings.Contains(ombwinpeSection, "   hosts allow = 127.0.0.1\n") {
		t.Errorf("[ombwinpe] must restrict to 127.0.0.1 when PXE is unconfigured, got:\n%s", ombwinpeSection)
	}
}
