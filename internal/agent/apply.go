package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"omb/internal/network"
)

type Runner interface {
	Test(context.Context, string) error
	Restart(context.Context) error
	Reload(context.Context) error
	Stop(context.Context) error
}

type Status struct {
	Applied   bool   `json:"applied"`
	Mode      string `json:"mode,omitempty"`
	Interface string `json:"interface,omitempty"`
}

type Applier struct {
	mu                sync.Mutex
	configPath        string
	statePath         string
	hostsPath         string
	runner            Runner
	status            Status
	current           network.Config
	WinPE             *WinPEWaitUpdater
	Autoexec          *AutoexecWriter
	LocalSMB          *LocalSMBManager
	NAT               *NATManager
	lastDriverUpdates []DriverScriptUpdate
}

// NewApplier restores the last successful config after an interrupted apply.
func NewApplier(configPath, statePath, hostsPath string, runner Runner) (*Applier, error) {
	if runner == nil || !filepath.IsAbs(configPath) || !filepath.IsAbs(statePath) || !filepath.IsAbs(hostsPath) {
		return nil, fmt.Errorf("runner and absolute paths are required")
	}
	a := &Applier{configPath: configPath, statePath: statePath, hostsPath: hostsPath, runner: runner}

	if err := os.MkdirAll(filepath.Dir(hostsPath), 0o755); err != nil {
		return nil, fmt.Errorf("create DHCP hosts directory: %w", err)
	}
	if err := os.Chmod(filepath.Dir(hostsPath), 0o755); err != nil {
		return nil, err
	}
	// Preserve an existing snapshot across Agent restarts.
	hosts, err := os.OpenFile(hostsPath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("initialize DHCP hosts: %w", err)
	}
	if err := hosts.Chmod(0o644); err != nil {
		hosts.Close()
		return nil, err
	}
	if err := hosts.Close(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(statePath)
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read agent state: %w", err)
	}
	var previous network.Config
	if err := json.Unmarshal(data, &previous); err != nil {
		return nil, fmt.Errorf("parse agent state: %w", err)
	}
	config, err := network.RenderDnsmasqWithHosts(previous, hostsPath)
	if err != nil {
		return nil, fmt.Errorf("invalid saved agent state: %w", err)
	}
	current, err := os.ReadFile(configPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read active dnsmasq config: %w", err)
	}
	if string(current) != config {
		if err := writeAtomic(configPath, []byte(config), 0o640); err != nil {
			return nil, fmt.Errorf("restore active dnsmasq config: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := runner.Test(ctx, configPath); err != nil {
		return nil, fmt.Errorf("saved dnsmasq config test failed: %w", err)
	}
	if err := runner.Restart(ctx); err != nil {
		return nil, fmt.Errorf("restart saved PXE dnsmasq: %w", err)
	}
	a.status = Status{Applied: true, Mode: previous.Mode, Interface: previous.Interface}
	a.current = previous
	return a, nil
}

func (a *Applier) CurrentConfig() (network.Config, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current, a.status.Applied
}

func (a *Applier) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

// ReconcileNAT reapplies the saved NAT state on service startup so PXE NAT
// survives server reboots without separate systemd units.
func (a *Applier) ReconcileNAT(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.NAT == nil || !a.status.Applied {
		return nil
	}
	return a.NAT.Sync(ctx, a.current)
}

// ReconcileAutoexec ensures ipxeboot/x86_64-sb/autoexec.ipxe exists and matches
// the saved network configuration on service startup.
func (a *Applier) ReconcileAutoexec() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Autoexec == nil || !a.status.Applied {
		return nil
	}
	_, err := a.Autoexec.sync(a.current)
	return err
}

// Apply validates, tests and restarts a dedicated PXE dnsmasq instance.
func (a *Applier) Apply(ctx context.Context, c network.Config) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := network.ValidateTFTPRoot(c.TFTPRoot); err != nil {
		return err
	}
	if info, err := os.Lstat(c.TFTPRoot); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("TFTP root must not be a symlink")
	}
	content, err := network.RenderDnsmasqWithHosts(c, a.hostsPath)
	if err != nil {
		return err
	}
	previous, readErr := os.ReadFile(a.configPath)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return fmt.Errorf("read current dnsmasq config: %w", readErr)
	}
	previousExists := readErr == nil

	prevState, stateReadErr := os.ReadFile(a.statePath)
	if stateReadErr != nil && !errors.Is(stateReadErr, os.ErrNotExist) {
		return fmt.Errorf("read current agent state: %w", stateReadErr)
	}
	prevStateExists := stateReadErr == nil
	rollbackState := func() error {
		if !prevStateExists {
			if err := os.Remove(a.statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove failed agent state: %w", err)
			}
			return nil
		}
		if err := writeAtomic(a.statePath, prevState, 0o600); err != nil {
			return fmt.Errorf("restore previous agent state: %w", err)
		}
		return nil
	}

	var updates []DriverScriptUpdate
	winpeRollback := func() error { return nil }
	if a.WinPE != nil {
		var err error
		updates, winpeRollback, err = a.WinPE.apply(ctx, c.WinPEAttempts(), c.EffectiveWinPERetry(), c.EffectiveWinPEExitAction(), c.ServerIP)
		if err != nil {
			return err
		}
	}
	autoexecRollback := func() error { return nil }
	if a.Autoexec != nil {
		var err error
		autoexecRollback, err = a.Autoexec.sync(c)
		if err != nil {
			return errors.Join(err, winpeRollback())
		}
	}

	clientAccessChanged := c.EffectiveClientAccess() != a.current.EffectiveClientAccess() ||
		!reflect.DeepEqual(c.EffectiveAllowedSubnets(), a.current.EffectiveAllowedSubnets())
	winpeChanged := c.EffectiveWinPETimeout() != a.current.EffectiveWinPETimeout() ||
		c.EffectiveWinPERetry() != a.current.EffectiveWinPERetry() ||
		c.EffectiveWinPEExitAction() != a.current.EffectiveWinPEExitAction()
	natChanged := c.NATEnabled != a.current.NATEnabled ||
		c.NATInterface != a.current.NATInterface ||
		c.Mode != a.current.Mode ||
		c.Interface != a.current.Interface ||
		c.Subnet != a.current.Subnet
	afterInstallChanged := c.EffectiveAfterInstallServerMode() != a.current.EffectiveAfterInstallServerMode() ||
		c.EffectiveAfterInstallPause() != a.current.EffectiveAfterInstallPause() ||
		c.EffectiveAfterInstallLocalBootWindow() != a.current.EffectiveAfterInstallLocalBootWindow() ||
		c.AfterInstallClientUEFIFirst != a.current.AfterInstallClientUEFIFirst ||
		c.AfterInstallReportDisabled != a.current.AfterInstallReportDisabled
	dnsmasqUnchanged := a.status.Applied && previousExists && string(previous) == content && (winpeChanged || clientAccessChanged || natChanged || afterInstallChanged)
	if !dnsmasqUnchanged {
		candidate, err := writeCandidate(a.configPath, []byte(content), 0o640)
		if err != nil {
			return errors.Join(err, autoexecRollback(), winpeRollback())
		}
		defer os.Remove(candidate)
		if err := a.runner.Test(ctx, candidate); err != nil {
			return errors.Join(fmt.Errorf("dnsmasq config test failed: %w", err), autoexecRollback(), winpeRollback())
		}
		if err := os.Rename(candidate, a.configPath); err != nil {
			return errors.Join(fmt.Errorf("activate dnsmasq config: %w", err), autoexecRollback(), winpeRollback())
		}
		if err := a.runner.Restart(ctx); err != nil {
			return errors.Join(fmt.Errorf("restart PXE dnsmasq: %w", err), a.rollback(ctx, previous, previousExists), autoexecRollback(), winpeRollback())
		}
	}
	state, err := json.Marshal(c)
	if err != nil {
		return errors.Join(err, a.rollback(ctx, previous, previousExists), autoexecRollback(), winpeRollback())
	}
	if err := writeAtomic(a.statePath, state, 0o600); err != nil {
		return errors.Join(fmt.Errorf("save agent state: %w", err), a.rollback(ctx, previous, previousExists), autoexecRollback(), winpeRollback())
	}
	if (!dnsmasqUnchanged || clientAccessChanged) && a.LocalSMB != nil {
		if err := a.LocalSMB.SyncPXENetwork(ctx); err != nil {
			return errors.Join(
				fmt.Errorf("sync samba for PXE network: %w", err),
				rollbackState(),
				a.rollback(ctx, previous, previousExists),
				autoexecRollback(),
				winpeRollback(),
			)
		}
	}
	if a.NAT != nil {
		if err := a.NAT.Sync(ctx, c); err != nil {
			var natRollbackErr error
			if a.status.Applied {
				natRollbackErr = a.NAT.Sync(ctx, a.current)
			}
			stateRollbackErr := rollbackState()
			var smbRollbackErr error
			if (!dnsmasqUnchanged || clientAccessChanged) && a.LocalSMB != nil {
				smbRollbackErr = a.LocalSMB.SyncPXENetwork(ctx)
			}
			return errors.Join(
				fmt.Errorf("sync PXE NAT: %w", err),
				natRollbackErr,
				stateRollbackErr,
				smbRollbackErr,
				a.rollback(ctx, previous, previousExists),
				autoexecRollback(),
				winpeRollback(),
			)
		}
	}
	a.status = Status{Applied: true, Mode: c.Mode, Interface: c.Interface}
	a.current = c
	a.lastDriverUpdates = updates
	return nil
}

