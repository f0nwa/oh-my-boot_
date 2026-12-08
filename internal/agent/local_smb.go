package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"omb/internal/network"
)

// IsValidLocalSMBUsername checks whether a web or external (LDAP/OIDC) username
// is safe to write inside a quoted samba-usermap.conf entry.
func IsValidLocalSMBUsername(name string) bool {
	if name == "" || strings.TrimSpace(name) != name {
		return false
	}
	if utf8.RuneCountInString(name) > 64 {
		return false
	}
	switch name[0] {
	case '@', '&', '+':
		return false
	}
	lower := strings.ToLower(name)
	if lower == "omb-iso" || lower == "omb-images" || lower == "root" || strings.HasPrefix(lower, "omb-fs-") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
		switch r {
		case '"', '=', ';', '#', '\\', '/', '*', '?':
			return false
		}
	}
	return true
}

// ValidateLocalSMBConfig checks config fields before applying or accepting over HTTP.
func ValidateLocalSMBConfig(cfg LocalSMBConfig) error {
	if cfg.ListenIP != "" && net.ParseIP(cfg.ListenIP) == nil {
		return fmt.Errorf("invalid listen IP")
	}
	seenID := make(map[int64]struct{}, len(cfg.Users))
	seenName := make(map[string]struct{}, len(cfg.Users))
	for _, u := range cfg.Users {
		if u.ID <= 0 {
			return fmt.Errorf("invalid user ID")
		}
		if _, dup := seenID[u.ID]; dup {
			return fmt.Errorf("duplicate user ID")
		}
		seenID[u.ID] = struct{}{}
		if !IsValidLocalSMBUsername(u.Username) {
			return fmt.Errorf("invalid username")
		}
		lower := strings.ToLower(u.Username)
		if _, dup := seenName[lower]; dup {
			return fmt.Errorf("duplicate username")
		}
		seenName[lower] = struct{}{}
		if u.Mode != "ro" && u.Mode != "rw" {
			return fmt.Errorf("invalid user access mode")
		}
	}
	return nil
}

type LocalSMBUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Mode     string `json:"mode"`
}

type LocalSMBConfig struct {
	Enabled     bool           `json:"enabled"`
	ListenIP    string         `json:"listen_ip"`
	ReadOnlyAll bool           `json:"read_only_all"`
	Users       []LocalSMBUser `json:"users"`
}

type LocalSMBPasswordRequest struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type CommandRunner interface {
	Run(ctx context.Context, input, name string, args ...string) ([]byte, error)
}

type LocalSMBManager struct {
	mu               sync.Mutex
	SMBConfPath      string
	UserMapPath      string
	NetworkStatePath string
	StatePath        string
	LocalISORoot     string
	OSDriversRoot    string
	SoftwareRoot     string
	CustomConfDir    string
	ControlEnvPath   string
	Runner           CommandRunner
}

// LocalSMBReloadResult summarizes custom include files applied by Reload.
type LocalSMBReloadResult struct {
	Included []string `json:"included"`
	Warnings []string `json:"warnings,omitempty"`
}

func (m *LocalSMBManager) runner() CommandRunner {
	if m.Runner != nil {
		return m.Runner
	}
	return ExecDriverCommandRunner{}
}

func (m *LocalSMBManager) smbConfPath() string {
	if m.SMBConfPath != "" {
		return m.SMBConfPath
	}
	return "/etc/samba/smb.conf"
}

func (m *LocalSMBManager) userMapPath() string {
	if m.UserMapPath != "" {
		return m.UserMapPath
	}
	return "/etc/omb/samba-usermap.conf"
}

func (m *LocalSMBManager) networkStatePath() string {
	if m.NetworkStatePath != "" {
		return m.NetworkStatePath
	}
	return "/var/lib/omb/agent/network.json"
}

func (m *LocalSMBManager) statePath() string {
	if m.StatePath != "" {
		return m.StatePath
	}
	return "/var/lib/omb/agent/local-smb.json"
}

func (m *LocalSMBManager) saveState(cfg LocalSMBConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal local smb state: %w", err)
	}
	_ = os.MkdirAll(filepath.Dir(m.statePath()), 0o750)
	if err := writeAtomic(m.statePath(), data, 0o600); err != nil {
		return fmt.Errorf("write local smb state: %w", err)
	}
	return nil
}

