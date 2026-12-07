package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type answerChecksHTTPStore struct {
	Store
	user      User
	readError bool
}

func (s answerChecksHTTPStore) Session(context.Context, string) (User, error) { return s.user, nil }
func (s answerChecksHTTPStore) LatestAnswerChecks(ctx context.Context) ([]AnswerCheck, error) {
	if s.readError {
		return nil, errors.New("offline")
	}
	return s.Store.LatestAnswerChecks(ctx)
}

func (s answerChecksHTTPStore) LatestAnswerChecksByProfile(ctx context.Context) ([]AnswerCheck, error) {
	if s.readError {
		return nil, errors.New("offline")
	}
	return s.Store.LatestAnswerChecksByProfile(ctx)
}

func TestAnswerChecksHTTP(t *testing.T) {
	ctx := context.Background()
	store := installationTestStore(t)
	user, win, ubuntu, _ := answerCheckFixtures(t, store)
	backend := &answerChecksHTTPStore{Store: store, user: User{ID: user, Username: "checker", Role: "operator", Enabled: true}}
	s := &Server{Store: backend}
	path := fmt.Sprintf("/answers/windows/%d/checks", win.ID)
	form := url.Values{"sha256": {win.SHA256}, "result": {"success"}, "machine": {"VM 113"}, "comment": {"<img src=x onerror=alert(1)>"}, "author": {"forged"}}
	res := menuPost(t, s, path, form)
	if res.Code != http.StatusOK {
		t.Fatalf("record: %d %s", res.Code, res.Body.String())
	}
	for range 23 {
		if err := store.SaveAnswerCheck(ctx, AnswerCheck{Kind: "windows", AnswerID: win.ID, SHA256: win.SHA256, Result: "failure", UserID: user}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(p string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		s.Handler().ServeHTTP(r, accountRequest("GET", p, nil))
		return r
	}
	page := get(path)
	var history struct {
		Checks []AnswerCheck `json:"checks"`
		Next   int64         `json:"next"`
		SHA256 string        `json:"sha256"`
	}
	if page.Code != 200 || json.Unmarshal(page.Body.Bytes(), &history) != nil || len(history.Checks) != 20 || history.Next <= 0 || history.SHA256 != win.SHA256 {
		t.Fatalf("history: %d %s", page.Code, page.Body.String())
	}
	page = get(fmt.Sprintf("%s?before=%d", path, history.Next))
	history.Checks = nil
	if json.Unmarshal(page.Body.Bytes(), &history) != nil || len(history.Checks) != 4 || history.Checks[3].Author != "checker" {
		t.Fatalf("older: %s", page.Body.String())
	}
	maximum := url.Values{"sha256": {win.SHA256}, "result": {"success"}, "machine": {strings.Repeat("😀", 200)}, "comment": {strings.Repeat("界", 2000)}}
	if got := menuPost(t, s, path, maximum); got.Code != http.StatusOK {
		t.Fatalf("valid Unicode maximum: %d %s", got.Code, got.Body.String())
	}
	if got := menuPost(t, s, path, url.Values{"sha256": {win.SHA256}, "result": {"success"}, "comment": {strings.Repeat("x", 40000)}}); got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized form: %d %s", got.Code, got.Body.String())
	}
	for _, tc := range []struct {
		key, value string
		status     int
	}{{"result", "invalid", 400}, {"sha256", strings.Repeat("b", 64), 409}, {"machine", strings.Repeat("x", 201), 400}, {"comment", strings.Repeat("я", 2001), 400}} {
		f := url.Values{"sha256": {win.SHA256}, "result": {"success"}}
		f.Set(tc.key, tc.value)
		if got := menuPost(t, s, path, f); got.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.key, got.Code, got.Body.String())
		}
	}
	for _, p := range []string{"/answers/invalid/1/checks", "/answers/windows/no/checks", "/answers/windows/-1/checks"} {
		if got := get(p); got.Code != 400 {
			t.Fatalf("bad path %s: %d", p, got.Code)
		}
	}
	if got := get("/answers/windows/99999/checks"); got.Code != 404 {
		t.Fatalf("missing: %d", got.Code)
	}
	if got := get(path + "?before=bad"); got.Code != 400 {
		t.Fatalf("cursor: %d", got.Code)
	}
	request := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(&http.Cookie{Name: "omb_session", Value: "different-token"})
	noCSRF := httptest.NewRecorder()
	s.Handler().ServeHTTP(noCSRF, request)
	if noCSRF.Code != 403 {
		t.Fatalf("CSRF: %d", noCSRF.Code)
	}
	backend.user.Role = "observer"
	if got := menuPost(t, s, path, form); got.Code != 403 {
		t.Fatalf("observer: %d", got.Code)
	}
	if got := get(path); got.Code != 200 {
		t.Fatalf("observer history: %d", got.Code)
	}
	backend.user.Role = "operator"
	if got := menuPost(t, s, fmt.Sprintf("/answers/ubuntu/%d/checks", ubuntu.ID), url.Values{"sha256": {ubuntu.SHA256}, "result": {"success"}}); got.Code != 200 {
		t.Fatalf("ubuntu: %d %s", got.Code, got.Body.String())
	}
	backend.readError = true
	body := libraryGet(t, s, "/answers")
	if !strings.Contains(body, "Сведения недоступны") {
		t.Fatal("read error shown as untested")
	}
}

