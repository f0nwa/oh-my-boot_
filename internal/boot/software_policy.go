package boot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultSoftwareRoot        = "/var/lib/omb/software"
	SoftwareInstallTokenTTL    = 8 * 3600 // seconds (8 hours)
	SoftwareActionCopy         = "copy"
	SoftwareActionInstall      = "install"
	SoftwareActionCopyInstall  = "copy_and_install"
	SoftwareContextSystem      = "system"
	SoftwareContextUser        = "user"
)

// SoftwarePolicyFile describes one file inside a software package synced from omb-control.
type SoftwarePolicyFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// SoftwarePolicyPackage describes one software package synced from omb-control.
type SoftwarePolicyPackage struct {
	Slug           string               `json:"slug"`
	Name           string               `json:"name"`
	TargetOS       string               `json:"target_os"`
	ActionMode     string               `json:"action_mode"`
	ExecContext    string               `json:"exec_context"`
	FirstUserOnly  bool                 `json:"first_user_only,omitempty"`
	DestDirWindows string               `json:"dest_dir_windows,omitempty"`
	DestDirUbuntu  string               `json:"dest_dir_ubuntu,omitempty"`
	InstallCommand string               `json:"install_command,omitempty"`
	SuccessCodes   []int                `json:"success_codes,omitempty"`
	TimeoutSeconds int                  `json:"timeout_seconds,omitempty"`
	Files          []SoftwarePolicyFile `json:"files,omitempty"`
}

// SoftwarePolicy is the full post-install software policy synced from omb-control.
type SoftwarePolicy struct {
	Packages      map[string]SoftwarePolicyPackage `json:"packages,omitempty"`
	Installations map[int64][]string               `json:"installations,omitempty"`
}

// SoftwareManifest is returned to the client by GET /boot/software/manifest?token=...
type SoftwareManifest struct {
	InstallationID int64                   `json:"installation_id"`
	OSKind         string                  `json:"os_kind"`
	Packages       []SoftwarePolicyPackage `json:"packages"`
}

// SoftwareManager persists SoftwarePolicy and resolves files under /var/lib/omb/software.
type SoftwareManager struct {
	mu      sync.RWMutex
	path    string
	rootDir string
	policy  SoftwarePolicy
}

// NewSoftwareManager loads SoftwarePolicy from path if present.
func NewSoftwareManager(policyPath, rootDir string) *SoftwareManager {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = DefaultSoftwareRoot
	}
	m := &SoftwareManager{
		path:    policyPath,
		rootDir: rootDir,
	}
	if policyPath != "" {
		if raw, err := os.ReadFile(policyPath); err == nil {
			var p SoftwarePolicy
			if json.Unmarshal(raw, &p) == nil {
				if validated, err := validateSoftwarePolicy(p); err == nil {
					m.policy = validated
				}
			}
		}
	}
	return m
}

