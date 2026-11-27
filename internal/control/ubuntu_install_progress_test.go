package control

import (
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

func TestUbuntuInstallProgressFullTimelineAndLongGap(t *testing.T) {
	mac := "bc:24:11:04:2a:ed"
	ip := "10.30.0.101"
	t0 := time.Date(2026, 11, 28, 0, 20, 0, 0, time.UTC)

	dhcp := []agent.DHCPEvent{
		{At: t0, Kind: "DHCPACK", MAC: mac, IP: ip},
		{At: t0.Add(time.Second), Kind: "tftp-sent", MAC: mac, IP: ip, Detail: "ipxeboot/x86_64-sb/snponly-shim.efi"},
		{At: t0.Add(2 * time.Second), Kind: "tftp-sent", MAC: mac, IP: ip, Detail: "ipxeboot/x86_64-sb/snponly.efi"},
	}
	httpEvents := []boot.Event{
		{At: t0.Add(5 * time.Second), Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: ip + ":50001", MAC: mac},
		{At: t0.Add(8 * time.Second), Kind: "choice", Path: "/boot/choice?id=6", RemoteAddr: ip + ":50002", MAC: mac},
		{At: t0.Add(9 * time.Second), Kind: "asset", Path: "/assets/ubuntu/3/aaaa/vmlinuz", RemoteAddr: ip + ":50003", MAC: mac, Status: 200, Bytes: 14_000_000, Size: 14_000_000},
		{At: t0.Add(15 * time.Second), Kind: "iso", Path: "/images/ubuntu/3/aaaa.iso", RemoteAddr: ip + ":50004", MAC: mac, Status: 200, Bytes: 5_800_000_000, Size: 5_800_000_000},
		{At: t0.Add(2 * time.Minute), Kind: "ubuntu_install", Path: "/boot/ubuntu-report?stage=start&name=subiquity%2FInstall%2Finstall", RemoteAddr: ip + ":50005", MAC: mac, Status: 200},
		{At: t0.Add(3 * time.Minute), Kind: "ubuntu_install", Path: "/boot/ubuntu-report?stage=storage&name=curtin%2Fblock-meta", RemoteAddr: ip + ":50006", MAC: mac, Status: 200},
		// 15-minute gap during squashfs extraction / package install must NOT split the boot session.
		{At: t0.Add(18 * time.Minute), Kind: "ubuntu_install", Path: "/boot/ubuntu-report?stage=packages&name=subiquity%2FInstall%2Finstall%2Fpostinstall", RemoteAddr: ip + ":50007", MAC: mac, Status: 200},
		{At: t0.Add(22 * time.Minute), Kind: "ubuntu_install", Path: "/boot/ubuntu-report?stage=late&name=subiquity%2FLate%2Frun", RemoteAddr: ip + ":50008", MAC: mac, Status: 200},
		{At: t0.Add(24 * time.Minute), Kind: "ubuntu_install", Path: "/boot/ubuntu-report?stage=done&name=subiquity%2FInstall%2Finstall", RemoteAddr: ip + ":50009", MAC: mac, Status: 200},
	}
	names := map[string]string{"install_6": "Ubuntu Desktop 24"}

	now := t0.Add(25 * time.Minute)
	rows := machineRowsWith(httpEvents, dhcp, installLog{}, names, now)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	if rows[0].Stage != "ubuntu_done" {
		t.Fatalf("Stage = %q, want ubuntu_done", rows[0].Stage)
	}
	if rows[0].Choice != "Ubuntu Desktop 24" {
		t.Fatalf("Choice = %q, want Ubuntu Desktop 24", rows[0].Choice)
	}

	trail := machineTrail(rows[0], false)
	if len(trail) != 7 || trail[6].State != "done" {
		t.Fatalf("trail[6] = %+v, want done", trail[6])
	}

	sessions := machineSessionsWith(mac, httpEvents, dhcp, installLog{}, names, now)
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions, want 1 (long Ubuntu install should not split session)", len(sessions))
	}
	if sessions[0].Outcome != "ubuntu_done" || !sessions[0].OK() || sessions[0].Failed() {
		t.Fatalf("session outcome = %q ok=%v failed=%v", sessions[0].Outcome, sessions[0].OK(), sessions[0].Failed())
	}
}

