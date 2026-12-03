package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/network"
)

func TestApplyWritesAutoexecAtomicallyInFullAndProxyModes(t *testing.T) {
	dir := t.TempDir()
	tftpRoot := filepath.Join(dir, "tftp")
	conf := filepath.Join(dir, "dnsmasq.conf")
	state := filepath.Join(dir, "network.json")
	hosts := filepath.Join(dir, "dhcp", "hosts")

	runner := &fakeRunner{}
	a, err := NewApplier(conf, state, hosts, runner)
	if err != nil {
		t.Fatal(err)
	}
	a.Autoexec = &AutoexecWriter{BaseDir: tftpRoot}

	for _, mode := range []string{"full", "proxy"} {
		c := agentConfig()
		if mode == "full" {
			c.Mode, c.DHCPStart, c.DHCPEnd = "full", "192.0.2.100", "192.0.2.120"
		} else {
			c.Mode, c.DHCPStart, c.DHCPEnd = "proxy", "", ""
		}
		if err := a.Apply(context.Background(), c); err != nil {
			t.Fatalf("mode=%s Apply: %v", mode, err)
		}
		autoexecPath := filepath.Join(tftpRoot, network.AutoexecRelPath)
		data, err := os.ReadFile(autoexecPath)
		if err != nil {
			t.Fatalf("mode=%s read autoexec.ipxe: %v", mode, err)
		}
		info, err := os.Stat(autoexecPath)
		if err != nil {
			t.Fatalf("mode=%s stat autoexec.ipxe: %v", mode, err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("mode=%s autoexec.ipxe mode=%o, want 0644", mode, info.Mode().Perm())
		}
		want, err := network.RenderAutoexec(c)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != want {
			t.Fatalf("mode=%s autoexec.ipxe content mismatch:\ngot:\n%s\nwant:\n%s", mode, data, want)
		}
		confData, err := os.ReadFile(conf)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(confData), "encap:175,81") {
			t.Fatalf("mode=%s dnsmasq.conf still contains encap:175,81:\n%s", mode, confData)
		}
	}
}

func TestReconcileAutoexecRecoversMissingFileAndLegacyNetworkState(t *testing.T) {
	dir := t.TempDir()
	tftpRoot := filepath.Join(dir, "tftp")
	conf := filepath.Join(dir, "dnsmasq.conf")
	state := filepath.Join(dir, "network.json")
	hosts := filepath.Join(dir, "dhcp", "hosts")

	// Simulate an existing network.json saved before reuse_firmware_network was removed.
	legacyJSON := `{"mode":"full","interface":"enp2s0","server_ip":"192.0.2.10","subnet":"192.0.2.0/24","dhcp_start":"192.0.2.100","dhcp_end":"192.0.2.120","boot_url":"http://192.0.2.10:8080/boot/menu.ipxe","tftp_root":"/srv/omb/tftp","default_driver":"snp","reuse_firmware_network":true}`
	if err := os.WriteFile(state, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("dhcp-option-force=encap:175,81,\"old\"\n"), 0o640); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{}
	a, err := NewApplier(conf, state, hosts, runner)
	if err != nil {
		t.Fatalf("NewApplier with legacy state: %v", err)
	}
	if strings.Contains(runner.tested, "encap:175,81") {
		t.Fatalf("restored dnsmasq.conf still has encap:175,81:\n%s", runner.tested)
	}

	a.Autoexec = &AutoexecWriter{BaseDir: tftpRoot}
	if err := a.ReconcileAutoexec(); err != nil {
		t.Fatalf("ReconcileAutoexec: %v", err)
	}
	autoexecPath := filepath.Join(tftpRoot, network.AutoexecRelPath)
	data, err := os.ReadFile(autoexecPath)
	if err != nil {
		t.Fatalf("read reconciled autoexec.ipxe: %v", err)
	}
	if !strings.Contains(string(data), "chain http://192.0.2.10:8080/boot/menu.ipxe") {
		t.Fatalf("unexpected autoexec.ipxe content: %s", data)
	}

	// Simulate asset refresh deleting autoexec.ipxe; ReconcileAutoexec restores it.
	if err := os.Remove(autoexecPath); err != nil {
		t.Fatal(err)
	}
	if err := a.ReconcileAutoexec(); err != nil {
		t.Fatalf("ReconcileAutoexec after removal: %v", err)
	}
	if _, err := os.Stat(autoexecPath); err != nil {
		t.Fatalf("autoexec.ipxe not restored: %v", err)
	}
}

func TestApplyRollsBackAutoexecOnDnsmasqRestartFailure(t *testing.T) {
	dir := t.TempDir()
	tftpRoot := filepath.Join(dir, "tftp")
	conf := filepath.Join(dir, "dnsmasq.conf")
	state := filepath.Join(dir, "network.json")
	hosts := filepath.Join(dir, "dhcp", "hosts")

	runner := &fakeRunner{}
	a, err := NewApplier(conf, state, hosts, runner)
	if err != nil {
		t.Fatal(err)
	}
	a.Autoexec = &AutoexecWriter{BaseDir: tftpRoot}

	first := agentConfig()
	if err := a.Apply(context.Background(), first); err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	autoexecPath := filepath.Join(tftpRoot, network.AutoexecRelPath)
	origAutoexec, err := os.ReadFile(autoexecPath)
	if err != nil {
		t.Fatal(err)
	}

	runner.failOnce = true
	second := first
	second.ServerIP = "192.0.2.20"
	second.BootURL = "http://192.0.2.20:8080/boot/menu.ipxe"
	if err := a.Apply(context.Background(), second); err == nil {
		t.Fatal("expected Apply failure on dnsmasq restart")
	}
	got, err := os.ReadFile(autoexecPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(origAutoexec) {
		t.Fatalf("autoexec.ipxe not rolled back:\ngot:\n%s\nwant:\n%s", got, origAutoexec)
	}
}

func TestAutoexecWriterRejectsSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	tftpRoot := filepath.Join(dir, "tftp")
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tftpRoot, "ipxeboot"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(tftpRoot, "ipxeboot", "x86_64-sb")); err != nil {
		t.Fatal(err)
	}
	w := &AutoexecWriter{BaseDir: tftpRoot}
	if _, err := w.sync(agentConfig()); err == nil {
		t.Fatal("expected symlink directory to be rejected")
	}
}

func TestAgentUnitAllowsIPXEBootAutoexecWrites(t *testing.T) {
	unit, err := os.ReadFile("../../deploy/systemd/omb-agent.service")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(unit), "\n") {
		if strings.HasPrefix(line, "ReadWritePaths=") {
			for _, p := range strings.Fields(strings.TrimPrefix(line, "ReadWritePaths=")) {
				if p == "-/srv/omb/tftp/ipxeboot" || p == "/srv/omb/tftp/ipxeboot" {
					return
				}
			}
		}
	}
	t.Fatal("Agent systemd unit ReadWritePaths missing -/srv/omb/tftp/ipxeboot")
}
