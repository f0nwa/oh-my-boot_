package agent

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultSoftwareRoot        = "/var/lib/omb/software"
	MaxSoftwarePackageBytes    = 16 << 30 // 16 GiB
	MaxSoftwareFiles           = 50000
	maxSoftwareUploadFormBytes = 64 << 20 // 64 MiB in memory, rest spills to temp files
)

var (
	ErrInvalidSoftwareSlug   = errors.New("invalid software package slug")
	ErrSoftwareUnsafePath    = errors.New("unsafe software file path or symlink")
	ErrSoftwareTooLarge      = errors.New("software package exceeds size or file count limit")
	ErrSoftwareNotFound      = errors.New("software package or entry not found")
	ErrSoftwareExportEmpty   = errors.New("software package contains no files")
)

// SoftwareFileEntry describes one regular file inside a software package directory.
type SoftwareFileEntry struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	SHA256  string    `json:"sha256"`
	ModTime time.Time `json:"mod_time"`
}

// SoftwarePackageScan summarizes one package directory on disk.
type SoftwarePackageScan struct {
	Slug       string              `json:"slug"`
	Files      []SoftwareFileEntry `json:"files"`
	FileCount  int                 `json:"file_count"`
	TotalBytes int64               `json:"total_bytes"`
}

type softwareHashCacheEntry struct {
	size    int64
	modNano int64
	sha256  string
}

// SoftwareManager owns /var/lib/omb/software/<slug>/ on disk.
type SoftwareManager struct {
	Root       string
	OnMutation func()

	mu        sync.Mutex
	hashCache map[string]softwareHashCacheEntry
}

func (m *SoftwareManager) root() string {
	if m != nil && strings.TrimSpace(m.Root) != "" {
		return m.Root
	}
	return DefaultSoftwareRoot
}

func (m *SoftwareManager) notifyMutation() {
	if m != nil && m.OnMutation != nil {
		m.OnMutation()
	}
}

