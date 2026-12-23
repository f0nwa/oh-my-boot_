package boot

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	DefaultLinuxRepoRoot = "/mnt/omb-linux"
	MaxLinuxShimBytes    = 16 << 20 // 16 MiB safety cap
)

// LinuxShimInfo describes a staged (signed) UEFI shim for a Linux source.
type LinuxShimInfo struct {
	SourceID int64  `json:"source_id"`
	ISOSha   string `json:"iso_sha256"`
	ShimSha  string `json:"shim_sha256"`
}

func parseLinuxAssetPath(name string) (sourceID int64, digest, file string, ok bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "linux" {
		return 0, "", "", false
	}
	if !canonicalPositiveID(parts[1]) || !validSHA256(parts[2]) {
		return 0, "", "", false
	}
	switch parts[3] {
	case "vmlinuz", "initrd", "bootx64.efi":
	default:
		return 0, "", "", false
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || id <= 0 {
		return 0, "", "", false
	}
	return id, parts[2], parts[3], true
}

func parseLinuxRepoAssetPath(name string) (sourceID int64, digest, relPath string, ok bool) {
	if !strings.HasPrefix(name, "linux-repo/") {
		return 0, "", "", false
	}
	rest := strings.TrimPrefix(name, "linux-repo/")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 || !canonicalPositiveID(parts[0]) || !validSHA256(parts[1]) || parts[2] == "" {
		return 0, "", "", false
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id <= 0 {
		return 0, "", "", false
	}
	clean := filepath.ToSlash(filepath.Clean("/" + parts[2]))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "..") || strings.Contains(clean, "\\") {
		return 0, "", "", false
	}
	return id, parts[1], clean, true
}

// StageLinuxShim atomically writes linux-shim/<sourceID>/<isoSha>/bootx64.efi
// under the Boot asset root.
func (a *AutoinstallAssets) StageLinuxShim(sourceID int64, isoSha string, shim []byte) (LinuxShimInfo, error) {
	if sourceID <= 0 || !validSHA256(isoSha) {
		return LinuxShimInfo{}, fmt.Errorf("invalid linux source ID or SHA-256")
	}
	if len(shim) < 1024 || len(shim) > MaxLinuxShimBytes {
		return LinuxShimInfo{}, fmt.Errorf("linux shim size is invalid")
	}
	parts := []string{"linux-shim", strconv.FormatInt(sourceID, 10), isoSha}
	parent, err := openAutoinstallDirectory(a.root, parts[:2], true)
	if err != nil {
		return LinuxShimInfo{}, err
	}
	defer parent.Close()

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return LinuxShimInfo{}, err
	}
	tempName := ".stage-" + hex.EncodeToString(random[:])
	if err := unix.Mkdirat(int(parent.Fd()), tempName, 0o700); err != nil {
		return LinuxShimInfo{}, err
	}
	temp, err := openAutoinstallChildDirectory(parent, tempName)
	if err != nil {
		_ = unix.Unlinkat(int(parent.Fd()), tempName, unix.AT_REMOVEDIR)
		return LinuxShimInfo{}, err
	}
	published := false
	defer func() {
		if !published {
			_ = unix.Unlinkat(int(temp.Fd()), "bootx64.efi", 0)
		}
		_ = temp.Close()
		if !published {
			_ = unix.Unlinkat(int(parent.Fd()), tempName, unix.AT_REMOVEDIR)
		}
	}()
	if err := writeAutoinstallFile(temp, "bootx64.efi", shim); err != nil {
		return LinuxShimInfo{}, err
	}
	if err := unix.Fchmod(int(temp.Fd()), 0o755); err != nil {
		return LinuxShimInfo{}, err
	}
	if err := a.syncDirectory(temp); err != nil {
		return LinuxShimInfo{}, err
	}
	// Replace any existing directory for this sha atomically or overwrite file in place.
	if err := unix.Renameat(int(parent.Fd()), tempName, int(parent.Fd()), isoSha); err != nil {
		if existing, openErr := openAutoinstallChildDirectory(parent, isoSha); openErr == nil {
			defer existing.Close()
			if wErr := writeAutoinstallFile(existing, "bootx64.efi", shim); wErr != nil {
				return LinuxShimInfo{}, wErr
			}
			_ = a.syncDirectory(existing)
		} else if !errors.Is(err, os.ErrExist) {
			return LinuxShimInfo{}, err
		}
	} else {
		published = true
	}
	_ = a.syncDirectory(parent)
	sum := sha256.Sum256(shim)
	return LinuxShimInfo{
		SourceID: sourceID,
		ISOSha:   isoSha,
		ShimSha:  hex.EncodeToString(sum[:]),
	}, nil
}

// resolveLinuxAssetFile opens vmlinuz, initrd, or bootx64.efi from assetsDir.
// For bootx64.efi it prefers the signed copy in linux-shim/ over the raw copy in linux-sources/.
func resolveLinuxAssetFile(assetsDir string, sourceID int64, digest, file string) (*os.File, error) {
	idStr := strconv.FormatInt(sourceID, 10)
	var candidates []string
	if file == "bootx64.efi" {
		candidates = append(candidates,
			filepath.Join(assetsDir, "linux-shim", idStr, digest, file),
			filepath.Join(assetsDir, "linux-sources", idStr, digest, file),
		)
	} else {
		candidates = append(candidates,
			filepath.Join(assetsDir, "linux-sources", idStr, digest, file),
		)
	}
	for _, p := range candidates {
		f, err := os.Open(p)
		if err == nil {
			return f, nil
		}
	}
	return nil, os.ErrNotExist
}

// resolveLinuxRepoFile safely opens a regular file inside <repoRoot>/<sourceID>/<relPath>,
// rejecting any path traversal or symlink escaping the mount root.
func resolveLinuxRepoFile(repoRoot string, sourceID int64, relPath string) (*os.File, error) {
	if repoRoot == "" {
		repoRoot = DefaultLinuxRepoRoot
	}
	baseDir := filepath.Join(repoRoot, strconv.FormatInt(sourceID, 10))
	resolvedBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return nil, os.ErrNotExist
	}
	candidate := filepath.Join(resolvedBase, filepath.FromSlash(relPath))
	resolvedTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return nil, os.ErrNotExist
	}
	rel, err := filepath.Rel(resolvedBase, resolvedTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(resolvedTarget)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}
