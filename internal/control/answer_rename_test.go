package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type answerRenameStore struct {
	authOnlyStore
	windows map[int64]WindowsAnswerVariant
	ubuntu  map[int64]UbuntuAutoinstallSummary
	audits  []string
}

func (s *answerRenameStore) WindowsAnswers(context.Context) ([]WindowsAnswerVariant, error) {
	out := make([]WindowsAnswerVariant, 0, len(s.windows))
	for _, v := range s.windows {
		out = append(out, v)
	}
	return out, nil
}

func (s *answerRenameStore) UbuntuAutoinstalls(context.Context) ([]UbuntuAutoinstallSummary, error) {
	out := make([]UbuntuAutoinstallSummary, 0, len(s.ubuntu))
	for _, v := range s.ubuntu {
		out = append(out, v)
	}
	return out, nil
}

func (s *answerRenameStore) SetWindowsAnswerMetadata(_ context.Context, id int64, title, description string) error {
	v, ok := s.windows[id]
	if !ok {
		return pgx.ErrNoRows
	}
	v.Title = title
	v.Description = description
	s.windows[id] = v
	return nil
}

func (s *answerRenameStore) SetUbuntuAutoinstallMetadata(_ context.Context, id int64, title, description string) error {
	v, ok := s.ubuntu[id]
	if !ok {
		return pgx.ErrNoRows
	}
	v.Title = title
	v.Description = description
	s.ubuntu[id] = v
	return nil
}

func (s *answerRenameStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	s.audits = append(s.audits, action+"|"+result+"|"+detail)
	return nil
}

func newAnswerRenameServer(role string, store *answerRenameStore) (*Server, string, string) {
	store.user = User{ID: 7, Username: role, Role: role, Language: "ru"}
	token := "tok-" + role
	s := &Server{Store: store}
	return s, token, CSRFToken(token)
}

