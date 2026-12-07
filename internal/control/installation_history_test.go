package control

import (
	"testing"
)

func TestInstallationHistoryDiffSnapshots(t *testing.T) {
	base := installationSnapshot{
		Title:  "Windows 11",
		Folder: "Windows",
		Source: InstallationChangeValue{Key: "boot_profile:1", Label: "Win11 ISO"},
		WinPEDrivers: []InstallationChangeValue{
			{Key: "aaa:netkvm.inf", Label: "netkvm"},
		},
		Script:             &InstallationChangeValue{Key: "win:10", Label: "Lab XML"},
		OSDriversMode:      OSDriversModeManual,
		OSDriverPacks:      []InstallationChangeValue{{Key: "1", Label: "ThinkPad"}, {Key: "2", Label: "_common"}},
		AfterInstallServer: AfterInstallInherit,
		AfterInstallClient: AfterInstallInherit,
	}

	t.Run("identical normalized snapshots produce no changes", func(t *testing.T) {
		same := base
		same.AfterInstallServer = ""
		same.AfterInstallClient = ""
		same.OSDriverPacks = []InstallationChangeValue{{Key: "2", Label: "Renamed common"}, {Key: "1", Label: "Renamed ThinkPad"}}
		same.WinPEDrivers = []InstallationChangeValue{{Key: "aaa:netkvm.inf", Label: "netkvm renamed"}}
		same.Script = &InstallationChangeValue{Key: "win:10", Label: "Lab XML renamed"}
		if got := diffInstallationSnapshots(base, same); len(got) != 0 {
			t.Fatalf("expected 0 changes, got %+v", got)
		}
	})

	t.Run("empty vs off os_drivers_mode produces no changes", func(t *testing.T) {
		a := installationSnapshot{Title: "Ubuntu", OSDriversMode: "", AfterInstallServer: "", AfterInstallClient: ""}
		b := installationSnapshot{Title: "Ubuntu", OSDriversMode: OSDriversModeOff, AfterInstallServer: AfterInstallInherit, AfterInstallClient: AfterInstallInherit}
		if got := diffInstallationSnapshots(a, b); len(got) != 0 {
			t.Fatalf("expected 0 changes for normalized Ubuntu defaults, got %+v", got)
		}
	})

	t.Run("add/remove drivers, replace script, change folder and WIMs", func(t *testing.T) {
		after := base
		after.Title = "Windows 11 Pro"
		after.Folder = "Windows/Tests"
		after.BootImage = &InstallationChangeValue{Key: "5", Label: "Custom boot.wim"}
		after.WinPEDrivers = []InstallationChangeValue{
			{Key: "bbb:vioscsi.inf", Label: "vioscsi"},
		}
		after.Script = &InstallationChangeValue{Key: "win:11", Label: "Prod XML"}
		after.OSDriversMode = OSDriversModeAuto
		after.OSDriverPacks = nil
		after.AfterInstallServer = AfterInstallOn

		got := diffInstallationSnapshots(base, after)
		byField := map[string][]InstallationChange{}
		for _, ch := range got {
			byField[ch.Field] = append(byField[ch.Field], ch)
		}
		if len(byField[InstallationFieldTitle]) != 1 || byField[InstallationFieldTitle][0].New.Label != "Windows 11 Pro" {
			t.Fatalf("title diff = %+v", byField[InstallationFieldTitle])
		}
		if len(byField[InstallationFieldFolder]) != 1 || byField[InstallationFieldFolder][0].Old.Key != "Windows" || byField[InstallationFieldFolder][0].New.Key != "Windows/Tests" {
			t.Fatalf("folder diff = %+v", byField[InstallationFieldFolder])
		}
		if len(byField[InstallationFieldBootImage]) != 1 || byField[InstallationFieldBootImage][0].Op != InstallationChangeAdded {
			t.Fatalf("boot_image diff = %+v", byField[InstallationFieldBootImage])
		}
		if len(byField[InstallationFieldWinPEDriver]) != 2 {
			t.Fatalf("expected 2 winpe_driver changes (add+remove), got %+v", byField[InstallationFieldWinPEDriver])
		}
		if len(byField[InstallationFieldScript]) != 1 || byField[InstallationFieldScript][0].Op != InstallationChangeChanged {
			t.Fatalf("script diff = %+v", byField[InstallationFieldScript])
		}
		if len(byField[InstallationFieldOSDriversMode]) != 1 || byField[InstallationFieldOSDriversMode][0].New.Key != OSDriversModeAuto {
			t.Fatalf("os_drivers_mode diff = %+v", byField[InstallationFieldOSDriversMode])
		}
		if len(byField[InstallationFieldOSDriverPack]) != 2 {
			t.Fatalf("expected 2 removed os_driver_pack changes when leaving manual mode, got %+v", byField[InstallationFieldOSDriverPack])
		}
		if len(byField[InstallationFieldAfterInstallServer]) != 1 || byField[InstallationFieldAfterInstallServer][0].New.Key != AfterInstallOn {
			t.Fatalf("after_install_server diff = %+v", byField[InstallationFieldAfterInstallServer])
		}
	})

	t.Run("source change is captured for future ISO replacement", func(t *testing.T) {
		after := base
		after.Source = InstallationChangeValue{Key: "boot_profile:2", Label: "Win11 25H2 ISO"}
		got := diffInstallationSnapshots(base, after)
		if len(got) != 1 || got[0].Field != InstallationFieldSource || got[0].New.Label != "Win11 25H2 ISO" {
			t.Fatalf("source diff = %+v", got)
		}
	})
}

func TestInstallationHistoryChangeViewsRUAndEN(t *testing.T) {
	ch := InstallationChange{
		Field: InstallationFieldFolder,
		Op:    InstallationChangeChanged,
		Old:   &InstallationChangeValue{Key: "", Label: ""},
		New:   &InstallationChangeValue{Key: "Windows/Tests", Label: "Windows/Tests"},
	}
	ru := buildInstallationChangeView(langRU, ch)
	if ru.Prefix != "Каталог изменён с" || ru.OldText != "главное меню" || ru.OldCode || !ru.NewCode || ru.NewText != "Windows/Tests" {
		t.Fatalf("unexpected RU view: %+v", ru)
	}
	en := buildInstallationChangeView(langEN, ch)
	if en.Prefix != "Folder changed from" || en.OldText != "main menu" || en.Glue != "to" {
		t.Fatalf("unexpected EN view: %+v", en)
	}
}
