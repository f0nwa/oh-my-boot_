package control

import (
	"context"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"omb/internal/boot"
	"omb/internal/oui"
)

// MachineMAC records one MAC address seen for a machine.
type MachineMAC struct {
	MAC       string
	FirstSeen time.Time
	LastSeen  time.Time
}

// MachinePeer is a compact reference to another machine sharing the same MAC.
type MachinePeer struct {
	ID    int64
	Label string
}

// MachineInfo is one machine in the book of machines: what the logs and the
// machine itself reported, and what people wrote about it.
type MachineInfo struct {
	ID                    int64
	MachineKey            string
	NetworkDriver         string
	DHCPIgnored           bool
	MAC                   string
	MACs                  []MachineMAC
	SharedMACCount        int
	SharedMACPeers        []MachinePeer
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
	HistoryClearedAt        *time.Time
	Name, Note              string
	ManufacturerOverride  string
	ProductOverride       string
	// Manual marks a machine a person added by MAC before it ever booted.
	Manual bool
	// Rule is the longest MAC prefix rule that fits; not stored with the
	// machine.
	Rule *MacRule
	// SharedAdapterRule is set when Rule marks the machine's primary MAC as a
	// portable shared adapter (USB-Ethernet / dock).
	SharedAdapterRule *MacRule
}

// EffectiveKey returns the machine's canonical key (uuid:/serial:/mac:).
func (m MachineInfo) EffectiveKey() string {
	if m.MachineKey != "" {
		return m.MachineKey
	}
	return boot.ComputeMachineKey(m.UUID, m.Serial, m.MAC)
}

// DisplayLabel returns a short human-friendly label for peer lists and logs.
func (m MachineInfo) DisplayLabel() string {
	switch {
	case m.Name != "":
		return m.Name
	case m.OSHostname != "":
		return m.OSHostname
	case m.Serial != "":
		return m.Serial
	default:
		return m.MAC
	}
}

// OtherMACCount returns how many additional MACs beyond the primary one have
// been seen for this machine.
func (m MachineInfo) OtherMACCount() int {
	if len(m.MACs) > 1 {
		return len(m.MACs) - 1
	}
	return 0
}