func TestSafeAnswersReturnURL(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", "/answers"},
		{"/answers", "/answers"},
		{"/answers?q=win&sort=title&dir=desc&message=old", "/answers?dir=desc&q=win&sort=title"},
		{"/images?q=win", "/answers"},
		{"//evil.example/answers", "/answers"},
		{"https://evil.example/answers", "/answers"},
	}
	for _, tc := range cases {
		if got := safeAnswersReturnURL(tc.in); got != tc.want {
			t.Errorf("safeAnswersReturnURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAnswerRenameWindowsAndUbuntu(t *testing.T) {
	sha := strings.Repeat("a", 64)
	store := &answerRenameStore{
		windows: map[int64]WindowsAnswerVariant{
			4: {ID: 4, Title: "Win 11 Lab", SHA256: sha, State: "ready"},
		},
		ubuntu: map[int64]UbuntuAutoinstallSummary{
			2: {ID: 2, Title: "Ubuntu 24.04", SHA256: sha, State: "validated"},
		},
	}

	post := func(s *Server, token, csrf, path string, form url.Values) *httptest.ResponseRecorder {
		form.Set("csrf", csrf)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		return res
	}

	// Operator can update Windows script title + description (UTF-8 multiline) and preserve filters.
	sOp, tokOp, csrfOp := newAnswerRenameServer("operator", store)
	res := post(sOp, tokOp, csrfOp, "/answers/windows/4/metadata", url.Values{
		"title":       {"Офис Windows 11 № 1"},
		"description": {"  Авторазметка GPT\r\nДля ноутбуков Dell  "},
		"return_to":   {"/answers?q=win&sort=title&dir=asc&message=stale"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("windows metadata: code=%d body=%s", res.Code, res.Body.String())
	}
	loc := res.Header().Get("Location")
	if !strings.HasPrefix(loc, "/answers?dir=asc&q=win&sort=title&message=") {
		t.Fatalf("unexpected redirect location: %q", loc)
	}
	if store.windows[4].Title != "Офис Windows 11 № 1" {
		t.Fatalf("windows title not updated: %q", store.windows[4].Title)
	}
	if store.windows[4].Description != "Авторазметка GPT\nДля ноутбуков Dell" {
		t.Fatalf("windows description not normalized/updated: %q", store.windows[4].Description)
	}

	// Admin can update Ubuntu script title + description and return to /ubuntu-autoinstall/{id}.
	sAdm, tokAdm, csrfAdm := newAnswerRenameServer("admin", store)
	res = post(sAdm, tokAdm, csrfAdm, "/answers/ubuntu/2/metadata", url.Values{
		"title":       {"Ubuntu 24.04 Офис"},
		"description": {"NetworkManager + mirror.yandex.ru"},
		"return_to":   {"/ubuntu-autoinstall/2"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("ubuntu metadata: code=%d body=%s", res.Code, res.Body.String())
	}
	if loc := res.Header().Get("Location"); !strings.HasPrefix(loc, "/ubuntu-autoinstall/2?message=") {
		t.Fatalf("unexpected ubuntu redirect location: %q", loc)
	}
	if store.ubuntu[2].Title != "Ubuntu 24.04 Офис" || store.ubuntu[2].Description != "NetworkManager + mirror.yandex.ru" {
		t.Fatalf("ubuntu metadata not updated: %+v", store.ubuntu[2])
	}

	audits := strings.Join(store.audits, "\n")
	if !strings.Contains(audits, "windows-answer.metadata|ok|id=4 title=Офис Windows 11 № 1") {
		t.Fatalf("missing windows audit: %v", store.audits)
	}
	if !strings.Contains(audits, "ubuntu-autoinstall.metadata|ok|id=2 title=Ubuntu 24.04 Офис") {
		t.Fatalf("missing ubuntu audit: %v", store.audits)
	}

	// Validation errors and missing IDs.
	for _, tc := range []struct {
		path  string
		title string
		desc  string
		want  int
	}{
		{"/answers/windows/4/metadata", "   ", "", http.StatusBadRequest},
		{"/answers/windows/4/metadata", strings.Repeat("а", 81), "", http.StatusBadRequest},
		{"/answers/ubuntu/2/metadata", "bad\nname", "", http.StatusBadRequest},
		{"/answers/windows/4/metadata", "Valid", strings.Repeat("б", 401), http.StatusBadRequest},
		{"/answers/ubuntu/2/metadata", "Valid", "bad\x00desc", http.StatusBadRequest},
		{"/answers/other/2/metadata", "Valid", "", http.StatusNotFound},
		{"/answers/windows/999/metadata", "Valid", "", http.StatusNotFound},
		{"/answers/ubuntu/999/metadata", "Valid", "", http.StatusNotFound},
	} {
		got := post(sAdm, tokAdm, csrfAdm, tc.path, url.Values{"title": {tc.title}, "description": {tc.desc}})
		if got.Code != tc.want {
			t.Errorf("POST %s title=%q desc=%q: got %d, want %d", tc.path, tc.title, tc.desc, got.Code, tc.want)
		}
	}

	// Observer is forbidden.
	sObs, tokObs, csrfObs := newAnswerRenameServer("observer", store)
	gotObs := post(sObs, tokObs, csrfObs, "/answers/windows/4/metadata", url.Values{"title": {"Nope"}})
	if gotObs.Code != http.StatusForbidden {
		t.Fatalf("observer metadata got %d, want 403", gotObs.Code)
	}
}

func TestAnswersPageRendersRenameControlsForNonObserversOnly(t *testing.T) {
	sha := strings.Repeat("b", 64)
	store := &answerRenameStore{
		windows: map[int64]WindowsAnswerVariant{
			4: {ID: 4, Title: "Win 11", Description: "Описание Windows скрипта", SHA256: sha, State: "ready"},
		},
		ubuntu: map[int64]UbuntuAutoinstallSummary{
			2: {ID: 2, Title: "Ubuntu 24.04", Description: "Описание Ubuntu YAML", SHA256: sha, State: "validated"},
		},
	}

	for _, role := range []string{"admin", "operator", "observer"} {
		s, tok, _ := newAnswerRenameServer(role, store)
		req := httptest.NewRequest(http.MethodGet, "/answers", nil)
		req.AddCookie(&http.Cookie{Name: "omb_session", Value: tok})
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("GET /answers (%s): code=%d", role, res.Code)
		}
		body := res.Body.String()
		wantControls := role != "observer"
		if got := strings.Contains(body, `data-meta-kind="windows"`); got != wantControls {
			t.Errorf("%s: windows metadata button present=%v, want %v", role, got, wantControls)
		}
		if got := strings.Contains(body, `data-meta-kind="ubuntu"`); got != wantControls {
			t.Errorf("%s: ubuntu metadata button present=%v, want %v", role, got, wantControls)
		}
		if got := strings.Contains(body, `id="answer-metadata-dialog"`); got != wantControls {
			t.Errorf("%s: metadata dialog present=%v, want %v", role, got, wantControls)
		}
		if !strings.Contains(body, "Описание Windows скрипта") || !strings.Contains(body, "Описание Ubuntu YAML") {
			t.Errorf("%s: descriptions not rendered on /answers", role)
		}
	}

	// Filtering /answers?q=... matches description text.
	s, tok, _ := newAnswerRenameServer("observer", store)
	req := httptest.NewRequest(http.MethodGet, "/answers?q="+url.QueryEscape("Ubuntu YAML"), nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: tok})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /answers?q=: code=%d", res.Code)
	}
	body := res.Body.String()
	if !strings.Contains(body, "Ubuntu 24.04") || strings.Contains(body, "Win 11") {
		t.Fatalf("search by description failed: body=%s", body)
	}
}
