package control

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"omb/internal/agent"
)

type answerDescriptionStore struct {
	authOnlyStore
	windows map[int64]WindowsAnswerVariant
	ubuntu  map[int64]UbuntuAutoinstallFile
	nextWin int64
	nextUbu int64
}

func (s *answerDescriptionStore) WindowsAnswers(context.Context) ([]WindowsAnswerVariant, error) {
	out := make([]WindowsAnswerVariant, 0, len(s.windows))
	for _, v := range s.windows {
		out = append(out, v)
	}
	return out, nil
}

func (s *answerDescriptionStore) WindowsAnswer(_ context.Context, id int64) (WindowsAnswerVariant, error) {
	v, ok := s.windows[id]
	if !ok {
		return WindowsAnswerVariant{}, os.ErrNotExist
	}
	return v, nil
}

func (s *answerDescriptionStore) CreateWindowsAnswer(_ context.Context, v WindowsAnswerVariant) (WindowsAnswerVariant, error) {
	s.nextWin++
	v.ID = s.nextWin
	v.State = "pending"
	s.windows[v.ID] = v
	return v, nil
}

func (s *answerDescriptionStore) UpdateWindowsAnswer(_ context.Context, v WindowsAnswerVariant) (WindowsAnswerVariant, error) {
	v.State = "ready"
	s.windows[v.ID] = v
	return v, nil
}

func (s *answerDescriptionStore) SetWindowsAnswerState(_ context.Context, id int64, state, lastErr string) error {
	v := s.windows[id]
	v.State = state
	v.Error = lastErr
	s.windows[id] = v
	return nil
}

func (s *answerDescriptionStore) UbuntuAutoinstalls(context.Context) ([]UbuntuAutoinstallSummary, error) {
	out := make([]UbuntuAutoinstallSummary, 0, len(s.ubuntu))
	for _, f := range s.ubuntu {
		out = append(out, UbuntuAutoinstallSummary{
			ID:          f.ID,
			Title:       f.Title,
			Description: f.Description,
			SourceKind:  f.SourceKind,
			SHA256:      f.SHA256,
			State:       f.State,
			DiskMode:    f.DiskMode,
			DiskSerial:  f.DiskSerial,
		})
	}
	return out, nil
}

func (s *answerDescriptionStore) UbuntuAutoinstall(_ context.Context, id int64) (UbuntuAutoinstallFile, error) {
	f, ok := s.ubuntu[id]
	if !ok {
		return UbuntuAutoinstallFile{}, os.ErrNotExist
	}
	return f, nil
}

func (s *answerDescriptionStore) CreateUbuntuAutoinstall(_ context.Context, f UbuntuAutoinstallFile) (UbuntuAutoinstallFile, error) {
	s.nextUbu++
	f.ID = s.nextUbu
	s.ubuntu[f.ID] = f
	return f, nil
}

func (s *answerDescriptionStore) UpdateUbuntuAutoinstall(_ context.Context, f UbuntuAutoinstallFile) (UbuntuAutoinstallFile, error) {
	s.ubuntu[f.ID] = f
	return f, nil
}

type noopWindowsAnswerAgent struct{}

func (noopWindowsAnswerAgent) PrepareWindowsAnswer(context.Context, agent.WindowsAnswerRequest) error {
	return nil
}
func (noopWindowsAnswerAgent) CheckWindowsAnswer(context.Context, agent.WindowsAnswerCheck) error {
	return nil
}
func (noopWindowsAnswerAgent) RemoveWindowsAnswer(context.Context, int64) error        { return nil }
func (noopWindowsAnswerAgent) ReadWindowsAnswer(context.Context, int64) ([]byte, error) {
	return nil, os.ErrNotExist
}

