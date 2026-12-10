package control

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestOperationsHeaderRenderedAcrossAuthenticatedPages(t *testing.T) {
	for name, path := range map[string]string{
		"now": "/", "images": "/images", "menu": "/menu",
		"installations": "/installations", "network": "/network", "system": "/system",
	} {
		t.Run(path, func(t *testing.T) {
			data := samplePageData(langEN)
			data.Info.Path = path
			data.Now = &nowView{}
			res := httptest.NewRecorder()
			render(res, name, data)
			body := res.Body.String()
			for _, marker := range []string{
				`id="ops-trigger"`, `popovertarget="ops-popover"`, `id="ops-popover"`,
				`popover="auto"`, `src="/assets/operations.js"`, `aria-label="Operations center"`,
			} {
				if !strings.Contains(body, marker) {
					t.Errorf("missing marker %q", marker)
				}
			}
			start, end := strings.Index(body, `id="ops-popover"`), strings.Index(body, `class="wiki-top-btn`)
			if start >= 0 && end > start && strings.Contains(body[start:end], "<details") {
				t.Fatal("operations popover uses details")
			}
		})
	}
}

func TestOperationsHeaderRenderedWithCorrectServerState(t *testing.T) {
	for _, tc := range []struct {
		name, class, count string
		summary            OperationsHeaderSummary
	}{
		{"busy", "is-running", "5", OperationsHeaderSummary{ActiveCount: 3, QueuedCount: 2, ErrorCount: 1, Signature: "alive"}},
		{"error", "is-error", "2", OperationsHeaderSummary{ErrorCount: 2, DoneCount: 1}},
		{"idle", "", "0", OperationsHeaderSummary{DoneCount: 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := samplePageData(langEN)
			data.Info.OpsSummary = tc.summary
			data.Info.Path = "/"
			data.Now = &nowView{}
			res := httptest.NewRecorder()
			render(res, "now", data)
			body := res.Body.String()
			trigger := regexp.MustCompile(`<button[^>]+id="ops-trigger"[^>]*>`).FindString(body)
			if trigger == "" || (tc.class != "" && !strings.Contains(trigger, tc.class)) ||
				(tc.class == "" && (strings.Contains(trigger, "is-running") || strings.Contains(trigger, "is-error"))) {
				t.Fatalf("trigger=%q", trigger)
			}
			badge := regexp.MustCompile(`<span[^>]+id="ops-count"[^>]*>` + tc.count + `</span>`).FindString(body)
			if badge == "" || (tc.class == "") != strings.Contains(badge, " hidden") {
				t.Fatalf("badge=%q", badge)
			}
		})
	}
}

func TestOperationsHeaderRenderedWithMenuActions(t *testing.T) {
	data := samplePageData(langEN)
	data.Info.Draft.Add = 1
	data.Info.OpsSummary.MenuPublishing = true
	res := httptest.NewRecorder()
	render(res, "menu", data)
	body := res.Body.String()
	if !strings.Contains(body, `action="/menu/publish" data-ops-async-form="menu"`) ||
		!strings.Contains(body, `action="/menu/rollback" data-ops-async-form="menu"`) ||
		!strings.Contains(body, `class="draftbar is-publishing"`) {
		t.Fatal("menu actions or initial publishing state missing")
	}
	res = httptest.NewRecorder()
	data.Info.Path = "/"
	data.Now = &nowView{}
	render(res, "now", data)
	nowBody := res.Body.String()
	if !strings.Contains(nowBody, `action="/menu/publish" data-ops-async-form="menu"`) ||
		!strings.Contains(nowBody, `class="draftbar is-publishing"`) ||
		strings.Contains(nowBody, `draft-card`) ||
		strings.Contains(nowBody, `now-draft-region`) {
		t.Fatal("home draftbar publication state missing or duplicate draft-card present")
	}
}

func TestDraftbarPublishErrorHasOwnRowAfterActions(t *testing.T) {
	data := samplePageData(langRU)
	data.Info.Path = "/installations"
	data.Info.Draft.Add = 1
	res := httptest.NewRecorder()
	render(res, "installations", data)
	body := res.Body.String()
	bar := regexp.MustCompile(`(?s)<div id="draftbar-region".*?</div></div>`).FindString(body)
	if !strings.Contains(bar, `action="/menu/publish" data-ops-async-form="menu" data-ops-error-target="draftbar-publish-error"`) ||
		!strings.Contains(bar, `</form></span><p id="draftbar-publish-error" class="notice error draftbar-error" role="alert" tabindex="-1" data-ops-draft-idle hidden></p>`) {
		t.Fatal("the draft bar needs a hidden error row outside the publish form and its actions")
	}
}

func TestOperationsHeaderRenderedOnlyAfterSignIn(t *testing.T) {
	s := &Server{}
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/login", nil))
	if body := res.Body.String(); res.Code != http.StatusOK || strings.Contains(body, "ops-trigger") || strings.Contains(body, "operations.js") {
		t.Fatalf("operations chrome on login: %d", res.Code)
	}
	res = httptest.NewRecorder()
	s.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/assets/operations.js", nil))
	if res.Code != http.StatusOK || !strings.Contains(res.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("operations asset: %d %s", res.Code, res.Header().Get("Content-Type"))
	}
}

func TestDuplicateTopBarsRemovedAndInlineStatusesPreserved(t *testing.T) {
	srv, _, _ := recoveryServer("admin")
	for path, removed := range map[string][]string{
		"/installations":     {`id="install-prepare-bar"`, "/assets/install-prepare.js"},
		"/images":            {`id="hash-index-bar"`, `id="image-inspect-bar"`, `id="url-downloads-panel"`},
		"/installations/new": {`id="image-inspect-bar"`},
	} {
		body := libraryGet(t, srv, path)
		for _, marker := range removed {
			if strings.Contains(body, marker) {
				t.Errorf("%s still contains %s", path, marker)
			}
		}
	}
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/assets/install-prepare.js", nil))
	if res.Code != http.StatusNotFound {
		t.Errorf("GET /assets/install-prepare.js = %d, want 404", res.Code)
	}

	data := samplePageData(langEN)
	data.Info.Path = "/installations"
	data.Installations[0].Status = "queued"
	data.Installations[1].Status = "preparing"
	res = httptest.NewRecorder()
	render(res, "installations", data)
	for _, status := range []string{"Queued", "Preparing"} {
		if !strings.Contains(res.Body.String(), `</span>`+status+`</span>`) {
			t.Errorf("missing preparation state %q in row", status)
		}
	}
}
