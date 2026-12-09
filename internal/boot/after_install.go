package boot

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	AfterInstallServerMenu  = "menu"
	AfterInstallServerPause = "pause"
	AfterInstallServerDisk  = "disk"

	DefaultAfterInstallPauseSeconds = 3
	minAfterInstallPauseSeconds     = 1
	maxAfterInstallPauseSeconds     = 30

	defaultLocalBootWindowMinutes = 60
	minLocalBootWindowMinutes     = 5
	maxLocalBootWindowMinutes     = 1440

	AfterInstallInherit = "inherit"
	AfterInstallOn      = "on"
	AfterInstallOff     = "off"

	LocalBootSourceChoice = "choice"
	LocalBootSourceManual = "manual"
)

// AfterInstallInstallationPolicy holds per-installation overrides synced from Control.
type AfterInstallInstallationPolicy struct {
	ID        int64  `json:"id"`
	Title     string `json:"title,omitempty"`
	IsService bool   `json:"is_service,omitempty"`
	Server    string `json:"server,omitempty"`
	Client    string `json:"client,omitempty"`
}

// AfterInstallPolicy is the full global + per-installation policy synced from Control.
type AfterInstallPolicy struct {
	ServerMode             string                                   `json:"server_mode"`
	PauseSeconds           int                                      `json:"pause_seconds"`
	LocalBootWindowMinutes int                                      `json:"local_boot_window_minutes"`
	ClientUEFIFirst        bool                                     `json:"client_uefi_first"`
	ReportDisabled         bool                                     `json:"report_disabled,omitempty"`
	Installations          map[int64]AfterInstallInstallationPolicy `json:"installations,omitempty"`
}

// LocalBootMark records that a machine (by MachineKey) should boot from local disk on PXE.
type LocalBootMark struct {
	MachineKey     string    `json:"machine_key"`
	MAC            string    `json:"mac,omitempty"`
	InstallationID int64     `json:"installation_id"`
	Source         string    `json:"source"`
	SetBy          string    `json:"set_by,omitempty"`
	SetAt          time.Time `json:"set_at"`
}

// EffectiveGate is the resolved gate behavior for one machine at boot time.
type EffectiveGate struct {
	Mode              string    `json:"mode"`
	PauseSeconds      int       `json:"pause_seconds"`
	InstallationTitle string    `json:"installation_title,omitempty"`
	Active            bool      `json:"active"`
	Suspended         bool      `json:"suspended"`
	Expired           bool      `json:"expired"`
	ExpiresAt         time.Time `json:"expires_at,omitzero"`
	Reason            string    `json:"reason,omitempty"`
}

// LocalBootStore persists per-machine local-boot marks owned by omb-boot.
type LocalBootStore interface {
	GetLocalBootMark(ctx context.Context, key string) (LocalBootMark, bool, error)
	ListLocalBootMarks(ctx context.Context) ([]LocalBootMark, error)
	SetLocalBootMark(ctx context.Context, mark LocalBootMark) error
	SetLocalBootChoice(ctx context.Context, mark LocalBootMark) error
	DeleteLocalBootMark(ctx context.Context, key string) error
	DeleteLocalBootChoice(ctx context.Context, key string) error
	DeleteLocalBootChoiceIfUnchanged(ctx context.Context, mark LocalBootMark) (bool, error)
}

// NormalizeMAC parses any standard 6-byte Ethernet MAC into lowercase colon form.
func NormalizeMAC(raw string) (string, bool) {
	hw, err := net.ParseMAC(strings.TrimSpace(raw))
	if err != nil || len(hw) != 6 {
		return "", false
	}
	s := strings.ToLower(hw.String())
	if s == "00:00:00:00:00:00" {
		return "", false
	}
	return s, true
}

func defaultAfterInstallPolicy() AfterInstallPolicy {
	return AfterInstallPolicy{
		ServerMode:             AfterInstallServerPause,
		PauseSeconds:           DefaultAfterInstallPauseSeconds,
		LocalBootWindowMinutes: defaultLocalBootWindowMinutes,
	}
}

