package boot

import (
	"encoding/base64"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestInstallReportEndToEndWindowsAndUbuntu(t *testing.T) {
	dir := t.TempDir()
	sha := strings.Repeat("a", 64)
	winDir := filepath.Join(dir, "windows-answers", "3", sha)
	if err := os.MkdirAll(winDir, 0o755); err != nil {
		t.Fatal(err)
	}
	baseXML := []byte(`<?xml version="1.0" encoding="utf-8"?><unattend xmlns="urn:schemas-microsoft-com:unattend"></unattend>`)
	if err := os.WriteFile(filepath.Join(winDir, "omb-answer.xml"), baseXML, 0o644); err != nil {
		t.Fatal(err)
	}

	baseYAML := []byte("#cloud-config\nautoinstall:\n  version: 1\n")
	ubuSHA := assetDigest(baseYAML)
	aa, err := NewAutoinstallAssets(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aa.Stage(7, ubuSHA, baseYAML); err != nil {
		t.Fatal(err)
	}

	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	acc := NewAccessPolicyManager(filepath.Join(dir, "access.json"), "10.30.0.0/24")
	pub.SetAccess(acc)
	ai := NewAfterInstallManager(filepath.Join(dir, "after-install.json"))
	pub.SetAfterInstall(ai)
	tokStore := NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(tokStore)

	var recorded []Event
	handler, err := NewDynamicHandler(dir, pub, func(ev Event) { recorded = append(recorded, ev) })
	if err != nil {
		t.Fatal(err)
	}

	// 1. Windows XML GET with explicit mac issues a token and injects PS1.
	req := httptest.NewRequest(http.MethodGet, "/assets/windows-answers/3/"+sha+"/omb-answer.xml?installation=11&mac=BC:24:11:0C:5A:D0", nil)
	req.Host = "10.30.0.10:8080"
	req.RemoteAddr = "10.30.0.105:4444"
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("windows xml status = %d", res.Code)
	}
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", res.Header().Get("Cache-Control"))
	}
	m := regexp.MustCompile(`FromBase64String\('([^']+)'\)`).FindStringSubmatch(html.UnescapeString(res.Body.String()))
	if len(m) != 2 {
		t.Fatalf("missing injected ps1 payload")
	}
	psBytes, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		t.Fatal(err)
	}
	tm := regexp.MustCompile(`\$t='([^']+)'`).FindStringSubmatch(string(psBytes))
	if len(tm) != 2 {
		t.Fatalf("missing token in ps1:\n%s", string(psBytes))
	}
	winToken := tm[1]

	// 2. Ubuntu user-data and meta-data via /mac/<12hex>/ segment.
	reqMeta := httptest.NewRequest(http.MethodGet, "/assets/ubuntu-autoinstall/7/"+ubuSHA+"/mac/5254008a1104/meta-data", nil)
	reqMeta.RemoteAddr = "10.30.0.114:5555"
	resMeta := httptest.NewRecorder()
	handler.ServeHTTP(resMeta, reqMeta)
	if resMeta.Code != http.StatusOK || !strings.Contains(resMeta.Body.String(), "instance-id: omb-installation-7-") {
		t.Fatalf("ubuntu meta-data status=%d body=%q", resMeta.Code, resMeta.Body.String())
	}

	reqUbu := httptest.NewRequest(http.MethodGet, "/assets/ubuntu-autoinstall/7/"+ubuSHA+"/mac/5254008a1104/user-data", nil)
	reqUbu.Host = "10.30.0.10:8080"
	reqUbu.RemoteAddr = "10.30.0.114:5556"
	resUbu := httptest.NewRecorder()
	handler.ServeHTTP(resUbu, reqUbu)
	if resUbu.Code != http.StatusOK || !strings.Contains(resUbu.Body.String(), "omb-install-report.service") {
		t.Fatalf("ubuntu user-data status=%d missing report unit:\n%s", resUbu.Code, resUbu.Body.String())
	}

	// 3. POST /boot/install-report outside PXE subnet -> 403.
	req403 := httptest.NewRequest(http.MethodPost, "/boot/install-report", strings.NewReader(`{"token":"`+winToken+`","hostname":"NB-042"}`))
	req403.RemoteAddr = "192.168.10.99:9999"
	res403 := httptest.NewRecorder()
	handler.ServeHTTP(res403, req403)
	if res403.Code != http.StatusForbidden {
		t.Fatalf("outside subnet status = %d, want 403", res403.Code)
	}

	// 4. GET /boot/install-report -> 405.
	req405 := httptest.NewRequest(http.MethodGet, "/boot/install-report", nil)
	req405.RemoteAddr = "10.30.0.105:1234"
	res405 := httptest.NewRecorder()
	handler.ServeHTTP(res405, req405)
	if res405.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", res405.Code)
	}

	// 5. Valid POST from PXE subnet records install_complete once and sanitizes hostname.
	recorded = nil
	reqOK := httptest.NewRequest(http.MethodPost, "/boot/install-report", strings.NewReader(`{"token":"`+winToken+`","hostname":"NB-042;rm -rf /"}`))
	reqOK.RemoteAddr = "10.30.0.105:1234"
	resOK := httptest.NewRecorder()
	handler.ServeHTTP(resOK, reqOK)
	if resOK.Code != http.StatusOK {
		t.Fatalf("valid report status = %d body=%q", resOK.Code, resOK.Body.String())
	}
	if len(recorded) != 1 || recorded[0].Kind != "install_complete" || recorded[0].MAC != "bc:24:11:0c:5a:d0" {
		t.Fatalf("unexpected recorded events: %+v", recorded)
	}
	if !strings.Contains(recorded[0].Path, "installation=11") || !strings.Contains(recorded[0].Path, "os=windows") || !strings.Contains(recorded[0].Path, "host=NB-042rm-rf") {
		t.Fatalf("unexpected event path: %q", recorded[0].Path)
	}

	// 6. Idempotent replay of the same token returns 200 without duplicating the event.
	reqReplay := httptest.NewRequest(http.MethodPost, "/boot/install-report", strings.NewReader(`{"token":"`+winToken+`","hostname":"NB-042"}`))
	reqReplay.RemoteAddr = "10.30.0.105:1235"
	resReplay := httptest.NewRecorder()
	handler.ServeHTTP(resReplay, reqReplay)
	if resReplay.Code != http.StatusOK {
		t.Fatalf("replay status = %d, want 200", resReplay.Code)
	}
	if len(recorded) != 1 {
		t.Fatalf("replay duplicated event: %+v", recorded)
	}

	// 7. Unknown token returns 404.
	req404 := httptest.NewRequest(http.MethodPost, "/boot/install-report", strings.NewReader(`{"token":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`))
	req404.RemoteAddr = "10.30.0.105:1236"
	res404 := httptest.NewRecorder()
	handler.ServeHTTP(res404, req404)
	if res404.Code != http.StatusNotFound {
		t.Fatalf("unknown token status = %d, want 404", res404.Code)
	}

	// 8. Legacy fallback by IP recent choice when mac query param is absent.
	tokStore.RecordChoiceForTest("10.30.0.120", "aa:bb:cc:dd:ee:ff", time.Now().UTC())
	reqLegacy := httptest.NewRequest(http.MethodGet, "/assets/windows-answers/3/"+sha+"/omb-answer.xml?installation=11", nil)
	reqLegacy.Host = "10.30.0.10:8080"
	reqLegacy.RemoteAddr = "10.30.0.120:4444"
	resLegacy := httptest.NewRecorder()
	handler.ServeHTTP(resLegacy, reqLegacy)
	if resLegacy.Code != http.StatusOK || !strings.Contains(resLegacy.Body.String(), "OMB first-boot install report") {
		t.Fatalf("expected IP fallback injection, status=%d", resLegacy.Code)
	}

	// 9. When ReportDisabled is true, no script is injected.
	if err := ai.Update(AfterInstallPolicy{ServerMode: AfterInstallServerPause, PauseSeconds: 3, LocalBootWindowMinutes: 60, ReportDisabled: true}); err != nil {
		t.Fatal(err)
	}
	reqOff := httptest.NewRequest(http.MethodGet, "/assets/windows-answers/3/"+sha+"/omb-answer.xml?installation=11&mac=BC:24:11:0C:5A:D0", nil)
	reqOff.Host = "10.30.0.10:8080"
	reqOff.RemoteAddr = "10.30.0.105:4444"
	resOff := httptest.NewRecorder()
	handler.ServeHTTP(resOff, reqOff)
	if resOff.Code != http.StatusOK || strings.Contains(resOff.Body.String(), "OMB first-boot install report") {
		t.Fatalf("expected no injection when ReportDisabled=true")
	}
}
