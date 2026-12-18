package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
)

func TestComputeHardwareHistoryDiffAllCategoriesAndNoiseSuppression(t *testing.T) {
	prev := sampleTestHardware()
	cur := sampleTestHardware()

	// Identical snapshots produce no history diff.
	if diff := ComputeHardwareHistoryDiff(prev, cur, langRU); len(diff) != 0 {
		t.Fatalf("expected empty history diff, got %+v", diff)
	}

	// Cross-OS formatting differences (BIOS date MM/DD/YYYY vs YYYY-MM-DD, NIC vendor label with same MAC) must not trigger false diffs.
	cur.BIOS = &boot.InstallReportBIOS{Version: prev.BIOS.Version, Date: "08/15/2026"}
	if len(cur.NICs) > 0 {
		cur.NICs[0].Description = "Intel Corporation I219-LM"
		cur.NICs[0].MAC = strings.ToUpper(prev.NICs[0].MAC)
	}
	if diff := ComputeHardwareHistoryDiff(prev, cur, langRU); len(diff) != 0 {
		t.Fatalf("expected cross-OS date/vendor formatting to produce no diff, got %+v", diff)
	}

	// Replacing a RAM stick with identical capacity/type/speed/manufacturer but different Serial/PartNumber
	// must be recorded in hardware history, while ComputeHardwareDiff (attention) remains silent.
	cur = sampleTestHardware()
	cur.RAM.Modules[0].PartNumber = "M471A2K43EB1-CWE"
	cur.RAM.Modules[0].Serial = "99887766"
	if attDiff := ComputeHardwareDiff(prev, cur, langRU); len(attDiff) != 0 {
		t.Fatalf("expected attention diff to ignore same-size RAM serial change, got %+v", attDiff)
	}
	ramHist := ComputeHardwareHistoryDiff(prev, cur, langRU)
	if len(ramHist) != 1 || ramHist[0].Field != "ram" || !strings.Contains(ramHist[0].After, "99887766") {
		t.Fatalf("expected RAM serial change in history diff, got %+v", ramHist)
	}

	// All 8 categories changed simultaneously + RU/EN localization.
	curFull := sampleTestHardware()
	curFull.CPU = &boot.InstallReportCPU{Model: "Intel Core Ultra 7 155H", Cores: 16, Threads: 22, Sockets: 1}
	curFull.RAM.TotalBytes = 64 << 30
	curFull.Disks = append(curFull.Disks, boot.InstallReportDisk{Model: "WD Black SN850X", SizeBytes: 2000 * 1000 * 1000 * 1000, BusType: "NVMe", MediaType: "SSD"})
	curFull.GPUs = []boot.InstallReportGPU{{Name: "NVIDIA RTX 4070", VRAMBytes: 8 << 30}}
	curFull.BIOS = &boot.InstallReportBIOS{Version: "N3XET60W (1.35)", Date: "2026-12-01"}
	curFull.Motherboard = &boot.InstallReportMotherboard{Manufacturer: "LENOVO", Product: "21KV001BUS"}
	curFull.NICs = append(curFull.NICs, boot.InstallReportNIC{Description: "Realtek USB GbE", MAC: "00:e0:4c:68:01:02", MediaType: "Ethernet"})
	curFull.Security = &boot.InstallReportSecurity{SecureBoot: "disabled", TPMPresent: true, TPMVersion: "2.0"}

	diffRU := ComputeHardwareHistoryDiff(prev, curFull, langRU)
	diffEN := ComputeHardwareHistoryDiff(prev, curFull, langEN)
	if len(diffRU) != 8 || len(diffEN) != 8 {
		t.Fatalf("expected 8 changed categories, got RU=%d EN=%d", len(diffRU), len(diffEN))
	}
	wantOrder := []string{"cpu", "ram", "disks", "gpus", "bios", "motherboard", "nics", "security"}
	for i, field := range wantOrder {
		if diffRU[i].Field != field || diffEN[i].Field != field {
			t.Fatalf("unexpected field at %d: RU=%q EN=%q want %q", i, diffRU[i].Field, diffEN[i].Field, field)
		}
	}
	if !strings.Contains(diffRU[7].After, "выключен") || !strings.Contains(diffEN[7].After, "disabled") {
		t.Fatalf("unexpected security localization: RU=%+v EN=%+v", diffRU[7], diffEN[7])
	}
}

