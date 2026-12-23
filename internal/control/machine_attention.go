package control

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/boot"
)

const (
	DefaultBatteryWearThresholdPct = 80
	MinBatteryWearThresholdPct     = 10
	MaxBatteryWearThresholdPct     = 95
)

func NormalizeBatteryWearThreshold(v int) int {
	if v <= 0 {
		return DefaultBatteryWearThresholdPct
	}
	if v < MinBatteryWearThresholdPct {
		return MinBatteryWearThresholdPct
	}
	if v > MaxBatteryWearThresholdPct {
		return MaxBatteryWearThresholdPct
	}
	return v
}

// MachineAttentionPolicy controls which post-install report signals raise the
// "Needs attention" marker on /machines, machine cards, and the top navigation.
type MachineAttentionPolicy struct {
	Enabled                 bool
	CheckHardware           bool
	CheckProblems           bool
	CheckSetupErr           bool
	CheckDiskHealth         bool
	CheckBattery            bool
	BatteryWearThresholdPct int
	CheckSecureBoot         bool
	CheckSoftwareErrors     bool
}

func (p MachineAttentionPolicy) EffectiveBatteryWearThresholdPct() int {
	return NormalizeBatteryWearThreshold(p.BatteryWearThresholdPct)
}

func DefaultMachineAttentionPolicy() MachineAttentionPolicy {
	return MachineAttentionPolicy{
		Enabled:                 true,
		CheckHardware:           true,
		CheckProblems:           true,
		CheckSetupErr:           true,
		CheckDiskHealth:         true,
		CheckBattery:            true,
		BatteryWearThresholdPct: DefaultBatteryWearThresholdPct,
		CheckSecureBoot:         true,
		CheckSoftwareErrors:     true,
	}
}

