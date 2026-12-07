package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"omb/internal/drivers"
)

type DriverManager struct {
	mu            sync.Mutex
	hashCache     fileHashCache
	exporting     map[string]int
	Root          string
	WIMRoot       string
	ConfigRoot    string
	ProfileRoot   string
	BootImageRoot string
	Template      []byte
	Password      string
	Runner        DriverCommandRunner
	FreeBytes     func(string) (uint64, error)
}

// WithLock executes fn while holding DriverManager's internal mutex so external
// updaters (e.g. WinPEWaitUpdater) do not race with config builds or removals.
func (m *DriverManager) WithLock(fn func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return fn()
}

const defaultDriverHashCacheMinBytes int64 = 1 << 20

type cachedFileHash struct {
	info os.FileInfo
	hash string
	size int64
}

type fileHashCache struct {
	mu       sync.Mutex
	entries  map[string]cachedFileHash
	locks    map[string]*sync.Mutex
	minBytes int64
}

func sameDriverFileInfo(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (c *fileHashCache) minSize() int64 {
	if c != nil && c.minBytes > 0 {
		return c.minBytes
	}
	return defaultDriverHashCacheMinBytes
}

func (c *fileHashCache) lockFor(name string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.locks == nil {
		c.locks = make(map[string]*sync.Mutex)
	}
	lock := c.locks[name]
	if lock == nil {
		lock = &sync.Mutex{}
		c.locks[name] = lock
	}
	return lock
}

func (c *fileHashCache) invalidate(name string) {
	c.mu.Lock()
	delete(c.entries, name)
	c.mu.Unlock()
}

func (c *fileHashCache) hashFile(name string) (string, int64, error) {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		if c != nil {
			c.invalidate(name)
		}
		return "", 0, fmt.Errorf("required file is unavailable: %s", name)
	}
	if c == nil || info.Size() < c.minSize() {
		if c != nil {
			c.invalidate(name)
		}
		return hashFile(name)
	}
	lock := c.lockFor(name)
	lock.Lock()
	defer lock.Unlock()

	info, err = os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		c.invalidate(name)
		return "", 0, fmt.Errorf("required file is unavailable: %s", name)
	}
	if info.Size() < c.minSize() {
		c.invalidate(name)
		return hashFile(name)
	}
	c.mu.Lock()
	cached, ok := c.entries[name]
	c.mu.Unlock()
	if ok && sameDriverFileInfo(cached.info, info) {
		return cached.hash, cached.size, nil
	}
	f, err := os.Open(name)
	if err != nil {
		c.invalidate(name)
		return "", 0, err
	}
	opened, statErr := f.Stat()
	if statErr != nil || !os.SameFile(info, opened) {
		f.Close()
		c.invalidate(name)
		return "", 0, fmt.Errorf("required file changed: %s", name)
	}
	h := sha256.New()
	size, copyErr := io.Copy(h, f)
	after, afterErr := f.Stat()
	closeErr := f.Close()
	if copyErr != nil || afterErr != nil || closeErr != nil || !sameDriverFileInfo(opened, after) || size != after.Size() {
		c.invalidate(name)
		if copyErr != nil {
			return "", 0, copyErr
		}
		if afterErr != nil {
			return "", 0, afterErr
		}
		if closeErr != nil {
			return "", 0, closeErr
		}
		return "", 0, fmt.Errorf("required file changed: %s", name)
	}
	digest := hex.EncodeToString(h.Sum(nil))
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]cachedFileHash)
	}
	c.entries[name] = cachedFileHash{info: after, hash: digest, size: size}
	c.mu.Unlock()
	return digest, size, nil
}

func (m *DriverManager) cachedHashFile(name string) (string, int64, error) {
	if m == nil {
		return hashFile(name)
	}
	return m.hashCache.hashFile(name)
}

