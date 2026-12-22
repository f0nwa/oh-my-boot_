package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

func testBootClient(t *testing.T, handler http.Handler) *BootClient {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "boot.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })
	return NewBootClient(socket)
}

func TestMachineSessionsSplitBootsAndNameOutcome(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 22, 47, 0, 0, time.UTC)
	mac := "52:54:00:b2:44:0d"
	dhcp := []agent.DHCPEvent{
		{At: t0, Kind: "PXE", MAC: mac, IP: "10.30.0.19", Detail: "proxy"},
		{At: t0.Add(time.Second), Kind: "tftp-sent", IP: "10.30.0.19", Detail: "ipxeboot/x86_64-sb/ipxe-shim.efi"},
		{At: t0.Add(2 * time.Hour), Kind: "PXE", MAC: mac, IP: "10.30.0.19", Detail: "proxy"},
		{At: t0.Add(2*time.Hour + time.Second), Kind: "tftp-failed", IP: "10.30.0.19", Detail: "ipxeboot/x86_64/undionly.kpxe"},
		{At: t0.Add(5 * time.Second), Kind: "PXE", MAC: "bc:24:11:00:00:01"},
	}
	httpEvents := []boot.Event{
		{At: t0.Add(10 * time.Second), Kind: "choice", Path: "/boot/choice?id=7", RemoteAddr: "10.30.0.19:1", MAC: mac},
		{At: t0.Add(3 * time.Second), Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.19:1", MAC: mac},
		{At: t0.Add(20 * time.Second), Kind: "asset", Path: "/assets/windows-profiles/3/boot.wim", RemoteAddr: "10.30.0.19:1", MAC: mac},
		{At: t0.Add(21 * time.Second), Kind: "asset", Path: "/assets/windows-driver-configs/7/omb-setup.cmd", RemoteAddr: "10.30.0.19:1", MAC: mac},
	}
	sessions := machineSessions(mac, httpEvents, dhcp, map[string]string{"install_7": "Win11 VirtIO"})
	if len(sessions) != 2 {
		t.Fatalf("sessions=%+v", sessions)
	}
	latest, first := sessions[0], sessions[1]
	if latest.Outcome != "loader_failed" || !latest.Failed() || len(latest.Steps) != 2 || !latest.Steps[1].Failed || latest.Steps[1].Stage != "TFTP" {
		t.Fatalf("latest=%+v", latest)
	}
	if first.Outcome != "files" || !first.OK() || first.Choice != "Win11 VirtIO" || len(first.Steps) != 6 {
		t.Fatalf("first=%+v", first)
	}
	stages := []string{}
	for _, step := range first.Steps {
		stages = append(stages, step.Stage)
	}
	if strings.Join(stages, ",") != "DHCP,TFTP,Меню,Выбор,Файлы,Файлы" {
		t.Fatalf("stages=%v", stages)
	}
}

