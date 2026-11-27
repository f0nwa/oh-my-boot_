package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"omb/internal/agent"
)

type blockingDownloadPreparer struct {
	*downloadPreparer
	started chan struct{}
	release chan struct{}
}

func (p *blockingDownloadPreparer) PrepareWindowsISO(ctx context.Context, req agent.WindowsISORequest) (agent.WindowsISOResult, error) {
	if p.started != nil {
		close(p.started)
	}
	if p.release != nil {
		<-p.release
	}
	return p.downloadPreparer.PrepareWindowsISO(ctx, req)
}

func TestInstallationNewPageShowsCreateAndAddToMenuButton(t *testing.T) {
	s, store := newInstallServer(t)
	h := s.Handler()

	// Create page (RU)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, accountRequest(http.MethodGet, "/installations/new", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /installations/new = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`id="install-submit-menu"`,
		`name="add_to_menu" value="1"`,
		`Создать, подготовить и добавить в меню`,
		`id="install-submit"`,
		`Создать и подготовить`,
		`btn btn-ghost btn-wide`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("GET /installations/new missing %q", want)
		}
	}
	// Variant 1: primary emphasis is on "Create, prepare and add to menu".
	if !strings.Contains(body, `class="btn btn-primary btn-wide" id="install-submit-menu"`) {
		t.Fatalf("expected #install-submit-menu to have btn-primary class")
	}
	if strings.Contains(body, `class="btn btn-primary btn-wide" id="install-submit"`) {
		t.Fatalf("expected #install-submit to be secondary (not btn-primary) on create page")
	}

	// Create page (EN)
	store.user.Language = "en"
	recEN := httptest.NewRecorder()
	h.ServeHTTP(recEN, accountRequest(http.MethodGet, "/installations/new", nil))
	if recEN.Code != http.StatusOK {
		t.Fatalf("GET /installations/new (EN) = %d", recEN.Code)
	}
	bodyEN := recEN.Body.String()
	for _, want := range []string{
		`Create, prepare and add to menu`,
		`Create and prepare`,
	} {
		if !strings.Contains(bodyEN, want) {
			t.Fatalf("GET /installations/new (EN) missing %q", want)
		}
	}

	// Edit page must NOT show add_to_menu button and keeps primary "Save".
	store.user.Language = "ru"
	store.installations = append(store.installations, Installation{ID: 7, BootProfileID: 50, Title: "Win10 Existing"})
	recEdit := httptest.NewRecorder()
	h.ServeHTTP(recEdit, accountRequest(http.MethodGet, "/installations/7/edit", nil))
	if recEdit.Code != http.StatusOK {
		t.Fatalf("GET /installations/7/edit = %d", recEdit.Code)
	}
	bodyEdit := recEdit.Body.String()
	if strings.Contains(bodyEdit, `install-submit-menu`) || strings.Contains(bodyEdit, `add_to_menu`) {
		t.Fatalf("edit page must not render add_to_menu submit button")
	}
	if !strings.Contains(bodyEdit, `class="btn btn-primary btn-wide" id="install-submit"`) {
		t.Fatalf("edit page must keep primary #install-submit button")
	}
}

func TestInstallationCreateAndAddToMenuReadyImmediately(t *testing.T) {
	s, store := newInstallServer(t)
	res := menuPost(t, s, "/installations", url.Values{
		"boot_profile_id": {"50"},
		"title":           {"Windows 10 Ready"},
		"folder":          {"Windows"},
		"add_to_menu":     {"1"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /installations = %d: %s", res.Code, res.Body.String())
	}
	loc, _ := url.QueryUnescape(res.Header().Get("Location"))
	if !strings.Contains(loc, "добавлена в черновик меню") {
		t.Fatalf("expected redirect message about menu draft, got %q", loc)
	}
	if len(store.installations) != 1 {
		t.Fatalf("expected 1 installation, got %d", len(store.installations))
	}
	if store.draft == nil || len(store.draft.Items) != 1 {
		t.Fatalf("expected item to be added to menu draft immediately, got %+v", store.draft)
	}
	item := store.draft.Items[0]
	if item.InstallationID != store.installations[0].ID || item.Title != "Windows 10 Ready" || item.Folder != "Windows" {
		t.Fatalf("unexpected draft item: %+v", item)
	}
}

func TestInstallationCreateAndAddToMenuQueuesThenAddsAutomatically(t *testing.T) {
	s, store, prep := downloadsServer(t)
	started := make(chan struct{})
	release := make(chan struct{})
	s.WindowsISO = &blockingDownloadPreparer{
		downloadPreparer: prep,
		started:          started,
		release:          release,
	}

	res := menuPost(t, s, "/installations", url.Values{
		"boot_profile_id": {"iso:7:Windows-new.iso"},
		"title":           {"Windows New Auto"},
		"folder":          {"Auto"},
		"add_to_menu":     {"1"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /installations = %d: %s", res.Code, res.Body.String())
	}
	loc, _ := url.QueryUnescape(res.Header().Get("Location"))
	if !strings.Contains(loc, "добавится в черновик меню") {
		t.Fatalf("expected redirect message about queued auto-add to menu, got %q", loc)
	}

	<-started
	// Before preparation completes, the item must NOT be in the draft yet.
	if store.draft != nil && len(store.draft.Items) != 0 {
		t.Fatalf("expected draft to stay empty while preparing, got %+v", store.draft.Items)
	}

	close(release)
	waitQueues(t, s)

	if store.draft == nil || len(store.draft.Items) != 1 {
		t.Fatalf("expected item to be added to menu draft after preparation completes, got %+v", store.draft)
	}
	item := store.draft.Items[0]
	if item.InstallationID != store.installations[0].ID || item.Title != "Windows New Auto" || item.Folder != "Auto" {
		t.Fatalf("unexpected draft item after prepare: %+v", item)
	}
}

func TestInstallationCreateAndAddToMenuDoesNotAddOnPrepareError(t *testing.T) {
	s, store, prep := downloadsServer(t)
	prep.err = errors.New("not-windows-installer")

	res := menuPost(t, s, "/installations", url.Values{
		"boot_profile_id": {"iso:7:Windows-new.iso"},
		"title":           {"Broken ISO"},
		"add_to_menu":     {"1"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /installations = %d: %s", res.Code, res.Body.String())
	}
	waitQueues(t, s)

	if store.draft != nil && len(store.draft.Items) != 0 {
		t.Fatalf("expected failed preparation not to add item to menu draft, got %+v", store.draft.Items)
	}
}

func TestInstallationCreateWithoutAddToMenuDoesNotTouchDraft(t *testing.T) {
	s, store, _ := downloadsServer(t)
	res := menuPost(t, s, "/installations", url.Values{
		"boot_profile_id": {"iso:7:Windows-new.iso"},
		"title":           {"Windows Manual"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /installations = %d: %s", res.Code, res.Body.String())
	}
	waitQueues(t, s)

	if store.draft != nil && len(store.draft.Items) != 0 {
		t.Fatalf("expected regular create not to add item to menu draft, got %+v", store.draft.Items)
	}
}
