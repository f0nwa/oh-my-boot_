package control

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestMenuScriptIncludesVersionVariableInTitle(t *testing.T) {
	profiles := []menuProfile{{id: "install_1001", title: "Win11"}}
	script, err := buildMenuTreeWithProfiles(productMenuTitle, "Diagnostics", "Ready", profiles, map[string]string{"install_1001": "Windows"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	if !strings.Contains(text, "set omb_ver draft\n") {
		t.Fatalf("missing default version setting in script:\n%s", text)
	}
	wantRoot := "menu " + productMenuTitle + menuPad(2) + "|" + menuPad(2) + "${omb_ver}" + menuPad(2) + "|" + menuPad(2) + "${netX/mac}" + menuPad(2) + "|" + menuPad(2) + "${omb_fw}\n"
	if !strings.Contains(text, wantRoot) {
		t.Fatalf("missing version in root menu title:\n%s", text)
	}
	wantFolder := "menu " + productMenuTitle + " / Windows" + menuPad(2) + "|" + menuPad(2) + "${omb_ver}" + menuPad(2) + "|" + menuPad(2) + "${netX/mac}" + menuPad(2) + "|" + menuPad(2) + "${omb_fw}\n"
	if !strings.Contains(text, wantFolder) {
		t.Fatalf("missing version in folder menu title:\n%s", text)
	}

	stamped := stampMenuVersion(text, 42)
	if !strings.Contains(stamped, "set omb_ver v42\n") || strings.Contains(stamped, "set omb_ver draft\n") {
		t.Fatalf("stampMenuVersion(42) did not update omb_ver:\n%s", stamped)
	}
	restamped := stampMenuVersion(stamped, 45)
	if !strings.Contains(restamped, "set omb_ver v45\n") || strings.Contains(restamped, "set omb_ver v42\n") {
		t.Fatalf("stampMenuVersion(45) did not replace previous version:\n%s", restamped)
	}

	legacy := "#!ipxe\nmenu oh my boot_\nitem local Boot local disk\nchoose target\n"
	if got := stampMenuVersion(legacy, 99); got != legacy {
		t.Fatalf("legacy script was modified: %q", got)
	}
}

func TestMenuPublishAndRollbackStampActiveVersionIDIntoBootScript(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{Title: productMenuTitle, Label: "Diagnostics", Message: "Ready", Items: []MenuDraftItem{{InstallationID: 1017}}}
	server, published := draftServer(t, store)

	// 1. First publish
	res := menuPost(t, server, "/menu/publish", url.Values{})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("first publish status=%d body=%s", res.Code, res.Body.String())
	}
	if len(*published) != 1 || len(store.versions) != 1 {
		t.Fatalf("published=%d versions=%d", len(*published), len(store.versions))
	}
	v1 := store.versions[0]
	wantVer1 := fmt.Sprintf("set omb_ver v%d\n", v1.ID)
	if !strings.Contains((*published)[0], wantVer1) {
		t.Fatalf("boot script missing %q:\n%s", wantVer1, (*published)[0])
	}
	if !strings.Contains(v1.Script, wantVer1) {
		t.Fatalf("stored script missing %q", wantVer1)
	}
	sum1 := sha256.Sum256([]byte((*published)[0]))
	if v1.SHA256 != hex.EncodeToString(sum1[:]) {
		t.Fatalf("sha256 mismatch: stored=%s actual=%x", v1.SHA256, sum1)
	}

	// 2. Second publish
	res2 := menuPost(t, server, "/menu/publish", url.Values{})
	if res2.Code != http.StatusSeeOther {
		t.Fatalf("second publish status=%d body=%s", res2.Code, res2.Body.String())
	}
	v2 := store.versions[len(store.versions)-1]
	if v2.ID <= v1.ID {
		t.Fatalf("expected increasing version ID: v1=%d v2=%d", v1.ID, v2.ID)
	}
	wantVer2 := fmt.Sprintf("set omb_ver v%d\n", v2.ID)
	if !strings.Contains((*published)[1], wantVer2) {
		t.Fatalf("second boot script missing %q", wantVer2)
	}

	// 3. Rollback to v1 creates a new active version v3 and updates omb_ver to v3
	res3 := menuPost(t, server, "/menu/rollback", url.Values{"id": {fmt.Sprintf("%d", v1.ID)}})
	if res3.Code != http.StatusSeeOther {
		t.Fatalf("rollback status=%d body=%s", res3.Code, res3.Body.String())
	}
	v3 := store.versions[len(store.versions)-1]
	if v3.ID <= v2.ID || !v3.Active {
		t.Fatalf("rollback active version=%+v", v3)
	}
	wantVer3 := fmt.Sprintf("set omb_ver v%d\n", v3.ID)
	if !strings.Contains((*published)[2], wantVer3) || strings.Contains((*published)[2], wantVer1) {
		t.Fatalf("rollback boot script should contain %q and not %q:\n%s", wantVer3, wantVer1, (*published)[2])
	}
	if !strings.Contains(v3.Script, wantVer3) {
		t.Fatalf("rollback stored script missing %q", wantVer3)
	}
}

func TestMenuPagePreviewShowsVersionStates(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{Title: productMenuTitle, Label: "Diagnostics", Message: "Ready", Items: []MenuDraftItem{{InstallationID: 1017}}}
	server, _ := draftServer(t, store)

	getMenu := func() string {
		t.Helper()
		res := httptest.NewRecorder()
		server.Handler().ServeHTTP(res, accountRequest(http.MethodGet, "/menu", nil))
		if res.Code != http.StatusOK {
			t.Fatalf("GET /menu status=%d body=%s", res.Code, res.Body.String())
		}
		return res.Body.String()
	}

	// State 1: never published -> draft
	body := getMenu()
	if !strings.Contains(body, `|  <span class="screen-var">draft</span>  |  <span class="screen-var">MAC</span>`) {
		t.Fatalf("unpublished preview missing draft version in title:\n%s", body)
	}

	// Publish -> clean active version vN
	pub := menuPost(t, server, "/menu/publish", url.Values{})
	if pub.Code != http.StatusSeeOther {
		t.Fatalf("publish status=%d", pub.Code)
	}
	activeID := store.versions[len(store.versions)-1].ID

	// State 2: published, no draft changes -> v<activeID>
	body = getMenu()
	wantPublished := fmt.Sprintf(`|  <span class="screen-var">v%d</span>  |  <span class="screen-var">MAC</span>`, activeID)
	if !strings.Contains(body, wantPublished) {
		t.Fatalf("published preview missing %q", wantPublished)
	}

	// State 3: unpublished draft changes -> v<activeID> (draft)
	store.draft.Label = "Net check"
	body = getMenu()
	wantDraft := fmt.Sprintf(`|  <span class="screen-var">v%d (draft)</span>  |  <span class="screen-var">MAC</span>`, activeID)
	if !strings.Contains(body, wantDraft) {
		t.Fatalf("dirty draft preview missing %q", wantDraft)
	}
}
