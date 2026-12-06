package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/unattend"
)

type fakePostScriptStore struct {
	*editorStore
	nextID  int64
	scripts map[int64]PostScript
	links   []PostScriptLink
}

func newFakePostScriptStore(role, lang string) (*Server, *fakePostScriptStore, *editorAgent) {
	srv, es, ag := editorServer(role, lang)
	fs := &fakePostScriptStore{
		editorStore: es,
		nextID:      1,
		scripts:     map[int64]PostScript{},
	}
	srv.Store = fs
	return srv, fs, ag
}

func (f *fakePostScriptStore) ListPostScripts(_ context.Context, osKind string) ([]PostScript, error) {
	var out []PostScript
	for _, s := range f.scripts {
		if osKind != "" && s.OSKind != osKind {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func (f *fakePostScriptStore) PostScript(_ context.Context, id int64) (PostScript, error) {
	s, ok := f.scripts[id]
	if !ok {
		return PostScript{}, errors.New("not found")
	}
	return s, nil
}

func (f *fakePostScriptStore) CreatePostScript(_ context.Context, s PostScript) (PostScript, error) {
	s.ID = f.nextID
	f.nextID++
	now := time.Now()
	s.CreatedAt = now
	s.UpdatedAt = now
	f.scripts[s.ID] = s
	return s, nil
}

func (f *fakePostScriptStore) UpdatePostScript(_ context.Context, s PostScript) (PostScript, error) {
	prev, ok := f.scripts[s.ID]
	if !ok {
		return PostScript{}, errors.New("not found")
	}
	s.CreatedAt = prev.CreatedAt
	s.UpdatedAt = time.Now()
	f.scripts[s.ID] = s
	return s, nil
}

func (f *fakePostScriptStore) DeletePostScript(_ context.Context, id int64) error {
	if _, ok := f.scripts[id]; !ok {
		return errors.New("not found")
	}
	delete(f.scripts, id)
	var kept []PostScriptLink
	for _, l := range f.links {
		if l.PostScriptID != id {
			kept = append(kept, l)
		}
	}
	f.links = kept
	return nil
}

func (f *fakePostScriptStore) ListPostScriptLinks(_ context.Context, scriptID int64) ([]PostScriptLink, error) {
	var out []PostScriptLink
	for _, l := range f.links {
		if scriptID == 0 || l.PostScriptID == scriptID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakePostScriptStore) ListAnswerPostScriptLinks(_ context.Context, answerKind string, answerID int64) ([]PostScriptLink, error) {
	var out []PostScriptLink
	for _, l := range f.links {
		if l.AnswerKind == answerKind && l.AnswerID == answerID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakePostScriptStore) ReplaceAnswerPostScriptLinks(_ context.Context, answerKind string, answerID int64, links []PostScriptLink) error {
	var kept []PostScriptLink
	for _, l := range f.links {
		if l.AnswerKind != answerKind || l.AnswerID != answerID {
			kept = append(kept, l)
		}
	}
	for _, l := range links {
		if _, ok := f.scripts[l.PostScriptID]; ok {
			kept = append(kept, l)
		}
	}
	f.links = kept
	return nil
}

func (f *fakePostScriptStore) DeleteAnswerPostScriptLinks(_ context.Context, answerKind string, answerID int64) error {
	return f.ReplaceAnswerPostScriptLinks(context.Background(), answerKind, answerID, nil)
}

func TestPostScriptsPageAndAPI(t *testing.T) {
	srv, _, _ := newFakePostScriptStore("admin", "ru")

	// Asset served
	rec := editorGet(srv, "/assets/post-scripts.js")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ps-editor-dialog") {
		t.Fatalf("/assets/post-scripts.js: status=%d", rec.Code)
	}

	// Create Windows post-script via JSON
	form := url.Values{
		"csrf":        {CSRFToken("test-token")},
		"os_kind":     {"windows"},
		"name":        {"Disable Bing"},
		"description": {"HKLM policy"},
		"script_type": {"Reg"},
		"phase":       {"System"},
		"content":     {"Windows Registry Editor Version 5.00\n\n[HKEY_LOCAL_MACHINE\\Test]\n\"A\"=dword:00000001"},
	}
	req := httptest.NewRequest(http.MethodPost, "/scripts/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /scripts/save JSON: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK     bool              `json:"ok"`
		Script postScriptAPIItem `json:"script"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK || resp.Script.ID != 1 {
		t.Fatalf("unexpected save JSON response: %s", rec.Body.String())
	}

	// API list
	rec = editorGet(srv, "/api/post-scripts?os=windows")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Disable Bing") {
		t.Fatalf("GET /api/post-scripts: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// HTML page RU
	rec = editorGet(srv, "/scripts")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Disable Bing") || !strings.Contains(rec.Body.String(), "Пост-скрипты") {
		t.Fatalf("GET /scripts RU: status=%d", rec.Code)
	}

	// HTML page EN
	srvEN, _, _ := newFakePostScriptStore("admin", "en")
	rec = editorGet(srvEN, "/scripts")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Post-scripts") {
		t.Fatalf("GET /scripts EN: status=%d", rec.Code)
	}
}

func TestPostScriptSyncUpdatesWindowsAnswerAndRespectsLocalEdits(t *testing.T) {
	srv, fs, ag := newFakePostScriptStore("admin", "ru")
	d, err := unattend.LoadData()
	if err != nil {
		t.Fatalf("unattend.LoadData: %v", err)
	}

	oldContent := "Write-Host 'v1'"
	oldSHA := postScriptContentSHA(oldContent)
	newContent := "Write-Host 'v2'"
	ps, err := fs.CreatePostScript(t.Context(), PostScript{
		OSKind:     "windows",
		Name:       "Setup Power",
		ScriptType: "Ps1",
		Phase:      "FirstLogon",
		Content:    newContent,
		SHA256:     postScriptContentSHA(newContent),
	})
	if err != nil {
		t.Fatalf("CreatePostScript: %v", err)
	}

	// Build an existing Windows answer file with old v1 copy linked to ps.ID.
	cfg := unattend.Default()
	cfg.ScriptSettings.Scripts = []unattend.Script{{
		Name:       "Setup Power",
		Content:    oldContent,
		Phase:      "FirstLogon",
		Type:       "Ps1",
		LibraryID:  "1",
		LibrarySHA: oldSHA,
	}}
	xmlBytes, _, err := unattend.Build(d, cfg)
	if err != nil {
		t.Fatalf("unattend.Build: %v", err)
	}
	fs.answers = []WindowsAnswerVariant{{ID: 10, Title: "Win11 Lab", SHA256: "aaaa"}}
	ag.files = map[int64][]byte{10: xmlBytes}
	fs.links = []PostScriptLink{{
		PostScriptID:  ps.ID,
		AnswerKind:    "windows",
		AnswerID:      10,
		SlotIndex:     0,
		SyncedSHA256:  oldSHA,
		ContentSHA256: oldSHA,
	}}

	// Sync dialog on /scripts must show outdated count 1 and checked by default.
	rec := editorGet(srv, "/scripts")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `value="windows:10" checked`) {
		t.Fatalf("/scripts expected checked target windows:10 for clean outdated copy")
	}

	// If copy was locally edited, checkbox must NOT be checked by default.
	fs.links[0].ContentSHA256 = postScriptContentSHA("Write-Host 'custom'")
	rec = editorGet(srv, "/scripts")
	if strings.Contains(rec.Body.String(), `value="windows:10" checked`) {
		t.Fatalf("/scripts must not pre-check locally edited answer file")
	}
	if !strings.Contains(rec.Body.String(), "изменён локально") {
		t.Fatalf("/scripts expected local-edits badge")
	}

	// Execute sync for windows:10
	rec = editorPost(srv, "/scripts/1/sync", url.Values{"target": {"windows:10"}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "message=") {
		t.Fatalf("POST /scripts/1/sync: status=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	updatedXML := ag.files[10]
	reopened, _, err := unattend.Open(d, updatedXML)
	if err != nil {
		t.Fatalf("reopen synced XML: %v", err)
	}
	if len(reopened.ScriptSettings.Scripts) != 1 || reopened.ScriptSettings.Scripts[0].Content != newContent {
		t.Fatalf("synced XML content mismatch: %+v", reopened.ScriptSettings.Scripts)
	}
	if reopened.ScriptSettings.Scripts[0].LibrarySHA != ps.SHA256 {
		t.Fatalf("synced XML LibrarySHA=%q, want %q", reopened.ScriptSettings.Scripts[0].LibrarySHA, ps.SHA256)
	}
}
