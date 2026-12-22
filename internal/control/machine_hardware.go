package control

import (
	"fmt"
	"math"
	"strings"

	"omb/internal/boot"
)

func formatBinaryMemBytes(b int64, lang string) string {
	if b <= 0 {
		return ""
	}
	gbUnit, mbUnit := "ГБ", "МБ"
	if lang == langEN {
		gbUnit, mbUnit = "GB", "MB"
	}
	const (
		mib = 1024 * 1024
		gib = 1024 * 1024 * 1024
	)
	if b >= gib {
		val := float64(b) / float64(gib)
		rounded := math.Round(val)
		if math.Abs(val-rounded) < 0.05 {
			return fmt.Sprintf("%.0f %s", rounded, gbUnit)
		}
		return fmt.Sprintf("%.1f %s", val, gbUnit)
	}
	val := math.Round(float64(b) / float64(mib))
	if val < 1 {
		val = 1
	}
	return fmt.Sprintf("%.0f %s", val, mbUnit)
}

func formatDiskSizeBytes(b int64, lang string) string {
	if b <= 0 {
		return ""
	}
	tbUnit, gbUnit, mbUnit := "ТБ", "ГБ", "МБ"
	if lang == langEN {
		tbUnit, gbUnit, mbUnit = "TB", "GB", "MB"
	}
	const (
		gib = 1024 * 1024 * 1024
		gb  = 1000 * 1000 * 1000
		tb  = 1000 * 1000 * 1000 * 1000
		mb  = 1000 * 1000
	)
	// Exact GiB multiples (e.g. VM virtual disks: 64 GiB, 128 GiB) look cleaner in GiB.
	if b >= gib && b%gib == 0 {
		g := b / gib
		if g >= 1024 && g%1024 == 0 {
			return fmt.Sprintf("%d %s", g/1024, tbUnit)
		}
		return fmt.Sprintf("%d %s", g, gbUnit)
	}
	if b >= tb {
		val := float64(b) / float64(tb)
		rounded := math.Round(val)
		if math.Abs(val-rounded) < 0.05 {
			return fmt.Sprintf("%.0f %s", rounded, tbUnit)
		}
		return fmt.Sprintf("%.1f %s", val, tbUnit)
	}
	if b >= gb {
		val := math.Round(float64(b) / float64(gb))
		return fmt.Sprintf("%.0f %s", val, gbUnit)
	}
	val := math.Round(float64(b) / float64(mb))
	if val < 1 {
		val = 1
	}
	return fmt.Sprintf("%.0f %s", val, mbUnit)
}

func formatCPUCoresThreads(cpu *boot.InstallReportCPU, lang string) string {
	if cpu == nil || (cpu.Cores <= 0 && cpu.Threads <= 0) {
		return ""
	}
	if cpu.Cores > 0 && cpu.Threads > 0 {
		return fmt.Sprintf(translate(lang, "%d яд. / %d пот."), cpu.Cores, cpu.Threads)
	}
	if cpu.Cores > 0 {
		return fmt.Sprintf(translate(lang, "%d яд."), cpu.Cores)
	}
	return fmt.Sprintf(translate(lang, "%d пот."), cpu.Threads)
}

func formatRAMModuleLabel(m boot.InstallReportRAMModule, lang string) string {
	mhzUnit := translate(lang, "МГц")
	var parts []string
	if sz := formatBinaryMemBytes(m.CapacityBytes, lang); sz != "" {
		parts = append(parts, sz)
	}
	if m.SpeedMHz > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", m.SpeedMHz, mhzUnit))
	}
	if m.Manufacturer != "" {
		parts = append(parts, m.Manufacturer)
	}
	if m.PartNumber != "" {
		parts = append(parts, m.PartNumber)
	}
	if m.Serial != "" {
		parts = append(parts, "S/N "+m.Serial)
	}
	body := strings.Join(parts, " · ")
	if m.Slot != "" && body != "" {
		return m.Slot + ": " + body
	}
	if m.Slot != "" {
		return m.Slot
	}
	return body
}

