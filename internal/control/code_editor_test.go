package control

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"
)

func TestCodeEditorAssetsServed(t *testing.T) {
	srv, _, _ := editorServer("admin", "ru")
	h := srv.Handler()

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/assets/codemirror.bundle.js", "OMBCodeMirror"},
		{"/assets/code-editor.js", "code-editor-dialog"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d, want 200", tc.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Fatalf("GET %s: Content-Type %q, want javascript", tc.path, ct)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("GET %s: body missing %q", tc.path, tc.want)
		}
	}
}

func TestCodeEditorI18NJSON(t *testing.T) {
	for _, lang := range []string{"ru", "en"} {
		raw := codeEditorI18NJSON(lang)
		var m map[string]string
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("lang %s: invalid JSON: %v", lang, err)
		}
		if len(m) < 25 {
			t.Fatalf("lang %s: expected at least 25 i18n keys, got %d", lang, len(m))
		}
		for k, v := range m {
			if strings.TrimSpace(v) == "" {
				t.Errorf("lang %s: empty translation for %q", lang, k)
			}
			if lang == "en" {
				for _, r := range v {
					if unicode.In(r, unicode.Cyrillic) {
						t.Errorf("lang en: key %q has cyrillic rune in %q", k, v)
						break
					}
				}
			}
		}
	}
}

func TestCodeEditorRenderedInAnswerAndUbuntuEditors(t *testing.T) {
	for _, lang := range []string{"ru", "en"} {
		srv, _, _ := editorServer("admin", lang)

		// Windows answer editor
		rec := editorGet(srv, "/answers/editor")
		if rec.Code != http.StatusOK {
			t.Fatalf("lang %s /answers/editor: status %d", lang, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{
			`id="code-editor-dialog"`,
			`data-code-editor-scripts`,
			`data-code-editor-open`,
			`/assets/codemirror.bundle.js`,
			`/assets/code-editor.js`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("lang %s /answers/editor missing %q", lang, want)
			}
		}

		// Ubuntu autoinstall editor
		rec = editorGet(srv, "/ubuntu-autoinstall/new")
		if rec.Code != http.StatusOK {
			t.Fatalf("lang %s /ubuntu-autoinstall/new: status %d", lang, rec.Code)
		}
		body = rec.Body.String()
		for _, want := range []string{
			`id="code-editor-dialog"`,
			`data-target="#ai-post_install_script"`,
			`data-max-bytes="16384"`,
			`/assets/codemirror.bundle.js`,
			`/assets/code-editor.js`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("lang %s /ubuntu-autoinstall/new missing %q", lang, want)
			}
		}
	}
}
