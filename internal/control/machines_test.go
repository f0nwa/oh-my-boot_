package control

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

func TestMachineRowsJoinDHCPTFTPAndHTTP(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	dhcp := []agent.DHCPEvent{
		{At: t0.Add(2 * time.Second), Kind: "tftp-sent", IP: "10.30.0.19", Detail: "ipxeboot/x86_64-sb/ipxe-shim.efi"},
		{At: t0, Kind: "PXE", MAC: "bc:24:11:04:2a:ed", Detail: "proxy"},
		{At: t0.Add(time.Minute), Kind: "PXE", MAC: "bc:24:11:52:02:39", Detail: "proxy"},
		{At: t0.Add(61 * time.Second), Kind: "tftp-failed", IP: "10.30.0.20", Detail: "ipxeboot/x86_64/undionly.kpxe"},
	}
	httpEvents := []boot.Event{
		{At: t0.Add(15 * time.Second), Kind: "choice", Path: "/boot/choice?id=4", RemoteAddr: "10.30.0.19:5000", MAC: "bc:24:11:04:2a:ed"},
		{At: t0.Add(30 * time.Second), Kind: "asset", Path: "/assets/windows-driver-wims/abc/boot.wim", RemoteAddr: "10.30.0.19:5000", MAC: "bc:24:11:04:2a:ed"},
		{At: t0.Add(20 * time.Second), Kind: "asset", Path: "/assets/windows-driver-configs/4/omb-setup.cmd", RemoteAddr: "10.30.0.19:5000", MAC: "bc:24:11:04:2a:ed"},
		{At: t0.Add(10 * time.Second), Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "10.30.0.19:5000", MAC: "bc:24:11:04:2a:ed"},
	}
	names := map[string]string{"install_4": "Windows 11 VirtIO Net SCSI test"}
	rows := machineRows(httpEvents, dhcp, names)
	if len(rows) != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	var a, b machineRow
	for _, r := range rows {
		if r.MAC == "bc:24:11:04:2a:ed" {
			a = r
		} else {
			b = r
		}
	}
	if a.IP != "10.30.0.19" || a.Firmware != "UEFI" || a.Stage != "files" || a.Choice != "Windows 11 VirtIO Net SCSI test" || !a.LastSeen.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("machine a %+v", a)
	}
	// b got the only PXE answer a second before the failed TFTP transfer, so
	// that transfer is b's even though its line names only an IP.
	if b.MAC != "bc:24:11:52:02:39" || b.Stage != "loader_failed" || b.IP != "10.30.0.20" || b.Firmware != "BIOS" {
		t.Fatalf("machine b %+v", b)
	}
}

func TestResolveDHCPMACsFromHTTP(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	dhcp := []agent.DHCPEvent{{At: t0, Kind: "tftp-sent", IP: "10.30.0.19", Detail: "ipxeboot/x86_64/undionly.kpxe"}, {At: t0.Add(2 * time.Hour), Kind: "tftp-sent", IP: "10.30.0.19"}}
	httpEvents := []boot.Event{{At: t0.Add(time.Minute), RemoteAddr: "10.30.0.19:1", MAC: "bc:24:11:04:2a:ed"}}
	resolved := resolveDHCPMACs(dhcp, httpEvents)
	if resolved[0].MAC != "bc:24:11:04:2a:ed" || resolved[1].MAC != "" {
		t.Fatalf("%+v", resolved)
	}
}