func normalizeAfterInstallOverride(v string) (string, error) {
	switch strings.TrimSpace(v) {
	case "", AfterInstallInherit:
		return AfterInstallInherit, nil
	case AfterInstallOn:
		return AfterInstallOn, nil
	case AfterInstallOff:
		return AfterInstallOff, nil
	default:
		return "", fmt.Errorf("invalid after-install override %q", v)
	}
}

func validateAfterInstallPolicy(p AfterInstallPolicy) (AfterInstallPolicy, error) {
	out := AfterInstallPolicy{
		ServerMode:             strings.TrimSpace(p.ServerMode),
		PauseSeconds:           p.PauseSeconds,
		LocalBootWindowMinutes: p.LocalBootWindowMinutes,
		ClientUEFIFirst:        p.ClientUEFIFirst,
		ReportDisabled:         p.ReportDisabled,
	}
	switch out.ServerMode {
	case "":
		out.ServerMode = AfterInstallServerPause
	case AfterInstallServerMenu, AfterInstallServerPause, AfterInstallServerDisk:
	default:
		return AfterInstallPolicy{}, fmt.Errorf("invalid after-install server mode %q", p.ServerMode)
	}
	if out.PauseSeconds == 0 {
		out.PauseSeconds = DefaultAfterInstallPauseSeconds
	}
	if out.PauseSeconds < minAfterInstallPauseSeconds || out.PauseSeconds > maxAfterInstallPauseSeconds {
		return AfterInstallPolicy{}, fmt.Errorf("after-install pause must be between %d and %d seconds", minAfterInstallPauseSeconds, maxAfterInstallPauseSeconds)
	}
	if out.LocalBootWindowMinutes == 0 {
		out.LocalBootWindowMinutes = defaultLocalBootWindowMinutes
	}
	if out.LocalBootWindowMinutes < minLocalBootWindowMinutes || out.LocalBootWindowMinutes > maxLocalBootWindowMinutes {
		return AfterInstallPolicy{}, fmt.Errorf("local boot window must be between %d and %d minutes", minLocalBootWindowMinutes, maxLocalBootWindowMinutes)
	}
	if len(p.Installations) > 0 {
		out.Installations = make(map[int64]AfterInstallInstallationPolicy, len(p.Installations))
		for id, inst := range p.Installations {
			if id <= 0 {
				return AfterInstallPolicy{}, fmt.Errorf("invalid installation id %d", id)
			}
			srv, err := normalizeAfterInstallOverride(inst.Server)
			if err != nil {
				return AfterInstallPolicy{}, err
			}
			cli, err := normalizeAfterInstallOverride(inst.Client)
			if err != nil {
				return AfterInstallPolicy{}, err
			}
			inst.ID = id
			inst.Server = srv
			inst.Client = cli
			out.Installations[id] = inst
		}
	}
	return out, nil
}

func cloneAfterInstallPolicy(p AfterInstallPolicy) AfterInstallPolicy {
	cp := p
	if len(p.Installations) > 0 {
		cp.Installations = make(map[int64]AfterInstallInstallationPolicy, len(p.Installations))
		for k, v := range p.Installations {
			cp.Installations[k] = v
		}
	}
	return cp
}

// ResolveGate applies the manual mark or a current automatic mark, then
// resolves the per-installation override and global mode.
func (p AfterInstallPolicy) ResolveGate(mark LocalBootMark, hasMark bool, now time.Time) EffectiveGate {
	pause := p.PauseSeconds
	if pause < minAfterInstallPauseSeconds || pause > maxAfterInstallPauseSeconds {
		pause = DefaultAfterInstallPauseSeconds
	}
	globalMode := p.ServerMode
	if globalMode == "" {
		globalMode = AfterInstallServerPause
	}
	gate := EffectiveGate{Mode: AfterInstallServerMenu, PauseSeconds: pause}
	if !hasMark {
		return gate
	}
	activeMode := AfterInstallServerPause
	if globalMode == AfterInstallServerDisk {
		activeMode = AfterInstallServerDisk
	}
	if mark.Source == LocalBootSourceManual {
		gate.Mode = activeMode
		gate.Active = true
		gate.Reason = "manual"
		return gate
	}
	if mark.Source == LocalBootSourceChoice {
		window := p.LocalBootWindowMinutes
		if window < minLocalBootWindowMinutes || window > maxLocalBootWindowMinutes {
			window = defaultLocalBootWindowMinutes
		}
		gate.ExpiresAt = mark.SetAt.Add(time.Duration(window) * time.Minute)
		if !now.Before(gate.ExpiresAt) {
			gate.Expired = true
			gate.Reason = "expired"
			return gate
		}
	}

	inst := p.Installations[mark.InstallationID]
	gate.InstallationTitle = inst.Title
	switch {
	case inst.Server == AfterInstallOff:
		gate.Suspended = true
		gate.Reason = "installation_off"
	case inst.Server == AfterInstallOn:
		gate.Mode = activeMode
		gate.Active = true
		gate.Reason = "installation_on"
	case globalMode == AfterInstallServerMenu:
		gate.Suspended = true
		gate.Reason = "global_menu"
	default:
		gate.Mode = globalMode
		gate.Active = true
		gate.Reason = "global"
	}
	return gate
}

