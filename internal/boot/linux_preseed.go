package boot

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LinuxInstallationConfig holds the published runtime configuration for one linux_iso installation.
type LinuxInstallationConfig struct {
	InstallationID int64  `json:"installation_id"`
	Title          string `json:"title,omitempty"`
	Family         string `json:"family"`
	RepoMode       string `json:"repo_mode"`
	RepoSourceID   int64  `json:"repo_source_id,omitempty"`
	RepoSourceSHA  string `json:"repo_source_sha,omitempty"`
	MirrorURL      string `json:"mirror_url,omitempty"`
	AnswerSHA256   string `json:"answer_sha256,omitempty"`
	PreseedContent string `json:"preseed_content,omitempty"`
}

// LinuxConfigManager stores published linux_iso configurations on disk and in memory.
type LinuxConfigManager struct {
	mu       sync.RWMutex
	path     string
	repoRoot string
	configs  map[int64]LinuxInstallationConfig
}

// NewLinuxConfigManager loads persisted Linux installation configs if present.
func NewLinuxConfigManager(path, repoRoot string) *LinuxConfigManager {
	if repoRoot == "" {
		repoRoot = DefaultLinuxRepoRoot
	}
	m := &LinuxConfigManager{
		path:     path,
		repoRoot: repoRoot,
		configs:  map[int64]LinuxInstallationConfig{},
	}
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			var loaded map[int64]LinuxInstallationConfig
			if json.Unmarshal(raw, &loaded) == nil && loaded != nil {
				m.configs = loaded
			}
		}
	}
	return m
}

// RepoRoot returns the base directory for read-only mounted Linux repository ISOs.
func (m *LinuxConfigManager) RepoRoot() string {
	if m == nil || m.repoRoot == "" {
		return DefaultLinuxRepoRoot
	}
	return m.repoRoot
}

// Replace atomically updates all published Linux installation configs.
func (m *LinuxConfigManager) Replace(next map[int64]LinuxInstallationConfig) error {
	if m == nil {
		return nil
	}
	cleaned := make(map[int64]LinuxInstallationConfig, len(next))
	for id, cfg := range next {
		if id <= 0 {
			continue
		}
		cfg.InstallationID = id
		cleaned[id] = cfg
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.path != "" {
		raw, err := json.MarshalIndent(cleaned, "", "  ")
		if err != nil {
			return err
		}
		raw = append(raw, '\n')
		if err := os.MkdirAll(filepath.Dir(m.path), 0o750); err != nil {
			return err
		}
		tmp := m.path + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o640); err != nil {
			return err
		}
		if err := os.Rename(tmp, m.path); err != nil {
			return err
		}
	}
	m.configs = cleaned
	return nil
}

// Get returns the published config for an installation ID.
func (m *LinuxConfigManager) Get(instID int64) (LinuxInstallationConfig, bool) {
	if m == nil || instID <= 0 {
		return LinuxInstallationConfig{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	cfg, ok := m.configs[instID]
	return cfg, ok
}

// RenderPreseed dynamically injects local HTTP repo directives (or external mirror)
// and OMB post-install bootstrap into a Debian preseed.cfg.
func RenderPreseed(cfg LinuxInstallationConfig, host, token string) []byte {
	host = sanitizeReportEndpointHost(host)
	base := strings.ReplaceAll(cfg.PreseedContent, "\r\n", "\n")
	base = strings.ReplaceAll(base, "\r", "\n")

	var extra strings.Builder

	// 1. APT repository directives.
	switch cfg.RepoMode {
	case "iso":
		if host != "" && cfg.RepoSourceID > 0 && validSHA256(cfg.RepoSourceSHA) {
			extra.WriteString("\n# OMB local HTTP ISO repository\n")
			extra.WriteString("d-i mirror/country string manual\n")
			extra.WriteString("d-i mirror/protocol string http\n")
			extra.WriteString("d-i mirror/http/hostname string " + host + "\n")
			extra.WriteString(fmt.Sprintf("d-i mirror/http/directory string /assets/linux-repo/%d/%s\n", cfg.RepoSourceID, cfg.RepoSourceSHA))
			extra.WriteString("d-i mirror/http/proxy string\n")
			extra.WriteString("d-i apt-setup/cdrom/set-first boolean false\n")
			extra.WriteString("d-i apt-setup/use_mirror boolean true\n")
			extra.WriteString("d-i debian-installer/allow_unauthenticated boolean true\n")
		}
	case "mirror":
		if cfg.MirrorURL != "" && !preseedSetsKey(base, "mirror/http/hostname") {
			mHost, mDir := splitMirrorURL(cfg.MirrorURL)
			if mHost != "" {
				extra.WriteString("\n# OMB configured Debian mirror\n")
				extra.WriteString("d-i mirror/country string manual\n")
				extra.WriteString("d-i mirror/protocol string http\n")
				extra.WriteString("d-i mirror/http/hostname string " + mHost + "\n")
				extra.WriteString("d-i mirror/http/directory string " + mDir + "\n")
			}
		}
	}

	out := base
	if extra.Len() > 0 {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += extra.String()
	}

	// 2. Post-install bootstrap (OMBReport + /software + local_boot).
	if host != "" && token != "" {
		ombCmd := fmt.Sprintf("wget -qO- 'http://%s/boot/linux-postinstall.sh?token=%s&installation=%d' | sh || true", host, token, cfg.InstallationID)
		out = mergePreseedLateCommand(out, ombCmd)
	}
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out)
}

func preseedSetsKey(content, key string) bool {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) >= 2 && fields[1] == key {
			return true
		}
	}
	return false
}

