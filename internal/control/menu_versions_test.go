package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type menuVersionsMockStore struct {
	authOnlyStore
	versions     []MenuVersion
	adminPass    string
	clearedCalls int
	audits       []string
}

func (m *menuVersionsMockStore) VerifyLocalPasswordByID(_ context.Context, _ int64, password string) error {
	if password == "" || password != m.adminPass {
		return errors.New("wrong password")
	}
	return nil
}

func (m *menuVersionsMockStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	m.audits = append(m.audits, action+":"+result+":"+detail)
	return nil
}

func (m *menuVersionsMockStore) ClearMenuHistory(_ context.Context, restampedScript, restampedSHA256 string) (MenuVersion, int64, error) {
	m.clearedCalls++
	var active MenuVersion
	var found bool
	for _, v := range m.versions {
		if v.Active {
			active = v
			found = true
			break
		}
	}
	deleted := int64(len(m.versions))
	if !found {
		m.versions = nil
		return MenuVersion{}, deleted, nil
	}
	active.ID = 1
	if restampedScript != "" && restampedSHA256 != "" {
		active.Script = restampedScript
		active.SHA256 = restampedSHA256
	}
	m.versions = []MenuVersion{active}
	if deleted > 0 {
		deleted--
	}
	return active, deleted, nil
}

func (m *menuVersionsMockStore) MenuVersions(ctx context.Context) ([]MenuVersion, error) {
	versions := append([]MenuVersion(nil), m.versions...)
	for i := range versions {
		if versions[i].SHA256 == "" {
			sum := sha256.Sum256([]byte(versions[i].Script))
			versions[i].SHA256 = hex.EncodeToString(sum[:])
		}
	}
	return versions, nil
}

func (m *menuVersionsMockStore) MenuDraft(ctx context.Context) (MenuDraft, bool, error) {
	return MenuDraft{Title: "OMB Menu"}, true, nil
}

func TestMenuPageDoesNotEvaluateAllVersions(t *testing.T) {
	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	// Version 1 has an unresolvable item (installation 999999).
	// Version 2 has an unresolvable item.
	// Version 3 is active and clean.
	versions := []MenuVersion{
		{ID: 1, Title: "Broken v1", Script: "#!ipxe\nitem install_999999 Broken 1\n", At: now.Add(-2 * time.Hour), Items: []MenuVersionItem{{InstallationID: 999999, Title: "Broken 1"}}},
		{ID: 2, Title: "Broken v2", Script: "#!ipxe\nitem install_888888 Broken 2\n", At: now.Add(-1 * time.Hour), Items: []MenuVersionItem{{InstallationID: 888888, Title: "Broken 2"}}},
		{ID: 3, Title: "Active v3", Script: "#!ipxe\n", At: now, Active: true},
	}
	store := &menuVersionsMockStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		versions:      versions,
	}
	server := &Server{Store: store}

	req := httptest.NewRequest(http.MethodGet, "/menu", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	server.Handler().ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("GET /menu returned status %d", res.Code)
	}

	body := res.Body.String()

	// Menu page should show the version history button with the versions count.
	if !strings.Contains(body, "data-menu-versions-open") {
		t.Fatalf("expected button[data-menu-versions-open] in /menu body")
	}
	if !strings.Contains(body, `<span class="chip mono">3</span>`) {
		t.Fatalf("expected versions count 3 in button chip: %s", body)
	}

	// Menu page should have the dialog with data-async-url pointing to /menu/versions.
	if !strings.Contains(body, `id="menu-versions-dialog"`) {
		t.Fatalf("expected id=\"menu-versions-dialog\" in /menu body")
	}
	if !strings.Contains(body, `data-async-url="/menu/versions"`) {
		t.Fatalf("expected data-async-url=\"/menu/versions\" in /menu body")
	}

	// Menu page must NOT render archive version rows or "Удалённый пункт".
	if strings.Contains(body, "#1") || strings.Contains(body, "#2") {
		t.Fatalf("/menu should not render individual archive version numbers: %s", body)
	}
	if strings.Contains(body, "Удалённый пункт") {
		t.Fatalf("/menu should not evaluate or display unrestorable reason 'Удалённый пункт': %s", body)
	}
	if strings.Contains(body, `data-menu-rollback-open`) {
		t.Fatalf("/menu should not render version-specific rollback buttons: %s", body)
	}
}