func TestMachinePageRendersTimelineAndSessions(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 22, 47, 0, 0, time.UTC)
	data := samplePageData(langRU)
	data.Info.Path = "/events/machines/5"
	data.MACFilter = "52:54:00:b2:44:0d"
	data.Machine = &machineCard{MachineInfo: MachineInfo{ID: 5, MachineKey: "mac:" + data.MACFilter, MAC: data.MACFilter}, Known: true}
	data.Machines = []machineRow{{MAC: data.MACFilter, IP: "10.30.0.19", Firmware: "UEFI", Boots: 3}}
	data.Sessions = []bootSession{
		{Start: t0, End: t0, Outcome: "loader_failed", Steps: []machineStep{{At: t0, Stage: "TFTP", Text: "Загрузчик не отдан", Raw: "undionly.kpxe", Failed: true}}},
		{Start: t0.Add(-time.Hour), End: t0.Add(-time.Hour), Outcome: "files", Choice: "Win11 VirtIO"},
	}
	data.SessionIndex = 1
	body := renderPage("machine", data)
	for _, want := range []string{`class="outcome outcome-ok"`, "Получила файлы установки · Win11 VirtIO", `class="mono boots-count">3</strong>`, `href="/events/machines/5?boot=0"`, `?boot=1" class="active"`, `href="/events?tab=dhcp&mac=52%3a54%3a00%3ab2%3a44%3a0d"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page lacks %q: %s", want, body)
		}
	}
	data.SessionIndex = 0
	if body := renderPage("machine", data); !strings.Contains(body, `class="outcome outcome-bad"`) || !strings.Contains(body, `class="timeline-step failed"`) || !strings.Contains(body, "TFTP не отдал загрузчик") {
		t.Fatalf("failed boot: %s", body)
	}
	data.Machines[0].Boots = 0
	if body := renderPage("machine", data); !strings.Contains(body, `<span class="mono muted">0</span>`) {
		t.Fatalf("zero boots should be muted, got: %s", body)
	}
	data.Machines[0].Boots = 3
	data.Lang = langEN
	if found := cyrillic.FindAllString(renderPage("machine", data), 5); len(found) > 0 {
		t.Fatalf("English machine page has Russian text: %v", found)
	}
}

func TestMachinePageRejectsBadMACAndLinksFromEvents(t *testing.T) {
	s := &Server{Store: authOnlyStore{user: User{ID: 1, Role: "observer", Enabled: true}}}
	req := httptest.NewRequest(http.MethodGet, "/events/machines/not-a-id", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("bad ID status=%d", res.Code)
	}
	if body := libraryGet(t, s, "/events/machines/by-mac?mac=52:54:00:B2:44:0D"); !strings.Contains(body, "52:54:00:b2:44:0d") || !strings.Contains(body, "Записей об этой машине пока нет.") {
		t.Fatalf("empty machine page: %s", body)
	}
	data := samplePageData(langRU)
	data.Tab = "machines"
	data.Machines = []machineRow{{MAC: "bc:24:11:04:2a:ed", LastSeen: time.Now()}}
	if body := renderPage("events", data); !strings.Contains(body, `href="/events/machines/by-mac?mac=bc%3a24%3a11%3a04%3a2a%3aed"`) {
		t.Fatalf("events page does not link machines: %s", body)
	}
}

func TestMachinePageTargetedBootEvents(t *testing.T) {
	var requestedKey string
	var requestedLimit string
	bootSrv := testBootClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" {
			http.NotFound(w, r)
			return
		}
		requestedKey = r.URL.Query().Get("machine_key")
		requestedLimit = r.URL.Query().Get("limit")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]\n"))
	}))

	s := &Server{
		Store: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		Boot:  bootSrv,
	}

	targetMAC := "52:54:00:b2:44:0d"
	body := libraryGet(t, s, "/events/machines/by-mac?mac="+targetMAC)
	if requestedKey != "mac:"+targetMAC {
		t.Fatalf("expected Boot to be queried with machine_key=%q, got %q", "mac:"+targetMAC, requestedKey)
	}
	if requestedLimit != "500" {
		t.Fatalf("expected Boot to be queried with limit=500, got %q", requestedLimit)
	}
	if !strings.Contains(body, targetMAC) {
		t.Fatalf("body should contain target MAC: %s", body)
	}
}

func TestMachinePageHasNoDetails(t *testing.T) {
	data := samplePageData(langRU)
	data.MACFilter = "52:54:00:b2:44:0d"
	data.Machine = &machineCard{
		MachineInfo: MachineInfo{
			MAC:                  data.MACFilter,
			Name:                 "Тестовая машина",
			Manufacturer:         "QEMU",
			Product:              "Standard PC",
			ManufacturerOverride: "OMB Maker",
			ProductOverride:      "OMB Model",
			Note:                 "Заметка тестовой машины",
		},
		Known: true,
	}
	body := renderPage("machine", data)
	if strings.Contains(body, "<details") || strings.Contains(body, "</details>") {
		t.Fatalf("machine page must not contain <details>: %s", body)
	}
	if strings.Contains(body, "<summary") || strings.Contains(body, "</summary>") {
		t.Fatalf("machine page must not contain <summary>: %s", body)
	}
	for _, want := range []string{
		`data-machine-inline-edit`,
		`id="machine-delete-dialog"`,
		`data-ie-open="name"`,
		`data-ie-open="manufacturer"`,
		`data-ie-open="product"`,
		`data-ie-open="note"`,
		`data-ie-quick-reset="manufacturer"`,
		`data-ie-quick-reset="product"`,
		"data-machine-delete-open",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page lacks %q: %s", want, body)
		}
	}
	for _, forbidden := range []string{`id="machine-edit-dialog"`, "data-machine-edit-open"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("machine page must not contain %q", forbidden)
		}
	}
}

func TestMachinePageInlineEditScript(t *testing.T) {
	s := &Server{}
	js := libraryGet(t, s, "/assets/machine-page.js")
	for _, want := range []string{
		"data-machine-inline-edit",
		"openFieldEditor",
		"submitField",
		"data-ie-quick-reset",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("/assets/machine-page.js missing %q", want)
		}
	}
}

func TestMachinePageLoadsDialogScriptUnderCSP(t *testing.T) {
	data := samplePageData(langRU)
	data.MACFilter = "52:54:00:b2:44:0d"
	body := renderPage("machine", data)
	if !strings.Contains(body, `src="/assets/machine-page.js"`) {
		t.Fatal("machine page must load dialog handlers from a same-origin script allowed by CSP")
	}
	if strings.Contains(body, "<script>\n(function()") {
		t.Fatal("machine page must not use inline dialog handlers blocked by CSP")
	}
}

func TestMachinePageInstallReportCardAndJSONDownload(t *testing.T) {
	mac := "bc:24:11:52:02:37"
	pub, err := boot.NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	tokStore := boot.NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(tokStore)
	created := time.Date(2026, 12, 4, 13, 18, 5, 0, time.UTC)
	if err := tokStore.SaveInstallReport(t.Context(), boot.InstallReportRecord{
		MAC:            mac,
		InstallationID: 12,
		OSKind:         boot.InstallReportOSWindows,
		Hostname:       "DESKTOP-T14G4",
		CreatedAt:      created,
		Detail: boot.InstallReportDetail{
			Drivers: []boot.InstallReportDriver{
				{InfName: "oem1.inf", DeviceName: "Intel Wi-Fi 6E", Class: "Net", Provider: "Intel", Version: "23.60.1.2"},
			},
			ProblemDevices: []boot.InstallReportProblemDevice{
				{Name: "PCI Encryption Controller", Class: "Unknown", Status: "Error", InstanceID: `PCI\VEN_1022&DEV_15DF`},
			},
			SetupErrLog: "2026-12-04 Error CBS",
		},
	}); err != nil {
		t.Fatal(err)
	}

	bootClient := testBootClient(t, boot.ControlHandler(pub, nil, nil))
	store := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "observer", Enabled: true}},
		machines: map[string]MachineInfo{
			"mac:" + mac: {ID: 10, MachineKey: "mac:" + mac, MAC: mac},
		},
	}
	s := &Server{Store: store, Boot: bootClient}

	// Render RU inline report panel.
	data := samplePageData(langRU)
	data.MACFilter = mac
	data.Machine = &machineCard{MachineInfo: MachineInfo{ID: 10, MachineKey: "mac:" + mac, MAC: mac}, Known: true}
	rep, err := bootClient.LatestInstallReport(t.Context(), "mac:"+mac)
	if err != nil || rep == nil {
		t.Fatalf("LatestInstallReport err=%v rep=%v", err, rep)
	}
	data.MachineInstallReport = rep
	bodyRU := renderPage("machine", data)
	for _, want := range []string{
		`id="machine-install-report-panel"`,
		"История отчётов",
		"DESKTOP-T14G4",
		"Проблемные устройства",
		"Установленные OEM-драйверы",
		`class="dot dot-error" data-report-log-dot`,
		"PCI Encryption Controller",
		"oem1.inf",
		"2026-12-04 Error CBS",
		`/events/machines/10/install-report.json`,
	} {
		if !strings.Contains(bodyRU, want) {
			t.Fatalf("RU machine page missing %q", want)
		}
	}
	if strings.Contains(bodyRU, "<details") {
		t.Fatal("install report UI must not use <details>")
	}
	if strings.Contains(bodyRU, `id="machine-install-report-dialog"`) {
		t.Fatal("install report UI must be rendered inline, not in a modal dialog")
	}
	if strings.Contains(bodyRU, "install-report-kpis") {
		t.Fatal("install report UI must not duplicate tab counts with KPI chips")
	}

	// Render EN inline report panel.
	dataEN := samplePageData(langEN)
	dataEN.MACFilter = mac
	dataEN.Machine = data.Machine
	dataEN.MachineInstallReport = rep
	bodyEN := renderPage("machine", dataEN)
	for _, want := range []string{
		"Report history",
		"OS installation report",
		"Problem devices",
		"Installed OEM drivers",
		"Download JSON",
	} {
		if !strings.Contains(bodyEN, want) {
			t.Fatalf("EN machine page missing %q", want)
		}
	}

	// JSON download endpoint returns formatted attachment.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/events/machines/10/install-report.json", nil)
	req.SetPathValue("id", "10")
	s.machineInstallReportJSON(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("install-report.json status = %d body=%q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "omb-install-report-bc-24-11-52-02-37.json") {
		t.Fatalf("unexpected Content-Disposition: %q", rec.Header().Get("Content-Disposition"))
	}
	var downloaded boot.InstallReportRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &downloaded); err != nil {
		t.Fatalf("decode downloaded report: %v", err)
	}
	if downloaded.Hostname != "DESKTOP-T14G4" || len(downloaded.Detail.Drivers) != 1 || len(downloaded.Detail.ProblemDevices) != 1 {
		t.Fatalf("unexpected downloaded report: %+v", downloaded)
	}

	// Unknown machine ID returns 404.
	rec404 := httptest.NewRecorder()
	req404 := httptest.NewRequest(http.MethodGet, "/events/machines/999/install-report.json", nil)
	req404.SetPathValue("id", "999")
	s.machineInstallReportJSON(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("missing report status = %d, want 404", rec404.Code)
	}
}

func TestMachinePageInstallReportHistoryUIAndEndpoints(t *testing.T) {
	mac := "bc:24:11:52:02:38"
	otherMAC := "bc:24:11:52:02:39"
	pub, err := boot.NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	tokStore := boot.NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(tokStore)

	t1 := time.Date(2026, 12, 7, 0, 0, 19, 0, time.UTC)
	t2 := time.Date(2026, 12, 7, 2, 18, 11, 0, time.UTC)
	if err := tokStore.SaveInstallReport(t.Context(), boot.InstallReportRecord{
		MAC:            mac,
		InstallationID: 12,
		OSKind:         boot.InstallReportOSWindows,
		Hostname:       "DESKTOP-OLD",
		CreatedAt:      t1,
		Detail: boot.InstallReportDetail{
			ProblemDevices: []boot.InstallReportProblemDevice{
				{Name: "PCI Device", Class: "Unknown", Status: "Error", InstanceID: `PCI\VEN_1AF4&DEV_1002`},
			},
			SetupErrLog: "2026-12-07 Error old",
		},
	}); err != nil {
		t.Fatal(err)
	}

	bootClient := testBootClient(t, boot.ControlHandler(pub, nil, nil))
	store := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "observer", Enabled: true}},
		machines: map[string]MachineInfo{
			"mac:" + mac:      {ID: 11, MachineKey: "mac:" + mac, MAC: mac},
			"mac:" + otherMAC: {ID: 12, MachineKey: "mac:" + otherMAC, MAC: otherMAC},
		},
	}
	s := &Server{Store: store, Boot: bootClient}

	// Only reports (no boot sessions): reports split shown without redundant tab bar.
	singleRep, err := bootClient.LatestInstallReport(t.Context(), "mac:"+mac)
	if err != nil || singleRep == nil {
		t.Fatalf("LatestInstallReport err=%v rep=%v", err, singleRep)
	}
	singleList, err := bootClient.ListInstallReports(t.Context(), "mac:"+mac)
	if err != nil || len(singleList) != 1 {
		t.Fatalf("ListInstallReports single err=%v len=%d", err, len(singleList))
	}
	dataSingle := samplePageData(langRU)
	dataSingle.MACFilter = mac
	dataSingle.Machine = &machineCard{MachineInfo: MachineInfo{ID: 11, MachineKey: "mac:" + mac, MAC: mac}, Known: true}
	dataSingle.MachineInstallReport = singleRep
	dataSingle.MachineInstallReports = singleList
	bodySingle := renderPage("machine", dataSingle)
	if strings.Contains(bodySingle, "machine-history-tabs") {
		t.Fatal("page without boot sessions must not render redundant switcher tabs")
	}
	if !strings.Contains(bodySingle, `id="machine-install-report-panel"`) {
		t.Fatal("page with only reports must still render install report panel")
	}

	// Add second report + boot session and verify top switcher tabs + inline history split + endpoints.
	if err := tokStore.SaveInstallReport(t.Context(), boot.InstallReportRecord{
		MAC:            mac,
		InstallationID: 12,
		OSKind:         boot.InstallReportOSWindows,
		Hostname:       "WIN11-NEW",
		CreatedAt:      t2,
		Detail: boot.InstallReportDetail{
			Drivers: []boot.InstallReportDriver{
				{InfName: "oem0.inf", DeviceName: "VirtIO Net", Class: "Net", Provider: "Red Hat", Version: "100.96"},
				{InfName: "oem1.inf", DeviceName: "VirtIO Balloon", Class: "System", Provider: "Red Hat", Version: "100.96"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	latest, err := bootClient.LatestInstallReport(t.Context(), "mac:"+mac)
	if err != nil || latest == nil {
		t.Fatalf("LatestInstallReport(2) err=%v rep=%v", err, latest)
	}
	list, err := bootClient.ListInstallReports(t.Context(), "mac:"+mac)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListInstallReports(2) err=%v len=%d", err, len(list))
	}
	if list[0].Hostname != "WIN11-NEW" || list[0].DriversCount != 2 || list[0].ProblemCount != 0 || list[0].HasSetupErr {
		t.Fatalf("unexpected newest summary: %+v", list[0])
	}
	if list[1].Hostname != "DESKTOP-OLD" || list[1].DriversCount != 0 || list[1].ProblemCount != 1 || !list[1].HasSetupErr {
		t.Fatalf("unexpected older summary: %+v", list[1])
	}

	sampleSessions := []bootSession{{Start: t2, Outcome: "install_complete", Choice: "Windows 11"}}

	dataRU := samplePageData(langRU)
	dataRU.MACFilter = mac
	dataRU.Machine = dataSingle.Machine
	dataRU.Sessions = sampleSessions
	dataRU.MachineInstallReport = latest
	dataRU.MachineInstallReports = list
	dataRU.MachineTab = "reports"
	bodyRU := renderPage("machine", dataRU)
	for _, want := range []string{
		"machine-history-tabs",
		"История запусков",
		"История отчётов",
		"install-report-history-item",
		"WIN11-NEW",
		"DESKTOP-OLD",
	} {
		if !strings.Contains(bodyRU, want) {
			t.Fatalf("RU history machine page missing %q", want)
		}
	}

	dataEN := samplePageData(langEN)
	dataEN.MACFilter = mac
	dataEN.Machine = dataSingle.Machine
	dataEN.Sessions = sampleSessions
	dataEN.MachineInstallReport = latest
	dataEN.MachineInstallReports = list
	dataEN.MachineTab = "reports"
	bodyEN := renderPage("machine", dataEN)
	for _, want := range []string{
		"Boot history",
		"Report history",
		"WIN11-NEW",
		"DESKTOP-OLD",
	} {
		if !strings.Contains(bodyEN, want) {
			t.Fatalf("EN history machine page missing %q", want)
		}
	}

	// GET /events/machines/{id}/install-reports/{report_id} returns older report.
	oldID := list[1].ID
	recByID := httptest.NewRecorder()
	reqByID := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/events/machines/11/install-reports/%d", oldID), nil)
	reqByID.SetPathValue("id", "11")
	reqByID.SetPathValue("report_id", strconv.FormatInt(oldID, 10))
	s.machineInstallReportByID(recByID, reqByID)
	if recByID.Code != http.StatusOK {
		t.Fatalf("machineInstallReportByID status = %d body=%q", recByID.Code, recByID.Body.String())
	}
	var payload machineInstallReportPayload
	if err := json.Unmarshal(recByID.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.ID != oldID || payload.Hostname != "DESKTOP-OLD" || payload.OSLabel != "Windows" || len(payload.Detail.ProblemDevices) != 1 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	wantDownloadURL := fmt.Sprintf("/events/machines/11/install-report.json?id=%d", oldID)
	if payload.DownloadURL != wantDownloadURL {
		t.Fatalf("download_url = %q, want %q", payload.DownloadURL, wantDownloadURL)
	}

	// Wrong machine for existing report ID must return 404.
	recWrongMAC := httptest.NewRecorder()
	reqWrongMAC := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/events/machines/12/install-reports/%d", oldID), nil)
	reqWrongMAC.SetPathValue("id", "12")
	reqWrongMAC.SetPathValue("report_id", strconv.FormatInt(oldID, 10))
	s.machineInstallReportByID(recWrongMAC, reqWrongMAC)
	if recWrongMAC.Code != http.StatusNotFound {
		t.Fatalf("wrong machine status = %d, want 404", recWrongMAC.Code)
	}

	// Download JSON by ?id=N returns the selected historical report.
	recDL := httptest.NewRecorder()
	reqDL := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/events/machines/11/install-report.json?id=%d", oldID), nil)
	reqDL.SetPathValue("id", "11")
	s.machineInstallReportJSON(recDL, reqDL)
	if recDL.Code != http.StatusOK {
		t.Fatalf("install-report.json?id status = %d body=%q", recDL.Code, recDL.Body.String())
	}
	wantFilename := fmt.Sprintf("omb-install-report-%s-%d.json", strings.ReplaceAll(mac, ":", "-"), oldID)
	if !strings.Contains(recDL.Header().Get("Content-Disposition"), wantFilename) {
		t.Fatalf("unexpected Content-Disposition: %q, want %q", recDL.Header().Get("Content-Disposition"), wantFilename)
	}
	var dl boot.InstallReportRecord
	if err := json.Unmarshal(recDL.Body.Bytes(), &dl); err != nil {
		t.Fatalf("decode downloaded historical report: %v", err)
	}
	if dl.ID != oldID || dl.Hostname != "DESKTOP-OLD" {
		t.Fatalf("unexpected downloaded historical report: %+v", dl)
	}
}

func TestInstallReportBenignSetupErrNoiseIsClean(t *testing.T) {
	benign := "2026-12-06 23:56:51, Error                 [setup.exe] System disks found\n"
	if boot.HasSignificantSetupErr("") {
		t.Fatal("empty log must not be significant")
	}
	if boot.HasSignificantSetupErr(benign) {
		t.Fatal("benign System disks found line must not be treated as error")
	}
	if !boot.HasSignificantSetupErr(benign + "2026-12-06 23:57:01, Error [0x060431] IBS Failed to inject driver") {
		t.Fatal("real error alongside benign line must be treated as error")
	}

	mac := "bc:24:11:52:02:40"
	pub, err := boot.NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	tokStore := boot.NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(tokStore)
	if err := tokStore.SaveInstallReport(t.Context(), boot.InstallReportRecord{
		MAC:      mac,
		OSKind:   boot.InstallReportOSWindows,
		Hostname: "WIN11-CLEAN",
		Detail:   boot.InstallReportDetail{SetupErrLog: benign},
	}); err != nil {
		t.Fatal(err)
	}
	bootClient := testBootClient(t, boot.ControlHandler(pub, nil, nil))
	list, err := bootClient.ListInstallReports(t.Context(), "mac:"+mac)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListInstallReports err=%v len=%d", err, len(list))
	}
	if list[0].HasSetupErr {
		t.Fatalf("benign setuperr.log must have HasSetupErr=false: %+v", list[0])
	}
	rep, err := bootClient.LatestInstallReport(t.Context(), "mac:"+mac)
	if err != nil || rep == nil {
		t.Fatalf("LatestInstallReport err=%v rep=%v", err, rep)
	}
	data := samplePageData(langRU)
	data.MACFilter = mac
	data.MachineInstallReport = rep
	data.MachineInstallReports = list
	body := renderPage("machine", data)
	for _, want := range []string{
		`class="dot dot-ok" data-report-log-dot`,
		"Значимых ошибок установки не обнаружено",
		"[setup.exe] System disks found",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("benign setuperr.log page missing %q", want)
		}
	}
	if strings.Contains(body, `class="dot dot-error" data-report-log-dot`) {
		t.Fatal("benign setuperr.log must not show error dot on setuperr.log tab")
	}
}

func TestMachinePageShowsOSHostnameSerialAndUbuntuReport(t *testing.T) {
	mac := "bc:24:11:52:02:41"
	t0 := time.Date(2026, 12, 7, 11, 30, 0, 0, time.UTC)
	if got := formatInstallCompleteDetail("/boot/install-report?installation=3&os=windows&host=DESKTOP-5440&serial=7XK2JQ3"); got != "Windows · DESKTOP-5440 · S/N 7XK2JQ3" {
		t.Fatalf("formatInstallCompleteDetail = %q", got)
	}

	pub, err := boot.NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	tokStore := boot.NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(tokStore)
	if err := tokStore.SaveInstallReport(t.Context(), boot.InstallReportRecord{
		MAC:      mac,
		OSKind:   boot.InstallReportOSUbuntu,
		Hostname: "ubuntu-lab-02",
		Serial:   "VM-LAB-002",
	}); err != nil {
		t.Fatal(err)
	}
	bootClient := testBootClient(t, boot.ControlHandler(pub, nil, nil))
	store := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "operator", Enabled: true}},
		machines: map[string]MachineInfo{
			"mac:" + mac: {ID: 15, MachineKey: "mac:" + mac, MAC: mac, FirstSeen: t0, LastSeen: t0, Serial: "VM-LAB-002", OSHostname: "ubuntu-lab-02", OSHostnameOS: "ubuntu", OSHostnameAt: &t0},
		},
	}
	s := &Server{Store: store, Boot: bootClient}

	body := libraryGet(t, s, "/events/machines/15?tab=reports")
	for _, want := range []string{
		`id="machine-heading" class="mono-title ie-title-editable"`,
		`><span>ubuntu-lab-02</span>`,
		`Имя хоста (ОС)`,
		`S/N VM-LAB-002`,
		`Первый запуск Ubuntu подтверждён.`,
		`data-report-windows hidden`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page missing %q", want)
		}
	}

	jsonBody := libraryGet(t, s, "/events/machines/15/install-reports/1")
	if !strings.Contains(jsonBody, `"serial":"VM-LAB-002"`) || !strings.Contains(jsonBody, `"hostname":"ubuntu-lab-02"`) {
		t.Fatalf("report by id json missing serial/hostname: %s", jsonBody)
	}
}

func TestMachineBootHistoryCSS_NoOverflow(t *testing.T) {
	cssBytes, err := os.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	css := string(cssBytes)

	for _, want := range []string{
		".split-side{flex:1 1 320px;max-width:360px;min-width:0}",
		".session-list a>span:nth-child(2){min-width:0;overflow-wrap:anywhere}",
		".session-list .dot{margin:0;justify-self:center}",
		".timeline-text{min-width:0;overflow-wrap:anywhere}",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("style.css missing %q", want)
		}
	}
}

func TestMachineBootHistorySwitchesInPlace(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 17, 53, 0, 0, time.UTC)
	data := samplePageData(langRU)
	data.Info.Path = "/events/machines/5"
	data.MACFilter = "52:54:00:b2:44:0d"
	data.Machine = &machineCard{MachineInfo: MachineInfo{ID: 5, MachineKey: "mac:" + data.MACFilter, MAC: data.MACFilter}, Known: true}
	data.Sessions = []bootSession{
		{Start: t0, End: t0, Outcome: "dhcp_only"},
		{Start: t0.Add(-time.Hour), End: t0.Add(-time.Hour), Outcome: "install_complete", Choice: "Windows 11 26H2"},
	}
	data.SessionIndex = 1

	body := renderPage("machine", data)
	for _, want := range []string{
		`href="/events/machines/5?boot=0" data-boot-index="0"`,
		`href="/events/machines/5?boot=1" class="active" aria-current="page" data-boot-index="1"`,
		`<div data-boot-panel="0" hidden>`,
		`<div data-boot-panel="1">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page missing %q", want)
		}
	}

	s := &Server{}
	js := libraryGet(t, s, "/assets/machine-page.js")
	for _, want := range []string{
		"[data-boot-index]",
		"[data-boot-panel]",
		"e.preventDefault()",
		"u.searchParams.set('boot', idx)",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("/assets/machine-page.js missing %q", want)
		}
	}
}

