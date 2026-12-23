package control

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/apiconnector"
	"omb/internal/boot"
)

// BuildDeviceEnvelope constructs a canonical omb.device.v1 JSON envelope for a
// machine and its optional installation report.
func BuildDeviceEnvelope(
	cfg DeviceAPIConfig,
	appVersion string,
	m MachineInfo,
	rep *boot.InstallReportRecord,
	att MachineAttentionState,
	eventType string,
	now time.Time,
) apiconnector.DeviceEnvelope {
	cfg = cfg.Normalize()
	if now.IsZero() {
		now = time.Now()
	}
	sentAt := now.UTC()

	reportID := m.LastReportID
	if rep != nil && rep.ID > 0 {
		reportID = rep.ID
	}

	var observedAt *time.Time
	if rep != nil && !rep.CreatedAt.IsZero() {
		t := rep.CreatedAt.UTC()
		observedAt = &t
	} else if m.LastReportAt != nil && !m.LastReportAt.IsZero() {
		t := m.LastReportAt.UTC()
		observedAt = &t
	}

	var eventID string
	switch eventType {
	case apiconnector.EventInstallReport:
		eventID = fmt.Sprintf("omb:%s:report:%d", cfg.SourceID, reportID)
	case apiconnector.EventScheduledSync:
		eventID = fmt.Sprintf("omb:%s:sched:%d:%d:%d", cfg.SourceID, m.ID, reportID, sentAt.Unix())
	case apiconnector.EventManualSync:
		eventID = fmt.Sprintf("omb:%s:manual:%d:%d", cfg.SourceID, m.ID, sentAt.UnixNano())
	default:
		eventID = fmt.Sprintf("omb:%s:%s:%d:%d", cfg.SourceID, eventType, m.ID, sentAt.UnixNano())
	}

	src := apiconnector.SourceMeta{
		Type:    apiconnector.SourceServiceOMB,
		ID:      cfg.SourceID,
		Name:    cfg.SourceName,
		Version: strings.TrimSpace(appVersion),
	}
	if cfg.PublicBaseURL != "" && m.ID > 0 {
		src.MachineURL = strings.TrimRight(cfg.PublicBaseURL, "/") + "/events/machines/" + strconv.FormatInt(m.ID, 10)
	}

	var hw *boot.InstallReportHardware
	if rep != nil && rep.Detail.Hardware != nil && !rep.Detail.Hardware.IsEmpty() {
		hw = rep.Detail.Hardware
	} else if m.Hardware != nil && !m.Hardware.IsEmpty() {
		hw = m.Hardware
	}

	primaryMAC := strings.ToLower(strings.TrimSpace(m.MAC))
	macSet := make(map[string]struct{})
	addMAC := func(raw string) {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v != "" {
			macSet[v] = struct{}{}
		}
	}
	addMAC(primaryMAC)
	for _, entry := range m.MACs {
		addMAC(entry.MAC)
	}
	if hw != nil {
		for _, nic := range hw.NICs {
			addMAC(nic.MAC)
		}
	}
	var macs []string
	if len(macSet) > 0 {
		macs = make([]string, 0, len(macSet))
		for mac := range macSet {
			macs = append(macs, mac)
		}
		sort.Strings(macs)
	}

	hostname := strings.TrimSpace(m.OSHostname)
	if hostname == "" && rep != nil {
		hostname = strings.TrimSpace(rep.Hostname)
	}
	serial := strings.TrimSpace(m.Serial)
	if serial == "" && rep != nil {
		serial = strings.TrimSpace(rep.Serial)
	}

	identity := &apiconnector.DeviceIdentity{
		SMBIOSUUID:      strings.TrimSpace(m.UUID),
		Serial:          serial,
		MachineKey:      m.EffectiveKey(),
		PrimaryMAC:      primaryMAC,
		MACs:            macs,
		Hostname:        hostname,
		SourceMachineID: m.ID,
	}
	identity.Fingerprint = apiconnector.ComputeFingerprint(*identity)

	model := strings.TrimSpace(m.ProductOverride)
	if model == "" {
		if v := strings.TrimSpace(m.Version); v != "" {
			model = v
		} else {
			model = strings.TrimSpace(m.Product)
		}
	}

	dev := &apiconnector.DeviceInfo{
		DisplayName:        m.DisplayLabel(),
		CustomName:         strings.TrimSpace(m.Name),
		Note:               strings.TrimSpace(m.Note),
		Manufacturer:       strings.TrimSpace(m.Maker()),
		Model:              model,
		SMBIOSManufacturer: strings.TrimSpace(m.Manufacturer),
		SMBIOSProduct:      strings.TrimSpace(m.Product),
		SMBIOSVersion:      strings.TrimSpace(m.Version),
		Firmware:           strings.TrimSpace(m.Firmware),
		LastIP:             strings.TrimSpace(m.LastIP),
	}
	if !m.FirstSeen.IsZero() {
		t := m.FirstSeen.UTC()
		dev.FirstSeenAt = &t
	}
	if !m.LastSeen.IsZero() {
		t := m.LastSeen.UTC()
		dev.LastSeenAt = &t
	}

	osFamily := strings.TrimSpace(m.LastReportOS)
	if rep != nil && strings.TrimSpace(rep.OSKind) != "" {
		osFamily = strings.TrimSpace(rep.OSKind)
	}

	var devReport *apiconnector.DeviceReport
	if reportID > 0 || rep != nil || osFamily != "" {
		devReport = &apiconnector.DeviceReport{
			ID:         reportID,
			OSFamily:   osFamily,
			ReportedAt: observedAt,
		}
		if rep != nil {
			devReport.ProblemDevices = rep.Detail.ProblemDevices
			devReport.Software = rep.Detail.Software
			devReport.OSDriverRuns = rep.Detail.OSDriverRuns
			if cfg.IncludeDrivers {
				devReport.Drivers = rep.Detail.Drivers
			}
			if cfg.IncludeLogs {
				devReport.SetupErrLog = rep.Detail.SetupErrLog
				devReport.OSDriversLog = rep.Detail.OSDriversLog
			}
		}
	}

	var hwDiff []apiconnector.HardwareDiffItem
	if len(m.HardwareDiff) > 0 {
		hwDiff = make([]apiconnector.HardwareDiffItem, 0, len(m.HardwareDiff))
		for _, item := range m.HardwareDiff {
			hwDiff = append(hwDiff, apiconnector.HardwareDiffItem{
				Category: item.Field,
				Before:   item.Before,
				After:    item.After,
			})
		}
	}

	comparison := &apiconnector.DeviceComparison{
		HardwareHash: apiconnector.ComputeHardwareHash(hw),
		HardwareDiff: hwDiff,
		Attention: &apiconnector.AttentionState{
			Active:  att.Active,
			Reasons: machineAttentionReasonCodes(att),
		},
	}

	return apiconnector.DeviceEnvelope{
		SchemaVersion: apiconnector.SchemaVersion,
		EventID:       eventID,
		EventType:     eventType,
		ObservedAt:    observedAt,
		SentAt:        sentAt,
		Source:        src,
		Identity:      identity,
		Device:        dev,
		Hardware:      hw,
		Report:        devReport,
		Comparison:    comparison,
	}
}

