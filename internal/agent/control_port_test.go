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
	"time"
)

func TestControlPortManagerSwitchAndRollback(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "control.env")
	origEnv := "OMB_CONTROL_LISTEN=192.0.2.10:8443\nOMB_CONTROL_INTERFACES=ens19\n"
	if err := os.WriteFile(envPath, []byte(origEnv), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeLocalSMBRunner{}
	var probedPort int
	mgr := &ControlPortManager{
		EnvPath:       envPath,
		Runner:        runner,
		CheckPortFree: func(string) error { return nil },
		ProbeHealth: func(_ context.Context, host string, port int) error {
			probedPort = port
			if host != "192.0.2.10" {
				return errors.New("unexpected host")
			}
			return nil
		},
		RestartDelay:  10 * time.Millisecond,
		ProbeInterval: 5 * time.Millisecond,
		ProbeAttempts: 3,
	}

	st, err := mgr.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if st.Host != "192.0.2.10" || st.Port != 8443 || st.URL != "https://192.0.2.10:8443" {
		t.Fatalf("unexpected initial state: %+v", st)
	}

	// Reject invalid and unchanged ports.
	if _, err := mgr.Apply(80); !errors.Is(err, ErrInvalidControlPort) {
		t.Fatalf("port 80 err = %v, want ErrInvalidControlPort", err)
	}
	if _, err := mgr.Apply(8080); !errors.Is(err, ErrInvalidControlPort) {
		t.Fatalf("port 8080 err = %v, want ErrInvalidControlPort", err)
	}
	if _, err := mgr.Apply(8443); !errors.Is(err, ErrControlPortUnchanged) {
		t.Fatalf("port 8443 err = %v, want ErrControlPortUnchanged", err)
	}

	// Successful switch 8443 -> 443.
	res, err := mgr.Apply(443)
	if err != nil {
		t.Fatalf("Apply(443): %v", err)
	}
	if res.Port != 443 || res.OldPort != 8443 || res.URL != "https://192.0.2.10" {
		t.Fatalf("unexpected result: %+v", res)
	}
	mgr.WaitPending()

	if probedPort != 443 {
		t.Fatalf("probedPort = %d, want 443", probedPort)
	}
	gotEnv, _ := os.ReadFile(envPath)
	if !strings.Contains(string(gotEnv), "OMB_CONTROL_LISTEN=192.0.2.10:443\n") {
		t.Fatalf("control.env not updated:\n%s", gotEnv)
	}
	if !runner.hasCallWithArgs("systemctl", "restart", "omb-control.service") {
		t.Fatalf("expected systemctl restart omb-control.service, calls=%+v", runner.calls)
	}

	// Failed health check must roll back control.env to 443 and restart omb-control again.
	runner2 := &fakeLocalSMBRunner{}
	mgr.Runner = runner2
	mgr.ProbeHealth = func(context.Context, string, int) error {
		return errors.New("connection refused")
	}
	if _, err := mgr.Apply(9443); err != nil {
		t.Fatalf("Apply(9443): %v", err)
	}
	mgr.WaitPending()

	rolledBack, _ := os.ReadFile(envPath)
	if !strings.Contains(string(rolledBack), "OMB_CONTROL_LISTEN=192.0.2.10:443\n") {
		t.Fatalf("control.env was not rolled back to 443:\n%s", rolledBack)
	}
	if restarts := len(runner2.findCalls("systemctl")); restarts != 2 {
		t.Fatalf("expected 2 systemctl restart calls (apply + rollback), got %d", restarts)
	}
}

func TestControlPortHTTPStatusCodes(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, "control.env")
	if err := os.WriteFile(envPath, []byte("OMB_CONTROL_LISTEN=192.0.2.10:8443\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr := &ControlPortManager{
		EnvPath:       envPath,
		Runner:        &fakeLocalSMBRunner{},
		CheckPortFree: func(string) error { return errors.New("address already in use") },
		ProbeHealth:   func(context.Context, string, int) error { return nil },
		RestartDelay:  5 * time.Millisecond,
		ProbeInterval: 5 * time.Millisecond,
		ProbeAttempts: 1,
	}
	h := HandlerWithControlPort(http.NotFoundHandler(), mgr)

	// GET /control-port -> 200
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/control-port", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /control-port status=%d body=%s", rec.Code, rec.Body.String())
	}
	var st ControlPortState
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Port != 8443 {
		t.Fatalf("GET /control-port body=%s err=%v", rec.Body.String(), err)
	}

	// PUT /control-port busy port -> 409
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/control-port", strings.NewReader(`{"port":443}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("PUT busy port status=%d want 409, body=%s", rec.Code, rec.Body.String())
	}

	// PUT /control-port invalid port -> 400
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/control-port", strings.NewReader(`{"port":80}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalid port status=%d want 400, body=%s", rec.Code, rec.Body.String())
	}

	// PUT /control-port free port -> 202
	mgr.CheckPortFree = func(string) error { return nil }
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/control-port", strings.NewReader(`{"port":443}`)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("PUT free port status=%d want 202, body=%s", rec.Code, rec.Body.String())
	}
	mgr.WaitPending()
}
