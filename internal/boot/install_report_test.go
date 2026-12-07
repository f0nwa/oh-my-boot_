package boot

import (
	"encoding/json"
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
	m := regexp.MustCompile(`/boot/ir\?t=([A-Za-z0-9_-]+)`).FindStringSubmatch(html.UnescapeString(res.Body.String()))
	if len(m) != 2 {
		t.Fatalf("missing injected short report URL in XML:\n%s", res.Body.String())
	}
	winToken := m[1]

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

	// 5. Valid POST via short /boot/ir?t=...&h=... from PXE subnet records install_complete once and sanitizes hostname.
	recorded = nil
	reqOK := httptest.NewRequest(http.MethodPost, "/boot/ir?t="+winToken+"&h=NB-042%3Brm+-rf+%2F", nil)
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

func TestInstallReportDetailedPayloadAndControlAPI(t *testing.T) {
	dir := t.TempDir()
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager(filepath.Join(dir, "access.json"), "10.30.0.0/24"))
	pub.SetAfterInstall(NewAfterInstallManager(filepath.Join(dir, "after-install.json")))
	store := NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(store)

	rawTok, hash, err := GenerateInstallReportToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.CreateInstallReportToken(t.Context(), InstallReportToken{
		TokenHash:      hash,
		MAC:            "bc:24:11:52:02:37",
		InstallationID: 19,
		OSKind:         InstallReportOSWindows,
		CreatedAt:      now,
		ExpiresAt:      now.Add(InstallReportTokenTTL),
	}); err != nil {
		t.Fatal(err)
	}

	var recorded []Event
	handler, err := NewDynamicHandler(dir, pub, func(ev Event) { recorded = append(recorded, ev) })
	if err != nil {
		t.Fatal(err)
	}
	controlHandler := ControlHandler(pub, nil, nil)

	// Before POST: Control API returns 404.
	res404 := httptest.NewRecorder()
	controlHandler.ServeHTTP(res404, httptest.NewRequest(http.MethodGet, "/install-reports/bc:24:11:52:02:37", nil))
	if res404.Code != http.StatusNotFound {
		t.Fatalf("before report status = %d, want 404", res404.Code)
	}

	// Invalid MAC returns 400.
	res400 := httptest.NewRecorder()
	controlHandler.ServeHTTP(res400, httptest.NewRequest(http.MethodGet, "/install-reports/not-a-mac", nil))
	if res400.Code != http.StatusBadRequest {
		t.Fatalf("invalid mac status = %d, want 400", res400.Code)
	}

	// PowerShell 5.1 style payload: single object for u, array for d, Cyrillic, NUL byte, oversized log.
	longLog := strings.Repeat("A", 18000) + "\nTAIL_MARKER_123"
	payload, err := json.Marshal(map[string]any{
		"h": "DESKTOP-T14G4",
		"d": []map[string]string{
			{
				"InfName":            "oem1.inf",
				"DeviceName":         "Сетевой адаптер Intel\x00 Wi-Fi 6E",
				"DeviceClass":        "Net",
				"DriverProviderName": "Intel Corporation",
				"DriverVersion":      "23.60.1.2",
			},
		},
		"u": map[string]string{
			"FriendlyName": "Контроллер шифрования PCI",
			"Class":        "Unknown",
			"Status":       "Error",
			"InstanceId":   `PCI\VEN_1022&DEV_15DF`,
		},
		"e": longLog,
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/boot/ir?t="+rawTok, strings.NewReader(string(payload)))
	req.RemoteAddr = "10.30.0.114:5555"
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("POST detailed report status = %d body=%q", res.Code, res.Body.String())
	}
	if len(recorded) != 1 || !strings.Contains(recorded[0].Path, "host=DESKTOP-T14G4") {
		t.Fatalf("unexpected recorded event: %+v", recorded)
	}

	// Control API now returns the sanitized report.
	resOK := httptest.NewRecorder()
	controlHandler.ServeHTTP(resOK, httptest.NewRequest(http.MethodGet, "/install-reports/BC:24:11:52:02:37", nil))
	if resOK.Code != http.StatusOK {
		t.Fatalf("GET install-reports status = %d body=%q", resOK.Code, resOK.Body.String())
	}
	var got InstallReportRecord
	if err := json.Unmarshal(resOK.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if got.MAC != "bc:24:11:52:02:37" || got.Hostname != "DESKTOP-T14G4" || got.InstallationID != 19 || got.OSKind != InstallReportOSWindows {
		t.Fatalf("unexpected report header: %+v", got)
	}
	if len(got.Detail.Drivers) != 1 || got.Detail.Drivers[0].InfName != "oem1.inf" || got.Detail.Drivers[0].DeviceName != "Сетевой адаптер Intel Wi-Fi 6E" {
		t.Fatalf("unexpected drivers: %+v", got.Detail.Drivers)
	}
	if len(got.Detail.ProblemDevices) != 1 || got.Detail.ProblemDevices[0].Name != "Контроллер шифрования PCI" || got.Detail.ProblemDevices[0].InstanceID != `PCI\VEN_1022&DEV_15DF` {
		t.Fatalf("unexpected problem devices: %+v", got.Detail.ProblemDevices)
	}
	if len(got.Detail.SetupErrLog) > maxInstallReportSetupErrBytes || !strings.HasSuffix(got.Detail.SetupErrLog, "TAIL_MARKER_123") {
		t.Fatalf("unexpected setuperr_log length=%d suffix ok=%v", len(got.Detail.SetupErrLog), strings.HasSuffix(got.Detail.SetupErrLog, "TAIL_MARKER_123"))
	}
}

func TestInstallReportSerialFallbackAndUbuntuPersistence(t *testing.T) {
	dir := t.TempDir()
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager(filepath.Join(dir, "access.json"), "10.30.0.0/24"))
	pub.SetAfterInstall(NewAfterInstallManager(filepath.Join(dir, "after-install.json")))
	pub.SetOSDrivers(NewOSDriversManager(filepath.Join(dir, "os-drivers.json")))
	store := NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(store)

	var recorded []Event
	handler, err := NewDynamicHandler(dir, pub, func(ev Event) { recorded = append(recorded, ev) })
	if err != nil {
		t.Fatal(err)
	}
	controlHandler := ControlHandler(pub, nil, nil)

	// 1. Machine sends /boot/hello with SMBIOS serial.
	helloReq := httptest.NewRequest(http.MethodGet, "/boot/hello?mac=bc:24:11:52:02:50&manufacturer=Dell+Inc.&product=Latitude+5440&serial=7XK2JQ3&platform=efi", nil)
	helloReq.RemoteAddr = "10.30.0.150:40000"
	helloRes := httptest.NewRecorder()
	handler.ServeHTTP(helloRes, helloReq)
	if helloRes.Code != http.StatusOK {
		t.Fatalf("hello status=%d", helloRes.Code)
	}

	// 2. Windows sends placeholder serial -> falls back to /boot/hello serial.
	winTok, winHash, err := GenerateInstallReportToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.CreateInstallReportToken(t.Context(), InstallReportToken{
		TokenHash: winHash, MAC: "bc:24:11:52:02:50", InstallationID: 7, OSKind: InstallReportOSWindows,
		CreatedAt: now, ExpiresAt: now.Add(InstallReportTokenTTL),
	}); err != nil {
		t.Fatal(err)
	}
	winReq := httptest.NewRequest(http.MethodPost, "/boot/ir?t="+winTok, strings.NewReader(`{"h":"DESKTOP-5440","s":"Default string","e":""}`))
	winReq.RemoteAddr = "10.30.0.150:50001"
	winRes := httptest.NewRecorder()
	handler.ServeHTTP(winRes, winReq)
	if winRes.Code != http.StatusOK {
		t.Fatalf("win POST status=%d body=%q", winRes.Code, winRes.Body.String())
	}

	// 3. Ubuntu sends hostname + DMI serial -> persisted into install_reports and boot_events.
	ubuTok, ubuHash, err := GenerateInstallReportToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateInstallReportToken(t.Context(), InstallReportToken{
		TokenHash: ubuHash, MAC: "bc:24:11:52:02:51", InstallationID: 8, OSKind: InstallReportOSUbuntu,
		CreatedAt: now, ExpiresAt: now.Add(InstallReportTokenTTL),
	}); err != nil {
		t.Fatal(err)
	}
	ubuReq := httptest.NewRequest(http.MethodPost, "/boot/install-report", strings.NewReader(`{"token":"`+ubuTok+`","hostname":"ubuntu-lab-02","serial":"PF4A91K2"}`))
	ubuReq.RemoteAddr = "10.30.0.151:50002"
	ubuRes := httptest.NewRecorder()
	handler.ServeHTTP(ubuRes, ubuReq)
	if ubuRes.Code != http.StatusOK {
		t.Fatalf("ubuntu POST status=%d body=%q", ubuRes.Code, ubuRes.Body.String())
	}

	// Verify both install_complete events include serial.
	var winPath, ubuPath string
	for _, ev := range recorded {
		if ev.Kind == "install_complete" && ev.MAC == "bc:24:11:52:02:50" {
			winPath = ev.Path
		}
		if ev.Kind == "install_complete" && ev.MAC == "bc:24:11:52:02:51" {
			ubuPath = ev.Path
		}
	}
	if !strings.Contains(winPath, "host=DESKTOP-5440") || !strings.Contains(winPath, "serial=7XK2JQ3") {
		t.Fatalf("expected win event path with host+hello fallback serial, got %q", winPath)
	}
	if !strings.Contains(ubuPath, "host=ubuntu-lab-02") || !strings.Contains(ubuPath, "serial=PF4A91K2") {
		t.Fatalf("expected ubuntu event path with host+serial, got %q", ubuPath)
	}

	// Verify Control API exposes serial for both Windows and Ubuntu reports.
	for _, tc := range []struct {
		mac, host, serial, osKind string
	}{
		{"bc:24:11:52:02:50", "DESKTOP-5440", "7XK2JQ3", InstallReportOSWindows},
		{"bc:24:11:52:02:51", "ubuntu-lab-02", "PF4A91K2", InstallReportOSUbuntu},
	} {
		recRes := httptest.NewRecorder()
		controlHandler.ServeHTTP(recRes, httptest.NewRequest(http.MethodGet, "/install-reports/"+tc.mac, nil))
		if recRes.Code != http.StatusOK {
			t.Fatalf("GET /install-reports/%s status=%d", tc.mac, recRes.Code)
		}
		var rec InstallReportRecord
		if err := json.Unmarshal(recRes.Body.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		if rec.Hostname != tc.host || rec.Serial != tc.serial || rec.OSKind != tc.osKind {
			t.Fatalf("report for %s = %+v, want host=%q serial=%q os=%q", tc.mac, rec, tc.host, tc.serial, tc.osKind)
		}
	}
}
