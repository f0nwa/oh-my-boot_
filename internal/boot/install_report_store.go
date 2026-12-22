package boot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	InstallReportOSWindows = "windows"
	InstallReportOSUbuntu  = "ubuntu"

	InstallReportTokenTTL       = 4 * time.Hour
	installReportCleanupAfter   = 24 * time.Hour
	installReportCleanupSpacing = 10 * time.Minute
	installReportRawTokenBytes  = 32
	maxInstallReportsPerMAC     = 20
)

// InstallReportDriver describes one third-party OEM driver installed in the OS.
type InstallReportDriver struct {
	InfName    string `json:"inf"`
	DeviceName string `json:"device,omitempty"`
	Class      string `json:"class,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Version    string `json:"version,omitempty"`
}

// InstallReportProblemDevice describes a PnP device with Error or Unknown status.
type InstallReportProblemDevice struct {
	Name       string `json:"name"`
	Class      string `json:"class,omitempty"`
	Status     string `json:"status,omitempty"`
	InstanceID string `json:"instance_id,omitempty"`
}

// InstallReportCPU describes the machine processor collected on first OS boot.
type InstallReportCPU struct {
	Model   string `json:"model,omitempty"`
	Cores   int    `json:"cores,omitempty"`
	Threads int    `json:"threads,omitempty"`
	Sockets int    `json:"sockets,omitempty"`
}

// InstallReportRAMModule describes a single physical RAM module (DIMM/SO-DIMM).
type InstallReportRAMModule struct {
	Slot          string `json:"slot,omitempty"`
	CapacityBytes int64  `json:"capacity_bytes,omitempty"`
	Type          string `json:"type,omitempty"`
	SpeedMHz      int    `json:"speed_mhz,omitempty"`
	Manufacturer  string `json:"manufacturer,omitempty"`
	PartNumber    string `json:"part_number,omitempty"`
	Serial        string `json:"serial,omitempty"`
}

// InstallReportRAM describes system memory collected on first OS boot.
type InstallReportRAM struct {
	TotalBytes int64                    `json:"total_bytes,omitempty"`
	Type       string                   `json:"type,omitempty"`
	SpeedMHz   int                      `json:"speed_mhz,omitempty"`
	Modules    []InstallReportRAMModule `json:"modules,omitempty"`
}

// InstallReportDisk describes a physical storage drive (excluding USB/virtual media).
type InstallReportDisk struct {
	Model        string `json:"model,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	BusType      string `json:"bus_type,omitempty"`
	MediaType    string `json:"media_type,omitempty"`
	HealthStatus string `json:"health_status,omitempty"`
}

// InstallReportGPU describes a video adapter collected on first OS boot.
type InstallReportGPU struct {
	Name      string `json:"name,omitempty"`
	VRAMBytes int64  `json:"vram_bytes,omitempty"`
}