func machineAttentionReasonCodes(att MachineAttentionState) []string {
	if !att.Active {
		return nil
	}
	var reasons []string
	if att.HasHardwareChange {
		reasons = append(reasons, "hardware_change")
	}
	if att.HasDiskHealth {
		reasons = append(reasons, "disk_health")
	}
	if att.HasBatteryWear {
		reasons = append(reasons, "battery_wear")
	}
	if att.HasSecureBootOff {
		reasons = append(reasons, "secure_boot_off")
	}
	if att.HasProblems {
		reasons = append(reasons, "problem_devices")
	}
	if att.HasSetupErr {
		reasons = append(reasons, "setuperr")
	}
	if att.HasSoftwareErrors {
		reasons = append(reasons, "software_errors")
	}
	return reasons
}

// machineOutboxLabel formats a concise human-readable machine identifier for
// the device API delivery log table.
func machineOutboxLabel(m MachineInfo) string {
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = strings.TrimSpace(m.OSHostname)
	}
	if name == "" {
		name = strings.TrimSpace(machineLabel(&m, m.MAC))
	}
	mac := strings.ToLower(strings.TrimSpace(m.MAC))
	if name != "" && mac != "" && !strings.EqualFold(name, mac) {
		return fmt.Sprintf("%s (%s)", name, mac)
	}
	if name != "" {
		return name
	}
	if mac != "" {
		return mac
	}
	if m.ID > 0 {
		return fmt.Sprintf("#%d", m.ID)
	}
	return ""
}
