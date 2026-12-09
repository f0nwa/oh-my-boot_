package control

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
)

func TestComputeHardwareDiffAndEvaluateAttention(t *testing.T) {
	prev := sampleTestHardware()
	cur := sampleTestHardware()

	// Identical hardware produces no diff.
	if diff := ComputeHardwareDiff(prev, cur, langRU); len(diff) != 0 {
		t.Fatalf("expected empty diff for identical hardware, got %+v", diff)
	}

	// BIOS version update must NOT trigger hardware diff.
	cur.BIOS = &boot.InstallReportBIOS{Version: "N3XET56W (1.31)", Date: "2026-11-01"}
	if diff := ComputeHardwareDiff(prev, cur, langRU); len(diff) != 0 {
		t.Fatalf("expected BIOS update to produce no hardware diff, got %+v", diff)
	}

	// Upgrade RAM from 32 GB to 64 GB and swap GPU.
	cur.RAM.TotalBytes = 64 << 30
	cur.RAM.Modules = []boot.InstallReportRAMModule{
		{Slot: "DIMM A1", CapacityBytes: 32 << 30, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung"},
		{Slot: "DIMM B1", CapacityBytes: 32 << 30, Type: "DDR5", SpeedMHz: 4800, Manufacturer: "Samsung"},
	}
	cur.GPUs = []boot.InstallReportGPU{
		{Name: "NVIDIA RTX 4060", VRAMBytes: 8 << 30},
	}

	diffRU := ComputeHardwareDiff(prev, cur, langRU)
	if len(diffRU) != 2 || diffRU[0].Field != "ram" || diffRU[1].Field != "gpus" {
		t.Fatalf("unexpected diffRU: %+v", diffRU)
	}
	if !strings.Contains(diffRU[0].Before, "32 ГБ") || !strings.Contains(diffRU[0].After, "64 ГБ") {
		t.Fatalf("unexpected RAM diff: %+v", diffRU[0])
	}

	t0 := time.Date(2026, 12, 8, 22, 15, 0, 0, time.UTC)
	m := MachineInfo{
		ID:                        7,
		MachineKey:                "mac:bc:24:11:0a:91:c4",
		MAC:                       "bc:24:11:0a:91:c4",
		Hardware:                  cur,
		HardwarePrev:              prev,
		HardwarePrevAt:            &t0,
		HardwareDiff:              diffRU,
		LastReportID:              15,
		LastReportOS:              "windows",
		LastReportAt:              &t0,
		LastReportProblemCount:    2,
		LastReportProblemPreview:  "PCI Device (Error)",
		LastReportSetupErrCount:   1,
		LastReportSetupErrPreview: "2026-12-08 Error IBS failed",
	}

	p := DefaultMachineAttentionPolicy()
	st := EvaluateMachineAttention(m, p, langRU)
	if !st.Active || !st.HasHardwareChange || !st.HasProblems || !st.HasSetupErr || st.Severity != "error" {
		t.Fatalf("unexpected full attention state: %+v", st)
	}
	if st.Summary != "Внимание: железо, 2 PnP, setuperr" {
		t.Fatalf("unexpected summary: %q", st.Summary)
	}

	// Disabling problems and setup_err leaves only hardware -> warn severity.
	pHWOnly := MachineAttentionPolicy{Enabled: true, CheckHardware: true}
	stHW := EvaluateMachineAttention(m, pHWOnly, langEN)
	if !stHW.Active || stHW.Severity != "warn" || stHW.Summary != "Warning: hardware" {
		t.Fatalf("unexpected hw-only state: %+v", stHW)
	}

	// Disabling globally clears attention without losing data.
	pOff := MachineAttentionPolicy{Enabled: false, CheckHardware: true, CheckProblems: true, CheckSetupErr: true}
	if EvaluateMachineAttention(m, pOff, langRU).Active {
		t.Fatal("expected attention to be inactive when policy.Enabled=false")
	}

	// Acknowledging report 15 clears attention; report 16 re-triggers it.
	m.AttentionAckReportID = 15
	if stAck := EvaluateMachineAttention(m, p, langRU); stAck.Active || !stAck.Acknowledged {
		t.Fatalf("expected acknowledged state, got %+v", stAck)
	}
	m.LastReportID = 16
	if !EvaluateMachineAttention(m, p, langRU).Active {
		t.Fatal("expected newer report 16 to re-trigger attention")
	}

	// Extended attention triggers: disk health (error), battery wear (<80%, warn), Secure Boot disabled (warn).
	hwExt := sampleTestHardware()
	hwExt.Disks[0].HealthStatus = "Warning"
	hwExt.Battery.HealthPct = 48
	hwExt.Security.SecureBoot = "disabled"
	mExt := MachineInfo{
		MAC:          "bc:24:11:0a:91:c5",
		Hardware:     hwExt,
		LastReportID: 20,
		LastReportOS: "windows",
		LastReportAt: &t0,
	}
	stExt := EvaluateMachineAttention(mExt, DefaultMachineAttentionPolicy(), langRU)
	if !stExt.Active || !stExt.HasDiskHealth || !stExt.HasBatteryWear || !stExt.HasSecureBootOff || stExt.Severity != "error" {
		t.Fatalf("unexpected extended attention state: %+v", stExt)
	}
	if len(stExt.DiskHealthIssues) != 1 || stExt.BatteryHealthPct != 48 {
		t.Fatalf("unexpected disk/battery details: %+v", stExt)
	}
	// Turning off disk check leaves battery + Secure Boot -> warn.
	pNoDisk := DefaultMachineAttentionPolicy()
	pNoDisk.CheckDiskHealth = false
	stWarn := EvaluateMachineAttention(mExt, pNoDisk, langEN)
	if !stWarn.Active || stWarn.HasDiskHealth || !stWarn.HasBatteryWear || !stWarn.HasSecureBootOff || stWarn.Severity != "warn" {
		t.Fatalf("unexpected warn-only extended state: %+v", stWarn)
	}

	// Custom battery threshold: 48% does not trigger at 40% threshold, 75% triggers at 80% threshold.
	if got := NormalizeBatteryWearThreshold(0); got != 80 {
		t.Fatalf("NormalizeBatteryWearThreshold(0) = %d, want 80", got)
	}
	if got := NormalizeBatteryWearThreshold(5); got != MinBatteryWearThresholdPct {
		t.Fatalf("NormalizeBatteryWearThreshold(5) = %d, want %d", got, MinBatteryWearThresholdPct)
	}
	if got := NormalizeBatteryWearThreshold(99); got != MaxBatteryWearThresholdPct {
		t.Fatalf("NormalizeBatteryWearThreshold(99) = %d, want %d", got, MaxBatteryWearThresholdPct)
	}
	pLow := DefaultMachineAttentionPolicy()
	pLow.BatteryWearThresholdPct = 40
	stLow := EvaluateMachineAttention(mExt, pLow, langRU)
	if stLow.HasBatteryWear {
		t.Fatalf("48%% battery must not trigger at 40%% threshold: %+v", stLow)
	}
	hw75 := sampleTestHardware()
	hw75.Battery.HealthPct = 75
	m75 := MachineInfo{MAC: "bc:24:11:0a:91:c6", Hardware: hw75, LastReportID: 21, LastReportAt: &t0}
	pHigh := DefaultMachineAttentionPolicy()
	pHigh.BatteryWearThresholdPct = 80
	stHigh := EvaluateMachineAttention(m75, pHigh, langRU)
	if !stHigh.Active || !stHigh.HasBatteryWear || stHigh.BatteryHealthPct != 75 || stHigh.Severity != "warn" {
		t.Fatalf("75%% battery must trigger at 80%% threshold: %+v", stHigh)
	}
	// buildHardwareView reflects custom battery threshold (80% -> ok >=80, warn 60..79, bad <60).
	if v := buildHardwareView(hw75, langRU, 80); v == nil || v.BatteryState != "warn" {
		t.Fatalf("75%% at 80%% threshold must be warn, got %+v", v)
	}
	hw55 := sampleTestHardware()
	hw55.Battery.HealthPct = 55
	if v := buildHardwareView(hw55, langRU, 80); v == nil || v.BatteryState != "bad" {
		t.Fatalf("55%% at 80%% threshold must be bad, got %+v", v)
	}
	hw80 := sampleTestHardware()
	hw80.Battery.HealthPct = 80
	if v := buildHardwareView(hw80, langRU, 80); v == nil || v.BatteryState != "ok" {
		t.Fatalf("80%% at 80%% threshold must be ok, got %+v", v)
	}
}

func TestNavBadgeAndMachineCardAttentionRender(t *testing.T) {
	// 1. Top nav badge for /machines.
	ru := formatNavBadges(navBadgeSnapshot{machinesAttention: 3}, langRU)
	if b := ru["/machines"]; b.Level != "accent" || b.Count != 3 || !strings.Contains(b.Hint, "3") {
		t.Fatalf("unexpected /machines nav badge RU: %+v", b)
	}
	en := formatNavBadges(navBadgeSnapshot{machinesAttention: 2}, langEN)
	if b := en["/machines"]; b.Level != "accent" || b.Count != 2 || !strings.Contains(b.Hint, "Machines needing attention: 2") {
		t.Fatalf("unexpected /machines nav badge EN: %+v", b)
	}

	// 2. Machine card renders attention banner with diff + PnP + setuperr preview + Ack button.
	t0 := time.Date(2026, 12, 8, 22, 15, 0, 0, time.UTC)
	prev := sampleTestHardware()
	cur := sampleTestHardware()
	cur.RAM.TotalBytes = 64 << 30
	m := MachineInfo{
		ID:                        7,
		MachineKey:                "mac:bc:24:11:0a:91:c4",
		MAC:                       "bc:24:11:0a:91:c4",
		FirstSeen:                 t0,
		LastSeen:                  t0,
		Hardware:                  cur,
		HardwarePrev:              prev,
		HardwarePrevAt:            &t0,
		LastReportID:              9,
		LastReportOS:              "windows",
		LastReportAt:              &t0,
		LastReportProblemCount:    1,
		LastReportProblemPreview:  "Unknown Device (Unknown)",
		LastReportSetupErrCount:   2,
		LastReportSetupErrPreview: "2026-12-08 Error IBS Failed",
	}
	card := &machineCard{
		MachineInfo: m,
		Known:       true,
		Attention:   EvaluateMachineAttention(m, DefaultMachineAttentionPolicy(), langRU),
	}
	rec := httptest.NewRecorder()
	render(rec, "machine", pageData{
		Info:      requestContext{User: User{Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok"},
		MACFilter: m.MAC,
		Machine:   card,
	})
	body := rec.Body.String()
	for _, want := range []string{
		`class="attn-banner"`,
		`/events/machines/7/attention/ack`,
		"Подтвердить",
		"Изменение оборудования",
		"Проблемные устройства PnP",
		"Unknown Device (Unknown)",
		"Ошибки установки (setuperr.log)",
		"2026-12-08 Error IBS Failed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machine card missing %q", want)
		}
	}

	// 3. Machine list row uses dedicated narrow status dot column (no text or chips).
	list := buildMachineListFull([]MachineInfo{m}, "", "last", nil, "", "", false, DefaultMachineAttentionPolicy(), langRU, nil, boot.AfterInstallPolicy{}, false, 0, 50)
	if list.AttentionCount != 1 || len(list.Rows) != 1 || !list.Rows[0].Attention.Active {
		t.Fatalf("unexpected machine list attention state: count=%d rows=%+v", list.AttentionCount, list.Rows)
	}
	recList := httptest.NewRecorder()
	render(recList, "machines", pageData{
		Info:        requestContext{User: User{Username: "admin", Role: "admin", Language: langRU}},
		MachineList: &list,
	})
	listBody := recList.Body.String()
	if !strings.Contains(listBody, `class="col-status"`) || !strings.Contains(listBody, `machine-attn-dot`) || !strings.Contains(listBody, "Требует внимания") {
		t.Fatalf("machines page missing status dot column or filter")
	}
}
