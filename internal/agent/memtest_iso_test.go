package agent

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func makeSyntheticMemtestBinary(t *testing.T, size int, versionMarker string) []byte {
	t.Helper()
	if size < 0x400 {
		t.Fatalf("size too small: %d", size)
	}
	buf := make([]byte, size)
	// DOS MZ header.
	buf[0] = 'M'
	buf[1] = 'Z'
	const peOff = 0x80
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peOff)
	// PE32+ header.
	copy(buf[peOff:peOff+4], "PE\x00\x00")
	binary.LittleEndian.PutUint16(buf[peOff+4:peOff+6], 0x8664)       // AMD64
	binary.LittleEndian.PutUint16(buf[peOff+24:peOff+26], 0x20b)      // PE32+
	binary.LittleEndian.PutUint16(buf[peOff+24+68:peOff+24+70], 10)   // EFI Application
	// Linux bzImage magic at 0x202.
	copy(buf[0x202:0x206], "HdrS")
	// Version string.
	if versionMarker != "" {
		copy(buf[0x300:], versionMarker)
	}
	return buf
}

func TestInspectMountedMemtestISO_StandardISO(t *testing.T) {
	root := t.TempDir()
	bin := makeSyntheticMemtestBinary(t, 40<<10, "Memtest86+ v7.20")
	if err := os.MkdirAll(filepath.Join(root, "EFI", "BOOT"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "boot"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "EFI", "BOOT", "bootx64.efi"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "boot", "floppy.img"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := inspectMountedMemtestISO(root)
	if err != nil {
		t.Fatalf("inspectMountedMemtestISO: %v", err)
	}
	if got.Version != "7.20" {
		t.Fatalf("version = %q, want 7.20", got.Version)
	}
	wantSum := sha256.Sum256(bin)
	if got.SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("sha256 mismatch")
	}
	if len(got.Binary) != len(bin) {
		t.Fatalf("binary len = %d, want %d", len(got.Binary), len(bin))
	}
}

func TestInspectMountedMemtestISO_GrubISO(t *testing.T) {
	root := t.TempDir()
	bin := makeSyntheticMemtestBinary(t, 48<<10, "Memtest86+ 8.00")
	if err := os.MkdirAll(filepath.Join(root, "boot", "grub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "boot", "grub", "grub.cfg"), []byte("linux /boot/memtest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "boot", "memtest"), bin, 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := inspectMountedMemtestISO(root)
	if err != nil {
		t.Fatalf("inspectMountedMemtestISO: %v", err)
	}
	if got.Version != "8.00" {
		t.Fatalf("version = %q, want 8.00", got.Version)
	}
	if formatMemtestSummary(got.Version) != "Memtest86+ 8.00 (x64)" {
		t.Fatalf("summary = %q", formatMemtestSummary(got.Version))
	}
}

func TestInspectMountedMemtestISO_RejectsInvalid(t *testing.T) {
	cases := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"missing HdrS", func(b []byte) []byte { copy(b[0x202:0x206], "NOPE"); return b }},
		{"missing marker", func(b []byte) []byte { copy(b[0x300:0x320], make([]byte, 0x20)); return b }},
		{"too small", func(b []byte) []byte { return b[:16<<10] }},
		{"wrong subsystem", func(b []byte) []byte { binary.LittleEndian.PutUint16(b[0x80+24+68:0x80+24+70], 3); return b }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			bin := tc.mutate(makeSyntheticMemtestBinary(t, 40<<10, "Memtest86+ v7.20"))
			_ = os.MkdirAll(filepath.Join(root, "EFI", "BOOT"), 0o755)
			_ = os.MkdirAll(filepath.Join(root, "boot"), 0o755)
			_ = os.WriteFile(filepath.Join(root, "EFI", "BOOT", "bootx64.efi"), bin, 0o644)
			_ = os.WriteFile(filepath.Join(root, "boot", "floppy.img"), make([]byte, 1024), 0o644)
			_, err := inspectMountedMemtestISO(root)
			if !errors.Is(err, errUnsupportedISO) {
				t.Fatalf("expected errUnsupportedISO, got %v", err)
			}
		})
	}
}