// InstallReportBIOS describes the firmware BIOS version and release date.
type InstallReportBIOS struct {
	Version string `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
}

// InstallReportMotherboard describes the system baseboard.
type InstallReportMotherboard struct {
	Manufacturer string `json:"manufacturer,omitempty"`
	Product      string `json:"product,omitempty"`
}

// InstallReportOSInfo describes the installed OS edition and build.
type InstallReportOSInfo struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Build   string `json:"build,omitempty"`
}

// InstallReportSecurity describes Secure Boot and TPM status observed in the OS.
type InstallReportSecurity struct {
	SecureBoot string `json:"secure_boot,omitempty"` // "enabled", "disabled", "unsupported"
	TPMPresent bool   `json:"tpm_present,omitempty"`
	TPMReady   bool   `json:"tpm_ready,omitempty"`
	TPMVersion string `json:"tpm_version,omitempty"`
}

// InstallReportBattery describes laptop battery health and wear.
type InstallReportBattery struct {
	Name       string `json:"name,omitempty"`
	Serial     string `json:"serial,omitempty"`
	DesignMWh  int64  `json:"design_mwh,omitempty"`
	FullMWh    int64  `json:"full_mwh,omitempty"`
	HealthPct  int    `json:"health_pct,omitempty"`
	CycleCount int    `json:"cycle_count,omitempty"`
}

// InstallReportNIC describes a physical network adapter (Ethernet or Wi-Fi).
type InstallReportNIC struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	MAC         string `json:"mac,omitempty"`
	MediaType   string `json:"media_type,omitempty"` // "Ethernet", "Wi-Fi"
}

// InstallReportHardware holds the machine hardware configuration snapshot.
type InstallReportHardware struct {
	BIOS        *InstallReportBIOS        `json:"bios,omitempty"`
	Motherboard *InstallReportMotherboard `json:"motherboard,omitempty"`
	OS          *InstallReportOSInfo      `json:"os,omitempty"`
	Security    *InstallReportSecurity    `json:"security,omitempty"`
	CPU         *InstallReportCPU         `json:"cpu,omitempty"`
	RAM         *InstallReportRAM         `json:"ram,omitempty"`
	Disks       []InstallReportDisk       `json:"disks,omitempty"`
	GPUs        []InstallReportGPU        `json:"gpus,omitempty"`
	Battery     *InstallReportBattery     `json:"battery,omitempty"`
	NICs        []InstallReportNIC        `json:"nics,omitempty"`
}

// IsEmpty reports whether no hardware information was collected.
func (h *InstallReportHardware) IsEmpty() bool {
	if h == nil {
		return true
	}
	hasBIOS := h.BIOS != nil && (h.BIOS.Version != "" || h.BIOS.Date != "")
	hasBoard := h.Motherboard != nil && (h.Motherboard.Manufacturer != "" || h.Motherboard.Product != "")
	hasOS := h.OS != nil && (h.OS.Name != "" || h.OS.Version != "" || h.OS.Build != "")
	hasSec := h.Security != nil && (h.Security.SecureBoot != "" || h.Security.TPMPresent || h.Security.TPMVersion != "")
	hasCPU := h.CPU != nil && (h.CPU.Model != "" || h.CPU.Cores > 0 || h.CPU.Threads > 0)
	hasRAM := h.RAM != nil && (h.RAM.TotalBytes > 0 || h.RAM.Type != "" || len(h.RAM.Modules) > 0)
	hasBat := h.Battery != nil && (h.Battery.DesignMWh > 0 || h.Battery.FullMWh > 0 || h.Battery.HealthPct > 0)
	return !hasBIOS && !hasBoard && !hasOS && !hasSec && !hasCPU && !hasRAM && !hasBat && len(h.Disks) == 0 && len(h.GPUs) == 0 && len(h.NICs) == 0
}

// InstallReportHardwareSnapshot is the latest hardware snapshot for a machine.
type InstallReportHardwareSnapshot struct {
	MachineKey string                `json:"machine_key"`
	MAC        string                `json:"mac"`
	OSKind     string                `json:"os_kind"`
	CreatedAt  time.Time             `json:"created_at"`
	Hardware   InstallReportHardware `json:"hardware"`
}

// InstallReportSoftwareResult describes the outcome of one post-install software package.
type InstallReportSoftwareResult struct {
	Slug       string `json:"slug"`
	Name       string `json:"name,omitempty"`
	Context    string `json:"context,omitempty"` // "system" | "user"
	Status     string `json:"status"`            // "installed" | "copied" | "staged_for_user" | "failed"
	ExitCode   int    `json:"exit_code,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Message    string `json:"message,omitempty"`
}

// InstallReportOSDriverRun describes one WinPE DISM /Add-Driver attempt for an OS driver pack.
type InstallReportOSDriverRun struct {
	Pack     string `json:"pack"`
	Status   string `json:"status"` // "ok", "error", "missing"
	ExitCode int    `json:"exit_code"`
}

// InstallReportDetail holds the structured payload collected on first OS boot.
type InstallReportDetail struct {
	Drivers        []InstallReportDriver         `json:"drivers,omitempty"`
	ProblemDevices []InstallReportProblemDevice  `json:"problem_devices,omitempty"`
	SetupErrLog    string                        `json:"setuperr_log,omitempty"`
	OSDriversLog   string                        `json:"os_drivers_log,omitempty"`
	OSDriverRuns   []InstallReportOSDriverRun    `json:"os_driver_runs,omitempty"`
	Hardware       *InstallReportHardware        `json:"hardware,omitempty"`
	Software       []InstallReportSoftwareResult `json:"software,omitempty"`
}

// HasOSDriverErrors reports whether any recorded WinPE OS driver pack installation failed.
func (d InstallReportDetail) HasOSDriverErrors() bool {
	for _, r := range d.OSDriverRuns {
		if r.Status != "ok" {
			return true
		}
	}
	return false
}

var benignSetupErrSubstrings = []string{
	"[setup.exe] System disks found",
}

// SignificantSetupErrInfo counts non-benign error lines in raw setuperr.log
// text and returns the first significant line (trimmed to 240 runes).
func SignificantSetupErrInfo(raw string) (count int, firstLine string) {
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		benign := false
		for _, sub := range benignSetupErrSubstrings {
			if strings.Contains(trimmed, sub) {
				benign = true
				break
			}
		}
		if benign {
			continue
		}
		count++
		if firstLine == "" {
			runes := []rune(trimmed)
			if len(runes) > 240 {
				firstLine = string(runes[:240]) + "…"
			} else {
				firstLine = trimmed
			}
		}
	}
	return count, firstLine
}

// HasSignificantSetupErr reports whether raw setuperr.log text contains at
// least one non-empty line other than known benign Windows Setup noise
// (for example, Windows 11 24H2/26H2 logging "[setup.exe] System disks found"
// at Error level on every clean installation).
func HasSignificantSetupErr(raw string) bool {
	count, _ := SignificantSetupErrInfo(raw)
	return count > 0
}

