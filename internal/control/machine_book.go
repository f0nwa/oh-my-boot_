package control

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"omb/internal/boot"
	"omb/internal/oui"
)

// MachineInfo is one machine in the book of machines: what the logs and the
// machine itself reported, and what people wrote about it.
type MachineInfo struct {
	NetworkDriver         string
	DHCPIgnored           bool
	MAC                   string
	FirstSeen, LastSeen   time.Time
	LastIP, Firmware      string
	Manufacturer, Product string // from SMBIOS, reported by the menu
	Version                   string // SMBIOS Type 1 version (e.g. Lenovo ThinkPad model name)
	BIOSVersion               string // SMBIOS Type 0 BIOS version (from /boot/hello or install report)
	Serial, UUID              string
	DetectedAt            *time.Time
	OSHostname            string
	OSHostnameOS          string
	OSHostnameAt          *time.Time
	Hardware                *boot.InstallReportHardware
	HardwareOS              string
	HardwareAt              *time.Time
	HardwarePrev            *boot.InstallReportHardware
	HardwarePrevAt          *time.Time
	HardwareDiff            []MachineHardwareDiffItem
	LastReportID            int64
	LastReportOS            string
	LastReportAt            *time.Time
	LastReportProblemCount  int
	LastReportProblemPreview string
	LastReportSetupErrCount         int
	LastReportSetupErrPreview       string
	LastReportSoftwareFailedCount   int
	LastReportSoftwareFailedPreview string
	AttentionAckReportID    int64
	AttentionAckAt          *time.Time
	AttentionAckBy          string
	Name, Note              string
	ManufacturerOverride  string
	ProductOverride       string
	// Manual marks a machine a person added by MAC before it ever booted.
	Manual bool
	// Rule is the longest MAC prefix rule that fits; not stored with the
	// machine.
	Rule *MacRule
}

// RuleTitle is the title of the machine's prefix rule, if any.
func (m MachineInfo) RuleTitle() string {
	if m.Rule == nil {
		return ""
	}
	return m.Rule.Title
}

// MachineSeen is what one look at the logs says about a machine.
type MachineSeen struct {
	MAC, IP, Firmware     string
	At                    time.Time
	Manufacturer, Product string
	Version               string
	BIOSVersion           string
	Serial, UUID          string
	DetectedAt            time.Time // zero without a hello report
	OSHostname            string
	OSHostnameOS          string
	OSHostnameAt          time.Time // zero without an install_complete report
	Hardware              *boot.InstallReportHardware
	HardwareOS            string
	HardwareAt            time.Time // zero without a hardware report
}

// MachineEdit is what a person may change about a machine.
type MachineEdit struct {
	Name, Note, Manufacturer, Product string
}

// MachineBook stores the book of machines. It is optional: a store without it
// shows machines only from the logs.
type MachineBook interface {
	Machines(context.Context) ([]MachineInfo, error)
	SeeMachines(context.Context, []MachineSeen) error
	// AddMachine adds a machine by hand; false when the MAC is already there.
	AddMachine(context.Context, string, MachineEdit) (bool, error)
	// ApplyMachineImport writes a loaded file in one transaction.
	ApplyMachineImport(context.Context, []machineImportChange) error
	EditMachine(context.Context, string, MachineEdit) error
	DeleteMachine(context.Context, string) error
	SetMachineNetworkDriver(context.Context, string, string) error
}

// MachineDHCPIgnoreBook toggles per-MAC DHCP ignore rules (<mac>,ignore).
type MachineDHCPIgnoreBook interface {
	SetMachineDHCPIgnored(context.Context, string, bool) error
}

// Maker is the machine's maker: what a person wrote, else SMBIOS.
func (m MachineInfo) Maker() string {
	if m.ManufacturerOverride != "" {
		return m.ManufacturerOverride
	}
	return m.Manufacturer
}

// Model is the machine's model: what a person wrote, else SMBIOS.
func (m MachineInfo) Model() string {
	if m.ProductOverride != "" {
		return m.ProductOverride
	}
	return m.Product
}

// NICVendor names the maker of the network card: from the machine's prefix
// rule when it names one, else from the IEEE registry.
func (m MachineInfo) NICVendor() string {
	if m.Rule != nil && m.Rule.Manufacturer != "" {
		return m.Rule.Manufacturer
	}
	return nicVendor(m.MAC)
}