// ClientUEFIFirstFor reports whether UEFI boot-order injection is enabled for
// the given installation ID.
func (p AfterInstallPolicy) ClientUEFIFirstFor(installationID int64) bool {
	if inst, ok := p.Installations[installationID]; ok {
		if inst.IsService {
			return false
		}
		switch inst.Client {
		case AfterInstallOn:
			return true
		case AfterInstallOff:
			return false
		}
	}
	return p.ClientUEFIFirst
}

// ServerMarksOnChoice decides what /boot/choice should do with the machine's
// mark: "set", "clear", or "keep".
func (p AfterInstallPolicy) ServerMarksOnChoice(installationID int64) (string, bool) {
	if installationID <= 0 {
		return "keep", false
	}
	globalMode := p.ServerMode
	if globalMode == "" {
		globalMode = AfterInstallServerPause
	}
	if inst, ok := p.Installations[installationID]; ok {
		if inst.IsService {
			return "keep", true
		}
		switch inst.Server {
		case AfterInstallOn:
			return "set", true
		case AfterInstallOff:
			return "clear", true
		}
	}
	if globalMode == AfterInstallServerMenu {
		return "clear", true
	}
	return "set", true
}

// AfterInstallManager holds the active after-install policy in memory and
// persists updates atomically to a JSON file on disk.
type AfterInstallManager struct {
	mu     sync.RWMutex
	path   string
	policy AfterInstallPolicy
}

// NewAfterInstallManager loads any saved policy from path, falling back to defaults.
func NewAfterInstallManager(path string) *AfterInstallManager {
	m := &AfterInstallManager{
		path:   path,
		policy: defaultAfterInstallPolicy(),
	}
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			var saved AfterInstallPolicy
			if err := json.Unmarshal(data, &saved); err == nil {
				if normalized, err := validateAfterInstallPolicy(saved); err == nil {
					m.policy = normalized
				}
			}
		}
	}
	return m
}

func (m *AfterInstallManager) Current() AfterInstallPolicy {
	if m == nil {
		return defaultAfterInstallPolicy()
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneAfterInstallPolicy(m.policy)
}

func (m *AfterInstallManager) Update(p AfterInstallPolicy) error {
	if m == nil {
		return fmt.Errorf("after-install manager unavailable")
	}
	normalized, err := validateAfterInstallPolicy(p)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.path != "" {
		raw, err := json.Marshal(normalized)
		if err != nil {
			return err
		}
		dir := filepath.Dir(m.path)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(dir, ".after-install-*")
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		if err := tmp.Chmod(0o600); err != nil {
			tmp.Close()
			os.Remove(tmpPath)
			return err
		}
		if _, err := tmp.Write(raw); err != nil {
			tmp.Close()
			os.Remove(tmpPath)
			return err
		}
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			os.Remove(tmpPath)
			return err
		}
		if err := tmp.Close(); err != nil {
			os.Remove(tmpPath)
			return err
		}
		if err := os.Rename(tmpPath, m.path); err != nil {
			os.Remove(tmpPath)
			return err
		}
	}
	m.policy = normalized
	return nil
}

func (m *AfterInstallManager) ResolveGate(mark LocalBootMark, hasMark bool, now time.Time) EffectiveGate {
	return m.Current().ResolveGate(mark, hasMark, now)
}

