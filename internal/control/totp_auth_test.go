package control

import (
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"omb/internal/control/totp"
)

func TestAccount2FABeginAndEnableRejectWhenAlreadyEnabled(t *testing.T) {
	box, err := NewSecretBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	u := User{ID: 7, Username: "admin", Role: "admin", Enabled: true, TOTPEnabled: true}
	st := newFakeTOTPStore(u, "secret")
	st.secretEnc = []byte("existing-secret")
	srv := &Server{Store: st, Secrets: box}
	h := srv.Handler()

	// POST /account/2fa/begin -> 409 Conflict
	form := url.Values{"csrf": {CSRFToken("tok-1")}}
	req := httptest.NewRequest(http.MethodPost, "/account/2fa/begin", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST /account/2fa/begin when already enabled: status=%d want 409, body=%s", rec.Code, rec.Body.String())
	}

	// POST /account/2fa/enable -> 409 Conflict, existing secret untouched
	formEnable := url.Values{
		"csrf":          {CSRFToken("tok-1")},
		"pending_token": {"dummy"},
		"code":          {"123456"},
	}
	req2 := httptest.NewRequest(http.MethodPost, "/account/2fa/enable", strings.NewReader(formEnable.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusConflict {
		t.Fatalf("POST /account/2fa/enable when already enabled: status=%d want 409, body=%s", rec2.Code, rec2.Body.String())
	}
	if string(st.secretEnc) != "existing-secret" {
		t.Fatalf("existing secret was modified: %q", string(st.secretEnc))
	}
}

func TestAccount2FABeginLazilyCreatesSecretBox(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "secrets.key")
	u := User{ID: 8, Username: "admin", Role: "admin", Enabled: true, TOTPEnabled: false}
	srv := &Server{
		Store:          authOnlyStore{user: u},
		Secrets:        nil,
		SecretsKeyPath: keyPath,
	}
	h := srv.Handler()

	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			form := url.Values{"csrf": {CSRFToken("tok-1")}}
			req := httptest.NewRequest(http.MethodPost, "/account/2fa/begin", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				errs <- "begin status " + http.StatusText(rec.Code) + ": " + rec.Body.String()
			}
		}()
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/account", nil)
			req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				errs <- "account status " + http.StatusText(rec.Code)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("expected secrets key file to be created at %s: %v", keyPath, err)
	}
}

