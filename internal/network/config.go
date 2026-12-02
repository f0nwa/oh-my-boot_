package network

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var interfaceName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

const (
	ClientAccessPXESubnet = "pxe_subnet"
	ClientAccessSubnets   = "subnets"
	ClientAccessAny       = "any"
)

const maxAllowedClientSubnets = 64
const maxDHCPDNS = 4

// DefaultTFTPRoot is the fixed base directory served by dnsmasq TFTP.
const DefaultTFTPRoot = "/srv/omb/tftp"

// ValidateTFTPRoot restricts dnsmasq's tftp-root to DefaultTFTPRoot or a clean
// subdirectory beneath it so TFTP clients cannot read arbitrary host files.
func ValidateTFTPRoot(root string) error {
	if !filepath.IsAbs(root) || strings.ContainsAny(root, "\n\r,#\\") ||
		strings.ContainsFunc(root, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("TFTP root must be under %s without separators", DefaultTFTPRoot)
	}
	for _, seg := range strings.Split(root, "/") {
		if seg == ".." {
			return fmt.Errorf("TFTP root must not contain path traversal segments")
		}
	}
	clean := filepath.Clean(root)
	if clean != DefaultTFTPRoot && !strings.HasPrefix(clean, DefaultTFTPRoot+"/") {
		return fmt.Errorf("TFTP root must be %s or a subdirectory of it", DefaultTFTPRoot)
	}
	return nil
}

type Config struct {
	ReuseFirmwareNetwork bool     `json:"reuse_firmware_network,omitempty"`
	DefaultDriver        string   `json:"default_driver,omitempty"`
	Mode                 string   `json:"mode"`
	Interface            string   `json:"interface"`
	ServerIP             string   `json:"server_ip"`
	Subnet               string   `json:"subnet"`
	ClientAccess         string   `json:"client_access,omitempty"`
	AllowedClientSubnets []string `json:"allowed_client_subnets,omitempty"`
	DHCPStart            string   `json:"dhcp_start"`
	DHCPEnd              string   `json:"dhcp_end"`
	DHCPGateway          string   `json:"dhcp_gateway,omitempty"`
	DHCPDNS              []string `json:"dhcp_dns,omitempty"`
	NATEnabled           bool     `json:"nat_enabled,omitempty"`
	NATInterface         string   `json:"nat_interface,omitempty"`
	BootURL              string   `json:"boot_url"`
	TFTPRoot             string   `json:"tftp_root"`
	// WinPE wait for the installation share; zero means the default.
	WinPETimeoutSeconds int    `json:"winpe_timeout_seconds,omitempty"`
	WinPERetrySeconds   int    `json:"winpe_retry_seconds,omitempty"`
	WinPEExitAction     string `json:"winpe_exit_action,omitempty"`
	// After-install behavior for marked machines and UEFI boot order.
	AfterInstallServerMode             string `json:"after_install_server_mode,omitempty"`
	AfterInstallPauseSeconds           int    `json:"after_install_pause_seconds,omitempty"`
	AfterInstallLocalBootWindowMinutes int    `json:"after_install_local_boot_window_minutes,omitempty"`
	AfterInstallClientUEFIFirst        bool   `json:"after_install_client_uefi_first,omitempty"`
	AfterInstallReportDisabled         bool   `json:"after_install_report_disabled,omitempty"`
}

// EffectiveAfterInstallReportEnabled reports whether automatic first-boot OS
// completion reports should be injected into Windows XML and Ubuntu user-data.
// Enabled by default unless explicitly disabled.
func (c Config) EffectiveAfterInstallReportEnabled() bool {
	return !c.AfterInstallReportDisabled
}

// EffectiveDHCPGateway returns the router IPv4 address advertised via DHCP
// option 3 in full mode, or empty string when clients should stay isolated.
func (c Config) EffectiveDHCPGateway() string {
	if c.Mode != "full" {
		return ""
	}
	if c.NATEnabled {
		return c.ServerIP
	}
	return strings.TrimSpace(c.DHCPGateway)
}

// ParseDHCPDNS splits raw user input (whitespace, commas, or semicolons) into
// deduplicated canonical IPv4 addresses.
func ParseDHCPDNS(raw string) ([]string, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';'
	})
	if len(fields) > maxDHCPDNS {
		return nil, fmt.Errorf("too many DNS servers (max %d)", maxDHCPDNS)
	}
	var out []string
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		addr, err := netip.ParseAddr(f)
		if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLoopback() {
			return nil, fmt.Errorf("invalid IPv4 DNS server %q", f)
		}
		s := addr.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// EffectiveClientAccess returns the normalized client access policy mode.
