package control

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
	"omb/internal/network"
)

func TestInstallCompleteStageTrailAndMachineSession(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 1, 30, 0, 0, time.UTC)
	mac := "bc:24:11:0c:5a:d0"
	httpEvents := []boot.Event{
		{At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.105:1", MAC: mac, Status: 200},
		{At: t0.Add(5 * time.Second), Kind: "choice", Path: "/boot/choice?id=11", RemoteAddr: "10.30.0.105:2", MAC: mac, Status: 200},
		{At: t0.Add(10 * time.Second), Kind: "asset", Path: "/assets/windows-profiles/2/boot.wim", RemoteAddr: "10.30.0.105:3", MAC: mac, Status: 200},
	}
	dhcp := []agent.DHCPEvent{
		{At: t0.Add(-5 * time.Second), Kind: "DHCPACK", MAC: mac, IP: "10.30.0.105"},
		{At: t0.Add(-3 * time.Second), Kind: "tftp-sent", IP: "10.30.0.105", Detail: "ipxeboot/x86_64-sb/snponly-shim.efi"},
		{At: t0.Add(-2 * time.Second), Kind: "tftp-sent", IP: "10.30.0.105", Detail: "ipxeboot/x86_64-sb/snponly.efi"},
	}
	install := installLog{
		Known: true,
		Since: t0.Add(-time.Minute),
		Events: []installEvent{
			{At: t0.Add(5 * time.Minute), Started: t0.Add(30 * time.Second), MAC: mac, IP: "10.30.0.105", State: installCopied, Read: 4800 * 1024 * 1024},
		},
	}
	names := map[string]string{"install_11": "Win11 Pro 24H2"}

	// Before first-boot report: copied -> step 7 is "wait".
	rowsBefore := machineRowsWith(httpEvents, dhcp, install, names, t0.Add(6*time.Minute))
	if len(rowsBefore) != 1 || rowsBefore[0].Stage != "copied" {
		t.Fatalf("before report rows = %+v", rowsBefore)
	}
	trailBefore := machineTrail(rowsBefore[0], false)
	if len(trailBefore) != 7 || trailBefore[6].State != "wait" {
		t.Fatalf("before report step 7 = %+v, want wait", trailBefore[6])
	}

	// After first-boot report: install_complete -> step 7 is "done" with "✓ ОС запущена".
	httpEvents = append(httpEvents, boot.Event{
		At:         t0.Add(12 * time.Minute),
		Kind:       "install_complete",
		Path:       "/boot/install-report?installation=11&os=windows&host=NB-CORP-042",
		RemoteAddr: "10.30.0.105:4444",
		MAC:        mac,
		Status:     200,
	})
	rowsAfter := machineRowsWith(httpEvents, dhcp, install, names, t0.Add(13*time.Minute))
	if len(rowsAfter) != 1 || rowsAfter[0].Stage != "install_complete" || machineStageLabel(rowsAfter[0].Stage) != "ОС установлена" {
		t.Fatalf("after report rows = %+v", rowsAfter)
	}
	trailAfter := machineTrail(rowsAfter[0], false)
	if trailAfter[6].State != "done" || trailAfter[6].Sub != "✓ ОС запущена" {
		t.Fatalf("after report step 7 = %+v", trailAfter[6])
	}

	sessions := machineSessionsWith(mac, httpEvents, dhcp, install, names, t0.Add(13*time.Minute))
	if len(sessions) != 1 || sessions[0].Outcome != "install_complete" || sessions[0].OutcomeLabel() != "ОС установлена" {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}
	foundStep := false
	for _, st := range sessions[0].Steps {
		if st.Text == "Первый запуск ОС подтверждён" && st.Raw == "Windows · NB-CORP-042" {
			foundStep = true
			break
		}
	}
	if !foundStep {
		t.Fatalf("missing confirmed first-boot step in %+v", sessions[0].Steps)
	}
}