func validSoftwareSlug(slug string) bool {
	if len(slug) == 0 || len(slug) > 64 || strings.Contains(slug, "..") {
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

func cleanSoftwareFilePath(raw string) (string, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || strings.HasPrefix(s, "/") {
		return "", false
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", false
	}
	return cleaned, true
}

func validateSoftwarePolicy(p SoftwarePolicy) (SoftwarePolicy, error) {
	out := SoftwarePolicy{
		Packages:      make(map[string]SoftwarePolicyPackage, len(p.Packages)),
		Installations: make(map[int64][]string, len(p.Installations)),
	}
	for key, pkg := range p.Packages {
		slug := strings.TrimSpace(pkg.Slug)
		if slug == "" {
			slug = strings.TrimSpace(key)
		}
		if !validSoftwareSlug(slug) {
			return SoftwarePolicy{}, fmt.Errorf("invalid software slug %q", slug)
		}
		pkg.Slug = slug
		if pkg.TimeoutSeconds <= 0 {
			pkg.TimeoutSeconds = 600
		}
		if len(pkg.SuccessCodes) == 0 {
			pkg.SuccessCodes = []int{0, 3010}
		}
		cleanFiles := make([]SoftwarePolicyFile, 0, len(pkg.Files))
		for _, f := range pkg.Files {
			cp, ok := cleanSoftwareFilePath(f.Path)
			if !ok {
				continue
			}
			f.Path = cp
			cleanFiles = append(cleanFiles, f)
		}
		pkg.Files = cleanFiles
		out.Packages[slug] = pkg
	}
	for instID, slugs := range p.Installations {
		if instID <= 0 || len(slugs) == 0 {
			continue
		}
		var cleanSlugs []string
		seen := make(map[string]bool, len(slugs))
		for _, s := range slugs {
			s = strings.TrimSpace(s)
			if _, ok := out.Packages[s]; ok && !seen[s] {
				seen[s] = true
				cleanSlugs = append(cleanSlugs, s)
			}
		}
		if len(cleanSlugs) > 0 {
			out.Installations[instID] = cleanSlugs
		}
	}
	return out, nil
}

func cloneSoftwarePolicy(p SoftwarePolicy) SoftwarePolicy {
	out := SoftwarePolicy{
		Packages:      make(map[string]SoftwarePolicyPackage, len(p.Packages)),
		Installations: make(map[int64][]string, len(p.Installations)),
	}
	for k, v := range p.Packages {
		cp := v
		if len(v.Files) > 0 {
			cp.Files = append([]SoftwarePolicyFile(nil), v.Files...)
		}
		if len(v.SuccessCodes) > 0 {
			cp.SuccessCodes = append([]int(nil), v.SuccessCodes...)
		}
		out.Packages[k] = cp
	}
	for k, v := range p.Installations {
		out.Installations[k] = append([]string(nil), v...)
	}
	return out
}

// Current returns a deep copy of the active SoftwarePolicy.
func (m *SoftwareManager) Current() SoftwarePolicy {
	if m == nil {
		return SoftwarePolicy{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneSoftwarePolicy(m.policy)
}

// Update validates, persists, and activates a new SoftwarePolicy.
func (m *SoftwareManager) Update(p SoftwarePolicy) error {
	if m == nil {
		return fmt.Errorf("software manager unavailable")
	}
	validated, err := validateSoftwarePolicy(p)
	if err != nil {
		return err
	}
	if m.path != "" {
		data, err := json.MarshalIndent(validated, "", "  ")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(m.path), 0o750); err != nil {
			return err
		}
		tmp := m.path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o640); err != nil {
			return err
		}
		if err := os.Rename(tmp, m.path); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	m.mu.Lock()
	m.policy = validated
	m.mu.Unlock()
	return nil
}

// HasPackagesForInstallation reports whether installationID has any assigned software packages.
func (m *SoftwareManager) HasPackagesForInstallation(installationID int64) bool {
	if m == nil || installationID <= 0 {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.policy.Installations[installationID]) > 0
}

// ManifestForInstallation returns the ordered packages assigned to installationID matching osKind.
func (m *SoftwareManager) ManifestForInstallation(installationID int64, osKind string) SoftwareManifest {
	res := SoftwareManifest{
		InstallationID: installationID,
		OSKind:         osKind,
		Packages:       []SoftwarePolicyPackage{},
	}
	if m == nil || installationID <= 0 {
		return res
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, slug := range m.policy.Installations[installationID] {
		pkg, ok := m.policy.Packages[slug]
		if !ok {
			continue
		}
		if pkg.TargetOS != "" && pkg.TargetOS != "any" && osKind != "" && pkg.TargetOS != osKind {
			continue
		}
		cp := pkg
		cp.Files = append([]SoftwarePolicyFile(nil), pkg.Files...)
		cp.SuccessCodes = append([]int(nil), pkg.SuccessCodes...)
		res.Packages = append(res.Packages, cp)
	}
	return res
}

// ResolveAuthorizedFile checks that slug is assigned to installationID and returns
// the verified absolute disk path inside rootDir without following symlinks outside root.
func (m *SoftwareManager) ResolveAuthorizedFile(installationID int64, slug, rawRel string) (string, bool) {
	if m == nil || installationID <= 0 || !validSoftwareSlug(slug) {
		return "", false
	}
	rel, ok := cleanSoftwareFilePath(rawRel)
	if !ok {
		return "", false
	}
	m.mu.RLock()
	slugs := m.policy.Installations[installationID]
	allowed := false
	for _, s := range slugs {
		if s == slug {
			allowed = true
			break
		}
	}
	m.mu.RUnlock()
	if !allowed {
		return "", false
	}

	rootClean := filepath.Clean(m.rootDir)
	pkgDir := filepath.Join(rootClean, slug)
	target := filepath.Join(pkgDir, filepath.FromSlash(rel))
	r, err := filepath.Rel(pkgDir, target)
	if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", false
	}
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	return target, true
}

func peekSoftwareToken(r *http.Request, publisher *Publisher) (InstallReportToken, bool) {
	if publisher == nil || !publisher.Access().Allows(r.RemoteAddr) {
		return InstallReportToken{}, false
	}
	raw := strings.TrimSpace(r.URL.Query().Get("token"))
	if raw == "" {
		raw = strings.TrimSpace(r.URL.Query().Get("t"))
	}
	hash, ok := HashInstallReportToken(raw)
	if !ok {
		return InstallReportToken{}, false
	}
	peeker, ok := publisher.InstallReportTokens().(InstallReportTokenPeeker)
	if !ok {
		return InstallReportToken{}, false
	}
	tok, found, err := peeker.PeekInstallReportToken(r.Context(), hash, time.Now().UTC())
	if err != nil || !found {
		return InstallReportToken{}, false
	}
	return tok, true
}

func handleSoftwareManifest(publisher *Publisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		tok, ok := peekSoftwareToken(r, publisher)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		manifest := publisher.Software().ManifestForInstallation(tok.InstallationID, tok.OSKind)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(manifest)
	}
}

func handleSoftwareFile(publisher *Publisher, transfers *Transfers, record func(Event)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		tok, ok := peekSoftwareToken(r, publisher)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/boot/software/file/")
		slash := strings.IndexByte(rest, '/')
		if slash <= 0 || slash >= len(rest)-1 {
			http.NotFound(w, r)
			return
		}
		slug := rest[:slash]
		rel := rest[slash+1:]
		diskPath, allowed := publisher.Software().ResolveAuthorizedFile(tok.InstallationID, slug, rel)
		if !allowed {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(diskPath)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		transferPath := "/boot/software/file/" + slug + "/" + rel
		tid, live := transfers.startWithCancel(transferPath, r.RemoteAddr, info.Size(), cancelWriterDeadline(w))
		defer transfers.finish(tid)
		w.Header().Set("Cache-Control", "no-store")
		dw := &idleDeadlineWriter{ResponseWriter: w, rc: http.NewResponseController(w), idle: assetWriteIdleTimeout}
		sw := &statusWriter{ResponseWriter: dw}
		cf := countingFile{File: f, sent: &live.sent, lastActivity: &live.lastActivity, canceled: &live.canceled}
		http.ServeContent(sw, r, filepath.Base(diskPath), info.ModTime(), cf)
		if record != nil {
			ev := Event{
				Kind:       "software",
				Path:       transferPath,
				RemoteAddr: r.RemoteAddr,
				MAC:        tok.MAC,
				MachineKey: tok.MachineKey,
				At:         time.Now().UTC(),
				Status:     sw.status,
				Bytes:      sw.bytes,
			}
			if r.Method == http.MethodGet {
				ev.Size = info.Size()
			}
			record(ev)
		}
	}
}

func handleSoftwareReport(publisher *Publisher, record func(Event)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		tok, ok := peekSoftwareToken(r, publisher)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		slug := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("slug")))
		if !validSoftwareSlug(slug) {
			http.Error(w, "invalid slug", http.StatusBadRequest)
			return
		}
		status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
		switch status {
		case "installed", "copied", "staged_for_user", "failed":
		default:
			status = "failed"
		}
		ctxMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("context")))
		if ctxMode != SoftwareContextUser {
			ctxMode = SoftwareContextSystem
		}
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if code != "" {
			if _, err := strconv.Atoi(code); err != nil {
				code = ""
			}
		}
		pkgName := slug
		for _, p := range publisher.Software().ManifestForInstallation(tok.InstallationID, "").Packages {
			if p.Slug == slug && strings.TrimSpace(p.Name) != "" {
				pkgName = strings.TrimSpace(p.Name)
				break
			}
		}
		if record != nil {
			q := url.Values{}
			q.Set("slug", slug)
			if pkgName != "" && pkgName != slug {
				q.Set("name", pkgName)
			}
			q.Set("context", ctxMode)
			q.Set("status", status)
			if code != "" {
				q.Set("code", code)
			}
			if tok.InstallationID > 0 {
				q.Set("installation", strconv.FormatInt(tok.InstallationID, 10))
			}
			record(Event{
				Kind:       "software_run",
				Path:       "/boot/software/report?" + q.Encode(),
				RemoteAddr: r.RemoteAddr,
				MAC:        tok.MAC,
				MachineKey: tok.MachineKey,
				At:         time.Now().UTC(),
				Status:     http.StatusOK,
			})
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
