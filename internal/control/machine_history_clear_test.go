package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

type historyClearBook struct {
	*bookStore
	hardwareChanges map[int64][]MachineHardwareChange
	clearedCalls    []struct {
		id            int64
		clearBoots    bool
		clearReports  bool
		clearHardware bool
	}
}

func (b *historyClearBook) ListMachineHardwareChanges(_ context.Context, machineID int64, limit int) ([]MachineHardwareChange, error) {
	items := b.hardwareChanges[machineID]
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return append([]MachineHardwareChange(nil), items...), nil
}

func (b *historyClearBook) ClearMachineHistory(_ context.Context, id int64, clearBoots, clearReports, clearHardware bool) (time.Time, error) {
	b.clearedCalls = append(b.clearedCalls, struct {
		id            int64
		clearBoots    bool
		clearReports  bool
		clearHardware bool
	}{id: id, clearBoots: clearBoots, clearReports: clearReports, clearHardware: clearHardware})
	now := time.Now().UTC()
	if clearHardware && b.hardwareChanges != nil {
		delete(b.hardwareChanges, id)
	}
	for mac, m := range b.machines {
		if m.ID == id {
			if clearBoots {
				m.HistoryClearedAt = &now
			}
			if clearReports {
				m.HardwarePrev = nil
				m.HardwarePrevAt = nil
				m.HardwareDiff = nil
			}
			b.machines[mac] = m
		}
	}
	return now, nil
}

