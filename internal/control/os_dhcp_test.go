package control

import (
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

func TestOSDHCPAfterInstallDoesNotCreateBootSessionsOrResetStatus(t *testing.T) {
	const mac = "bc:24:11:04:2a:e5"
	t0 := time.Date(2026, 12, 2, 16, 11, 47, 0, time.UTC)
	bootWIMAt := t0.Add(41 * time.Second)
	winpeDHCPAt := t0.Add(72 * time.Second)
	winpeSMBStart := t0.Add(72 * time.Second)
	winpeSMBCopied := t0.Add(19*time.Minute + 17*time.Second)
	specializeDHCPAt := t0.Add(19*time.Minute + 4*time.Second)
	firstBootDHCPAt := t0.Add(22*time.Minute + 40*time.Second)
	installCompleteAt := t0.Add(23*time.Minute + 2*time.Second)
	renewDHCPAt := t0.Add(6 * time.Hour)

	// Mimic dnsmasqBuffer.ordered() (newest first) to verify order-independence.
	dhcp := []agent.DHCPEvent{
		// 6 hours later: OS renews lease with a custom answer-file hostname and new IP.
		{At: renewDHCPAt, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.119", Detail: "BUH-PC-01"},
		{At: renewDHCPAt, Kind: "DHCPREQUEST", MAC: mac, IP: "10.30.0.119"},
		// First Windows desktop boot from disk.
		{At: firstBootDHCPAt, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.114", Detail: "DESKTOP-5PH3C3F"},
		{At: firstBootDHCPAt, Kind: "DHCPREQUEST", MAC: mac, IP: "10.30.0.114"},
		{At: firstBootDHCPAt, Kind: "DHCPOFFER", MAC: mac, IP: "10.30.0.114"},
		{At: firstBootDHCPAt, Kind: "DHCPDISCOVER", MAC: mac},
		// Windows specialize pass after reboot from WinPE.
		{At: specializeDHCPAt, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.114", Detail: "WIN-1UP4GG4U3EE"},
		{At: specializeDHCPAt, Kind: "DHCPREQUEST", MAC: mac, IP: "10.30.0.114"},
		{At: specializeDHCPAt, Kind: "DHCPOFFER", MAC: mac, IP: "10.30.0.114"},
		{At: specializeDHCPAt, Kind: "DHCPDISCOVER", MAC: mac},
		// WinPE obtaining an address right after boot.wim.
		{At: winpeDHCPAt, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.114", Detail: "minint-pgivvkv"},
		{At: winpeDHCPAt, Kind: "DHCPREQUEST", MAC: mac, IP: "10.30.0.114"},
		{At: winpeDHCPAt, Kind: "DHCPOFFER", MAC: mac, IP: "10.30.0.114"},
		{At: winpeDHCPAt, Kind: "DHCPDISCOVER", MAC: mac},
		// UEFI PXE firmware boot (no hostname in DHCPACK).
		{At: t0.Add(1300 * time.Millisecond), Kind: "tftp-sent", IP: "10.30.0.114", Detail: "ipxeboot/x86_64-sb/snponly.efi"},
		{At: t0.Add(1200 * time.Millisecond), Kind: "tftp-sent", IP: "10.30.0.114", Detail: "ipxeboot/x86_64-sb/snponly-shim.efi"},
		{At: t0.Add(1100 * time.Millisecond), Kind: "DHCPACK", MAC: mac, IP: "10.30.0.114"},
		{At: t0.Add(1000 * time.Millisecond), Kind: "DHCPREQUEST", MAC: mac, IP: "10.30.0.114"},
		{At: t0.Add(100 * time.Millisecond), Kind: "DHCPOFFER", MAC: mac, IP: "10.30.0.114"},
		{At: t0, Kind: "DHCPDISCOVER", MAC: mac},
	}

	httpEvents := []boot.Event{
		{At: t0.Add(3 * time.Second), Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.114:50001", Path: "/boot/menu.ipxe", Status: 200},
		{At: t0.Add(14 * time.Second), Kind: "choice", MAC: mac, RemoteAddr: "10.30.0.114:50002", Path: "/boot/choice?id=4", Status: 200},
		{At: bootWIMAt, Kind: "asset", MAC: mac, RemoteAddr: "10.30.0.114:50003", Path: "/assets/windows-driver-wims/abc/boot.wim", Status: 200, Size: 700 << 20, Bytes: 700 << 20},
		{At: installCompleteAt, Kind: "install_complete", MAC: mac, RemoteAddr: "10.30.0.114:50004", Path: "/boot/report/install-complete?installation=4&os=windows&host=DESKTOP-5PH3C3F", Status: 200},
	}

	install := installLog{
		Known: true,
		Since: t0.Add(-time.Hour),
		Events: []installEvent{
			{At: winpeSMBStart, Started: winpeSMBStart, MAC: mac, IP: "10.30.0.114", Kind: "connected", State: 1, Profile: "2"},
			{At: winpeSMBCopied, Started: winpeSMBStart, MAC: mac, IP: "10.30.0.114", Kind: "copied", State: 4, Read: 8 << 30},
		},
	}
	names := map[string]string{"install_4": "Windows 11 RU test"}
	now := renewDHCPAt.Add(time.Minute)

	sessions := machineSessionsWith(mac, httpEvents, dhcp, install, names, now)
	if len(sessions) != 1 {
		t.Fatalf("expected 1 boot session (no false OS DHCP sessions), got %d: %+v", len(sessions), sessions)
	}
	if sessions[0].Outcome != "install_complete" {
		t.Fatalf("expected session outcome install_complete, got %q", sessions[0].Outcome)
	}
	if !sessions[0].OK() {
		t.Fatalf("expected install_complete session to report OK()=true")
	}

	var sawWinPEDHCP bool
	for _, st := range sessions[0].Steps {
		if strings.Contains(st.Raw, "minint-pgivvkv") {
			sawWinPEDHCP = true
			if st.Stage != "DHCP" {
				t.Fatalf("expected WinPE DHCP step stage DHCP, got %q (text=%q)", st.Stage, st.Text)
			}
		}
		if !st.installComplete {
			for _, forbidden := range []string{"WIN-1UP4GG4U3EE", "DESKTOP-5PH3C3F", "BUH-PC-01"} {
				if strings.Contains(st.Raw, forbidden) {
					t.Fatalf("unexpected post-install OS DHCP step %q inside boot session", forbidden)
				}
			}
		}
	}
	if !sawWinPEDHCP {
		t.Fatalf("expected WinPE DHCP step (minint-pgivvkv) to stay inside active boot session")
	}

	rows := machineRowsWith(httpEvents, dhcp, install, names, now)
	if len(rows) != 1 {
		t.Fatalf("expected 1 machine row, got %d", len(rows))
	}
	row := rows[0]
	if row.Stage != "install_complete" {
		t.Fatalf("expected row.Stage=install_complete after OS DHCP renewals, got %q", row.Stage)
	}
	if row.Choice != "Windows 11 RU test" {
		t.Fatalf("expected row.Choice=Windows 11 RU test, got %q", row.Choice)
	}
	if row.IP != "10.30.0.119" {
		t.Fatalf("expected row.IP updated to 10.30.0.119 from OS lease renewal, got %q", row.IP)
	}
	if !row.LastSeen.Equal(installCompleteAt) {
		t.Fatalf("expected row.LastSeen to stay at %v (not pulled into live view by OS DHCP at %v), got %v", installCompleteAt, renewDHCPAt, row.LastSeen)
	}
}

func TestSubsequentPXEBootOpensNewSessionAfterOSDHCP(t *testing.T) {
	const mac = "bc:24:11:04:2a:e5"
	t0 := time.Date(2026, 12, 2, 16, 11, 47, 0, time.UTC)
	osDHCPAt := t0.Add(30 * time.Minute)
	reinstallAt := t0.Add(2 * time.Hour)

	dhcp := []agent.DHCPEvent{
		{At: t0, Kind: "DHCPDISCOVER", MAC: mac},
		{At: t0, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.114"},
		{At: t0.Add(time.Second), Kind: "tftp-sent", IP: "10.30.0.114", Detail: "ipxeboot/x86_64-sb/snponly.efi"},
		// Installed OS gets a lease later.
		{At: osDHCPAt, Kind: "DHCPREQUEST", MAC: mac, IP: "10.30.0.114"},
		{At: osDHCPAt, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.114", Detail: "workstation-42"},
		// Operator reboots into PXE 2 hours later for a different OS.
		{At: reinstallAt, Kind: "DHCPDISCOVER", MAC: mac},
		{At: reinstallAt, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.114"},
		{At: reinstallAt.Add(time.Second), Kind: "tftp-sent", IP: "10.30.0.114", Detail: "ipxeboot/x86_64-sb/snponly.efi"},
	}

	httpEvents := []boot.Event{
		{At: t0.Add(3 * time.Second), Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.114:50001", Path: "/boot/menu.ipxe", Status: 200},
		{At: t0.Add(10 * time.Second), Kind: "choice", MAC: mac, RemoteAddr: "10.30.0.114:50002", Path: "/boot/choice?id=4", Status: 200},
		{At: t0.Add(20 * time.Second), Kind: "asset", MAC: mac, RemoteAddr: "10.30.0.114:50003", Path: "/assets/windows-driver-wims/abc/boot.wim", Status: 200, Size: 100, Bytes: 100},
		{At: t0.Add(20 * time.Minute), Kind: "install_complete", MAC: mac, RemoteAddr: "10.30.0.114:50004", Path: "/boot/report/install-complete?installation=4&os=windows&host=workstation-42", Status: 200},
		{At: reinstallAt.Add(3 * time.Second), Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.114:50010", Path: "/boot/menu.ipxe", Status: 200},
		{At: reinstallAt.Add(8 * time.Second), Kind: "choice", MAC: mac, RemoteAddr: "10.30.0.114:50011", Path: "/boot/choice?id=9", Status: 200},
	}

	names := map[string]string{
		"install_4": "Windows 11 RU test",
		"install_9": "Ubuntu 24.04",
	}
	now := reinstallAt.Add(30 * time.Second)

	sessions := machineSessionsWith(mac, httpEvents, dhcp, installLog{}, names, now)
	if len(sessions) != 2 {
		t.Fatalf("expected 2 boot sessions (new reinstall + previous install), got %d", len(sessions))
	}
	if sessions[0].Choice != "Ubuntu 24.04" || sessions[0].Outcome != "choice" {
		t.Fatalf("expected newest session Ubuntu 24.04 / choice, got %q / %q", sessions[0].Choice, sessions[0].Outcome)
	}
	if sessions[1].Choice != "Windows 11 RU test" || sessions[1].Outcome != "install_complete" {
		t.Fatalf("expected older session Windows 11 RU test / install_complete, got %q / %q", sessions[1].Choice, sessions[1].Outcome)
	}

	rows := machineRowsWith(httpEvents, dhcp, installLog{}, names, now)
	if len(rows) != 1 {
		t.Fatalf("expected 1 machine row, got %d", len(rows))
	}
	if rows[0].Stage != "choice" || rows[0].Choice != "Ubuntu 24.04" {
		t.Fatalf("expected row switched to new reinstall (choice / Ubuntu 24.04), got %q / %q", rows[0].Stage, rows[0].Choice)
	}
	if !rows[0].LastSeen.Equal(reinstallAt.Add(8 * time.Second)) {
		t.Fatalf("expected row.LastSeen updated to reinstall choice time, got %v", rows[0].LastSeen)
	}
}

func TestMarkOSDHCPDoesNotLeakAcrossTFTPBoundary(t *testing.T) {
	const mac = "aa:bb:cc:dd:ee:01"
	t0 := time.Date(2026, 12, 2, 17, 0, 0, 0, time.UTC)
	events := []agent.DHCPEvent{
		{At: t0, Kind: "DHCPDISCOVER", MAC: mac},
		{At: t0, Kind: "DHCPACK", MAC: mac, IP: "10.30.0.101"},
		{At: t0.Add(2 * time.Second), Kind: "tftp-sent", MAC: mac, IP: "10.30.0.101", Detail: "ipxeboot/x86_64/undionly.kpxe"},
		{At: t0.Add(5 * time.Second), Kind: "DHCPREQUEST", MAC: mac, IP: "10.30.0.101"},
		{At: t0.Add(5 * time.Second), Kind: "DHCPACK", MAC: mac, IP: "10.30.0.101", Detail: "custom-host"},
	}

	flags := markOSDHCP(events)
	want := []bool{false, false, false, true, true}
	for i := range want {
		if flags[i] != want[i] {
			t.Fatalf("index %d (%s): got osDHCP=%v, want %v", i, events[i].Kind, flags[i], want[i])
		}
	}
}

func TestLocalBootRedirectDoesNotInflateMenuBootsCount(t *testing.T) {
	const mac = "aa:bb:cc:dd:ee:02"
	t0 := time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC)
	httpEvents := []boot.Event{
		// First boot: real menu shown and installation chosen.
		{At: t0, Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.102:50001", Path: "/boot/menu.ipxe", Status: 200},
		{At: t0.Add(5 * time.Second), Kind: "choice", MAC: mac, RemoteAddr: "10.30.0.102:50002", Path: "/boot/choice?id=4", Status: 200},
		{At: t0.Add(15 * time.Second), Kind: "asset", MAC: mac, RemoteAddr: "10.30.0.102:50003", Path: "/assets/windows-driver-wims/abc/boot.wim", Status: 200, Size: 100, Bytes: 100},
		// Second boot 20 min later: menu.ipxe runs gate, which redirects straight to local disk.
		{At: t0.Add(20 * time.Minute), Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.102:50010", Path: "/boot/menu.ipxe", Status: 200},
		{At: t0.Add(20*time.Minute + time.Second), Kind: "local_boot", MAC: mac, RemoteAddr: "10.30.0.102:50011", Path: "/boot/gate?mode=pause&mac=" + mac, Status: 200},
	}

	rows := machineRowsWith(httpEvents, nil, installLog{}, map[string]string{"install_4": "Windows 11"}, t0.Add(21*time.Minute))
	if len(rows) != 1 {
		t.Fatalf("expected 1 machine row, got %d", len(rows))
	}
	if rows[0].Boots != 1 {
		t.Fatalf("expected Boots=1 (local_boot redirect must not count as menu boot), got %d", rows[0].Boots)
	}
}
