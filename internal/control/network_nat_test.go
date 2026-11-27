package control

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"omb/internal/network"
)

func TestNetworkPageAndPreviewDHCPGatewayDNSAndNAT(t *testing.T) {
	oldCfg := network.Config{
		Mode:      "full",
		Interface: "ens19",
		ServerIP:  "10.30.0.10",
		Subnet:    "10.30.0.0/24",
		DHCPStart: "10.30.0.100",
		DHCPEnd:   "10.30.0.120",
		BootURL:   "http://10.30.0.10:8080/boot/menu.ipxe",
		TFTPRoot:  "/srv/omb/tftp",
	}
	newCfg := oldCfg
	newCfg.NATEnabled = true
	newCfg.NATInterface = "ens18"
	newCfg.DHCPGateway = "10.30.0.10"
	newCfg.DHCPDNS = []string{"77.88.8.8", "8.8.8.8"}

	data := pageData{
		Info:             requestContext{User: User{Username: "admin", Role: "admin"}, CSRF: "tok"},
		HasNetwork:       true,
		Network:          newCfg,
		OldNetwork:       oldCfg,
		UplinkInterfaces: []UplinkInterface{{Name: "ens18", Address: "192.168.10.135/24", HasDefault: true}},
	}

	page := httptest.NewRecorder()
	render(page, "network", data)
	body := page.Body.String()
	for _, want := range []string{
		`name="dhcp_gateway"`,
		`name="dhcp_dns"`,
		`name="nat_enabled"`,
		`name="nat_interface"`,
		`ens18 — 192.168.10.135/24`,
		`77.88.8.8, 8.8.8.8`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("network page missing %q", want)
		}
	}

	preview := httptest.NewRecorder()
	render(preview, "network_preview", data)
	pBody := preview.Body.String()
	if !data.NetworkChangedDHCPGateway() || !data.NetworkChangedDHCPDNS() || !data.NetworkChangedNAT() {
		t.Fatalf("expected gateway/DNS/NAT diff flags to be true")
	}
	for _, want := range []string{
		`name="dhcp_gateway" value="10.30.0.10"`,
		`name="dhcp_dns" value="77.88.8.8, 8.8.8.8"`,
		`name="nat_enabled" value="true"`,
		`name="nat_interface" value="ens18"`,
		`ens19 → ens18`,
	} {
		if !strings.Contains(pBody, want) {
			t.Fatalf("network_preview missing %q", want)
		}
	}
}

func TestNetworkFormParsesGatewayDNSAndNAT(t *testing.T) {
	form := url.Values{
		"mode":          {"full"},
		"interface":     {"ens19"},
		"server_ip":     {"10.30.0.10"},
		"subnet":        {"10.30.0.0/24"},
		"dhcp_start":    {"10.30.0.100"},
		"dhcp_end":      {"10.30.0.120"},
		"dhcp_gateway":  {"10.30.0.1"},
		"dhcp_dns":      {"77.88.8.8, 8.8.8.8"},
		"nat_enabled":   {"true"},
		"nat_interface": {"ens18"},
		"boot_url":      {"http://10.30.0.10:8080/boot/menu.ipxe"},
		"tftp_root":     {"/srv/omb/tftp"},
	}
	req := httptest.NewRequest(http.MethodPost, "/network/preview", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cfg := networkForm(req)
	if !cfg.NATEnabled || cfg.NATInterface != "ens18" || cfg.DHCPGateway != "10.30.0.10" {
		t.Fatalf("NAT form normalization failed: %+v", cfg)
	}
	if len(cfg.DHCPDNS) != 2 || cfg.DHCPDNS[0] != "77.88.8.8" || cfg.DHCPDNS[1] != "8.8.8.8" {
		t.Fatalf("unexpected DNS parsed: %#v", cfg.DHCPDNS)
	}

	// Switching to proxy mode clears gateway, DNS, and NAT fields.
	form.Set("mode", "proxy")
	form.Del("dhcp_start")
	form.Del("dhcp_end")
	reqProxy := httptest.NewRequest(http.MethodPost, "/network/preview", strings.NewReader(form.Encode()))
	reqProxy.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	proxyCfg := networkForm(reqProxy)
	if proxyCfg.NATEnabled || proxyCfg.NATInterface != "" || proxyCfg.DHCPGateway != "" || len(proxyCfg.DHCPDNS) != 0 {
		t.Fatalf("proxy mode should clear routing/NAT fields: %+v", proxyCfg)
	}
}