// HasSignificantSetupErr reports whether the report's setuperr.log contains
// real setup errors beyond known benign Windows Setup messages.
func (d InstallReportDetail) HasSignificantSetupErr() bool {
	return HasSignificantSetupErr(d.SetupErrLog)
}

// InstallReportRecord is a persisted installation report for a machine.
type InstallReportRecord struct {
	ID             int64               `json:"id"`
	MachineKey     string              `json:"machine_key"`
	MAC            string              `json:"mac"`
	InstallationID int64               `json:"installation_id,omitempty"`
	OSKind         string              `json:"os_kind"`
	Hostname       string              `json:"hostname,omitempty"`
	Serial         string              `json:"serial,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
	Detail         InstallReportDetail `json:"detail"`
}

// InstallReportSummary is a lightweight header for listing a machine's saved
// installation reports without transferring full driver/log payloads.
type InstallReportSummary struct {
	ID             int64     `json:"id"`
	MachineKey     string    `json:"machine_key"`
	MAC            string    `json:"mac"`
	InstallationID int64     `json:"installation_id,omitempty"`
	OSKind         string    `json:"os_kind"`
	Hostname       string    `json:"hostname,omitempty"`
	Serial         string    `json:"serial,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	DriversCount   int       `json:"drivers_count"`
	ProblemCount   int       `json:"problem_count"`
	HasSetupErr    bool      `json:"has_setup_err"`
}

// InstallReportHelloSerialLookup optionally resolves the latest non-empty
// SMBIOS serial number from persisted /boot/hello events for a MAC.
type InstallReportHelloSerialLookup interface {
	LookupRecentHelloSerial(ctx context.Context, mac string) (string, bool, error)
}

// InstallReportMachineSummary is a per-machine summary of the latest saved
// installation report used by omb-control to track hardware changes and
// attention markers without transferring full driver/log payloads.
type InstallReportMachineSummary struct {
	MachineKey          string                 `json:"machine_key"`
	MAC                 string                 `json:"mac"`
	ReportID            int64                  `json:"report_id"`
	OSKind              string                 `json:"os_kind"`
	CreatedAt           time.Time              `json:"created_at"`
	Hardware            *InstallReportHardware `json:"hardware,omitempty"`
	ProblemCount        int                    `json:"problem_count"`
	ProblemPreview      []string               `json:"problem_preview,omitempty"`
	SetupErrCount       int                    `json:"setup_err_count"`
	SetupErrPreview     string                 `json:"setup_err_preview,omitempty"`
	SoftwareFailedCount int                    `json:"software_failed_count,omitempty"`
	SoftwareFailedNames []string               `json:"software_failed_names,omitempty"`
}

func buildMachineReportSummary(rec InstallReportRecord) InstallReportMachineSummary {
	mk := rec.MachineKey
	if mk == "" && rec.MAC != "" {
		mk = "mac:" + rec.MAC
	}
	s := InstallReportMachineSummary{
		MachineKey:   mk,
		MAC:          rec.MAC,
		ReportID:     rec.ID,
		OSKind:       rec.OSKind,
		CreatedAt:    rec.CreatedAt,
		ProblemCount: len(rec.Detail.ProblemDevices),
	}
	if !rec.Detail.Hardware.IsEmpty() {
		hw := *rec.Detail.Hardware
		s.Hardware = &hw
	}
	for i, p := range rec.Detail.ProblemDevices {
		if i >= 3 {
			break
		}
		label := p.Name
		if label == "" {
			label = p.InstanceID
		}
		if label != "" {
			if p.Status != "" {
				label += " (" + p.Status + ")"
			}
			s.ProblemPreview = append(s.ProblemPreview, label)
		}
	}
	s.SetupErrCount, s.SetupErrPreview = SignificantSetupErrInfo(rec.Detail.SetupErrLog)
	for _, sw := range rec.Detail.Software {
		if sw.Status == "failed" {
			s.SoftwareFailedCount++
			if len(s.SoftwareFailedNames) < 5 {
				label := sw.Name
				if label == "" {
					label = sw.Slug
				}
				if sw.Message != "" {
					label += " (" + sw.Message + ")"
				}
				s.SoftwareFailedNames = append(s.SoftwareFailedNames, label)
			}
		}
	}
	return s
}

// InstallReportDataStore optionally persists structured installation reports
// alongside single-use tokens.
type InstallReportDataStore interface {
	SaveInstallReport(ctx context.Context, rec InstallReportRecord) error
	LatestInstallReport(ctx context.Context, mac string) (InstallReportRecord, bool, error)
	ListInstallReports(ctx context.Context, mac string, limit int) ([]InstallReportSummary, error)
	GetInstallReport(ctx context.Context, mac string, id int64) (InstallReportRecord, bool, error)
	LatestHardware(ctx context.Context) ([]InstallReportHardwareSnapshot, error)
	LatestReportSummaries(ctx context.Context) ([]InstallReportMachineSummary, error)
}

