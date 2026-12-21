package control

import (
	"testing"
	"time"
)

func TestCompareDriversExactSHAAndHardwareIDRanking(t *testing.T) {
	tOld := time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	entries := []DriverCompareEntry{
		// Exact duplicate by ContentSHA256 across two OS packs
		{
			ID: "os:1:Chipset:Chipset/a.inf", Scope: "os", PackID: 1, PackTitle: "_common", IsCommon: true,
			EntryName: "Chipset", INFPath: "Chipset/a.inf", INFSHA256: "aaa", ContentSHA256: "samecontent",
			Class: "System", Provider: "Intel", DriverDate: "2024-02-21", DriverVersion: "10.1.19600.8418",
			FileModTime: tOld, UploadedAt: tNew, HardwareIDs: []string{`PCI\VEN_8086&DEV_5182`}, CanDelete: true,
		},
		{
			ID: "os:2:ChipsetCopy:ChipsetCopy/a.inf", Scope: "os", PackID: 2, PackTitle: "Lenovo_T14",
			EntryName: "ChipsetCopy", INFPath: "ChipsetCopy/a.inf", INFSHA256: "aaa", ContentSHA256: "samecontent",
			Class: "System", Provider: "Intel", DriverDate: "2024-02-21", DriverVersion: "10.1.19600.8418",
			FileModTime: tOld, UploadedAt: tOld, HardwareIDs: []string{`PCI\VEN_8086&DEV_5182`}, CanDelete: true,
		},
		// Different versions for the same Hardware ID inside one OS pack
		{
			ID: "os:2:WiFi_old:WiFi_old/net.inf", Scope: "os", PackID: 2, PackTitle: "Lenovo_T14",
			EntryName: "WiFi_old", INFPath: "WiFi_old/net.inf", INFSHA256: "oldinf", ContentSHA256: "oldwifi",
			Class: "Net", Provider: "Intel", DriverDate: "2023-09-04", DriverVersion: "22.250.1.2",
			FileModTime: tOld, UploadedAt: tOld, HardwareIDs: []string{`PCI\VEN_8086&DEV_51F0`, `PCI\VEN_8086&DEV_51F1`}, CanDelete: true,
		},
		{
			ID: "os:2:WiFi_new:WiFi_new/net.inf", Scope: "os", PackID: 2, PackTitle: "Lenovo_T14",
			EntryName: "WiFi_new", INFPath: "WiFi_new/net.inf", INFSHA256: "newinf", ContentSHA256: "newwifi",
			Class: "Net", Provider: "Intel", DriverDate: "2025-05-14", DriverVersion: "23.100.0.4",
			FileModTime: tNew, UploadedAt: tNew, HardwareIDs: []string{`PCI\VEN_8086&DEV_51F0`, `PCI\VEN_8086&DEV_51F1`}, CanDelete: true,
		},
	}

	res := CompareDrivers(entries)
	if res.Summary.TotalGroups != 2 || res.Summary.SHAGroups != 1 || res.Summary.HWIDGroups != 1 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	// SamePack group comes first
	g0 := res.Groups[0]
	if g0.Kind != "hardware_id" || !g0.SamePack || g0.ExtraKeys != 1 {
		t.Fatalf("unexpected first group: %+v", g0)
	}
	if len(g0.Items) != 2 || g0.Items[0].EntryName != "WiFi_new" || g0.Items[0].AgeStatus != "newest" || g0.Items[1].EntryName != "WiFi_old" || g0.Items[1].AgeStatus != "older" {
		t.Fatalf("unexpected ranking in HWID group: %+v", g0.Items)
	}

	g1 := res.Groups[1]
	if g1.Kind != "folder_duplicate" || g1.SamePack {
		t.Fatalf("unexpected second group: %+v", g1)
	}
	if len(g1.Items) != 2 || g1.Items[0].PackTitle != "_common" {
		t.Fatalf("expected _common to be ranked first in SHA group: %+v", g1.Items)
	}

	// Filter search by Hardware ID
	filtered := filterDriverCompareEntries(entries, "DEV_51F0")
	if len(filtered) != 2 {
		t.Fatalf("expected 2 entries matching DEV_51F0, got %d", len(filtered))
	}
}

