package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"omb/internal/network"
)

const (
	NATTableName         = "omb_pxe_nat"
	DefaultSysctlNATPath = "/etc/sysctl.d/99-omb-pxe-nat.conf"
	DefaultIPForwardPath = "/proc/sys/net/ipv4/ip_forward"
)

type NATCommandRunner interface {
	ApplyRuleset(ctx context.Context, ruleset string) error
	TableExists(ctx context.Context, table string) (bool, error)
	DeleteTable(ctx context.Context, table string) error
}

type SystemNATRunner struct {
	NftBin string
}

func (r SystemNATRunner) bin() string {
	if r.NftBin != "" {
		return r.NftBin
	}
	return "/usr/sbin/nft"
}

func (r SystemNATRunner) ApplyRuleset(ctx context.Context, ruleset string) error {
	cmd := exec.CommandContext(ctx, r.bin(), "-f", "-")
	cmd.Stdin = strings.NewReader(ruleset)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("nft apply failed: %w (%s)", err, msg)
		}
		return fmt.Errorf("nft apply failed: %w", err)
	}
	return nil
}

func (r SystemNATRunner) TableExists(ctx context.Context, table string) (bool, error) {
	cmd := exec.CommandContext(ctx, r.bin(), "list", "table", "ip", table)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if _, ok := err.(*exec.ExitError); ok {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (r SystemNATRunner) DeleteTable(ctx context.Context, table string) error {
	cmd := exec.CommandContext(ctx, r.bin(), "delete", "table", "ip", table)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("nft delete table failed: %w (%s)", err, msg)
		}
		return fmt.Errorf("nft delete table failed: %w", err)
	}
	return nil
}

type NATManager struct {
	SysctlPath      string
	IPForwardPath   string
	Runner          NATCommandRunner
	InterfaceExists func(string) bool
}

func NewSystemNATManager() *NATManager {
	return &NATManager{
		SysctlPath:    DefaultSysctlNATPath,
		IPForwardPath: DefaultIPForwardPath,
		Runner:        SystemNATRunner{},
	}
}

func (m *NATManager) hasInterface(name string) bool {
	if m.InterfaceExists != nil {
		return m.InterfaceExists(name)
	}
	_, err := net.InterfaceByName(name)
	return err == nil
}

func RenderNATRuleset(c network.Config) (string, error) {
	if err := network.Validate(c); err != nil {
		return "", err
	}
	if c.Mode != "full" || !c.NATEnabled {
		return "", fmt.Errorf("NAT is not enabled in network configuration")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "table ip %s\n", NATTableName)
	fmt.Fprintf(&b, "delete table ip %s\n", NATTableName)
	fmt.Fprintf(&b, "table ip %s {\n", NATTableName)
	fmt.Fprintln(&b, "    chain forward {")
	fmt.Fprintln(&b, "        type filter hook forward priority -10; policy accept;")
	fmt.Fprintf(&b, "        iifname %q ip saddr %s oifname %q accept\n", c.Interface, c.Subnet, c.NATInterface)
	fmt.Fprintf(&b, "        iifname %q oifname %q ip daddr %s ct state established,related accept\n", c.NATInterface, c.Interface, c.Subnet)
	fmt.Fprintln(&b, "    }")
	fmt.Fprintln(&b, "    chain postrouting {")
	fmt.Fprintln(&b, "        type nat hook postrouting priority srcnat; policy accept;")
	fmt.Fprintf(&b, "        ip saddr %s oifname %q masquerade\n", c.Subnet, c.NATInterface)
	fmt.Fprintln(&b, "    }")
	fmt.Fprintln(&b, "}")
	return b.String(), nil
}

// Sync reconciles kernel IPv4 forwarding and the isolated nftables NAT table
// with the target PXE network configuration.
func (m *NATManager) Sync(ctx context.Context, c network.Config) error {
	if m == nil || m.Runner == nil {
		return nil
	}
	sysctlPath := m.SysctlPath
	if sysctlPath == "" {
		sysctlPath = DefaultSysctlNATPath
	}
	ipForwardPath := m.IPForwardPath
	if ipForwardPath == "" {
		ipForwardPath = DefaultIPForwardPath
	}

	if c.Mode == "full" && c.NATEnabled {
		if !m.hasInterface(c.NATInterface) {
			return fmt.Errorf("NAT uplink interface %q is not present", c.NATInterface)
		}
		ruleset, err := RenderNATRuleset(c)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(sysctlPath), 0o755); err != nil {
			return fmt.Errorf("create sysctl.d directory: %w", err)
		}
		oldSysctl, sysctlErr := os.ReadFile(sysctlPath)
		sysctlExisted := sysctlErr == nil
		oldIPForward, ipForwardErr := os.ReadFile(ipForwardPath)
		ipForwardExisted := ipForwardErr == nil
		rollbackSysctl := func() {
			if sysctlExisted {
				_ = writeAtomic(sysctlPath, oldSysctl, 0o644)
			} else {
				_ = os.Remove(sysctlPath)
			}
			if ipForwardExisted {
				_ = os.WriteFile(ipForwardPath, oldIPForward, 0o644)
			}
		}
		if err := writeAtomic(sysctlPath, []byte("# Managed by oh my boot_ PXE NAT\nnet.ipv4.ip_forward = 1\n"), 0o644); err != nil {
			return fmt.Errorf("write sysctl NAT config: %w", err)
		}
		if err := os.WriteFile(ipForwardPath, []byte("1\n"), 0o644); err != nil {
			rollbackSysctl()
			return fmt.Errorf("enable IPv4 forwarding: %w", err)
		}
		if err := m.Runner.ApplyRuleset(ctx, ruleset); err != nil {
			rollbackSysctl()
			return err
		}
		return nil
	}

	exists, err := m.Runner.TableExists(ctx, NATTableName)
	if err != nil {
		return fmt.Errorf("check nftables NAT table: %w", err)
	}
	if exists {
		if err := m.Runner.DeleteTable(ctx, NATTableName); err != nil {
			return err
		}
	}
	if _, err := os.Stat(sysctlPath); err == nil {
		if err := os.Remove(sysctlPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove sysctl NAT config: %w", err)
		}
		if err := os.WriteFile(ipForwardPath, []byte("0\n"), 0o644); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("disable IPv4 forwarding: %w", err)
		}
	}
	return nil
}