func TestMachineHistoryClearPermissionsConfirmAndAudit(t *testing.T) {
	mk := "uuid:4c4c4544-0058-3410-8047-b3c04f523233"
	mac := "52:54:00:aa:bb:cc"
	base := machinesFixture()
	base.user = User{ID: 1, Username: "admin", Role: "admin"}
	base.machines = map[string]MachineInfo{
		mac: {
			ID:         42,
			MachineKey: mk,
			MAC:        mac,
			Name:       "ws-test-42",
		},
	}
	book := &historyClearBook{bookStore: base}

	var pruneCalls, clearEventCalls int
	bootMux := http.NewServeMux()
	bootMux.HandleFunc("POST /install-reports/prune", func(w http.ResponseWriter, r *http.Request) {
		pruneCalls++
		var req struct {
			MachineKey string `json:"machine_key"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.MachineKey != mk {
			http.Error(w, "wrong key", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]int64{"deleted": 3, "kept_id": 99})
	})
	bootMux.HandleFunc("POST /events/clear-machine", func(w http.ResponseWriter, r *http.Request) {
		clearEventCalls++
		var req struct {
			MachineKey string `json:"machine_key"`
			LegacyMAC  string `json:"legacy_mac"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.MachineKey != mk || req.LegacyMAC != mac {
			http.Error(w, "wrong req", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]int64{"deleted": 17})
	})

	bootClient := testBootClient(t, bootMux)

	// 1. Operator and observer are forbidden.
	for _, role := range []string{"operator", "observer"} {
		base.user = User{ID: 2, Username: role, Role: role}
		srv := &Server{Store: book, Boot: bootClient}
		res := menuPost(t, srv, "/events/machines/42/history/clear", url.Values{
			"clear_reports":  {"1"},
			"admin_password": {testAdminConfirmPassword},
		})
		if res.Code != http.StatusForbidden {
			t.Fatalf("role %s expected 403, got %d", role, res.Code)
		}
	}

	base.user = User{ID: 1, Username: "admin", Role: "admin"}
	adminSrv := &Server{Store: book, Boot: bootClient}

	// 2. Empty selection -> 400 + audit error.
	resEmpty := menuPost(t, adminSrv, "/events/machines/42/history/clear", url.Values{
		"admin_password": {testAdminConfirmPassword},
	})
	if resEmpty.Code != http.StatusBadRequest {
		t.Fatalf("empty selection expected 400, got %d", resEmpty.Code)
	}

	// 3. Wrong password -> 403 + audit error, boot not called.
	resWrong := menuPost(t, adminSrv, "/events/machines/42/history/clear", url.Values{
		"clear_reports":  {"1"},
		"admin_password": {"wrong-pass"},
	})
	if resWrong.Code != http.StatusForbidden {
		t.Fatalf("wrong password expected 403, got %d", resWrong.Code)
	}
	if pruneCalls != 0 || clearEventCalls != 0 {
		t.Fatalf("boot should not be called on auth failure")
	}

	// 4. Reports only -> calls prune, redirects to ?tab=reports, writes audit.
	resRep := menuPost(t, adminSrv, "/events/machines/42/history/clear", url.Values{
		"clear_reports":  {"1"},
		"admin_password": {testAdminConfirmPassword},
	})
	if resRep.Code != http.StatusSeeOther {
		t.Fatalf("clear reports expected 303, got %d body=%s", resRep.Code, resRep.Body.String())
	}
	if loc := resRep.Header().Get("Location"); !strings.Contains(loc, "/events/machines/42?") || !strings.Contains(loc, "tab=reports") {
		t.Fatalf("unexpected redirect location: %q", loc)
	}
	if pruneCalls != 1 || clearEventCalls != 0 {
		t.Fatalf("unexpected boot calls: prune=%d events=%d", pruneCalls, clearEventCalls)
	}
	lastAudit := book.audits[len(book.audits)-1]
	if !strings.HasPrefix(lastAudit, "machine.history.clear ok ") || !strings.Contains(lastAudit, "#42 ws-test-42") || !strings.Contains(lastAudit, "удалено 3, оставлен #99") {
		t.Fatalf("unexpected audit entry: %q", lastAudit)
	}

	// 5. Both boots + reports -> calls both endpoints and records both in audit.
	resBoth := menuPost(t, adminSrv, "/events/machines/42/history/clear", url.Values{
		"clear_boots":    {"1"},
		"clear_reports":  {"1"},
		"admin_password": {testAdminConfirmPassword},
	})
	if resBoth.Code != http.StatusSeeOther {
		t.Fatalf("clear both expected 303, got %d body=%s", resBoth.Code, resBoth.Body.String())
	}
	if pruneCalls != 2 || clearEventCalls != 1 || len(book.clearedCalls) != 2 {
		t.Fatalf("unexpected calls: prune=%d events=%d store=%+v", pruneCalls, clearEventCalls, book.clearedCalls)
	}
	lastAudit = book.audits[len(book.audits)-1]
	if !strings.Contains(lastAudit, "запуски: удалено 17 соб. Boot") || !strings.Contains(lastAudit, "отчёты: удалено 3, оставлен #99") {
		t.Fatalf("unexpected combined audit entry: %q", lastAudit)
	}

	// 6. Hardware history only -> works even without Boot calls, redirects to ?tab=hardware.
	resHW := menuPost(t, adminSrv, "/events/machines/42/history/clear", url.Values{
		"clear_hardware": {"1"},
		"admin_password": {testAdminConfirmPassword},
	})
	if resHW.Code != http.StatusSeeOther {
		t.Fatalf("clear hardware expected 303, got %d body=%s", resHW.Code, resHW.Body.String())
	}
	if loc := resHW.Header().Get("Location"); !strings.Contains(loc, "/events/machines/42?") || !strings.Contains(loc, "tab=hardware") {
		t.Fatalf("unexpected hardware redirect location: %q", loc)
	}
	if pruneCalls != 2 || clearEventCalls != 1 || len(book.clearedCalls) != 3 || !book.clearedCalls[2].clearHardware {
		t.Fatalf("unexpected calls after hardware clear: prune=%d events=%d store=%+v", pruneCalls, clearEventCalls, book.clearedCalls)
	}
	lastAudit = book.audits[len(book.audits)-1]
	if !strings.Contains(lastAudit, "история оборудования очищена") {
		t.Fatalf("unexpected hardware clear audit entry: %q", lastAudit)
	}
}

func TestMachineHistoryClearFiltersAfterTimestamp(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	before := t0.Add(-5 * time.Minute)
	after := t0.Add(5 * time.Minute)

	ev := filterBootEventsAfter([]boot.Event{{ID: 1, At: before}, {ID: 2, At: after}}, t0)
	if len(ev) != 1 || ev[0].ID != 2 {
		t.Fatalf("filterBootEventsAfter=%+v", ev)
	}
	dhcp := filterDHCPEventsAfter([]agent.DHCPEvent{{At: before}, {At: after}}, t0)
	if len(dhcp) != 1 || !dhcp[0].At.Equal(after) {
		t.Fatalf("filterDHCPEventsAfter=%+v", dhcp)
	}
	endedBefore := before
	endedAfter := after
	smb := filterSMBSessionsAfter(agent.SMBSessions{
		Sessions: []agent.SMBSession{
			{ID: "old-ended", Ended: &endedBefore},
			{ID: "active", Ended: nil},
			{ID: "new-ended", Ended: &endedAfter},
		},
	}, t0)
	if len(smb.Sessions) != 2 || smb.Sessions[0].ID != "active" || smb.Sessions[1].ID != "new-ended" {
		t.Fatalf("filterSMBSessionsAfter=%+v", smb.Sessions)
	}
}

func TestMachinePageHistoryClearVisibilityByRoleAndCount(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	baseData := func(role string, sessions int, reports int) pageData {
		d := samplePageData(langRU)
		d.Info.User.Role = role
		d.Info.Path = "/events/machines/7"
		d.MACFilter = "52:54:00:11:22:33"
		d.Machine = &machineCard{MachineInfo: MachineInfo{ID: 7, MachineKey: "mac:" + d.MACFilter, MAC: d.MACFilter}, Known: true}
		for i := 0; i < sessions; i++ {
			d.Sessions = append(d.Sessions, bootSession{Start: t0, End: t0, Outcome: "files"})
		}
		if reports > 0 {
			d.MachineInstallReport = &boot.InstallReportRecord{ID: int64(reports), MAC: d.MACFilter, OSKind: boot.InstallReportOSWindows, CreatedAt: t0}
			for i := reports; i >= 1; i-- {
				d.MachineInstallReports = append(d.MachineInstallReports, boot.InstallReportSummary{ID: int64(i), MAC: d.MACFilter, OSKind: boot.InstallReportOSWindows, CreatedAt: t0})
			}
			if reports > 1 {
				d.PrevInstallReportsCount = reports - 1
			}
		}
		return d
	}

	// Admin with sessions + 3 reports sees button & dialog including unchecked clear_hardware.
	adminHTML := renderPage("machine", baseData("admin", 2, 3))
	for _, want := range []string{`data-machine-history-clear-open`, `id="machine-history-clear-dialog"`, `action="/events/machines/7/history/clear"`, `name="clear_boots"`, `name="clear_reports"`, `name="clear_hardware"`} {
		if !strings.Contains(adminHTML, want) {
			t.Fatalf("admin HTML missing %q", want)
		}
	}
	if strings.Contains(adminHTML, `name="clear_hardware" value="1" data-admin-confirm-any data-clear-hardware checked`) {
		t.Fatalf("clear_hardware checkbox must not be pre-checked")
	}

	// Operator & observer do not see button or dialog.
	for _, role := range []string{"operator", "observer"} {
		html := renderPage("machine", baseData(role, 2, 3))
		if strings.Contains(html, "data-machine-history-clear-open") || strings.Contains(html, "machine-history-clear-dialog") {
			t.Fatalf("role %s must not see history clear controls", role)
		}
	}

	// Admin with 0 sessions and only 1 report: nothing to clear -> button hidden.
	singleHTML := renderPage("machine", baseData("admin", 0, 1))
	if strings.Contains(singleHTML, "data-machine-history-clear-open") || strings.Contains(singleHTML, "machine-history-clear-dialog") {
		t.Fatalf("history clear controls should be hidden when 0 sessions and 1 report")
	}
}
