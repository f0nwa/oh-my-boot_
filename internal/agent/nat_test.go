package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/network"
)

type fakeNATRunner struct {
	tableExists bool
	lastRuleset string
	deleted     int
	applyErr    error
}

func (f *fakeNATRunner) ApplyRuleset(_ context.Context, ruleset string) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.lastRuleset = ruleset
	f.tableExists = true
	return nil
}

func (f *fakeNATRunner) TableExists(_ context.Context, _ string) (bool, error) {
	return f.tableExists, nil
}

func (f *fakeNATRunner) DeleteTable(_ context.Context, _ string) error {
	f.tableExists = false
	f.deleted++
	return nil
}

func TestNATManagerEnableAndDisableLifecycle(t *testing.T) {
	dir := t.TempDir()
	sysctlPath := filepath.Join(dir, "sysctl.d", "99-omb-pxe-nat.conf")
	ipForwardPath := filepath.Join(dir, "ip_forward")
	if err := os.WriteFile(ipForwardPath, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &fakeNATRunner{}
	mgr := &NATManager{
		SysctlPath:    sysctlPath,
		IPForwardPath: ipForwardPath,
		Runner:        runner,
		InterfaceExists: func(name string) bool {
			return name == "ens18"
		},
	}

	cfg := network.Config{
		Mode:         "full",
		Interface:    "ens19",
		ServerIP:     "10.30.0.10",
		Subnet:       "10.30.0.0/24",
		DHCPStart:    "10.30.0.100",
		DHCPEnd:      "10.30.0.120",
		NATEnabled:   true,
		NATInterface: "ens18",
		BootURL:      "http://10.30.0.10:8080/boot/menu.ipxe",
		TFTPRoot:     "/srv/omb/tftp",
	}

	// Missing uplink interface is rejected.
	bad := cfg
	bad.NATInterface = "ens99"
	if err := mgr.Sync(context.Background(), bad); err == nil {
		t.Fatal("expected error for missing uplink interface")
	}

	// Enabling NAT writes sysctl, ip_forward=1, and applies nftables ruleset.
	if err := mgr.Sync(context.Background(), cfg); err != nil {
		t.Fatalf("enable NAT failed: %v", err)
	}
	for _, want := range []string{
		"table ip omb_pxe_nat",
		`iifname "ens19" ip saddr 10.30.0.0/24 oifname "ens18" accept`,
		`iifname "ens18" oifname "ens19" ip daddr 10.30.0.0/24 ct state established,related accept`,
		`ip saddr 10.30.0.0/24 oifname "ens18" masquerade`,
	} {
		if !strings.Contains(runner.lastRuleset, want) {
			t.Fatalf("missing %q in ruleset:\n%s", want, runner.lastRuleset)
		}
	}
	if data, err := os.ReadFile(ipForwardPath); err != nil || strings.TrimSpace(string(data)) != "1" {
		t.Fatalf("expected ip_forward=1, got %q (%v)", data, err)
	}
	if _, err := os.Stat(sysctlPath); err != nil {
		t.Fatalf("expected sysctl file at %s: %v", sysctlPath, err)
	}

	// Disabling NAT removes nftables table, sysctl file, and resets ip_forward=0.
	off := cfg
	off.NATEnabled = false
	off.NATInterface = ""
	if err := mgr.Sync(context.Background(), off); err != nil {
		t.Fatalf("disable NAT failed: %v", err)
	}
	if runner.tableExists || runner.deleted != 1 {
		t.Fatalf("expected table deleted once, exists=%v deleted=%d", runner.tableExists, runner.deleted)
	}
	if _, err := os.Stat(sysctlPath); !os.IsNotExist(err) {
		t.Fatalf("expected sysctl file removed, got %v", err)
	}
	if data, err := os.ReadFile(ipForwardPath); err != nil || strings.TrimSpace(string(data)) != "0" {
		t.Fatalf("expected ip_forward=0, got %q (%v)", data, err)
	}

	// If host already had ip_forward=1 without OMB sysctl file, disabling NAT leaves ip_forward untouched.
	if err := os.WriteFile(ipForwardPath, []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Sync(context.Background(), off); err != nil {
		t.Fatalf("idempotent disable failed: %v", err)
	}
	if data, err := os.ReadFile(ipForwardPath); err != nil || strings.TrimSpace(string(data)) != "1" {
		t.Fatalf("host-managed ip_forward should remain 1, got %q (%v)", data, err)
	}
}

func TestNATManagerRollsBackSysctlOnApplyRulesetFailure(t *testing.T) {
	dir := t.TempDir()
	sysctlPath := filepath.Join(dir, "sysctl.d", "99-omb-pxe-nat.conf")
	ipForwardPath := filepath.Join(dir, "ip_forward")
	if err := os.WriteFile(ipForwardPath, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeNATRunner{applyErr: fmt.Errorf("nft syntax error")}
	mgr := &NATManager{
		Runner:          runner,
		SysctlPath:      sysctlPath,
		IPForwardPath:   ipForwardPath,
		InterfaceExists: func(string) bool { return true },
	}
	cfg := network.Config{
		Mode:         "full",
		Interface:    "ens19",
		Subnet:       "10.30.0.0/24",
		ServerIP:     "10.30.0.10",
		NATEnabled:   true,
		NATInterface: "ens18",
	}
	if err := mgr.Sync(context.Background(), cfg); err == nil {
		t.Fatal("expected NATManager.Sync error when ApplyRuleset fails")
	}
	if _, err := os.Stat(sysctlPath); !os.IsNotExist(err) {
		t.Fatalf("expected sysctlPath to be removed on rollback, got err=%v", err)
	}
	if data, err := os.ReadFile(ipForwardPath); err != nil || strings.TrimSpace(string(data)) != "0" {
		t.Fatalf("expected ip_forward rolled back to 0, got %q (%v)", data, err)
	}
}
