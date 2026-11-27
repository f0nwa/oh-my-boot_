package network

import (
	"strings"
	"testing"
)

func TestRenderDnsmasqFullOffersLeasesAndArchitectureBootFiles(t *testing.T) {
	text, err := RenderDnsmasq(fullConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"port=0",
		"interface=enp2s0",
		"enable-tftp",
		"tftp-root=/srv/omb/tftp",
		"dhcp-range=192.0.2.100,192.0.2.150,12h",
		"dhcp-match=set:ipxe,175",
		"dhcp-match=set:efi64,option:client-arch,7",
		"dhcp-boot=tag:!ipxe,tag:efi64,tag:!omb-driver-machine-snp,tag:!omb-driver-machine-ipxe,tag:!omb-driver-p5-snp,tag:!omb-driver-p5-ipxe,tag:!omb-driver-p4-snp,tag:!omb-driver-p4-ipxe,tag:!omb-driver-p3-snp,tag:!omb-driver-p3-ipxe,ipxeboot/x86_64-sb/ipxe-shim.efi,,192.0.2.10",
		"dhcp-boot=tag:!ipxe,tag:!efi64,ipxeboot/x86_64/undionly.kpxe,,192.0.2.10",
		"dhcp-boot=tag:ipxe,http://192.0.2.10:8080/boot/menu.ipxe,,192.0.2.10",
	} {
		if !strings.Contains(text, line+"\n") {
			t.Errorf("missing config line %q:\n%s", line, text)
		}
	}
}

func TestRenderDnsmasqProxyNeverAllocatesLeases(t *testing.T) {
	c := fullConfig()
	c.Mode, c.DHCPStart, c.DHCPEnd = "proxy", "", ""
	text, err := RenderDnsmasq(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"dhcp-range=192.0.2.0,proxy",
		"pxe-service=tag:!ipxe,X86PC,PXE,ipxeboot/x86_64/undionly.kpxe,192.0.2.10",
		"pxe-service=tag:!ipxe,tag:!omb-driver-machine-snp,tag:!omb-driver-machine-ipxe,tag:!omb-driver-p5-snp,tag:!omb-driver-p5-ipxe,tag:!omb-driver-p4-snp,tag:!omb-driver-p4-ipxe,tag:!omb-driver-p3-snp,tag:!omb-driver-p3-ipxe,X86-64_EFI,PXE,ipxeboot/x86_64-sb/ipxe-shim.efi,192.0.2.10",
		"dhcp-boot=tag:ipxe,http://192.0.2.10:8080/boot/menu.ipxe,,192.0.2.10",
	} {
		if !strings.Contains(text, line+"\n") {
			t.Errorf("missing proxy line %q:\n%s", line, text)
		}
	}
	if strings.Contains(text, "dhcp-range=192.0.2.100") {
		t.Fatalf("proxy mode allocated leases:\n%s", text)
	}
}

func TestRenderDnsmasqFullModeGatewayDNSAndNAT(t *testing.T) {
	base := Config{
		Mode:      "full",
		Interface: "ens19",
		ServerIP:  "10.30.0.10",
		Subnet:    "10.30.0.0/24",
		DHCPStart: "10.30.0.100",
		DHCPEnd:   "10.30.0.120",
		BootURL:   "http://10.30.0.10:8080/boot/menu.ipxe",
		TFTPRoot:  "/srv/omb/tftp",
	}

	// Custom gateway + DNS without NAT.
	custom := base
	custom.DHCPGateway = "10.30.0.1"
	custom.DHCPDNS = []string{"77.88.8.8", "8.8.8.8"}
	out, err := RenderDnsmasq(custom)
	if err != nil {
		t.Fatalf("custom gateway/DNS rejected: %v", err)
	}
	for _, want := range []string{"dhcp-option=3,10.30.0.1\n", "dhcp-option=6,77.88.8.8,8.8.8.8\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in dnsmasq config:\n%s", want, out)
		}
	}

	// NAT enabled automatically advertises ServerIP as option 3.
	natCfg := base
	natCfg.NATEnabled = true
	natCfg.NATInterface = "ens18"
	natCfg.DHCPDNS = []string{"77.88.8.8"}
	out, err = RenderDnsmasq(natCfg)
	if err != nil {
		t.Fatalf("NAT config rejected: %v", err)
	}
	if !strings.Contains(out, "dhcp-option=3,10.30.0.10\n") || !strings.Contains(out, "dhcp-option=6,77.88.8.8\n") {
		t.Fatalf("unexpected NAT dnsmasq output:\n%s", out)
	}

	// Validation rejects invalid combinations.
	invalidCases := []struct {
		name string
		mod  func(*Config)
	}{
		{"gateway outside subnet", func(c *Config) { c.DHCPGateway = "192.168.1.1" }},
		{"gateway broadcast", func(c *Config) { c.DHCPGateway = "10.30.0.255" }},
		{"nat same interface", func(c *Config) { c.NATEnabled = true; c.NATInterface = "ens19" }},
		{"nat loopback", func(c *Config) { c.NATEnabled = true; c.NATInterface = "lo" }},
		{"nat missing interface", func(c *Config) { c.NATEnabled = true }},
		{"nat uplink without enabled", func(c *Config) { c.NATInterface = "ens18" }},
		{"nat mismatched gateway", func(c *Config) { c.NATEnabled = true; c.NATInterface = "ens18"; c.DHCPGateway = "10.30.0.1" }},
		{"invalid dns", func(c *Config) { c.DHCPDNS = []string{"not-an-ip"} }},
		{"loopback dns", func(c *Config) { c.DHCPDNS = []string{"127.0.0.1"} }},
		{"too many dns", func(c *Config) { c.DHCPDNS = []string{"1.1.1.1", "8.8.8.8", "8.8.4.4", "9.9.9.9", "77.88.8.8"} }},
		{"proxy with nat", func(c *Config) { c.Mode = "proxy"; c.DHCPStart = ""; c.DHCPEnd = ""; c.NATEnabled = true; c.NATInterface = "ens18" }},
	}
	for _, tc := range invalidCases {
		cfg := base
		tc.mod(&cfg)
		if err := Validate(cfg); err == nil {
			t.Fatalf("%s: expected validation error, got nil", tc.name)
		}
	}
}