// InstallReportPruner optionally removes older installation reports for a
// machine while keeping the latest report intact.
type InstallReportPruner interface {
	PruneInstallReports(ctx context.Context, machineKey string) (deleted int64, keptID int64, err error)
}

// InstallReportToken tracks a single-use installation completion token issued
// when serving a Windows answer XML or Ubuntu autoinstall user-data.
type InstallReportToken struct {
	TokenHash      string
	MachineKey     string
	MAC            string
	InstallationID int64
	OSKind         string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	UsedAt         *time.Time
}

// InstallReportConsumeResult describes the outcome of consuming a token.
type InstallReportConsumeResult int

const (
	InstallReportNotFound InstallReportConsumeResult = iota
	InstallReportConsumed
	InstallReportAlreadyUsed
)

// InstallReportTokenStore persists single-use installation completion tokens
// and optionally resolves recent client MACs by IP for legacy published menus.
type InstallReportTokenStore interface {
	CreateInstallReportToken(ctx context.Context, tok InstallReportToken) error
	ConsumeInstallReportToken(ctx context.Context, tokenHash string, now time.Time) (InstallReportToken, InstallReportConsumeResult, error)
	LookupRecentChoiceMAC(ctx context.Context, ip string, since time.Time) (string, bool, error)
}

// GenerateInstallReportToken returns a random base64url token and its lowercase
// hex SHA-256 hash.
func GenerateInstallReportToken() (raw string, hash string, err error) {
	var buf [installReportRawTokenBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", "", fmt.Errorf("generate install report token: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(buf[:])
	sum := sha256.Sum256([]byte(raw))
	return raw, hex.EncodeToString(sum[:]), nil
}

// HashInstallReportToken validates the raw token format and returns its
// lowercase hex SHA-256 hash.
func HashInstallReportToken(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 32 || len(raw) > 128 {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return "", false
		}
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:]), true
}

func validateInstallReportToken(tok InstallReportToken) (InstallReportToken, error) {
	if len(tok.TokenHash) != 64 {
		return InstallReportToken{}, fmt.Errorf("invalid token hash length")
	}
	if _, err := hex.DecodeString(tok.TokenHash); err != nil {
		return InstallReportToken{}, fmt.Errorf("invalid token hash")
	}
	tok.TokenHash = strings.ToLower(tok.TokenHash)
	mac, ok := NormalizeMAC(tok.MAC)
	if !ok {
		return InstallReportToken{}, fmt.Errorf("invalid MAC %q", tok.MAC)
	}
	tok.MAC = mac
	if tok.MachineKey == "" {
		tok.MachineKey = "mac:" + mac
	} else if mk, ok := NormalizeMachineKey(tok.MachineKey); ok {
		tok.MachineKey = mk
	} else {
		return InstallReportToken{}, fmt.Errorf("invalid machine key %q", tok.MachineKey)
	}
	if tok.OSKind != InstallReportOSWindows && tok.OSKind != InstallReportOSUbuntu {
		return InstallReportToken{}, fmt.Errorf("invalid OS kind %q", tok.OSKind)
	}
	if tok.CreatedAt.IsZero() {
		tok.CreatedAt = time.Now().UTC()
	}
	if tok.ExpiresAt.IsZero() {
		tok.ExpiresAt = tok.CreatedAt.Add(InstallReportTokenTTL)
	}
	return tok, nil
}

// MemoryInstallReportTokenStore is an in-memory InstallReportTokenStore for tests
// and standalone runs without PostgreSQL.
type MemoryInstallReportTokenStore struct {
	mu            sync.Mutex
	tokens        map[string]InstallReportToken
	reports       map[string][]InstallReportRecord
	nextReportID  int64
	recentChoices map[string]struct {
		mac string
		at  time.Time
	}
}

func NewMemoryInstallReportTokenStore() *MemoryInstallReportTokenStore {
	return &MemoryInstallReportTokenStore{
		tokens:  make(map[string]InstallReportToken),
		reports: make(map[string][]InstallReportRecord),
		recentChoices: make(map[string]struct {
			mac string
			at  time.Time
		}),
	}
}

// RecordChoiceForTest records a recent choice event for IP-based MAC fallback in tests.
func (m *MemoryInstallReportTokenStore) RecordChoiceForTest(ip, mac string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if norm, ok := NormalizeMAC(mac); ok {
		m.recentChoices[strings.TrimSpace(ip)] = struct {
			mac string
			at  time.Time
		}{mac: norm, at: at}
	}
}