func TestMachinePageMergesMACFallbackMenuAndAssetEvents(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 21, 37, 0, time.UTC)
	mac := "52:54:00:aa:bb:cc"
	hwKey := "uuid:11111111-2222-3333-4444-555555555555"

	bootSrv := testBootClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("machine_key") {
		case hwKey:
			_ = json.NewEncoder(w).Encode([]boot.Event{
				{ID: 10, At: t0.Add(time.Second), Kind: "hello", Path: "/boot/hello?mac=" + mac + "&manufacturer=LENOVO&product=21M3&uuid=11111111-2222-3333-4444-555555555555", RemoteAddr: "192.0.2.70:54853", MAC: mac, MachineKey: hwKey},
				{ID: 11, At: t0.Add(4 * time.Second), Kind: "choice", Path: "/boot/choice?id=11", RemoteAddr: "192.0.2.70:54853", MAC: mac, MachineKey: hwKey},
			})
		case "mac:" + mac:
			_ = json.NewEncoder(w).Encode([]boot.Event{
				{ID: 9, At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "192.0.2.70:54853", MAC: mac, MachineKey: "mac:" + mac, Status: 200},
				{ID: 12, At: t0.Add(5 * time.Second), Kind: "asset", Path: "/assets/windows/wimboot", RemoteAddr: "192.0.2.70:54853", MAC: mac, MachineKey: "mac:" + mac, Status: 200, Bytes: 76000, Size: 76000},
				{ID: 13, At: t0.Add(65 * time.Second), Kind: "asset", Path: "/assets/windows-driver-wims/abc/boot.wim", RemoteAddr: "192.0.2.70:54853", MAC: mac, MachineKey: "mac:" + mac, Status: 200, Bytes: 5242880, Size: 524288000},
			})
		default:
			_, _ = w.Write([]byte("[]\n"))
		}
	}))

	st := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		machines: map[string]MachineInfo{
			hwKey: {
				ID:         22,
				MachineKey: hwKey,
				MAC:        mac,
				MACs:       []MachineMAC{{MAC: mac}},
			},
		},
	}
	s := &Server{Store: st, Boot: bootSrv}

	body := libraryGet(t, s, "/events/machines/22")
	for _, want := range []string{
		`загрузок меню: <strong class="mono boots-count">1</strong>`,
		"Показано меню",
		"/assets/windows/wimboot",
		"/assets/windows-driver-wims/abc/boot.wim",
		"Передача прервалась",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page missing %q", want)
		}
	}
	if strings.Contains(body, "Установка выбрана, загрузка файлов не началась") {
		t.Fatalf("machine page still shows choice-only outcome despite boot.wim failure")
	}
}