func formatDiskKind(d boot.InstallReportDisk) string {
	bus := strings.TrimSpace(d.BusType)
	media := strings.TrimSpace(d.MediaType)
	if bus != "" && media != "" {
		if strings.EqualFold(bus, media) {
			return bus
		}
		return bus + " " + media
	}
	if bus != "" {
		return bus
	}
	return media
}

// formatHardwareCSV formats CPU, RAM, Storage and GPU columns for /machines.csv.
func formatHardwareCSV(hw *boot.InstallReportHardware, lang string) (cpu, ram, storage, gpu string) {
	if hw.IsEmpty() {
		return "", "", "", ""
	}
	if hw.CPU != nil {
		cpu = hw.CPU.Model
		if ct := formatCPUCoresThreads(hw.CPU, lang); ct != "" {
			if cpu != "" {
				cpu += " (" + ct + ")"
			} else {
				cpu = ct
			}
		}
	}
	if hw.RAM != nil {
		var parts []string
		if sz := formatBinaryMemBytes(hw.RAM.TotalBytes, lang); sz != "" {
			parts = append(parts, sz)
		}
		if hw.RAM.Type != "" {
			parts = append(parts, hw.RAM.Type)
		}
		ram = strings.Join(parts, " ")
		if len(hw.RAM.Modules) > 0 {
			mods := make([]string, 0, len(hw.RAM.Modules))
			for _, m := range hw.RAM.Modules {
				if lbl := formatRAMModuleLabel(m, lang); lbl != "" {
					mods = append(mods, lbl)
				}
			}
			if len(mods) > 0 {
				if ram != "" {
					ram += " (" + strings.Join(mods, "; ") + ")"
				} else {
					ram = strings.Join(mods, "; ")
				}
			}
		}
	}
	if len(hw.Disks) > 0 {
		items := make([]string, 0, len(hw.Disks))
		for _, d := range hw.Disks {
			var parts []string
			if d.Model != "" {
				parts = append(parts, d.Model)
			}
			if sz := formatDiskSizeBytes(d.SizeBytes, lang); sz != "" {
				parts = append(parts, sz)
			}
			if kind := formatDiskKind(d); kind != "" {
				parts = append(parts, kind)
			}
			if len(parts) > 0 {
				items = append(items, strings.Join(parts, " "))
			}
		}
		storage = strings.Join(items, ", ")
	}
	if len(hw.GPUs) > 0 {
		items := make([]string, 0, len(hw.GPUs))
		for _, g := range hw.GPUs {
			s := g.Name
			if vram := formatBinaryMemBytes(g.VRAMBytes, lang); vram != "" {
				s += " (" + vram + " VRAM)"
			}
			if s != "" {
				items = append(items, s)
			}
		}
		gpu = strings.Join(items, ", ")
	}
	return cpu, ram, storage, gpu
}

// HardwareSearchText returns a flat searchable string covering CPU, RAM,
// storage and GPU details in both Russian and English units.
func (m MachineInfo) HardwareSearchText() string {
	return hardwareSearchText(m.Hardware)
}

func hardwareSearchText(hw *boot.InstallReportHardware) string {
	if hw.IsEmpty() {
		return ""
	}
	cpuRU, ramRU, storRU, gpuRU := formatHardwareCSV(hw, langRU)
	cpuEN, ramEN, storEN, gpuEN := formatHardwareCSV(hw, langEN)
	parts := []string{cpuRU, ramRU, storRU, gpuRU, cpuEN, ramEN, storEN, gpuEN}
	if hw.BIOS != nil {
		parts = append(parts, hw.BIOS.Version, hw.BIOS.Date)
	}
	if hw.Motherboard != nil {
		parts = append(parts, hw.Motherboard.Manufacturer, hw.Motherboard.Product)
	}
	if hw.OS != nil {
		parts = append(parts, hw.OS.Name, hw.OS.Version, hw.OS.Build)
	}
	if hw.Security != nil {
		if hw.Security.SecureBoot != "" {
			parts = append(parts, "secure boot", hw.Security.SecureBoot)
			if hw.Security.SecureBoot == "enabled" {
				parts = append(parts, "включён")
			} else if hw.Security.SecureBoot == "disabled" {
				parts = append(parts, "выключен")
			}
		}
		if hw.Security.TPMPresent || hw.Security.TPMVersion != "" {
			parts = append(parts, "TPM", hw.Security.TPMVersion)
		}
	}
	for _, d := range hw.Disks {
		if d.HealthStatus != "" {
			parts = append(parts, d.HealthStatus)
		}
	}
	if hw.Battery != nil {
		parts = append(parts, hw.Battery.Name, hw.Battery.Serial, fmt.Sprintf("%d%%", hw.Battery.HealthPct))
	}
	for _, n := range hw.NICs {
		parts = append(parts, n.Name, n.Description, n.MAC, n.MediaType)
	}
	return strings.Join(parts, " ")
}

