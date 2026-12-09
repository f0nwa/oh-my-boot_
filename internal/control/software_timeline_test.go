package control

import (
	"testing"
	"time"

	"omb/internal/boot"
)

func TestBuildMachineSessionsAttachesSoftwareRunStepsToInstallSession(t *testing.T) {
	mac := "aa:bb:cc:dd:ee:11"
	t0 := time.Date(2026, 12, 9, 14, 52, 0, 0, time.UTC)

	events := []boot.Event{
		{Kind: "menu", Path: "/boot/menu.ipxe", MAC: mac, RemoteAddr: "192.0.2.10:1000", At: t0},
		{Kind: "choice", Path: "/boot/choice?id=3", MAC: mac, RemoteAddr: "192.0.2.10:1000", At: t0.Add(10 * time.Second)},
		{Kind: "asset", Path: "/assets/windows-profiles/3/boot.wim", MAC: mac, RemoteAddr: "192.0.2.10:1001", At: t0.Add(20 * time.Second), Status: 200, Bytes: 1000, Size: 1000},
		// Intermediate reboot into local disk before first-boot OMBReport finishes
		{Kind: "menu", Path: "/boot/menu.ipxe", MAC: mac, RemoteAddr: "192.0.2.10:2000", At: t0.Add(12 * time.Minute)},
		{Kind: "local_boot", Path: "/boot/gate?mode=pause&mac=" + mac, MAC: mac, RemoteAddr: "192.0.2.10:2000", At: t0.Add(12*time.Minute + time.Second)},
		// Software downloads (clean) and live software_run reports
		{Kind: "software", Path: "/boot/software/file/7zip-x64/7z.msi", MAC: mac, RemoteAddr: "192.0.2.10:3000", At: t0.Add(15 * time.Minute), Status: 200, Bytes: 2048, Size: 2048},
		{Kind: "software_run", Path: "/boot/software/report?code=0&context=system&installation=3&name=7-Zip+23.01+%28x64%29&slug=7zip-x64&status=installed", MAC: mac, RemoteAddr: "192.0.2.10:3000", At: t0.Add(15*time.Minute + 30*time.Second), Status: 200},
		{Kind: "software", Path: "/boot/software/file/telegram-desktop/tsetup-x64.exe", MAC: mac, RemoteAddr: "192.0.2.10:3000", At: t0.Add(16 * time.Minute), Status: 200, Bytes: 4096, Size: 4096},
		{Kind: "software_run", Path: "/boot/software/report?context=user&installation=3&name=Telegram+Desktop+%28x64%29&slug=telegram-desktop&status=staged_for_user", MAC: mac, RemoteAddr: "192.0.2.10:3000", At: t0.Add(16*time.Minute + 5*time.Second), Status: 200},
		{Kind: "install_complete", Path: "/boot/install-report?host=WIN-TEST&installation=3&os=windows", MAC: mac, RemoteAddr: "192.0.2.10:3000", At: t0.Add(16*time.Minute + 10*time.Second), Status: 200},
	}

	names := map[string]string{"install_3": "Windows 11 26H2"}
	sessions, _ := buildMachineSessionsForMAC(events, nil, nil, nil, false, time.Time{}, names, t0.Add(20*time.Minute))

	if len(sessions) != 2 {
		t.Fatalf("got %d sessions, want 2 (install + local_boot)", len(sessions))
	}
	// sessions are newest-first; sessions[1] is the install_3 session
	installSess := sessions[1]
	if installSess.stage != "install_complete" || installSess.Problem != "" {
		t.Fatalf("install session stage=%q problem=%q, want install_complete/empty", installSess.stage, installSess.Problem)
	}
	var swSteps []machineStep
	for _, st := range installSess.Steps {
		if st.Stage == "ПО" {
			swSteps = append(swSteps, st)
		}
	}
	if len(swSteps) != 2 {
		t.Fatalf("got %d ПО steps in install session, want 2: %+v", len(swSteps), installSess.Steps)
	}
	if swSteps[0].Text != "Пакет ПО установлен" || swSteps[0].Raw != "7-Zip 23.01 (x64) · exit 0" || swSteps[0].Failed {
		t.Fatalf("unexpected first ПО step: %+v", swSteps[0])
	}
	if swSteps[1].Text != "ПО подготовлено для входа" || swSteps[1].Raw != "Telegram Desktop (x64)" || swSteps[1].Failed {
		t.Fatalf("unexpected second ПО step: %+v", swSteps[1])
	}
	// Local boot session must stay clean and not get software steps
	if sessions[0].Problem != "" {
		t.Fatalf("local_boot session unexpectedly has Problem: %+v", sessions[0])
	}
}
