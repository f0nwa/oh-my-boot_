package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestVerifyAdminConfirmModesAndLevels(t *testing.T) {
	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 1, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true},
		},
		adminPassword: "SecretPassword!1",
	}
	srv := &Server{Store: store}
	localInfo := requestContext{User: store.user}

	makeReq := func(vals url.Values) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req
	}

	// Standard level (RequireAck=false): missing password -> 403.
	if status, _ := srv.verifyAdminConfirm(makeReq(url.Values{}), localInfo, adminConfirmOptions{
		Action:     "test.std",
		RequireAck: false,
	}); status != http.StatusForbidden {
		t.Fatalf("expected 403 for empty password, got %d", status)
	}

	// Standard level (RequireAck=false): wrong password -> 403.
	if status, _ := srv.verifyAdminConfirm(makeReq(url.Values{"admin_password": {"wrong"}}), localInfo, adminConfirmOptions{
		Action:     "test.std",
		RequireAck: false,
	}); status != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong password, got %d", status)
	}

	// Standard level (RequireAck=false): valid password without confirm_ack -> 0 (ok).
	if status, msg := srv.verifyAdminConfirm(makeReq(url.Values{"admin_password": {"SecretPassword!1"}}), localInfo, adminConfirmOptions{
		Action:     "test.std",
		RequireAck: false,
	}); status != 0 {
		t.Fatalf("expected ok for valid password without ack, got %d %q", status, msg)
	}

	// Critical level (RequireAck=true): valid password without confirm_ack -> 400.
	if status, _ := srv.verifyAdminConfirm(makeReq(url.Values{"admin_password": {"SecretPassword!1"}}), localInfo, adminConfirmOptions{
		Action:     "test.crit",
		RequireAck: true,
	}); status != http.StatusBadRequest {
		t.Fatalf("expected 400 when confirm_ack missing, got %d", status)
	}

	// Critical level (RequireAck=true): valid password + confirm_ack=1 -> 0 (ok).
	if status, msg := srv.verifyAdminConfirm(makeReq(url.Values{
		"confirm_ack":    {"1"},
		"admin_password": {"SecretPassword!1"},
	}), localInfo, adminConfirmOptions{
		Action:     "test.crit",
		RequireAck: true,
	}); status != 0 {
		t.Fatalf("expected ok for critical confirm, got %d %q", status, msg)
	}

	// Keycloak standard level: case-insensitive confirm_token match.
	kcInfo := requestContext{
		User: User{ID: 2, Username: "kc-admin", AuthSource: AuthSourceKeycloak, ExternalID: "kc:2", Role: "admin", Enabled: true},
	}
	if status, _ := srv.verifyAdminConfirm(makeReq(url.Values{"confirm_token": {"WRONG"}}), kcInfo, adminConfirmOptions{
		Action:        "test.kc",
		RequireAck:    false,
		KeycloakToken: "NAS-Images",
	}); status != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong keycloak token, got %d", status)
	}
	if status, msg := srv.verifyAdminConfirm(makeReq(url.Values{"confirm_token": {"nas-images"}}), kcInfo, adminConfirmOptions{
		Action:        "test.kc",
		RequireAck:    false,
		KeycloakToken: "NAS-Images",
	}); status != 0 {
		t.Fatalf("expected ok for matching keycloak token, got %d %q", status, msg)
	}

	// Keycloak fallback to confirm_sha256 field.
	if status, msg := srv.verifyAdminConfirm(makeReq(url.Values{
		"confirm_ack":    {"1"},
		"confirm_sha256": {"ABCD1234"},
	}), kcInfo, adminConfirmOptions{
		Action:        "test.kc.sha",
		RequireAck:    true,
		KeycloakToken: "abcd1234",
	}); status != 0 {
		t.Fatalf("expected ok for keycloak confirm_sha256 fallback, got %d %q", status, msg)
	}

	// Verify failed attempts were audited with result=error.
	var errCount int
	for _, ev := range store.audits {
		if ev.Result == "error" {
			errCount++
		}
	}
	if errCount != 4 {
		t.Fatalf("expected 4 error audit entries, got %d (%+v)", errCount, store.audits)
	}
}