func TestAnswerChecksPageActions(t *testing.T) {
	for _, role := range []string{"admin", "operator", "observer"} {
		data := samplePageData(langRU)
		data.Info.User.Role = role
		data.AnswerChecksKnown = true
		data.WindowsChecks = map[int64]AnswerCheck{
			data.WindowsAnswerVariants[0].ID: {
				ID:        1,
				Kind:      "windows",
				AnswerID:  data.WindowsAnswerVariants[0].ID,
				SHA256:    data.WindowsAnswerVariants[0].SHA256,
				Result:    "success",
				Author:    "vlad",
				CreatedAt: data.WindowsAnswerVariants[0].CreatedAt,
			},
		}
		data.UbuntuAutoinstalls = []UbuntuAutoinstallSummary{{ID: 41, Title: "Ubuntu", SHA256: strings.Repeat("b", 64), State: "validated"}}
		body := renderPage("answers", data)
		if strings.Contains(body, "Установка ОС не проверялась") {
			t.Fatal("obsolete permanent claim")
		}
		if strings.Count(body, `>Проверки по образам</th>`) != 2 {
			t.Fatal("missing shared check column")
		}
		if !strings.Contains(body, `name="windows_profile_id"`) {
			t.Fatal("check dialog missing windows_profile_id selector")
		}
		for _, want := range []string{`id="answer-check-dialog"`, `data-answer-history`, `data-check-kind="windows"`, `data-check-edit-banner`, `data-edit-label`, `data-delete-label`, `data-delete-confirm`} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %s", role, want)
			}
		}
		if strings.Count(body, `data-answer-history`) != 1 {
			t.Fatalf("%s expected history button only for checked row, got %d", role, strings.Count(body, `data-answer-history`))
		}
		if role != "observer" && !strings.Contains(body, `data-check-kind="ubuntu"`) {
			t.Fatalf("%s missing ubuntu check action", role)
		}
		if strings.Contains(body, `data-answer-check-open`) != (role != "observer") {
			t.Fatalf("wrong edit permissions: %s", role)
		}
	}
}

