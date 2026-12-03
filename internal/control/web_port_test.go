package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"omb/internal/agent"
)

type fakeControlPortAPI struct {
	state     agent.ControlPortState
	applyRes  agent.ControlPortApplyResult
	applyErr  error
	lastPort  int
	applyCall int
}

func (f *fakeControlPortAPI) ControlPort(context.Context) (agent.ControlPortState, error) {
	return f.state, nil
}

func (f *fakeControlPortAPI) SetControlPort(_ context.Context, port int) (agent.ControlPortApplyResult, error) {
	f.applyCall++
	f.lastPort = port
	if f.applyErr != nil {
		return agent.ControlPortApplyResult{}, f.applyErr
	}
	return f.applyRes, nil
}

func TestSystemPageRendersWebPortCardAndDialogByRole(t *testing.T) {
	cp := &fakeControlPortAPI{
		state: agent.ControlPortState{Host: "192.0.2.10", Port: 8443, Listen: "192.0.2.10:8443", URL: "https://192.0.2.10:8443"},
	}

	// Admin sees edit button and modal dialog.
	adminStore := &systemTimeAuditStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Language: "ru", Enabled: true}},
	}
	sAdmin := &Server{Store: adminStore, ListenAddr: "192.0.2.10:8443", ControlPort: cp}
	req := httptest.NewRequest(http.MethodGet, "/system", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec := httptest.NewRecorder()
	sAdmin.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /system (admin) status=%d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Веб-панель (HTTPS)", "192.0.2.10:<strong>8443</strong>", "data-web-port-open", `id="web-port-dialog"`} {
		if !strings.Contains(body, want) {
			t.Errorf("admin /system missing %q", want)
		}
	}

	// Operator sees address/port read-only, no edit button or dialog.
	opStore := &systemTimeAuditStore{
		authOnlyStore: authOnlyStore{user: User{ID: 2, Username: "op", Role: "operator", Language: "en", Enabled: true}},
	}
	sOp := &Server{Store: opStore, ListenAddr: "192.0.2.10:8443", ControlPort: cp}
	req = httptest.NewRequest(http.MethodGet, "/system", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	sOp.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /system (operator) status=%d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, "Web panel (HTTPS)") || !strings.Contains(body, "192.0.2.10:<strong>8443</strong>") {
		t.Errorf("operator /system missing read-only web port row")
	}
	if strings.Contains(body, "data-web-port-open") || strings.Contains(body, `id="web-port-dialog"`) {
		t.Errorf("operator /system must not expose web port edit button or dialog")
	}
}

func TestSystemWebPortUpdatePermissionsValidationAndAudit(t *testing.T) {
	cp := &fakeControlPortAPI{
		applyRes: agent.ControlPortApplyResult{
			Host:    "192.0.2.10",
			OldPort: 8443,
			Port:    443,
			URL:     "https://192.0.2.10",
		},
	}
	csrf := CSRFToken("test-token")

	// Operator is forbidden.
	opStore := &systemTimeAuditStore{
		authOnlyStore: authOnlyStore{user: User{ID: 2, Username: "op", Role: "operator", Language: "ru", Enabled: true}},
	}
	sOp := &Server{Store: opStore, ListenAddr: "192.0.2.10:8443", ControlPort: cp}
	form := url.Values{"csrf": {csrf}, "port": {"443"}}
	req := httptest.NewRequest(http.MethodPost, "/system/web-port", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec := httptest.NewRecorder()
	sOp.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator POST /system/web-port status=%d want 403", rec.Code)
	}

	adminStore := &systemTimeAuditStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Language: "ru", Enabled: true}},
	}
	sAdmin := &Server{Store: adminStore, ListenAddr: "192.0.2.10:8443", ControlPort: cp}
	h := sAdmin.Handler()

	// Admin with invalid port -> 400.
	form = url.Values{"csrf": {csrf}, "port": {"8080"}}
	req = httptest.NewRequest(http.MethodPost, "/system/web-port", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid port status=%d want 400, body=%s", rec.Code, rec.Body.String())
	}

	// Admin with busy port -> 409.
	cp.applyErr = agent.ErrControlPortInUse
	form = url.Values{"csrf": {csrf}, "port": {"443"}}
	req = httptest.NewRequest(http.MethodPost, "/system/web-port", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("busy port status=%d want 409, body=%s", rec.Code, rec.Body.String())
	}

	// Admin with valid free port -> 202 + audit.
	cp.applyErr = nil
	req = httptest.NewRequest(http.MethodPost, "/system/web-port", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("valid port status=%d want 202, body=%s", rec.Code, rec.Body.String())
	}
	var got agent.ControlPortApplyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Port != 443 || got.URL != "https://192.0.2.10" {
		t.Fatalf("unexpected 202 JSON: %s err=%v", rec.Body.String(), err)
	}
	if cp.lastPort != 443 {
		t.Fatalf("SetControlPort called with %d, want 443", cp.lastPort)
	}
	if len(adminStore.audits) != 1 || adminStore.audits[0] != "system.web_port|ok|old_port=8443 new_port=443" {
		t.Fatalf("unexpected audits: %+v", adminStore.audits)
	}
}