func TestMenuVersionsEndpoint(t *testing.T) {
	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	versions := []MenuVersion{
		{ID: 1, Title: "Broken v1", Script: "#!ipxe\nitem install_999999 Broken 1\n", At: now.Add(-2 * time.Hour), Items: []MenuVersionItem{{InstallationID: 999999, Title: "Broken 1"}}},
		{ID: 2, Title: "Active v2", Script: "#!ipxe\n", At: now, Active: true},
	}

	// Test 1: Admin role receives table with versions and action forms.
	storeAdmin := &menuVersionsMockStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		versions:      versions,
	}
	serverAdmin := &Server{Store: storeAdmin}

	req := httptest.NewRequest(http.MethodGet, "/menu/versions", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	serverAdmin.Handler().ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("GET /menu/versions returned status %d", res.Code)
	}
	bodyAdmin := res.Body.String()

	if !strings.Contains(bodyAdmin, "#1") || !strings.Contains(bodyAdmin, "#2") {
		t.Fatalf("GET /menu/versions should render versions #1 and #2: %s", bodyAdmin)
	}
	if !strings.Contains(bodyAdmin, "Активна") {
		t.Fatalf("expected active version to be marked 'Активна': %s", bodyAdmin)
	}
	if !strings.Contains(bodyAdmin, "Удалённый пункт") {
		t.Fatalf("expected broken version to have 'Удалённый пункт': %s", bodyAdmin)
	}

	// Test 2: Observer role does not see rollback actions.
	storeObserver := &menuVersionsMockStore{
		authOnlyStore: authOnlyStore{user: User{ID: 2, Role: "observer", Enabled: true}},
		versions:      versions,
	}
	serverObserver := &Server{Store: storeObserver}

	reqObs := httptest.NewRequest(http.MethodGet, "/menu/versions", nil)
	reqObs.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	resObs := httptest.NewRecorder()
	serverObserver.Handler().ServeHTTP(resObs, reqObs)

	if resObs.Code != http.StatusOK {
		t.Fatalf("GET /menu/versions for observer returned status %d", resObs.Code)
	}
	bodyObs := resObs.Body.String()
	if strings.Contains(bodyObs, `action="/menu/rollback"`) || strings.Contains(bodyObs, "Действия") {
		t.Fatalf("observer should not see rollback actions or column: %s", bodyObs)
	}
}

func TestMenuVersionsShowsCompactSHA(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	store := &menuVersionsMockStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		versions:      []MenuVersion{{ID: 1, Title: "OMB Menu", SHA256: digest, At: time.Now(), Items: []MenuVersionItem{}}},
	}
	req := httptest.NewRequest(http.MethodGet, "/menu/versions", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	(&Server{Store: store}).Handler().ServeHTTP(res, req)
	body := res.Body.String()
	if res.Code != http.StatusOK || !strings.Contains(body, `title="`+digest+`"`) || !strings.Contains(body, `0123…cdef`) {
		t.Fatalf("expected compact SHA with full value in title: status %d, body %s", res.Code, body)
	}
}

func TestMenuPageHasNoDetails(t *testing.T) {
	data := samplePageData(langRU)
	data.Changes = []MenuChange{
		{Kind: "add", Key: "install_101", Title: "Ubuntu 24.04"},
		{Kind: "remove", Key: "install_102", Title: "Old Windows"},
	}
	data.VersionsCount = 7

	body := renderPage("menu", data)

	if strings.Contains(body, "<details") || strings.Contains(body, "</details>") {
		t.Fatalf("menu page must not contain <details>: %s", body)
	}
	if strings.Contains(body, "<summary") || strings.Contains(body, "</summary>") {
		t.Fatalf("menu page must not contain <summary>: %s", body)
	}

	// Must have the changes card without details.
	if !strings.Contains(body, "menu-changes-card") || !strings.Contains(body, `id="menu-changes"`) {
		t.Fatalf("menu page should contain changes card with id=\"menu-changes\": %s", body)
	}

	// Must have the versions button and dialog.
	if !strings.Contains(body, "data-menu-versions-open") {
		t.Fatalf("menu page lacks data-menu-versions-open: %s", body)
	}
	if !strings.Contains(body, `id="menu-versions-dialog"`) {
		t.Fatalf("menu page lacks id=\"menu-versions-dialog\": %s", body)
	}
	if !strings.Contains(body, `data-async-url="/menu/versions"`) {
		t.Fatalf("menu page lacks data-async-url=\"/menu/versions\": %s", body)
	}
}

