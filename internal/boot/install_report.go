package boot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxInstallReportBodyBytes      = 128 << 10
	installReportRateLimit         = 30
	installReportRateWindow        = time.Minute
	installReportMACLookback       = 15 * time.Minute
	maxInstallReportHostLen        = 64
	maxInstallReportDrivers        = 200
	maxInstallReportProblemDevices = 64
	maxInstallReportSetupErrBytes  = 16 << 10
	maxInstallReportRAMModules     = 32
	maxInstallReportDisks          = 32
	maxInstallReportGPUs           = 16
)

type rawInstallReportDriver struct {
	InfName            string `json:"InfName"`
	Inf                string `json:"inf"`
	DeviceName         string `json:"DeviceName"`
	Device             string `json:"device"`
	DeviceClass        string `json:"DeviceClass"`
	Class              string `json:"class"`
	DriverProviderName string `json:"DriverProviderName"`
	Provider           string `json:"provider"`
	DriverVersion      string `json:"DriverVersion"`
	Version            string `json:"version"`
}

type rawInstallReportProblemDevice struct {
	FriendlyName string `json:"FriendlyName"`
	Name         string `json:"name"`
	Class        string `json:"Class"`
	ClassLower   string `json:"class"`
	Status       string `json:"Status"`
	StatusLower  string `json:"status"`
	InstanceId   string `json:"InstanceId"`
	InstanceID   string `json:"instance_id"`
}

type rawInstallReportCPU struct {
	Model   string `json:"model"`
	Cores   int    `json:"cores"`
	Threads int    `json:"threads"`
	Sockets int    `json:"sockets"`
}

type rawInstallReportRAMModule struct {
	Slot          string `json:"slot"`
	CapacityBytes int64  `json:"capacity_bytes"`
	Type          string `json:"type"`
	SpeedMHz      int    `json:"speed_mhz"`
	Manufacturer  string `json:"manufacturer"`
	PartNumber    string `json:"part_number"`
	Serial        string `json:"serial"`
}

type rawInstallReportRAM struct {
	TotalBytes int64           `json:"total_bytes"`
	Type       string          `json:"type"`
	SpeedMHz   int             `json:"speed_mhz"`
	Modules    json.RawMessage `json:"modules"`
}

type rawInstallReportDisk struct {
	Model        string `json:"model"`
	SizeBytes    int64  `json:"size_bytes"`
	BusType      string `json:"bus_type"`
	MediaType    string `json:"media_type"`
	HealthStatus string `json:"health_status"`
}

type rawInstallReportGPU struct {
	Name      string `json:"name"`
	VRAMBytes int64  `json:"vram_bytes"`
}

type rawInstallReportBIOS struct {
	Version string `json:"version"`
	Date    string `json:"date"`
}

type rawInstallReportMotherboard struct {
	Manufacturer string `json:"manufacturer"`
	Product      string `json:"product"`
}

type rawInstallReportOSInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Build   string `json:"build"`
}

type rawInstallReportSecurity struct {
	SecureBoot string `json:"secure_boot"`
	TPMPresent bool   `json:"tpm_present"`
	TPMReady   bool   `json:"tpm_ready"`
	TPMVersion string `json:"tpm_version"`
}

type rawInstallReportBattery struct {
	Name       string `json:"name"`
	Serial     string `json:"serial"`
	DesignMWh  int64  `json:"design_mwh"`
	FullMWh    int64  `json:"full_mwh"`
	HealthPct  int    `json:"health_pct"`
	CycleCount int    `json:"cycle_count"`
}

type rawInstallReportNIC struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	MAC         string `json:"mac"`
	MediaType   string `json:"media_type"`
}