func (m *AfterInstallManager) ServerMarksOnChoice(installationID int64) (string, bool) {
	return m.Current().ServerMarksOnChoice(installationID)
}

func (m *AfterInstallManager) ClientUEFIFirstFor(installationID int64) bool {
	return m.Current().ClientUEFIFirstFor(installationID)
}

// InstallReportEnabled reports whether automatic OS first-boot reporting is enabled.
func (m *AfterInstallManager) InstallReportEnabled() bool {
	return !m.Current().ReportDisabled
}

// MemoryLocalBootStore is a thread-safe in-memory LocalBootStore for tests and
// deployments without PostgreSQL.
type MemoryLocalBootStore struct {
	mu    sync.RWMutex
	marks map[string]LocalBootMark
}

func NewMemoryLocalBootStore() *MemoryLocalBootStore {
	return &MemoryLocalBootStore{marks: make(map[string]LocalBootMark)}
}

func normalizeLocalBootMarkKey(mark *LocalBootMark) (string, error) {
	if mark.MAC != "" {
		if normMAC, ok := NormalizeMAC(mark.MAC); ok {
			mark.MAC = normMAC
		} else {
			return "", fmt.Errorf("invalid MAC %q", mark.MAC)
		}
	}
	rawKey := mark.MachineKey
	if rawKey == "" {
		rawKey = mark.MAC
	}
	key, ok := NormalizeMachineKey(rawKey)
	if !ok {
		return "", fmt.Errorf("invalid machine key %q", rawKey)
	}
	mark.MachineKey = key
	return key, nil
}

func (s *MemoryLocalBootStore) GetLocalBootMark(_ context.Context, key string) (LocalBootMark, bool, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return LocalBootMark{}, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, found := s.marks[norm]
	return m, found, nil
}

func (s *MemoryLocalBootStore) ListLocalBootMarks(_ context.Context) ([]LocalBootMark, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]LocalBootMark, 0, len(s.marks))
	for _, m := range s.marks {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MachineKey < out[j].MachineKey })
	return out, nil
}

func (s *MemoryLocalBootStore) SetLocalBootMark(_ context.Context, mark LocalBootMark) error {
	key, err := normalizeLocalBootMarkKey(&mark)
	if err != nil {
		return err
	}
	if mark.Source != LocalBootSourceChoice && mark.Source != LocalBootSourceManual {
		return fmt.Errorf("invalid mark source %q", mark.Source)
	}
	if mark.SetAt.IsZero() {
		mark.SetAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks[key] = mark
	return nil
}

func (s *MemoryLocalBootStore) SetLocalBootChoice(_ context.Context, mark LocalBootMark) error {
	key, err := normalizeLocalBootMarkKey(&mark)
	if err != nil {
		return err
	}
	mark.Source = LocalBootSourceChoice
	if mark.SetAt.IsZero() {
		mark.SetAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, found := s.marks[key]; found && current.Source == LocalBootSourceManual {
		return nil
	}
	s.marks[key] = mark
	return nil
}

func (s *MemoryLocalBootStore) DeleteLocalBootMark(_ context.Context, key string) error {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return fmt.Errorf("invalid machine key %q", key)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.marks, norm)
	return nil
}

func (s *MemoryLocalBootStore) DeleteLocalBootChoice(_ context.Context, key string) error {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return fmt.Errorf("invalid machine key %q", key)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, found := s.marks[norm]; found && current.Source != LocalBootSourceManual {
		delete(s.marks, norm)
	}
	return nil
}

// DeleteLocalBootChoiceIfUnchanged leaves a concurrently replaced mark intact.
func (s *MemoryLocalBootStore) DeleteLocalBootChoiceIfUnchanged(_ context.Context, mark LocalBootMark) (bool, error) {
	key, err := normalizeLocalBootMarkKey(&mark)
	if err != nil {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, found := s.marks[key]
	if !found || current.Source != LocalBootSourceChoice || current.InstallationID != mark.InstallationID || !current.SetAt.Equal(mark.SetAt) {
		return false, nil
	}
	delete(s.marks, key)
	return true, nil
}