func TestMachinePageHardwareHistoryTabAndLinksRender(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(-48 * time.Hour)
	t2 := t0.Add(-96 * time.Hour)
	mac := "a4:bb:6d:18:42:9c"
	mk := "uuid:11112222-3333-4444-5555-666677778888"

	prevHW := sampleTestHardware()
	curHW := sampleTestHardware()
	curHW.RAM.TotalBytes = 64 << 30
	curHW.BIOS = &boot.InstallReportBIOS{Version: "1.35", Date: "2026-12-01"}

	base := machinesFixture()
	base.user = User{ID: 1, Username: "admin", Role: "admin", Language: langRU}
	base.machines = map[string]MachineInfo{
		mac: {
			ID:           11,
			MachineKey:   mk,
			MAC:          mac,
			Name:         "ws-design-04",
			FirstSeen:    t2,
			LastSeen:     t0,
			Hardware:     curHW,
			HardwareOS:   boot.InstallReportOSWindows,
			HardwareAt:   &t0,
			HardwarePrev: prevHW,
			HardwarePrevAt: &t1,
			LastReportID: 55,
			LastReportOS: boot.InstallReportOSWindows,
			LastReportAt: &t0,
		},
	}

	secPrev := sampleTestHardware()
	secPrev.Security = &boot.InstallReportSecurity{SecureBoot: "disabled", TPMPresent: true, TPMVersion: "2.0"}
	secCur := sampleTestHardware()
	secCur.Security = &boot.InstallReportSecurity{SecureBoot: "enabled", TPMPresent: true, TPMVersion: "2.0"}

	book := &historyClearBook{
		bookStore: base,
		hardwareChanges: map[int64][]MachineHardwareChange{
			11: {
				{
					ID:           2,
					MachineID:    11,
					ReportID:     55,
					ObservedAt:   t0,
					OSKind:       boot.InstallReportOSWindows,
					PrevHardware: prevHW,
					NewHardware:  curHW,
				},
				{
					ID:           1,
					MachineID:    11,
					ReportID:     12,
					ObservedAt:   t1,
					OSKind:       boot.InstallReportOSUbuntu,
					PrevHardware: secPrev,
					NewHardware:  secCur,
				},
			},
		},
	}

	bootMux := http.NewServeMux()
	bootMux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]boot.Event{
			{ID: 1, Kind: "menu", MachineKey: mk, MAC: mac, Path: "/boot/menu.ipxe", At: t0},
		})
	})
	bootMux.HandleFunc("GET /install-reports/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(boot.InstallReportRecord{
			ID: 55, MachineKey: mk, MAC: mac, OSKind: boot.InstallReportOSWindows, CreatedAt: t0,
			Detail: boot.InstallReportDetail{Hardware: curHW},
		})
	})
	bootMux.HandleFunc("GET /install-reports/list", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]boot.InstallReportSummary{
			{ID: 55, MAC: mac, OSKind: boot.InstallReportOSWindows, CreatedAt: t0},
			{ID: 40, MAC: mac, OSKind: boot.InstallReportOSWindows, CreatedAt: t2},
		})
	})

	srv := &Server{Store: book, Boot: testBootClient(t, bootMux)}
	req := httptest.NewRequest(http.MethodGet, "/events/machines/11?tab=hardware", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events/machines/11?tab=hardware status=%d body=%s", res.Code, res.Body.String())
	}
	body := res.Body.String()
	for _, want := range []string{
		`data-machine-tab="hardware"`,
		`data-machine-panel="hardware"`,
		`data-open-hw-history`,
		"Изменений: 2",
		`data-hw-cat="all"`,
		`data-hw-cat="ram"`,
		`data-hw-cat="bios"`,
		`data-hw-cat="security"`,
		`data-open-report-id="55"`,
		"Отчёт удалён по лимиту",
		"Исходная конфигурация зафиксирована",
		`name="clear_hardware"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine page missing %q", want)
		}
	}

	// Verify English rendering contains zero Cyrillic.
	base.user.Language = langEN
	reqEN := httptest.NewRequest(http.MethodGet, "/events/machines/11?tab=hardware", nil)
	reqEN.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resEN := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resEN, reqEN)
	if resEN.Code != http.StatusOK {
		t.Fatalf("EN GET status=%d", resEN.Code)
	}
	if !strings.Contains(resEN.Body.String(), "Hardware changes") || !strings.Contains(resEN.Body.String(), "Report pruned by limit") {
		t.Fatalf("expected English hardware history strings")
	}
	if match := cyrillic.FindString(resEN.Body.String()); match != "" {
		t.Fatalf("unexpected Russian text %q in English machine page", match)
	}
}

func TestStoreMachineHardwareHistorySyncMigrationAndClear(t *testing.T) {
	store := installationTestStore(t)
	ctx := context.Background()

	// Verify migration 0039 exists and is idempotent on top of control.sql.
	migSQL, err := os.ReadFile("../../deploy/sql/migrations/omb_control/0039_machine_hardware_history.sql")
	if err != nil {
		t.Fatalf("read migration 0039: %v", err)
	}
	if _, err := store.Pool.Exec(ctx, string(migSQL)); err != nil {
		t.Fatalf("apply migration 0039: %v", err)
	}

	t0 := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	mac := "52:54:00:cc:dd:ee"
	mk := "uuid:aa11bb22-cc33-dd44-ee55-ff6677889900"

	hw1 := sampleTestHardware()
	hw2 := sampleTestHardware()
	hw2.BIOS = &boot.InstallReportBIOS{Version: "1.40", Date: "2026-12-10"}
	hw2.RAM.Modules[0].Serial = "NEW-SN-001"

	// Report 1: initial hardware snapshot (no history row yet).
	if err := store.SyncMachineReports(ctx, []boot.InstallReportMachineSummary{{
		MachineKey: mk,
		MAC:        mac,
		ReportID:   101,
		OSKind:     boot.InstallReportOSWindows,
		CreatedAt:  t0,
		Hardware:   hw1,
	}}); err != nil {
		t.Fatalf("SyncMachineReports #1: %v", err)
	}

	var machineID int64
	if err := store.Pool.QueryRow(ctx, `SELECT id FROM machines WHERE machine_key=$1`, mk).Scan(&machineID); err != nil {
		t.Fatalf("select machine id: %v", err)
	}

	list, err := store.ListMachineHardwareChanges(ctx, machineID, 50)
	if err != nil || len(list) != 0 {
		t.Fatalf("expected 0 changes after first report, got len=%d err=%v", len(list), err)
	}

	// Report 2: BIOS update + RAM serial swap -> recorded in machine_hardware_changes.
	if err := store.SyncMachineReports(ctx, []boot.InstallReportMachineSummary{{
		MachineKey: mk,
		MAC:        mac,
		ReportID:   102,
		OSKind:     boot.InstallReportOSWindows,
		CreatedAt:  t0.Add(time.Hour),
		Hardware:   hw2,
	}}); err != nil {
		t.Fatalf("SyncMachineReports #2: %v", err)
	}

	list, err = store.ListMachineHardwareChanges(ctx, machineID, 50)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 change after report #2, got len=%d err=%v", len(list), err)
	}
	if list[0].ReportID != 102 || len(list[0].Diff) != 2 {
		t.Fatalf("unexpected change entry: %+v", list[0])
	}

	// Standard clear (boots + reports, clearHardware=false) must preserve machine_hardware_changes.
	if _, err := store.ClearMachineHistory(ctx, machineID, true, true, false); err != nil {
		t.Fatalf("ClearMachineHistory(false): %v", err)
	}
	list, err = store.ListMachineHardwareChanges(ctx, machineID, 50)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected hardware history preserved on standard clear, got len=%d err=%v", len(list), err)
	}

	// Backfill idempotency check: re-running migration 0039 must not duplicate report 102.
	if _, err := store.Pool.Exec(ctx, string(migSQL)); err != nil {
		t.Fatalf("re-run migration 0039: %v", err)
	}
	list, err = store.ListMachineHardwareChanges(ctx, machineID, 50)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 change after idempotent migration, got len=%d err=%v", len(list), err)
	}

	// Explicit clearHardware=true removes machine_hardware_changes.
	if _, err := store.ClearMachineHistory(ctx, machineID, false, false, true); err != nil {
		t.Fatalf("ClearMachineHistory(true): %v", err)
	}
	list, err = store.ListMachineHardwareChanges(ctx, machineID, 50)
	if err != nil || len(list) != 0 {
		t.Fatalf("expected 0 changes after clearHardware=true, got len=%d err=%v", len(list), err)
	}
}