func TestCompareDriversPartialFolderOverlapKeepsAllINFsAndFolderDiff(t *testing.T) {
	tOld := time.Date(2025, 12, 10, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2025, 12, 18, 10, 0, 0, 0, time.UTC)

	folderAInfs := []string{"vioscsi.inf", "viostor.inf", "netkvm.inf", "balloon.inf"}
	folderBInfs := []string{"vioscsi.inf", "viostor.inf", "netkvm.inf", "vioserial.inf"}

	entries := []DriverCompareEntry{
		// Exact INF match #1: vioscsi.inf
		{
			ID: "os:1:dirA:dirA/vioscsi/vioscsi.inf", Scope: "os", PackID: 1, PackTitle: "QEMU",
			EntryName: "dirA", INFPath: "dirA/vioscsi/vioscsi.inf", INFSHA256: "sha-scsi", ContentSHA256: "content-A",
			Class: "SCSIAdapter", Provider: "Red Hat", DriverDate: "2026-07-22", DriverVersion: "100.103.104.30200",
			FileModTime: tNew, INFCount: 4, INFNames: folderAInfs,
			DeleteKind: "dir", DeleteTarget: "dirA/vioscsi", DeleteFileCount: 4, DeleteSizeBytes: 98000, CanDelete: true,
		},
		{
			ID: "os:1:dirB:dirB/vioscsi/vioscsi.inf", Scope: "os", PackID: 1, PackTitle: "QEMU",
			EntryName: "dirB", INFPath: "dirB/vioscsi/vioscsi.inf", INFSHA256: "sha-scsi", ContentSHA256: "content-B",
			Class: "SCSIAdapter", Provider: "Red Hat", DriverDate: "2026-07-22", DriverVersion: "100.103.104.30200",
			FileModTime: tOld, INFCount: 4, INFNames: folderBInfs,
			DeleteKind: "dir", DeleteTarget: "dirB/vioscsi", DeleteFileCount: 4, DeleteSizeBytes: 98000, CanDelete: true,
		},
		// Exact INF match #2: viostor.inf (must NOT be collapsed with vioscsi.inf!)
		{
			ID: "os:1:dirA:dirA/viostor/viostor.inf", Scope: "os", PackID: 1, PackTitle: "QEMU",
			EntryName: "dirA", INFPath: "dirA/viostor/viostor.inf", INFSHA256: "sha-stor", ContentSHA256: "content-A",
			Class: "SCSIAdapter", Provider: "Red Hat", DriverDate: "2026-07-22", DriverVersion: "100.103.104.30200",
			FileModTime: tNew, INFCount: 4, INFNames: folderAInfs,
			DeleteKind: "dir", DeleteTarget: "dirA/viostor", DeleteFileCount: 4, DeleteSizeBytes: 84000, CanDelete: true,
		},
		{
			ID: "os:1:dirB:dirB/viostor.inf", Scope: "os", PackID: 1, PackTitle: "QEMU",
			EntryName: "dirB", INFPath: "dirB/viostor.inf", INFSHA256: "sha-stor", ContentSHA256: "content-B",
			Class: "SCSIAdapter", Provider: "Red Hat", DriverDate: "2026-07-22", DriverVersion: "100.103.104.30200",
			FileModTime: tOld, INFCount: 4, INFNames: folderBInfs,
			DeleteKind: "file", DeleteTarget: "dirB/viostor.inf", DeleteFileCount: 1, DeleteSizeBytes: 6200, CanDelete: true,
		},
		// Hardware ID overlap (different versions): netkvm.inf
		{
			ID: "os:1:dirA:dirA/netkvm/netkvm.inf", Scope: "os", PackID: 1, PackTitle: "QEMU",
			EntryName: "dirA", INFPath: "dirA/netkvm/netkvm.inf", INFSHA256: "sha-net-new", ContentSHA256: "content-A",
			Class: "Net", Provider: "Red Hat", DriverDate: "2026-07-22", DriverVersion: "100.103.104.30200",
			FileModTime: tNew, INFCount: 4, INFNames: folderAInfs, HardwareIDs: []string{`PCI\VEN_1AF4&DEV_1000`},
			DeleteKind: "dir", DeleteTarget: "dirA/netkvm", DeleteFileCount: 5, DeleteSizeBytes: 112000, CanDelete: true,
		},
		{
			ID: "os:1:dirB:dirB/netkvm/netkvm.inf", Scope: "os", PackID: 1, PackTitle: "QEMU",
			EntryName: "dirB", INFPath: "dirB/netkvm/netkvm.inf", INFSHA256: "sha-net-old", ContentSHA256: "content-B",
			Class: "Net", Provider: "Red Hat", DriverDate: "2025-01-15", DriverVersion: "100.95.104.24800",
			FileModTime: tOld, INFCount: 4, INFNames: folderBInfs, HardwareIDs: []string{`PCI\VEN_1AF4&DEV_1000`},
			DeleteKind: "dir", DeleteTarget: "dirB/netkvm", DeleteFileCount: 5, DeleteSizeBytes: 108000, CanDelete: true,
		},
	}

	res := CompareDrivers(entries)
	if res.Summary.TotalGroups != 3 || res.Summary.SHAGroups != 2 || res.Summary.HWIDGroups != 1 {
		t.Fatalf("expected 3 separate groups (2 sha256 + 1 hwid), got %+v", res.Summary)
	}
	for _, g := range res.Groups {
		if g.DeleteMode != "inf" {
			t.Errorf("group %s (%s): DeleteMode=%q, want inf", g.Kind, g.Key, g.DeleteMode)
		}
		if len(g.Items) != 2 {
			t.Fatalf("group %s: expected 2 items, got %d", g.Key, len(g.Items))
		}
		for _, it := range g.Items {
			switch it.EntryName {
			case "dirA":
				if len(it.UniqueINFs) != 1 || it.UniqueINFs[0] != "balloon.inf" {
					t.Errorf("dirA unique INFs = %v, want [balloon.inf]", it.UniqueINFs)
				}
				if len(it.SharedINFs) != 2 {
					t.Errorf("dirA other shared INFs = %v, want 2", it.SharedINFs)
				}
			case "dirB":
				if len(it.UniqueINFs) != 1 || it.UniqueINFs[0] != "vioserial.inf" {
					t.Errorf("dirB unique INFs = %v, want [vioserial.inf]", it.UniqueINFs)
				}
				if len(it.SharedINFs) != 2 {
					t.Errorf("dirB other shared INFs = %v, want 2", it.SharedINFs)
				}
			}
		}
	}
}