func TestMenuVersionRollbackRequiresConfirmation(t *testing.T) {
	data := samplePageData(langRU)
	data.Versions = []menuVersionRow{{MenuVersion: MenuVersion{ID: 42}, Restorable: true}}
	table := renderPage("menu_versions_table", data)
	for _, want := range []string{`type="button"`, `data-menu-rollback-open="42"`} {
		if !strings.Contains(table, want) {
			t.Errorf("rollback action missing %q: %s", want, table)
		}
	}
	if strings.Contains(table, `action="/menu/rollback"`) {
		t.Fatal("history must not directly submit rollback")
	}
	page := renderPage("menu", data)
	for _, want := range []string{`id="menu-rollback-dialog"`, `action="/menu/rollback"`, `name="id"`, `data-rollback-version`, `неопубликованные изменения`, `data-close-dialog`} {
		if !strings.Contains(page, want) {
			t.Errorf("confirmation missing %q", want)
		}
	}
}

func TestMenuVersionsClearUI(t *testing.T) {
	data := samplePageData(langRU)
	data.Info.User = User{ID: 1, Username: "admin", Role: "admin", AuthSource: AuthSourceLocal}
	data.ActiveVersion = 42
	data.VersionsCount = 3
	data.CanClearMenuHistory = true
	data.MenuClearConfirmSHA = "a9c4e10f"

	page := renderPage("menu", data)
	for _, want := range []string{
		`data-menu-history-clear-open`,
		`id="menu-history-clear-dialog"`,
		`action="/menu/versions/clear"`,
		`data-admin-confirm-form`,
		`name="confirm_ack"`,
		`name="admin_password"`,
		`data-admin-confirm-submit`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("admin menu page missing %q", want)
		}
	}

	// Operator should not see clear button or dialog.
	data.Info.User.Role = "operator"
	opPage := renderPage("menu", data)
	for _, forbidden := range []string{`data-menu-history-clear-open`, `id="menu-history-clear-dialog"`} {
		if strings.Contains(opPage, forbidden) {
			t.Errorf("operator menu page must not contain %q", forbidden)
		}
	}

	// Keycloak admin sees SHA-256 prefix input instead of password.
	data.Info.User = User{ID: 2, Username: "kc-admin", Role: "admin", AuthSource: AuthSourceKeycloak}
	kcPage := renderPage("menu", data)
	if !strings.Contains(kcPage, `name="confirm_sha256"`) || !strings.Contains(kcPage, `a9c4e10f`) {
		t.Errorf("keycloak admin menu page missing SHA-256 confirmation")
	}
}