func TestTOTPRateLimitBlocksAcrossNewLoginChallenges(t *testing.T) {
	box, err := NewSecretBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	rawSecret, _, err := totp.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	encSecret, err := box.Encrypt(totpUserAAD(11), rawSecret)
	if err != nil {
		t.Fatal(err)
	}
	u := User{ID: 11, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, TOTPEnabled: true, Language: "ru", PasswordChangedAt: time.Now()}
	st := newFakeTOTPStore(u, "StrongPass123!")
	st.secretEnc = encSecret
	srv := &Server{Store: st, Secrets: box}
	h := srv.Handler()

	// Perform 5 failed TOTP attempts across 5 freshly created login challenges.
	for i := 0; i < login2FAMaxAttempts; i++ {
		loginForm := url.Values{"csrf": {"c1"}, "username": {"admin"}, "password": {"StrongPass123!"}}
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(loginForm.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "omb_login_csrf", Value: "c1"})
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/login/2fa" {
			t.Fatalf("attempt %d: expected /login/2fa, got %d %s", i+1, res.Code, res.Header().Get("Location"))
		}
		var chCookie *http.Cookie
		for _, c := range res.Result().Cookies() {
			if c.Name == login2FACookieName {
				chCookie = c
			}
		}
		if chCookie == nil {
			t.Fatalf("attempt %d: missing challenge cookie", i+1)
		}
		badForm := url.Values{"csrf": {"c2"}, "mode": {"totp"}, "code": {"000000"}}
		req2 := httptest.NewRequest(http.MethodPost, "/login/2fa", strings.NewReader(badForm.Encode()))
		req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req2.AddCookie(chCookie)
		req2.AddCookie(&http.Cookie{Name: login2FACSRFCookie, Value: "c2"})
		res2 := httptest.NewRecorder()
		h.ServeHTTP(res2, req2)
		if res2.Code != http.StatusSeeOther {
			t.Fatalf("attempt %d: expected 303, got %d", i+1, res2.Code)
		}
	}

	// 6th POST /login must be blocked by per-user TOTP lockout without creating a new challenge.
	loginForm := url.Values{"csrf": {"c1"}, "username": {"admin"}, "password": {"StrongPass123!"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(loginForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_login_csrf", Value: "c1"})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/login?error=") {
		t.Fatalf("expected lockout redirect to /login?error=..., got %d %s", res.Code, res.Header().Get("Location"))
	}
}

func TestAccount2FAStepUpAndSessionRevocation(t *testing.T) {
	box, err := NewSecretBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	u := User{ID: 12, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, Language: "ru", PasswordChangedAt: time.Now()}
	st := newFakeTOTPStore(u, "StrongPass123!")
	st.sessions["other-session"] = u
	srv := &Server{Store: st, Secrets: box}
	h := srv.Handler()

	// Enable 2FA -> must revoke other-session while keeping tok-1.
	csrf := CSRFToken("tok-1")
	req := httptest.NewRequest(http.MethodPost, "/account/2fa/begin", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	var beginResp struct {
		Secret       string `json:"secret"`
		PendingToken string `json:"pending_token"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &beginResp); err != nil {
		t.Fatal(err)
	}
	rawSecret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(beginResp.Secret)
	if err != nil {
		t.Fatal(err)
	}
	code := totp.GenerateCode(rawSecret, time.Now())
	form := url.Values{"csrf": {csrf}, "pending_token": {beginResp.PendingToken}, "code": {code}}
	req = httptest.NewRequest(http.MethodPost, "/account/2fa/enable", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("enable status=%d body=%s", res.Code, res.Body.String())
	}
	if _, ok := st.sessions["other-session"]; ok {
		t.Fatalf("expected other-session to be revoked upon 2FA enable")
	}
	if _, ok := st.sessions["tok-1"]; !ok {
		t.Fatalf("expected current session tok-1 to remain active")
	}
	var enableResp struct {
		Codes []string `json:"codes"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &enableResp); err != nil || len(enableResp.Codes) == 0 {
		t.Fatalf("missing recovery codes: %v", err)
	}

	// Regenerate recovery codes without 2FA code -> 400.
	form = url.Values{"csrf": {csrf}, "current_password": {"StrongPass123!"}}
	req = httptest.NewRequest(http.MethodPost, "/account/2fa/recovery-codes", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for regen without 2FA code, got %d", res.Code)
	}

	// Regenerate recovery codes with valid recovery code -> 200.
	form = url.Values{"csrf": {csrf}, "current_password": {"StrongPass123!"}, "code": {enableResp.Codes[0]}}
	req = httptest.NewRequest(http.MethodPost, "/account/2fa/recovery-codes", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 for regen with recovery code, got %d: %s", res.Code, res.Body.String())
	}
	var regenResp struct {
		Codes []string `json:"codes"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &regenResp); err != nil || len(regenResp.Codes) == 0 {
		t.Fatalf("missing regenerated codes: %v", err)
	}

	// Disable 2FA without 2FA code -> 400 (withPageErrors renders 400).
	form = url.Values{"csrf": {csrf}, "current_password": {"StrongPass123!"}}
	req = httptest.NewRequest(http.MethodPost, "/account/2fa/disable", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || !st.user.TOTPEnabled {
		t.Fatalf("expected 400 and 2FA still enabled without code, got %d enabled=%v", res.Code, st.user.TOTPEnabled)
	}

	// Disable 2FA with valid recovery code -> 303 and disabled.
	form = url.Values{"csrf": {csrf}, "current_password": {"StrongPass123!"}, "code": {regenResp.Codes[0]}}
	req = httptest.NewRequest(http.MethodPost, "/account/2fa/disable", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok-1"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther || st.user.TOTPEnabled {
		t.Fatalf("expected 303 and 2FA disabled with valid code, got %d enabled=%v", res.Code, st.user.TOTPEnabled)
	}
}

func TestTrustedBrowserRejectsRecoveryCodeAndDifferentUserAgent(t *testing.T) {
	box, err := NewSecretBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	rawSecret, _, err := totp.GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	encSecret, err := box.Encrypt(totpUserAAD(13), rawSecret)
	if err != nil {
		t.Fatal(err)
	}
	u := User{ID: 13, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, TOTPEnabled: true, Language: "ru", PasswordChangedAt: time.Now()}
	st := newFakeTOTPStore(u, "StrongPass123!")
	st.secretEnc = encSecret
	st.codes[totp.HashRecoveryCode("AAAA-BBBB")] = false
	srv := &Server{Store: st, Secrets: box}
	h := srv.Handler()

	// 1. Recovery code login with trust_browser=true must NOT issue omb_2fa_trust.
	chTok, _ := st.CreateLogin2FAChallenge(t.Context(), u.ID, login2FAChallengeTTL)
	form := url.Values{"csrf": {"c2"}, "mode": {"recovery"}, "code": {"AAAA-BBBB"}, "trust_browser": {"true"}}
	req := httptest.NewRequest(http.MethodPost, "/login/2fa", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Browser-A")
	req.AddCookie(&http.Cookie{Name: login2FACookieName, Value: chTok})
	req.AddCookie(&http.Cookie{Name: login2FACSRFCookie, Value: "c2"})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/" {
		t.Fatalf("recovery login status=%d loc=%s", res.Code, res.Header().Get("Location"))
	}
	for _, c := range res.Result().Cookies() {
		if c.Name == trustedBrowserCookieName && c.MaxAge >= 0 {
			t.Fatalf("omb_2fa_trust must not be issued on recovery code login")
		}
	}

	// 2. TOTP login with Browser-A issues trust cookie with 90-day MaxAge; Browser-B cannot reuse it.
	chTok2, _ := st.CreateLogin2FAChallenge(t.Context(), u.ID, login2FAChallengeTTL)
	form2 := url.Values{"csrf": {"c3"}, "mode": {"totp"}, "code": {totp.GenerateCode(rawSecret, time.Now())}, "trust_browser": {"true"}}
	req2 := httptest.NewRequest(http.MethodPost, "/login/2fa", strings.NewReader(form2.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.Header.Set("User-Agent", "Browser-A")
	req2.AddCookie(&http.Cookie{Name: login2FACookieName, Value: chTok2})
	req2.AddCookie(&http.Cookie{Name: login2FACSRFCookie, Value: "c3"})
	res2 := httptest.NewRecorder()
	h.ServeHTTP(res2, req2)
	var trustCookie *http.Cookie
	for _, c := range res2.Result().Cookies() {
		if c.Name == trustedBrowserCookieName {
			trustCookie = c
		}
	}
	if trustCookie == nil || trustCookie.MaxAge != int((90*24*time.Hour).Seconds()) {
		t.Fatalf("expected 90-day trust cookie, got %+v", trustCookie)
	}

	// Login from Browser-B with Browser-A's trust cookie must be redirected to /login/2fa.
	loginForm := url.Values{"csrf": {"lc"}, "username": {"admin"}, "password": {"StrongPass123!"}}
	req3 := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(loginForm.Encode()))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req3.Header.Set("User-Agent", "Browser-B")
	req3.AddCookie(&http.Cookie{Name: "omb_login_csrf", Value: "lc"})
	req3.AddCookie(trustCookie)
	res3 := httptest.NewRecorder()
	h.ServeHTTP(res3, req3)
	if res3.Code != http.StatusSeeOther || res3.Header().Get("Location") != "/login/2fa" {
		t.Fatalf("expected /login/2fa for mismatched User-Agent, got %d %s", res3.Code, res3.Header().Get("Location"))
	}
}