func (m *LocalSMBManager) loadState() (LocalSMBConfig, error) {
	data, err := os.ReadFile(m.statePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LocalSMBConfig{Enabled: false}, nil
		}
		return LocalSMBConfig{}, fmt.Errorf("read local smb state: %w", err)
	}
	var cfg LocalSMBConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return LocalSMBConfig{}, fmt.Errorf("parse local smb state: %w", err)
	}
	return cfg, nil
}

func (m *LocalSMBManager) localISORoot() string {
	if m.LocalISORoot != "" {
		return m.LocalISORoot
	}
	return "/var/lib/omb/images/iso"
}

func (m *LocalSMBManager) osDriversRoot() string {
	if m.OSDriversRoot != "" {
		return m.OSDriversRoot
	}
	return DefaultOSDriversRoot
}

func (m *LocalSMBManager) softwareRoot() string {
	if m.SoftwareRoot != "" {
		return m.SoftwareRoot
	}
	return DefaultSoftwareRoot
}

func (m *LocalSMBManager) customConfDir() string {
	if m.CustomConfDir != "" {
		return m.CustomConfDir
	}
	return "/etc/samba/omb-custom.d"
}

func (m *LocalSMBManager) controlEnvPath() string {
	if m.ControlEnvPath != "" {
		return m.ControlEnvPath
	}
	return DefaultControlEnvPath
}

func (m *LocalSMBManager) readManagementIP() string {
	raw, err := os.ReadFile(m.controlEnvPath())
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "OMB_CONTROL_LISTEN=") {
			continue
		}
		val := strings.Trim(strings.TrimPrefix(line, "OMB_CONTROL_LISTEN="), `"' `)
		host, _, err := net.SplitHostPort(val)
		if err == nil && net.ParseIP(host) != nil {
			return host
		}
	}
	return ""
}

func validateCustomSMBFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file")
	}
	if info.Size() > 256<<10 {
		return fmt.Errorf("file exceeds 256 KiB limit")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			switch sec {
			case "global", "ombwinpe", "ombisos", "iso", "os-drivers", "software":
				return fmt.Errorf("forbidden section [%s]", sec)
			}
			continue
		}
		if eq := strings.IndexByte(line, '='); eq > 0 {
			key := strings.ToLower(strings.TrimSpace(line[:eq]))
			if key == "include" {
				return fmt.Errorf("nested include directive is not allowed")
			}
		}
	}
	return nil
}

func (m *LocalSMBManager) discoverCustomSMBIncludes(ctx context.Context, baseConf string) (included []string, warnings []string) {
	dir := m.customConfDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".conf") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	runner := m.runner()
	for _, name := range names {
		fullPath := filepath.Join(dir, name)
		if err := validateCustomSMBFile(fullPath); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		probeConf := baseConf + "\ninclude = " + fullPath + "\n"
		tmp, err := os.CreateTemp("", "omb-smb-custom-*.conf")
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		tmpPath := tmp.Name()
		_, wErr := tmp.WriteString(probeConf)
		cErr := tmp.Close()
		if wErr != nil || cErr != nil {
			_ = os.Remove(tmpPath)
			warnings = append(warnings, fmt.Sprintf("%s: write probe failed", name))
			continue
		}
		out, testErr := runner.Run(ctx, "", "testparm", "-s", tmpPath)
		_ = os.Remove(tmpPath)
		if testErr != nil {
			msg := strings.TrimSpace(string(out))
			if msg != "" {
				warnings = append(warnings, fmt.Sprintf("%s: testparm failed: %s", name, msg))
			} else {
				warnings = append(warnings, fmt.Sprintf("%s: testparm failed: %v", name, testErr))
			}
			continue
		}
		included = append(included, fullPath)
	}
	return included, warnings
}