func TestNetworkFormAfterInstallReportToggle(t *testing.T) {
	// Default config has automatic install report enabled.
	var def network.Config
	if !def.EffectiveAfterInstallReportEnabled() {
		t.Fatal("expected EffectiveAfterInstallReportEnabled() == true by default")
	}

	// Unchecked checkbox with presence marker disables it.
	form := url.Values{
		"mode":                         {"full"},
		"interface":                    {"ens19"},
		"server_ip":                    {"10.30.0.10"},
		"subnet":                       {"10.30.0.0/24"},
		"after_install_report_present": {"1"},
	}
	req := httptest.NewRequest(http.MethodPost, "/network/preview", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cfg := networkForm(req)
	if !cfg.AfterInstallReportDisabled || cfg.EffectiveAfterInstallReportEnabled() {
		t.Fatalf("expected report disabled when unchecked, got %+v", cfg)
	}
	pol := buildAfterInstallPolicy(cfg, nil, nil)
	if !pol.ReportDisabled {
		t.Fatalf("expected boot policy ReportDisabled=true, got %+v", pol)
	}
}

func TestInstallCompleteAttachesToInstallSessionAcrossLocalBootPasses(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 8, 12, 0, 0, time.UTC)
	mac := "bc:24:11:52:02:37"
	httpEvents := []boot.Event{
		{At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.117:1", MAC: mac, Status: 200},
		{At: t0.Add(5 * time.Second), Kind: "choice", Path: "/boot/choice?id=4", RemoteAddr: "10.30.0.117:2", MAC: mac, Status: 200},
		{At: t0.Add(15 * time.Second), Kind: "asset", Path: "/assets/windows-profiles/2/boot.wim", RemoteAddr: "10.30.0.117:3", MAC: mac, Status: 200},
		// Intermediate reboot after WinPE copy hits local_boot gate.
		{At: t0.Add(10 * time.Minute), Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.117:4", MAC: mac, Status: 200},
		{At: t0.Add(10*time.Minute + time.Second), Kind: "local_boot", Path: "/boot/gate?mode=pause&mac=" + mac, RemoteAddr: "10.30.0.117:5", MAC: mac, Status: 200},
		// Second reboot after specialize hits local_boot gate again.
		{At: t0.Add(15 * time.Minute), Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.117:6", MAC: mac, Status: 200},
		{At: t0.Add(15*time.Minute + time.Second), Kind: "local_boot", Path: "/boot/gate?mode=pause&mac=" + mac, RemoteAddr: "10.30.0.117:7", MAC: mac, Status: 200},
		// First-boot OS report arrives once Windows networking comes up.
		{At: t0.Add(16 * time.Minute), Kind: "install_complete", Path: "/boot/install-report?installation=4&os=windows&host=DESKTOP-8LNKI0A", RemoteAddr: "10.30.0.117:8", MAC: mac, Status: 200},
	}
	install := installLog{
		Known: true,
		Since: t0.Add(-time.Minute),
		Events: []installEvent{
			{At: t0.Add(9 * time.Minute), Started: t0.Add(time.Minute), MAC: mac, IP: "10.30.0.117", State: installCopied, Read: 8 << 30},
		},
	}
	names := map[string]string{"install_4": "Windows 11 RU test"}

	rows := machineRowsWith(httpEvents, nil, install, names, t0.Add(17*time.Minute))
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Stage != "install_complete" || rows[0].Choice != "Windows 11 RU test" {
		t.Fatalf("expected install_complete with preserved choice, got stage=%q choice=%q", rows[0].Stage, rows[0].Choice)
	}

	sessions := machineSessionsWith(mac, httpEvents, nil, install, names, t0.Add(17*time.Minute))
	var foundInstallSession bool
	for _, s := range sessions {
		if s.Choice == "Windows 11 RU test" {
			foundInstallSession = true
			if s.Outcome != "install_complete" {
				t.Fatalf("Windows 11 RU test session outcome = %q, want install_complete", s.Outcome)
			}
		} else if s.Outcome == "install_complete" {
			t.Fatalf("local_boot session unexpectedly received install_complete: %+v", s)
		}
	}
	if !foundInstallSession {
		t.Fatalf("missing Windows 11 RU test session in %+v", sessions)
	}
}
