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
	return strings.Join([]string{cpuRU, ramRU, storRU, gpuRU, cpuEN, ramEN, storEN, gpuEN}, " ")
}

type machineHardwareDiskView struct {
	Model string `json:"model,omitempty"`
	Size  string `json:"size,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

type machineHardwareGPUView struct {
	Name string `json:"name,omitempty"`
	VRAM string `json:"vram,omitempty"`
}

type machineHardwareView struct {
	CPUModel   string                    `json:"cpu_model,omitempty"`
	CPUCores   string                    `json:"cpu_cores,omitempty"`
	RAMTotal   string                    `json:"ram_total,omitempty"`
	RAMType    string                    `json:"ram_type,omitempty"`
	RAMModules []string                  `json:"ram_modules,omitempty"`
	Disks      []machineHardwareDiskView `json:"disks,omitempty"`
	GPUs       []machineHardwareGPUView  `json:"gpus,omitempty"`
}

func buildHardwareView(hw *boot.InstallReportHardware, lang string) *machineHardwareView {
	if hw.IsEmpty() {
		return nil
	}
	v := &machineHardwareView{}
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
		v.Disks = append(v.Disks, machineHardwareDiskView{
			Model: d.Model,
			Size:  formatDiskSizeBytes(d.SizeBytes, lang),
			Kind:  formatDiskKind(d),
		})
	}
	for _, g := range hw.GPUs {
		v.GPUs = append(v.GPUs, machineHardwareGPUView{
			Name: g.Name,
			VRAM: formatBinaryMemBytes(g.VRAMBytes, lang),
		})
	}
	return v
}