func (m *LocalSMBManager) readNetworkConfig() (iface, hostsAllow string, allowAny bool) {
	data, err := os.ReadFile(m.networkStatePath())
	if err != nil {
		return "", "", false
	}
	var cfg network.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", "", false
	}
	iface = strings.TrimSpace(cfg.Interface)
	switch cfg.EffectiveClientAccess() {
	case network.ClientAccessAny:
		return iface, "", true
	case network.ClientAccessSubnets:
		if allowed := cfg.EffectiveAllowedSubnets(); len(allowed) > 0 {
			hostsAllow = strings.Join(allowed, " ")
		}
	default:
		hostsAllow = strings.TrimSpace(cfg.Subnet)
	}
	return iface, hostsAllow, false
}

type localSMBFileSnapshot struct {
	path   string
	data   []byte
	mode   os.FileMode
	exists bool
}

func captureLocalSMBSnapshot(path string, defaultMode os.FileMode) localSMBFileSnapshot {
	snap := localSMBFileSnapshot{path: path, mode: defaultMode}
	info, err := os.Stat(path)
	if err != nil {
		return snap
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return snap
	}
	snap.data = data
	snap.mode = info.Mode().Perm()
	snap.exists = true
	return snap
}

func restoreLocalSMBSnapshots(snaps ...localSMBFileSnapshot) {
	for _, s := range snaps {
		if s.exists {
			_ = writeAtomic(s.path, s.data, s.mode)
		} else {
			_ = os.Remove(s.path)
		}
	}
}

func (m *LocalSMBManager) ApplyConfig(ctx context.Context, cfg LocalSMBConfig) error {
	if err := ValidateLocalSMBConfig(cfg); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	pxeIface, pxeSubnet, allowAny := m.readNetworkConfig()
	runner := m.runner()

	smbSnap := captureLocalSMBSnapshot(m.smbConfPath(), 0o644)
	mapSnap := captureLocalSMBSnapshot(m.userMapPath(), 0o600)
	stateSnap := captureLocalSMBSnapshot(m.statePath(), 0o644)

	if !cfg.Enabled {
		baseConf := renderDisabledSMBConf(pxeIface, pxeSubnet, allowAny, "", nil)
		customIncludes, _ := m.discoverCustomSMBIncludes(ctx, baseConf)
		mgmtIP := ""
		if len(customIncludes) > 0 {
			mgmtIP = cfg.ListenIP
			if mgmtIP == "" {
				mgmtIP = m.readManagementIP()
			}
		}
		conf := renderDisabledSMBConf(pxeIface, pxeSubnet, allowAny, mgmtIP, customIncludes)
		if err := m.writeValidatedSMBConf(ctx, conf); err != nil {
			restoreLocalSMBSnapshots(smbSnap, mapSnap, stateSnap)
			return err
		}
		if err := m.saveState(cfg); err != nil {
			restoreLocalSMBSnapshots(smbSnap, mapSnap, stateSnap)
			return err
		}

		_, _ = runner.Run(ctx, "", "smbcontrol", "smbd", "close-share", "iso")
		_, _ = runner.Run(ctx, "", "smbcontrol", "smbd", "close-share", "os-drivers")
		_, _ = runner.Run(ctx, "", "smbcontrol", "smbd", "close-share", "software")
		if len(customIncludes) > 0 {
			if err := m.enableAndReloadSMBD(ctx); err != nil {
				restoreLocalSMBSnapshots(smbSnap, mapSnap, stateSnap)
				return err
			}
			return nil
		}
		_, activeErr := runner.Run(ctx, "", "systemctl", "is-active", "smbd")
		if out, err := runner.Run(ctx, "", "systemctl", "try-restart", "smbd"); err != nil {
			if activeErr == nil {
				restoreLocalSMBSnapshots(smbSnap, mapSnap, stateSnap)
				msg := strings.TrimSpace(string(out))
				if msg != "" {
					return fmt.Errorf("restart smbd after disable: %w: %s", err, msg)
				}
				return fmt.Errorf("restart smbd after disable: %w", err)
			}
		}
		_, _ = runner.Run(ctx, "", "smbcontrol", "smbd", "reload-config")
		return nil
	}

	users := append([]LocalSMBUser(nil), cfg.Users...)
	sort.Slice(users, func(i, j int) bool {
		return users[i].ID < users[j].ID
	})

	if err := os.MkdirAll(m.localISORoot(), 0770); err != nil && !errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("create local iso directory: %w", err)
	}

	for _, u := range users {
		unixUser := fmt.Sprintf("omb-fs-%d", u.ID)
		if err := ensureLocalSMBUnixUser(ctx, runner, unixUser); err != nil {
			return err
		}
	}

	var usermap strings.Builder
	validCount := 0
	for _, u := range users {
		if u.Mode == "ro" || u.Mode == "rw" {
			validCount++
			fmt.Fprintf(&usermap, "!omb-fs-%d = \"%s\"\n", u.ID, u.Username)
		}
	}
	if err := os.MkdirAll(filepath.Dir(m.userMapPath()), 0755); err != nil {
		return fmt.Errorf("create usermap directory: %w", err)
	}
	if err := writeAtomic(m.userMapPath(), []byte(usermap.String()), 0600); err != nil {
		return fmt.Errorf("write samba-usermap.conf: %w", err)
	}

	baseEnabled := renderEnabledSMBConf(renderSMBOptions{
		pxeIface:      pxeIface,
		pxeSubnet:     pxeSubnet,
		allowAny:      allowAny,
		listenIP:      cfg.ListenIP,
		userMapPath:   m.userMapPath(),
		isoRoot:       m.localISORoot(),
		osDriversRoot: m.osDriversRoot(),
		softwareRoot:  m.softwareRoot(),
		readOnlyAll:   cfg.ReadOnlyAll,
		users:         users,
	})
	customIncludes, _ := m.discoverCustomSMBIncludes(ctx, baseEnabled)
	conf := renderEnabledSMBConf(renderSMBOptions{
		pxeIface:       pxeIface,
		pxeSubnet:      pxeSubnet,
		allowAny:       allowAny,
		listenIP:       cfg.ListenIP,
		userMapPath:    m.userMapPath(),
		isoRoot:        m.localISORoot(),
		osDriversRoot:  m.osDriversRoot(),
		softwareRoot:   m.softwareRoot(),
		readOnlyAll:    cfg.ReadOnlyAll,
		users:          users,
		customIncludes: customIncludes,
	})

	if err := m.writeValidatedSMBConf(ctx, conf); err != nil {
		restoreLocalSMBSnapshots(smbSnap, mapSnap, stateSnap)
		return err
	}
	savedCfg := cfg
	savedCfg.Users = users
	if err := m.saveState(savedCfg); err != nil {
		restoreLocalSMBSnapshots(smbSnap, mapSnap, stateSnap)
		return err
	}

	if validCount == 0 {
		_, _ = runner.Run(ctx, "", "smbcontrol", "smbd", "close-share", "iso")
		_, _ = runner.Run(ctx, "", "smbcontrol", "smbd", "close-share", "os-drivers")
		_, _ = runner.Run(ctx, "", "smbcontrol", "smbd", "close-share", "software")
	}
	if err := m.enableAndReloadSMBD(ctx); err != nil {
		restoreLocalSMBSnapshots(smbSnap, mapSnap, stateSnap)
		return err
	}
	return nil
}

