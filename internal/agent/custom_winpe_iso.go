package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// inspectMountedCustomWinPEISO detects a standalone WinPE ISO (for example,
// Windows ADK MakeWinPEMedia /ISO or a custom WinPE build) that contains
// sources/boot.wim without Windows installer images (install.wim / install.esd).
func inspectMountedCustomWinPEISO(root string) (string, error) {
	wimRel, err := findCustomWinPEBootWIM(root)
	if err != nil {
		return "", err
	}
	// Reject standard Windows installer ISOs so they are never misclassified as
	// custom WinPE if called directly.
	for _, installRel := range []string{"sources/install.wim", "sources/install.esd", "Sources/install.wim", "Sources/install.esd"} {
		if _, statErr := os.Lstat(filepath.Join(root, filepath.FromSlash(installRel))); statErr == nil {
			return "", unsupportedISO("ISO contains Windows installation image %s", installRel)
		}
	}
	return wimRel, nil
}

func findCustomWinPEBootWIM(root string) (string, error) {
	candidates := []string{"sources/boot.wim", "Sources/boot.wim", "SOURCES/BOOT.WIM"}
	var lastErr error
	for _, rel := range candidates {
		if err := requireRegularISOFileNoSymlinks(root, rel); err == nil {
			return rel, nil
		} else {
			lastErr = err
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", unsupportedISO("custom WinPE boot.wim is missing")
}

func requireRegularISOFileNoSymlinks(root, name string) error {
	current := root
	rel := filepath.FromSlash(name)
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return isoPathError(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return unsupportedISO("WinPE ISO file has a symlink: %s", name)
		}
	}
	return requireRegularISOFile(root, name)
}

func prepareCustomWinPEISOAssets(ctx context.Context, mountedRoot, assetRoot string, profileID int64, commands DriverCommandRunner) (WindowsWIMInfo, error) {
	if profileID <= 0 {
		return WindowsWIMInfo{}, fmt.Errorf("invalid custom WinPE ISO profile ID")
	}
	wimRel, err := inspectMountedCustomWinPEISO(mountedRoot)
	if err != nil {
		return WindowsWIMInfo{}, err
	}
	if err := os.MkdirAll(assetRoot, 0755); err != nil {
		return WindowsWIMInfo{}, err
	}
	final := filepath.Join(assetRoot, fmt.Sprintf("%d", profileID))
	if info, err := os.Lstat(final); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return WindowsWIMInfo{}, fmt.Errorf("custom WinPE ISO asset target is not a directory")
		}
		if err := requireRegularISOFile(final, "boot.wim"); err != nil {
			return WindowsWIMInfo{}, err
		}
		if err := os.Chmod(final, 0755); err != nil {
			return WindowsWIMInfo{}, err
		}
		bootInfo, _ := inspectWindowsWIMInfo(ctx, commands, filepath.Join(final, "boot.wim"))
		return bootInfo, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return WindowsWIMInfo{}, err
	}

	stage, err := os.MkdirTemp(assetRoot, ".custom-winpe-")
	if err != nil {
		return WindowsWIMInfo{}, err
	}
	defer os.RemoveAll(stage)

	src, err := os.Open(filepath.Join(mountedRoot, filepath.FromSlash(wimRel)))
	if err != nil {
		return WindowsWIMInfo{}, err
	}
	defer src.Close()
	dstPath := filepath.Join(stage, "boot.wim")
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return WindowsWIMInfo{}, err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return WindowsWIMInfo{}, err
	}
	if err := dst.Close(); err != nil {
		return WindowsWIMInfo{}, err
	}
	bootInfo, wimErr := inspectWindowsWIMInfo(ctx, commands, dstPath)
	if wimErr == nil && bootInfo.Known && len(bootInfo.Images) == 0 {
		return WindowsWIMInfo{}, fmt.Errorf("custom WinPE boot.wim contains no images")
	}
	if err := os.Chmod(stage, 0755); err != nil {
		return WindowsWIMInfo{}, err
	}
	if err := os.Rename(stage, final); err != nil {
		return WindowsWIMInfo{}, err
	}
	return bootInfo, nil
}
