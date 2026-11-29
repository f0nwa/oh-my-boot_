package control

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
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