func TestAnswerChecksEditAndDeletePermissionsAndAudit(t *testing.T) {
	ctx := context.Background()
	store := installationTestStore(t)
	ownerID, win, ubuntu, profile1 := answerCheckFixtures(t, store)

	profile2, err := store.CreateWindowsProfile(ctx, WindowsProfileSource{
		StorageID: 1, Path: "check2.iso", StorageRoot: "/iso", Size: 200, Modified: win.CreatedAt, Title: "Win11 24H2", Folder: "Windows",
	})
	if err != nil {
		t.Fatal(err)
	}
	var otherOpID, adminID int64
	if err := store.Pool.QueryRow(ctx, `INSERT INTO users(username,password_hash,role) VALUES('otherop','unused','operator') RETURNING id`).Scan(&otherOpID); err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `INSERT INTO users(username,password_hash,role) VALUES('adm','unused','admin') RETURNING id`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}

	if err := store.SaveAnswerCheck(ctx, AnswerCheck{
		Kind: "windows", AnswerID: win.ID, SHA256: win.SHA256, WindowsProfileID: profile1.ID, Result: "success", Machine: "Old VM", Comment: "First", UserID: ownerID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAnswerCheck(ctx, AnswerCheck{
		Kind: "windows", AnswerID: win.ID, SHA256: win.SHA256, WindowsProfileID: profile2.ID, Result: "failure", Machine: "New VM", Comment: "Typo", UserID: ownerID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveAnswerCheck(ctx, AnswerCheck{
		Kind: "ubuntu", AnswerID: ubuntu.ID, SHA256: ubuntu.SHA256, ProfileTitle: "Ubuntu Desktop 24.04", Result: "success", Machine: "HP", Comment: "Initial", UserID: ownerID,
	}); err != nil {
		t.Fatal(err)
	}

	winHist, err := store.AnswerCheckHistory(ctx, "windows", win.ID, 0)
	if err != nil || len(winHist) != 2 {
		t.Fatalf("winHist=%+v err=%v", winHist, err)
	}
	newest := winHist[0]
	older := winHist[1]

	ubuntuHist, err := store.AnswerCheckHistory(ctx, "ubuntu", ubuntu.ID, 0)
	if err != nil || len(ubuntuHist) != 1 {
		t.Fatalf("ubuntuHist=%+v err=%v", ubuntuHist, err)
	}
	ubuntuCheck := ubuntuHist[0]

	backend := &answerChecksHTTPStore{Store: store, user: User{ID: ownerID, Username: "checker", Role: "operator", Enabled: true}}
	s := &Server{Store: backend}

	getHistory := func(kind string, id int64) []AnswerCheck {
		t.Helper()
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, accountRequest("GET", fmt.Sprintf("/answers/%s/%d/checks", kind, id), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET history: %d %s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Checks []AnswerCheck `json:"checks"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		return payload.Checks
	}

	// Owner sees can_manage=true on own checks.
	for _, c := range getHistory("windows", win.ID) {
		if !c.CanManage {
			t.Fatalf("owner expected can_manage=true on check %d", c.ID)
		}
	}

	// Another operator sees can_manage=false and gets 403 on edit and delete.
	backend.user = User{ID: otherOpID, Username: "otherop", Role: "operator", Enabled: true}
	for _, c := range getHistory("windows", win.ID) {
		if c.CanManage {
			t.Fatalf("other operator expected can_manage=false on check %d", c.ID)
		}
	}
	editNewestPath := fmt.Sprintf("/answers/windows/%d/checks/%d/edit", win.ID, newest.ID)
	deleteNewestPath := fmt.Sprintf("/answers/windows/%d/checks/%d/delete", win.ID, newest.ID)
	if got := menuPost(t, s, editNewestPath, url.Values{"result": {"success"}, "machine": {"Hacked"}}); got.Code != http.StatusForbidden {
		t.Fatalf("other operator edit: %d %s", got.Code, got.Body.String())
	}
	if got := menuPost(t, s, deleteNewestPath, url.Values{}); got.Code != http.StatusForbidden {
		t.Fatalf("other operator delete: %d %s", got.Code, got.Body.String())
	}

	// Observer sees can_manage=false and gets 403.
	backend.user = User{ID: ownerID, Username: "checker", Role: "observer", Enabled: true}
	for _, c := range getHistory("windows", win.ID) {
		if c.CanManage {
			t.Fatalf("observer expected can_manage=false")
		}
	}
	if got := menuPost(t, s, editNewestPath, url.Values{"result": {"success"}}); got.Code != http.StatusForbidden {
		t.Fatalf("observer edit: %d", got.Code)
	}
	if got := menuPost(t, s, deleteNewestPath, url.Values{}); got.Code != http.StatusForbidden {
		t.Fatalf("observer delete: %d", got.Code)
	}

	// Owner edits their own Windows check: result, profile, machine, comment change; sha256, author, created_at stay immutable; updated_at is set.
	backend.user = User{ID: ownerID, Username: "checker", Role: "operator", Enabled: true}
	editRes := menuPost(t, s, editNewestPath, url.Values{
		"windows_profile_id": {fmt.Sprintf("%d", profile1.ID)},
		"result":             {"success"},
		"machine":            {"ThinkPad T14"},
		"comment":            {"Fixed comment"},
	})
	if editRes.Code != http.StatusOK {
		t.Fatalf("owner edit: %d %s", editRes.Code, editRes.Body.String())
	}
	var editResp struct {
		OK    bool        `json:"ok"`
		Check AnswerCheck `json:"check"`
	}
	if err := json.Unmarshal(editRes.Body.Bytes(), &editResp); err != nil || !editResp.OK {
		t.Fatalf("bad edit json: %v %s", err, editRes.Body.String())
	}
	if editResp.Check.Result != "success" || editResp.Check.WindowsProfileID != profile1.ID || editResp.Check.ProfileTitle != profile1.Title || editResp.Check.Machine != "ThinkPad T14" || editResp.Check.Comment != "Fixed comment" {
		t.Fatalf("unexpected edited check: %+v", editResp.Check)
	}
	if editResp.Check.SHA256 != newest.SHA256 || editResp.Check.Author != newest.Author || !editResp.Check.CreatedAt.Equal(newest.CreatedAt) || editResp.Check.UpdatedAt == nil {
		t.Fatalf("immutable fields or updated_at violated: before=%+v after=%+v", newest, editResp.Check)
	}

	// Oversized edit form (>32 KiB) returns 413.
	if got := menuPost(t, s, editNewestPath, url.Values{"result": {"success"}, "comment": {strings.Repeat("x", 40000)}}); got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized edit: %d", got.Code)
	}
	// Mismatched answer/check id returns 404.
	if got := menuPost(t, s, fmt.Sprintf("/answers/windows/%d/checks/%d/edit", win.ID, ubuntuCheck.ID), url.Values{"result": {"success"}}); got.Code != http.StatusNotFound {
		t.Fatalf("mismatched edit: %d", got.Code)
	}

	// Admin can edit another user's Ubuntu check (preserving profile_title) and delete another user's Windows check.
	backend.user = User{ID: adminID, Username: "adm", Role: "admin", Enabled: true}
	for _, c := range getHistory("windows", win.ID) {
		if !c.CanManage {
			t.Fatalf("admin expected can_manage=true on check %d", c.ID)
		}
	}
	ubuntuEditRes := menuPost(t, s, fmt.Sprintf("/answers/ubuntu/%d/checks/%d/edit", ubuntu.ID, ubuntuCheck.ID), url.Values{
		"result":  {"failure"},
		"machine": {"Dell 5440"},
		"comment": {"Network timeout"},
	})
	if ubuntuEditRes.Code != http.StatusOK {
		t.Fatalf("admin ubuntu edit: %d %s", ubuntuEditRes.Code, ubuntuEditRes.Body.String())
	}
	var ubuntuEditResp struct {
		OK    bool        `json:"ok"`
		Check AnswerCheck `json:"check"`
	}
	if err := json.Unmarshal(ubuntuEditRes.Body.Bytes(), &ubuntuEditResp); err != nil || ubuntuEditResp.Check.ProfileTitle != "Ubuntu Desktop 24.04" || ubuntuEditResp.Check.Result != "failure" {
		t.Fatalf("ubuntu edit mismatch: %v %+v", err, ubuntuEditResp)
	}

	// Delete newest Windows check -> LatestAnswerChecks falls back to older check.
	delRes := menuPost(t, s, deleteNewestPath, url.Values{})
	if delRes.Code != http.StatusOK {
		t.Fatalf("admin delete: %d %s", delRes.Code, delRes.Body.String())
	}
	remaining := getHistory("windows", win.ID)
	if len(remaining) != 1 || remaining[0].ID != older.ID {
		t.Fatalf("expected only older check %d, got %+v", older.ID, remaining)
	}
	latest, err := store.LatestAnswerChecks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var foundWin bool
	for _, c := range latest {
		if c.Kind == "windows" && c.AnswerID == win.ID {
			foundWin = true
			if c.ID != older.ID {
				t.Fatalf("LatestAnswerChecks did not roll back to %d: %+v", older.ID, c)
			}
		}
	}
	if !foundWin {
		t.Fatalf("windows check missing from LatestAnswerChecks: %+v", latest)
	}

	// Verify audit events recorded for update and delete.
	var updateAudits, deleteAudits int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action='answer-check.update' AND result='ok'`).Scan(&updateAudits); err != nil || updateAudits != 2 {
		t.Fatalf("updateAudits=%d err=%v", updateAudits, err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action='answer-check.delete' AND result='ok'`).Scan(&deleteAudits); err != nil || deleteAudits != 1 {
		t.Fatalf("deleteAudits=%d err=%v", deleteAudits, err)
	}
}
