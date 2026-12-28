package agent

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"omb/internal/drivers"
)

const (
	DefaultOSDriversRoot        = "/var/lib/omb/os-drivers"
	DefaultOSDriversMountTarget = "/mnt/omb-iso/profiles/os-drivers"
	MaxOSDriverImportBytes      = 4 << 30 // 4 GiB
	MaxOSDriverFiles            = 50000
)

var (
	ErrInvalidOSDriverSlug   = errors.New("invalid OS driver pack slug")
	ErrOSDriverPackTooLarge  = errors.New("OS driver pack exceeds size or file count limit")
	ErrOSDriverPackEmpty     = errors.New("OS driver pack contains no INF driver files")
	ErrOSDriverUnsafeArchive = errors.New("OS driver pack contains unsafe path or symlink")
	ErrInvalidOSDriverExport = errors.New("invalid OS driver export request")
	ErrOSDriverExportMissing = errors.New("OS driver pack or entry not found")
	ErrOSDriverExportEmpty   = errors.New("OS driver export contains no files")
	ErrOSDriverEntryNotDir   = errors.New("OS driver entry is not a directory")
	ErrOSDriverEntryExists   = errors.New("OS driver entry already exists")
	ErrOSDriverINFNotMovable = errors.New("driver shares folder with other INF files")
)

const maxOSDriverExportItems = 256

// OSDriverExportItem selects either an entire OS driver pack (Entry == "") or
// a single top-level subfolder/file inside that pack for streaming ZIP export.
type OSDriverExportItem struct {
	Slug  string `json:"slug"`
	Entry string `json:"entry,omitempty"`
}

type preparedOSDriverFile struct {
	diskPath    string
	archivePath string
	modTime     time.Time
}

// PreparedOSDriverExport holds a validated file list ready for streaming ZIP export.
type PreparedOSDriverExport struct {
	files []preparedOSDriverFile
}

// PrepareExport validates the requested OS driver packs/entries and collects
// all regular non-symlink files to stream into a ZIP archive.
func (m *OSDriverManager) PrepareExport(ctx context.Context, items []OSDriverExportItem) (*PreparedOSDriverExport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 || len(items) > maxOSDriverExportItems {
		return nil, ErrInvalidOSDriverExport
	}
	root := m.root()
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("OS drivers root must be absolute")
	}
	rootInfo, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrOSDriverExportMissing
	}
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("OS drivers root is unavailable")
	}

	seen := make(map[string]bool, len(items))
	var files []preparedOSDriverFile
	single := len(items) == 1

	for _, raw := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		slug := strings.TrimSpace(raw.Slug)
		entry := strings.TrimSpace(raw.Entry)
		if !ValidOSDriverSlug(slug) {
			return nil, ErrInvalidOSDriverExport
		}
		if entry != "" && !validOSDriverEntryName(entry) {
			return nil, ErrInvalidOSDriverExport
		}
		dedupKey := strings.ToLower(slug) + "\x00" + strings.ToLower(entry)
		if seen[dedupKey] {
			continue
		}
		seen[dedupKey] = true

		packDir := filepath.Join(root, slug)
		pInfo, err := os.Lstat(packDir)
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrOSDriverExportMissing
		}
		if err != nil || !pInfo.IsDir() || pInfo.Mode()&os.ModeSymlink != 0 {
			return nil, ErrOSDriverExportMissing
		}

		targetPath := packDir
		archivePrefix := slug
		if entry != "" {
			targetPath = filepath.Join(packDir, entry)
			tInfo, err := os.Lstat(targetPath)
			if errors.Is(err, os.ErrNotExist) {
				return nil, ErrOSDriverExportMissing
			}
			if err != nil || tInfo.Mode()&os.ModeSymlink != 0 {
				return nil, ErrOSDriverExportMissing
			}
			if tInfo.Mode().IsRegular() {
				archName := entry
				if !single {
					archName = slug + "/" + entry
				}
				files = append(files, preparedOSDriverFile{
					diskPath:    targetPath,
					archivePath: archName,
					modTime:     tInfo.ModTime().UTC(),
				})
				continue
			}
			if !tInfo.IsDir() {
				return nil, ErrOSDriverExportMissing
			}
			if single {
				archivePrefix = entry
			} else {
				archivePrefix = slug + "/" + entry
			}
		}

		walkErr := filepath.WalkDir(targetPath, func(p string, d fs.DirEntry, wErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if wErr != nil {
				return wErr
			}
			if p == targetPath {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(targetPath, p)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			if isIgnoredOSDriverEntry(relSlash) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, err := os.Lstat(p)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
			files = append(files, preparedOSDriverFile{
				diskPath:    p,
				archivePath: archivePrefix + "/" + relSlash,
				modTime:     info.ModTime().UTC(),
			})
			return nil
		})
		if walkErr != nil {
			return nil, walkErr
		}
	}

	if len(files) == 0 {
		return nil, ErrOSDriverExportEmpty
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].archivePath < files[j].archivePath
	})
	return &PreparedOSDriverExport{files: files}, nil
}

// Stream writes all prepared files into dst as a streaming ZIP archive using
// Store (uncompressed) so multi-gigabyte driver packs stream at disk speed.
func (e *PreparedOSDriverExport) Stream(ctx context.Context, dst io.Writer) error {
	zw := zip.NewWriter(dst)
	for _, item := range e.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		st, err := os.Lstat(item.diskPath)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(item.diskPath)
		if err != nil {
			return err
		}
		hdr := &zip.FileHeader{
			Name:     item.archivePath,
			Method:   zip.Store,
			Modified: item.modTime,
		}
		out, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = f.Close()
			return err
		}
		_, copyErr := io.Copy(out, f)
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil {
			return errors.Join(copyErr, closeErr)
		}
	}
	return zw.Close()
}

// OSDriverPackScan describes one top-level folder under /var/lib/omb/os-drivers.
type OSDriverPackScan struct {
	Slug       string    `json:"slug"`
	INFCount   int       `json:"inf_count"`
	FileCount  int       `json:"file_count"`
	SizeBytes  int64     `json:"size_bytes"`
	UpdatedAt  time.Time `json:"updated_at"`
	DirNames   []string  `json:"dir_names,omitempty"`
	HasRootINF bool      `json:"has_root_inf,omitempty"`
}

// OSDriverINFFile describes one .inf file inside an OS driver pack entry.
type OSDriverINFFile struct {
	Path            string    `json:"path"`
	SizeBytes       int64     `json:"size_bytes"`
	ModTime         time.Time `json:"mod_time,omitempty"`
	SHA256          string    `json:"sha256,omitempty"`
	Class           string    `json:"class,omitempty"`
	Provider        string    `json:"provider,omitempty"`
	ExtensionID     string    `json:"extension_id,omitempty"`
	Architecture    string    `json:"architecture,omitempty"`
	DriverDate      string    `json:"driver_date,omitempty"`
	DriverVersion   string    `json:"driver_version,omitempty"`
	HardwareIDs     []string  `json:"hardware_ids,omitempty"`
	DeleteKind      string    `json:"delete_kind,omitempty"`   // "dir" or "file"
	DeleteTarget    string    `json:"delete_target,omitempty"` // relative path inside pack
	DeleteFileCount int       `json:"delete_file_count,omitempty"`
	DeleteSizeBytes int64     `json:"delete_size_bytes,omitempty"`
}

