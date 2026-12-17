package boot

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	MinMemtestAssetBytes = 32 << 10
	MaxMemtestAssetBytes = 2560 << 10 // 2.5 MiB (allows PE Authenticode signature overhead on top of 2 MiB max binary)
	MaxMemtestPutBody    = 8 << 20    // base64-encoded JSON body for bin + efi
)

// MemtestAssetInfo describes a staged BIOS+UEFI Memtest86+ pair.
type MemtestAssetInfo struct {
	Digest    string `json:"digest"`
	BinSHA256 string `json:"bin_sha256"`
	EFISHA256 string `json:"efi_sha256"`
}

// MemtestAssetDigest returns the canonical digest identifying a (bin, efi) pair.
func MemtestAssetDigest(bin, efi []byte) string {
	h := sha256.New()
	_, _ = h.Write(bin)
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(efi)
	return hex.EncodeToString(h.Sum(nil))
}

func validMemtestAsset(name string) bool {
	parts := strings.Split(name, "/")
	return len(parts) == 4 &&
		parts[0] == "memtest" &&
		canonicalPositiveID(parts[1]) &&
		validSHA256(parts[2]) &&
		(parts[3] == "memtest64.bin" || parts[3] == "memtest64.efi")
}

func memtestParts(sourceID int64, digest string) ([]string, error) {
	if sourceID <= 0 || !validSHA256(digest) {
		return nil, fmt.Errorf("invalid memtest source ID or SHA-256")
	}
	return []string{"memtest", strconv.FormatInt(sourceID, 10), digest}, nil
}

// StageMemtest atomically writes memtest/<sourceID>/<digest>/memtest64.{bin,efi}
// under the Boot asset root and verifies both files.
func (a *AutoinstallAssets) StageMemtest(sourceID int64, digest string, bin, efi []byte) (MemtestAssetInfo, error) {
	parts, err := memtestParts(sourceID, digest)
	if err != nil {
		return MemtestAssetInfo{}, err
	}
	if len(bin) < MinMemtestAssetBytes || len(bin) > MaxMemtestAssetBytes {
		return MemtestAssetInfo{}, fmt.Errorf("memtest64.bin size is invalid")
	}
	if len(efi) < MinMemtestAssetBytes || len(efi) > MaxMemtestAssetBytes {
		return MemtestAssetInfo{}, fmt.Errorf("memtest64.efi size is invalid")
	}
	if MemtestAssetDigest(bin, efi) != digest {
		return MemtestAssetInfo{}, fmt.Errorf("memtest asset digest mismatch")
	}
	parent, err := openAutoinstallDirectory(a.root, parts[:2], true)
	if err != nil {
		return MemtestAssetInfo{}, err
	}
	defer parent.Close()

	if existing, err := openAutoinstallChildDirectory(parent, digest); err == nil {
		existing.Close()
		return a.checkMemtest(sourceID, digest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return MemtestAssetInfo{}, err
	}

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return MemtestAssetInfo{}, err
	}
	tempName := ".stage-" + hex.EncodeToString(random[:])
	if err := unix.Mkdirat(int(parent.Fd()), tempName, 0o700); err != nil {
		return MemtestAssetInfo{}, err
	}
	temp, err := openAutoinstallChildDirectory(parent, tempName)
	if err != nil {
		_ = unix.Unlinkat(int(parent.Fd()), tempName, unix.AT_REMOVEDIR)
		return MemtestAssetInfo{}, err
	}
	published := false
	defer func() {
		if !published {
			_ = unix.Unlinkat(int(temp.Fd()), "memtest64.bin", 0)
			_ = unix.Unlinkat(int(temp.Fd()), "memtest64.efi", 0)
		}
		_ = temp.Close()
		if !published {
			_ = unix.Unlinkat(int(parent.Fd()), tempName, unix.AT_REMOVEDIR)
		}
	}()
	if err := writeAutoinstallFile(temp, "memtest64.bin", bin); err != nil {
		return MemtestAssetInfo{}, err
	}
	if err := writeAutoinstallFile(temp, "memtest64.efi", efi); err != nil {
		return MemtestAssetInfo{}, err
	}
	if err := unix.Fchmod(int(temp.Fd()), 0o755); err != nil {
		return MemtestAssetInfo{}, err
	}
	if err := a.syncDirectory(temp); err != nil {
		return MemtestAssetInfo{}, err
	}
	if err := unix.Renameat(int(parent.Fd()), tempName, int(parent.Fd()), digest); err != nil {
		info, checkErr := a.checkMemtest(sourceID, digest)
		if checkErr != nil {
			return MemtestAssetInfo{}, fmt.Errorf("publish memtest pair (%v): %w", err, checkErr)
		}
		return info, nil
	}
	published = true
	if err := a.syncDirectory(parent); err != nil {
		return MemtestAssetInfo{}, err
	}
	return MemtestAssetInfo{
		Digest:    digest,
		BinSHA256: assetDigest(bin),
		EFISHA256: assetDigest(efi),
	}, nil
}

func (a *AutoinstallAssets) checkMemtest(sourceID int64, digest string) (MemtestAssetInfo, error) {
	parts, err := memtestParts(sourceID, digest)
	if err != nil {
		return MemtestAssetInfo{}, err
	}
	dir, err := openAutoinstallDirectory(a.root, parts, false)
	if err != nil {
		return MemtestAssetInfo{}, err
	}
	defer dir.Close()
	binData, err := readAutoinstallFile(dir, "memtest64.bin", MaxMemtestAssetBytes)
	if err != nil {
		return MemtestAssetInfo{}, err
	}
	efiData, err := readAutoinstallFile(dir, "memtest64.efi", MaxMemtestAssetBytes)
	if err != nil {
		return MemtestAssetInfo{}, err
	}
	if MemtestAssetDigest(binData, efiData) != digest {
		return MemtestAssetInfo{}, fmt.Errorf("stored memtest asset digest mismatch")
	}
	return MemtestAssetInfo{
		Digest:    digest,
		BinSHA256: assetDigest(binData),
		EFISHA256: assetDigest(efiData),
	}, nil
}