// ValidSoftwareSlug validates a package directory slug: lowercase ASCII alnum,
// dot, underscore, or hyphen, 1..64 chars, no leading dot/hyphen or "..".
func ValidSoftwareSlug(slug string) bool {
	if len(slug) == 0 || len(slug) > 64 {
		return false
	}
	if strings.Contains(slug, "..") {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLower && !isDigit {
			return false
		}
		if !isLower && !isDigit && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

func sanitizeSoftwareRelPath(raw string) (string, error) {
	s := strings.ReplaceAll(raw, "\\", "/")
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if strings.HasPrefix(s, "/") || (len(s) >= 2 && s[1] == ':') {
		return "", ErrSoftwareUnsafePath
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", ErrSoftwareUnsafePath
		}
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == "" {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", ErrSoftwareUnsafePath
	}
	return cleaned, nil
}

func isIgnoredSoftwareEntry(rel string) bool {
	for _, p := range strings.Split(rel, "/") {
		if p == "__MACOSX" || strings.HasPrefix(p, "._") || p == ".DS_Store" ||
			strings.EqualFold(p, "Thumbs.db") || strings.EqualFold(p, "desktop.ini") {
			return true
		}
	}
	return false
}

// EnsurePackageDir creates /var/lib/omb/software/<slug> with group-readable permissions.
func (m *SoftwareManager) EnsurePackageDir(slug string) error {
	if !ValidSoftwareSlug(slug) {
		return ErrInvalidSoftwareSlug
	}
	root := m.root()
	if err := os.MkdirAll(root, 0o775); err != nil {
		return err
	}
	pkgDir := filepath.Join(root, slug)
	if err := os.MkdirAll(pkgDir, 0o775); err != nil {
		return err
	}
	_ = os.Chmod(pkgDir, 0o775)
	return nil
}

func (m *SoftwareManager) fileSHA256(fullPath string, size int64, modTime time.Time) (string, error) {
	modNano := modTime.UnixNano()
	m.mu.Lock()
	if m.hashCache != nil {
		if entry, ok := m.hashCache[fullPath]; ok && entry.size == size && entry.modNano == modNano {
			m.mu.Unlock()
			return entry.sha256, nil
		}
	}
	m.mu.Unlock()

	f, err := os.Open(fullPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))

	m.mu.Lock()
	if m.hashCache == nil {
		m.hashCache = make(map[string]softwareHashCacheEntry)
	}
	m.hashCache[fullPath] = softwareHashCacheEntry{size: size, modNano: modNano, sha256: sum}
	m.mu.Unlock()
	return sum, nil
}

// ScanPackage walks one package directory and computes file sizes and SHA-256 digests.
func (m *SoftwareManager) ScanPackage(ctx context.Context, slug string) (SoftwarePackageScan, error) {
	if !ValidSoftwareSlug(slug) {
		return SoftwarePackageScan{}, ErrInvalidSoftwareSlug
	}
	pkgDir := filepath.Join(m.root(), slug)
	info, err := os.Lstat(pkgDir)
	if errors.Is(err, os.ErrNotExist) {
		return SoftwarePackageScan{Slug: slug, Files: []SoftwareFileEntry{}}, nil
	}
	if err != nil {
		return SoftwarePackageScan{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return SoftwarePackageScan{}, ErrSoftwareUnsafePath
	}

	var files []SoftwareFileEntry
	var totalBytes int64
	err = filepath.WalkDir(pkgDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if p == pkgDir {
			return nil
		}
		rel, err := filepath.Rel(pkgDir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if isIgnoredSoftwareEntry(relSlash) {
			if d.IsDir() {
				return filepath.SkipDir
			}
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
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		sum, err := m.fileSHA256(p, fi.Size(), fi.ModTime())
		if err != nil {
			return err
		}
		files = append(files, SoftwareFileEntry{
			Path:    relSlash,
			Size:    fi.Size(),
			SHA256:  sum,
			ModTime: fi.ModTime().UTC(),
		})
		totalBytes += fi.Size()
		return nil
	})
	if err != nil {
		return SoftwarePackageScan{}, err
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
	if files == nil {
		files = []SoftwareFileEntry{}
	}
	return SoftwarePackageScan{
		Slug:       slug,
		Files:      files,
		FileCount:  len(files),
		TotalBytes: totalBytes,
	}, nil
}

// ScanAll scans every valid package subdirectory under /var/lib/omb/software.
func (m *SoftwareManager) ScanAll(ctx context.Context) ([]SoftwarePackageScan, error) {
	root := m.root()
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []SoftwarePackageScan{}, nil
	}
	if err != nil {
		return nil, err
	}
	var slugs []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !ValidSoftwareSlug(name) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() {
			continue
		}
		slugs = append(slugs, name)
	}
	sort.Strings(slugs)
	out := make([]SoftwarePackageScan, 0, len(slugs))
	for _, slug := range slugs {
		scan, err := m.ScanPackage(ctx, slug)
		if err != nil {
			return nil, err
		}
		out = append(out, scan)
	}
	return out, nil
}

// DeleteEntry removes a file or subdirectory inside a package directory.
func (m *SoftwareManager) DeleteEntry(ctx context.Context, slug, rawRel string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidSoftwareSlug(slug) {
		return ErrInvalidSoftwareSlug
	}
	rel, err := sanitizeSoftwareRelPath(rawRel)
	if err != nil || rel == "" {
		return ErrSoftwareUnsafePath
	}
	pkgDir := filepath.Join(m.root(), slug)
	target := filepath.Join(pkgDir, filepath.FromSlash(rel))
	if !isPathWithinDir(pkgDir, target) {
		return ErrSoftwareUnsafePath
	}
	if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		return ErrSoftwareNotFound
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	// Prune empty parent directories up to pkgDir.
	cur := filepath.Dir(target)
	for cur != pkgDir && isPathWithinDir(pkgDir, cur) {
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			break
		}
		_ = os.Remove(cur)
		cur = filepath.Dir(cur)
	}
	m.notifyMutation()
	return nil
}

// DeletePackage removes the entire package directory.
func (m *SoftwareManager) DeletePackage(ctx context.Context, slug string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidSoftwareSlug(slug) {
		return ErrInvalidSoftwareSlug
	}
	pkgDir := filepath.Join(m.root(), slug)
	if !isPathWithinDir(m.root(), pkgDir) {
		return ErrSoftwareUnsafePath
	}
	if err := os.RemoveAll(pkgDir); err != nil {
		return err
	}
	m.notifyMutation()
	return nil
}

func isPathWithinDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SaveUploadedFile saves a single stream into pkgDir/relPath or unpacks a ZIP archive.
func (m *SoftwareManager) SaveUploadedFile(ctx context.Context, slug, rawRel string, r io.Reader, unpackZIP bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.EnsurePackageDir(slug); err != nil {
		return err
	}
	rel, err := sanitizeSoftwareRelPath(rawRel)
	if err != nil || rel == "" {
		return ErrSoftwareUnsafePath
	}
	if isIgnoredSoftwareEntry(rel) {
		return nil
	}
	pkgDir := filepath.Join(m.root(), slug)

	if unpackZIP && strings.HasSuffix(strings.ToLower(rel), ".zip") {
		tmp, err := os.CreateTemp("", "omb-sw-zip-*.zip")
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		n, copyErr := io.Copy(tmp, io.LimitReader(r, MaxSoftwarePackageBytes+1))
		closeErr := tmp.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n > MaxSoftwarePackageBytes {
			return ErrSoftwareTooLarge
		}
		if err := extractSoftwareZIP(ctx, tmpPath, pkgDir); err != nil {
			return err
		}
		m.notifyMutation()
		return nil
	}

	dst := filepath.Join(pkgDir, filepath.FromSlash(rel))
	if !isPathWithinDir(pkgDir, dst) {
		return ErrSoftwareUnsafePath
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o775); err != nil {
		return err
	}
	tmpPath := dst + ".omb-part-" + randomHex(4)
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o664)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(r, MaxSoftwarePackageBytes+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil || n > MaxSoftwarePackageBytes {
		_ = os.Remove(tmpPath)
		if n > MaxSoftwarePackageBytes {
			return ErrSoftwareTooLarge
		}
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	m.notifyMutation()
	return nil
}

func extractSoftwareZIP(ctx context.Context, zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	var totalBytes int64
	fileCount := 0
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return ErrSoftwareUnsafePath
		}
		rel, err := sanitizeSoftwareRelPath(f.Name)
		if err != nil {
			return err
		}
		if rel == "" || isIgnoredSoftwareEntry(rel) {
			continue
		}
		fileCount++
		if fileCount > MaxSoftwareFiles {
			return ErrSoftwareTooLarge
		}
		dst := filepath.Join(destDir, filepath.FromSlash(rel))
		if !isPathWithinDir(destDir, dst) {
			return ErrSoftwareUnsafePath
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o775); err != nil {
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
		remaining := MaxSoftwarePackageBytes - totalBytes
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
		if totalBytes > MaxSoftwarePackageBytes {
			return ErrSoftwareTooLarge
		}
	}
	return nil
}

// WritePackageZIP streams all files in a package directory as an uncompressed ZIP (zip.Store).
func (m *SoftwareManager) WritePackageZIP(ctx context.Context, slug string, w io.Writer) error {
	scan, err := m.ScanPackage(ctx, slug)
	if err != nil {
		return err
	}
	if len(scan.Files) == 0 {
		return ErrSoftwareExportEmpty
	}
	zw := zip.NewWriter(w)
	pkgDir := filepath.Join(m.root(), slug)
	for _, entry := range scan.Files {
		if err := ctx.Err(); err != nil {
			_ = zw.Close()
			return err
		}
		fullPath := filepath.Join(pkgDir, filepath.FromSlash(entry.Path))
		hdr := &zip.FileHeader{
			Name:     entry.Path,
			Method:   zip.Store,
			Modified: entry.ModTime,
		}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			return err
		}
		f, err := os.Open(fullPath)
		if err != nil {
			_ = zw.Close()
			return err
		}
		_, copyErr := io.Copy(fw, f)
		_ = f.Close()
		if copyErr != nil {
			_ = zw.Close()
			return copyErr
		}
	}
	return zw.Close()
}

