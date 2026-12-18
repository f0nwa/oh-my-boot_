package drivers

import (
	"archive/zip"
	"bytes"
	"errors"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testZIP(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for name, content := range entries {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const testINF = `[Version]
Signature="$Windows NT$"
Class=Net
CatalogFile=net.cat
[Manufacturer]
%Vendor%=Models,NTamd64
[Models.NTamd64]
%Device%=Install,PCI\VEN_1AF4&DEV_1000
[Install]
CopyFiles=net.sys
`

func TestExtractCanonicalPackage(t *testing.T) {
	a := testZIP(t, map[string]string{"selected/net/driver.inf": testINF, "selected/net/net.cat": "cat", "selected/net/net.sys": "sys"})
	b := testZIP(t, map[string]string{"net.sys": "sys", "driver.inf": testINF, "net.cat": "cat"})
	left, err := ExtractZIP(bytes.NewReader(a), int64(len(a)), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	right, err := InspectZIP(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	if left.SHA256 != right.SHA256 {
		t.Fatalf("canonical hash differs: %s != %s", left.SHA256, right.SHA256)
	}
	if len(left.INFs) != 1 || left.INFs[0].Architecture != "amd64" || left.INFs[0].Class != "Net" {
		t.Fatalf("wrong INF metadata: %+v", left.INFs)
	}
	if len(left.INFs[0].HardwareIDs) != 1 || left.INFs[0].HardwareIDs[0] != `PCI\VEN_1AF4&DEV_1000` {
		t.Fatalf("wrong hardware IDs: %+v", left.INFs[0].HardwareIDs)
	}
}

func TestInspectINFClassWithSpaces(t *testing.T) {
	archive := testZIP(t, map[string]string{
		"netkvm.inf": strings.Replace(testINF, "Class=Net", "Class = Net", 1),
		"net.cat":    "cat",
		"net.sys":    "sys",
	})
	inventory, err := InspectZIP(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	if got := inventory.INFs[0].Class; got != "Net" {
		t.Fatalf("driver class = %q, want Net", got)
	}
}

func TestExtractRejectsUnsafePaths(t *testing.T) {
	for _, name := range []string{"../driver.inf", "/driver.inf", "C:/driver.inf", "foo\\driver.inf", "a/./driver.inf", "a//driver.inf"} {
		t.Run(name, func(t *testing.T) {
			archive := testZIP(t, map[string]string{name: testINF})
			_, err := InspectZIP(bytes.NewReader(archive), int64(len(archive)))
			if err == nil {
				t.Fatal("accepted unsafe path")
			}
		})
	}
}

func TestExtractRejectsCaseCollision(t *testing.T) {
	archive := testZIP(t, map[string]string{"Driver.inf": testINF, "driver.INF": testINF})
	if _, err := InspectZIP(bytes.NewReader(archive), int64(len(archive))); err == nil {
		t.Fatal("accepted case collision")
	}
}

func TestExtractRejectsSymlink(t *testing.T) {
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	header := &zip.FileHeader{Name: "driver.inf"}
	header.SetMode(os.ModeSymlink | 0777)
	f, err := w.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("target")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectZIP(bytes.NewReader(out.Bytes()), int64(out.Len())); err == nil {
		t.Fatal("accepted symlink")
	}
}

func TestExtractRejectsDeclaredExpansionBomb(t *testing.T) {
	archive := testZIP(t, map[string]string{"driver.inf": testINF})
	central := bytes.Index(archive, []byte{'P', 'K', 1, 2})
	if central < 0 {
		t.Fatal("central directory missing")
	}
	binary.LittleEndian.PutUint32(archive[central+24:], uint32(MaxExtractedBytes+1))
	if _, err := InspectZIP(bytes.NewReader(archive), int64(len(archive))); err == nil {
		t.Fatal("accepted excessive declared size")
	}
}

func TestExtractRejectsMissingReferencedFile(t *testing.T) {
	archive := testZIP(t, map[string]string{"driver.inf": testINF, "net.cat": "cat"})
	if _, err := InspectZIP(bytes.NewReader(archive), int64(len(archive))); err == nil {
		t.Fatal("accepted missing SYS")
	}
}

func TestExtractRejectsNoINF(t *testing.T) {
	archive := testZIP(t, map[string]string{"driver.sys": "sys"})
	if _, err := InspectZIP(bytes.NewReader(archive), int64(len(archive))); err == nil {
		t.Fatal("accepted package without INF")
	}
}

func TestExtractCleansPartialOutput(t *testing.T) {
	archive := testZIP(t, map[string]string{"driver.inf": testINF, "net.cat": "cat"})
	dest := t.TempDir()
	if _, err := ExtractZIP(bytes.NewReader(archive), int64(len(archive)), dest); err == nil {
		t.Fatal("accepted missing SYS")
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("partial extraction remains: %v", entries)
	}
}

func TestExtractRejectsExcessiveDepth(t *testing.T) {
	path := strings.Repeat("x/", MaxPathComponents) + "driver.inf"
	archive := testZIP(t, map[string]string{path: testINF})
	if _, err := InspectZIP(bytes.NewReader(archive), int64(len(archive))); err == nil {
		t.Fatal("accepted deep path")
	}
}

func TestExtractFilesHavePrivatePermissions(t *testing.T) {
	// Use a minimal INF without external file references.
	archive := testZIP(t, map[string]string{"driver.inf": "[Version]\nClass=Net\n[Models.NTamd64]\n"})
	dest := t.TempDir()
	_, err := ExtractZIP(bytes.NewReader(archive), int64(len(archive)), dest)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dest, "driver.inf"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v", info.Mode())
	}
}

func TestInspectZIPRejectsSpoofedLargeINF(t *testing.T) {
	// Build a ZIP with a 5 MiB .inf (compresses tiny), then spoof its declared
	// uncompressed size in both local and central headers to 100 bytes.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "big.inf", Method: zip.Deflate})
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("A"), int(maxINFBytes)+(1<<20))
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	// Spoof the Central Directory header's UncompressedSize (offset +24 from PK\x01\x02)
	// to a small value well under maxINFBytes (4 MiB).
	cdSig := []byte{'P', 'K', 1, 2}
	idx := bytes.LastIndex(raw, cdSig)
	if idx < 0 || idx+28 > len(raw) {
		t.Fatal("central directory header not found")
	}
	raw[idx+24] = 0x00
	raw[idx+25] = 0x40 // 16384 bytes
	raw[idx+26] = 0
	raw[idx+27] = 0

	_, err = InspectZIP(bytes.NewReader(raw), int64(len(raw)))
	if err == nil {
		t.Fatal("InspectZIP with spoofed large INF succeeded, want error")
	}
	if !strings.Contains(err.Error(), "INF is too large") && !errors.Is(err, zip.ErrFormat) {
		t.Fatalf("InspectZIP with spoofed large INF = %v, want 'INF is too large' or zip.ErrFormat", err)
	}
}

func TestInspectZIPRejectsExcessiveTotalINFMemory(t *testing.T) {
	// 5 stored .inf files of 3.5 MiB each (each < 4 MiB, total 17.5 MiB > 16 MiB).
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	chunk := bytes.Repeat([]byte(";comment\n"), (3584<<10)/9)
	for i := 0; i < 5; i++ {
		w, err := zw.CreateHeader(&zip.FileHeader{
			Name:   "drv" + string(rune('a'+i)) + ".inf",
			Method: zip.Store,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := InspectZIP(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err == nil || !strings.Contains(err.Error(), "INF total size exceeds limit") {
		t.Fatalf("InspectZIP total INF limit = %v, want 'INF total size exceeds limit'", err)
	}
}

func TestInspectZIPRejectsHighCompressionRatio(t *testing.T) {
	// 2 MiB of zeros deflated compresses to ~2 KiB (> 100x ratio).
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "bomb.sys", Method: zip.Deflate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(make([]byte, 2<<20)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = InspectZIP(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err == nil || !strings.Contains(err.Error(), "compression ratio exceeds limit") {
		t.Fatalf("InspectZIP high compression ratio = %v, want 'compression ratio exceeds limit'", err)
	}
}

func TestParseINFExtractsDriverVerProviderAndExtendedHardwareIDs(t *testing.T) {
	raw := `[Version]
Signature="$WINDOWS NT$"
Class=Net
Provider=%INTEL%
DriverVer = 05/14/2025, 23.100.0.4

[Intel.NTamd64]
%DEV1%=Inst, PCI\VEN_8086&DEV_51F0
%DEV2%=Inst, HDAUDIO\FUNC_01&VEN_10EC&DEV_0257
%DEV3%=Inst, ACPI\INT3400

[Strings]
INTEL = "Intel Corporation"
`
	inf, _ := ParseINF("Netwtw6e.INF", []byte(raw))
	if inf.DriverDate != "2025-05-14" {
		t.Fatalf("DriverDate = %q, want 2025-05-14", inf.DriverDate)
	}
	if inf.DriverVersion != "23.100.0.4" {
		t.Fatalf("DriverVersion = %q, want 23.100.0.4", inf.DriverVersion)
	}
	if inf.Provider != "Intel Corporation" {
		t.Fatalf("Provider = %q, want Intel Corporation", inf.Provider)
	}
	if len(inf.SHA256) != 64 {
		t.Fatalf("SHA256 = %q, want 64 hex chars", inf.SHA256)
	}
	wantIDs := []string{`ACPI\INT3400`, `HDAUDIO\FUNC_01&VEN_10EC&DEV_0257`, `PCI\VEN_8086&DEV_51F0`}
	if len(inf.HardwareIDs) != len(wantIDs) {
		t.Fatalf("HardwareIDs = %v, want %v", inf.HardwareIDs, wantIDs)
	}
	for i := range wantIDs {
		if inf.HardwareIDs[i] != wantIDs[i] {
			t.Fatalf("HardwareIDs[%d] = %q, want %q", i, inf.HardwareIDs[i], wantIDs[i])
		}
	}
	if CompareDriverVersions("2025-05-14", "23.100.0.4", "2023-09-04", "22.250.1.2") <= 0 {
		t.Fatal("expected 2025 driver to be newer than 2023")
	}
	if CompareDriverVersions("2025-05-14", "23.100.0.10", "2025-05-14", "23.100.0.4") <= 0 {
		t.Fatal("expected numeric version 23.100.0.10 > 23.100.0.4")
	}
}
