package localstorage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var forbiddenHostPrefixes = []string{
	"/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64",
	"/boot", "/dev", "/proc", "/sys", "/run", "/snap",
	"/tmp", "/root", "/home", "/var/lib/omb", "/srv/omb",
}

// ValidateHostPath validates an admin-supplied absolute host path for OMB data
// or local storage mounting, rejecting system directories, traversal, and symlinks.
func ValidateHostPath(raw string) (string, error) {
	return ValidateHostPathInRoot("/", raw)
}

// ValidateHostPathInRoot validates raw as a logical absolute host path while
// resolving filesystem symlink checks relative to rootDir (used in tests).
func ValidateHostPathInRoot(rootDir, raw string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", fmt.Errorf("path must not be empty or have leading/trailing whitespace")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("path contains control characters")
		}
	}
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("path must be absolute")
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path must not contain '..'")
		}
	}
	clean := filepath.Clean(raw)
	if clean == "/" {
		return "", fmt.Errorf("root directory '/' is not allowed")
	}
	for _, prefix := range forbiddenHostPrefixes {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return "", fmt.Errorf("system or managed path is not allowed: %s", prefix)
		}
	}
	if strings.HasPrefix(clean, "/var/lib/omb-") || strings.HasPrefix(clean, "/mnt/omb-") {
		return "", fmt.Errorf("OMB managed path is not allowed: %s", clean)
	}
	if err := rejectSymlinksInExistingComponents(rootDir, clean); err != nil {
		return "", err
	}
	return clean, nil
}

func rejectSymlinksInExistingComponents(rootDir, clean string) error {
	if rootDir == "" {
		rootDir = "/"
	}
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	current := filepath.Clean(rootDir)
	for _, part := range parts {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// Remaining components do not exist yet; nothing further to stat.
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path must not contain symlinks: %s", current)
		}
		if !info.IsDir() {
			return fmt.Errorf("path component is not a directory: %s", current)
		}
	}
	return nil
}

// PathsOverlap reports whether a and b are identical or one is nested inside the other.
func PathsOverlap(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if ca == cb {
		return true
	}
	if ca == "/" || cb == "/" {
		return true
	}
	return strings.HasPrefix(ca, cb+"/") || strings.HasPrefix(cb, ca+"/")
}

// MountUnitName converts an absolute mount point path into a valid systemd
// .mount unit filename following systemd-escape --path --suffix=mount rules.
func MountUnitName(where string) string {
	clean := filepath.Clean(where)
	trimmed := strings.Trim(clean, "/")
	if trimmed == "" {
		return "-.mount"
	}
	var b strings.Builder
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		switch {
		case c == '/':
			b.WriteByte('-')
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == ':':
			b.WriteByte(c)
		case c == '.' && i > 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	b.WriteString(".mount")
	return b.String()
}

// RenderBindMountUnit renders a systemd .mount unit for a bind mount.
func RenderBindMountUnit(desc, what, where, requiresMount string, readOnly bool) string {
	opts := "bind,nosuid,nodev,noexec"
	if readOnly {
		opts = "bind,ro,nosuid,nodev,noexec"
	}
	var b strings.Builder
	b.WriteString("[Unit]\n")
	fmt.Fprintf(&b, "Description=%s\n", desc)
	if requiresMount != "" && requiresMount != "/" {
		fmt.Fprintf(&b, "RequiresMountsFor=%s\n", requiresMount)
	}
	b.WriteString("After=local-fs.target\n\n")
	b.WriteString("[Mount]\n")
	fmt.Fprintf(&b, "What=%s\n", filepath.Clean(what))
	fmt.Fprintf(&b, "Where=%s\n", filepath.Clean(where))
	b.WriteString("Type=none\n")
	fmt.Fprintf(&b, "Options=%s\n\n", opts)
	b.WriteString("[Install]\n")
	b.WriteString("WantedBy=local-fs.target\n")
	return b.String()
}

// RenderDataMountsDropIn renders the systemd drop-in ensuring OMB services wait
// for the 4 core data bind-mounts before starting.
func RenderDataMountsDropIn() string {
	targets := make([]string, 0, len(CoreDataBindings))
	for _, bind := range CoreDataBindings {
		targets = append(targets, bind.Target)
	}
	return fmt.Sprintf("[Unit]\nRequiresMountsFor=%s\n", strings.Join(targets, " "))
}
