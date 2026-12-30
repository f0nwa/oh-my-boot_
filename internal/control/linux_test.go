package control

import (
	"context"
	"os"
	"strings"
	"testing"

	"omb/internal/agent"
)

func TestValidateLinuxCmdlineAndMirrorURL(t *testing.T) {
	got, err := ValidateLinuxCmdline("  vga=788   console=ttyS0,115200  ")
	if err != nil || got != "vga=788 console=ttyS0,115200" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	for _, bad := range []string{"a;b", "a$(id)", "a&&b", "a|b", "привет"} {
		if _, err := ValidateLinuxCmdline(bad); err == nil {
			t.Fatalf("expected error for cmdline %q", bad)
		}
	}

	gotURL, err := ValidateLinuxMirrorURL("mirror.example.invalid:8080/debian")
	if err != nil || gotURL != "mirror.example.invalid:8080/debian" {
		t.Fatalf("mirror got=%q err=%v", gotURL, err)
	}
	for _, bad := range []string{"http://deb.debian.org/debian", "deb.debian.org /debian", "a;b"} {
		if _, err := ValidateLinuxMirrorURL(bad); err == nil {
			t.Fatalf("expected error for mirror %q", bad)
		}
	}
}

func TestDetectPreseedWipesDisk(t *testing.T) {
	tpls := LinuxPreseedTemplates()
	if len(tpls) != 3 {
		t.Fatalf("expected 3 starter templates, got %d", len(tpls))
	}
	for _, tpl := range tpls {
		if got := DetectPreseedWipesDisk(tpl.Content); got != tpl.WipesDisk {
			t.Fatalf("template %s: DetectPreseedWipesDisk=%v, want %v", tpl.ID, got, tpl.WipesDisk)
		}
	}
}

func TestBuildMenuFromDraftLinuxDebian(t *testing.T) {
	miniSHA := strings.Repeat("1", 64)
	repoSHA := strings.Repeat("2", 64)
	ansContent := LinuxPreseedTemplates()[0].Content
	ansSHA := sha256HexString(ansContent)

	sources := InstallationMenuSources{
		BootProfiles: []BootProfile{{
			ID:             77,
			Kind:           BootProfileLinuxISO,
			Title:          "Debian 12.10 (bookworm) netboot",
			LinuxSourceID:  5,
			LinuxStorageID: 1,
			LinuxPath:      "debian-12-mini.iso",
			LinuxSHA256:    miniSHA,
			LinuxFamily:    "debian_netboot",
			LinuxDistro:    "debian",
			LinuxVersion:   "12.10",
			LinuxCodename:  "bookworm",
			LinuxState:     "ready",
			LinuxMeta:      agent.LinuxSourceMeta{KernelPath: "linux", InitrdPath: "initrd.gz", ShimPath: "EFI/boot/bootx64.efi"},
		}},
		LinuxSources: []LinuxSourceRecord{
			{ID: 5, BootProfileID: 77, StorageID: 1, Path: "debian-12-mini.iso", ISOSha256: miniSHA, Family: "debian_netboot", State: "ready"},
			{ID: 6, BootProfileID: 78, StorageID: 1, Path: "debian-12-DVD-1.iso", ISOSha256: repoSHA, Family: "debian_repo", State: "ready"},
		},
		LinuxAnswers: []LinuxAnswerRecord{
			{ID: 9, Format: "preseed", Title: "Debian Minimal", Content: ansContent, SHA256: ansSHA, WipesDisk: true},
		},
		Installations: []Installation{
			{
				ID:                201,
				BootProfileID:     77,
				Title:             "Debian 12 Auto",
				Folder:            "Linux",
				LinuxAnswerID:     9,
				LinuxRepoMode:     "iso",
				LinuxRepoSourceID: 6,
				KernelCmdline:     "vga=788",
			},
			{
				ID:                202,
				BootProfileID:     77,
				Title:             "Debian 12 Interactive",
				Folder:            "Linux",
				LinuxRepoMode:     "iso",
				LinuxRepoSourceID: 6,
			},
		},
	}
	draft := MenuDraft{
		Title:        "oh my boot_",
		Label:        "pxe",
		Message:      "Select OS",
		LocalTimeout: 10,
		Items: []MenuDraftItem{
			{InstallationID: 201, Title: "Debian 12 Auto", Folder: "Linux"},
			{InstallationID: 202, Title: "Debian 12 Interactive", Folder: "Linux"},
		},
	}
	script, err := BuildMenuFromDraft(draft, "http://192.0.2.10:8080", nil, nil, nil, sources)
	if err != nil {
		t.Fatalf("BuildMenuFromDraft: %v", err)
	}
	text := string(script)
	for _, want := range []string{
		"/assets/linux/5/" + miniSHA + "/vmlinuz",
		"/assets/linux/5/" + miniSHA + "/initrd",
		"shim http://192.0.2.10:8080/assets/linux/5/" + miniSHA + "/bootx64.efi",
		"url=http://192.0.2.10:8080/boot/linux/201/" + ansSHA + "/mac/${netX/mac:hexraw}/preseed.cfg",
		"vga=788",
		"!! WIPES DISK",
		"mirror/http/directory=/assets/linux-repo/6/" + repoSHA,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in generated menu.ipxe:\n%s", want, text)
		}
	}
}