func TestMachinePageSharedMACFallbackFiltersUnrelatedBoots(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 21, 37, 0, time.UTC)
	mac := "52:54:00:aa:bb:dd"
	hwKey := "uuid:aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	bootSrv := testBootClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("machine_key") {
		case hwKey:
			_ = json.NewEncoder(w).Encode([]boot.Event{
				{ID: 20, At: t0.Add(time.Second), Kind: "hello", Path: "/boot/hello?mac=" + mac + "&uuid=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", RemoteAddr: "192.0.2.71:50001", MAC: mac, MachineKey: hwKey},
			})
		case "mac:" + mac:
			_ = json.NewEncoder(w).Encode([]boot.Event{
				{ID: 19, At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "192.0.2.71:50001", MAC: mac, MachineKey: "mac:" + mac, Status: 200},
				{ID: 1, At: t0.Add(-2 * time.Hour), Kind: "asset", Path: "/assets/windows-driver-wims/other/boot.wim", RemoteAddr: "192.0.2.72:40000", MAC: mac, MachineKey: "mac:" + mac, Status: 200, Bytes: 100, Size: 100},
			})
		default:
			_, _ = w.Write([]byte("[]\n"))
		}
	}))

	st := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		machines: map[string]MachineInfo{
			hwKey: {
				ID:         23,
				MachineKey: hwKey,
				MAC:        mac,
				MACs:       []MachineMAC{{MAC: mac}},
			},
			"uuid:bbbbbbbb-cccc-dddd-eeee-ffffffffffff": {
				ID:         24,
				MachineKey: "uuid:bbbbbbbb-cccc-dddd-eeee-ffffffffffff",
				MAC:        mac,
				MACs:       []MachineMAC{{MAC: mac}},
			},
		},
	}
	s := &Server{Store: st, Boot: bootSrv}

	body := libraryGet(t, s, "/events/machines/23")
	if !strings.Contains(body, "Показано меню") {
		t.Fatalf("shared-MAC machine page missing its own nearby menu event")
	}
	if strings.Contains(body, "/assets/windows-driver-wims/other/boot.wim") {
		t.Fatalf("shared-MAC machine page leaked unrelated asset event from 2 hours earlier")
	}
}