func (m *MemoryInstallReportTokenStore) CreateInstallReportToken(_ context.Context, tok InstallReportToken) error {
	clean, err := validateInstallReportToken(tok)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := clean.CreatedAt.Add(-installReportCleanupAfter)
	for k, existing := range m.tokens {
		if existing.ExpiresAt.Before(cutoff) {
			delete(m.tokens, k)
		}
	}
	m.tokens[clean.TokenHash] = clean
	return nil
}

// InstallReportTokenPeeker validates an active token without consuming it.
type InstallReportTokenPeeker interface {
	PeekInstallReportToken(ctx context.Context, tokenHash string, now time.Time) (InstallReportToken, bool, error)
}

func (m *MemoryInstallReportTokenStore) PeekInstallReportToken(_ context.Context, tokenHash string, now time.Time) (InstallReportToken, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tok, ok := m.tokens[strings.ToLower(strings.TrimSpace(tokenHash))]
	if !ok || !tok.ExpiresAt.After(now) || tok.UsedAt != nil {
		return InstallReportToken{}, false, nil
	}
	return tok, true, nil
}

func (m *MemoryInstallReportTokenStore) ConsumeInstallReportToken(_ context.Context, tokenHash string, now time.Time) (InstallReportToken, InstallReportConsumeResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tok, ok := m.tokens[strings.ToLower(strings.TrimSpace(tokenHash))]
	if !ok || !tok.ExpiresAt.After(now) {
		return InstallReportToken{}, InstallReportNotFound, nil
	}
	if tok.UsedAt != nil {
		return tok, InstallReportAlreadyUsed, nil
	}
	used := now.UTC()
	tok.UsedAt = &used
	m.tokens[tok.TokenHash] = tok
	return tok, InstallReportConsumed, nil
}

func (m *MemoryInstallReportTokenStore) LookupRecentChoiceMAC(_ context.Context, ip string, since time.Time) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.recentChoices[strings.TrimSpace(ip)]
	if !ok || entry.at.Before(since) {
		return "", false, nil
	}
	return entry.mac, true, nil
}

var lastInstallReportCleanup atomic.Int64

func (s PostgresStore) CreateInstallReportToken(ctx context.Context, tok InstallReportToken) error {
	clean, err := validateInstallReportToken(tok)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO install_report_tokens (token_hash, machine_key, mac, installation_id, os_kind, created_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		clean.TokenHash, clean.MachineKey, clean.MAC, clean.InstallationID, clean.OSKind, clean.CreatedAt, clean.ExpiresAt,
	)
	if err != nil {
		return err
	}
	nowUnix := time.Now().UTC().Unix()
	prev := lastInstallReportCleanup.Load()
	if nowUnix-prev >= int64(installReportCleanupSpacing.Seconds()) && lastInstallReportCleanup.CompareAndSwap(prev, nowUnix) {
		cutoff := time.Now().UTC().Add(-installReportCleanupAfter)
		_, _ = s.Pool.Exec(ctx, `DELETE FROM install_report_tokens WHERE expires_at < $1`, cutoff)
	}
	return nil
}