func (c Config) EffectiveClientAccess() string {
	switch c.ClientAccess {
	case ClientAccessSubnets:
		return ClientAccessSubnets
	case ClientAccessAny:
		return ClientAccessAny
	default:
		return ClientAccessPXESubnet
	}
}

// EffectiveAllowedSubnets returns the deduplicated list of allowed IPv4 CIDRs.
// Returns nil when ClientAccess is "any".
func (c Config) EffectiveAllowedSubnets() []string {
	switch c.EffectiveClientAccess() {
	case ClientAccessAny:
		return nil
	case ClientAccessSubnets:
		out := make([]string, 0, 1+len(c.AllowedClientSubnets))
		seen := make(map[string]bool, 1+len(c.AllowedClientSubnets))
		if c.Subnet != "" {
			out = append(out, c.Subnet)
			seen[c.Subnet] = true
		}
		for _, s := range c.AllowedClientSubnets {
			if s == "" || seen[s] {
				continue
			}
			out = append(out, s)
			seen[s] = true
		}
		return out
	default:
		if c.Subnet == "" {
			return nil
		}
		return []string{c.Subnet}
	}
}

// ParseAllowedSubnets splits raw user input (whitespace, commas, or semicolons)
// into normalized canonical IPv4 CIDR prefixes.
func ParseAllowedSubnets(raw string) ([]string, error) {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';'
	})
	if len(fields) > maxAllowedClientSubnets {
		return nil, fmt.Errorf("too many allowed client subnets (max %d)", maxAllowedClientSubnets)
	}
	var out []string
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		p, err := netip.ParsePrefix(f)
		if err != nil || !p.Addr().Is4() || p.Bits() < 1 || p.Bits() > 32 || p != p.Masked() {
			return nil, fmt.Errorf("invalid IPv4 CIDR subnet %q", f)
		}
		s := p.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// Validate rejects settings that could enable DHCP on the wrong network.