type rawInstallReportHardware struct {
	BIOS        *rawInstallReportBIOS        `json:"bios"`
	Motherboard *rawInstallReportMotherboard `json:"motherboard"`
	OS          *rawInstallReportOSInfo      `json:"os"`
	Security    *rawInstallReportSecurity    `json:"security"`
	CPU         *rawInstallReportCPU         `json:"cpu"`
	RAM         *rawInstallReportRAM         `json:"ram"`
	Disks       json.RawMessage              `json:"disks"`
	GPUs        json.RawMessage              `json:"gpus"`
	Battery     *rawInstallReportBattery     `json:"battery"`
	NICs        json.RawMessage              `json:"nics"`
}

type rawInstallReportSoftware struct {
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	Context    string `json:"context"`
	Status     string `json:"status"`
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	Message    string `json:"message"`
}

type installReportRequest struct {
	Token          string          `json:"token"`
	Hostname       string          `json:"hostname"`
	ShortHostname  string          `json:"h"`
	Serial         string          `json:"serial"`
	ShortSerial    string          `json:"s"`
	ShortDrivers   json.RawMessage `json:"d"`
	Drivers        json.RawMessage `json:"drivers"`
	ShortProblems  json.RawMessage `json:"u"`
	ProblemDevices json.RawMessage `json:"problem_devices"`
	ShortSetupErr     *string         `json:"e"`
	SetupErrLog       *string         `json:"setuperr_log"`
	ShortOSDriversLog *string         `json:"dl"`
	OSDriversLog      *string         `json:"os_drivers_log"`
	ShortHardware     json.RawMessage `json:"hw"`
	Hardware       json.RawMessage `json:"hardware"`
	ShortSoftware  json.RawMessage `json:"sw"`
	Software       json.RawMessage `json:"software"`
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func sanitizeReportField(raw string, maxRunes int) string {
	raw = strings.ToValidUTF8(raw, "")
	var b strings.Builder
	b.Grow(min(len(raw), maxRunes))
	n := 0
	for _, r := range raw {
		if r == 0 || (r < 0x20 && r != '\t') || r == 0x7f {
			continue
		}
		if r == '\t' {
			r = ' '
		}
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func sanitizeReportLog(raw string, maxBytes int) string {
	raw = strings.ToValidUTF8(raw, "")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var b strings.Builder
	b.Grow(min(len(raw), maxBytes))
	for _, r := range raw {
		if r == 0 || (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	if len(s) <= maxBytes {
		return s
	}
	// Keep the tail of setuperr.log on a valid UTF-8 boundary.
	tail := s[len(s)-maxBytes:]
	for len(tail) > 0 && !utf8.ValidString(tail) {
		_, size := utf8.DecodeRuneInString(tail)
		if size <= 0 {
			tail = tail[1:]
		} else {
			tail = tail[size:]
		}
	}
	return tail
}

func decodeFlexArray[T any](raw json.RawMessage) []T {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []T
		if err := json.Unmarshal(raw, &list); err == nil {
			return list
		}
		return nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var single T
		if err := json.Unmarshal(raw, &single); err == nil {
			return []T{single}
		}
	}
	return nil
}

func (r installReportRequest) hasDetail() bool {
	return len(r.ShortDrivers) > 0 || len(r.Drivers) > 0 ||
		len(r.ShortProblems) > 0 || len(r.ProblemDevices) > 0 ||
		r.ShortSetupErr != nil || r.SetupErrLog != nil ||
		r.ShortOSDriversLog != nil || r.OSDriversLog != nil ||
		len(r.ShortHardware) > 0 || len(r.Hardware) > 0
}

func normalizeBusType(raw string) string {
	v := sanitizeReportField(raw, 24)
	switch strings.ToLower(v) {
	case "nvme":
		return "NVMe"
	case "sata":
		return "SATA"
	case "sas":
		return "SAS"
	case "virtio":
		return "VirtIO"
	case "scsi":
		return "SCSI"
	case "raid":
		return "RAID"
	case "ide", "ata":
		return "ATA"
	case "mmc":
		return "MMC"
	case "usb":
		return "USB"
	case "", "unknown", "unspecified", "0":
		return ""
	default:
		return v
	}
}

func normalizeMediaType(raw string) string {
	v := sanitizeReportField(raw, 24)
	switch strings.ToLower(v) {
	case "ssd", "solid state drive", "nvme":
		return "SSD"
	case "hdd", "hard disk drive":
		return "HDD"
	case "", "unknown", "unspecified", "0":
		return ""
	default:
		return v
	}
}

func normalizeHealthStatus(raw string) string {
	switch strings.ToLower(sanitizeReportField(raw, 24)) {
	case "healthy", "ok", "passed":
		return "Healthy"
	case "warning", "degraded", "predictive failure":
		return "Warning"
	case "unhealthy", "failed", "bad", "error":
		return "Unhealthy"
	default:
		return ""
	}
}

func normalizeSecureBootState(raw string) string {
	switch strings.ToLower(sanitizeReportField(raw, 24)) {
	case "enabled", "on", "true", "1":
		return "enabled"
	case "disabled", "off", "false", "0":
		return "disabled"
	case "unsupported", "legacy", "bios":
		return "unsupported"
	default:
		return ""
	}
}

func normalizeNICMedia(raw string) string {
	v := strings.ToLower(sanitizeReportField(raw, 32))
	if strings.Contains(v, "wi-fi") || strings.Contains(v, "wifi") || strings.Contains(v, "802.11") || strings.Contains(v, "wireless") {
		return "Wi-Fi"
	}
	if v != "" {
		return "Ethernet"
	}
	return ""
}

func cleanRAMModuleField(raw string, maxLen int) string {
	v := cleanSMBIOSValue(sanitizeReportField(raw, maxLen))
	if v == "" {
		return ""
	}
	lower := strings.ToLower(v)
	switch lower {
	case "no dimm", "part number", "serial number", "manufacturer", "[empty]", "empty", "sernum", "partnum", "assettag":
		return ""
	}
	// Reject placeholder strings made solely of zeros, F's, or spaces (e.g. "0000", "FFFFFFFF").
	if strings.Trim(lower, "0 ") == "" || strings.Trim(lower, "f ") == "" {
		return ""
	}
	return v
}

func cleanBatterySerial(raw string) string {
	var out []string
	seen := make(map[string]struct{})
	for _, part := range strings.Split(raw, ",") {
		v := cleanSMBIOSValue(sanitizeReportField(part, 64))
		if v == "" {
			continue
		}
		lower := strings.ToLower(v)
		switch lower {
		case "n/a", "na", "none", "unknown", "default", "not specified", "serial number", "sernum", "empty", "[empty]",
			"1234", "12345", "123456", "1234567", "12345678", "123456789", "1234567890":
			continue
		}
		if strings.Trim(lower, "0 ") == "" || strings.Trim(lower, "f ") == "" {
			continue
		}
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, v)
	}
	return sanitizeReportField(strings.Join(out, ", "), 96)
}

func sanitizeHardware(raw json.RawMessage) *InstallReportHardware {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var src rawInstallReportHardware
	if err := json.Unmarshal(raw, &src); err != nil {
		return nil
	}
	hw := &InstallReportHardware{}
	if src.BIOS != nil {
		ver := cleanSMBIOSValue(sanitizeReportField(src.BIOS.Version, 128))
		dt := sanitizeReportField(src.BIOS.Date, 32)
		if ver != "" || dt != "" {
			hw.BIOS = &InstallReportBIOS{Version: ver, Date: dt}
		}
	}
	if src.Motherboard != nil {
		maker := cleanSMBIOSValue(sanitizeReportField(src.Motherboard.Manufacturer, 120))
		prod := cleanSMBIOSValue(sanitizeReportField(src.Motherboard.Product, 120))
		if maker != "" || prod != "" {
			hw.Motherboard = &InstallReportMotherboard{Manufacturer: maker, Product: prod}
		}
	}
	if src.OS != nil {
		name := sanitizeReportField(src.OS.Name, 160)
		ver := sanitizeReportField(src.OS.Version, 64)
		bld := sanitizeReportField(src.OS.Build, 64)
		if name != "" || ver != "" || bld != "" {
			hw.OS = &InstallReportOSInfo{Name: name, Version: ver, Build: bld}
		}
	}
	if src.Security != nil {
		sb := normalizeSecureBootState(src.Security.SecureBoot)
		tpmVer := sanitizeReportField(src.Security.TPMVersion, 32)
		if sb != "" || src.Security.TPMPresent || tpmVer != "" {
			hw.Security = &InstallReportSecurity{
				SecureBoot: sb,
				TPMPresent: src.Security.TPMPresent,
				TPMReady:   src.Security.TPMReady,
				TPMVersion: tpmVer,
			}
		}
	}
	if src.CPU != nil {
		cpu := &InstallReportCPU{
			Model:   sanitizeReportField(src.CPU.Model, 160),
			Cores:   max(0, min(src.CPU.Cores, 1024)),
			Threads: max(0, min(src.CPU.Threads, 4096)),
			Sockets: max(0, min(src.CPU.Sockets, 64)),
		}
		if cpu.Model != "" || cpu.Cores > 0 || cpu.Threads > 0 {
			hw.CPU = cpu
		}
	}
	if src.RAM != nil {
		ram := &InstallReportRAM{
			TotalBytes: max(int64(0), src.RAM.TotalBytes),
			Type:       sanitizeReportField(src.RAM.Type, 24),
			SpeedMHz:   max(0, min(src.RAM.SpeedMHz, 100000)),
		}
		var modSum int64
		for _, m := range decodeFlexArray[rawInstallReportRAMModule](src.RAM.Modules) {
			if len(ram.Modules) >= maxInstallReportRAMModules {
				break
			}
			capBytes := max(int64(0), m.CapacityBytes)
			slot := sanitizeReportField(m.Slot, 64)
			mtype := sanitizeReportField(m.Type, 24)
			speed := max(0, min(m.SpeedMHz, 100000))
			maker := cleanRAMModuleField(m.Manufacturer, 64)
			partNum := cleanRAMModuleField(m.PartNumber, 64)
			serial := cleanRAMModuleField(m.Serial, 64)
			if capBytes <= 0 && slot == "" && maker == "" {
				continue
			}
			modSum += capBytes
			if ram.Type == "" && mtype != "" {
				ram.Type = mtype
			}
			if ram.SpeedMHz == 0 && speed > 0 {
				ram.SpeedMHz = speed
			}
			ram.Modules = append(ram.Modules, InstallReportRAMModule{
				Slot:          slot,
				CapacityBytes: capBytes,
				Type:          mtype,
				SpeedMHz:      speed,
				Manufacturer:  maker,
				PartNumber:    partNum,
				Serial:        serial,
			})
		}
		if modSum > 0 && (ram.TotalBytes == 0 || modSum > ram.TotalBytes) {
			ram.TotalBytes = modSum
		}
		if ram.TotalBytes > 0 || ram.Type != "" || len(ram.Modules) > 0 {
			hw.RAM = ram
		}
	}
	for _, d := range decodeFlexArray[rawInstallReportDisk](src.Disks) {
		if len(hw.Disks) >= maxInstallReportDisks {
			break
		}
		model := sanitizeReportField(d.Model, 160)
		size := max(int64(0), d.SizeBytes)
		bus := normalizeBusType(d.BusType)
		media := normalizeMediaType(d.MediaType)
		if model == "" && size <= 0 {
			continue
		}
		hw.Disks = append(hw.Disks, InstallReportDisk{
			Model:        model,
			SizeBytes:    size,
			BusType:      bus,
			MediaType:    media,
			HealthStatus: normalizeHealthStatus(d.HealthStatus),
		})
	}
	for _, g := range decodeFlexArray[rawInstallReportGPU](src.GPUs) {
		if len(hw.GPUs) >= maxInstallReportGPUs {
			break
		}
		name := sanitizeReportField(g.Name, 160)
		vram := max(int64(0), g.VRAMBytes)
		if name == "" {
			continue
		}
		hw.GPUs = append(hw.GPUs, InstallReportGPU{
			Name:      name,
			VRAMBytes: vram,
		})
	}
	if src.Battery != nil {
		design := max(int64(0), src.Battery.DesignMWh)
		full := max(int64(0), src.Battery.FullMWh)
		pct := max(0, min(src.Battery.HealthPct, 100))
		if pct == 0 && design > 0 && full > 0 {
			pct = int((full*100 + design/2) / design)
			if pct > 100 {
				pct = 100
			}
		}
		cycles := max(0, min(src.Battery.CycleCount, 100000))
		bname := sanitizeReportField(src.Battery.Name, 96)
		bserial := cleanBatterySerial(src.Battery.Serial)
		if design > 0 || full > 0 || pct > 0 {
			hw.Battery = &InstallReportBattery{
				Name:       bname,
				Serial:     bserial,
				DesignMWh:  design,
				FullMWh:    full,
				HealthPct:  pct,
				CycleCount: cycles,
			}
		}
	}
	for _, n := range decodeFlexArray[rawInstallReportNIC](src.NICs) {
		if len(hw.NICs) >= 16 {
			break
		}
		name := sanitizeReportField(n.Name, 64)
		desc := sanitizeReportField(n.Description, 160)
		mac, _ := NormalizeMAC(strings.ReplaceAll(strings.TrimSpace(n.MAC), "-", ":"))
		media := normalizeNICMedia(n.MediaType)
		if desc == "" && name == "" && mac == "" {
			continue
		}
		hw.NICs = append(hw.NICs, InstallReportNIC{
			Name:        name,
			Description: desc,
			MAC:         mac,
			MediaType:   media,
		})
	}
	if hw.IsEmpty() {
		return nil
	}
	return hw
}

func (r installReportRequest) sanitizeDetail() InstallReportDetail {
	var detail InstallReportDetail

	rawDrivers := r.ShortDrivers
	if len(rawDrivers) == 0 {
		rawDrivers = r.Drivers
	}
	for _, item := range decodeFlexArray[rawInstallReportDriver](rawDrivers) {
		if len(detail.Drivers) >= maxInstallReportDrivers {
			break
		}
		inf := sanitizeReportField(firstNonEmpty(item.InfName, item.Inf), 64)
		dev := sanitizeReportField(firstNonEmpty(item.DeviceName, item.Device), 160)
		cls := sanitizeReportField(firstNonEmpty(item.DeviceClass, item.Class), 80)
		prov := sanitizeReportField(firstNonEmpty(item.DriverProviderName, item.Provider), 120)
		ver := sanitizeReportField(firstNonEmpty(item.DriverVersion, item.Version), 64)
		if inf == "" && dev == "" {
			continue
		}
		detail.Drivers = append(detail.Drivers, InstallReportDriver{
			InfName:    inf,
			DeviceName: dev,
			Class:      cls,
			Provider:   prov,
			Version:    ver,
		})
	}

	rawProblems := r.ShortProblems
	if len(rawProblems) == 0 {
		rawProblems = r.ProblemDevices
	}
	for _, item := range decodeFlexArray[rawInstallReportProblemDevice](rawProblems) {
		if len(detail.ProblemDevices) >= maxInstallReportProblemDevices {
			break
		}
		name := sanitizeReportField(firstNonEmpty(item.FriendlyName, item.Name), 200)
		cls := sanitizeReportField(firstNonEmpty(item.Class, item.ClassLower), 80)
		status := sanitizeReportField(firstNonEmpty(item.Status, item.StatusLower), 64)
		instID := sanitizeReportField(firstNonEmpty(item.InstanceId, item.InstanceID), 256)
		if name == "" && instID == "" {
			continue
		}
		detail.ProblemDevices = append(detail.ProblemDevices, InstallReportProblemDevice{
			Name:       name,
			Class:      cls,
			Status:     status,
			InstanceID: instID,
		})
	}

	var rawLog string
	if r.ShortSetupErr != nil {
		rawLog = *r.ShortSetupErr
	} else if r.SetupErrLog != nil {
		rawLog = *r.SetupErrLog
	}
	detail.SetupErrLog = sanitizeReportLog(rawLog, maxInstallReportSetupErrBytes)

	var rawDrvLog string
	if r.ShortOSDriversLog != nil {
		rawDrvLog = *r.ShortOSDriversLog
	} else if r.OSDriversLog != nil {
		rawDrvLog = *r.OSDriversLog
	}
	detail.OSDriversLog = sanitizeReportLog(rawDrvLog, maxInstallReportSetupErrBytes)
	detail.OSDriverRuns = parseOSDriversLog(detail.OSDriversLog)
	rawHW := r.ShortHardware
	if len(rawHW) == 0 {
		rawHW = r.Hardware
	}
	detail.Hardware = sanitizeHardware(rawHW)

	rawSW := r.ShortSoftware
	if len(rawSW) == 0 {
		rawSW = r.Software
	}
	for _, item := range decodeFlexArray[rawInstallReportSoftware](rawSW) {
		if len(detail.Software) >= 64 {
			break
		}
		slug := sanitizeReportField(item.Slug, 64)
		name := sanitizeReportField(item.Name, 160)
		if slug == "" && name == "" {
			continue
		}
		ctxKind := strings.ToLower(strings.TrimSpace(item.Context))
		if ctxKind != SoftwareContextUser {
			ctxKind = SoftwareContextSystem
		}
		st := strings.ToLower(strings.TrimSpace(item.Status))
		switch st {
		case "installed", "copied", "staged_for_user", "failed":
		default:
			st = "failed"
		}
		dur := item.DurationMs
		if dur < 0 {
			dur = 0
		}
		detail.Software = append(detail.Software, InstallReportSoftwareResult{
			Slug:       slug,
			Name:       name,
			Context:    ctxKind,
			Status:     st,
			ExitCode:   item.ExitCode,
			DurationMs: dur,
			Message:    sanitizeReportField(item.Message, 300),
		})
	}
	return detail
}

// sanitizeReportHostname keeps only safe ASCII hostname characters up to 64 bytes.
func sanitizeReportHostname(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxInstallReportHostLen))
	for i := 0; i < len(raw) && b.Len() < maxInstallReportHostLen; i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func parseOSDriversLog(raw string) []InstallReportOSDriverRun {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var (
		runs    []InstallReportOSDriverRun
		pending *InstallReportOSDriverRun
	)
	extractPack := func(rest string) string {
		s := strings.TrimSpace(strings.Trim(rest, `"`))
		lower := strings.ToLower(s)
		if idx := strings.Index(lower, `\os-drivers\`); idx >= 0 {
			s = strings.ReplaceAll(s[idx+len(`\os-drivers\`):], `\`, `/`)
		} else if idx := strings.LastIndexAny(s, `\/`); idx >= 0 {
			s = s[idx+1:]
		}
		return sanitizeReportField(s, 120)
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(trimmed, "[OMB] Missing folder:"); ok {
			if pending != nil {
				runs = append(runs, *pending)
				pending = nil
			}
			if pack := extractPack(rest); pack != "" {
				runs = append(runs, InstallReportOSDriverRun{
					Pack:     pack,
					Status:   "missing",
					ExitCode: 2,
				})
			}
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "[OMB] Adding drivers:"); ok {
			if pending != nil {
				pending.Status = "error"
				runs = append(runs, *pending)
			}
			if pack := extractPack(rest); pack != "" {
				pending = &InstallReportOSDriverRun{
					Pack:   pack,
					Status: "error",
				}
			} else {
				pending = nil
			}
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "[OMB] Exit code:"); ok && pending != nil {
			code, err := strconv.Atoi(strings.TrimSpace(rest))
			if err == nil {
				pending.ExitCode = code
				if code == 0 {
					pending.Status = "ok"
				} else {
					pending.Status = "error"
				}
			}
			runs = append(runs, *pending)
			pending = nil
		}
	}
	if pending != nil {
		runs = append(runs, *pending)
	}
	return runs
}

// sanitizeReportSerial trims, drops SMBIOS/DMI placeholders and keeps safe
// printable characters up to 128 runes.
func sanitizeReportSerial(raw string) string {
	clean := cleanSMBIOSValue(sanitizeReportField(raw, 128))
	if clean == "" {
		return ""
	}
	return clean
}

// parseHexRawMAC parses a 12-hex-digit MAC (from iPXE ${net0/mac:hexraw})
// into lowercase colon form "aa:bb:cc:dd:ee:ff".
func parseHexRawMAC(raw string) (string, bool) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if len(raw) != 12 {
		return "", false
	}
	for i := 0; i < 12; i++ {
		c := raw[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", false
		}
	}
	formatted := raw[0:2] + ":" + raw[2:4] + ":" + raw[4:6] + ":" + raw[6:8] + ":" + raw[8:10] + ":" + raw[10:12]
	return NormalizeMAC(formatted)
}

// splitUbuntuAutoinstallMACPath strips an optional "/mac/<12hex>/" segment from
// "ubuntu-autoinstall/<id>/<sha>/mac/<12hex>/<file>" and returns the canonical
// asset path alongside the normalized MAC.
func splitUbuntuAutoinstallMACPath(name string) (canonical string, mac string) {
	parts := strings.Split(name, "/")
	if len(parts) == 6 && parts[0] == "ubuntu-autoinstall" && parts[3] == "mac" {
		if norm, ok := parseHexRawMAC(parts[4]); ok {
			return parts[0] + "/" + parts[1] + "/" + parts[2] + "/" + parts[5], norm
		}
	}
	return name, ""
}

func resolveInstallReportMAC(ctx context.Context, store InstallReportTokenStore, explicitMAC, remoteAddr string) string {
	if norm, ok := NormalizeMAC(explicitMAC); ok {
		return norm
	}
	if store == nil {
		return ""
	}
	ip := clientIPKey(remoteAddr)
	if ip == "" {
		return ""
	}
	mac, ok, err := store.LookupRecentChoiceMAC(ctx, ip, time.Now().UTC().Add(-installReportMACLookback))
	if err != nil || !ok {
		return ""
	}
	return mac
}

func issueInstallReportToken(ctx context.Context, publisher *Publisher, explicitMAC, remoteAddr string, installationID int64, osKind string) (string, bool) {
	if publisher == nil {
		return "", false
	}
	hasSoftware := publisher.Software().HasPackagesForInstallation(installationID)
	if !publisher.AfterInstall().InstallReportEnabled() && !hasSoftware {
		return "", false
	}
	store := publisher.InstallReportTokens()
	if store == nil {
		return "", false
	}
	mac := resolveInstallReportMAC(ctx, store, explicitMAC, remoteAddr)
	if mac == "" {
		return "", false
	}
	raw, hash, err := GenerateInstallReportToken()
	if err != nil {
		return "", false
	}
	ttl := InstallReportTokenTTL
	if hasSoftware {
		ttl = time.Duration(SoftwareInstallTokenTTL) * time.Second
	}
	now := time.Now().UTC()
	machineKey := ComputeMachineKey("", "", mac)
	if id, ok := publisher.OSDrivers().ResolveIdentity(mac, remoteAddr); ok && id.MachineKey != "" {
		machineKey = id.MachineKey
	}
	if err := store.CreateInstallReportToken(ctx, InstallReportToken{
		TokenHash:      hash,
		MachineKey:     machineKey,
		MAC:            mac,
		InstallationID: installationID,
		OSKind:         osKind,
		CreatedAt:      now,
		ExpiresAt:      now.Add(ttl),
	}); err != nil {
		return "", false
	}
	return raw, true
}

func installReportEventPath(installationID int64, osKind, hostname, serial string) string {
	q := url.Values{}
	if installationID > 0 {
		q.Set("installation", strconv.FormatInt(installationID, 10))
	}
	if osKind != "" {
		q.Set("os", osKind)
	}
	if hostname != "" {
		q.Set("host", hostname)
	}
	if serial != "" {
		q.Set("serial", serial)
	}
	if encoded := q.Encode(); encoded != "" {
		return "/boot/install-report?" + encoded
	}
	return "/boot/install-report"
}

func resolveInstallReportSerial(ctx context.Context, publisher *Publisher, store InstallReportTokenStore, mac, remoteAddr, reported string) string {
	if clean := sanitizeReportSerial(reported); clean != "" {
		return clean
	}
	if publisher != nil {
		if id, ok := publisher.OSDrivers().LookupHello(mac, remoteAddr); ok {
			if clean := sanitizeReportSerial(id.Serial); clean != "" {
				return clean
			}
		}
	}
	if lookup, ok := store.(InstallReportHelloSerialLookup); ok {
		if raw, found, err := lookup.LookupRecentHelloSerial(ctx, mac); err == nil && found {
			if clean := sanitizeReportSerial(raw); clean != "" {
				return clean
			}
		}
	}
	return ""
}

func handleInstallReport(publisher *Publisher, record func(Event)) http.HandlerFunc {
	limiter := newBootRateLimiter(installReportRateLimit, installReportRateWindow, 1024)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !limiter.allow(clientIPKey(r.RemoteAddr)) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		store := publisher.InstallReportTokens()
		if store == nil {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxInstallReportBodyBytes+1))
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(body) > maxInstallReportBodyBytes {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		var req installReportRequest
		if len(strings.TrimSpace(string(body))) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
		}
		if strings.TrimSpace(req.Token) == "" {
			req.Token = r.URL.Query().Get("t")
		}
		rawHost := firstNonEmpty(req.Hostname, req.ShortHostname)
		if strings.TrimSpace(rawHost) == "" {
			rawHost = r.URL.Query().Get("h")
		}
		rawSerial := firstNonEmpty(req.Serial, req.ShortSerial)
		if strings.TrimSpace(rawSerial) == "" {
			rawSerial = r.URL.Query().Get("s")
		}
		tokenHash, ok := HashInstallReportToken(req.Token)
		if !ok {
			http.Error(w, "invalid token", http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		tok, result, err := store.ConsumeInstallReportToken(r.Context(), tokenHash, now)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		switch result {
		case InstallReportConsumed:
			host := sanitizeReportHostname(rawHost)
			serial := resolveInstallReportSerial(r.Context(), publisher, store, tok.MAC, r.RemoteAddr, rawSerial)
			if req.hasDetail() || host != "" || serial != "" {
				if dataStore, ok := store.(InstallReportDataStore); ok {
					_ = dataStore.SaveInstallReport(r.Context(), InstallReportRecord{
						MachineKey:     tok.MachineKey,
						MAC:            tok.MAC,
						InstallationID: tok.InstallationID,
						OSKind:         tok.OSKind,
						Hostname:       host,
						Serial:         serial,
						CreatedAt:      now,
						Detail:         req.sanitizeDetail(),
					})
				}
			}
			if record != nil {
				record(Event{
					Kind:       "install_complete",
					Path:       installReportEventPath(tok.InstallationID, tok.OSKind, host, serial),
					RemoteAddr: r.RemoteAddr,
					MAC:        tok.MAC,
					MachineKey: tok.MachineKey,
					At:         now,
					Status:     http.StatusOK,
				})
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case InstallReportAlreadyUsed:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}
}