// OtherMACsTitle formats the extra MAC addresses for a tooltip.
func (m MachineInfo) OtherMACsTitle() string {
	var others []string
	for _, entry := range m.MACs {
		if entry.MAC != "" && entry.MAC != m.MAC {
			others = append(others, entry.MAC)
		}
	}
	return strings.Join(others, ", ")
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
	MachineKey            string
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

func (s MachineSeen) effectiveKey() string {
	if s.MachineKey != "" {
		return s.MachineKey
	}
	return boot.ComputeMachineKey(s.UUID, s.Serial, s.MAC)
}

// MachineEdit is what a person may change about a machine.
type MachineEdit struct {
	Name, Note, Manufacturer, Product string
}

// MachineHistoryStore optionally records per-machine history clear boundaries
// and clears stale hardware diff fields or hardware change history when requested.
type MachineHistoryStore interface {
	ClearMachineHistory(ctx context.Context, id int64, clearBoots, clearReports, clearHardware bool) (time.Time, error)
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
	EditMachine(context.Context, int64, MachineEdit) error
	DeleteMachine(context.Context, int64) error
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
	return boot.CleanSMBIOSValue(v)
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

// machinesSeen sums up the logs per hardware machine_key (UUID -> serial -> MAC)
// for the book, keeping different physical machines sharing one MAC separate.
func machinesSeen(rows []machineRow, httpEvents []boot.Event) []MachineSeen {
	byKey := map[string]*MachineSeen{}
	hwKeysByMAC := map[string]map[string]struct{}{}
	ensure := func(key, mac string, at time.Time) *MachineSeen {
		if s, ok := byKey[key]; ok {
			if at.After(s.At) {
				s.At = at
				if mac != "" {
					s.MAC = mac
				}
			}
			return s
		}
		s := &MachineSeen{MachineKey: key, MAC: mac, At: at}
		byKey[key] = s
		return s
	}
	reportSerialByKey := map[string]struct {
		serial string
		at     time.Time
	}{}
	for _, e := range httpEvents {
		mac := e.MAC
		if mac != "" && !macAddress.MatchString(mac) {
			mac = ""
		}
		if manufacturer, product, version, bios, serial, uuid, ok := helloDetails(e); ok {
			mk := e.MachineKey
			if mk == "" {
				mk = boot.ComputeMachineKey(uuid, serial, mac)
			}
			if mk == "" {
				continue
			}
			seen := ensure(mk, mac, e.At)
			if ip := machineRemoteIP(e.RemoteAddr); ip != "" && (seen.IP == "" || !e.At.Before(seen.At)) {
				seen.IP = ip
			}
			if e.At.After(seen.DetectedAt) {
				seen.Manufacturer, seen.Product, seen.Version, seen.BIOSVersion, seen.Serial, seen.UUID, seen.DetectedAt = manufacturer, product, version, bios, serial, uuid, e.At
				if mac != "" {
					seen.MAC = mac
				}
			}
			if mac != "" && boot.IsHardwareMachineKey(mk) {
				if hwKeysByMAC[mac] == nil {
					hwKeysByMAC[mac] = map[string]struct{}{}
				}
				hwKeysByMAC[mac][mk] = struct{}{}
			}
			continue
		}
		if host, osKind, serial, ok := installCompleteDetails(e); ok {
			mk := e.MachineKey
			if mk == "" {
				mk = boot.ComputeMachineKey("", serial, mac)
			}
			if mk == "" {
				continue
			}
			seen := ensure(mk, mac, e.At)
			if host != "" && e.At.After(seen.OSHostnameAt) {
				seen.OSHostname, seen.OSHostnameOS, seen.OSHostnameAt = host, osKind, e.At
			}
			if serial != "" {
				prev := reportSerialByKey[mk]
				if e.At.After(prev.at) {
					reportSerialByKey[mk] = struct {
						serial string
						at     time.Time
					}{serial: serial, at: e.At}
				}
			}
			if mac != "" && boot.IsHardwareMachineKey(mk) {
				if hwKeysByMAC[mac] == nil {
					hwKeysByMAC[mac] = map[string]struct{}{}
				}
				hwKeysByMAC[mac][mk] = struct{}{}
			}
		}
	}
	for mk, rep := range reportSerialByKey {
		if seen := byKey[mk]; seen != nil && seen.Serial == "" && rep.serial != "" {
			seen.Serial = rep.serial
		}
	}
	// If a MAC saw exactly one hardware key in this batch, merge any provisional
	// mac:<mac> entry (e.g. an earlier hello with empty serial/uuid) into it.
	for mac, hwSet := range hwKeysByMAC {
		if len(hwSet) != 1 {
			continue
		}
		prov, hasProv := byKey["mac:"+mac]
		if !hasProv {
			continue
		}
		var onlyKey string
		for k := range hwSet {
			onlyKey = k
		}
		hw := byKey[onlyKey]
		if prov.At.After(hw.At) {
			hw.At = prov.At
		}
		if hw.IP == "" && prov.IP != "" {
			hw.IP = prov.IP
		}
		if hw.Firmware == "" && prov.Firmware != "" {
			hw.Firmware = prov.Firmware
		}
		if prov.DetectedAt.After(hw.DetectedAt) {
			hw.Manufacturer, hw.Product, hw.Version, hw.BIOSVersion, hw.DetectedAt = prov.Manufacturer, prov.Product, prov.Version, prov.BIOSVersion, prov.DetectedAt
		} else if hw.DetectedAt.IsZero() && !prov.DetectedAt.IsZero() {
			hw.Manufacturer, hw.Product, hw.Version, hw.BIOSVersion, hw.DetectedAt = prov.Manufacturer, prov.Product, prov.Version, prov.BIOSVersion, prov.DetectedAt
		}
		if prov.OSHostname != "" && prov.OSHostnameAt.After(hw.OSHostnameAt) {
			hw.OSHostname, hw.OSHostnameOS, hw.OSHostnameAt = prov.OSHostname, prov.OSHostnameOS, prov.OSHostnameAt
		}
		delete(byKey, "mac:"+mac)
	}
	for _, row := range rows {
		if !macAddress.MatchString(row.MAC) {
			continue
		}
		hwSet := hwKeysByMAC[row.MAC]
		switch len(hwSet) {
		case 0:
			mk := "mac:" + row.MAC
			seen := ensure(mk, row.MAC, row.LastSeen)
			if row.IP != "" {
				seen.IP = row.IP
			}
			if row.Firmware != "" {
				seen.Firmware = row.Firmware
			}
		case 1:
			for onlyKey := range hwSet {
				seen := byKey[onlyKey]
				if row.LastSeen.After(seen.At) {
					seen.At = row.LastSeen
				}
				if row.IP != "" {
					seen.IP = row.IP
				}
				if row.Firmware != "" {
					seen.Firmware = row.Firmware
				}
			}
		default:
			// Multiple hardware machines shared this MAC in the current log window:
			// do not smear DHCP-level IP/firmware across them.
		}
	}
	out := make([]MachineSeen, 0, len(byKey))
	for _, seen := range byKey {
		out = append(out, *seen)
	}
	return out
}

func machineRemoteIP(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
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
		key := s.effectiveKey()
		old, ok := c.written[key]
		if ok && s.At.Sub(old.At) < time.Minute && s.MAC == old.MAC && s.IP == old.IP && s.Firmware == old.Firmware && !s.DetectedAt.After(old.DetectedAt) && !s.OSHostnameAt.After(old.OSHostnameAt) && s.OSHostname == old.OSHostname && s.Serial == old.Serial && !s.HardwareAt.After(old.HardwareAt) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func (c *machineBookCache) remember(seen []MachineSeen) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.written == nil {
		c.written = map[string]MachineSeen{}
	}
	for _, s := range seen {
		c.written[s.effectiveKey()] = s
	}
}

func (c *machineBookCache) forget(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.written, key)
	if macAddress.MatchString(key) {
		delete(c.written, "mac:"+key)
	}
}

func mergeSeenHardware(seen []MachineSeen, snaps []boot.InstallReportHardwareSnapshot) []MachineSeen {
	if len(snaps) == 0 {
		return seen
	}
	idxByKey := make(map[string]int, len(seen))
	for i, s := range seen {
		idxByKey[s.effectiveKey()] = i
	}
	for _, snap := range snaps {
		if snap.Hardware.IsEmpty() || !macAddress.MatchString(snap.MAC) {
			continue
		}
		mk := snap.MachineKey
		if mk == "" {
			mk = "mac:" + snap.MAC
		}
		hw := snap.Hardware
		if idx, ok := idxByKey[mk]; ok {
			if snap.CreatedAt.After(seen[idx].HardwareAt) {
				seen[idx].Hardware = &hw
				seen[idx].HardwareOS = snap.OSKind
				seen[idx].HardwareAt = snap.CreatedAt
			}
			continue
		}
		seen = append(seen, MachineSeen{
			MachineKey: mk,
			MAC:        snap.MAC,
			At:         snap.CreatedAt,
			Hardware:   &hw,
			HardwareOS: snap.OSKind,
			HardwareAt: snap.CreatedAt,
		})
		idxByKey[mk] = len(seen) - 1
	}
	return seen
}

// annotateSharedMACs populates SharedMACCount and SharedMACPeers on each machine
// based on all MACs recorded in machine_macs (or primary MAC).
func annotateSharedMACs(machines []MachineInfo) {
	byMAC := make(map[string][]int, len(machines))
	for i := range machines {
		seenMAC := map[string]struct{}{}
		if machines[i].MAC != "" {
			seenMAC[machines[i].MAC] = struct{}{}
			byMAC[machines[i].MAC] = append(byMAC[machines[i].MAC], i)
		}
		for _, mm := range machines[i].MACs {
			if mm.MAC == "" {
				continue
			}
			if _, dup := seenMAC[mm.MAC]; dup {
				continue
			}
			seenMAC[mm.MAC] = struct{}{}
			byMAC[mm.MAC] = append(byMAC[mm.MAC], i)
		}
	}
	for i := range machines {
		idxs := byMAC[machines[i].MAC]
		machines[i].SharedMACCount = len(idxs)
		if len(idxs) > 1 {
			peers := make([]MachinePeer, 0, len(idxs)-1)
			for _, j := range idxs {
				if j == i {
					continue
				}
				peers = append(peers, MachinePeer{
					ID:    machines[j].ID,
					Label: machines[j].DisplayLabel(),
				})
			}
			machines[i].SharedMACPeers = peers
		}
	}
}

// machineBookList records what the logs show and returns all machines in the
// book with rules and shared-MAC metadata attached.
func (s *Server) machineBookList(ctx context.Context, rows []machineRow, httpEvents []boot.Event) ([]MachineInfo, bool) {
	book, ok := s.Store.(MachineBook)
	if !ok {
		return nil, false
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
						MachineKey: sum.MachineKey,
						MAC:        sum.MAC,
						OSKind:     sum.OSKind,
						CreatedAt:  sum.CreatedAt,
						Hardware:   *sum.Hardware,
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
		return nil, false
	}
	attachRules(machines, s.macRules(ctx))
	annotateSharedMACs(machines)
	return machines, true
}

// machineBook records what the logs show and returns the book indexed by MAC
// (when unique); nil when the store keeps no book.
func (s *Server) machineBook(ctx context.Context, rows []machineRow, httpEvents []boot.Event) map[string]MachineInfo {
	machines, ok := s.machineBookList(ctx, rows, httpEvents)
	if !ok {
		return nil
	}
	out := make(map[string]MachineInfo, len(machines))
	for _, m := range machines {
		if _, exists := out[m.MAC]; !exists {
			out[m.MAC] = m
		}
	}
	return out
}

// findMachineByID loads machines from the book and returns the machine matching id.
func (s *Server) findMachineByID(ctx context.Context, id int64) (MachineInfo, []MachineInfo, bool) {
	book, ok := s.Store.(MachineBook)
	if !ok || id <= 0 {
		return MachineInfo{}, nil, false
	}
	machines, err := book.Machines(ctx)
	if err != nil {
		return MachineInfo{}, nil, false
	}
	attachRules(machines, s.macRules(ctx))
	annotateSharedMACs(machines)
	for _, m := range machines {
		if m.ID == id {
			return m, machines, true
		}
	}
	return MachineInfo{}, machines, false
}

// findMachinesByMAC returns all machines that own or previously used mac.
func (s *Server) findMachinesByMAC(ctx context.Context, mac string) ([]MachineInfo, bool) {
	book, ok := s.Store.(MachineBook)
	if !ok || !macAddress.MatchString(mac) {
		return nil, false
	}
	machines, err := book.Machines(ctx)
	if err != nil {
		return nil, false
	}
	attachRules(machines, s.macRules(ctx))
	annotateSharedMACs(machines)
	var out []MachineInfo
	for _, m := range machines {
		if m.MAC == mac {
			out = append(out, m)
			continue
		}
		for _, mm := range m.MACs {
			if mm.MAC == mac {
				out = append(out, m)
				break
			}
		}
	}
	return out, true
}
