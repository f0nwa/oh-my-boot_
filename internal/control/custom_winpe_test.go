package control

import (
	"strings"
	"testing"

	"omb/internal/agent"
)

func TestValidateInstallationCustomWinPE(t *testing.T) {
	isoProfile := BootProfile{ID: 10, Kind: BootProfileCustomWinPEISO, WindowsProfileID: 21, Title: "ADK WinPE ISO"}
	wimProfile := BootProfile{ID: 11, Kind: BootProfileCustomWinPEWIM, BootImageID: 31, Title: "Corp WinPE"}

	if err := ValidateInstallation(Installation{BootProfileID: 10, Title: "ADK WinPE"}, isoProfile, nil, nil, nil); err != nil {
		t.Fatalf("expected valid custom_winpe_iso installation, got %v", err)
	}
	if err := ValidateInstallation(Installation{BootProfileID: 11, BootImageID: 31, Title: "Corp WinPE"}, wimProfile, nil, nil, nil); err != nil {
		t.Fatalf("expected valid custom_winpe_wim installation, got %v", err)
	}
	if err := ValidateInstallation(Installation{BootProfileID: 10, Title: "Bad", AnswerID: 1}, isoProfile, []WindowsAnswerVariant{{ID: 1}}, nil, nil); err == nil {
		t.Fatal("expected error when attaching answer to custom_winpe_iso")
	}
	if err := ValidateInstallation(Installation{BootProfileID: 11, BootImageID: 31, Title: "Bad", DriverConfigID: 2}, wimProfile, nil, []DriverConfig{{ID: 2}}, nil); err == nil {
		t.Fatal("expected error when attaching driver config to custom_winpe_wim")
	}
	if err := ValidateInstallation(Installation{BootProfileID: 11, BootImageID: 31, InstallImageID: 5, Title: "Bad"}, wimProfile, nil, nil, nil); err == nil {
		t.Fatal("expected error when attaching install.wim to custom_winpe_wim")
	}
}

func TestCustomWinPEMenuRendersCleanWimbootWithoutWinpeshl(t *testing.T) {
	bootSHA := strings.Repeat("a", 64)
	sources := InstallationMenuSources{
		BootProfiles: []BootProfile{
			{ID: 10, Kind: BootProfileCustomWinPEISO, WindowsProfileID: 21, Title: "ADK WinPE ISO"},
			{ID: 11, Kind: BootProfileCustomWinPEWIM, BootImageID: 31, Title: "Corp WinPE"},
		},
		Installations: []Installation{
			{ID: 501, BootProfileID: 10, Title: "ADK WinPE ISO", Folder: "Service"},
			{ID: 502, BootProfileID: 11, BootImageID: 31, Title: "Corp WinPE", Folder: "Service"},
		},
		BootImages: []WindowsBootImage{
			{ID: 31, SourceKind: WIMSourceKindFile, StorageID: 1, Path: "winpe/boot.wim", Title: "Corp WinPE", SHA256: bootSHA, HasSetupExe: false, State: "ready"},
		},
	}
	windows := []WindowsProfile{
		{
			ID:                   21,
			WindowsProfileSource: WindowsProfileSource{BootMode: agent.ISOCustomWinPEMode, StorageID: 1, Path: "winpe/adk.iso", Title: "ADK WinPE ISO"},
			State:                "ready",
		},
	}
	draft := MenuDraft{
		Title: "PXE", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{
			{InstallationID: 501, Title: "ADK WinPE ISO", Folder: "Service"},
			{InstallationID: 502, Title: "Corp WinPE", Folder: "Service"},
		},
	}

	raw, err := BuildMenuFromDraft(draft, "http://10.30.0.10:8080", windows, nil, nil, sources)
	if err != nil {
		t.Fatalf("BuildMenuFromDraft failed: %v", err)
	}
	script := string(raw)

	wantISO := "kernel /assets/windows/wimboot || goto install_501_failed\n" +
		"initrd /assets/windows-profiles/21/boot.wim boot.wim || goto install_501_failed\n" +
		"boot || goto install_501_failed\n"
	if !strings.Contains(script, wantISO) {
		t.Fatalf("custom_winpe_iso menu block mismatch:\n%s", script)
	}
	wantWIM := "kernel /assets/windows/wimboot || goto install_502_failed\n" +
		"initrd /assets/windows-boot-images/31/boot.wim boot.wim || goto install_502_failed\n" +
		"boot || goto install_502_failed\n"
	if !strings.Contains(script, wantWIM) {
		t.Fatalf("custom_winpe_wim menu block mismatch:\n%s", script)
	}
	for _, forbidden := range []string{"winpeshl.ini", "omb-setup.cmd", "omb-answer.xml"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("custom WinPE menu must not inject %s:\n%s", forbidden, script)
		}
	}
}

func TestInspectionLabelCustomWinPE(t *testing.T) {
	label, problem, arch := inspectionLabel("custom_winpe")
	if label != "WinPE · как есть" || problem != "" || arch != "x64" {
		t.Fatalf("unexpected label=%q problem=%q arch=%q", label, problem, arch)
	}
}