type adapterTestStore struct {
	*bookStore
	rules []MacRule
}

func (a *adapterTestStore) MacRules(context.Context) ([]MacRule, error) {
	return append([]MacRule(nil), a.rules...), nil
}

func (a *adapterTestStore) AddMacRule(_ context.Context, r MacRule) (int64, error) {
	r.ID = int64(len(a.rules) + 1)
	a.rules = append(a.rules, r)
	return r.ID, nil
}

func (a *adapterTestStore) EditMacRule(_ context.Context, r MacRule) error {
	for i := range a.rules {
		if a.rules[i].ID == r.ID {
			a.rules[i] = r
			return nil
		}
	}
	return errMacRuleNotFound
}

func (a *adapterTestStore) DeleteMacRule(_ context.Context, id int64) error {
	for i := range a.rules {
		if a.rules[i].ID == id {
			a.rules = append(a.rules[:i], a.rules[i+1:]...)
			return nil
		}
	}
	return nil
}

func (a *adapterTestStore) SetMachineNetworkDriver(_ context.Context, mac, driver string) error {
	for k, m := range a.machines {
		if m.MAC == mac {
			m.NetworkDriver = driver
			a.machines[k] = m
		}
	}
	return nil
}

func TestMachinePageSharedAdapterFiltersForeignTFTPAndLocksDriver(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	mac := "00:1b:21:44:88:aa"
	hwKey := "uuid:11111111-2222-3333-4444-555555555555"

	bootSrv := testBootClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/journal/settings" {
			_, _ = w.Write([]byte("{}\n"))
			return
		}
		if r.URL.Path != "/events" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("machine_key") == hwKey {
			_ = json.NewEncoder(w).Encode([]boot.Event{
				{ID: 10, At: t0, Kind: "hello", Path: "/boot/hello?mac=" + mac + "&uuid=11111111-2222-3333-4444-555555555555", RemoteAddr: "192.0.2.57:50001", MAC: mac, MachineKey: hwKey},
			})
			return
		}
		_, _ = w.Write([]byte("[]\n"))
	}))
	agentSock := filepath.Join(t.TempDir(), "agent.sock")
	agentLn, err := net.Listen("unix", agentSock)
	if err != nil {
		t.Fatal(err)
	}
	agentHTTP := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dhcp-events":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]agent.DHCPEvent{
				{At: t0.Add(-5 * time.Second), Kind: "tftp-sent", MAC: mac, IP: "192.0.2.57", Detail: "ipxeboot/x86_64-sb/snponly-shim.efi"},
				// Foreign laptop booted 3 hours later through the same shared adapter and hung before /boot/hello.
				{At: t0.Add(3 * time.Hour), Kind: "tftp-sent", MAC: mac, IP: "192.0.2.99", Detail: "ipxeboot/x86_64-sb/ipxe-shim.efi"},
			})
		case "/config":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"default_driver":"ipxe"}`))
		default:
			http.NotFound(w, r)
		}
	})}
	go func() { _ = agentHTTP.Serve(agentLn) }()
	t.Cleanup(func() { _ = agentHTTP.Close() })
	agentSrv := NewAgentClient(agentSock)

	st := &adapterTestStore{
		bookStore: &bookStore{
			authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
			machines: map[string]MachineInfo{
				hwKey: {
					ID:         25,
					MachineKey: hwKey,
					MAC:        mac,
					MACs:       []MachineMAC{{MAC: mac}},
				},
			},
		},
		rules: []MacRule{{
			ID:            7,
			Title:         "Адаптер Belkin #1",
			Prefixes:      []string{mac},
			Prefix:        mac,
			NetworkDriver: "snp",
			SharedAdapter: true,
		}},
	}
	s := &Server{Store: st, Boot: bootSrv, Agent: agentSrv}

	body := libraryGet(t, s, "/events/machines/25")
	for _, want := range []string{
		"общий адаптер",
		"adapter-notice",
		"/machine-rules#rule-7",
		"/events?tab=dhcp&mac=00%3a1b%3a21%3a44%3a88%3aaa",
		"snponly-shim.efi",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("shared-adapter machine page missing %q", want)
		}
	}
	if strings.Contains(body, `id="m-network-driver"`) {
		t.Fatalf("shared-adapter machine page should not render editable driver select")
	}
	if strings.Contains(body, "ipxeboot/x86_64-sb/ipxe-shim.efi") || strings.Contains(body, "192.0.2.99") {
		t.Fatalf("shared-adapter machine page leaked foreign TFTP attempt from 3 hours later")
	}

	// Direct POST to /network-driver must be rejected with 409.
	form := url.Values{"csrf": {CSRFToken("test-token")}, "network_driver": {"ipxe"}}
	req := httptest.NewRequest(http.MethodPost, "/events/machines/25/network-driver", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusConflict {
		t.Fatalf("POST /network-driver on shared adapter status=%d, want 409", res.Code)
	}
}

func TestMachineMarkSharedAdapterCreatesRuleAndClearsOverride(t *testing.T) {
	mac := "00:1b:21:44:88:bb"
	hwKey := "uuid:22222222-3333-4444-5555-666666666666"
	st := &adapterTestStore{
		bookStore: &bookStore{
			authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
			machines: map[string]MachineInfo{
				hwKey: {
					ID:            26,
					MachineKey:    hwKey,
					MAC:           mac,
					NetworkDriver: "ipxe",
					MACs:          []MachineMAC{{MAC: mac}},
				},
			},
		},
	}
	s := &Server{Store: st}

	form := url.Values{
		"csrf":           {CSRFToken("test-token")},
		"title":          {"Адаптер Belkin #2"},
		"network_driver": {"snp"},
		"note":           {"Стол инженера"},
	}
	req := httptest.NewRequest(http.MethodPost, "/events/machines/26/mark-adapter", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /mark-adapter status=%d, want 303: %s", res.Code, res.Body.String())
	}
	if len(st.rules) != 1 || !st.rules[0].SharedAdapter || st.rules[0].NetworkDriver != "snp" || st.rules[0].SingleFullMAC() != mac {
		t.Fatalf("created rule = %+v", st.rules)
	}
	if st.machines[hwKey].NetworkDriver != "" {
		t.Fatalf("expected machine personal NetworkDriver to be cleared, got %q", st.machines[hwKey].NetworkDriver)
	}
}

type osDriversLinkTestStore struct {
	*bookStore
	packs []OSDriverPack
}

func (s *osDriversLinkTestStore) ListOSDriverPacks(context.Context) ([]OSDriverPack, error) {
	return s.packs, nil
}
func (s *osDriversLinkTestStore) OSDriverPack(_ context.Context, id int64) (OSDriverPack, error) {
	for _, p := range s.packs {
		if p.ID == id {
			return p, nil
		}
	}
	return OSDriverPack{}, fmt.Errorf("not found")
}
func (s *osDriversLinkTestStore) UpsertScannedOSDriverPack(context.Context, agent.OSDriverPackScan, string, string) (OSDriverPack, error) {
	return OSDriverPack{}, fmt.Errorf("not found")
}
func (s *osDriversLinkTestStore) UpdateOSDriverPackMetadata(context.Context, int64, string, string, bool, []string) (OSDriverPack, error) {
	return OSDriverPack{}, fmt.Errorf("not found")
}
func (s *osDriversLinkTestStore) UpdateOSDriverPackStats(context.Context, int64, agent.OSDriverPackScan) (OSDriverPack, error) {
	return OSDriverPack{}, fmt.Errorf("not found")
}
func (s *osDriversLinkTestStore) SetOSDriverPackEnabled(context.Context, int64, bool) (OSDriverPack, error) {
	return OSDriverPack{}, fmt.Errorf("not found")
}
func (s *osDriversLinkTestStore) SetOSDriverPacksEnabled(context.Context, []int64, bool) (int, error) {
	return 0, nil
}
func (s *osDriversLinkTestStore) SetOSDriverPackDisabledEntries(context.Context, int64, []string) (OSDriverPack, error) {
	return OSDriverPack{}, fmt.Errorf("not found")
}
func (s *osDriversLinkTestStore) DeleteOSDriverPack(context.Context, int64) error { return nil }
func (s *osDriversLinkTestStore) PruneMissingOSDriverPacks(context.Context, []string) (int, error) {
	return 0, nil
}
func (s *osDriversLinkTestStore) KnownMachineModels(context.Context) ([]KnownMachineModel, error) {
	return nil, nil
}

func TestMachinePageOSDriversChipsDialogAndLinks(t *testing.T) {
	mac := "bc:24:11:52:02:88"
	t0 := time.Date(2026, 12, 21, 8, 42, 0, 0, time.UTC)
	packs := []OSDriverPack{
		{ID: 1, Slug: "_common", Title: "Общие драйверы", IsCommon: true},
		{ID: 12, Slug: "lenovo-t14-g4", Title: "Lenovo ThinkPad T14 Gen 4"},
	}
	links := buildOSDriverPackLinkMap(packs)
	if got := lookupOSDriverPackLink(links, `lenovo-t14-g4\chipset`); got.ID != 12 || got.Title != "Lenovo ThinkPad T14 Gen 4" {
		t.Fatalf("lookupOSDriverPackLink backslash = %+v", got)
	}
	if got := lookupOSDriverPackLink(links, "missing-pack/sub"); got.ID != 0 {
		t.Fatalf("lookupOSDriverPackLink missing = %+v", got)
	}

	// 1. Report-backed summary (>3 items + error + missing deleted pack + log)
	pub, err := boot.NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	tokStore := boot.NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(tokStore)
	if err := tokStore.SaveInstallReport(t.Context(), boot.InstallReportRecord{
		MAC:      mac,
		OSKind:   boot.InstallReportOSWindows,
		Hostname: "WIN-T14-04",
		Detail: boot.InstallReportDetail{
			OSDriverRuns: []boot.InstallReportOSDriverRun{
				{Pack: "_common", Status: "ok", ExitCode: 0},
				{Pack: "lenovo-t14-g4/chipset", Status: "ok", ExitCode: 0},
				{Pack: "lenovo-t14-g4/audio", Status: "error", ExitCode: 50},
				{Pack: "legacy-removed", Status: "missing", ExitCode: 2},
			},
			OSDriversLog: "[OMB] Adding drivers: Y:\\os-drivers\\lenovo-t14-g4\\audio\nDISM exit code: 50",
		},
	}); err != nil {
		t.Fatal(err)
	}
	bootClient := testBootClient(t, boot.ControlHandler(pub, nil, nil))
	st := &osDriversLinkTestStore{
		bookStore: &bookStore{
			authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "operator", Enabled: true}},
			machines: map[string]MachineInfo{
				"mac:" + mac: {ID: 44, MachineKey: "mac:" + mac, MAC: mac, FirstSeen: t0, LastSeen: t0},
			},
		},
		packs: packs,
	}
	s := &Server{Store: st, Boot: bootClient}
	body := libraryGet(t, s, "/events/machines/44")
	for _, want := range []string{
		`machine-os-drivers-row`,
		`href="/drivers/os/1"`,
		`href="/drivers/os/12"`,
		`lenovo-t14-g4/audio`,
		`data-machine-os-drivers-open`,
		`Ещё 1 · ошибок: 2`,
		`id="machine-os-drivers-dialog"`,
		`пакет не найден в библиотеке`,
		`data-dialog-drivers-log-pre`,
		`DISM exit code: 50`,
		`class="pack-link" href="/drivers/os/12"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page missing %q", want)
		}
	}
	if strings.Contains(body, `data-dialog-drivers-log-pre`+` hidden`) || strings.Contains(body, `hidden data-dialog-drivers-log-pre`) {
		t.Fatal("dialog omb-drivers.log must be visible when there are errors")
	}

	// JSON endpoint must include os_driver_packs map for dynamic report switching
	repList, err := bootClient.ListInstallReports(t.Context(), "mac:"+mac)
	if err != nil || len(repList) != 1 {
		t.Fatalf("ListInstallReports err=%v len=%d", err, len(repList))
	}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/events/machines/44/install-reports/%d", repList[0].ID), nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("install report json status=%d body=%s", res.Code, res.Body.String())
	}
	var payload machineInstallReportPayload
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal report json: %v", err)
	}
	if payload.OSDriverPacks["lenovo-t14-g4"].ID != 12 {
		t.Fatalf("payload.OSDriverPacks = %+v", payload.OSDriverPacks)
	}

	// 2. Fallback to latest WinPE events (ignoring older attempt outside bootSessionGap)
	events := []boot.Event{
		{At: t0.Add(-2 * time.Hour), Kind: "os_drivers_run", Path: "/boot/os-drivers-report?pack=old-pack&status=ok&code=0"},
		{At: t0.Add(-1 * time.Minute), Kind: "os_drivers", Path: "/boot/os-drivers?packs=_common,lenovo-t14-g4"},
		{At: t0, Kind: "os_drivers_run", Path: "/boot/os-drivers-report?pack=_common&status=ok&code=0"},
		{At: t0.Add(10 * time.Second), Kind: "os_drivers_run", Path: "/boot/os-drivers-report?pack=lenovo-t14-g4&status=error&code=2"},
	}
	winpeSum := buildMachineOSDriversSummary(nil, events, links)
	if winpeSum == nil || winpeSum.Source != "winpe" || winpeSum.Total != 2 || winpeSum.OKCount != 1 || winpeSum.ErrCount != 1 {
		t.Fatalf("winpe fallback summary = %+v", winpeSum)
	}
	if winpeSum.Items[0].Pack != "_common" || winpeSum.Items[1].PackID != 12 || winpeSum.Items[1].ExitCode != 2 {
		t.Fatalf("winpe fallback items = %+v", winpeSum.Items)
	}

	// 3. Fallback to os_drivers matched list when no os_drivers_run arrived
	matchedOnly := buildMachineOSDriversSummary(nil, []boot.Event{
		{At: t0, Kind: "os_drivers", Path: "/boot/os-drivers?packs=_common,lenovo-t14-g4"},
	}, links)
	if matchedOnly == nil || matchedOnly.Total != 2 || matchedOnly.Items[0].Status != "matched" {
		t.Fatalf("matched-only summary = %+v", matchedOnly)
	}

	// 4. English render contains no Russian text for the dialog/row
	enData := samplePageData(langEN)
	enData.MACFilter = mac
	enData.Machine = &machineCard{MachineInfo: MachineInfo{ID: 44, MAC: mac, FirstSeen: t0, LastSeen: t0}, Known: true}
	enData.MachineOSDrivers = winpeSum
	enBody := renderPage("machine", enData)
	for _, want := range []string{`OS drivers`, `from WinPE log`, `Applied OS driver packs`, `Details · 2`, `from WinPE log on`} {
		if !strings.Contains(enBody, want) {
			t.Fatalf("EN machine page missing %q", want)
		}
	}
}

