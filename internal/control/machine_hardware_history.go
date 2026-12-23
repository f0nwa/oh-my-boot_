package control

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"omb/internal/boot"
)

const defaultHardwareHistoryLimit = 200

// MachineHardwareChange describes one recorded hardware configuration change
// between two installation reports for a machine.
type MachineHardwareChange struct {
	ID           int64                       `json:"id"`
	MachineID    int64                       `json:"machine_id"`
	ReportID     int64                       `json:"report_id,omitempty"`
	ObservedAt   time.Time                   `json:"observed_at"`
	OSKind       string                      `json:"os_kind,omitempty"`
	Diff         []MachineHardwareDiffItem   `json:"diff"`
	PrevHardware *boot.InstallReportHardware `json:"prev_hardware,omitempty"`
	NewHardware  *boot.InstallReportHardware `json:"new_hardware,omitempty"`
	ReportExists bool                        `json:"report_exists,omitempty"`
	Categories   string                      `json:"-"`
}

type hardwareHistoryCategoryFilter struct {
	Field string
	Count int
}

// MachineHardwareHistoryStore persists and reads per-machine hardware change logs.
type MachineHardwareHistoryStore interface {
	ListMachineHardwareChanges(ctx context.Context, machineID int64, limit int) ([]MachineHardwareChange, error)
}

var hardwareHistoryCategoryOrder = []string{
	"cpu", "ram", "disks", "gpus", "bios", "motherboard", "nics", "security", "battery",
}

func canonicalRAMHistoryKey(ram *boot.InstallReportRAM) string {
	if ram == nil {
		return ""
	}
	mods := make([]string, 0, len(ram.Modules))
	for _, m := range ram.Modules {
		mods = append(mods, fmt.Sprintf(
			"%d|%s|%d|%s|%s|%s",
			m.CapacityBytes,
			strings.ToLower(strings.TrimSpace(m.Type)),
			m.SpeedMHz,
			strings.ToLower(strings.TrimSpace(m.Manufacturer)),
			strings.ToLower(strings.TrimSpace(m.PartNumber)),
			strings.ToLower(strings.TrimSpace(m.Serial)),
		))
	}
	sort.Strings(mods)
	roundedTotal := (ram.TotalBytes + (128 << 20)) / (256 << 20)
	return fmt.Sprintf("%d|%s|%s", roundedTotal, strings.ToLower(strings.TrimSpace(ram.Type)), strings.Join(mods, ";"))
}

func normalizeBIOSDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, layout := range []string{"2006-01-02", "01/02/2006", "02.01.2006", "2006/01/02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return strings.ToLower(s)
}

func canonicalBIOSKey(b *boot.InstallReportBIOS) string {
	if b == nil {
		return ""
	}
	ver := strings.ToLower(strings.TrimSpace(b.Version))
	dt := normalizeBIOSDate(b.Date)
	if ver == "" && dt == "" {
		return ""
	}
	return ver + "|" + dt
}

func formatBIOSForDiff(b *boot.InstallReportBIOS) string {
	if b == nil {
		return ""
	}
	ver := strings.TrimSpace(b.Version)
	dt := strings.TrimSpace(b.Date)
	if ver != "" && dt != "" {
		return ver + " (" + dt + ")"
	}
	if ver != "" {
		return ver
	}
	return dt
}

func canonicalMotherboardKey(mb *boot.InstallReportMotherboard) string {
	if mb == nil {
		return ""
	}
	maker := strings.ToLower(strings.TrimSpace(mb.Manufacturer))
	prod := strings.ToLower(strings.TrimSpace(mb.Product))
	if maker == "" && prod == "" {
		return ""
	}
	return maker + "|" + prod
}

func formatMotherboardForDiff(mb *boot.InstallReportMotherboard) string {
	if mb == nil {
		return ""
	}
	maker := strings.TrimSpace(mb.Manufacturer)
	prod := strings.TrimSpace(mb.Product)
	if maker != "" && prod != "" {
		if strings.HasPrefix(strings.ToLower(prod), strings.ToLower(maker)) {
			return prod
		}
		return maker + " " + prod
	}
	if prod != "" {
		return prod
	}
	return maker
}