func (s PostgresStore) PeekInstallReportToken(ctx context.Context, tokenHash string, now time.Time) (InstallReportToken, bool, error) {
	hash := strings.ToLower(strings.TrimSpace(tokenHash))
	if len(hash) != 64 {
		return InstallReportToken{}, false, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var tok InstallReportToken
	err := s.Pool.QueryRow(ctx,
		`SELECT token_hash, CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, installation_id, os_kind, created_at, expires_at
		 FROM install_report_tokens
		 WHERE token_hash = $1 AND expires_at > $2 AND used_at IS NULL`,
		hash, now.UTC(),
	).Scan(&tok.TokenHash, &tok.MachineKey, &tok.MAC, &tok.InstallationID, &tok.OSKind, &tok.CreatedAt, &tok.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return InstallReportToken{}, false, nil
	}
	if err != nil {
		return InstallReportToken{}, false, err
	}
	return tok, true, nil
}

func (s PostgresStore) ConsumeInstallReportToken(ctx context.Context, tokenHash string, now time.Time) (InstallReportToken, InstallReportConsumeResult, error) {
	hash := strings.ToLower(strings.TrimSpace(tokenHash))
	if len(hash) != 64 {
		return InstallReportToken{}, InstallReportNotFound, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var tok InstallReportToken
	var usedAt time.Time
	err := s.Pool.QueryRow(ctx,
		`UPDATE install_report_tokens
		 SET used_at = $2
		 WHERE token_hash = $1 AND expires_at > $2 AND used_at IS NULL
		 RETURNING token_hash, CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, installation_id, os_kind, created_at, expires_at, used_at`,
		hash, now.UTC(),
	).Scan(&tok.TokenHash, &tok.MachineKey, &tok.MAC, &tok.InstallationID, &tok.OSKind, &tok.CreatedAt, &tok.ExpiresAt, &usedAt)
	if err == nil {
		tok.UsedAt = &usedAt
		return tok, InstallReportConsumed, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return InstallReportToken{}, InstallReportNotFound, err
	}
	var existingUsed *time.Time
	err = s.Pool.QueryRow(ctx,
		`SELECT token_hash, CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, installation_id, os_kind, created_at, expires_at, used_at
		 FROM install_report_tokens
		 WHERE token_hash = $1 AND expires_at > $2`,
		hash, now.UTC(),
	).Scan(&tok.TokenHash, &tok.MachineKey, &tok.MAC, &tok.InstallationID, &tok.OSKind, &tok.CreatedAt, &tok.ExpiresAt, &existingUsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return InstallReportToken{}, InstallReportNotFound, nil
	}
	if err != nil {
		return InstallReportToken{}, InstallReportNotFound, err
	}
	if existingUsed != nil {
		tok.UsedAt = existingUsed
		return tok, InstallReportAlreadyUsed, nil
	}
	return InstallReportToken{}, InstallReportNotFound, nil
}

func (s PostgresStore) LookupRecentChoiceMAC(ctx context.Context, ip string, since time.Time) (string, bool, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return "", false, nil
	}
	cleanIP := parsed.String()
	prefix := cleanIP + ":%"
	if strings.Contains(cleanIP, ":") {
		prefix = "[" + cleanIP + "]:%"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var mac string
	err := s.Pool.QueryRow(ctx,
		`SELECT mac FROM boot_events
		 WHERE kind = 'choice' AND mac <> '' AND occurred_at >= $1
		   AND (remote_addr = $2 OR remote_addr LIKE $3)
		 ORDER BY occurred_at DESC
		 LIMIT 1`,
		since.UTC(), cleanIP, prefix,
	).Scan(&mac)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	norm, ok := NormalizeMAC(mac)
	if !ok {
		return "", false, nil
	}
	return norm, true, nil
}

func (s PostgresStore) LookupRecentHelloSerial(ctx context.Context, mac string) (string, bool, error) {
	norm, ok := NormalizeMAC(mac)
	if !ok {
		return "", false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := s.Pool.Query(ctx,
		`SELECT path FROM boot_events
		 WHERE kind = 'hello' AND mac = $1
		 ORDER BY occurred_at DESC, id DESC
		 LIMIT 10`,
		norm,
	)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var rawPath string
		if err := rows.Scan(&rawPath); err != nil {
			return "", false, err
		}
		_, rawQuery, found := strings.Cut(rawPath, "?")
		if !found {
			continue
		}
		q, err := url.ParseQuery(rawQuery)
		if err != nil {
			continue
		}
		if serial := sanitizeReportSerial(q.Get("serial")); serial != "" {
			return serial, true, nil
		}
	}
	return "", false, rows.Err()
}

func validateInstallReportRecord(rec InstallReportRecord) (InstallReportRecord, error) {
	mac, ok := NormalizeMAC(rec.MAC)
	if !ok {
		return InstallReportRecord{}, fmt.Errorf("invalid MAC %q", rec.MAC)
	}
	rec.MAC = mac
	if rec.MachineKey == "" {
		rec.MachineKey = "mac:" + mac
	} else if mk, ok := NormalizeMachineKey(rec.MachineKey); ok {
		rec.MachineKey = mk
	} else {
		return InstallReportRecord{}, fmt.Errorf("invalid machine key %q", rec.MachineKey)
	}
	if rec.OSKind != InstallReportOSWindows && rec.OSKind != InstallReportOSUbuntu {
		return InstallReportRecord{}, fmt.Errorf("invalid OS kind %q", rec.OSKind)
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	} else {
		rec.CreatedAt = rec.CreatedAt.UTC()
	}
	return rec, nil
}

func (m *MemoryInstallReportTokenStore) SaveInstallReport(_ context.Context, rec InstallReportRecord) error {
	clean, err := validateInstallReportRecord(rec)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reports == nil {
		m.reports = make(map[string][]InstallReportRecord)
	}
	m.nextReportID++
	clean.ID = m.nextReportID
	list := append(m.reports[clean.MachineKey], clean)
	if len(list) > maxInstallReportsPerMAC {
		list = list[len(list)-maxInstallReportsPerMAC:]
	}
	m.reports[clean.MachineKey] = list
	return nil
}

func (m *MemoryInstallReportTokenStore) LatestInstallReport(_ context.Context, key string) (InstallReportRecord, bool, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return InstallReportRecord{}, false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.reports[norm]
	if len(list) == 0 {
		return InstallReportRecord{}, false, nil
	}
	return list[len(list)-1], true, nil
}

func (m *MemoryInstallReportTokenStore) ListInstallReports(_ context.Context, key string, limit int) ([]InstallReportSummary, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return nil, nil
	}
	if limit <= 0 || limit > maxInstallReportsPerMAC {
		limit = maxInstallReportsPerMAC
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.reports[norm]
	if len(list) == 0 {
		return nil, nil
	}
	n := min(len(list), limit)
	out := make([]InstallReportSummary, 0, n)
	for i := len(list) - 1; i >= 0 && len(out) < n; i-- {
		rec := list[i]
		out = append(out, InstallReportSummary{
			ID:             rec.ID,
			MachineKey:     rec.MachineKey,
			MAC:            rec.MAC,
			InstallationID: rec.InstallationID,
			OSKind:         rec.OSKind,
			Hostname:       rec.Hostname,
			Serial:         rec.Serial,
			CreatedAt:      rec.CreatedAt,
			DriversCount:   len(rec.Detail.Drivers),
			ProblemCount:   len(rec.Detail.ProblemDevices),
			HasSetupErr:    rec.Detail.HasSignificantSetupErr(),
		})
	}
	return out, nil
}

func (m *MemoryInstallReportTokenStore) GetInstallReport(_ context.Context, key string, id int64) (InstallReportRecord, bool, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok || id <= 0 {
		return InstallReportRecord{}, false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range m.reports[norm] {
		if rec.ID == id {
			return rec, true, nil
		}
	}
	return InstallReportRecord{}, false, nil
}

func (m *MemoryInstallReportTokenStore) LatestHardware(_ context.Context) ([]InstallReportHardwareSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []InstallReportHardwareSnapshot
	for _, list := range m.reports {
		for i := len(list) - 1; i >= 0; i-- {
			rec := list[i]
			if !rec.Detail.Hardware.IsEmpty() {
				out = append(out, InstallReportHardwareSnapshot{
					MachineKey: rec.MachineKey,
					MAC:        rec.MAC,
					OSKind:     rec.OSKind,
					CreatedAt:  rec.CreatedAt,
					Hardware:   *rec.Detail.Hardware,
				})
				break
			}
		}
	}
	return out, nil
}

func (m *MemoryInstallReportTokenStore) LatestReportSummaries(_ context.Context) ([]InstallReportMachineSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]InstallReportMachineSummary, 0, len(m.reports))
	for _, list := range m.reports {
		if len(list) == 0 {
			continue
		}
		out = append(out, buildMachineReportSummary(list[len(list)-1]))
	}
	return out, nil
}

func (m *MemoryInstallReportTokenStore) PruneInstallReports(_ context.Context, key string) (int64, int64, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return 0, 0, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.reports[norm]
	if len(list) == 0 {
		return 0, 0, nil
	}
	latest := list[len(list)-1]
	if len(list) == 1 {
		return 0, latest.ID, nil
	}
	deleted := int64(len(list) - 1)
	m.reports[norm] = []InstallReportRecord{latest}
	return deleted, latest.ID, nil
}

func (s PostgresStore) SaveInstallReport(ctx context.Context, rec InstallReportRecord) error {
	clean, err := validateInstallReportRecord(rec)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(clean.Detail)
	if err != nil {
		return fmt.Errorf("marshal install report detail: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO install_reports (machine_key, mac, installation_id, os_kind, hostname, serial, created_at, report_json)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		clean.MachineKey, clean.MAC, clean.InstallationID, clean.OSKind, clean.Hostname, clean.Serial, clean.CreatedAt, payload,
	)
	if err != nil {
		return err
	}
	_, _ = s.Pool.Exec(ctx,
		`DELETE FROM install_reports
		 WHERE machine_key = $1
		   AND id NOT IN (
		       SELECT id FROM install_reports
		       WHERE machine_key = $1
		       ORDER BY created_at DESC, id DESC
		       LIMIT $2
		   )`,
		clean.MachineKey, maxInstallReportsPerMAC,
	)
	return nil
}

func (s PostgresStore) LatestInstallReport(ctx context.Context, key string) (InstallReportRecord, bool, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return InstallReportRecord{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var rec InstallReportRecord
	var rawJSON []byte
	err := s.Pool.QueryRow(ctx,
		`SELECT id, CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, installation_id, os_kind, hostname, serial, created_at, report_json
		 FROM install_reports
		 WHERE machine_key = $1
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		norm,
	).Scan(&rec.ID, &rec.MachineKey, &rec.MAC, &rec.InstallationID, &rec.OSKind, &rec.Hostname, &rec.Serial, &rec.CreatedAt, &rawJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return InstallReportRecord{}, false, nil
	}
	if err != nil {
		return InstallReportRecord{}, false, err
	}
	if len(rawJSON) > 0 {
		_ = json.Unmarshal(rawJSON, &rec.Detail)
	}
	return rec, true, nil
}

func (s PostgresStore) ListInstallReports(ctx context.Context, key string, limit int) ([]InstallReportSummary, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return nil, nil
	}
	if limit <= 0 || limit > maxInstallReportsPerMAC {
		limit = maxInstallReportsPerMAC
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := s.Pool.Query(ctx,
		`SELECT id, CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, installation_id, os_kind, hostname, serial, created_at,
		        CASE WHEN jsonb_typeof(report_json->'drivers') = 'array'
		             THEN jsonb_array_length(report_json->'drivers') ELSE 0 END,
		        CASE WHEN jsonb_typeof(report_json->'problem_devices') = 'array'
		             THEN jsonb_array_length(report_json->'problem_devices') ELSE 0 END,
		        COALESCE(report_json->>'setuperr_log', '')
		   FROM install_reports
		  WHERE machine_key = $1
		  ORDER BY created_at DESC, id DESC
		  LIMIT $2`,
		norm, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstallReportSummary
	for rows.Next() {
		var item InstallReportSummary
		var setupErrLog string
		if err := rows.Scan(
			&item.ID, &item.MachineKey, &item.MAC, &item.InstallationID, &item.OSKind, &item.Hostname, &item.Serial, &item.CreatedAt,
			&item.DriversCount, &item.ProblemCount, &setupErrLog,
		); err != nil {
			return nil, err
		}
		item.HasSetupErr = HasSignificantSetupErr(setupErrLog)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s PostgresStore) GetInstallReport(ctx context.Context, key string, id int64) (InstallReportRecord, bool, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok || id <= 0 {
		return InstallReportRecord{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var rec InstallReportRecord
	var rawJSON []byte
	err := s.Pool.QueryRow(ctx,
		`SELECT id, CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, installation_id, os_kind, hostname, serial, created_at, report_json
		   FROM install_reports
		  WHERE machine_key = $1 AND id = $2`,
		norm, id,
	).Scan(&rec.ID, &rec.MachineKey, &rec.MAC, &rec.InstallationID, &rec.OSKind, &rec.Hostname, &rec.Serial, &rec.CreatedAt, &rawJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return InstallReportRecord{}, false, nil
	}
	if err != nil {
		return InstallReportRecord{}, false, err
	}
	if len(rawJSON) > 0 {
		_ = json.Unmarshal(rawJSON, &rec.Detail)
	}
	return rec, true, nil
}

func (s PostgresStore) LatestHardware(ctx context.Context) ([]InstallReportHardwareSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rows, err := s.Pool.Query(ctx,
		`SELECT DISTINCT ON (machine_key) CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, os_kind, created_at, report_json->'hardware'
		   FROM install_reports
		  WHERE report_json ? 'hardware'
		    AND jsonb_typeof(report_json->'hardware') = 'object'
		  ORDER BY machine_key, created_at DESC, id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstallReportHardwareSnapshot
	for rows.Next() {
		var snap InstallReportHardwareSnapshot
		var rawHW []byte
		if err := rows.Scan(&snap.MachineKey, &snap.MAC, &snap.OSKind, &snap.CreatedAt, &rawHW); err != nil {
			return nil, err
		}
		if len(rawHW) == 0 {
			continue
		}
		if err := json.Unmarshal(rawHW, &snap.Hardware); err != nil {
			continue
		}
		if snap.Hardware.IsEmpty() {
			continue
		}
		out = append(out, snap)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s PostgresStore) LatestReportSummaries(ctx context.Context) ([]InstallReportMachineSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rows, err := s.Pool.Query(ctx,
		`SELECT DISTINCT ON (machine_key) id, CASE WHEN machine_key <> '' THEN machine_key ELSE 'mac:' || mac END, mac, os_kind, created_at, report_json
		   FROM install_reports
		  ORDER BY machine_key, created_at DESC, id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstallReportMachineSummary
	for rows.Next() {
		var rec InstallReportRecord
		var rawJSON []byte
		if err := rows.Scan(&rec.ID, &rec.MachineKey, &rec.MAC, &rec.OSKind, &rec.CreatedAt, &rawJSON); err != nil {
			return nil, err
		}
		if len(rawJSON) > 0 {
			_ = json.Unmarshal(rawJSON, &rec.Detail)
		}
		out = append(out, buildMachineReportSummary(rec))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s PostgresStore) PruneInstallReports(ctx context.Context, key string) (int64, int64, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return 0, 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var deleted, keptID int64
	err := s.Pool.QueryRow(ctx,
		`WITH latest AS (
		     SELECT id FROM install_reports
		      WHERE machine_key = $1
		      ORDER BY created_at DESC, id DESC
		      LIMIT 1
		 ), deleted AS (
		     DELETE FROM install_reports
		      WHERE machine_key = $1
		        AND id NOT IN (SELECT id FROM latest)
		      RETURNING id
		 )
		 SELECT (SELECT COUNT(*) FROM deleted), COALESCE((SELECT id FROM latest), 0)`,
		norm,
	).Scan(&deleted, &keptID)
	if err != nil {
		return 0, 0, err
	}
	return deleted, keptID, nil
}