func TestMenuVersionsClearSecurityAndBehavior(t *testing.T) {
	v41Script := "#!ipxe\nset omb_ver v41\necho old\n"
	v42Script := "#!ipxe\nset omb_ver v42\necho active\n"
	sum42 := sha256.Sum256([]byte(v42Script))
	sha42 := hex.EncodeToString(sum42[:])

	newServer := func(role, authSource string) (*Server, *menuVersionsMockStore, *[]string) {
		store := &menuVersionsMockStore{
			authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "u1", Role: role, AuthSource: authSource, Enabled: true}},
			adminPass:     "SuperSecret123!",
			versions: []MenuVersion{
				{ID: 42, Active: true, Script: v42Script, SHA256: sha42, At: time.Now()},
				{ID: 41, Active: false, Script: v41Script, At: time.Now().Add(-time.Hour)},
			},
		}
		var published []string
		bootClient := &BootClient{http: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			switch r.URL.Path {
			case "/menu":
				_, _ = rec.WriteString(v42Script)
			case "/publish":
				buf, _ := io.ReadAll(r.Body)
				published = append(published, string(buf))
				sum := sha256.Sum256(buf)
				_, _ = rec.WriteString(`{"sha256":"` + hex.EncodeToString(sum[:]) + `"}`)
			default:
				rec.WriteHeader(http.StatusNotFound)
			}
			return rec.Result(), nil
		})}}

		srv := &Server{
			Store: store,
			Boot:  bootClient,
		}
		return srv, store, &published
	}

	postClear := func(srv *Server, form url.Values) *httptest.ResponseRecorder {
		form.Set("csrf", CSRFToken("test-session"))
		req := httptest.NewRequest(http.MethodPost, "/menu/versions/clear", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-session"})
		res := httptest.NewRecorder()
		srv.Handler().ServeHTTP(res, req)
		return res
	}

	// 1. Operator is forbidden.
	srvOp, storeOp, _ := newServer("operator", AuthSourceLocal)
	res := postClear(srvOp, url.Values{"confirm_ack": {"1"}, "admin_password": {"SuperSecret123!"}})
	if res.Code != http.StatusForbidden || storeOp.clearedCalls != 0 {
		t.Fatalf("expected 403 for operator, got %d (cleared=%d)", res.Code, storeOp.clearedCalls)
	}

	// 2. Missing confirm_ack -> 400.
	srv, store, _ := newServer("admin", AuthSourceLocal)
	res = postClear(srv, url.Values{"admin_password": {"SuperSecret123!"}})
	if res.Code != http.StatusBadRequest || store.clearedCalls != 0 {
		t.Fatalf("expected 400 without confirm_ack, got %d (cleared=%d)", res.Code, store.clearedCalls)
	}

	// 3. Wrong password -> 403.
	res = postClear(srv, url.Values{"confirm_ack": {"1"}, "admin_password": {"wrong"}})
	if res.Code != http.StatusForbidden || store.clearedCalls != 0 {
		t.Fatalf("expected 403 on wrong password, got %d (cleared=%d)", res.Code, store.clearedCalls)
	}

	// 4. Valid password -> 303, Boot updated with v1, history cleared to #1.
	srv, store, published := newServer("admin", AuthSourceLocal)
	res = postClear(srv, url.Values{"confirm_ack": {"1"}, "admin_password": {"SuperSecret123!"}})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 on valid clear, got %d: %s", res.Code, res.Body.String())
	}
	if store.clearedCalls != 1 || len(store.versions) != 1 || store.versions[0].ID != 1 || !store.versions[0].Active {
		t.Fatalf("unexpected versions after clear: calls=%d versions=%+v", store.clearedCalls, store.versions)
	}
	if len(*published) != 1 || !strings.Contains((*published)[0], "set omb_ver v1") {
		t.Fatalf("expected Boot.Publish with v1, got %+v", *published)
	}

	// 5. Keycloak wrong SHA -> 403, valid SHA -> 303.
	srvKC, storeKC, _ := newServer("admin", AuthSourceKeycloak)
	postClearKC := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/menu/versions/clear", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, requestContext{
			User: User{ID: 1, Username: "kc", Role: "admin", AuthSource: AuthSourceKeycloak, Enabled: true},
		}))
		res := httptest.NewRecorder()
		srvKC.menuVersionsClear(res, req)
		return res
	}
	res = postClearKC(url.Values{"confirm_ack": {"1"}, "confirm_sha256": {"deadbeef"}})
	if res.Code != http.StatusForbidden || storeKC.clearedCalls != 0 {
		t.Fatalf("expected 403 on wrong keycloak sha, got %d", res.Code)
	}
	res = postClearKC(url.Values{"confirm_ack": {"1"}, "confirm_sha256": {sha42[:8]}})
	if res.Code != http.StatusSeeOther || storeKC.clearedCalls != 1 {
		t.Fatalf("expected 303 on valid keycloak sha, got %d", res.Code)
	}
}