func TestWithPageErrorsReturnsJSONWhenRequested(t *testing.T) {
	pageCalled := false
	page := func(w http.ResponseWriter, r *http.Request) {
		pageCalled = true
		_, _ = w.Write([]byte("<html>page</html>"))
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Неверный пароль администратора", http.StatusForbidden)
	}
	wrapped := withPageErrors(page, handler)

	// Russian user with Accept: application/json -> 403 JSON, page not rendered.
	reqRU := httptest.NewRequest(http.MethodPost, "/menu/versions/clear", nil)
	reqRU.Header.Set("Accept", "application/json")
	reqRU = reqRU.WithContext(context.WithValue(reqRU.Context(), ctxKey{}, requestContext{
		User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU},
	}))
	recRU := httptest.NewRecorder()
	wrapped(recRU, reqRU)
	if recRU.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", recRU.Code)
	}
	if pageCalled {
		t.Fatalf("page handler must not be called when Accept: application/json")
	}
	if ct := recRU.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("expected JSON content-type, got %q", ct)
	}
	var bodyRU struct {
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(recRU.Body.Bytes(), &bodyRU); err != nil {
		t.Fatalf("decode JSON: %v (%s)", err, recRU.Body.String())
	}
	if bodyRU.OK || bodyRU.Detail != "Неверный пароль администратора" {
		t.Fatalf("unexpected RU JSON body: %+v", bodyRU)
	}

	// English user with Accept: application/json -> translated message.
	reqEN := httptest.NewRequest(http.MethodPost, "/menu/versions/clear", nil)
	reqEN.Header.Set("Accept", "application/json")
	reqEN = reqEN.WithContext(context.WithValue(reqEN.Context(), ctxKey{}, requestContext{
		User: User{ID: 1, Username: "admin", Role: "admin", Language: langEN},
	}))
	recEN := httptest.NewRecorder()
	wrapped(recEN, reqEN)
	var bodyEN struct {
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(recEN.Body.Bytes(), &bodyEN); err != nil {
		t.Fatalf("decode EN JSON: %v", err)
	}
	if bodyEN.Detail != "Invalid administrator password" {
		t.Fatalf("expected translated EN detail, got %q", bodyEN.Detail)
	}

	// Regular HTML form submission still renders page.
	reqHTML := httptest.NewRequest(http.MethodPost, "/menu/versions/clear", nil)
	reqHTML.Header.Set("Accept", "text/html")
	recHTML := httptest.NewRecorder()
	wrapped(recHTML, reqHTML)
	if !pageCalled || recHTML.Code != http.StatusForbidden {
		t.Fatalf("expected HTML page render with 403, pageCalled=%v code=%d", pageCalled, recHTML.Code)
	}
}

func TestWriteIntegrationErrorJSONAndRedirect(t *testing.T) {
	reqJSON := httptest.NewRequest(http.MethodPost, "/integrations/ldap/save", nil)
	reqJSON.Header.Set("Accept", "application/json")
	reqJSON = reqJSON.WithContext(context.WithValue(reqJSON.Context(), ctxKey{}, requestContext{
		User: User{ID: 1, Username: "admin", Role: "admin", Language: langEN},
	}))
	recJSON := httptest.NewRecorder()
	writeIntegrationError(recJSON, reqJSON, http.StatusForbidden, "Неверный пароль администратора")
	if recJSON.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", recJSON.Code)
	}
	var body struct {
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(recJSON.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if body.OK || body.Detail != "Invalid administrator password" {
		t.Fatalf("unexpected JSON: %+v", body)
	}

	reqHTML := httptest.NewRequest(http.MethodPost, "/integrations/ldap/save", nil)
	recHTML := httptest.NewRecorder()
	writeIntegrationError(recHTML, reqHTML, http.StatusForbidden, "Неверный пароль администратора")
	if recHTML.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect for HTML, got %d", recHTML.Code)
	}
	if loc := recHTML.Header().Get("Location"); !strings.HasPrefix(loc, "/integrations?error=") {
		t.Fatalf("unexpected redirect location: %q", loc)
	}
}