// OSDriverINFDeleteResult is returned by DeletePackINFs.
type OSDriverINFDeleteResult struct {
	Scan    OSDriverPackScan `json:"scan"`
	Deleted []string         `json:"deleted"`
}

// OSDriverINFMoveResult is returned by MovePackINFs.
type OSDriverINFMoveResult struct {
	Scan  OSDriverPackScan `json:"scan"`
	Moved []string         `json:"moved"`
}

// OSDriverPackEntry describes one top-level subfolder or file inside /var/lib/omb/os-drivers/<slug>.
type OSDriverPackEntry struct {
	Name          string            `json:"name"`
	Kind          string            `json:"kind"` // "dir" or "file"
	INFCount      int               `json:"inf_count"`
	FileCount     int               `json:"file_count"`
	SizeBytes     int64             `json:"size_bytes"`
	ModTime       time.Time         `json:"mod_time,omitempty"`
	ContentSHA256 string            `json:"content_sha256,omitempty"`
	DriverDate    string            `json:"driver_date,omitempty"`
	DriverVersion string            `json:"driver_version,omitempty"`
	NonASCIICount int               `json:"non_ascii_count,omitempty"`
	INFs          []OSDriverINFFile `json:"infs,omitempty"`
}

// OSDriverPackContents describes the top-level structure and INF inventory of one OS driver pack.
type OSDriverPackContents struct {
	Slug          string              `json:"slug"`
	INFCount      int                 `json:"inf_count"`
	FileCount     int                 `json:"file_count"`
	SizeBytes     int64               `json:"size_bytes"`
	NonASCIICount int                 `json:"non_ascii_count,omitempty"`
	Entries       []OSDriverPackEntry `json:"entries"`
}

// OSDriverManager manages /var/lib/omb/os-drivers and its read-only WinPE bind-mount.
type OSDriverManager struct {
	mu          sync.Mutex
	Root        string
	MountTarget string
	UnitDir     string
	Runner      CommandRunner
}

func (m *OSDriverManager) unitDir() string {
	if m.UnitDir != "" {
		return m.UnitDir
	}
	return "/etc/systemd/system"
}

func (m *OSDriverManager) root() string {
	if m.Root != "" {
		return m.Root
	}
	return DefaultOSDriversRoot
}

func (m *OSDriverManager) runner() CommandRunner {
	if m.Runner != nil {
		return m.Runner
	}
	return ExecDriverCommandRunner{}
}

