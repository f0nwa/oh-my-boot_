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
	if !strings.Contains(res.Body.String(), `action="/menu/publish" data-ops-async-form="menu"`) ||
		!strings.Contains(res.Body.String(), `class="draft-card is-publishing"`) {
		t.Fatal("home draft publication state missing")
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
