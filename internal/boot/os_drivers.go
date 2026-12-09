package boot

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	OSDriversModeOff    = "off"
	OSDriversModeAuto   = "auto"
	OSDriversModeManual = "manual"

	maxCachedHelloIdentities = 4096
	helloIdentityTTL         = 2 * time.Hour
)

// OSDriverPackPolicy describes one OS driver pack synced from omb-control.
type OSDriverPackPolicy struct {
	ID            int64    `json:"id"`
	Slug          string   `json:"slug"`
	IsCommon      bool     `json:"is_common"`
	ModelPatterns []string `json:"model_patterns,omitempty"`
}

// OSDriversInstallationPolicy describes per-installation OS driver selection.
type OSDriversInstallationPolicy struct {
	ID      int64   `json:"id"`
	Mode    string  `json:"mode"`
	PackIDs []int64 `json:"pack_ids,omitempty"`
}

// OSDriversPolicy is the full OS driver matching policy synced from omb-control.
type OSDriversPolicy struct {
	Packs         []OSDriverPackPolicy                  `json:"packs,omitempty"`
	Installations map[int64]OSDriversInstallationPolicy `json:"installations,omitempty"`
}

// HelloIdentity caches the most recent SMBIOS manufacturer/product/version/serial/uuid reported via /boot/hello.
type HelloIdentity struct {
	Manufacturer string
	Product      string
	Version      string
	Serial       string
	UUID         string
	MachineKey   string
	SeenAt       time.Time
}

// OSDriversManager persists OSDriversPolicy and caches recent /boot/hello identities.
type OSDriversManager struct {
	mu         sync.RWMutex
	path       string
	policy     OSDriversPolicy
	helloByMAC map[string]HelloIdentity
	helloByIP  map[string]HelloIdentity
}

// NewOSDriversManager loads OSDriversPolicy from path if present.
func NewOSDriversManager(path string) *OSDriversManager {
	m := &OSDriversManager{
		path:       path,
		helloByMAC: make(map[string]HelloIdentity),
		helloByIP:  make(map[string]HelloIdentity),
	}
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			var p OSDriversPolicy
			if json.Unmarshal(raw, &p) == nil {
				if validated, err := validateOSDriversPolicy(p); err == nil {
					m.policy = validated
				}
			}
		}
	}
	return m
}