func (a *Applier) rollback(ctx context.Context, previous []byte, exists bool) error {
	if !exists {
		if err := os.Remove(a.configPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove failed first config: %w", err)
		}
		return a.runner.Stop(ctx)
	}
	if err := writeAtomic(a.configPath, previous, 0o640); err != nil {
		return fmt.Errorf("restore previous config: %w", err)
	}
	return a.runner.Restart(ctx)
}

func writeAtomic(path string, content []byte, mode os.FileMode) error {
	tmp, err := writeCandidate(path, content, mode)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, path)
}

func writeCandidate(path string, content []byte, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".omb-candidate-*")
	if err != nil {
		return "", err
	}
	defer file.Close()
	if err := file.Chmod(mode); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	if _, err := file.Write(content); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	if err := file.Sync(); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	if err := file.Close(); err != nil {
		os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// UpdateBootDrivers replaces the complete snapshot, then asks dnsmasq to reread it.
func (a *Applier) UpdateBootDrivers(ctx context.Context, rules []network.BootDriverRule) error {
	content, err := network.RenderDHCPHosts(rules)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeAtomic(a.hostsPath, content, 0o644); err != nil {
		return fmt.Errorf("write DHCP hosts: %w", err)
	}
	if err := a.runner.Reload(ctx); err != nil {
		return fmt.Errorf("reload DHCP hosts: %w", err)
	}
	return nil
}