func TestUbuntuInstallInProgressStaysLiveOnNowPage(t *testing.T) {
	mac := "bc:24:11:04:2a:ed"
	ip := "10.30.0.101"
	t0 := time.Date(2026, 11, 28, 0, 20, 0, 0, time.UTC)

	httpEvents := []boot.Event{
		{At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: ip + ":50001", MAC: mac},
		{At: t0.Add(2 * time.Second), Kind: "choice", Path: "/boot/choice?id=6", RemoteAddr: ip + ":50002", MAC: mac},
		{At: t0.Add(10 * time.Second), Kind: "iso", Path: "/images/ubuntu/3/aaaa.iso", RemoteAddr: ip + ":50003", MAC: mac, Status: 200, Bytes: 1000, Size: 1000},
		{At: t0.Add(2 * time.Minute), Kind: "ubuntu_install", Path: "/boot/ubuntu-report?stage=packages&name=curtin%2Fcurthooks", RemoteAddr: ip + ":50004", MAC: mac, Status: 200},
	}
	// 8 minutes after last event (> 3m liveWindow, < 30m ubuntuInstallLiveWindow)
	now := t0.Add(10 * time.Minute)
	rows := machineRowsWith(httpEvents, nil, installLog{}, map[string]string{"install_6": "Ubuntu Desktop 24"}, now)
	if len(rows) != 1 || rows[0].Stage != "ubuntu_install" || rows[0].UbuntuPhase != "packages" {
		t.Fatalf("row = %+v, want stage=ubuntu_install phase=packages", rows)
	}
	view := &nowView{Show: "now"}
	fillNowMachines(view, rows, now)
	if view.Booting != 1 || len(view.Machines) != 1 || !view.Machines[0].Live {
		t.Fatalf("view = booting:%d machines:%d, want 1 live machine", view.Booting, len(view.Machines))
	}
	if got := view.Machines[0].Trail[6]; got.State != "current" || got.Sub == "" {
		t.Fatalf("trail[6] = %+v, want current with phase label", got)
	}
}

func TestUbuntuInstallFailureAndRebootStartsNewSession(t *testing.T) {
	mac := "bc:24:11:04:2a:ed"
	ip := "10.30.0.101"
	t0 := time.Date(2026, 11, 28, 0, 20, 0, 0, time.UTC)

	httpEvents := []boot.Event{
		{At: t0, Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: ip + ":50001", MAC: mac},
		{At: t0.Add(2 * time.Second), Kind: "choice", Path: "/boot/choice?id=6", RemoteAddr: ip + ":50002", MAC: mac},
		{At: t0.Add(10 * time.Second), Kind: "iso", Path: "/images/ubuntu/3/aaaa.iso", RemoteAddr: ip + ":50003", MAC: mac, Status: 200, Bytes: 1000, Size: 1000},
		{At: t0.Add(4 * time.Minute), Kind: "ubuntu_install", Path: "/boot/ubuntu-report?stage=error&desc=E%3A+Package+curl+has+no+installation+candidate", RemoteAddr: ip + ":50004", MAC: mac, Status: 500},
	}
	now := t0.Add(5 * time.Minute)
	rows := machineRowsWith(httpEvents, nil, installLog{}, map[string]string{"install_6": "Ubuntu Desktop 24"}, now)
	if len(rows) != 1 || rows[0].Stage != "ubuntu_failed" {
		t.Fatalf("row = %+v, want ubuntu_failed", rows)
	}
	view := &nowView{Show: "failed"}
	fillNowMachines(view, rows, now)
	if view.Failed != 1 || len(view.Machines) != 1 || !view.Machines[0].Bad {
		t.Fatalf("failed view = %+v", view)
	}
	if view.Machines[0].Trail[6].State != "failed" {
		t.Fatalf("trail[6] = %+v, want failed", view.Machines[0].Trail[6])
	}

	sessions := machineSessionsWith(mac, httpEvents, nil, installLog{}, map[string]string{"install_6": "Ubuntu Desktop 24"}, now)
	if len(sessions) != 1 || sessions[0].Outcome != "ubuntu_failed" || !sessions[0].Failed() {
		t.Fatalf("session = %+v", sessions)
	}
	if sessions[0].UbuntuDetail != "E: Package curl has no installation candidate" {
		t.Fatalf("UbuntuDetail = %q", sessions[0].UbuntuDetail)
	}

	// Rebooting back to PXE menu starts a new session.
	httpEvents = append(httpEvents, boot.Event{At: t0.Add(6 * time.Minute), Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: ip + ":50005", MAC: mac})
	sessions = machineSessionsWith(mac, httpEvents, nil, installLog{}, map[string]string{"install_6": "Ubuntu Desktop 24"}, t0.Add(7*time.Minute))
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions after reboot, want 2", len(sessions))
	}
	if sessions[0].Outcome != "menu" || sessions[1].Outcome != "ubuntu_failed" {
		t.Fatalf("outcomes after reboot = [%s, %s]", sessions[0].Outcome, sessions[1].Outcome)
	}
}