// ValidOSDriverSlug reports whether slug is a safe single directory name for an OS driver pack.
func ValidOSDriverSlug(slug string) bool {
	if len(slug) == 0 || len(slug) > 120 {
		return false
	}
	if slug == "." || slug == ".." || strings.HasPrefix(slug, ".") {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// EnsureMount creates the OS drivers root and mounts it read-only into /mnt/omb-iso/profiles/os-drivers
// via a systemd .mount unit so the bind-mount is visible in the host mount namespace (for smbd) and persists across reboots.
func (m *OSDriverManager) EnsureMount(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	root := m.root()
	if err := os.MkdirAll(root, 0o775); err != nil {
		return fmt.Errorf("create os-drivers root: %w", err)
	}
	m.applyRootPermissions(root)

	target := m.MountTarget
	if target == "" {
		return nil
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("create os-drivers mount target: %w", err)
	}
	unitName := systemdMountUnitName(target)
	unitPath := filepath.Join(m.unitDir(), unitName)
	unitBody := fmt.Sprintf("[Unit]\nDescription=oh my boot_ OS drivers read-only bind-mount for WinPE\nAfter=local-fs.target\nRequiresMountsFor=%s\n\n[Mount]\nWhat=%s\nWhere=%s\nType=none\nOptions=bind,ro\n\n[Install]\nWantedBy=multi-user.target\n", root, root, target)

	needReload := false
	if existing, err := os.ReadFile(unitPath); err != nil || string(existing) != unitBody {
		if err := os.MkdirAll(m.unitDir(), 0o755); err != nil {
			return fmt.Errorf("create unit dir: %w", err)
		}
		if err := writeAtomic(unitPath, []byte(unitBody), 0o644); err != nil {
			return fmt.Errorf("write mount unit: %w", err)
		}
		needReload = true
	}
	if needReload {
		if out, err := m.runner().Run(ctx, "", "systemctl", "daemon-reload"); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	if _, err := m.runner().Run(ctx, "", "systemctl", "is-active", "--quiet", unitName); err != nil {
		if out, err := m.runner().Run(ctx, "", "systemctl", "enable", "--now", unitName); err != nil {
			return fmt.Errorf("start %s: %w (%s)", unitName, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	// Verify that an active bind-mount actually points to the current root inode
	// (e.g. not a stale/unlinked directory left behind by relocate-data or directory replacement).
	rootInfo, rootErr := os.Stat(root)
	targetInfo, targetErr := os.Stat(target)
	if rootErr == nil && targetErr == nil && !os.SameFile(rootInfo, targetInfo) {
		if out, err := m.runner().Run(ctx, "", "systemctl", "restart", unitName); err != nil {
			return fmt.Errorf("restart stale %s: %w (%s)", unitName, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func (m *OSDriverManager) applyRootPermissions(dir string) {
	if os.Geteuid() != 0 {
		return
	}
	if g, err := user.LookupGroup("omb-images"); err == nil {
		if gid, err := strconv.Atoi(g.Gid); err == nil {
			_ = os.Chown(dir, 0, gid)
		}
	}
	_ = os.Chmod(dir, os.ModeSetgid|0o775)
}

func (m *OSDriverManager) applySingleFilePermissions(p string) {
	if os.Geteuid() != 0 {
		return
	}
	if g, err := user.LookupGroup("omb-images"); err == nil {
		if gid, err := strconv.Atoi(g.Gid); err == nil {
			_ = os.Chown(p, 0, gid)
		}
	}
	_ = os.Chmod(p, 0o664)
}

func (m *OSDriverManager) applyPackPermissions(dir string) {
	if os.Geteuid() != 0 {
		return
	}
	gid := -1
	if g, err := user.LookupGroup("omb-images"); err == nil {
		if parsed, err := strconv.Atoi(g.Gid); err == nil {
			gid = parsed
		}
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if gid >= 0 {
			_ = os.Chown(p, 0, gid)
		}
		if d.IsDir() {
			_ = os.Chmod(p, os.ModeSetgid|0o775)
		} else {
			_ = os.Chmod(p, 0o664)
		}
		return nil
	})
}

// Scan inspects top-level folders in the OS drivers root and returns their file/INF statistics.
func (m *OSDriverManager) Scan(ctx context.Context) ([]OSDriverPackScan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	root := m.root()
	if err := os.MkdirAll(root, 0o770); err != nil {
		return nil, fmt.Errorf("ensure os-drivers root: %w", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read os-drivers root: %w", err)
	}
	packs := make([]OSDriverPackScan, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if !ValidOSDriverSlug(name) {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		scan, err := scanOSDriverDir(ctx, filepath.Join(root, name), name)
		if err != nil {
			return nil, err
		}
		packs = append(packs, scan)
	}
	sort.Slice(packs, func(i, j int) bool {
		ci := strings.EqualFold(packs[i].Slug, "_common")
		cj := strings.EqualFold(packs[j].Slug, "_common")
		if ci != cj {
			return ci
		}
		return strings.ToLower(packs[i].Slug) < strings.ToLower(packs[j].Slug)
	})
	return packs, nil
}

func scanOSDriverDir(ctx context.Context, dir, slug string) (OSDriverPackScan, error) {
	scan := OSDriverPackScan{Slug: slug}
	if info, err := os.Stat(dir); err == nil {
		scan.UpdatedAt = info.ModTime().UTC()
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != dir {
				if rel, relErr := filepath.Rel(dir, p); relErr == nil && !strings.Contains(rel, string(filepath.Separator)) {
					if isIgnoredOSDriverEntry(d.Name()) {
						return filepath.SkipDir
					}
					scan.DirNames = append(scan.DirNames, d.Name())
				}
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		scan.FileCount++
		scan.SizeBytes += info.Size()
		if strings.EqualFold(filepath.Ext(d.Name()), ".inf") {
			scan.INFCount++
			if rel, relErr := filepath.Rel(dir, p); relErr == nil && !strings.Contains(rel, string(filepath.Separator)) {
				scan.HasRootINF = true
			}
		}
		if mt := info.ModTime().UTC(); mt.After(scan.UpdatedAt) {
			scan.UpdatedAt = mt
		}
		return nil
	})
	if len(scan.DirNames) > 1 {
		sort.Slice(scan.DirNames, func(i, j int) bool {
			return strings.ToLower(scan.DirNames[i]) < strings.ToLower(scan.DirNames[j])
		})
	}
	return scan, err
}

// ImportMultipart imports either a single ZIP file or a set of uploaded folder files into /var/lib/omb/os-drivers/<slug>.
func (m *OSDriverManager) ImportMultipart(ctx context.Context, slug string, mr *multipart.Reader) (OSDriverPackScan, error) {
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}
	root := m.root()
	if err := os.MkdirAll(root, 0o770); err != nil {
		return OSDriverPackScan{}, fmt.Errorf("ensure os-drivers root: %w", err)
	}
	stageDir, cleanup, err := stageMultipartOSDrivers(ctx, root, slug, mr)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	defer cleanup()
	return m.commitStagedPack(ctx, slug, stageDir)
}

func stageMultipartOSDrivers(ctx context.Context, root, prefix string, mr *multipart.Reader) (string, func(), error) {
	stageDir, err := createStageDir(root, prefix)
	if err != nil {
		return "", func() {}, err
	}
	cleanupDirs := []string{stageDir}
	cleanup := func() {
		for _, d := range cleanupDirs {
			_ = os.RemoveAll(d)
		}
	}

	var (
		totalBytes  int64
		fileCount   int
		zipFile     string
		hasRawFiles bool
		rawPaths    []string
	)

	for {
		if err := ctx.Err(); err != nil {
			cleanup()
			return "", func() {}, err
		}
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanup()
			return "", func() {}, fmt.Errorf("read upload part: %w", err)
		}
		field := part.FormName()
		filename := part.FileName()
		if field != "archive" && field != "file" && field != "files" {
			_ = part.Close()
			continue
		}
		if field == "archive" || (field == "file" && strings.HasSuffix(strings.ToLower(filename), ".zip") && fileCount == 0 && zipFile == "") {
			tmpZip, err := os.CreateTemp(stageDir, ".upload-*.zip")
			if err != nil {
				_ = part.Close()
				cleanup()
				return "", func() {}, err
			}
			zipFile = tmpZip.Name()
			n, copyErr := io.Copy(tmpZip, io.LimitReader(part, MaxOSDriverImportBytes+1))
			closeErr := tmpZip.Close()
			_ = part.Close()
			if copyErr != nil {
				cleanup()
				return "", func() {}, copyErr
			}
			if closeErr != nil {
				cleanup()
				return "", func() {}, closeErr
			}
			if n > MaxOSDriverImportBytes {
				cleanup()
				return "", func() {}, ErrOSDriverPackTooLarge
			}
			break
		}

		if field == "files" {
			hasRawFiles = true
			normalized := strings.ReplaceAll(filename, "\\", "/")
			filename = path.Base(normalized)
			if filename == "." || filename == ".." || filename == "/" || strings.TrimSpace(filename) == "" {
				_ = part.Close()
				continue
			}
		}

		rel, err := sanitizeOSDriverRelPath(filename)
		if err != nil {
			_ = part.Close()
			cleanup()
			return "", func() {}, err
		}
		if rel == "" || isIgnoredOSDriverEntry(rel) {
			_ = part.Close()
			continue
		}
		fileCount++
		if fileCount > MaxOSDriverFiles {
			_ = part.Close()
			cleanup()
			return "", func() {}, ErrOSDriverPackTooLarge
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o770); err != nil {
			_ = part.Close()
			cleanup()
			return "", func() {}, err
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o664)
		if err != nil {
			_ = part.Close()
			cleanup()
			return "", func() {}, err
		}
		remaining := MaxOSDriverImportBytes - totalBytes
		n, copyErr := io.Copy(f, io.LimitReader(part, remaining+1))
		closeErr := f.Close()
		_ = part.Close()
		if copyErr != nil {
			cleanup()
			return "", func() {}, copyErr
		}
		if closeErr != nil {
			cleanup()
			return "", func() {}, closeErr
		}
		totalBytes += n
		if totalBytes > MaxOSDriverImportBytes {
			cleanup()
			return "", func() {}, ErrOSDriverPackTooLarge
		}
		rawPaths = append(rawPaths, rel)
	}

	if zipFile != "" {
		extractDir, err := createStageDir(root, prefix+"-zip")
		if err != nil {
			cleanup()
			return "", func() {}, err
		}
		cleanupDirs = append(cleanupDirs, extractDir)
		if err := extractOSDriverZIP(ctx, zipFile, extractDir); err != nil {
			cleanup()
			return "", func() {}, err
		}
		_ = os.Remove(zipFile)
		stageDir = extractDir
	} else if !hasRawFiles {
		if err := maybeFlattenSingleTopDir(stageDir, rawPaths); err != nil {
			cleanup()
			return "", func() {}, err
		}
	}
	return stageDir, cleanup, nil
}

// InspectPack returns the top-level subfolders/files and INF list of /var/lib/omb/os-drivers/<slug>.
func (m *OSDriverManager) InspectPack(ctx context.Context, slug string) (OSDriverPackContents, error) {
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackContents{}, ErrInvalidOSDriverSlug
	}
	packDir := filepath.Join(m.root(), slug)
	info, err := os.Lstat(packDir)
	if err != nil {
		return OSDriverPackContents{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return OSDriverPackContents{}, ErrOSDriverUnsafeArchive
	}

	dirEntries, err := os.ReadDir(packDir)
	if err != nil {
		return OSDriverPackContents{}, err
	}

	res := OSDriverPackContents{
		Slug:    slug,
		Entries: make([]OSDriverPackEntry, 0, len(dirEntries)),
	}
	for _, de := range dirEntries {
		if err := ctx.Err(); err != nil {
			return OSDriverPackContents{}, err
		}
		name := de.Name()
		if strings.HasPrefix(name, ".") || isIgnoredOSDriverEntry(name) {
			continue
		}
		full := filepath.Join(packDir, name)
		li, err := os.Lstat(full)
		if err != nil || li.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if li.IsDir() {
			entry := OSDriverPackEntry{Name: name, Kind: "dir", ModTime: li.ModTime().UTC()}
			dirFiles := map[string]int{}
			dirBytes := map[string]int64{}
			dirINFs := map[string]int{}
			err := filepath.WalkDir(full, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return nil
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				if d.Type()&os.ModeSymlink != 0 {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.IsDir() {
					return nil
				}
				rel, err := filepath.Rel(packDir, p)
				if err != nil {
					return nil
				}
				relSlash := filepath.ToSlash(rel)
				if isIgnoredOSDriverEntry(relSlash) {
					return nil
				}
				fi, err := d.Info()
				if err != nil || !fi.Mode().IsRegular() {
					return nil
				}
				entry.FileCount++
				entry.SizeBytes += fi.Size()
				mt := fi.ModTime().UTC()
				if mt.After(entry.ModTime) {
					entry.ModTime = mt
				}
				if hasNonASCII(relSlash) {
					entry.NonASCIICount++
				}
				isINF := strings.HasSuffix(strings.ToLower(d.Name()), ".inf")
				for anc := path.Dir(relSlash); anc != "." && anc != "" && (anc == name || strings.HasPrefix(anc, name+"/")); {
					dirFiles[anc]++
					dirBytes[anc] += fi.Size()
					if isINF {
						dirINFs[anc]++
					}
					if anc == name {
						break
					}
					anc = path.Dir(anc)
				}
				if isINF {
					entry.INFCount++
					entry.INFs = append(entry.INFs, inspectOSDriverINFFile(p, relSlash, fi))
				}
				return nil
			})
			if err != nil {
				return OSDriverPackContents{}, err
			}
			for i := range entry.INFs {
				parent := path.Dir(entry.INFs[i].Path)
				if parent != name && parent != "." && dirINFs[parent] == 1 {
					entry.INFs[i].DeleteKind = "dir"
					entry.INFs[i].DeleteTarget = parent
					entry.INFs[i].DeleteFileCount = dirFiles[parent]
					entry.INFs[i].DeleteSizeBytes = dirBytes[parent]
				} else {
					entry.INFs[i].DeleteKind = "file"
					entry.INFs[i].DeleteTarget = entry.INFs[i].Path
					entry.INFs[i].DeleteFileCount = 1
					entry.INFs[i].DeleteSizeBytes = entry.INFs[i].SizeBytes
				}
			}
			sort.Slice(entry.INFs, func(i, j int) bool {
				return strings.ToLower(entry.INFs[i].Path) < strings.ToLower(entry.INFs[j].Path)
			})
			finalizeOSDriverEntryMeta(&entry)
			res.INFCount += entry.INFCount
			res.FileCount += entry.FileCount
			res.SizeBytes += entry.SizeBytes
			res.NonASCIICount += entry.NonASCIICount
			res.Entries = append(res.Entries, entry)
			continue
		}
		if !li.Mode().IsRegular() {
			continue
		}
		entry := OSDriverPackEntry{
			Name:      name,
			Kind:      "file",
			FileCount: 1,
			SizeBytes: li.Size(),
			ModTime:   li.ModTime().UTC(),
		}
		if hasNonASCII(name) {
			entry.NonASCIICount = 1
		}
		if strings.HasSuffix(strings.ToLower(name), ".inf") {
			entry.INFCount = 1
			infMeta := inspectOSDriverINFFile(full, name, li)
			infMeta.DeleteKind = "file"
			infMeta.DeleteTarget = name
			infMeta.DeleteFileCount = 1
			infMeta.DeleteSizeBytes = li.Size()
			entry.INFs = []OSDriverINFFile{infMeta}
			finalizeOSDriverEntryMeta(&entry)
		}
		res.INFCount += entry.INFCount
		res.FileCount += entry.FileCount
		res.SizeBytes += entry.SizeBytes
		res.NonASCIICount += entry.NonASCIICount
		res.Entries = append(res.Entries, entry)
	}

	sort.Slice(res.Entries, func(i, j int) bool {
		if res.Entries[i].Kind != res.Entries[j].Kind {
			return res.Entries[i].Kind == "dir"
		}
		return strings.ToLower(res.Entries[i].Name) < strings.ToLower(res.Entries[j].Name)
	})
	return res, nil
}

// AddToPackMultipart uploads a ZIP archive, folder, or loose driver files into
// /var/lib/omb/os-drivers/<slug>.
//   - When parent == "": subdir is required and atomically replaces <slug>/<subdir>.
//   - When parent != "" and subdir != "": atomically replaces <slug>/<parent>/<subdir>,
//     leaving all other entries inside <parent> untouched.
//   - When parent != "" and subdir == "": merges uploaded files directly into
//     <slug>/<parent>, overwriting only matching filenames while preserving all
//     existing files and subfolders inside <parent>.
func (m *OSDriverManager) AddToPackMultipart(ctx context.Context, slug, parent, subdir string, mr *multipart.Reader) (OSDriverPackScan, error) {
	parent = strings.TrimSpace(parent)
	subdir = strings.TrimSpace(subdir)
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}
	if parent == "" {
		if !ValidOSDriverSlug(subdir) {
			return OSDriverPackScan{}, ErrInvalidOSDriverSlug
		}
	} else {
		if !validOSDriverEntryName(parent) {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		if subdir != "" && !ValidOSDriverSlug(subdir) {
			return OSDriverPackScan{}, ErrInvalidOSDriverSlug
		}
	}
	root := m.root()
	packDir := filepath.Join(root, slug)
	packInfo, err := os.Lstat(packDir)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
		return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
	}
	baseDir := packDir
	if parent != "" {
		baseDir = filepath.Join(packDir, parent)
		parentInfo, err := os.Lstat(baseDir)
		if err != nil {
			return OSDriverPackScan{}, err
		}
		if parentInfo.Mode()&os.ModeSymlink != 0 {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		if !parentInfo.IsDir() {
			return OSDriverPackScan{}, ErrOSDriverEntryNotDir
		}
	}

	stagePrefix := slug
	if subdir != "" {
		stagePrefix = slug + "-" + subdir
	}
	stageDir, cleanup, err := stageMultipartOSDrivers(ctx, root, stagePrefix, mr)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	defer cleanup()

	stagedScan, err := scanOSDriverDir(ctx, stageDir, subdir)
	if err != nil {
		return OSDriverPackScan{}, err
	}

	// File-level merge directly into an existing top-level folder (parent != "", subdir == "").
	if parent != "" && subdir == "" {
		if stagedScan.FileCount == 0 {
			return OSDriverPackScan{}, ErrOSDriverPackEmpty
		}
		m.mu.Lock()
		defer m.mu.Unlock()

		packInfo, err = os.Lstat(packDir)
		if err != nil {
			return OSDriverPackScan{}, err
		}
		if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		parentInfo, err := os.Lstat(baseDir)
		if err != nil {
			return OSDriverPackScan{}, err
		}
		if parentInfo.Mode()&os.ModeSymlink != 0 {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		if !parentInfo.IsDir() {
			return OSDriverPackScan{}, ErrOSDriverEntryNotDir
		}
		if stagedScan.INFCount == 0 {
			existingScan, err := scanOSDriverDir(ctx, baseDir, parent)
			if err != nil {
				return OSDriverPackScan{}, err
			}
			if existingScan.INFCount == 0 {
				return OSDriverPackScan{}, ErrOSDriverPackEmpty
			}
		}

		// Pre-validate every destination path before moving any file.
		type stagedMove struct {
			src string
			dst string
		}
		var moves []stagedMove
		walkErr := filepath.WalkDir(stageDir, func(p string, d fs.DirEntry, wErr error) error {
			if wErr != nil {
				return wErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if p == stageDir {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return ErrOSDriverUnsafeArchive
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(stageDir, p)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			if err := checkNoSymlinkSegments(baseDir, relSlash); err != nil {
				return err
			}
			dst := filepath.Join(baseDir, rel)
			if info, err := os.Lstat(dst); err == nil {
				if info.Mode()&os.ModeSymlink != 0 {
					return ErrOSDriverUnsafeArchive
				}
				if info.IsDir() {
					return ErrOSDriverEntryExists
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			moves = append(moves, stagedMove{src: p, dst: dst})
			return nil
		})
		if walkErr != nil {
			return OSDriverPackScan{}, walkErr
		}
		for _, mv := range moves {
			if err := os.MkdirAll(filepath.Dir(mv.dst), 0o775); err != nil {
				return OSDriverPackScan{}, err
			}
			if err := os.Rename(mv.src, mv.dst); err != nil {
				return OSDriverPackScan{}, fmt.Errorf("place driver file: %w", err)
			}
			m.applySingleFilePermissions(mv.dst)
		}
		return scanOSDriverDir(ctx, packDir, slug)
	}

	if stagedScan.INFCount == 0 {
		return OSDriverPackScan{}, ErrOSDriverPackEmpty
	}
	m.applyPackPermissions(stageDir)

	m.mu.Lock()
	defer m.mu.Unlock()

	packInfo, err = os.Lstat(packDir)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
		return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
	}
	if parent != "" {
		parentInfo, err := os.Lstat(baseDir)
		if err != nil {
			return OSDriverPackScan{}, err
		}
		if parentInfo.Mode()&os.ModeSymlink != 0 {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		if !parentInfo.IsDir() {
			return OSDriverPackScan{}, ErrOSDriverEntryNotDir
		}
	}

	target := filepath.Join(baseDir, subdir)
	var backup string
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		backup = filepath.Join(root, fmt.Sprintf(".old-%s-%s-%s", slug, subdir, randomHex(4)))
		if err := os.Rename(target, backup); err != nil {
			return OSDriverPackScan{}, fmt.Errorf("replace existing subfolder: %w", err)
		}
	}
	if err := os.Rename(stageDir, target); err != nil {
		if backup != "" {
			_ = os.Rename(backup, target)
		}
		return OSDriverPackScan{}, fmt.Errorf("commit driver subfolder: %w", err)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return scanOSDriverDir(ctx, packDir, slug)
}

func validOSDriverEntryName(name string) bool {
	if len(name) == 0 || len(name) > 200 {
		return false
	}
	if name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, "/\\") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// DeletePackEntries deletes one or more top-level subfolders or files inside /var/lib/omb/os-drivers/<slug>.
func (m *OSDriverManager) DeletePackEntries(ctx context.Context, slug string, names []string) (OSDriverPackScan, error) {
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}
	if len(names) == 0 {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}
	for _, name := range names {
		if !validOSDriverEntryName(name) {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	packDir := filepath.Join(m.root(), slug)
	packInfo, err := os.Lstat(packDir)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
		return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
	}

	for _, name := range names {
		target := filepath.Join(packDir, name)
		info, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return OSDriverPackScan{}, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		if err := os.RemoveAll(target); err != nil {
			return OSDriverPackScan{}, err
		}
	}
	return scanOSDriverDir(ctx, packDir, slug)
}

func validOSDriverRelINFPath(rel string) bool {
	if len(rel) == 0 || len(rel) > 512 {
		return false
	}
	if strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, '\\') || strings.ContainsRune(rel, '\x00') {
		return false
	}
	if path.Clean(rel) != rel {
		return false
	}
	if !strings.HasSuffix(strings.ToLower(rel), ".inf") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if !validOSDriverEntryName(seg) {
			return false
		}
	}
	return true
}

func checkNoSymlinkSegments(packDir, relSlash string) error {
	cur := packDir
	for _, seg := range strings.Split(relSlash, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrOSDriverUnsafeArchive
		}
	}
	return nil
}

// DeletePackINFs deletes one or more .inf drivers inside /var/lib/omb/os-drivers/<slug>.
// Smart rule (evaluated on a pre-delete directory snapshot so deleting siblings never
// cascades into removing a shared folder):
//   - If an .inf sits in a nested subfolder strictly below its top-level pack entry dir
//     and is the only .inf recursively inside that subfolder, the whole subfolder is removed.
//   - Otherwise, only the .inf file itself is removed.
func (m *OSDriverManager) DeletePackINFs(ctx context.Context, slug string, infPaths []string) (OSDriverPackScan, []string, error) {
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, nil, ErrInvalidOSDriverSlug
	}
	if len(infPaths) == 0 {
		return OSDriverPackScan{}, nil, ErrInvalidOSDriverSlug
	}
	seenReq := make(map[string]bool, len(infPaths))
	cleanPaths := make([]string, 0, len(infPaths))
	for _, raw := range infPaths {
		rel := strings.TrimSpace(raw)
		if !validOSDriverRelINFPath(rel) {
			return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
		}
		key := strings.ToLower(rel)
		if seenReq[key] {
			continue
		}
		seenReq[key] = true
		cleanPaths = append(cleanPaths, rel)
	}
	if len(cleanPaths) == 0 {
		return OSDriverPackScan{}, nil, ErrInvalidOSDriverSlug
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	packDir := filepath.Join(m.root(), slug)
	packInfo, err := os.Lstat(packDir)
	if err != nil {
		return OSDriverPackScan{}, nil, err
	}
	if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
		return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
	}

	// Build a pre-delete recursive INF count snapshot per referenced top-level folder.
	dirINFs := make(map[string]int)
	walkedTop := make(map[string]bool)
	for _, rel := range cleanPaths {
		if err := checkNoSymlinkSegments(packDir, rel); err != nil {
			return OSDriverPackScan{}, nil, err
		}
		slashIdx := strings.IndexByte(rel, '/')
		if slashIdx <= 0 {
			continue
		}
		topName := rel[:slashIdx]
		if walkedTop[topName] {
			continue
		}
		walkedTop[topName] = true
		topFull := filepath.Join(packDir, topName)
		topInfo, err := os.Lstat(topFull)
		if err != nil || topInfo.Mode()&os.ModeSymlink != 0 || !topInfo.IsDir() {
			continue
		}
		_ = filepath.WalkDir(topFull, func(p string, d fs.DirEntry, wErr error) error {
			if wErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			r, err := filepath.Rel(packDir, p)
			if err != nil {
				return nil
			}
			rs := filepath.ToSlash(r)
			if isIgnoredOSDriverEntry(rs) {
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".inf") {
				return nil
			}
			for anc := path.Dir(rs); anc != "." && anc != "" && (anc == topName || strings.HasPrefix(anc, topName+"/")); {
				dirINFs[anc]++
				if anc == topName {
					break
				}
				anc = path.Dir(anc)
			}
			return nil
		})
	}

	type delTarget struct {
		rel   string
		isDir bool
	}
	seenTarget := make(map[string]bool, len(cleanPaths))
	var targets []delTarget
	for _, rel := range cleanPaths {
		slashIdx := strings.IndexByte(rel, '/')
		if slashIdx > 0 {
			topName := rel[:slashIdx]
			parent := path.Dir(rel)
			if parent != topName && parent != "." && dirINFs[parent] == 1 {
				tk := strings.ToLower(parent)
				if !seenTarget[tk] {
					seenTarget[tk] = true
					targets = append(targets, delTarget{rel: parent, isDir: true})
				}
				continue
			}
		}
		tk := strings.ToLower(rel)
		if !seenTarget[tk] {
			seenTarget[tk] = true
			targets = append(targets, delTarget{rel: rel, isDir: false})
		}
	}

	deleted := make([]string, 0, len(targets))
	for _, tgt := range targets {
		abs := filepath.Join(packDir, filepath.FromSlash(tgt.rel))
		info, err := os.Lstat(abs)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return OSDriverPackScan{}, deleted, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return OSDriverPackScan{}, deleted, ErrOSDriverUnsafeArchive
		}
		if tgt.isDir {
			if err := os.RemoveAll(abs); err != nil {
				return OSDriverPackScan{}, deleted, err
			}
		} else {
			if !info.Mode().IsRegular() {
				return OSDriverPackScan{}, deleted, ErrOSDriverUnsafeArchive
			}
			if err := os.Remove(abs); err != nil {
				return OSDriverPackScan{}, deleted, err
			}
		}
		deleted = append(deleted, tgt.rel)
	}
	scan, err := scanOSDriverDir(ctx, packDir, slug)
	return scan, deleted, err
}

// MovePackINFs moves one or more dedicated nested driver subfolders (each containing
// exactly one .inf recursively) into targetDir inside /var/lib/omb/os-drivers/<slug>.
// All paths, symlink checks, movability, and destination conflicts are validated before
// any os.Rename runs.
func (m *OSDriverManager) MovePackINFs(ctx context.Context, slug string, infPaths []string, targetDir string) (OSDriverPackScan, []string, error) {
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, nil, ErrInvalidOSDriverSlug
	}
	targetDir = strings.TrimSpace(targetDir)
	if !validOSDriverEntryName(targetDir) {
		return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
	}
	if len(infPaths) == 0 {
		return OSDriverPackScan{}, nil, ErrInvalidOSDriverSlug
	}
	seenReq := make(map[string]bool, len(infPaths))
	cleanPaths := make([]string, 0, len(infPaths))
	for _, raw := range infPaths {
		rel := strings.TrimSpace(raw)
		if !validOSDriverRelINFPath(rel) {
			return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
		}
		key := strings.ToLower(rel)
		if seenReq[key] {
			continue
		}
		seenReq[key] = true
		cleanPaths = append(cleanPaths, rel)
	}
	if len(cleanPaths) == 0 {
		return OSDriverPackScan{}, nil, ErrInvalidOSDriverSlug
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	packDir := filepath.Join(m.root(), slug)
	packInfo, err := os.Lstat(packDir)
	if err != nil {
		return OSDriverPackScan{}, nil, err
	}
	if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
		return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
	}

	dstRoot := filepath.Join(packDir, targetDir)
	dstInfo, err := os.Lstat(dstRoot)
	if err != nil {
		return OSDriverPackScan{}, nil, err
	}
	if dstInfo.Mode()&os.ModeSymlink != 0 {
		return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
	}
	if !dstInfo.IsDir() {
		return OSDriverPackScan{}, nil, ErrOSDriverEntryNotDir
	}

	existingDst := make(map[string]bool)
	if dstEntries, err := os.ReadDir(dstRoot); err == nil {
		for _, de := range dstEntries {
			existingDst[strings.ToLower(de.Name())] = true
		}
	}

	// Pre-move recursive INF count snapshot per referenced top-level folder.
	dirINFs := make(map[string]int)
	walkedTop := make(map[string]bool)
	for _, rel := range cleanPaths {
		if err := checkNoSymlinkSegments(packDir, rel); err != nil {
			return OSDriverPackScan{}, nil, err
		}
		slashIdx := strings.IndexByte(rel, '/')
		if slashIdx <= 0 {
			return OSDriverPackScan{}, nil, ErrOSDriverINFNotMovable
		}
		topName := rel[:slashIdx]
		if topName == targetDir {
			return OSDriverPackScan{}, nil, ErrInvalidOSDriverSlug
		}
		if walkedTop[topName] {
			continue
		}
		walkedTop[topName] = true
		topFull := filepath.Join(packDir, topName)
		topInfo, err := os.Lstat(topFull)
		if err != nil || topInfo.Mode()&os.ModeSymlink != 0 || !topInfo.IsDir() {
			return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
		}
		_ = filepath.WalkDir(topFull, func(p string, d fs.DirEntry, wErr error) error {
			if wErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			r, err := filepath.Rel(packDir, p)
			if err != nil {
				return nil
			}
			rs := filepath.ToSlash(r)
			if isIgnoredOSDriverEntry(rs) {
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".inf") {
				return nil
			}
			for anc := path.Dir(rs); anc != "." && anc != "" && (anc == topName || strings.HasPrefix(anc, topName+"/")); {
				dirINFs[anc]++
				if anc == topName {
					break
				}
				anc = path.Dir(anc)
			}
			return nil
		})
	}

	type moveOp struct {
		srcRel string
		dstRel string
	}
	seenSrc := make(map[string]bool, len(cleanPaths))
	plannedDst := make(map[string]bool, len(cleanPaths))
	ops := make([]moveOp, 0, len(cleanPaths))
	for _, rel := range cleanPaths {
		slashIdx := strings.IndexByte(rel, '/')
		topName := rel[:slashIdx]
		parent := path.Dir(rel)
		if parent == topName || parent == "." || dirINFs[parent] != 1 {
			return OSDriverPackScan{}, nil, ErrOSDriverINFNotMovable
		}
		sk := strings.ToLower(parent)
		if seenSrc[sk] {
			continue
		}
		seenSrc[sk] = true

		srcAbs := filepath.Join(packDir, filepath.FromSlash(parent))
		srcInfo, err := os.Lstat(srcAbs)
		if err != nil {
			return OSDriverPackScan{}, nil, err
		}
		if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.IsDir() {
			return OSDriverPackScan{}, nil, ErrOSDriverUnsafeArchive
		}

		baseName := path.Base(parent)
		dk := strings.ToLower(baseName)
		if existingDst[dk] || plannedDst[dk] {
			return OSDriverPackScan{}, nil, fmt.Errorf("%w: %s", ErrOSDriverEntryExists, baseName)
		}
		plannedDst[dk] = true
		ops = append(ops, moveOp{
			srcRel: parent,
			dstRel: targetDir + "/" + baseName,
		})
	}

	moved := make([]string, 0, len(ops))
	for _, op := range ops {
		srcAbs := filepath.Join(packDir, filepath.FromSlash(op.srcRel))
		dstAbs := filepath.Join(packDir, filepath.FromSlash(op.dstRel))
		if err := os.Rename(srcAbs, dstAbs); err != nil {
			return OSDriverPackScan{}, moved, fmt.Errorf("move driver folder: %w", err)
		}
		moved = append(moved, op.srcRel+" -> "+op.dstRel)
	}
	scan, err := scanOSDriverDir(ctx, packDir, slug)
	return scan, moved, err
}

// CreatePackFolder creates an empty top-level subfolder inside /var/lib/omb/os-drivers/<slug>.
// The folder name must satisfy ValidOSDriverSlug (strict ASCII [A-Za-z0-9._-], not starting with '.').
func (m *OSDriverManager) CreatePackFolder(ctx context.Context, slug, name string) (OSDriverPackScan, error) {
	if err := ctx.Err(); err != nil {
		return OSDriverPackScan{}, err
	}
	if !ValidOSDriverSlug(slug) || !ValidOSDriverSlug(name) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	packDir := filepath.Join(m.root(), slug)
	packInfo, err := os.Lstat(packDir)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
		return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
	}

	entries, err := os.ReadDir(packDir)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	for _, de := range entries {
		if strings.EqualFold(de.Name(), name) {
			return OSDriverPackScan{}, ErrOSDriverEntryExists
		}
	}

	target := filepath.Join(packDir, name)
	if err := os.Mkdir(target, 0o775); err != nil {
		if errors.Is(err, os.ErrExist) {
			return OSDriverPackScan{}, ErrOSDriverEntryExists
		}
		return OSDriverPackScan{}, fmt.Errorf("create driver folder: %w", err)
	}
	m.applyPackPermissions(target)
	return scanOSDriverDir(ctx, packDir, slug)
}

// RenamePackEntry renames a top-level subfolder inside /var/lib/omb/os-drivers/<slug>.
// oldName may contain non-ASCII characters (for example, folders uploaded via SMB or ZIP),
// while newName must satisfy ValidOSDriverSlug (strict ASCII [A-Za-z0-9._-]).
func (m *OSDriverManager) RenamePackEntry(ctx context.Context, slug, oldName, newName string) (OSDriverPackScan, error) {
	if err := ctx.Err(); err != nil {
		return OSDriverPackScan{}, err
	}
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}
	if !validOSDriverEntryName(oldName) {
		return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
	}
	if !ValidOSDriverSlug(newName) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	packDir := filepath.Join(m.root(), slug)
	packInfo, err := os.Lstat(packDir)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	if packInfo.Mode()&os.ModeSymlink != 0 || !packInfo.IsDir() {
		return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
	}

	oldPath := filepath.Join(packDir, oldName)
	oldInfo, err := os.Lstat(oldPath)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	if oldInfo.Mode()&os.ModeSymlink != 0 {
		return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
	}
	if !oldInfo.IsDir() {
		return OSDriverPackScan{}, ErrOSDriverEntryNotDir
	}
	if oldName == newName {
		return scanOSDriverDir(ctx, packDir, slug)
	}

	entries, err := os.ReadDir(packDir)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	for _, de := range entries {
		name := de.Name()
		if name == oldName {
			continue
		}
		if strings.EqualFold(name, newName) {
			return OSDriverPackScan{}, ErrOSDriverEntryExists
		}
	}

	newPath := filepath.Join(packDir, newName)
	if strings.EqualFold(oldName, newName) {
		tmpPath := filepath.Join(packDir, ".rename-"+randomHex(6))
		if err := os.Rename(oldPath, tmpPath); err != nil {
			return OSDriverPackScan{}, fmt.Errorf("stage folder rename: %w", err)
		}
		if err := os.Rename(tmpPath, newPath); err != nil {
			_ = os.Rename(tmpPath, oldPath)
			return OSDriverPackScan{}, fmt.Errorf("commit folder rename: %w", err)
		}
	} else {
		if _, err := os.Lstat(newPath); err == nil {
			return OSDriverPackScan{}, ErrOSDriverEntryExists
		} else if !errors.Is(err, os.ErrNotExist) {
			return OSDriverPackScan{}, err
		}
		if err := os.Rename(oldPath, newPath); err != nil {
			return OSDriverPackScan{}, fmt.Errorf("rename driver folder: %w", err)
		}
	}
	return scanOSDriverDir(ctx, packDir, slug)
}

// ImportZIP unpacks a local ZIP archive into /var/lib/omb/os-drivers/<slug>.
func (m *OSDriverManager) ImportZIP(ctx context.Context, slug, zipPath string) (OSDriverPackScan, error) {
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}
	root := m.root()
	if err := os.MkdirAll(root, 0o770); err != nil {
		return OSDriverPackScan{}, fmt.Errorf("ensure os-drivers root: %w", err)
	}
	stageDir, err := createStageDir(root, slug)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	defer os.RemoveAll(stageDir)

	if err := extractOSDriverZIP(ctx, zipPath, stageDir); err != nil {
		return OSDriverPackScan{}, err
	}
	return m.commitStagedPack(ctx, slug, stageDir)
}

func (m *OSDriverManager) commitStagedPack(ctx context.Context, slug, stageDir string) (OSDriverPackScan, error) {
	scan, err := scanOSDriverDir(ctx, stageDir, slug)
	if err != nil {
		return OSDriverPackScan{}, err
	}
	if scan.INFCount == 0 {
		return OSDriverPackScan{}, ErrOSDriverPackEmpty
	}
	m.applyPackPermissions(stageDir)

	m.mu.Lock()
	defer m.mu.Unlock()

	target := filepath.Join(m.root(), slug)
	var backup string
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		backup = filepath.Join(m.root(), fmt.Sprintf(".old-%s-%s", slug, randomHex(4)))
		if err := os.Rename(target, backup); err != nil {
			return OSDriverPackScan{}, fmt.Errorf("replace existing pack: %w", err)
		}
	}
	if err := os.Rename(stageDir, target); err != nil {
		if backup != "" {
			_ = os.Rename(backup, target)
		}
		return OSDriverPackScan{}, fmt.Errorf("commit driver pack: %w", err)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return scanOSDriverDir(ctx, target, slug)
}

// CreateEmptyPack creates /var/lib/omb/os-drivers/<slug> (or returns its current scan if it already exists).
func (m *OSDriverManager) CreateEmptyPack(ctx context.Context, slug string) (OSDriverPackScan, error) {
	if !ValidOSDriverSlug(slug) {
		return OSDriverPackScan{}, ErrInvalidOSDriverSlug
	}
	root := m.root()
	if err := os.MkdirAll(root, 0o775); err != nil {
		return OSDriverPackScan{}, fmt.Errorf("ensure os-drivers root: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	target := filepath.Join(root, slug)
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return OSDriverPackScan{}, ErrOSDriverUnsafeArchive
		}
		return scanOSDriverDir(ctx, target, slug)
	}
	if err := os.MkdirAll(target, 0o775); err != nil {
		return OSDriverPackScan{}, fmt.Errorf("create os driver pack dir: %w", err)
	}
	m.applyPackPermissions(target)
	return scanOSDriverDir(ctx, target, slug)
}

// Delete removes /var/lib/omb/os-drivers/<slug>.
func (m *OSDriverManager) Delete(ctx context.Context, slug string) error {
	if !ValidOSDriverSlug(slug) {
		return ErrInvalidOSDriverSlug
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	target := filepath.Join(m.root(), slug)
	info, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ErrOSDriverUnsafeArchive
	}
	return os.RemoveAll(target)
}

func extractOSDriverZIP(ctx context.Context, zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	// Determine whether all non-metadata entries share a single top-level directory.
	rawPaths := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return ErrOSDriverUnsafeArchive
		}
		rel, err := sanitizeOSDriverRelPath(decodeZIPFileName(f))
		if err != nil {
			return err
		}
		if rel == "" || isIgnoredOSDriverEntry(rel) {
			continue
		}
		rawPaths = append(rawPaths, rel)
	}
	stripPrefix := commonSingleTopDir(rawPaths)

	var (
		totalBytes int64
		fileCount  int
	)
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return ErrOSDriverUnsafeArchive
		}
		rel, err := sanitizeOSDriverRelPath(decodeZIPFileName(f))
		if err != nil {
			return err
		}
		if rel == "" || isIgnoredOSDriverEntry(rel) {
			continue
		}
		if stripPrefix != "" {
			rel = strings.TrimPrefix(rel, stripPrefix)
			if rel == "" {
				continue
			}
		}
		fileCount++
		if fileCount > MaxOSDriverFiles {
			return ErrOSDriverPackTooLarge
		}
		dst := filepath.Join(destDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o770); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o664)
		if err != nil {
			_ = rc.Close()
			return err
		}
		remaining := MaxOSDriverImportBytes - totalBytes
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		totalBytes += n
		if totalBytes > MaxOSDriverImportBytes {
			return ErrOSDriverPackTooLarge
		}
	}
	return nil
}