func (m *LocalSMBManager) SyncPXENetwork(ctx context.Context) error {
	_, err := m.Reload(ctx)
	return err
}

// Reload re-renders smb.conf incorporating any valid *.conf files from
// /etc/samba/omb-custom.d, reloads smbd, and reports included files and warnings.
func (m *LocalSMBManager) Reload(ctx context.Context) (LocalSMBReloadResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfg, err := m.loadState()
	if err != nil {
		return LocalSMBReloadResult{}, err
	}
	pxeIface, pxeSubnet, allowAny := m.readNetworkConfig()

	var conf string
	var customIncludes, warnings []string
	if cfg.Enabled {
		users := append([]LocalSMBUser(nil), cfg.Users...)
		sort.Slice(users, func(i, j int) bool {
			return users[i].ID < users[j].ID
		})
		baseConf := renderEnabledSMBConf(renderSMBOptions{
			pxeIface:      pxeIface,
			pxeSubnet:     pxeSubnet,
			allowAny:      allowAny,
			listenIP:      cfg.ListenIP,
			userMapPath:   m.userMapPath(),
			isoRoot:       m.localISORoot(),
			osDriversRoot: m.osDriversRoot(),
			readOnlyAll:   cfg.ReadOnlyAll,
			users:         users,
		})
		customIncludes, warnings = m.discoverCustomSMBIncludes(ctx, baseConf)
		conf = renderEnabledSMBConf(renderSMBOptions{
			pxeIface:       pxeIface,
			pxeSubnet:      pxeSubnet,
			allowAny:       allowAny,
			listenIP:       cfg.ListenIP,
			userMapPath:    m.userMapPath(),
			isoRoot:        m.localISORoot(),
			osDriversRoot:  m.osDriversRoot(),
			readOnlyAll:    cfg.ReadOnlyAll,
			users:          users,
			customIncludes: customIncludes,
		})
	} else {
		baseConf := renderDisabledSMBConf(pxeIface, pxeSubnet, allowAny, "", nil)
		customIncludes, warnings = m.discoverCustomSMBIncludes(ctx, baseConf)
		mgmtIP := ""
		if len(customIncludes) > 0 {
			mgmtIP = cfg.ListenIP
			if mgmtIP == "" {
				mgmtIP = m.readManagementIP()
			}
		}
		conf = renderDisabledSMBConf(pxeIface, pxeSubnet, allowAny, mgmtIP, customIncludes)
	}

	if err := m.writeValidatedSMBConf(ctx, conf); err != nil {
		return LocalSMBReloadResult{Included: customIncludes, Warnings: warnings}, err
	}
	if err := m.enableAndReloadSMBD(ctx); err != nil {
		return LocalSMBReloadResult{Included: customIncludes, Warnings: warnings}, err
	}
	if customIncludes == nil {
		customIncludes = []string{}
	}
	return LocalSMBReloadResult{Included: customIncludes, Warnings: warnings}, nil
}

