package control

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestDriverCompareDeleteAllowsLargeBatchAndReturnsJSONErrors(t *testing.T) {
	store := &authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Language: "ru", Enabled: true}}
	handler := (&Server{Store: store}).Handler()
	csrf := CSRFToken("test-token")

	// Build a batch of 150 items (> 20 KiB) so it exceeds the default 16 KiB form limit.
	var bodyReq driverCompareDeleteRequest
	for i := 0; i < 150; i++ {
		bodyReq.Items = append(bodyReq.Items, struct {
			Scope      string `json:"scope"`
			DeleteMode string `json:"delete_mode,omitempty"`
			PackID     int64  `json:"pack_id,omitempty"`
			EntryName  string `json:"entry_name,omitempty"`
			INFPath    string `json:"inf_path,omitempty"`
			PkgSHA256  string `json:"pkg_sha256,omitempty"`
		}{
			Scope:      "os",
			DeleteMode: "inf",
			PackID:     0, // skipped after JSON decode so we test middleware + decode without agent
			EntryName:  fmt.Sprintf("Sys-devices-folder-%03d", i),
			INFPath:    fmt.Sprintf("Sys-devices-folder-%03d/very_long_driver_subdir_%03d/IntcSdwBus_%03d.inf", i, i, i),
		})
	}
	payload, err := json.Marshal(bodyReq)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if len(payload) <= 16<<10 {
		t.Fatalf("test payload too small (%d bytes), want > 16 KiB", len(payload))
	}

	// 1. Large JSON batch with valid X-CSRF-Token must pass middleware and reach handler.
	req := httptest.NewRequest(http.MethodPost, "/drivers/compare/delete", bytes.NewReader(payload))
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("large batch status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var delResp driverCompareDeleteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &delResp); err != nil {
		t.Fatalf("response is not valid JSON: %v (%q)", err, rec.Body.String())
	}

	// 2. Invalid CSRF with Accept: application/json must return JSON 403, not plain text.
	badCSRF := httptest.NewRequest(http.MethodPost, "/drivers/compare/delete", bytes.NewReader(payload))
	badCSRF.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	badCSRF.Header.Set("Content-Type", "application/json")
	badCSRF.Header.Set("Accept", "application/json")
	badCSRF.Header.Set("X-CSRF-Token", "wrong-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, badCSRF)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bad csrf status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	var errResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("403 response must be valid JSON: %v (%q)", err, rec.Body.String())
	}
	detail, _ := errResp["detail"].(string)
	if !strings.Contains(detail, "токен") {
		t.Fatalf("unexpected 403 error detail: %v", errResp)
	}

	// 3. Oversized form (> 1 MiB) must return JSON 413, not 403 CSRF.
	hugeForm := "csrf=" + csrf + "&items=" + strings.Repeat("a", (1<<20)+1024)
	hugeReq := httptest.NewRequest(http.MethodPost, "/drivers/compare/delete", strings.NewReader(hugeForm))
	hugeReq.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	hugeReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	hugeReq.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, hugeReq)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized form status = %d, want 413 (%s)", rec.Code, rec.Body.String())
	}
	errResp = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("413 response must be valid JSON: %v (%q)", err, rec.Body.String())
	}
	if d, _ := errResp["detail"].(string); !strings.Contains(d, "1 МБ") {
		t.Fatalf("unexpected 413 error detail: %v", errResp)
	}
}

func TestCompareDriversVersionFamilies(t *testing.T) {
	base := DriverCompareEntry{Scope: "os", EntryName: "gpu", INFPath: "gpu/iigd_dch.inf", INFSHA256: "abc",
		Class: "Display", Provider: "Intel", DriverVersion: "27.20.100.9664", HardwareIDs: []string{"PCI-A", "PCI-B"}}
	other := base
	other.EntryName, other.INFPath, other.INFSHA256 = "extensions", "extensions/iigd_ext.inf", "def"
	other.HardwareIDs = []string{"pci-b"}
	other.DriverVersion = "28.0.0.1"
	const id = "{12345678-1234-4321-8765-123456789ABC}"
	for _, tc := range []struct {
		name                                 string
		class, provider, version, ext1, ext2 string
		want                                 int
	}{
		{"display and extension", "Extension", "Intel", base.DriverVersion, "", id, 0},
		{"different classes", "System", "Intel", other.DriverVersion, "", "", 0},
		{"different providers", "Display", "Other", other.DriverVersion, "", "", 0},
		{"same version", "Display", "Intel", base.DriverVersion, "", "", 0},
		{"missing version", "Display", "Intel", "", "", "", 0},
		{"invalid version", "Display", "Intel", "%Missing%", "", "", 0},
		{"equivalent version", "Display", "Intel", "27.20.0100.9664", "", "", 0},
		{"same driver", " display ", "INTEL", other.DriverVersion, "", "", 1},
		{"missing extension id", "Extension", "Intel", other.DriverVersion, id, "", 0},
		{"different extensions", "Extension", "Intel", other.DriverVersion, id, "{22345678-1234-4321-8765-123456789ABC}", 0},
		{"same extension", "Extension", "Intel", other.DriverVersion, id, strings.ToLower(id), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := base, other
			b.DriverDate = "2025-01-01"
			b.Class, b.Provider, b.DriverVersion = tc.class, tc.provider, tc.version
			if tc.ext1 != "" {
				a.Class = "Extension"
			}
			a.ExtensionID, b.ExtensionID = tc.ext1, tc.ext2
			for _, scope := range []string{"os", "winpe"} {
				a.Scope, b.Scope = scope, scope
				a.PkgSHA256, b.PkgSHA256 = "pkg1", "pkg2"
				if got := CompareDrivers([]DriverCompareEntry{a, b}); got.Summary.HWIDGroups != tc.want {
					t.Fatalf("%s got %d version groups, want %d", scope, got.Summary.HWIDGroups, tc.want)
				}
			}
		})
	}
	unrelated := other
	unrelated.Class, unrelated.INFPath, unrelated.INFSHA256 = "Extension", "extensions/extra.inf", "ghi"
	got := CompareDrivers([]DriverCompareEntry{base, other, unrelated})
	if len(got.Groups) != 1 || len(got.Groups[0].Items) != 2 || got.Groups[0].Key != "PCI-B" {
		t.Fatalf("unexpected mixed groups: %+v", got.Groups)
	}
}