func sanitizeOSDriverRelPath(raw string) (string, error) {
	s := strings.ReplaceAll(raw, "\\", "/")
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if strings.HasPrefix(s, "/") || (len(s) >= 2 && s[1] == ':') {
		return "", ErrOSDriverUnsafeArchive
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", ErrOSDriverUnsafeArchive
		}
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == "" {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", ErrOSDriverUnsafeArchive
	}
	return cleaned, nil
}

func isIgnoredOSDriverEntry(rel string) bool {
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if p == "__MACOSX" || strings.HasPrefix(p, "._") || p == ".DS_Store" || strings.EqualFold(p, "Thumbs.db") || strings.EqualFold(p, "desktop.ini") {
			return true
		}
	}
	return false
}

func commonSingleTopDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	var top string
	for _, p := range paths {
		idx := strings.IndexByte(p, '/')
		if idx <= 0 {
			return ""
		}
		candidate := p[:idx+1]
		if top == "" {
			top = candidate
		} else if top != candidate {
			return ""
		}
	}
	return top
}

func maybeFlattenSingleTopDir(stageDir string, rawPaths []string) error {
	prefix := commonSingleTopDir(rawPaths)
	if prefix == "" {
		return nil
	}
	topName := strings.TrimSuffix(prefix, "/")
	topPath := filepath.Join(stageDir, topName)
	entries, err := os.ReadDir(topPath)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		src := filepath.Join(topPath, e.Name())
		dst := filepath.Join(stageDir, e.Name())
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	return os.Remove(topPath)
}