func TestBuildMenuFromDraftLinuxLiveFamilies(t *testing.T) {
	sha1 := strings.Repeat("a", 64)
	sha2 := strings.Repeat("b", 64)
	sha3 := strings.Repeat("c", 64)
	sha4 := strings.Repeat("d", 64)
	sources := InstallationMenuSources{
		BootProfiles: []BootProfile{
			{ID: 81, Kind: BootProfileLinuxISO, Title: "SystemRescue 11.02", LinuxSourceID: 11, LinuxStorageID: 1, LinuxPath: "sysrescue.iso", LinuxSHA256: sha1, LinuxFamily: "live_sysrescue", LinuxState: "ready", LinuxMeta: agent.LinuxSourceMeta{ShimPath: "EFI/boot/bootx64.efi"}},
			{ID: 82, Kind: BootProfileLinuxISO, Title: "Clonezilla Live 3.2.0", LinuxSourceID: 12, LinuxStorageID: 1, LinuxPath: "clonezilla.iso", LinuxSHA256: sha2, LinuxFamily: "live_clonezilla", LinuxState: "ready"},
			{ID: 83, Kind: BootProfileLinuxISO, Title: "GParted Live 1.6.0", LinuxSourceID: 13, LinuxStorageID: 1, LinuxPath: "gparted.iso", LinuxSHA256: sha3, LinuxFamily: "live_gparted", LinuxState: "ready"},
			{ID: 84, Kind: BootProfileLinuxISO, Title: "Debian 12.10 Live", LinuxSourceID: 14, LinuxStorageID: 1, LinuxPath: "debian-live.iso", LinuxSHA256: sha4, LinuxFamily: "live_debian", LinuxState: "ready"},
		},
		Installations: []Installation{
			{ID: 301, BootProfileID: 81, Title: "SystemRescue", Folder: "Rescue", KernelCmdline: "copytoram"},
			{ID: 302, BootProfileID: 82, Title: "Clonezilla", Folder: "Rescue"},
			{ID: 303, BootProfileID: 83, Title: "GParted", Folder: "Rescue"},
			{ID: 304, BootProfileID: 84, Title: "Debian Live", Folder: "Rescue", KernelCmdline: "toram"},
		},
	}
	draft := MenuDraft{
		Title:        "oh my boot_",
		Label:        "pxe",
		Message:      "Select OS",
		LocalTimeout: 10,
		Items: []MenuDraftItem{
			{InstallationID: 301, Title: "SystemRescue", Folder: "Rescue"},
			{InstallationID: 302, Title: "Clonezilla", Folder: "Rescue"},
			{InstallationID: 303, Title: "GParted", Folder: "Rescue"},
			{InstallationID: 304, Title: "Debian Live", Folder: "Rescue"},
		},
	}
	script, err := BuildMenuFromDraft(draft, "http://192.0.2.10:8080", nil, nil, nil, sources)
	if err != nil {
		t.Fatalf("BuildMenuFromDraft: %v", err)
	}
	text := string(script)
	for _, want := range []string{
		"archisobasedir=sysresccd archiso_http_srv=http://192.0.2.10:8080/assets/linux-repo/11/" + sha1 + "/ checksum copytoram",
		"shim http://192.0.2.10:8080/assets/linux/11/" + sha1 + "/bootx64.efi",
		`ocs_live_run="ocs-live-general"`,
		"fetch=http://192.0.2.10:8080/assets/linux-repo/12/" + sha2 + "/live/filesystem.squashfs",
		"fetch=http://192.0.2.10:8080/assets/linux-repo/13/" + sha3 + "/live/filesystem.squashfs",
		"fetch=http://192.0.2.10:8080/assets/linux-repo/14/" + sha4 + "/live/filesystem.squashfs toram",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in Live menu.ipxe:\n%s", want, text)
		}
	}
}

