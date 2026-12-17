package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	minMemtestBinaryBytes = 32 << 10
	maxMemtestBinaryBytes = 2 << 20
)

// MemtestISOInspection holds the extracted hybrid x86_64 Memtest86+ binary
// (simultaneously a PE32+ EFI Application and a Linux x86 bzImage).
type MemtestISOInspection struct {
	SHA256 string `json:"sha256,omitempty"`
	Binary []byte `json:"binary,omitempty"`
}

type memtestDetected struct {
	Version string
	SHA256  string
	Binary  []byte
}

var memtestVersionRe = regexp.MustCompile(`Memtest86\+\s+v?([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)

func inspectMountedMemtestISO(mountRoot string) (memtestDetected, error) {
	// Candidate 1: GRUB hybrid ISO (mt86plus_X.XX_64.grub.iso) -> /boot/memtest + /boot/grub/grub.cfg
	if grubCfg, ok := findMountedISOFile(mountRoot, "boot/grub/grub.cfg"); ok && grubCfg != "" {
		if binPath, ok := findMountedISOFile(mountRoot, "boot/memtest"); ok {
			if det, err := parseMemtestBinaryFile(binPath); err == nil {
				return det, nil
			}
		}
	}
	// Candidate 2: Standard official ISO (mt86plus_X.XX_64.iso) -> /EFI/BOOT/bootx64.efi + /boot/floppy.img
	if floppy, ok := findMountedISOFile(mountRoot, "boot/floppy.img"); ok && floppy != "" {
		if binPath, ok := findMountedISOFile(mountRoot, "EFI/BOOT/bootx64.efi"); ok {
			if det, err := parseMemtestBinaryFile(binPath); err == nil {
				return det, nil
			}
		}
	}
	return memtestDetected{}, errUnsupportedISO
}

// findMountedISOFile resolves a slash-separated path under mountRoot
// case-insensitively without following symlinks.
func findMountedISOFile(mountRoot, rel string) (string, bool) {
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	cur := mountRoot
	for i, part := range parts {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return "", false
		}
		matched := ""
		for _, e := range entries {
			if strings.EqualFold(e.Name(), part) {
				matched = e.Name()
				break
			}
		}
		if matched == "" {
			return "", false
		}
		next := filepath.Join(cur, matched)
		info, err := os.Lstat(next)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", false
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return "", false
			}
		} else {
			if !info.Mode().IsRegular() {
				return "", false
			}
		}
		cur = next
	}
	return cur, true
}

func parseMemtestBinaryFile(path string) (memtestDetected, error) {
	f, err := os.Open(path)
	if err != nil {
		return memtestDetected{}, errUnsupportedISO
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxMemtestBinaryBytes+1))
	if err != nil {
		return memtestDetected{}, errUnsupportedISO
	}
	return parseMemtestBinary(data)
}

func parseMemtestBinary(data []byte) (memtestDetected, error) {
	if len(data) < minMemtestBinaryBytes || len(data) > maxMemtestBinaryBytes {
		return memtestDetected{}, errUnsupportedISO
	}
	if !isMemtestHybridPE64AndBzImage(data) {
		return memtestDetected{}, errUnsupportedISO
	}
	if !bytes.Contains(data, []byte("Memtest86+")) {
		return memtestDetected{}, errUnsupportedISO
	}
	version := ""
	if m := memtestVersionRe.FindSubmatch(data); len(m) == 2 {
		version = string(m[1])
	}
	sum := sha256.Sum256(data)
	return memtestDetected{
		Version: version,
		SHA256:  hex.EncodeToString(sum[:]),
		Binary:  data,
	}, nil
}

func isMemtestHybridPE64AndBzImage(data []byte) bool {
	// Linux x86 bzImage header magic "HdrS" at offset 0x202.
	if len(data) < 0x206 || string(data[0x202:0x206]) != "HdrS" {
		return false
	}
	// DOS MZ header + e_lfanew at 0x3C.
	if data[0] != 'M' || data[1] != 'Z' {
		return false
	}
	peOff := int(binary.LittleEndian.Uint32(data[0x3c:0x40]))
	// PE signature (4) + COFF header (20) + OptionalHeader up to Subsystem (offset 68..70).
	if peOff < 0x40 || peOff+24+70 > len(data) {
		return false
	}
	if string(data[peOff:peOff+4]) != "PE\x00\x00" {
		return false
	}
	machine := binary.LittleEndian.Uint16(data[peOff+4 : peOff+6])
	if machine != 0x8664 { // IMAGE_FILE_MACHINE_AMD64
		return false
	}
	optOff := peOff + 24
	magic := binary.LittleEndian.Uint16(data[optOff : optOff+2])
	if magic != 0x20b { // PE32+
		return false
	}
	subsystem := binary.LittleEndian.Uint16(data[optOff+68 : optOff+70])
	if subsystem != 10 { // IMAGE_SUBSYSTEM_EFI_APPLICATION
		return false
	}
	return true
}

func formatMemtestSummary(version string) string {
	if version != "" {
		return fmt.Sprintf("Memtest86+ %s (x64)", version)
	}
	return "Memtest86+ (x64)"
}

func isUnsupportedErr(err error) bool {
	return errors.Is(err, errUnsupportedISO)
}