func createStageDir(root, slug string) (string, error) {
	dir := filepath.Join(root, fmt.Sprintf(".stage-%s-%s", slug, randomHex(6)))
	if err := os.MkdirAll(dir, 0o770); err != nil {
		return "", err
	}
	return dir, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// cp866High maps byte values 0x80..0xFF from DOS/Windows OEM code page 866 to Unicode.
var cp866High = [128]rune{
	0x0410, 0x0411, 0x0412, 0x0413, 0x0414, 0x0415, 0x0416, 0x0417, // 80..87 А..З
	0x0418, 0x0419, 0x041A, 0x041B, 0x041C, 0x041D, 0x041E, 0x041F, // 88..8F И..П
	0x0420, 0x0421, 0x0422, 0x0423, 0x0424, 0x0425, 0x0426, 0x0427, // 90..97 Р..Ч
	0x0428, 0x0429, 0x042A, 0x042B, 0x042C, 0x042D, 0x042E, 0x042F, // 98..9F Ш..Я
	0x0430, 0x0431, 0x0432, 0x0433, 0x0434, 0x0435, 0x0436, 0x0437, // A0..A7 а..з
	0x0438, 0x0439, 0x043A, 0x043B, 0x043C, 0x043D, 0x043E, 0x043F, // A8..AF и..п
	0x2591, 0x2592, 0x2593, 0x2502, 0x2524, 0x2561, 0x2562, 0x2556, // B0..B7
	0x2555, 0x2563, 0x2551, 0x2557, 0x255D, 0x255C, 0x255B, 0x2510, // B8..BF
	0x2514, 0x2534, 0x252C, 0x251C, 0x2500, 0x253C, 0x255E, 0x255F, // C0..C7
	0x255A, 0x2554, 0x2569, 0x2566, 0x2560, 0x2550, 0x256C, 0x2567, // C8..CF
	0x2568, 0x2564, 0x2565, 0x2559, 0x2558, 0x2552, 0x2553, 0x256B, // D0..D7
	0x256A, 0x2518, 0x250C, 0x2588, 0x2584, 0x258C, 0x2590, 0x2580, // D8..DF
	0x0440, 0x0441, 0x0442, 0x0443, 0x0444, 0x0445, 0x0446, 0x0447, // E0..E7 р..ч
	0x0448, 0x0449, 0x044A, 0x044B, 0x044C, 0x044D, 0x044E, 0x044F, // E8..EF ш..я
	0x0401, 0x0451, 0x0404, 0x0454, 0x0407, 0x0457, 0x040E, 0x045E, // F0..F7 Ё ё Є є Ї ї Ў ў
	0x00B0, 0x2219, 0x00B7, 0x221A, 0x2116, 0x00A4, 0x25A0, 0x00A0, // F8..FF ° ∙ · √ № ¤ ■ NBSP
}

// decodeZIPFileName converts legacy Windows CP866 ZIP entry names (NonUTF8 flag
// with invalid UTF-8 byte sequences) into valid UTF-8 so extracted driver folders
// remain readable over Linux/Samba.
func decodeZIPFileName(f *zip.File) string {
	name := f.Name
	if !f.NonUTF8 || !hasNonASCII(name) || utf8.ValidString(name) {
		return name
	}
	var b strings.Builder
	b.Grow(len(name) * 2)
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x80 {
			b.WriteByte(c)
		} else {
			b.WriteRune(cp866High[c-0x80])
		}
	}
	return b.String()
}