func TestAnswerUploadStoresAndValidatesDescription(t *testing.T) {
	store := &answerDescriptionStore{
		windows: map[int64]WindowsAnswerVariant{},
		ubuntu:  map[int64]UbuntuAutoinstallFile{},
	}
	store.user = User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}
	token := "tok-desc"
	csrf := CSRFToken(token)
	s := &Server{Store: store, WindowsAnswers: noopWindowsAnswerAgent{}}

	postMultipart := func(path, title, desc, filename, content string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("csrf", csrf)
		_ = mw.WriteField("title", title)
		_ = mw.WriteField("description", desc)
		fw, _ := mw.CreateFormFile("file", filename)
		_, _ = fw.Write([]byte(content))
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, path, &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		return res
	}

	validXML := `<?xml version="1.0" encoding="utf-8"?><unattend xmlns="urn:schemas-microsoft-com:unattend"></unattend>`
	res := postMultipart("/answers/upload", "Win Corporate", "  Для Dell Latitude\r\nБез BitLocker  ", "autounattend.xml", validXML)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("windows upload: code=%d body=%s", res.Code, res.Body.String())
	}
	if got := store.windows[1].Description; got != "Для Dell Latitude\nБез BitLocker" {
		t.Fatalf("windows uploaded description = %q", got)
	}

	// Too long description rejected for Windows upload.
	resBadWin := postMultipart("/answers/upload", "Win TooLong", strings.Repeat("x", 401), "autounattend.xml", validXML)
	if resBadWin.Code != http.StatusBadRequest {
		t.Fatalf("windows upload long desc: got %d, want 400", resBadWin.Code)
	}

	validYAML := "#cloud-config\nautoinstall:\n  version: 1\n  identity:\n    hostname: lab\n    username: user\n    password: '$6$rounds=4096$salt$hash'\n"
	resU := postMultipart("/ubuntu-autoinstall/upload", "Ubuntu Mirror", "NetworkManager + Yandex", "user-data", validYAML)
	if resU.Code != http.StatusSeeOther {
		t.Fatalf("ubuntu upload: code=%d body=%s", resU.Code, resU.Body.String())
	}
	if got := store.ubuntu[1].Description; got != "NetworkManager + Yandex" {
		t.Fatalf("ubuntu uploaded description = %q", got)
	}

	// Too long description rejected for Ubuntu upload.
	resBadU := postMultipart("/ubuntu-autoinstall/upload", "Ubuntu TooLong", strings.Repeat("y", 401), "user-data", validYAML)
	if resBadU.Code != http.StatusBadRequest {
		t.Fatalf("ubuntu upload long desc: got %d, want 400", resBadU.Code)
	}

	// Uploaded Ubuntu view page renders description and metadata edit dialog.
	reqView := httptest.NewRequest(http.MethodGet, "/ubuntu-autoinstall/1", nil)
	reqView.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	resView := httptest.NewRecorder()
	s.Handler().ServeHTTP(resView, reqView)
	if resView.Code != http.StatusOK {
		t.Fatalf("GET /ubuntu-autoinstall/1: code=%d", resView.Code)
	}
	viewBody := html.UnescapeString(resView.Body.String())
	if !strings.Contains(viewBody, "NetworkManager + Yandex") || !strings.Contains(viewBody, `id="answer-metadata-dialog"`) {
		t.Fatalf("ubuntu view missing description or metadata dialog: %s", viewBody)
	}

	// /installations/new renders both Windows and Ubuntu descriptions.
	reqNew := httptest.NewRequest(http.MethodGet, "/installations/new", nil)
	reqNew.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	resNew := httptest.NewRecorder()
	s.Handler().ServeHTTP(resNew, reqNew)
	if resNew.Code != http.StatusOK {
		t.Fatalf("GET /installations/new: code=%d", resNew.Code)
	}
	newBody := html.UnescapeString(resNew.Body.String())
	if !strings.Contains(newBody, "Для Dell Latitude") || !strings.Contains(newBody, "NetworkManager + Yandex") {
		t.Fatalf("/installations/new missing script descriptions")
	}

	// Global search ⌘K finds both Windows and Ubuntu scripts by description.
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"BitLocker", "Win Corporate"},
		{"Yandex", "Ubuntu Mirror"},
	} {
		reqSearch := httptest.NewRequest(http.MethodGet, "/search?format=json&q="+url.QueryEscape(tc.query), nil)
		reqSearch.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
		resSearch := httptest.NewRecorder()
		s.Handler().ServeHTTP(resSearch, reqSearch)
		if resSearch.Code != http.StatusOK {
			t.Fatalf("search %q: code=%d", tc.query, resSearch.Code)
		}
		var results []searchResult
		if err := json.Unmarshal(resSearch.Body.Bytes(), &results); err != nil {
			t.Fatalf("search %q decode: %v", tc.query, err)
		}
		found := false
		for _, item := range results {
			if item.Title == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("search %q did not match %q: %+v", tc.query, tc.want, results)
		}
	}
}
