package control

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"omb/internal/update"
)

type updateRoundTrip func(*http.Request) (*http.Response, error)

func (fn updateRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

type unreadUpload struct{ t *testing.T }

func (r unreadUpload) Read([]byte) (int, error) {
	r.t.Fatal("upload body read before authorization or size validation")
	return 0, io.EOF
}

func TestSystemUpdateUploadProtectsStream(t *testing.T) {
	for _, tc := range []struct {
		role, csrf string
		length     int64
		want       int
	}{
		{"operator", CSRFToken("test-token"), 8, 403},
		{"observer", CSRFToken("test-token"), 8, 403},
		{"admin", "", 8, 403},
		{"admin", CSRFToken("test-token"), update.MaxArchiveBytes + 1, 413},
	} {
		s := &Server{Store: authOnlyStore{user: User{ID: 1, Username: tc.role, Role: tc.role, Enabled: true}}}
		r := httptest.NewRequest("POST", "/system/update/upload", unreadUpload{t})
		r.ContentLength = tc.length
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-CSRF-Token", tc.csrf)
		r.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s: %d, want %d: %s", tc.role, w.Code, tc.want, w.Body.String())
		}
	}
}

func TestSystemUpdateRoutesAndDialog(t *testing.T) {
	var calls []string
	client := &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Method == "POST" && r.URL.Path == "/upload" {
			data, err := io.ReadAll(r.Body)
			if err != nil || string(data) != "archive-data" {
				t.Fatalf("body = %q, %v", data, err)
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"state":"ready","id":"example","release":{"current":"0.1.0","target":"0.2.0","channel":"stable"}}`))}, nil
	})}
	s := &Server{Store: authOnlyStore{user: User{ID: 1, Username: "test", Role: "admin", Enabled: true, Language: langEN}}, updateClient: client}
	page := libraryGet(t, s, "/system")
	for _, marker := range []string{`id="omb-update-dialog"`, `id="omb-update-tabs"`, `id="omb-update-check"`, `id="omb-update-upload" disabled`, `id="omb-update-card-status" hidden`, `id="omb-update-console"`, `id="omb-update-log-toggle"`, `id="omb-update-log-copy"`, `data-upd-online-check-btn="Check for updates"`, "Upload and verify", "OMB update", "Check for updates", "From archive", "Update console", "Collapse log", "Copy log"} {
		if !strings.Contains(page, marker) {
			t.Errorf("system page missing %s", marker)
		}
	}
	if strings.Contains(page, `data-online-`) || strings.Contains(page, `data-upd-online-check-btn="&#34;`) {
		t.Errorf("system page must not use data-on* attributes (html/template JS-escapes them with quotes)")
	}
	r := httptest.NewRequest("POST", "/system/update/upload", strings.NewReader("archive-data"))
	r.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	r.Header.Set("X-CSRF-Token", CSRFToken("test-token"))
	r.Header.Set("Content-Type", "application/gzip")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"target":"0.2.0"`) {
		t.Fatalf("response: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(strings.Join(calls, ","), "POST /upload") {
		t.Fatal(calls)
	}
}

func TestSystemUpdateLogEndpoint(t *testing.T) {
	var gotQuery string
	client := &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		gotQuery = r.URL.RawQuery
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(`{"id":"op1","offset":12,"next_offset":42,"size":42,"chunk":"14:00:00\tinfo\tok\n"}`)),
		}, nil
	})}
	// Non-admin is forbidden.
	for _, role := range []string{"operator", "observer"} {
		s := &Server{Store: authOnlyStore{user: User{ID: 1, Username: role, Role: role, Enabled: true}}, updateClient: client}
		r := httptest.NewRequest("GET", "/api/system/update/log?offset=12", nil)
		r.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s: got %d, want 403", role, w.Code)
		}
	}
	// Admin gets proxied log chunk.
	s := &Server{Store: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true}}, updateClient: client}
	r := httptest.NewRequest("GET", "/api/system/update/log?offset=12", nil)
	r.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 200 || gotQuery != "offset=12" || !strings.Contains(w.Body.String(), `"next_offset":42`) {
		t.Fatalf("unexpected response: code=%d query=%q body=%s", w.Code, gotQuery, w.Body.String())
	}
}

func TestSystemUpdateOnlineCheckAndFetchEndpoints(t *testing.T) {
	var calls []string
	client := &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/check":
			return &http.Response{
				StatusCode: 200,
				Body:       io.NopCloser(strings.NewReader(`{"state":"available","repo":"f0nwa/oh-my-boot_","tag":"v0.2.19","target_version":"0.2.19","asset_name":"omb-update-0.2.19-ubuntu24.04-amd64.tar.gz","asset_size":12345}`)),
			}, nil
		case "/fetch":
			return &http.Response{
				StatusCode: 202,
				Body:       io.NopCloser(strings.NewReader(`{"id":"op2","state":"checking","phase":"downloading"}`)),
			}, nil
		default:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"state":"idle"}`))}, nil
		}
	})}

	// Non-admin or missing CSRF rejected.
	for _, tc := range []struct {
		role, csrf, path string
		want             int
	}{
		{"operator", CSRFToken("test-token"), "/system/update/check", 403},
		{"observer", CSRFToken("test-token"), "/system/update/fetch", 403},
		{"admin", "", "/system/update/check", 403},
		{"admin", "", "/system/update/fetch", 403},
	} {
		s := &Server{Store: authOnlyStore{user: User{ID: 1, Username: tc.role, Role: tc.role, Enabled: true}}, updateClient: client}
		r := httptest.NewRequest("POST", tc.path, strings.NewReader(`{"tag":"v0.2.19"}`))
		r.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
		r.Header.Set("X-CSRF-Token", tc.csrf)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s: got %d, want %d", tc.role, tc.path, w.Code, tc.want)
		}
	}

	s := &Server{Store: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true}}, updateClient: client}

	// Admin POST /system/update/check
	rCheck := httptest.NewRequest("POST", "/system/update/check", nil)
	rCheck.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rCheck.Header.Set("X-CSRF-Token", CSRFToken("test-token"))
	wCheck := httptest.NewRecorder()
	s.Handler().ServeHTTP(wCheck, rCheck)
	if wCheck.Code != 200 || !strings.Contains(wCheck.Body.String(), `"tag":"v0.2.19"`) {
		t.Fatalf("check response: %d %s", wCheck.Code, wCheck.Body.String())
	}

	// Admin POST /system/update/fetch
	rFetch := httptest.NewRequest("POST", "/system/update/fetch", strings.NewReader(`{"tag":"v0.2.19"}`))
	rFetch.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rFetch.Header.Set("X-CSRF-Token", CSRFToken("test-token"))
	rFetch.Header.Set("Content-Type", "application/json")
	wFetch := httptest.NewRecorder()
	s.Handler().ServeHTTP(wFetch, rFetch)
	if wFetch.Code != 202 || !strings.Contains(wFetch.Body.String(), `"phase":"downloading"`) {
		t.Fatalf("fetch response: %d %s", wFetch.Code, wFetch.Body.String())
	}
	if !strings.Contains(strings.Join(calls, ","), "POST /check") || !strings.Contains(strings.Join(calls, ","), "POST /fetch") {
		t.Fatalf("unexpected calls: %v", calls)
	}
}