// MachineHardwareDiffItem describes one changed hardware category ("before -> after").
type MachineHardwareDiffItem struct {
	Field  string `json:"field"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// MachineAttentionState is the evaluated attention status of a machine under
// the active MachineAttentionPolicy.
type MachineAttentionState struct {
	Active            bool
	HasHardwareChange bool
	HasProblems       bool
	HasSetupErr       bool
	HasDiskHealth     bool
	HasBatteryWear    bool
	HasSecureBootOff  bool
	HasSoftwareErrors bool
	DiskHealthIssues  []string
	BatteryHealthPct  int
	Severity          string // "error", "warn", or ""
	Summary           string
	Diff              []MachineHardwareDiffItem
	Acknowledged      bool
	AckBy             string
	AckAt             *time.Time
}

// MachineAttentionStore persists report summaries, hardware diffs, operator
// acknowledgements, and the global attention policy.
type MachineAttentionStore interface {
	SyncMachineReports(ctx context.Context, summaries []boot.InstallReportMachineSummary) error
	MachineAttentionPolicy(ctx context.Context) (MachineAttentionPolicy, error)
	SaveMachineAttentionPolicy(ctx context.Context, p MachineAttentionPolicy) error
	AckMachineAttention(ctx context.Context, id int64, reportID int64, actor string) error
}

func canonicalCPUKey(cpu *boot.InstallReportCPU) string {
	if cpu == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(cpu.Model)) + fmt.Sprintf("|%d|%d|%d", cpu.Cores, cpu.Threads, cpu.Sockets)
}

func canonicalRAMKey(ram *boot.InstallReportRAM) string {
	if ram == nil {
		return ""
	}
	mods := make([]string, 0, len(ram.Modules))
	for _, m := range ram.Modules {
		mods = append(mods, fmt.Sprintf("%d|%s|%d|%s", m.CapacityBytes, strings.ToLower(m.Type), m.SpeedMHz, strings.ToLower(m.Manufacturer)))
	}
	sort.Strings(mods)
	// Round total RAM to nearest 256 MiB to avoid tiny BIOS/OS reservation jitter when modules are absent.
	roundedTotal := (ram.TotalBytes + (128 << 20)) / (256 << 20)
	return fmt.Sprintf("%d|%s|%s", roundedTotal, strings.ToLower(ram.Type), strings.Join(mods, ";"))
}

func canonicalDisksKey(disks []boot.InstallReportDisk) string {
	if len(disks) == 0 {
		return ""
	}
	items := make([]string, 0, len(disks))
	for _, d := range disks {
		// Round disk size to nearest 1 GB to avoid minor reporting differences across OS tools.
		gb := (d.SizeBytes + 500_000_000) / 1_000_000_000
		items = append(items, fmt.Sprintf("%s|%d|%s|%s", strings.ToLower(strings.TrimSpace(d.Model)), gb, strings.ToLower(d.BusType), strings.ToLower(d.MediaType)))
	}
	sort.Strings(items)
	return strings.Join(items, ";")
}

func canonicalGPUsKey(gpus []boot.InstallReportGPU) string {
	if len(gpus) == 0 {
		return ""
	}
	items := make([]string, 0, len(gpus))
	for _, g := range gpus {
		mb := (g.VRAMBytes + (64 << 20)) / (128 << 20)
		items = append(items, fmt.Sprintf("%s|%d", strings.ToLower(strings.TrimSpace(g.Name)), mb))
	}
	sort.Strings(items)
	return strings.Join(items, ";")
}

// ComputeHardwareDiff compares two hardware snapshots and returns changed
// categories formatted in the requested language.
func ComputeHardwareDiff(prev, cur *boot.InstallReportHardware, lang string) []MachineHardwareDiffItem {
	if prev.IsEmpty() || cur.IsEmpty() {
		return nil
	}
	pCPU, pRAM, pStor, pGPU := formatHardwareCSV(prev, lang)
	cCPU, cRAM, cStor, cGPU := formatHardwareCSV(cur, lang)
	var diff []MachineHardwareDiffItem
	if canonicalCPUKey(prev.CPU) != canonicalCPUKey(cur.CPU) {
		diff = append(diff, MachineHardwareDiffItem{Field: "cpu", Before: pCPU, After: cCPU})
	}
	if canonicalRAMKey(prev.RAM) != canonicalRAMKey(cur.RAM) {
		diff = append(diff, MachineHardwareDiffItem{Field: "ram", Before: pRAM, After: cRAM})
	}
	if canonicalDisksKey(prev.Disks) != canonicalDisksKey(cur.Disks) {
		diff = append(diff, MachineHardwareDiffItem{Field: "disks", Before: pStor, After: cStor})
	}
	if canonicalGPUsKey(prev.GPUs) != canonicalGPUsKey(cur.GPUs) {
		diff = append(diff, MachineHardwareDiffItem{Field: "gpus", Before: pGPU, After: cGPU})
	}
	if item, ok := batterySerialDiffItem(prev.Battery, cur.Battery); ok {
		diff = append(diff, item)
	}
	return diff
}

func hardwareDiffFieldLabel(field, lang string) string {
	switch field {
	case "cpu":
		return translate(lang, "Процессор")
	case "ram":
		return translate(lang, "Память (RAM)")
	case "disks":
		return translate(lang, "Накопители")
	case "gpus":
		return translate(lang, "Видеокарта")
	case "bios":
		return "BIOS"
	case "motherboard":
		return translate(lang, "Материнская плата")
	case "nics":
		return translate(lang, "Сетевые адаптеры")
	case "security":
		return translate(lang, "Безопасность")
	case "battery":
		return translate(lang, "Аккумулятор")
	default:
		return field
	}
}

// EvaluateMachineAttention computes whether a machine needs operator attention
// under the active policy and produces a concise localized summary.
func EvaluateMachineAttention(m MachineInfo, p MachineAttentionPolicy, lang string) MachineAttentionState {
	var st MachineAttentionState
	if !p.Enabled || m.LastReportID <= 0 {
		return st
	}
	diff := m.HardwareDiff
	if !m.HardwarePrev.IsEmpty() && !m.Hardware.IsEmpty() {
		diff = ComputeHardwareDiff(m.HardwarePrev, m.Hardware, lang)
	}
	hasHW := p.CheckHardware && len(diff) > 0
	hasProb := p.CheckProblems && m.LastReportProblemCount > 0
	hasErr := p.CheckSetupErr && m.LastReportSetupErrCount > 0
	var diskIssues []string
	if p.CheckDiskHealth && m.Hardware != nil {
		for _, d := range m.Hardware.Disks {
			if d.HealthStatus == "Warning" || d.HealthStatus == "Unhealthy" {
				lbl := d.Model
				if lbl == "" {
					lbl = translate(lang, "Диск")
				}
				diskIssues = append(diskIssues, lbl+" ("+d.HealthStatus+")")
			}
		}
	}
	hasDisk := len(diskIssues) > 0
	batPct := 0
	hasBat := false
	batThreshold := p.EffectiveBatteryWearThresholdPct()
	if p.CheckBattery && m.Hardware != nil && m.Hardware.Battery != nil && m.Hardware.Battery.HealthPct > 0 && m.Hardware.Battery.HealthPct < batThreshold {
		hasBat = true
		batPct = m.Hardware.Battery.HealthPct
	}
	hasSBOff := p.CheckSecureBoot && m.Hardware != nil && m.Hardware.Security != nil && m.Hardware.Security.SecureBoot == "disabled"
	hasSWErr := p.CheckSoftwareErrors && m.LastReportSoftwareFailedCount > 0

	if !hasHW && !hasProb && !hasErr && !hasDisk && !hasBat && !hasSBOff && !hasSWErr {
		return st
	}
	if m.AttentionAckReportID >= m.LastReportID {
		st.Acknowledged = true
		st.AckBy = m.AttentionAckBy
		st.AckAt = m.AttentionAckAt
		return st
	}
	st.Active = true
	st.HasHardwareChange = hasHW
	st.HasProblems = hasProb
	st.HasSetupErr = hasErr
	st.HasDiskHealth = hasDisk
	st.DiskHealthIssues = diskIssues
	st.HasBatteryWear = hasBat
	st.BatteryHealthPct = batPct
	st.HasSecureBootOff = hasSBOff
	st.HasSoftwareErrors = hasSWErr
	if hasHW {
		st.Diff = diff
	}
	if hasProb || hasErr || hasDisk || hasSWErr {
		st.Severity = "error"
	} else {
		st.Severity = "warn"
	}
	var reasons []string
	if hasHW {
		reasons = append(reasons, translate(lang, "железо"))
	}
	if hasDisk {
		reasons = append(reasons, translate(lang, "диск"))
	}
	if hasBat {
		reasons = append(reasons, fmt.Sprintf("%s %d%%", translate(lang, "батарея"), batPct))
	}
	if hasSBOff {
		reasons = append(reasons, "Secure Boot")
	}
	if hasProb {
		reasons = append(reasons, fmt.Sprintf("%d PnP", m.LastReportProblemCount))
	}
	if hasErr {
		reasons = append(reasons, "setuperr")
	}
	if hasSWErr {
		reasons = append(reasons, fmt.Sprintf("%s (%d)", translate(lang, "ПО"), m.LastReportSoftwareFailedCount))
	}
	st.Summary = translate(lang, "Внимание:") + " " + strings.Join(reasons, ", ")
	return st
}

func (s *Server) machineAttentionPolicy(ctx context.Context) MachineAttentionPolicy {
	if store, ok := s.Store.(MachineAttentionStore); ok {
		if p, err := store.MachineAttentionPolicy(ctx); err == nil {
			return p
		}
	}
	return DefaultMachineAttentionPolicy()
}

func (s *Server) machineAttentionAck(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	info := requestInfo(r)
	ret := fmt.Sprintf("/events/machines/%d", id)
	store, ok := s.Store.(MachineAttentionStore)
	if !ok {
		http.Redirect(w, r, ret, http.StatusSeeOther)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), id)
	if found && machine.LastReportID > 0 {
		if err := store.AckMachineAttention(r.Context(), id, machine.LastReportID, info.User.Username); err == nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, "machine.attention.ack", "ok", fmt.Sprintf("id=%d mac=%s report_id=%d", id, machine.MAC, machine.LastReportID))
			s.RefreshNavBadges(r.Context())
		}
	}
	if raw := strings.TrimSpace(r.FormValue("return_to")); strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		ret = raw
	}
	http.Redirect(w, r, ret, http.StatusSeeOther)
}

func (s *Server) machineAttentionPolicySave(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	store, ok := s.Store.(MachineAttentionStore)
	if !ok {
		http.Redirect(w, r, "/network#tab-after", http.StatusSeeOther)
		return
	}
	cur := s.machineAttentionPolicy(r.Context())
	batThreshold := cur.EffectiveBatteryWearThresholdPct()
	if raw := strings.TrimSpace(r.FormValue("attention_battery_threshold")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			batThreshold = NormalizeBatteryWearThreshold(v)
		}
	}
	p := MachineAttentionPolicy{
		Enabled:                 r.FormValue("attention_enabled") == "1",
		CheckHardware:           r.FormValue("attention_check_hardware") == "1",
		CheckProblems:           r.FormValue("attention_check_problems") == "1",
		CheckSetupErr:           r.FormValue("attention_check_setup_err") == "1",
		CheckDiskHealth:         r.FormValue("attention_check_disk_health") == "1",
		CheckBattery:            r.FormValue("attention_check_battery") == "1",
		BatteryWearThresholdPct: batThreshold,
		CheckSecureBoot:         r.FormValue("attention_check_secure_boot") == "1",
		CheckSoftwareErrors:     r.FormValue("attention_check_software_errors") == "1",
	}
	if err := store.SaveMachineAttentionPolicy(r.Context(), p); err != nil {
		http.Error(w, "Не удалось сохранить настройки контроля машин.", http.StatusInternalServerError)
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "machine.attention_policy.update", "ok",
		fmt.Sprintf("enabled=%t hardware=%t problems=%t setup_err=%t disk_health=%t battery=%t battery_threshold=%d secure_boot=%t software_errors=%t", p.Enabled, p.CheckHardware, p.CheckProblems, p.CheckSetupErr, p.CheckDiskHealth, p.CheckBattery, p.BatteryWearThresholdPct, p.CheckSecureBoot, p.CheckSoftwareErrors))
	s.RefreshNavBadges(r.Context())
	http.Redirect(w, r, "/network?message="+url.QueryEscape("Настройки контроля машин сохранены.")+"#tab-after", http.StatusSeeOther)
}