func TestDetectKickstartWipesDiskAndMenu(t *testing.T) {
	tpls := LinuxKickstartTemplates()
	if len(tpls) != 3 {
		t.Fatalf("expected 3 kickstart templates, got %d", len(tpls))
	}
	for _, tpl := range tpls {
		if got := DetectKickstartWipesDisk(tpl.Content); got != tpl.WipesDisk {
			t.Fatalf("template %s: DetectKickstartWipesDisk=%v, want %v", tpl.ID, got, tpl.WipesDisk)
		}
	}

	isoSHA := strings.Repeat("f", 64)
	ksSHA := sha256HexString(tpls[0].Content)
	sources := InstallationMenuSources{
		BootProfiles: []BootProfile{{
			ID:             91,
			Kind:           BootProfileLinuxISO,
			Title:          "Rocky Linux 9.5 DVD",
			LinuxSourceID:  21,
			LinuxStorageID: 1,
			LinuxPath:      "Rocky-9.5-x86_64-dvd.iso",
			LinuxSHA256:    isoSHA,
			LinuxFamily:    "rhel_anaconda",
			LinuxDistro:    "rocky",
			LinuxVersion:   "9.5",
			LinuxState:     "ready",
			LinuxMeta:      agent.LinuxSourceMeta{ShimPath: "EFI/BOOT/BOOTX64.EFI", HasLocalRepo: true},
		}},
		LinuxAnswers: []LinuxAnswerRecord{{
			ID:        19,
			Format:    "kickstart",
			Title:     "Rocky 9 Minimal",
			Content:   tpls[0].Content,
			SHA256:    ksSHA,
			WipesDisk: true,
		}},
		Installations: []Installation{{
			ID:            401,
			BootProfileID: 91,
			Title:         "Rocky 9 Auto",
			Folder:        "Linux",
			LinuxAnswerID: 19,
			LinuxRepoMode: "iso",
			KernelCmdline: "inst.text",
		}},
	}
	draft := MenuDraft{
		Title:        "oh my boot_",
		Label:        "pxe",
		Message:      "Select OS",
		LocalTimeout: 10,
		Items:        []MenuDraftItem{{InstallationID: 401, Title: "Rocky 9 Auto", Folder: "Linux"}},
	}
	script, err := BuildMenuFromDraft(draft, "http://192.0.2.10:8080", nil, nil, nil, sources)
	if err != nil {
		t.Fatalf("BuildMenuFromDraft: %v", err)
	}
	text := string(script)
	for _, want := range []string{
		"inst.repo=http://192.0.2.10:8080/assets/linux-repo/21/" + isoSHA + "/",
		"inst.ks=http://192.0.2.10:8080/boot/linux/401/" + ksSHA + "/mac/${netX/mac:hexraw}/ks.cfg",
		"inst.text",
		"shim http://192.0.2.10:8080/assets/linux/21/" + isoSHA + "/bootx64.efi",
		"!! WIPES DISK",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in RHEL menu.ipxe:\n%s", want, text)
		}
	}
}

