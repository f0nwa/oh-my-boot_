package control

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestDesignSystemCSSVariablesDefined(t *testing.T) {
	data, err := templateFS.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	css := string(data)

	defRe := regexp.MustCompile(`(--[a-zA-Z0-9_-]+)\s*:`)
	defined := map[string]bool{
		// Runtime CSS variable set by operations.js on the popover element.
		"--ops-space": true,
	}
	for _, m := range defRe.FindAllStringSubmatch(css, -1) {
		defined[m[1]] = true
	}

	useRe := regexp.MustCompile(`var\((--[a-zA-Z0-9_-]+)`)
	for _, m := range useRe.FindAllStringSubmatch(css, -1) {
		if !defined[m[1]] {
			t.Errorf("style.css references undefined CSS variable %q", m[1])
		}
	}

	// Semantic success surface tokens must exist in light, dark, and system-dark themes.
	for _, token := range []string{"--ok-bg:", "--ok-line:", "--on-ok:"} {
		if count := strings.Count(css, token); count < 3 {
			t.Errorf("expected token %q in light, dark and system-dark blocks (3+), found %d", token, count)
		}
	}
}

func TestDesignSystemCountersAndChipsUnified(t *testing.T) {
	data, err := templateFS.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	css := string(data)

	// .chip-ok must be defined only once (no conflicting dark/light duplicate).
	if count := strings.Count(css, "\n.chip-ok{"); count != 1 {
		t.Errorf("expected exactly 1 top-level .chip-ok rule, found %d", count)
	}

	// No round 999px pills on counters, tab badges, nav badges, or ops filter buttons.
	for _, forbidden := range []string{
		".drivers-tab .tab-count{",
		".ops-filters .btn{border-radius:999px}",
		":root:not([data-theme=dark]) .chip-ok",
		":root:not([data-theme=dark]) .btn-ok",
		":root:not([data-theme=dark]) .badge-resolved",
	} {
		if strings.Contains(css, forbidden) {
			t.Errorf("style.css still contains legacy inconsistent rule %q", forbidden)
		}
	}

	for _, want := range []string{
		".mono{font-family:var(--mono)}",
		"pre,code{font-family:var(--mono);font-size:12px}",
		"td.mono{font-size:12px}",
		".nav-badge{display:inline-flex;align-items:center;justify-content:center;min-width:20px;height:18px;padding:0 5px;border-radius:4px;",
		".tab-badge{display:inline-flex;align-items:center;justify-content:center;min-width:20px;height:18px;padding:0 5px;border-radius:4px;",
		".tab-count-bad{background:var(--bad-bg);border-color:var(--bad-line);color:var(--bad)}",
		".chan-pill{display:inline-flex;align-items:center;gap:5px;font:600 10.5px/1 var(--mono);letter-spacing:.04em;text-transform:uppercase;padding:3px 7px;border-radius:4px;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css missing unified design-system rule %q", want)
		}
	}
}

func TestDesignSystemNoUndefinedDotClassesInTemplates(t *testing.T) {
	entries, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatalf("glob templates: %v", err)
	}
	for _, name := range entries {
		b, err := templateFS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if strings.Contains(string(b), "dot-bad") {
			t.Errorf("%s uses undefined class dot-bad (must use dot-error)", name)
		}
	}
}

func TestDesignSystemButtonsNoLeadingPlusAndUnifiedHeaderHeight(t *testing.T) {
	entries, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatalf("glob templates: %v", err)
	}
	btnRe := regexp.MustCompile(`(?s)<(a|button|label)\b[^>]*class="[^"]*\bbtn\b[^"]*"[^>]*>(.*?)</(?:a|button|label)>`)
	tagStrip := regexp.MustCompile(`<[^>]+>`)
	for _, name := range entries {
		b, err := templateFS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, m := range btnRe.FindAllStringSubmatch(string(b), -1) {
			clean := strings.TrimSpace(tagStrip.ReplaceAllString(m[2], ""))
			if strings.HasPrefix(clean, "+") || strings.Contains(m[2], `{{t "+`) {
				t.Errorf("%s: button has forbidden leading '+' prefix: %q", name, clean)
			}
		}
	}

	cssBytes, err := templateFS.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	css := string(cssBytes)
	for _, want := range []string{
		"label.btn{margin:0}",
		".page-head-actions .btn{margin:0;min-height:32px;padding:0 12px}",
		".page-head .actions .btn,.page-head .actions button{margin:0;min-height:32px;padding:0 12px}",
		".storage-page-actions>.btn,.storage-connect-wrap>.btn{min-width:0;min-height:32px;white-space:normal}",
		".omb-update-tab{position:relative;display:inline-flex;align-items:center;gap:6px;appearance:none;background:transparent;border:0;border-bottom:2px solid transparent;border-radius:0;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css missing unified header button rule %q", want)
		}
	}
}

func TestDesignSystemNoHTMLTemplateDataOnAttributes(t *testing.T) {
	entries, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatalf("glob templates: %v", err)
	}
	re := regexp.MustCompile(`\bdata-on[a-zA-Z0-9_-]*="[^"]*\{\{`)
	for _, name := range entries {
		b, err := templateFS.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if m := re.FindString(string(b)); m != "" {
			t.Errorf("%s uses %q — Go html/template strips 'data-' and treats 'on*' as JS event handlers, wrapping values in quotes", name, m)
		}
	}
}

func TestInstallationFormSideSticky(t *testing.T) {
	cssBytes, err := templateFS.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	css := string(cssBytes)
	for _, want := range []string{
		"--sticky-top:72px",
		"body:has(.nav-shell .subnav){--sticky-top:112px}",
		"body:has(.nav-shell .draftbar:not([hidden])){--sticky-top:120px}",
		"body:has(.nav-shell .subnav):has(.nav-shell .draftbar:not([hidden])){--sticky-top:162px}",
		".new-install-side{flex:1 1 300px;max-width:400px;display:flex;flex-direction:column;gap:12px;position:sticky;top:var(--sticky-top);max-height:calc(100vh - var(--sticky-top) - 16px);overflow-y:auto;padding:4px;margin:-4px}",
		"@media (max-width:932px){.new-install-side{position:static;max-height:none;overflow:visible;padding:0;margin:0}}",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css missing sticky installation sidebar rule %q", want)
		}
	}
}