// MigrateShareName rewrites a legacy [ombisos] section header in smb.conf to
// [ombwinpe] and reloads smbd. It is idempotent and returns nil if smb.conf
// does not exist or already uses [ombwinpe].
func (m *LocalSMBManager) MigrateShareName(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	raw, err := os.ReadFile(m.smbConfPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read smb.conf: %w", err)
	}
	lines := strings.Split(string(raw), "\n")
	hasNew := false
	hasLegacy := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "[ombwinpe]" {
			hasNew = true
		} else if trimmed == "[ombisos]" {
			hasLegacy = true
		}
	}
	if !hasLegacy || hasNew {
		return nil
	}
	for i, line := range lines {
		if strings.TrimSpace(line) == "[ombisos]" {
			lines[i] = strings.Replace(line, "[ombisos]", "[ombwinpe]", 1)
		}
	}
	updated := strings.Join(lines, "\n")

	candidate, err := writeCandidate(m.smbConfPath(), []byte(updated), 0o644)
	if err != nil {
		return fmt.Errorf("write smb.conf candidate: %w", err)
	}
	defer os.Remove(candidate)

	runner := m.runner()
	if out, err := runner.Run(ctx, "", "testparm", "-s", candidate); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("validate smb.conf with testparm: %w: %s", err, msg)
		}
		return fmt.Errorf("validate smb.conf with testparm: %w", err)
	}
	if err := os.Rename(candidate, m.smbConfPath()); err != nil {
		return fmt.Errorf("activate smb.conf: %w", err)
	}
	if out, err := runner.Run(ctx, "", "smbcontrol", "smbd", "reload-config"); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("reload smbd config: %w: %s", err, msg)
		}
		return fmt.Errorf("reload smbd config: %w", err)
	}
	return nil
}

func ensureLocalSMBUnixUser(ctx context.Context, runner CommandRunner, unixUser string) error {
	if _, err := runner.Run(ctx, "", "id", "-u", unixUser); err == nil {
		return nil
	}
	out, err := runner.Run(ctx, "", "useradd", "--system", "--no-create-home", "--shell", "/usr/sbin/nologin", "--comment", "omb-fs-user", unixUser)
	if err != nil {
		if _, idErr := runner.Run(ctx, "", "id", "-u", unixUser); idErr == nil {
			return nil
		}
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("create system user %s: %w: %s", unixUser, err, msg)
		}
		return fmt.Errorf("create system user %s: %w", unixUser, err)
	}
	return nil
}