func TestEventsPageTabs(t *testing.T) {
	data := samplePageData(langRU)
	data.Tab = "machines"
	data.Machines = []machineRow{
		{Name: "Тестовая", MAC: "bc:24:11:04:2a:ed", IP: "10.30.0.19", Firmware: "UEFI", Stage: "files", Choice: "Windows 11", Boots: 5, LastSeen: time.Now()},
		{MAC: "bc:24:11:04:2a:ee", IP: "10.30.0.20", Firmware: "BIOS", Stage: "menu", Boots: 0, LastSeen: time.Now()},
	}
	body := renderPage("events", data)
	for _, want := range []string{
		"bc:24:11:04:2a:ed",
		`href="/events/machines/by-mac?mac=bc%3a24%3a11%3a04%3a2a%3aed"`,
		"machine-name-accent",
		`class="mono boots-count">5</td>`,
		`class="mono muted">0</td>`,
		"Загрузка файлов",
		`href="/events?tab=dhcp"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("machines tab lacks %q: %s", want, body)
		}
	}
	data.Tab, data.MACFilter = "dhcp", "bc:24:11:04:2a:ed"
	data.DHCPEvents = []agent.DHCPEvent{{At: time.Now(), Kind: "tftp-failed", IP: "10.30.0.20", MAC: "bc:24:11:04:2a:ed", Detail: "ipxeboot/x86_64/undionly.kpxe"}}
	body = renderPage("events", data)
	if !strings.Contains(body, "Ошибка отправки по TFTP") || !strings.Contains(body, "undionly.kpxe") {
		t.Fatalf("dhcp tab: %s", body)
	}
}

func TestWideTablesFitTheWindow(t *testing.T) {
	css, _ := templateFS.ReadFile("templates/style.css")
	if strings.Contains(string(css), "max-width:1040px") {
		t.Fatal("content column still capped at 1040px")
	}
	data := samplePageData(langRU)
	data.Tab, data.EventError = "requests", ""
	body := renderPage("events", data)
	if !strings.Contains(body, `<td class="nowrap mono">20.10.2026 01:00:00</td>`) || !strings.Contains(body, "Время, UTC&#43;00:00") {
		t.Fatalf("time column: %s", body)
	}
}

func TestEveryTableScrollsInsideItsBox(t *testing.T) {
	wrappedRe := regexp.MustCompile(`<div class="table-wrap"(?:\s+[^>]*)?><table`)
	for _, name := range []string{"installations", "menu", "images", "answers", "drivers", "storages", "network", "network_preview", "users", "account", "audit", "events"} {
		data := samplePageData(langRU)
		data.ImageError, data.EventError, data.Tab = "", "", "requests"
		body := renderPage(name, data)
		if n, w := strings.Count(body, "<table"), len(wrappedRe.FindAllStringIndex(body, -1)); n != w {
			t.Errorf("%s: %d tables, %d in a scroll box", name, n, w)
		}
	}
}

func TestResolveTFTPByTheOnlyRecentPXEClient(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	dhcp := []agent.DHCPEvent{
		{At: t0, Kind: "PXE", MAC: "bc:24:11:04:2a:ed", Detail: "proxy"},
		{At: t0.Add(2 * time.Second), Kind: "tftp-failed", IP: "10.30.0.19", Detail: "ipxeboot/x86_64/undionly.kpxe"},
		{At: t0.Add(time.Minute), Kind: "PXE", MAC: "bc:24:11:04:2a:ed"},
		{At: t0.Add(time.Minute + time.Second), Kind: "PXE", MAC: "bc:24:11:52:02:39"},
		{At: t0.Add(time.Minute + 3*time.Second), Kind: "tftp-sent", IP: "10.30.0.20"},
		{At: t0.Add(5 * time.Minute), Kind: "tftp-sent", IP: "10.30.0.21"},
	}
	resolved := resolveDHCPMACs(dhcp, nil)
	if resolved[1].MAC != "bc:24:11:04:2a:ed" {
		t.Fatalf("single client not linked: %+v", resolved[1])
	}
	if resolved[4].MAC != "" || resolved[5].MAC != "" {
		t.Fatalf("ambiguous or stale TFTP linked: %+v %+v", resolved[4], resolved[5])
	}
}

// The real dnsmasq sequence of a UEFI VM on 20.10.2026: two firmware PXE
// answers, the shim's deliberate abort, the shim and iPXE sent, then iPXE's
// own DHCP. The furthest step is iPXE, and the abort is not an error.
func TestMachineProgressFollowsTheFurthestStepOfABoot(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 0, 40, 49, 0, time.UTC)
	mac := "bc:24:11:52:02:39"
	dhcp := []agent.DHCPEvent{
		{At: t0, Kind: "PXE", MAC: mac, Detail: "proxy"},
		{At: t0.Add(3 * time.Second), Kind: "PXE", MAC: mac, Detail: "proxy"},
		{At: t0.Add(4 * time.Second), Kind: "tftp-failed", IP: "10.30.0.19", Detail: "ipxeboot/x86_64-sb/ipxe-shim.efi"},
		{At: t0.Add(4 * time.Second), Kind: "tftp-sent", IP: "10.30.0.19", Detail: "ipxeboot/x86_64-sb/ipxe-shim.efi"},
		{At: t0.Add(4 * time.Second), Kind: "tftp-sent", IP: "10.30.0.19", Detail: "ipxeboot/x86_64-sb/ipxe.efi"},
		{At: t0.Add(11 * time.Second), Kind: "PXE", MAC: mac, Detail: "proxy"},
	}
	rows := machineRows(nil, dhcp, nil)
	if len(rows) != 1 || rows[0].Stage != "ipxe" || rows[0].Firmware != "UEFI" {
		t.Fatalf("rows=%+v", rows)
	}
	if got := trailStates(machineTrail(rows[0], false)); got != "done,done,done,none,none,none,none" {
		t.Fatalf("trail=%s", got)
	}
	sessions := machineSessions(mac, nil, dhcp, nil)
	if len(sessions) != 1 || sessions[0].Failed() || sessions[0].Outcome != "loader" {
		t.Fatalf("session=%+v", sessions)
	}
	var stages []string
	for _, step := range sessions[0].Steps {
		stages = append(stages, step.Stage)
		if step.Failed {
			t.Fatalf("shim abort shown as a failure: %+v", step)
		}
	}
	if strings.Join(stages, ",") != "DHCP,DHCP,TFTP,TFTP,TFTP,iPXE" {
		t.Fatalf("stages=%v", stages)
	}
	// A new boot hours later starts from scratch.
	later := append(dhcp, agent.DHCPEvent{At: t0.Add(5 * time.Hour), Kind: "PXE", MAC: mac})
	if rows := machineRows(nil, later, nil); rows[0].Stage != "pxe" {
		t.Fatalf("new boot stage=%s", rows[0].Stage)
	}
}

func TestMachinesUseExplicitChoiceForSharedUbuntuFiles(t *testing.T) {
	at := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	names := map[string]string{"install_100": "Ubuntu Lab", "install_101": "Ubuntu Rescue"}
	choice := boot.Event{Kind: "choice", Path: "/boot/choice?id=101", At: at, MAC: "bc:24:11:04:2a:ed", RemoteAddr: "10.30.0.19:1"}
	file := boot.Event{Kind: "asset", Path: "/assets/ubuntu/vmlinuz", At: at.Add(time.Second), MAC: choice.MAC, RemoteAddr: choice.RemoteAddr}
	for _, tc := range []struct {
		name                  string
		events                []boot.Event
		wantChoice, wantStage string
		ok                    bool
	}{
		{"choice only", []boot.Event{choice}, "Ubuntu Rescue", "choice", false},
		{"choice then files", []boot.Event{choice, file}, "Ubuntu Rescue", "files", true},
		{"files without choice", []boot.Event{file}, "", "files", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := machineRows(tc.events, nil, names)
			if len(rows) != 1 || rows[0].Choice != tc.wantChoice || rows[0].Stage != tc.wantStage {
				t.Fatalf("rows=%+v", rows)
			}
			sessions := machineSessions(choice.MAC, tc.events, nil, names)
			if len(sessions) != 1 || sessions[0].Choice != tc.wantChoice || sessions[0].Outcome != tc.wantStage || sessions[0].OK() != tc.ok {
				t.Fatalf("sessions=%+v", sessions)
			}
			for _, step := range sessions[0].Steps {
				if step.Raw == file.Path && step.Stage == "Выбор" {
					t.Fatalf("file transfer became choice: %+v", step)
				}
			}
		})
	}
}

func TestMenuNamesUseInstallationIdentityAndPublishedTitle(t *testing.T) {
	s, store := newInstallServer(t)
	store.installations = []Installation{{ID: 100, BootProfileID: 52, Title: "Ubuntu Lab"}, {ID: 101, BootProfileID: 52, Title: "Ubuntu Rescue"}}
	store.versions = []MenuVersion{{ID: 1, Active: true, Items: []MenuVersionItem{{InstallationID: 101, Title: "Published Rescue"}}}}
	names := s.menuNames(context.Background())
	if len(names) != 2 || names["install_100"] != "Ubuntu Lab" || names["install_101"] != "Published Rescue" {
		t.Fatalf("names=%+v", names)
	}
}

func TestMachineChoiceUsesMostRecentEventWithoutChangingTransferStage(t *testing.T) {
	at := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	mac := "bc:24:11:04:2a:ed"
	events := []boot.Event{
		{Kind: "choice", Path: "/boot/choice?id=101", At: at.Add(2 * time.Second), MAC: mac},
		{Kind: "choice", Path: "/boot/choice?id=100", At: at, MAC: mac},
		{Kind: "asset", Path: "/assets/ubuntu/vmlinuz", At: at.Add(time.Second), MAC: mac},
	}
	names := map[string]string{"install_100": "Lab", "install_101": "Rescue"}
	rows := machineRows(events, nil, names)
	sessions := machineSessions(mac, events, nil, names)
	if len(rows) != 1 || rows[0].Choice != "Rescue" || rows[0].Stage != "files" {
		t.Fatalf("rows=%+v", rows)
	}
	if len(sessions) != 1 || sessions[0].Choice != "Rescue" || sessions[0].Outcome != "files" {
		t.Fatalf("sessions=%+v", sessions)
	}
}