func canonicalNICsKey(nics []boot.InstallReportNIC) string {
	if len(nics) == 0 {
		return ""
	}
	items := make([]string, 0, len(nics))
	for _, n := range nics {
		mac := strings.ToLower(strings.TrimSpace(n.MAC))
		media := strings.ToLower(strings.TrimSpace(n.MediaType))
		if mac != "" {
			items = append(items, mac+"|"+media)
			continue
		}
		desc := strings.ToLower(strings.TrimSpace(n.Description))
		if desc == "" {
			desc = strings.ToLower(strings.TrimSpace(n.Name))
		}
		if desc != "" || media != "" {
			items = append(items, desc+"|"+media)
		}
	}
	if len(items) == 0 {
		return ""
	}
	sort.Strings(items)
	return strings.Join(items, ";")
}

func formatNICsForDiff(nics []boot.InstallReportNIC) string {
	if len(nics) == 0 {
		return ""
	}
	items := make([]string, 0, len(nics))
	for _, n := range nics {
		desc := strings.TrimSpace(n.Description)
		if desc == "" {
			desc = strings.TrimSpace(n.Name)
		}
		mac := strings.ToLower(strings.TrimSpace(n.MAC))
		media := strings.TrimSpace(n.MediaType)
		var parts []string
		if desc != "" {
			parts = append(parts, desc)
		}
		if mac != "" {
			parts = append(parts, mac)
		}
		if media != "" {
			parts = append(parts, media)
		}
		if len(parts) > 0 {
			items = append(items, strings.Join(parts, " · "))
		}
	}
	return strings.Join(items, ", ")
}

func canonicalSecurityKey(sec *boot.InstallReportSecurity) string {
	if sec == nil {
		return ""
	}
	sb := strings.ToLower(strings.TrimSpace(sec.SecureBoot))
	tpmVer := strings.ToLower(strings.TrimSpace(sec.TPMVersion))
	if sb == "" && !sec.TPMPresent && tpmVer == "" {
		return ""
	}
	return fmt.Sprintf("%s|%t|%s", sb, sec.TPMPresent, tpmVer)
}

func formatSecurityForDiff(sec *boot.InstallReportSecurity, lang string) string {
	if sec == nil {
		return ""
	}
	var parts []string
	switch strings.ToLower(strings.TrimSpace(sec.SecureBoot)) {
	case "enabled":
		parts = append(parts, "Secure Boot "+translate(lang, "включён"))
	case "disabled":
		parts = append(parts, "Secure Boot "+translate(lang, "выключен"))
	case "unsupported":
		parts = append(parts, "Secure Boot: Legacy BIOS")
	}
	if sec.TPMPresent || strings.TrimSpace(sec.TPMVersion) != "" {
		ver := strings.TrimSpace(sec.TPMVersion)
		if ver == "" {
			parts = append(parts, "TPM")
		} else {
			parts = append(parts, "TPM "+ver)
		}
	}
	return strings.Join(parts, " · ")
}

func canonicalBatterySerialKey(b *boot.InstallReportBattery) string {
	if b == nil {
		return ""
	}
	var items []string
	seen := make(map[string]struct{})
	for _, part := range strings.Split(b.Serial, ",") {
		v := strings.ToLower(strings.TrimSpace(part))
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		items = append(items, v)
	}
	if len(items) == 0 {
		return ""
	}
	sort.Strings(items)
	return strings.Join(items, ",")
}

func formatBatterySerialForDiff(b *boot.InstallReportBattery) string {
	if b == nil {
		return ""
	}
	s := strings.TrimSpace(b.Serial)
	if s == "" {
		return ""
	}
	return "S/N " + s
}

func batterySerialDiffItem(prev, cur *boot.InstallReportBattery) (MachineHardwareDiffItem, bool) {
	prevKey := canonicalBatterySerialKey(prev)
	curKey := canonicalBatterySerialKey(cur)
	if prevKey == "" || curKey == "" || prevKey == curKey {
		return MachineHardwareDiffItem{}, false
	}
	return MachineHardwareDiffItem{
		Field:  "battery",
		Before: formatBatterySerialForDiff(prev),
		After:  formatBatterySerialForDiff(cur),
	}, true
}