func TestMachineHeaderSandwichMenuCategories(t *testing.T) {
	mac := "52:54:00:aa:bb:cc"
	makeData := func(lang, role string, ignored bool) pageData {
		d := samplePageData(lang)
		d.Info.User.Role = role
		d.MACFilter = mac
		d.Machine = &machineCard{
			MachineInfo: MachineInfo{
				ID:          77,
				MAC:         mac,
				Name:        "DESKTOP-TEST",
				DHCPIgnored: ignored,
			},
			Known: true,
		}
		return d
	}

	// Admin (normal): sandwich trigger + Logs & Management categories + Delete (no edit-dialog item)
	adminBody := renderPage("machine", makeData(langRU, "admin", false))
	for _, want := range []string{
		`popovertarget="machine-header-menu"`,
		`id="machine-header-menu" class="row-menu-popover machine-header-menu" popover role="menu"`,
		`<div class="row-menu-title">Журналы</div>`,
		`<div class="row-menu-title">Управление</div>`,
		`data-entity-history-open`,
		`href="/events?tab=requests&mac=52%3a54%3a00%3aaa%3abb%3acc"`,
		`href="/events?tab=dhcp&mac=52%3a54%3a00%3aaa%3abb%3acc"`,
		`data-machine-dhcp-ignore-open`,
		`data-machine-delete-open`,
	} {
		if !strings.Contains(adminBody, want) {
			t.Fatalf("admin machine header menu missing %q", want)
		}
	}
	if strings.Contains(adminBody, `data-machine-edit-open`) {
		t.Fatalf("admin machine header menu must not contain removed edit dialog trigger")
	}

	// Admin (DHCP ignored): shows Allow in DHCP form inside menu
	ignoredBody := renderPage("machine", makeData(langRU, "admin", true))
	if !strings.Contains(ignoredBody, `class="row-menu-form"`) || !strings.Contains(ignoredBody, `>Разрешить в DHCP</button>`) {
		t.Fatalf("ignored admin machine header menu must render allow-in-DHCP item")
	}

	// Operator without local-boot: Logs + Management (mark shared adapter) + inline edit, no DHCP ignore, no Delete
	opBody := renderPage("machine", makeData(langRU, "operator", false))
	for _, want := range []string{`<div class="row-menu-title">Журналы</div>`, `<div class="row-menu-title">Управление</div>`, `data-machine-mark-adapter-open`, `data-machine-inline-edit`, `data-driver-edit-open`} {
		if !strings.Contains(opBody, want) {
			t.Fatalf("operator machine page missing %q", want)
		}
	}
	for _, forbidden := range []string{`data-machine-edit-open`, `data-machine-dhcp-ignore-open`, `data-machine-delete-open`} {
		if strings.Contains(opBody, forbidden) {
			t.Fatalf("operator machine header menu must not contain %q", forbidden)
		}
	}

	// Observer: only Logs, no Management category, no inline edit, no Delete
	obsBody := renderPage("machine", makeData(langRU, "observer", false))
	if !strings.Contains(obsBody, `<div class="row-menu-title">Журналы</div>`) {
		t.Fatalf("observer machine header menu missing Logs category")
	}
	for _, forbidden := range []string{`<div class="row-menu-title">Управление</div>`, `data-machine-inline-edit`, `data-driver-edit-open`, `data-machine-mark-adapter-open`, `data-machine-edit-open`, `data-machine-dhcp-ignore-open`, `data-machine-delete-open`} {
		if strings.Contains(obsBody, forbidden) {
			t.Fatalf("observer machine page must not contain %q", forbidden)
		}
	}

	// English translations
	enBody := renderPage("machine", makeData(langEN, "admin", false))
	for _, want := range []string{`aria-label="Machine actions"`, `<div class="row-menu-title">Logs</div>`, `<div class="row-menu-title">Management</div>`} {
		if !strings.Contains(enBody, want) {
			t.Fatalf("EN machine header menu missing %q", want)
		}
	}
}