func splitMirrorURL(raw string) (host, dir string) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "https://")
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		host = s[:idx]
		dir = s[idx:]
	} else {
		host = s
		dir = "/debian"
	}
	if dir == "" || dir == "/" {
		dir = "/debian"
	}
	return host, dir
}

// mergePreseedLateCommand merges ombCmd into an existing d-i preseed/late_command
// directive (supporting trailing backslash continuations) or appends a new one.
func mergePreseedLateCommand(content, ombCmd string) string {
	lines := strings.Split(content, "\n")
	foundStart := -1
	foundEnd := -1
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) >= 3 && fields[0] == "d-i" && fields[1] == "preseed/late_command" && fields[2] == "string" {
			foundStart = i
			end := i
			for end < len(lines)-1 && strings.HasSuffix(strings.TrimRight(lines[end], " \t"), `\`) {
				end++
			}
			foundEnd = end
		}
	}
	if foundStart < 0 {
		if content != "" && !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		return content + "\n# OMB post-install bootstrap (OMBReport + software + local_boot)\nd-i preseed/late_command string " + ombCmd + "\n"
	}
	// Append "; <ombCmd>" to the last line of the existing late_command block.
	last := strings.TrimRight(lines[foundEnd], " \t")
	if strings.HasSuffix(last, ";") {
		lines[foundEnd] = last + " " + ombCmd
	} else {
		lines[foundEnd] = last + "; " + ombCmd
	}
	return strings.Join(lines, "\n")
}

// BuildLinuxPostinstallScript returns a POSIX sh script executed inside debian-installer
// (BusyBox ash) during preseed/late_command before reboot.
func BuildLinuxPostinstallScript(host, token string, instID int64) string {
	host = sanitizeReportEndpointHost(host)
	endpoint := "http://" + host + "/boot/install-report"
	reportScript := buildUbuntuInstallReportScript(endpoint, token)
	scriptB64 := base64.StdEncoding.EncodeToString([]byte(reportScript))
	unitB64 := base64.StdEncoding.EncodeToString([]byte(ubuntuInstallReportUnit))

	return fmt.Sprintf(`#!/bin/sh
set -u
mkdir -p /target/usr/local/sbin /target/etc/systemd/system
printf '%%s' '%s' | (base64 -d 2>/dev/null || in-target base64 -d) > /target/usr/local/sbin/omb-install-report.sh
chmod 0700 /target/usr/local/sbin/omb-install-report.sh
printf '%%s' '%s' | (base64 -d 2>/dev/null || in-target base64 -d) > /target/etc/systemd/system/omb-install-report.service
in-target systemctl enable omb-install-report.service >/dev/null 2>&1 || \
  (mkdir -p /target/etc/systemd/system/multi-user.target.wants && ln -sf /etc/systemd/system/omb-install-report.service /target/etc/systemd/system/multi-user.target.wants/omb-install-report.service) || true
MAC=""
for p in /sys/class/net/*/address; do
  iface=$(basename "$(dirname "$p")")
  [ "$iface" = "lo" ] && continue
  a=$(cat "$p" 2>/dev/null || true)
  if [ -n "$a" ] && [ "$a" != "00:00:00:00:00:00" ]; then MAC="$a"; break; fi
done
wget -qO- --post-data="installation=%d&mac=${MAC}&stage=done" "http://%s/boot/linux-stage" >/dev/null 2>&1 || true
exit 0
`, scriptB64, unitB64, instID, host)
}

// RenderKickstart dynamically injects Anaconda url --url= (if not already set)
// and a %post block that installs OMBReport + /software and signals stage=done.
func RenderKickstart(cfg LinuxInstallationConfig, host, token string) []byte {
	host = sanitizeReportEndpointHost(host)
	base := strings.ReplaceAll(cfg.PreseedContent, "\r\n", "\n")
	base = strings.ReplaceAll(base, "\r", "\n")

	var header strings.Builder
	if !kickstartSetsSource(base) {
		switch cfg.RepoMode {
		case "iso":
			if host != "" && cfg.RepoSourceID > 0 && validSHA256(cfg.RepoSourceSHA) {
				header.WriteString("# OMB local HTTP ISO repository\n")
				header.WriteString(fmt.Sprintf("url --url=\"http://%s/assets/linux-repo/%d/%s\"\n\n", host, cfg.RepoSourceID, cfg.RepoSourceSHA))
			}
		case "mirror":
			if cfg.MirrorURL != "" {
				m := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(cfg.MirrorURL), "http://"), "https://")
				if m != "" {
					header.WriteString("# OMB configured repository mirror\n")
					header.WriteString(fmt.Sprintf("url --url=\"http://%s\"\n\n", m))
				}
			}
		}
	}

	out := header.String() + base
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}

	if host != "" && token != "" {
		endpoint := "http://" + host + "/boot/install-report"
		reportScript := buildUbuntuInstallReportScript(endpoint, token)
		scriptB64 := base64.StdEncoding.EncodeToString([]byte(reportScript))
		unitB64 := base64.StdEncoding.EncodeToString([]byte(ubuntuInstallReportUnit))
		out += fmt.Sprintf(`
# OMB post-install bootstrap (OMBReport + software + local_boot)
%%post --log=/root/omb-post.log
mkdir -p /usr/local/sbin /etc/systemd/system
printf '%%s' '%s' | base64 -d > /usr/local/sbin/omb-install-report.sh
chmod 0700 /usr/local/sbin/omb-install-report.sh
printf '%%s' '%s' | base64 -d > /etc/systemd/system/omb-install-report.service
systemctl enable omb-install-report.service >/dev/null 2>&1 || \
  (mkdir -p /etc/systemd/system/multi-user.target.wants && ln -sf /etc/systemd/system/omb-install-report.service /etc/systemd/system/multi-user.target.wants/omb-install-report.service) || true
MAC=""
for p in /sys/class/net/*/address; do
  iface=$(basename "$(dirname "$p")")
  [ "$iface" = "lo" ] && continue
  a=$(cat "$p" 2>/dev/null || true)
  if [ -n "$a" ] && [ "$a" != "00:00:00:00:00:00" ]; then MAC="$a"; break; fi
done
(curl -fsS -X POST -d "installation=%d&mac=${MAC}&stage=done" "http://%s/boot/linux-stage" || wget -qO- --post-data="installation=%d&mac=${MAC}&stage=done" "http://%s/boot/linux-stage") >/dev/null 2>&1 || true
%%end
`, scriptB64, unitB64, cfg.InstallationID, host, cfg.InstallationID, host)
	}
	return []byte(out)
}

func kickstartSetsSource(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "url", "nfs", "cdrom", "harddrive", "ostreesetup", "liveimg":
			return true
		}
	}
	return false
}

// RenderAlterator normalizes an ALT Linux Alterator autoinstall.scm script.
func RenderAlterator(cfg LinuxInstallationConfig) []byte {
	out := strings.ReplaceAll(cfg.PreseedContent, "\r\n", "\n")
	out = strings.ReplaceAll(out, "\r", "\n")
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out)
}

func handleLinuxPreseed(publisher *Publisher, record func(Event)) http.HandlerFunc {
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
		// Path: /boot/linux/{inst_id}/{ans_sha}/mac/{mac}/{preseed.cfg|ks.cfg|autoinstall.scm}
		rest := strings.TrimPrefix(r.URL.Path, "/boot/linux/")
		parts := strings.Split(rest, "/")
		if len(parts) != 5 || !canonicalPositiveID(parts[0]) || !validSHA256(parts[1]) || parts[2] != "mac" || (parts[4] != "preseed.cfg" && parts[4] != "ks.cfg" && parts[4] != "autoinstall.scm") {
			http.NotFound(w, r)
			return
		}
		instID, _ := strconv.ParseInt(parts[0], 10, 64)
		ansSHA := parts[1]
		rawMAC := parts[3]
		fileKind := parts[4]

		cfg, ok := publisher.LinuxConfig().Get(instID)
		if !ok || cfg.AnswerSHA256 != ansSHA {
			http.NotFound(w, r)
			return
		}

		var token string
		if r.Method == http.MethodGet {
			token, _ = issueInstallReportToken(r.Context(), publisher, rawMAC, r.RemoteAddr, instID, InstallReportOSUbuntu)
		}
		var body []byte
		switch fileKind {
		case "ks.cfg":
			body = RenderKickstart(cfg, r.Host, token)
		case "autoinstall.scm":
			body = RenderAlterator(cfg)
		default:
			body = RenderPreseed(cfg, r.Host, token)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
		if record != nil {
			mac, _ := NormalizeMAC(rawMAC)
			record(Event{
				Kind:       "asset",
				Path:       r.URL.Path,
				MAC:        mac,
				RemoteAddr: r.RemoteAddr,
				At:         time.Now().UTC(),
				Status:     http.StatusOK,
				Bytes:      int64(len(body)),
				Size:       int64(len(body)),
			})
		}
	}
}

func handleLinuxPostinstall(publisher *Publisher) http.HandlerFunc {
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
		token := strings.TrimSpace(r.URL.Query().Get("token"))
		if !validPostinstallToken(token) {
			http.Error(w, "invalid token", http.StatusBadRequest)
			return
		}
		var instID int64
		if rawID := strings.TrimSpace(r.URL.Query().Get("installation")); rawID != "" {
			if v, err := strconv.ParseInt(rawID, 10, 64); err == nil && v > 0 {
				instID = v
			}
		}
		script := BuildLinuxPostinstallScript(r.Host, token, instID)
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(script))
		}
	}
}

func handleLinuxStage(publisher *Publisher, record func(Event)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		stage := strings.TrimSpace(r.FormValue("stage"))
		if stage == "" || len(stage) > 64 {
			http.Error(w, "invalid stage request", http.StatusBadRequest)
			return
		}
		var instID int64
		if rawID := strings.TrimSpace(r.FormValue("installation")); rawID != "" {
			if v, err := strconv.ParseInt(rawID, 10, 64); err == nil && v > 0 {
				instID = v
			}
		}
		mac, _ := NormalizeMAC(r.FormValue("mac"))
		if record != nil {
			record(Event{
				Kind:       "linux_stage",
				Path:       stage,
				MAC:        mac,
				RemoteAddr: r.RemoteAddr,
				At:         time.Now().UTC(),
				Status:     http.StatusNoContent,
			})
		}
		if stage == "done" && instID > 0 && mac != "" {
			if lb := publisher.LocalBootStore(); lb != nil {
				if _, ok := publisher.AfterInstall().ServerMarksOnChoice(instID); ok {
					_ = lb.SetLocalBootChoice(r.Context(), LocalBootMark{
						MachineKey:     "mac:" + mac,
						MAC:            mac,
						InstallationID: instID,
						Source:         LocalBootSourceChoice,
						SetAt:          time.Now().UTC(),
					})
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func validPostinstallToken(s string) bool {
	if len(s) < 16 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