// HandlerWithSoftware mounts /software/* routes on the omb-agent Unix socket handler.
func HandlerWithSoftware(next http.Handler, mgr *SoftwareManager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/software") {
			next.ServeHTTP(w, r)
			return
		}
		if mgr == nil {
			http.Error(w, "software manager unavailable", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/software/scan" && r.Method == http.MethodGet {
			scans, err := mgr.ScanAll(r.Context())
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(scans)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/software/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) == 0 || !ValidSoftwareSlug(parts[0]) {
			http.Error(w, "invalid software slug", http.StatusBadRequest)
			return
		}
		slug := parts[0]
		action := ""
		if len(parts) == 2 {
			action = parts[1]
		}

		switch {
		case action == "scan" && r.Method == http.MethodGet:
			scan, err := mgr.ScanPackage(r.Context(), slug)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(scan)
			return

		case action == "ensure" && r.Method == http.MethodPost:
			if err := mgr.EnsurePackageDir(slug); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return

		case action == "upload" && r.Method == http.MethodPost:
			unpackZIP := r.URL.Query().Get("unpack_zip") == "1"
			mr, err := r.MultipartReader()
			if err != nil {
				http.Error(w, "multipart form required", http.StatusBadRequest)
				return
			}
			uploaded := 0
			for {
				part, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if part.FormName() == "unpack_zip" {
					val, _ := io.ReadAll(io.LimitReader(part, 16))
					_ = part.Close()
					if strings.TrimSpace(string(val)) == "1" {
						unpackZIP = true
					}
					continue
				}
				if part.FormName() != "file" {
					_ = part.Close()
					continue
				}
				relName := part.FileName()
				if relName == "" {
					_ = part.Close()
					continue
				}
				err = mgr.SaveUploadedFile(r.Context(), slug, relName, part, unpackZIP)
				_ = part.Close()
				if err != nil {
					status := http.StatusBadRequest
					if errors.Is(err, ErrSoftwareTooLarge) {
						status = http.StatusRequestEntityTooLarge
					}
					http.Error(w, err.Error(), status)
					return
				}
				uploaded++
			}
			if uploaded == 0 {
				http.Error(w, "no files uploaded", http.StatusBadRequest)
				return
			}
			scan, err := mgr.ScanPackage(r.Context(), slug)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(scan)
			return

		case action == "entry" && r.Method == http.MethodDelete:
			rel := r.URL.Query().Get("path")
			if err := mgr.DeleteEntry(r.Context(), slug, rel); err != nil {
				status := http.StatusBadRequest
				if errors.Is(err, ErrSoftwareNotFound) {
					status = http.StatusNotFound
				}
				http.Error(w, err.Error(), status)
				return
			}
			scan, err := mgr.ScanPackage(r.Context(), slug)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(scan)
			return

		case action == "" && r.Method == http.MethodDelete:
			if err := mgr.DeletePackage(r.Context(), slug); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return

		case action == "export" && r.Method == http.MethodGet:
			scan, err := mgr.ScanPackage(r.Context(), slug)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if len(scan.Files) == 0 {
				http.Error(w, ErrSoftwareExportEmpty.Error(), http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, slug))
			_ = mgr.WritePackageZIP(r.Context(), slug, w)
			return

		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	})
}