func TestBuildMenuFromDraftRussianDistros(t *testing.T) {
	shaAstra := strings.Repeat("3", 64)
	shaALT := strings.Repeat("4", 64)
	preseedSHA := sha256HexString(LinuxPreseedTemplates()[0].Content)
	altTpl := LinuxAlteratorTemplates()[0]
	altSHA := sha256HexString(altTpl.Content)
	if !DetectAlteratorWipesDisk(altTpl.Content) {
		t.Fatalf("expected DetectAlteratorWipesDisk=true for starter ALT template")
	}

	sources := InstallationMenuSources{
		BootProfiles: []BootProfile{
			{ID: 95, Kind: BootProfileLinuxISO, Title: "Astra Linux 1.7.5", LinuxSourceID: 31, LinuxStorageID: 1, LinuxPath: "astra-1.7.iso", LinuxSHA256: shaAstra, LinuxFamily: "astra_installer", LinuxDistro: "astra", LinuxState: "ready", LinuxMeta: agent.LinuxSourceMeta{ShimPath: "EFI/boot/bootx64.efi"}},
			{ID: 96, Kind: BootProfileLinuxISO, Title: "ALT Server 10.4", LinuxSourceID: 32, LinuxStorageID: 1, LinuxPath: "alt-server-10.4.iso", LinuxSHA256: shaALT, LinuxFamily: "alt_propagator", LinuxDistro: "alt", LinuxState: "ready", LinuxMeta: agent.LinuxSourceMeta{ShimPath: "EFI/BOOT/bootx64.efi"}},
		},
		LinuxAnswers: []LinuxAnswerRecord{
			{ID: 21, Format: "preseed", Title: "Astra Auto", Content: LinuxPreseedTemplates()[0].Content, SHA256: preseedSHA, WipesDisk: true},
			{ID: 22, Format: "alterator", Title: "ALT Server Auto", Content: altTpl.Content, SHA256: altSHA, WipesDisk: true},
		},
		Installations: []Installation{
			{ID: 501, BootProfileID: 95, Title: "Astra 1.7 Auto", Folder: "RU", LinuxAnswerID: 21, LinuxRepoMode: "iso"},
			{ID: 502, BootProfileID: 96, Title: "ALT Server 10 Auto", Folder: "RU", LinuxAnswerID: 22, LinuxRepoMode: "iso"},
		},
	}
	draft := MenuDraft{
		Title:        "oh my boot_",
		Label:        "pxe",
		Message:      "Select OS",
		LocalTimeout: 10,
		Items: []MenuDraftItem{
			{InstallationID: 501, Title: "Astra 1.7 Auto", Folder: "RU"},
			{InstallationID: 502, Title: "ALT Server 10 Auto", Folder: "RU"},
		},
	}
	script, err := BuildMenuFromDraft(draft, "http://192.0.2.10:8080", nil, nil, nil, sources)
	if err != nil {
		t.Fatalf("BuildMenuFromDraft: %v", err)
	}
	text := string(script)
	for _, want := range []string{
		"astra-license/license=true",
		"url=http://192.0.2.10:8080/boot/linux/501/" + preseedSHA + "/mac/${netX/mac:hexraw}/preseed.cfg",
		"automatic=method:http,network:dhcp,server:192.0.2.10:8080,directory:/assets/linux-repo/32/" + shaALT,
		"stagename=altinst",
		"ai curl=http://192.0.2.10:8080/boot/linux/502/" + altSHA + "/mac/${netX/mac:hexraw}/autoinstall.scm",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in RU distros menu.ipxe:\n%s", want, text)
		}
	}
}

func TestControlSQLBootProfilesKindCheckAllowsLinuxAndMemtest(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/sql/control.sql")
	if err != nil {
		t.Fatal(err)
	}
	sqlText := string(raw)
	const marker = "ADD CONSTRAINT boot_profiles_kind_check"
	idx := strings.LastIndex(sqlText, marker)
	if idx < 0 {
		t.Fatalf("deploy/sql/control.sql missing %q", marker)
	}
	stmt := sqlText[idx:]
	if semi := strings.IndexByte(stmt, ';'); semi >= 0 {
		stmt = stmt[:semi+1]
	}
	for _, want := range []string{"'memtest_iso'", "'linux_iso'", "'windows_wim'", "'windows_iso'", "'ubuntu_iso'"} {
		if !strings.Contains(stmt, want) {
			t.Fatalf("last boot_profiles_kind_check in control.sql missing %s:\n%s", want, stmt)
		}
	}

	mig, err := os.ReadFile("../../deploy/sql/migrations/omb_control/0045_fix_boot_profiles_kind_check.sql")
	if err != nil {
		t.Fatal(err)
	}
	migText := string(mig)
	for _, want := range []string{"boot_profiles_kind_check", "'memtest_iso'", "'linux_iso'"} {
		if !strings.Contains(migText, want) {
			t.Fatalf("migration 0045 missing %s:\n%s", want, migText)
		}
	}
}

func TestCreateLinuxSourceOnControlSQL(t *testing.T) {
	store := installationTestStore(t)
	ctx := context.Background()

	mig, err := os.ReadFile("../../deploy/sql/migrations/omb_control/0045_fix_boot_profiles_kind_check.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, string(mig)); err != nil {
		t.Fatalf("apply 0045_fix_boot_profiles_kind_check.sql: %v", err)
	}

	sha := strings.Repeat("a", 64)
	profile, err := store.CreateLinuxSource(
		ctx, 1, "debian-12-mini.iso", sha,
		"debian_netboot", "debian", "12.8", "bookworm", "amd64", "netboot",
		"Debian 12.8 (bookworm)", agent.LinuxSourceMeta{KernelPath: "linux", InitrdPath: "initrd.gz"},
	)
	if err != nil {
		t.Fatalf("CreateLinuxSource on fresh control.sql failed: %v", err)
	}
	if profile.Kind != BootProfileLinuxISO || profile.LinuxSourceID <= 0 {
		t.Fatalf("unexpected boot profile: %+v", profile)
	}
}
