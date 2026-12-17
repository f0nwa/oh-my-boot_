package control

import (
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