// ComputeHardwareHistoryDiff compares two hardware snapshots across all 9 tracked
// categories (CPU, RAM with module PartNumber/Serial, storage, GPU, BIOS,
// motherboard, NICs, Secure Boot/TPM, and battery S/N).
func ComputeHardwareHistoryDiff(prev, cur *boot.InstallReportHardware, lang string) []MachineHardwareDiffItem {
	if prev.IsEmpty() || cur.IsEmpty() {
		return nil
	}
	pCPU, pRAM, pStor, pGPU := formatHardwareCSV(prev, lang)
	cCPU, cRAM, cStor, cGPU := formatHardwareCSV(cur, lang)
	var diff []MachineHardwareDiffItem
	if canonicalCPUKey(prev.CPU) != canonicalCPUKey(cur.CPU) {
		diff = append(diff, MachineHardwareDiffItem{Field: "cpu", Before: pCPU, After: cCPU})
	}
	if canonicalRAMHistoryKey(prev.RAM) != canonicalRAMHistoryKey(cur.RAM) {
		diff = append(diff, MachineHardwareDiffItem{Field: "ram", Before: pRAM, After: cRAM})
	}
	if canonicalDisksKey(prev.Disks) != canonicalDisksKey(cur.Disks) {
		diff = append(diff, MachineHardwareDiffItem{Field: "disks", Before: pStor, After: cStor})
	}
	if canonicalGPUsKey(prev.GPUs) != canonicalGPUsKey(cur.GPUs) {
		diff = append(diff, MachineHardwareDiffItem{Field: "gpus", Before: pGPU, After: cGPU})
	}
	if canonicalBIOSKey(prev.BIOS) != canonicalBIOSKey(cur.BIOS) {
		diff = append(diff, MachineHardwareDiffItem{
			Field:  "bios",
			Before: formatBIOSForDiff(prev.BIOS),
			After:  formatBIOSForDiff(cur.BIOS),
		})
	}
	if canonicalMotherboardKey(prev.Motherboard) != canonicalMotherboardKey(cur.Motherboard) {
		diff = append(diff, MachineHardwareDiffItem{
			Field:  "motherboard",
			Before: formatMotherboardForDiff(prev.Motherboard),
			After:  formatMotherboardForDiff(cur.Motherboard),
		})
	}
	if canonicalNICsKey(prev.NICs) != canonicalNICsKey(cur.NICs) {
		diff = append(diff, MachineHardwareDiffItem{
			Field:  "nics",
			Before: formatNICsForDiff(prev.NICs),
			After:  formatNICsForDiff(cur.NICs),
		})
	}
	if canonicalSecurityKey(prev.Security) != canonicalSecurityKey(cur.Security) {
		diff = append(diff, MachineHardwareDiffItem{
			Field:  "security",
			Before: formatSecurityForDiff(prev.Security, lang),
			After:  formatSecurityForDiff(cur.Security, lang),
		})
	}
	if item, ok := batterySerialDiffItem(prev.Battery, cur.Battery); ok {
		diff = append(diff, item)
	}
	return diff
}

func prepareHardwareChangesForView(changes []MachineHardwareChange, reports []boot.InstallReportSummary, lang string) ([]MachineHardwareChange, []hardwareHistoryCategoryFilter) {
	if len(changes) == 0 {
		return nil, nil
	}
	reportSet := make(map[int64]struct{}, len(reports))
	for _, rep := range reports {
		if rep.ID > 0 {
			reportSet[rep.ID] = struct{}{}
		}
	}
	counts := make(map[string]int, len(hardwareHistoryCategoryOrder))
	out := make([]MachineHardwareChange, 0, len(changes))
	for _, ch := range changes {
		if !ch.PrevHardware.IsEmpty() && !ch.NewHardware.IsEmpty() {
			if localized := ComputeHardwareHistoryDiff(ch.PrevHardware, ch.NewHardware, lang); len(localized) > 0 {
				ch.Diff = localized
			}
		}
		if ch.ReportID > 0 {
			_, ch.ReportExists = reportSet[ch.ReportID]
		}
		seen := make(map[string]struct{}, len(ch.Diff))
		var cats []string
		for _, item := range ch.Diff {
			if item.Field == "" {
				continue
			}
			if _, ok := seen[item.Field]; ok {
				continue
			}
			seen[item.Field] = struct{}{}
			cats = append(cats, item.Field)
			counts[item.Field]++
		}
		ch.Categories = strings.Join(cats, " ")
		out = append(out, ch)
	}
	filters := make([]hardwareHistoryCategoryFilter, 0, len(counts))
	for _, field := range hardwareHistoryCategoryOrder {
		if c := counts[field]; c > 0 {
			filters = append(filters, hardwareHistoryCategoryFilter{Field: field, Count: c})
		}
	}
	return out, filters
}