func (m *LocalSMBManager) writeValidatedSMBConf(ctx context.Context, conf string) error {
	candidate, err := writeCandidate(m.smbConfPath(), []byte(conf), 0o644)
	if err != nil {
		return fmt.Errorf("write smb.conf candidate: %w", err)
	}
	defer os.Remove(candidate)

	runner := m.runner()
	if out, err := runner.Run(ctx, "", "testparm", "-s", candidate); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("validate smb.conf with testparm: %w: %s", err, msg)
		}
		return fmt.Errorf("validate smb.conf with testparm: %w", err)
	}
	if err := os.Rename(candidate, m.smbConfPath()); err != nil {
		return fmt.Errorf("activate smb.conf: %w", err)
	}
	return nil
}

func (m *LocalSMBManager) enableAndReloadSMBD(ctx context.Context) error {
	runner := m.runner()
	if out, err := runner.Run(ctx, "", "systemctl", "enable", "--now", "smbd"); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("enable smbd: %w: %s", err, msg)
		}
		return fmt.Errorf("enable smbd: %w", err)
	}
	if out, err := runner.Run(ctx, "", "systemctl", "try-restart", "smbd"); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("restart smbd: %w: %s", err, msg)
		}
		return fmt.Errorf("restart smbd: %w", err)
	}
	if out, err := runner.Run(ctx, "", "smbcontrol", "smbd", "reload-config"); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("reload smbd config: %w: %s", err, msg)
		}
		return fmt.Errorf("reload smbd config: %w", err)
	}
	return nil
}