func (m *DriverManager) Import(ctx context.Context, src io.Reader, size int64) (drivers.Inventory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if size <= 0 || size > drivers.MaxArchiveBytes {
		return drivers.Inventory{}, fmt.Errorf("driver archive size is invalid")
	}
	if err := safeDriverRoot(m.Root); err != nil {
		return drivers.Inventory{}, err
	}
	archive, err := os.CreateTemp(m.Root, ".driver-upload-")
	if err != nil {
		return drivers.Inventory{}, err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	if err := archive.Chmod(0600); err != nil {
		return drivers.Inventory{}, err
	}
	written, err := io.Copy(archive, io.LimitReader(src, size+1))
	if err != nil {
		return drivers.Inventory{}, fmt.Errorf("read driver archive: %w", err)
	}
	if written != size {
		return drivers.Inventory{}, fmt.Errorf("driver archive length differs")
	}
	if err := ctx.Err(); err != nil {
		return drivers.Inventory{}, err
	}
	stage, err := os.MkdirTemp(m.Root, ".driver-package-")
	if err != nil {
		return drivers.Inventory{}, err
	}
	defer os.RemoveAll(stage)
	files := filepath.Join(stage, "files")
	if err := os.Mkdir(files, 0700); err != nil {
		return drivers.Inventory{}, err
	}
	inventory, err := drivers.ExtractZIP(archive, size, files)
	if err != nil {
		return drivers.Inventory{}, err
	}
	final := filepath.Join(m.Root, inventory.SHA256)
	if _, err := os.Lstat(final); err == nil {
		if err := m.checkPackage(inventory.SHA256); err != nil {
			return drivers.Inventory{}, err
		}
		return inventory, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return drivers.Inventory{}, err
	}
	data, err := json.Marshal(inventory)
	if err != nil {
		return drivers.Inventory{}, err
	}
	if err := os.WriteFile(filepath.Join(stage, "inventory.json"), data, 0600); err != nil {
		return drivers.Inventory{}, err
	}
	if err := os.Rename(stage, final); err != nil {
		return drivers.Inventory{}, err
	}
	return inventory, nil
}

func (m *DriverManager) CheckPackage(ctx context.Context, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.checkPackage(hash)
}

func (m *DriverManager) checkPackage(hash string) error {
	if !validDriverHash(hash) {
		return fmt.Errorf("invalid driver package hash")
	}
	root := filepath.Join(m.Root, hash)
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("driver package is unavailable")
	}
	manifestPath := filepath.Join(root, "inventory.json")
	manifestInfo, err := os.Lstat(manifestPath)
	if err != nil || !manifestInfo.Mode().IsRegular() || manifestInfo.Size() > 1<<20 {
		return fmt.Errorf("driver package inventory is unavailable")
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	var inventory drivers.Inventory
	if err := json.Unmarshal(data, &inventory); err != nil {
		return err
	}
	if inventory.SHA256 != hash || drivers.CanonicalHash(inventory.Files) != hash || len(inventory.INFs) == 0 {
		return fmt.Errorf("driver package inventory differs")
	}
	want := make(map[string]drivers.File, len(inventory.Files))
	for _, file := range inventory.Files {
		if file.Path == "" || filepath.IsAbs(file.Path) || strings.Contains(file.Path, "..") || want[file.Path].Path != "" {
			return fmt.Errorf("invalid driver package inventory path")
		}
		want[file.Path] = file
	}
	for _, inf := range inventory.INFs {
		if _, ok := want[inf.Path]; !ok {
			return fmt.Errorf("driver package INF is missing from inventory")
		}
	}
	fileRoot := filepath.Join(root, "files")
	seen := map[string]bool{}
	err = filepath.WalkDir(fileRoot, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("driver package contains non-regular file")
		}
		rel, err := filepath.Rel(fileRoot, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		expected, ok := want[rel]
		if !ok {
			return fmt.Errorf("driver package contains unexpected file")
		}
		actualHash, size, err := m.cachedHashFile(name)
		if err != nil {
			return fmt.Errorf("driver package file read failed")
		}
		if size != expected.Size || actualHash != expected.SHA256 {
			return fmt.Errorf("driver package file differs: %s", rel)
		}
		seen[rel] = true
		return nil
	})
	if err != nil {
		return err
	}
	if len(seen) != len(want) {
		return fmt.Errorf("driver package is incomplete")
	}
	return nil
}

func safeDriverRoot(root string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("driver root must be absolute")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("driver root is unsafe")
	}
	return nil
}

func validDriverHash(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