func nicVendor(mac string) string {
	switch vendor := oui.Lookup(mac); vendor {
	case oui.Local:
		return "локальный адрес"
	default:
		return vendor
	}
}

// machineLabel is the short description shown under a MAC: maker and model
// when known (a person's or from BIOS), else the prefix rule's title, else the
// network card's maker.
func machineLabel(info *MachineInfo, mac string) string {
	if info != nil {
		maker, model := info.Maker(), info.Model()
		switch {
		case maker != "" && model != "" && !strings.HasPrefix(strings.ToLower(model), strings.ToLower(maker)):
			return maker + " " + model
		case model != "":
			return model
		case maker != "":
			return maker
		}
	}
	if info != nil && info.Rule != nil {
		return info.Rule.Title
	}
	if info != nil {
		return info.NICVendor()
	}
	if vendor := nicVendor(mac); vendor != "" {
		return vendor
	}
	return ""
}

func cleanMachineSMBIOS(v string) string {
	v = strings.TrimSpace(v)
	// Placeholders firmware fills in when nobody set the field.
	switch strings.ToLower(v) {
	case "", "to be filled by o.e.m.", "default string", "system serial number", "system product name", "system manufacturer", "system version", "not specified", "none", "0", "00000000-0000-0000-0000-000000000000":
		return ""
	}
	return v
}

// helloDetails reads a /boot/hello request logged by Boot.
func helloDetails(e boot.Event) (manufacturer, product, version, bios, serial, uuid string, ok bool) {
	if e.Kind != "hello" {
		return "", "", "", "", "", "", false
	}
	_, raw, _ := strings.Cut(e.Path, "?")
	q, err := url.ParseQuery(raw)
	if err != nil {
		return "", "", "", "", "", "", false
	}
	return cleanMachineSMBIOS(q.Get("manufacturer")), cleanMachineSMBIOS(q.Get("product")), cleanMachineSMBIOS(q.Get("version")), cleanMachineSMBIOS(q.Get("bios")), cleanMachineSMBIOS(q.Get("serial")), cleanMachineSMBIOS(q.Get("uuid")), true
}

// installCompleteDetails reads hostname, OS kind and optional serial number
// from a persisted install_complete event logged by Boot.
func installCompleteDetails(e boot.Event) (hostname, osKind, serial string, ok bool) {
	if e.Kind != "install_complete" {
		return "", "", "", false
	}
	_, raw, _ := strings.Cut(e.Path, "?")
	q, err := url.ParseQuery(raw)
	if err != nil {
		return "", "", "", false
	}
	hostname = strings.TrimSpace(q.Get("host"))
	osKind = strings.ToLower(strings.TrimSpace(q.Get("os")))
	serial = cleanMachineSMBIOS(q.Get("serial"))
	if hostname == "" && serial == "" {
		return "", "", "", false
	}
	return hostname, osKind, serial, true
}

// machinesSeen sums up the logs per MAC for the book: the latest IP and
// firmware from the machine rows, the latest hello report and the latest
// install_complete hostname/serial report.
func machinesSeen(rows []machineRow, httpEvents []boot.Event) []MachineSeen {
	byMAC := map[string]*MachineSeen{}
	for _, row := range rows {
		if !macAddress.MatchString(row.MAC) {
			continue
		}
		byMAC[row.MAC] = &MachineSeen{MAC: row.MAC, IP: row.IP, Firmware: row.Firmware, At: row.LastSeen}
	}
	reportSerialByMAC := map[string]struct {
		serial string
		at     time.Time
	}{}
	for _, e := range httpEvents {
		seen, ok := byMAC[e.MAC]
		if !ok {
			continue
		}
		if manufacturer, product, version, bios, serial, uuid, ok := helloDetails(e); ok {
			if e.At.After(seen.DetectedAt) {
				seen.Manufacturer, seen.Product, seen.Version, seen.BIOSVersion, seen.Serial, seen.UUID, seen.DetectedAt = manufacturer, product, version, bios, serial, uuid, e.At
			}
			continue
		}
		if host, osKind, serial, ok := installCompleteDetails(e); ok {
			if host != "" && e.At.After(seen.OSHostnameAt) {
				seen.OSHostname, seen.OSHostnameOS, seen.OSHostnameAt = host, osKind, e.At
			}
			if serial != "" {
				prev := reportSerialByMAC[e.MAC]
				if e.At.After(prev.at) {
					reportSerialByMAC[e.MAC] = struct {
						serial string
						at     time.Time
					}{serial: serial, at: e.At}
				}
			}
		}
	}
	for mac, rep := range reportSerialByMAC {
		if seen := byMAC[mac]; seen != nil && seen.Serial == "" && rep.serial != "" {
			seen.Serial = rep.serial
		}
	}
	out := make([]MachineSeen, 0, len(byMAC))
	for _, seen := range byMAC {
		out = append(out, *seen)
	}
	return out
}