func (m *LocalSMBManager) SetPassword(ctx context.Context, req LocalSMBPasswordRequest) error {
	if req.ID <= 0 {
		return fmt.Errorf("invalid user ID")
	}
	if !IsValidLocalSMBUsername(req.Username) {
		return fmt.Errorf("invalid username")
	}
	if len(req.Password) < 12 || strings.ContainsAny(req.Password, "\r\n") {
		return fmt.Errorf("password must be at least 12 characters and contain no newlines")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	runner := m.runner()
	unixUser := fmt.Sprintf("omb-fs-%d", req.ID)

	if err := ensureLocalSMBUnixUser(ctx, runner, unixUser); err != nil {
		return err
	}

	input := fmt.Sprintf("%s\n%s\n", req.Password, req.Password)
	if _, err := runner.Run(ctx, input, "smbpasswd", "-a", "-s", unixUser); err != nil {
		return fmt.Errorf("set smb password: %w", err)
	}

	return nil
}

func formatSMBInterfaces(parts ...string) string {
	seen := map[string]bool{"lo": true}
	out := []string{"lo"}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

func formatSMBHostsAllow(pxeSubnet string, allowAny bool) (string, bool) {
	if allowAny {
		return "", false
	}
	pxeSubnet = strings.TrimSpace(pxeSubnet)
	if pxeSubnet == "" {
		return "127.0.0.1", true
	}
	return "127.0.0.1 " + pxeSubnet, true
}

func appendCustomSMBIncludes(b *strings.Builder, includes []string) {
	if len(includes) == 0 {
		return
	}
	b.WriteString("\n# Custom shares from /etc/samba/omb-custom.d\n")
	for _, p := range includes {
		fmt.Fprintf(b, "include = %s\n", p)
	}
}

func renderDisabledSMBConf(pxeIface, pxeSubnet string, allowAny bool, mgmtIP string, customIncludes []string) string {
	var b strings.Builder
	b.WriteString("[global]\n")
	b.WriteString("   server role = standalone server\n")
	b.WriteString("   workgroup = WORKGROUP\n")
	b.WriteString("   security = user\n")
	b.WriteString("   map to guest = Never\n")
	if len(customIncludes) > 0 && mgmtIP != "" {
		fmt.Fprintf(&b, "   interfaces = %s\n", formatSMBInterfaces(pxeIface, mgmtIP))
	} else {
		fmt.Fprintf(&b, "   interfaces = %s\n", formatSMBInterfaces(pxeIface))
	}
	b.WriteString("   bind interfaces only = yes\n")
	if len(customIncludes) == 0 {
		if hostsAllow, ok := formatSMBHostsAllow(pxeSubnet, allowAny); ok {
			fmt.Fprintf(&b, "   hosts allow = %s\n", hostsAllow)
		}
	}
	b.WriteString("   smb ports = 445\n")
	b.WriteString("   server min protocol = SMB2_02\n")
	b.WriteString("   server signing = mandatory\n")
	b.WriteString("   deadtime = 5\n")
	b.WriteString("   socket options = TCP_NODELAY SO_KEEPALIVE TCP_KEEPIDLE=60 TCP_KEEPINTVL=15 TCP_KEEPCNT=4\n")
	b.WriteString("   load printers = no\n")
	b.WriteString("   printing = bsd\n")
	b.WriteString("   printcap name = /dev/null\n")
	b.WriteString("   disable spoolss = yes\n")
	b.WriteString("\n")
	b.WriteString("[ombwinpe]\n")
	b.WriteString("   path = /mnt/omb-iso/profiles\n")
	b.WriteString("   browseable = no\n")
	b.WriteString("   read only = yes\n")
	b.WriteString("   guest ok = no\n")
	b.WriteString("   valid users = omb-iso\n")
	if hostsAllow, ok := formatSMBHostsAllow(pxeSubnet, allowAny); ok {
		fmt.Fprintf(&b, "   hosts allow = %s\n", hostsAllow)
	}
	appendCustomSMBIncludes(&b, customIncludes)
	return b.String()
}

type renderSMBOptions struct {
	pxeIface       string
	pxeSubnet      string
	allowAny       bool
	listenIP       string
	userMapPath    string
	isoRoot        string
	osDriversRoot  string
	softwareRoot   string
	readOnlyAll    bool
	users          []LocalSMBUser
	customIncludes []string
}

func renderEnabledSMBConf(opts renderSMBOptions) string {
	var b strings.Builder
	b.WriteString("[global]\n")
	b.WriteString("   server role = standalone server\n")
	b.WriteString("   workgroup = WORKGROUP\n")
	b.WriteString("   security = user\n")
	b.WriteString("   map to guest = Never\n")

	if opts.listenIP != "" {
		fmt.Fprintf(&b, "   interfaces = %s\n", formatSMBInterfaces(opts.pxeIface, opts.listenIP))
		b.WriteString("   bind interfaces only = yes\n")
	} else {
		fmt.Fprintf(&b, "   interfaces = %s\n", formatSMBInterfaces(opts.pxeIface))
		b.WriteString("   bind interfaces only = no\n")
	}

	fmt.Fprintf(&b, "   username map = %s\n", opts.userMapPath)
	b.WriteString("   smb ports = 445\n")
	b.WriteString("   server min protocol = SMB2_02\n")
	b.WriteString("   server signing = mandatory\n")
	b.WriteString("   deadtime = 5\n")
	b.WriteString("   socket options = TCP_NODELAY SO_KEEPALIVE TCP_KEEPIDLE=60 TCP_KEEPINTVL=15 TCP_KEEPCNT=4\n")
	b.WriteString("   load printers = no\n")
	b.WriteString("   printing = bsd\n")
	b.WriteString("   printcap name = /dev/null\n")
	b.WriteString("   disable spoolss = yes\n")
	b.WriteString("\n")
	b.WriteString("[ombwinpe]\n")
	b.WriteString("   path = /mnt/omb-iso/profiles\n")
	b.WriteString("   browseable = no\n")
	b.WriteString("   read only = yes\n")
	b.WriteString("   guest ok = no\n")
	b.WriteString("   valid users = omb-iso\n")
	if hostsAllow, ok := formatSMBHostsAllow(opts.pxeSubnet, opts.allowAny); ok {
		fmt.Fprintf(&b, "   hosts allow = %s\n", hostsAllow)
	}
	b.WriteString("\n")
	b.WriteString("[iso]\n")
	fmt.Fprintf(&b, "   path = %s\n", opts.isoRoot)
	b.WriteString("   browseable = yes\n")
	if opts.readOnlyAll {
		b.WriteString("   read only = yes\n")
	} else {
		b.WriteString("   read only = no\n")
	}
	b.WriteString("   guest ok = no\n")

	var validUsers []string
	var readList []string
	var writeList []string

	for _, u := range opts.users {
		unixUser := fmt.Sprintf("omb-fs-%d", u.ID)
		if u.Mode == "ro" {
			validUsers = append(validUsers, unixUser)
			readList = append(readList, unixUser)
		} else if u.Mode == "rw" {
			validUsers = append(validUsers, unixUser)
			if opts.readOnlyAll {
				readList = append(readList, unixUser)
			} else {
				writeList = append(writeList, unixUser)
			}
		}
	}

	if len(validUsers) == 0 {
		b.WriteString("   available = no\n")
	} else {
		fmt.Fprintf(&b, "   valid users = %s\n", strings.Join(validUsers, " "))
		if len(readList) > 0 {
			fmt.Fprintf(&b, "   read list = %s\n", strings.Join(readList, " "))
		}
		if len(writeList) > 0 {
			fmt.Fprintf(&b, "   write list = %s\n", strings.Join(writeList, " "))
		}
	}

	b.WriteString("   force user = omb-images\n")
	b.WriteString("   force group = omb-images\n")
	b.WriteString("   create mask = 0664\n")
	b.WriteString("   force create mode = 0664\n")
	b.WriteString("   directory mask = 2770\n")
	b.WriteString("   force directory mode = 2770\n")
	b.WriteString("   veto files = /._*/.DS_Store/Thumbs.db/desktop.ini/\n")
	b.WriteString("   delete veto files = yes\n")

	osDriversRoot := opts.osDriversRoot
	if osDriversRoot == "" {
		osDriversRoot = DefaultOSDriversRoot
	}
	b.WriteString("\n")
	b.WriteString("[os-drivers]\n")
	fmt.Fprintf(&b, "   path = %s\n", osDriversRoot)
	b.WriteString("   browseable = yes\n")
	if opts.readOnlyAll {
		b.WriteString("   read only = yes\n")
	} else {
		b.WriteString("   read only = no\n")
	}
	b.WriteString("   guest ok = no\n")
	if len(validUsers) == 0 {
		b.WriteString("   available = no\n")
	} else {
		fmt.Fprintf(&b, "   valid users = %s\n", strings.Join(validUsers, " "))
		if len(readList) > 0 {
			fmt.Fprintf(&b, "   read list = %s\n", strings.Join(readList, " "))
		}
		if len(writeList) > 0 {
			fmt.Fprintf(&b, "   write list = %s\n", strings.Join(writeList, " "))
		}
	}
	b.WriteString("   force user = omb-images\n")
	b.WriteString("   force group = omb-images\n")
	b.WriteString("   create mask = 0664\n")
	b.WriteString("   force create mode = 0664\n")
	b.WriteString("   directory mask = 2775\n")
	b.WriteString("   force directory mode = 2775\n")
	b.WriteString("   veto files = /._*/.DS_Store/Thumbs.db/desktop.ini/\n")
	b.WriteString("   delete veto files = yes\n")

	softwareRoot := opts.softwareRoot
	if softwareRoot == "" {
		softwareRoot = DefaultSoftwareRoot
	}
	b.WriteString("\n")
	b.WriteString("[software]\n")
	fmt.Fprintf(&b, "   path = %s\n", softwareRoot)
	b.WriteString("   browseable = yes\n")
	if opts.readOnlyAll {
		b.WriteString("   read only = yes\n")
	} else {
		b.WriteString("   read only = no\n")
	}
	b.WriteString("   guest ok = no\n")
	if len(validUsers) == 0 {
		b.WriteString("   available = no\n")
	} else {
		fmt.Fprintf(&b, "   valid users = %s\n", strings.Join(validUsers, " "))
		if len(readList) > 0 {
			fmt.Fprintf(&b, "   read list = %s\n", strings.Join(readList, " "))
		}
		if len(writeList) > 0 {
			fmt.Fprintf(&b, "   write list = %s\n", strings.Join(writeList, " "))
		}
	}
	b.WriteString("   force user = omb-images\n")
	b.WriteString("   force group = omb-images\n")
	b.WriteString("   create mask = 0664\n")
	b.WriteString("   force create mode = 0664\n")
	b.WriteString("   directory mask = 2775\n")
	b.WriteString("   force directory mode = 2775\n")
	b.WriteString("   veto files = /._*/.DS_Store/Thumbs.db/desktop.ini/\n")
	b.WriteString("   delete veto files = yes\n")
	appendCustomSMBIncludes(&b, opts.customIncludes)

	return b.String()
}
