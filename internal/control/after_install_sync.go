package control

import (
	"context"
	"fmt"
	"strings"

	"omb/internal/boot"
	"omb/internal/network"
)

func normalizeAfterInstallSetting(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "", AfterInstallInherit:
		return AfterInstallInherit, nil
	case AfterInstallOn:
		return AfterInstallOn, nil
	case AfterInstallOff:
		return AfterInstallOff, nil
	default:
		return "", fmt.Errorf("invalid after-install setting %q", raw)
	}
}

func installationHasWindowsAnswer(item Installation, configs []DriverConfig) bool {
	if item.AnswerID > 0 {
		return true
	}
	if item.DriverConfigID > 0 {
		for _, cfg := range configs {
			if cfg.ID == item.DriverConfigID && cfg.AnswerID > 0 {
				return true
			}
		}
	}
	return false
}

// normalizeInstallationAfterInstall ensures stored server/client overrides are
// canonical and disables inapplicable overrides (service WinPE; Windows without
// an answer file cannot receive client-side XML injection).
func normalizeInstallationAfterInstall(item Installation, profile BootProfile, configs []DriverConfig) Installation {
	srv, err := normalizeAfterInstallSetting(item.AfterInstallServer)
	if err != nil {
		srv = AfterInstallInherit
	}
	cli, err := normalizeAfterInstallSetting(item.AfterInstallClient)
	if err != nil {
		cli = AfterInstallInherit
	}
	if profile.Kind == BootProfileWinPEISO || isCustomWinPEKind(profile.Kind) || profile.Kind == BootProfileMemtestISO || (profile.Kind == BootProfileLinuxISO && IsLinuxLiveFamily(profile.LinuxFamily)) {
		item.AfterInstallServer = AfterInstallInherit
		item.AfterInstallClient = AfterInstallInherit
		return item
	}
	if (profile.Kind == BootProfileWindowsISO || profile.Kind == BootProfileWindowsWIM) && !installationHasWindowsAnswer(item, configs) {
		cli = AfterInstallInherit
	}
	item.AfterInstallServer = srv
	item.AfterInstallClient = cli
	return item
}

func buildAfterInstallPolicy(cfg network.Config, installations []Installation, profiles []BootProfile) boot.AfterInstallPolicy {
	profileKind := make(map[int64]string, len(profiles))
	profileLinuxFamily := make(map[int64]string, len(profiles))
	for _, p := range profiles {
		profileKind[p.ID] = p.Kind
		profileLinuxFamily[p.ID] = p.LinuxFamily
	}
	pol := boot.AfterInstallPolicy{
		ServerMode:             cfg.EffectiveAfterInstallServerMode(),
		PauseSeconds:           cfg.EffectiveAfterInstallPause(),
		LocalBootWindowMinutes: cfg.EffectiveAfterInstallLocalBootWindow(),
		ClientUEFIFirst:        cfg.AfterInstallClientUEFIFirst,
		ReportDisabled:         cfg.AfterInstallReportDisabled,
	}
	if len(installations) > 0 {
		pol.Installations = make(map[int64]boot.AfterInstallInstallationPolicy, len(installations))
		for _, inst := range installations {
			srv, err := normalizeAfterInstallSetting(inst.AfterInstallServer)
			if err != nil {
				srv = AfterInstallInherit
			}
			cli, err := normalizeAfterInstallSetting(inst.AfterInstallClient)
			if err != nil {
				cli = AfterInstallInherit
			}
			pol.Installations[inst.ID] = boot.AfterInstallInstallationPolicy{
				ID:        inst.ID,
				Title:     inst.Title,
				IsService: profileKind[inst.BootProfileID] == BootProfileWinPEISO || isCustomWinPEKind(profileKind[inst.BootProfileID]) || profileKind[inst.BootProfileID] == BootProfileMemtestISO || (profileKind[inst.BootProfileID] == BootProfileLinuxISO && IsLinuxLiveFamily(profileLinuxFamily[inst.BootProfileID])),
				Server:    srv,
				Client:    cli,
			}
		}
	}
	return pol
}

func (s *Server) currentAfterInstallPolicy(ctx context.Context) (boot.AfterInstallPolicy, network.Config, error) {
	var cfg network.Config
	if s.Agent != nil {
		loaded, err := s.Agent.Config(ctx)
		if err != nil {
			return boot.AfterInstallPolicy{}, network.Config{}, fmt.Errorf("read network config: %w", err)
		}
		cfg = loaded
	}
	var installs []Installation
	var profiles []BootProfile
	if s.Store != nil {
		var err error
		installs, err = s.Store.Installations(ctx)
		if err != nil {
			return boot.AfterInstallPolicy{}, cfg, fmt.Errorf("read installations: %w", err)
		}
		profiles, err = s.Store.BootProfiles(ctx)
		if err != nil {
			return boot.AfterInstallPolicy{}, cfg, fmt.Errorf("read boot profiles: %w", err)
		}
	}
	return buildAfterInstallPolicy(cfg, installs, profiles), cfg, nil
}

// SyncBootAfterInstall pushes the active global + per-installation after-install
// policy to omb-boot.
func (s *Server) SyncBootAfterInstall(ctx context.Context) error {
	if s.Boot == nil {
		return nil
	}
	pol, _, err := s.currentAfterInstallPolicy(ctx)
	if err != nil {
		return err
	}
	return s.Boot.SetAfterInstallPolicy(ctx, pol)
}
