package control

import (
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