// machineBookCache keeps the book in memory between page loads and writes
// only what changed: a new machine, a new hello/install_complete report, or a
// last-seen time that moved by more than a minute.
type machineBookCache struct {
	mu      sync.Mutex
	written map[string]MachineSeen
}

func (c *machineBookCache) changed(seen []MachineSeen) []MachineSeen {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.written == nil {
		c.written = map[string]MachineSeen{}
	}
	var out []MachineSeen
	for _, s := range seen {
		old, ok := c.written[s.MAC]
		if ok && s.At.Sub(old.At) < time.Minute && s.IP == old.IP && s.Firmware == old.Firmware && !s.DetectedAt.After(old.DetectedAt) && !s.OSHostnameAt.After(old.OSHostnameAt) && s.OSHostname == old.OSHostname && s.Serial == old.Serial && !s.HardwareAt.After(old.HardwareAt) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (c *machineBookCache) remember(seen []MachineSeen) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range seen {
		c.written[s.MAC] = s
	}
}

func (c *machineBookCache) forget(mac string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.written, mac)
}

func mergeSeenHardware(seen []MachineSeen, snaps []boot.InstallReportHardwareSnapshot) []MachineSeen {
	if len(snaps) == 0 {
		return seen
	}
	idxByMAC := make(map[string]int, len(seen))
	for i, s := range seen {
		idxByMAC[s.MAC] = i
	}
	for _, snap := range snaps {
		if snap.Hardware.IsEmpty() || !macAddress.MatchString(snap.MAC) {
			continue
		}
		hw := snap.Hardware
		if idx, ok := idxByMAC[snap.MAC]; ok {
			if snap.CreatedAt.After(seen[idx].HardwareAt) {
				seen[idx].Hardware = &hw
				seen[idx].HardwareOS = snap.OSKind
				seen[idx].HardwareAt = snap.CreatedAt
			}
			continue
		}
		seen = append(seen, MachineSeen{
			MAC:        snap.MAC,
			At:         snap.CreatedAt,
			Hardware:   &hw,
			HardwareOS: snap.OSKind,
			HardwareAt: snap.CreatedAt,
		})
		idxByMAC[snap.MAC] = len(seen) - 1
	}
	return seen
}

// machineBook records what the logs show and returns the book by MAC; nil
// when the store keeps no book.
func (s *Server) machineBook(ctx context.Context, rows []machineRow, httpEvents []boot.Event) map[string]MachineInfo {
	book, ok := s.Store.(MachineBook)
	if !ok {
		return nil
	}
	seen := machinesSeen(rows, httpEvents)
	if s.Boot != nil {
		if summaries, err := s.Boot.LatestReportSummaries(ctx); err == nil && len(summaries) > 0 {
			if attnStore, ok := s.Store.(MachineAttentionStore); ok {
				_ = attnStore.SyncMachineReports(ctx, summaries)
			}
			var hwSnaps []boot.InstallReportHardwareSnapshot
			for _, sum := range summaries {
				if !sum.Hardware.IsEmpty() {
					hwSnaps = append(hwSnaps, boot.InstallReportHardwareSnapshot{
						MAC:       sum.MAC,
						OSKind:    sum.OSKind,
						CreatedAt: sum.CreatedAt,
						Hardware:  *sum.Hardware,
					})
				}
			}
			seen = mergeSeenHardware(seen, hwSnaps)
		} else if hwSnaps, err := s.Boot.LatestHardware(ctx); err == nil && len(hwSnaps) > 0 {
			seen = mergeSeenHardware(seen, hwSnaps)
		}
	}
	if changed := s.bookCache.changed(seen); len(changed) > 0 {
		if err := book.SeeMachines(ctx, changed); err == nil {
			s.bookCache.remember(changed)
		}
	}
	machines, err := book.Machines(ctx)
	if err != nil {
		return nil
	}
	attachRules(machines, s.macRules(ctx))
	out := make(map[string]MachineInfo, len(machines))
	for _, m := range machines {
		out[m.MAC] = m
	}
	return out
}