func Validate(c Config) error {
	if c.DefaultDriver != "" && c.DefaultDriver != "ipxe" && c.DefaultDriver != "snp" {
		return fmt.Errorf("default driver must be ipxe or snp")
	}
	if err := validateWinPE(c); err != nil {
		return err
	}
	if err := validateAfterInstall(c); err != nil {
		return err
	}
	if err := validateClientAccess(c); err != nil {
		return err
	}
	if c.Mode != "full" && c.Mode != "proxy" {
		return fmt.Errorf("mode must be full or proxy")
	}
	if len(c.Interface) > 15 || c.Interface == "lo" || strings.HasPrefix(c.Interface, "-") || !interfaceName.MatchString(c.Interface) {
		return fmt.Errorf("invalid network interface")
	}
	prefix, err := netip.ParsePrefix(c.Subnet)
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 1 || prefix.Bits() > 30 || prefix != prefix.Masked() {
		return fmt.Errorf("invalid IPv4 subnet")
	}
	server, err := netip.ParseAddr(c.ServerIP)
	if err != nil || !server.Is4() || !prefix.Contains(server) {
		return fmt.Errorf("server IP must be inside subnet")
	}
	first, last := usableBounds(prefix)
	if asUint32(server) < first || asUint32(server) > last {
		return fmt.Errorf("server IP is a network or broadcast address")
	}
	u, err := url.Parse(c.BootURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" ||
		strings.ContainsAny(c.BootURL, "\n\r,#") ||
		strings.ContainsFunc(c.BootURL, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("invalid HTTP boot URL")
	}
	if c.ReuseFirmwareNetwork {
		// DHCP suboptions have an 8-bit length; the enclosing option also
		// needs two bytes for the suboption header. The URL must stay one
		// literal iPXE token inside a quoted dnsmasq string.
		if len(firmwareNetworkScript(c.BootURL)) > 253 || strings.ContainsAny(c.BootURL, "\"\\$") || strings.ContainsFunc(c.BootURL, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return fmt.Errorf("boot URL is too long or contains characters unsafe for firmware network startup; use a shorter, percent-encoded URL")
		}
	}
	if err := ValidateTFTPRoot(c.TFTPRoot); err != nil {
		return err
	}
	if c.Mode == "proxy" {
		if c.DHCPStart != "" || c.DHCPEnd != "" {
			return fmt.Errorf("proxy mode cannot allocate DHCP leases")
		}
		if c.DHCPGateway != "" || len(c.DHCPDNS) > 0 || c.NATEnabled || c.NATInterface != "" {
			return fmt.Errorf("proxy mode cannot configure DHCP gateway, DNS, or NAT")
		}
		return nil
	}
	start, startErr := netip.ParseAddr(c.DHCPStart)
	end, endErr := netip.ParseAddr(c.DHCPEnd)
	if startErr != nil || endErr != nil || !start.Is4() || !end.Is4() || !prefix.Contains(start) || !prefix.Contains(end) {
		return fmt.Errorf("DHCP range must be inside subnet")
	}
	startN, endN, serverN := asUint32(start), asUint32(end), asUint32(server)
	if startN > endN || startN < first || endN > last {
		return fmt.Errorf("invalid DHCP range")
	}
	if startN <= serverN && serverN <= endN {
		return fmt.Errorf("DHCP range contains server IP")
	}
	if err := validateDHCPRoutingAndNAT(c, prefix, first, last); err != nil {
		return err
	}
	return nil
}

func validateDHCPRoutingAndNAT(c Config, prefix netip.Prefix, first, last uint32) error {
	if len(c.DHCPDNS) > maxDHCPDNS {
		return fmt.Errorf("too many DNS servers (max %d)", maxDHCPDNS)
	}
	seenDNS := make(map[string]bool, len(c.DHCPDNS))
	for _, raw := range c.DHCPDNS {
		addr, err := netip.ParseAddr(raw)
		if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLoopback() {
			return fmt.Errorf("invalid IPv4 DNS server %q", raw)
		}
		if seenDNS[addr.String()] {
			return fmt.Errorf("duplicate DNS server %q", raw)
		}
		seenDNS[addr.String()] = true
	}
	if c.NATEnabled {
		if !interfaceName.MatchString(c.NATInterface) || c.NATInterface == "lo" || c.NATInterface == c.Interface {
			return fmt.Errorf("NAT requires a valid uplink interface different from the PXE interface")
		}
		if gw := strings.TrimSpace(c.DHCPGateway); gw != "" && gw != c.ServerIP {
			return fmt.Errorf("NAT gateway must match the PXE server IP")
		}
		return nil
	}
	if c.NATInterface != "" {
		return fmt.Errorf("NAT uplink interface requires NAT to be enabled")
	}
	if gw := strings.TrimSpace(c.DHCPGateway); gw != "" {
		addr, err := netip.ParseAddr(gw)
		if err != nil || !addr.Is4() || !prefix.Contains(addr) {
			return fmt.Errorf("DHCP gateway must be an IPv4 address inside the PXE subnet")
		}
		n := asUint32(addr)
		if n < first || n > last {
			return fmt.Errorf("DHCP gateway cannot be a network or broadcast address")
		}
	}
	return nil
}

func validateClientAccess(c Config) error {
	switch c.ClientAccess {
	case "", ClientAccessPXESubnet, ClientAccessAny:
		if len(c.AllowedClientSubnets) > 0 {
			return fmt.Errorf("allowed client subnets require subnets access mode")
		}
		return nil
	case ClientAccessSubnets:
		if len(c.AllowedClientSubnets) == 0 {
			return fmt.Errorf("at least one additional IPv4 CIDR subnet is required")
		}
		if len(c.AllowedClientSubnets) > maxAllowedClientSubnets {
			return fmt.Errorf("too many allowed client subnets (max %d)", maxAllowedClientSubnets)
		}
		for _, s := range c.AllowedClientSubnets {
			p, err := netip.ParsePrefix(s)
			if err != nil || !p.Addr().Is4() || p.Bits() < 1 || p.Bits() > 32 || p != p.Masked() {
				return fmt.Errorf("invalid allowed client subnet %q", s)
			}
		}
		return nil
	default:
		return fmt.Errorf("client access must be pxe_subnet, subnets, or any")
	}
}

func asUint32(addr netip.Addr) uint32 {
	a := addr.As4()
	return binary.BigEndian.Uint32(a[:])
}

func usableBounds(prefix netip.Prefix) (uint32, uint32) {
	base := asUint32(prefix.Addr())
	mask := uint32(0xffffffff) << (32 - prefix.Bits())
	return base + 1, base | ^mask - 1
}
