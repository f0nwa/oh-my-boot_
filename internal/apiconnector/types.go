package apiconnector

import (
	"fmt"
	"strings"
	"time"

	"omb/internal/boot"
)

const (
	SchemaVersion    = "omb.device.v1"
	SourceServiceOMB = "omb"

	AuthModeBearer = "bearer"
	AuthModeHeader = "header"
	AuthModeNone   = "none"

	EventInstallReport = "install_report"
	EventScheduledSync = "scheduled_sync"
	EventManualSync    = "manual_sync"
	EventTest          = "test"

	DefaultAuthHeaderName   = "X-API-Key"
	DefaultTimeout          = 15 * time.Second
	MinTimeout              = 5 * time.Second
	MaxTimeout              = 120 * time.Second
	MaxRetryAfter           = 4 * time.Hour
	MaxResponseSnippetBytes = 512
)

// ClientConfig holds transport, authentication, signing, and TLS settings for
// outgoing device API deliveries.
type ClientConfig struct {
	EndpointURL    string
	SourceID       string
	SourceName     string
	AppVersion     string
	AuthMode       string // "bearer" | "header" | "none"
	AuthHeaderName string // used when AuthMode == "header" (default "X-API-Key")
	AuthToken      string
	HMACSecret     string
	CAPEM          string
	Timeout        time.Duration // 5..120s; 0 uses DefaultTimeout (15s)
}

// DeviceEnvelope is the canonical JSON payload for the omb.device.v1 contract.
type DeviceEnvelope struct {
	SchemaVersion string                      `json:"schema_version"`
	EventID       string                      `json:"event_id"`
	EventType     string                      `json:"event_type"`
	ObservedAt    *time.Time                  `json:"observed_at,omitempty"`
	SentAt        time.Time                   `json:"sent_at"`
	Source        SourceMeta                  `json:"source"`
	Identity      *DeviceIdentity             `json:"identity,omitempty"`
	Device        *DeviceInfo                 `json:"device,omitempty"`
	Hardware      *boot.InstallReportHardware `json:"hardware,omitempty"`
	Report        *DeviceReport               `json:"report,omitempty"`
	Comparison    *DeviceComparison           `json:"comparison,omitempty"`
}

// SourceMeta identifies the originating service and instance.
type SourceMeta struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	Version    string `json:"version,omitempty"`
	MachineURL string `json:"machine_url,omitempty"`
}

// DeviceIdentity carries cross-sender identifiers used to match devices.
type DeviceIdentity struct {
	Fingerprint     string   `json:"fingerprint,omitempty"`
	SMBIOSUUID      string   `json:"smbios_uuid,omitempty"`
	Serial          string   `json:"serial,omitempty"`
	MachineKey      string   `json:"machine_key,omitempty"`
	PrimaryMAC      string   `json:"primary_mac,omitempty"`
	MACs            []string `json:"macs,omitempty"`
	Hostname        string   `json:"hostname,omitempty"`
	SourceMachineID int64    `json:"source_machine_id,omitempty"`
}

// DeviceInfo holds operator-facing and SMBIOS metadata for a machine.
type DeviceInfo struct {
	DisplayName        string     `json:"display_name,omitempty"`
	CustomName         string     `json:"custom_name,omitempty"`
	Note               string     `json:"note,omitempty"`
	Manufacturer       string     `json:"manufacturer,omitempty"`
	Model              string     `json:"model,omitempty"`
	SMBIOSManufacturer string     `json:"smbios_manufacturer,omitempty"`
	SMBIOSProduct      string     `json:"smbios_product,omitempty"`
	SMBIOSVersion      string     `json:"smbios_version,omitempty"`
	Firmware           string     `json:"firmware,omitempty"`
	LastIP             string     `json:"last_ip,omitempty"`
	FirstSeenAt        *time.Time `json:"first_seen_at,omitempty"`
	LastSeenAt         *time.Time `json:"last_seen_at,omitempty"`
}

// DeviceReport contains the latest OS installation report details.
type DeviceReport struct {
	ID             int64                              `json:"id,omitempty"`
	OSFamily       string                             `json:"os_family,omitempty"`
	ReportedAt     *time.Time                         `json:"reported_at,omitempty"`
	ProblemDevices []boot.InstallReportProblemDevice  `json:"problem_devices,omitempty"`
	Software       []boot.InstallReportSoftwareResult `json:"software,omitempty"`
	OSDriverRuns   []boot.InstallReportOSDriverRun    `json:"os_driver_runs,omitempty"`
	Drivers        []boot.InstallReportDriver         `json:"drivers,omitempty"`
	SetupErrLog    string                             `json:"setuperr_log,omitempty"`
	OSDriversLog   string                             `json:"os_drivers_log,omitempty"`
}

// DeviceComparison holds deterministic hardware comparison and attention state.
type DeviceComparison struct {
	HardwareHash string             `json:"hardware_hash,omitempty"`
	HardwareDiff []HardwareDiffItem `json:"hardware_diff,omitempty"`
	Attention    *AttentionState    `json:"attention,omitempty"`
}

// HardwareDiffItem describes one detected hardware change between reports.
type HardwareDiffItem struct {
	Category string `json:"category"`
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
}

// AttentionState mirrors the machine attention evaluation.
type AttentionState struct {
	Active  bool     `json:"active"`
	Reasons []string `json:"reasons,omitempty"`
}

// SendResult describes the outcome of a single HTTP delivery attempt.
type SendResult struct {
	HTTPStatus      int
	Duration        time.Duration
	Retryable       bool
	RetryAfter      time.Duration
	ResponseSnippet string
}

// BuildTestEnvelope creates a minimal connectivity-test envelope with
// event_type "test" and no machine-specific sections.
func BuildTestEnvelope(source SourceMeta, now time.Time) DeviceEnvelope {
	if now.IsZero() {
		now = time.Now()
	}
	ts := now.UTC()
	if strings.TrimSpace(source.Type) == "" {
		source.Type = SourceServiceOMB
	}
	source.ID = strings.TrimSpace(source.ID)
	eventID := fmt.Sprintf("%s:%s:test:%d", source.Type, source.ID, ts.UnixNano())
	return DeviceEnvelope{
		SchemaVersion: SchemaVersion,
		EventID:       eventID,
		EventType:     EventTest,
		SentAt:        ts,
		Source:        source,
	}
}