// Current returns a copy of the active OS drivers policy.
func (m *OSDriversManager) Current() OSDriversPolicy {
	if m == nil {
		return OSDriversPolicy{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneOSDriversPolicy(m.policy)
}

// Update validates, persists, and activates a new OSDriversPolicy.
func (m *OSDriversManager) Update(p OSDriversPolicy) error {
	if m == nil {
		return fmt.Errorf("OS drivers manager unavailable")
	}
	validated, err := validateOSDriversPolicy(p)
	if err != nil {
		return err
	}
	if m.path != "" {
		data, err := json.MarshalIndent(validated, "", "  ")
		if err != nil {
			return err
		}
		data = append(data, '\n')
		if err := os.MkdirAll(filepath.Dir(m.path), 0o750); err != nil {
			return err
		}
		tmp := m.path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o640); err != nil {
			return err
		}
		if err := os.Rename(tmp, m.path); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	m.mu.Lock()
	m.policy = validated
	m.mu.Unlock()
	return nil
}

// RecordHello caches a client's SMBIOS manufacturer/product/version/serial/uuid from /boot/hello.
func (m *OSDriversManager) RecordHello(mac, remoteAddr, manufacturer, product, version, serial, uuid string) {
	if m == nil {
		return
	}
	manufacturer = CleanSMBIOSValue(manufacturer)
	product = CleanSMBIOSValue(product)
	version = CleanSMBIOSValue(version)
	serial = CleanSMBIOSValue(serial)
	normUUID := NormalizeSMBIOSUUID(uuid)
	machineKey := ComputeMachineKey(normUUID, serial, mac)
	if manufacturer == "" && product == "" && version == "" && serial == "" && normUUID == "" && machineKey == "" {
		return
	}
	id := HelloIdentity{
		Manufacturer: manufacturer,
		Product:      product,
		Version:      version,
		Serial:       serial,
		UUID:         normUUID,
		MachineKey:   machineKey,
		SeenAt:       time.Now().UTC(),
	}
	ip := clientIPKey(remoteAddr)
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.helloByMAC) >= maxCachedHelloIdentities {
		m.helloByMAC = make(map[string]HelloIdentity)
	}
	if len(m.helloByIP) >= maxCachedHelloIdentities {
		m.helloByIP = make(map[string]HelloIdentity)
	}
	if normMAC, ok := NormalizeMAC(mac); ok {
		m.helloByMAC[normMAC] = id
	}
	if ip != "" {
		m.helloByIP[ip] = id
	}
}

// ResolveIdentity returns the freshest cached /boot/hello identity for a client,
// preferring IP match over MAC match so two machines sharing a USB-Ethernet MAC
// resolve independently when on distinct IPs.
func (m *OSDriversManager) ResolveIdentity(mac, remoteAddr string) (HelloIdentity, bool) {
	if m == nil {
		return HelloIdentity{}, false
	}
	cutoff := time.Now().UTC().Add(-helloIdentityTTL)
	ip := clientIPKey(remoteAddr)
	normMAC, hasMAC := NormalizeMAC(mac)
	m.mu.RLock()
	defer m.mu.RUnlock()
	if ip != "" {
		if id, ok := m.helloByIP[ip]; ok && !id.SeenAt.Before(cutoff) {
			return id, true
		}
	}
	if hasMAC {
		if id, ok := m.helloByMAC[normMAC]; ok && !id.SeenAt.Before(cutoff) {
			return id, true
		}
	}
	return HelloIdentity{}, false
}

// LookupHello returns the cached SMBIOS identity for mac or remoteAddr.
func (m *OSDriversManager) LookupHello(mac, remoteAddr string) (HelloIdentity, bool) {
	if m == nil {
		return HelloIdentity{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if normMAC, ok := NormalizeMAC(mac); ok {
		if id, found := m.helloByMAC[normMAC]; found {
			return id, true
		}
	}
	if ip := clientIPKey(remoteAddr); ip != "" {
		if id, found := m.helloByIP[ip]; found {
			return id, true
		}
	}
	return HelloIdentity{}, false
}

// ResolveForClient resolves matched OS driver pack slugs for a booting client.
func (m *OSDriversManager) ResolveForClient(instID int64, mac, remoteAddr string) []string {
	if m == nil || instID <= 0 {
		return nil
	}
	id, _ := m.LookupHello(mac, remoteAddr)
	policy := m.Current()
	return MatchOSDriverPacks(policy, instID, id.Manufacturer, id.Product, id.Version)
}

func validateOSDriversPolicy(p OSDriversPolicy) (OSDriversPolicy, error) {
	out := OSDriversPolicy{
		Packs: make([]OSDriverPackPolicy, 0, len(p.Packs)),
	}
	seenID := make(map[int64]struct{}, len(p.Packs))
	seenSlug := make(map[string]struct{}, len(p.Packs))
	for _, pack := range p.Packs {
		if pack.ID <= 0 {
			return OSDriversPolicy{}, fmt.Errorf("invalid OS driver pack id %d", pack.ID)
		}
		if !validOSDriverSlug(pack.Slug) {
			return OSDriversPolicy{}, fmt.Errorf("invalid OS driver pack slug %q", pack.Slug)
		}
		if _, dup := seenID[pack.ID]; dup {
			return OSDriversPolicy{}, fmt.Errorf("duplicate OS driver pack id %d", pack.ID)
		}
		seenID[pack.ID] = struct{}{}
		lowerSlug := strings.ToLower(pack.Slug)
		if _, dup := seenSlug[lowerSlug]; dup {
			return OSDriversPolicy{}, fmt.Errorf("duplicate OS driver pack slug %q", pack.Slug)
		}
		seenSlug[lowerSlug] = struct{}{}
		patterns := make([]string, 0, len(pack.ModelPatterns))
		for _, pat := range pack.ModelPatterns {
			pat = strings.TrimSpace(pat)
			if pat != "" {
				patterns = append(patterns, pat)
			}
		}
		out.Packs = append(out.Packs, OSDriverPackPolicy{
			ID:            pack.ID,
			Slug:          pack.Slug,
			IsCommon:      pack.IsCommon,
			ModelPatterns: patterns,
		})
	}
	if len(p.Installations) > 0 {
		out.Installations = make(map[int64]OSDriversInstallationPolicy, len(p.Installations))
		for id, inst := range p.Installations {
			if id <= 0 {
				return OSDriversPolicy{}, fmt.Errorf("invalid installation id %d", id)
			}
			mode := strings.TrimSpace(inst.Mode)
			if mode == "" {
				mode = OSDriversModeOff
			}
			switch mode {
			case OSDriversModeOff, OSDriversModeAuto, OSDriversModeManual:
			default:
				return OSDriversPolicy{}, fmt.Errorf("invalid os_drivers_mode %q", mode)
			}
			packIDs := make([]int64, 0, len(inst.PackIDs))
			for _, pid := range inst.PackIDs {
				if pid > 0 {
					packIDs = append(packIDs, pid)
				}
			}
			out.Installations[id] = OSDriversInstallationPolicy{
				ID:      id,
				Mode:    mode,
				PackIDs: packIDs,
			}
		}
	}
	return out, nil
}

func cloneOSDriversPolicy(p OSDriversPolicy) OSDriversPolicy {
	cp := OSDriversPolicy{}
	if len(p.Packs) > 0 {
		cp.Packs = make([]OSDriverPackPolicy, len(p.Packs))
		for i, pack := range p.Packs {
			cp.Packs[i] = OSDriverPackPolicy{
				ID:            pack.ID,
				Slug:          pack.Slug,
				IsCommon:      pack.IsCommon,
				ModelPatterns: append([]string(nil), pack.ModelPatterns...),
			}
		}
	}
	if len(p.Installations) > 0 {
		cp.Installations = make(map[int64]OSDriversInstallationPolicy, len(p.Installations))
		for id, inst := range p.Installations {
			cp.Installations[id] = OSDriversInstallationPolicy{
				ID:      inst.ID,
				Mode:    inst.Mode,
				PackIDs: append([]int64(nil), inst.PackIDs...),
			}
		}
	}
	return cp
}

func validOSDriverSlug(slug string) bool {
	if len(slug) == 0 || len(slug) > 120 || slug == "." || slug == ".." || strings.HasPrefix(slug, ".") {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// MatchOSDriverPacks returns the ordered list of pack slugs that apply to instID and hardware model.
func MatchOSDriverPacks(policy OSDriversPolicy, instID int64, manufacturer, product string, version ...string) []string {
	inst, ok := policy.Installations[instID]
	if !ok || inst.Mode == "" || inst.Mode == OSDriversModeOff {
		return nil
	}

	byID := make(map[int64]OSDriverPackPolicy, len(policy.Packs))
	for _, pack := range policy.Packs {
		byID[pack.ID] = pack
	}

	seen := make(map[string]struct{})
	var result []string
	addSlug := func(slug string) {
		if !validOSDriverSlug(slug) {
			return
		}
		key := strings.ToLower(slug)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		result = append(result, slug)
	}

	if inst.Mode == OSDriversModeManual {
		// Emit _common packs first if selected, then remaining selected packs.
		for _, pid := range inst.PackIDs {
			if pack, exists := byID[pid]; exists && pack.IsCommon {
				addSlug(pack.Slug)
			}
		}
		for _, pid := range inst.PackIDs {
			if pack, exists := byID[pid]; exists && !pack.IsCommon {
				addSlug(pack.Slug)
			}
		}
		return result
	}

	// Auto mode: always include _common packs first, then packs matching model patterns.
	for _, pack := range policy.Packs {
		if pack.IsCommon {
			addSlug(pack.Slug)
		}
	}

	ver := ""
	if len(version) > 0 {
		ver = version[0]
	}
	candidates := hardwareCandidates(manufacturer, product, ver)
	if len(candidates) == 0 {
		return result
	}
	for _, pack := range policy.Packs {
		if pack.IsCommon {
			continue
		}
		if matchesAnyModelPattern(pack.ModelPatterns, candidates) {
			addSlug(pack.Slug)
		}
	}
	return result
}

// WinPEOSDriverPaths converts pack slugs into WinPE Y:\os-drivers\<slug> paths.
func WinPEOSDriverPaths(slugs []string) []string {
	if len(slugs) == 0 {
		return nil
	}
	out := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		if validOSDriverSlug(slug) {
			out = append(out, `Y:\os-drivers\`+slug)
		}
	}
	return out
}

func cleanSMBIOSValue(v string) string {
	return CleanSMBIOSValue(v)
}

func hardwareCandidates(manufacturer, product, version string) []string {
	m := cleanSMBIOSValue(manufacturer)
	p := cleanSMBIOSValue(product)
	v := cleanSMBIOSValue(version)
	var out []string
	if p != "" {
		out = append(out, p)
	}
	if v != "" && !strings.EqualFold(v, p) {
		out = append(out, v)
	}
	if m != "" && p != "" {
		out = append(out, m+" "+p)
	}
	if m != "" && v != "" && !strings.EqualFold(v, p) {
		out = append(out, m+" "+v)
	}
	if m != "" {
		out = append(out, m)
	}
	return out
}

func matchesAnyModelPattern(patterns, candidates []string) bool {
	for _, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		for _, cand := range candidates {
			if matchWildcardCI(pat, cand) {
				return true
			}
		}
	}
	return false
}

// matchWildcardCI performs case-insensitive wildcard matching where '*' matches any rune sequence.
func matchWildcardCI(pattern, text string) bool {
	p := []rune(strings.ToLower(pattern))
	t := []rune(strings.ToLower(text))
	pi, ti := 0, 0
	starIdx, matchIdx := -1, 0
	for ti < len(t) {
		if pi < len(p) && p[pi] == t[ti] {
			pi++
			ti++
		} else if pi < len(p) && p[pi] == '*' {
			starIdx = pi
			matchIdx = ti
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			ti = matchIdx
		} else {
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}