type machineHardwareDiskView struct {
	Model       string `json:"model,omitempty"`
	Size        string `json:"size,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Health      string `json:"health,omitempty"`
	HealthState string `json:"health_state,omitempty"` // "ok", "warn", "bad"
}

type machineHardwareGPUView struct {
	Name string `json:"name,omitempty"`
	VRAM string `json:"vram,omitempty"`
}

type machineHardwareNICView struct {
	Description string `json:"description,omitempty"`
	MAC         string `json:"mac,omitempty"`
	MediaType   string `json:"media_type,omitempty"`
}

type machineHardwareView struct {
	OSName          string                    `json:"os_name,omitempty"`
	OSBuild         string                    `json:"os_build,omitempty"`
	BIOSVersion     string                    `json:"bios_version,omitempty"`
	BIOSDate        string                    `json:"bios_date,omitempty"`
	Motherboard     string                    `json:"motherboard,omitempty"`
	SecureBootLabel string                    `json:"secure_boot_label,omitempty"`
	SecureBootState string                    `json:"secure_boot_state,omitempty"` // "ok", "warn", "muted"
	TPMLabel        string                    `json:"tpm_label,omitempty"`
	CPUModel        string                    `json:"cpu_model,omitempty"`
	CPUCores        string                    `json:"cpu_cores,omitempty"`
	RAMTotal        string                    `json:"ram_total,omitempty"`
	RAMType         string                    `json:"ram_type,omitempty"`
	RAMModules      []string                  `json:"ram_modules,omitempty"`
	Disks           []machineHardwareDiskView `json:"disks,omitempty"`
	GPUs            []machineHardwareGPUView  `json:"gpus,omitempty"`
	BatteryPct      string                    `json:"battery_pct,omitempty"`
	BatteryDetail   string                    `json:"battery_detail,omitempty"`
	BatteryState    string                    `json:"battery_state,omitempty"` // "ok", "warn", "bad"
	NICs            []machineHardwareNICView  `json:"nics,omitempty"`
}

func buildHardwareView(hw *boot.InstallReportHardware, lang string, batteryThreshold ...int) *machineHardwareView {
	if hw.IsEmpty() {
		return nil
	}
	v := &machineHardwareView{}
	if hw.OS != nil {
		var parts []string
		if hw.OS.Name != "" {
			parts = append(parts, hw.OS.Name)
		}
		if hw.OS.Version != "" && !strings.Contains(hw.OS.Name, hw.OS.Version) {
			parts = append(parts, hw.OS.Version)
		}
		v.OSName = strings.Join(parts, " ")
		v.OSBuild = hw.OS.Build
	}
	if hw.BIOS != nil {
		v.BIOSVersion = hw.BIOS.Version
		v.BIOSDate = hw.BIOS.Date
	}
	if hw.Motherboard != nil {
		if hw.Motherboard.Manufacturer != "" && hw.Motherboard.Product != "" {
			v.Motherboard = hw.Motherboard.Manufacturer + " " + hw.Motherboard.Product
		} else if hw.Motherboard.Product != "" {
			v.Motherboard = hw.Motherboard.Product
		} else {
			v.Motherboard = hw.Motherboard.Manufacturer
		}
	}
	if hw.Security != nil {
		switch hw.Security.SecureBoot {
		case "enabled":
			v.SecureBootLabel = "Secure Boot " + translate(lang, "включён")
			v.SecureBootState = "ok"
		case "disabled":
			v.SecureBootLabel = "Secure Boot " + translate(lang, "выключен")
			v.SecureBootState = "warn"
		case "unsupported":
			v.SecureBootLabel = "Secure Boot: Legacy BIOS"
			v.SecureBootState = "muted"
		}
		if hw.Security.TPMPresent || hw.Security.TPMVersion != "" {
			ver := hw.Security.TPMVersion
			if ver == "" {
				ver = "TPM"
			} else {
				ver = "TPM " + ver
			}
			if hw.Security.TPMReady {
				v.TPMLabel = ver + " (" + translate(lang, "готов") + ")"
			} else {
				v.TPMLabel = ver
			}
		}
	}
	if hw.CPU != nil {
		v.CPUModel = hw.CPU.Model
		v.CPUCores = formatCPUCoresThreads(hw.CPU, lang)
	}
	if hw.RAM != nil {
		v.RAMTotal = formatBinaryMemBytes(hw.RAM.TotalBytes, lang)
		v.RAMType = hw.RAM.Type
		for _, m := range hw.RAM.Modules {
			if lbl := formatRAMModuleLabel(m, lang); lbl != "" {
				v.RAMModules = append(v.RAMModules, lbl)
			}
		}
	}
	for _, d := range hw.Disks {
		dv := machineHardwareDiskView{
			Model:  d.Model,
			Size:   formatDiskSizeBytes(d.SizeBytes, lang),
			Kind:   formatDiskKind(d),
			Health: d.HealthStatus,
		}
		switch d.HealthStatus {
		case "Healthy":
			dv.HealthState = "ok"
		case "Warning":
			dv.HealthState = "warn"
		case "Unhealthy":
			dv.HealthState = "bad"
		}
		v.Disks = append(v.Disks, dv)
	}
	for _, g := range hw.GPUs {
		v.GPUs = append(v.GPUs, machineHardwareGPUView{
			Name: g.Name,
			VRAM: formatBinaryMemBytes(g.VRAMBytes, lang),
		})
	}
	if hw.Battery != nil && (hw.Battery.HealthPct > 0 || hw.Battery.DesignMWh > 0) {
		if hw.Battery.HealthPct > 0 {
			v.BatteryPct = fmt.Sprintf("%d%%", hw.Battery.HealthPct)
		}
		var details []string
		if hw.Battery.FullMWh > 0 && hw.Battery.DesignMWh > 0 {
			whUnit := translate(lang, "Вт·ч")
			details = append(details, fmt.Sprintf("%.1f / %.1f %s", float64(hw.Battery.FullMWh)/1000.0, float64(hw.Battery.DesignMWh)/1000.0, whUnit))
		}
		if hw.Battery.CycleCount > 0 {
			details = append(details, fmt.Sprintf("%d %s", hw.Battery.CycleCount, translate(lang, "цикл.")))
		}
		if hw.Battery.Serial != "" {
			details = append(details, "S/N "+hw.Battery.Serial)
		}
		v.BatteryDetail = strings.Join(details, " · ")
		threshold := DefaultBatteryWearThresholdPct
		if len(batteryThreshold) > 0 && batteryThreshold[0] > 0 {
			threshold = NormalizeBatteryWearThreshold(batteryThreshold[0])
		}
		badThreshold := max(threshold-20, 0)
		if hw.Battery.HealthPct > 0 && hw.Battery.HealthPct < badThreshold {
			v.BatteryState = "bad"
		} else if hw.Battery.HealthPct > 0 && hw.Battery.HealthPct < threshold {
			v.BatteryState = "warn"
		} else {
			v.BatteryState = "ok"
		}
	}
	for _, n := range hw.NICs {
		desc := n.Description
		if desc == "" {
			desc = n.Name
		}
		v.NICs = append(v.NICs, machineHardwareNICView{
			Description: desc,
			MAC:         n.MAC,
			MediaType:   n.MediaType,
		})
	}
	return v
}
