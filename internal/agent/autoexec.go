package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"omb/internal/network"
)

// AutoexecWriter writes UEFI iPXE's startup script (ipxeboot/x86_64-sb/autoexec.ipxe)
// under the configured TFTP root. BaseDir overrides c.TFTPRoot in tests so unit
// tests never touch /srv/omb/tftp.
type AutoexecWriter struct {
	BaseDir string
}

func (w *AutoexecWriter) targetPath(c network.Config) (string, error) {
	if err := network.ValidateTFTPRoot(c.TFTPRoot); err != nil {
		return "", err
	}
	root := filepath.Clean(c.TFTPRoot)
	if w.BaseDir != "" {
		root = filepath.Clean(w.BaseDir)
	}
	// Reject symlinks along the managed subtree so a TFTP asset directory
	// cannot redirect writes outside the TFTP root.
	checkPaths := []string{
		root,
		filepath.Join(root, "ipxeboot"),
		filepath.Join(root, "ipxeboot", "x86_64-sb"),
		filepath.Join(root, network.AutoexecRelPath),
	}
	for _, p := range checkPaths {
		info, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("stat %s: %w", p, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to write autoexec.ipxe through symlink %s", p)
		}
	}
	return filepath.Join(root, network.AutoexecRelPath), nil
}

func (w *AutoexecWriter) sync(c network.Config) (func() error, error) {
	script, err := network.RenderAutoexec(c)
	if err != nil {
		return nil, err
	}
	path, err := w.targetPath(c)
	if err != nil {
		return nil, err
	}
	prev, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return nil, fmt.Errorf("read current autoexec.ipxe: %w", readErr)
	}
	prevExists := readErr == nil
	if prevExists && string(prev) == script {
		if info, err := os.Lstat(path); err == nil && info.Mode().Perm() == 0o644 {
			return func() error { return nil }, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create autoexec.ipxe directory: %w", err)
	}
	if err := writeAtomic(path, []byte(script), 0o644); err != nil {
		return nil, fmt.Errorf("write autoexec.ipxe: %w", err)
	}
	rollback := func() error {
		if !prevExists {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove failed autoexec.ipxe: %w", err)
			}
			return nil
		}
		if err := writeAtomic(path, prev, 0o644); err != nil {
			return fmt.Errorf("restore previous autoexec.ipxe: %w", err)
		}
		return nil
	}
	return rollback, nil
}