const maxOSDriverINFReadBytes = 4 << 20

func inspectOSDriverINFFile(diskPath, relSlash string, fi fs.FileInfo) OSDriverINFFile {
	out := OSDriverINFFile{
		Path:      relSlash,
		SizeBytes: fi.Size(),
		ModTime:   fi.ModTime().UTC(),
	}
	f, err := os.Open(diskPath)
	if err != nil {
		return out
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxOSDriverINFReadBytes))
	if err != nil || len(raw) == 0 {
		return out
	}
	parsed, _ := drivers.ParseINF(relSlash, raw)
	out.SHA256 = parsed.SHA256
	out.Class = parsed.Class
	out.Provider = parsed.Provider
	out.ExtensionID = parsed.ExtensionID
	out.Architecture = parsed.Architecture
	out.DriverDate = parsed.DriverDate
	out.DriverVersion = parsed.DriverVersion
	out.HardwareIDs = parsed.HardwareIDs
	return out
}

func finalizeOSDriverEntryMeta(entry *OSDriverPackEntry) {
	if entry == nil || len(entry.INFs) == 0 {
		return
	}
	h := sha256.New()
	_, _ = io.WriteString(h, fmt.Sprintf("files=%d;bytes=%d\n", entry.FileCount, entry.SizeBytes))
	prefix := entry.Name + "/"
	for _, inf := range entry.INFs {
		inner := strings.TrimPrefix(inf.Path, prefix)
		_, _ = io.WriteString(h, strings.ToLower(path.Base(inner))+"="+inf.SHA256+"\n")
		if drivers.CompareDriverVersions(inf.DriverDate, inf.DriverVersion, entry.DriverDate, entry.DriverVersion) > 0 {
			entry.DriverDate = inf.DriverDate
			entry.DriverVersion = inf.DriverVersion
		}
	}
	entry.ContentSHA256 = hex.EncodeToString(h.Sum(nil))
}
