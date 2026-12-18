package control

import (
	"fmt"

	"omb/internal/agent"
)

const (
	BootProfileWindowsISO     = "windows_iso"
	BootProfileWinPEISO       = "winpe_iso"
	BootProfileCustomWinPEISO = "custom_winpe_iso"
	BootProfileCustomWinPEWIM = "custom_winpe_wim"
	BootProfileWindowsWIM     = "windows_wim"
	BootProfileUbuntuBuiltin  = "ubuntu_builtin"
	BootProfileUbuntuISO      = "ubuntu_iso"
	BootProfileMemtestISO     = "memtest_iso"
	BootProfileLinuxISO       = "linux_iso"

	AfterInstallInherit = "inherit"
	AfterInstallOn      = "on"
	AfterInstallOff     = "off"
)

// BootProfile identifies a shared boot source, independent of menu entries.
// WindowsProfileID is zero for profiles without a Windows ISO; InstallImageID
// is non-zero for standalone windows_wim profiles; BootImageID is non-zero for
// standalone custom_winpe_wim profiles.
type BootProfile struct {
	ID               int64
	Kind             string
	Title            string
	WindowsProfileID int64
	BootImageID      int64
	InstallImageID   int64
	UbuntuSourceID   int64
	UbuntuStorageID  int64
	UbuntuPath       string
	UbuntuSHA256     string
	UbuntuState      string
	MemtestSourceID  int64
	MemtestStorageID int64
	MemtestPath      string
	MemtestSHA256    string
	MemtestVersion   string
	MemtestState     string
	LinuxSourceID    int64
	LinuxStorageID   int64
	LinuxPath        string
	LinuxSHA256      string
	LinuxFamily      string
	LinuxDistro      string
	LinuxVersion     string
	LinuxCodename    string
	LinuxArch        string
	LinuxEdition     string
	LinuxState       string
	LinuxError       string
	LinuxMeta        agent.LinuxSourceMeta
}

// Installation is a persistent choice using one shared profile. Zero optional
// IDs mean manual installation; a driver configuration includes its own XML.
// BootImageID and InstallImageID allow overriding or specifying Windows WIM
// components. AutoinstallID is Ubuntu-only; published menu items retain their
// own bindings.
type Installation struct {
	ID                 int64
	BootProfileID      int64
	Title              string
	Folder             string
	AnswerID           int64
	DriverConfigID     int64
	BootImageID        int64
	InstallImageID     int64
	AutoinstallID      int64
	AfterInstallServer string
	AfterInstallClient string
	OSDriversMode      string
	OSDriverPackIDs    []int64
	KernelCmdline      string
	LinuxAnswerID      int64
	LinuxRepoMode      string
	LinuxRepoSourceID  int64
	LinuxMirrorURL     string
}

// InstallationComponents freezes the optional components of a published entry.
// Its source is fixed by Installation.BootProfileID and never changes on edit.
type InstallationComponents struct {
	// Remember the entry's title/folder separately from menu-only overrides.
	Title           string  `json:"title"`
	Folder          string  `json:"folder"`
	AnswerID        int64   `json:"answer_id"`
	DriverConfigID  int64   `json:"driver_config_id"`
	BootImageID     int64   `json:"boot_image_id,omitempty"`
	InstallImageID  int64   `json:"install_image_id,omitempty"`
	AutoinstallID   int64   `json:"autoinstall_id"`
	OSDriversMode   string  `json:"os_drivers_mode,omitempty"`
	OSDriverPackIDs   []int64 `json:"os_driver_pack_ids,omitempty"`
	KernelCmdline     string  `json:"kernel_cmdline,omitempty"`
	LinuxAnswerID     int64   `json:"linux_answer_id,omitempty"`
	LinuxRepoMode     string  `json:"linux_repo_mode,omitempty"`
	LinuxRepoSourceID int64   `json:"linux_repo_source_id,omitempty"`
	LinuxMirrorURL    string  `json:"linux_mirror_url,omitempty"`
}

func installationComponents(item Installation) *InstallationComponents {
	mode := item.OSDriversMode
	if mode == "" {
		mode = OSDriversModeOff
	}
	var packIDs []int64
	if mode == OSDriversModeManual && len(item.OSDriverPackIDs) > 0 {
		packIDs = append([]int64(nil), item.OSDriverPackIDs...)
	}
	return &InstallationComponents{
		Title:           item.Title,
		Folder:          item.Folder,
		AnswerID:        item.AnswerID,
		DriverConfigID:  item.DriverConfigID,
		BootImageID:     item.BootImageID,
		InstallImageID:  item.InstallImageID,
		AutoinstallID:   item.AutoinstallID,
		OSDriversMode:   mode,
		OSDriverPackIDs:   packIDs,
		KernelCmdline:     item.KernelCmdline,
		LinuxAnswerID:     item.LinuxAnswerID,
		LinuxRepoMode:     item.LinuxRepoMode,
		LinuxRepoSourceID: item.LinuxRepoSourceID,
		LinuxMirrorURL:    item.LinuxMirrorURL,
	}
}
func (c *InstallationComponents) apply(item Installation) Installation {
	if c != nil {
		item.AnswerID, item.DriverConfigID, item.BootImageID, item.InstallImageID, item.AutoinstallID =
			c.AnswerID, c.DriverConfigID, c.BootImageID, c.InstallImageID, c.AutoinstallID
		if c.OSDriversMode != "" {
			item.OSDriversMode = c.OSDriversMode
		}
		item.OSDriverPackIDs = append([]int64(nil), c.OSDriverPackIDs...)
		item.KernelCmdline = c.KernelCmdline
		item.LinuxAnswerID = c.LinuxAnswerID
		item.LinuxRepoMode = c.LinuxRepoMode
		item.LinuxRepoSourceID = c.LinuxRepoSourceID
		item.LinuxMirrorURL = c.LinuxMirrorURL
	}
	return item
}
func sameInstallationComponents(a, b *InstallationComponents) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.AnswerID != b.AnswerID ||
		a.DriverConfigID != b.DriverConfigID ||
		a.BootImageID != b.BootImageID ||
		a.InstallImageID != b.InstallImageID ||
		a.AutoinstallID != b.AutoinstallID ||
		a.KernelCmdline != b.KernelCmdline ||
		a.LinuxAnswerID != b.LinuxAnswerID ||
		a.LinuxRepoMode != b.LinuxRepoMode ||
		a.LinuxRepoSourceID != b.LinuxRepoSourceID ||
		a.LinuxMirrorURL != b.LinuxMirrorURL {
		return false
	}
	am, bm := a.OSDriversMode, b.OSDriversMode
	if am == "" {
		am = OSDriversModeOff
	}
	if bm == "" {
		bm = OSDriversModeOff
	}
	if am != bm || len(a.OSDriverPackIDs) != len(b.OSDriverPackIDs) {
		return false
	}
	for i := range a.OSDriverPackIDs {
		if a.OSDriverPackIDs[i] != b.OSDriverPackIDs[i] {
			return false
		}
	}
	return true
}

// ValidateInstallation checks the type and ownership of the chosen components.
// Resource readiness is checked separately before creation and publication.
func ValidateInstallation(item Installation, profile BootProfile, answers []WindowsAnswerVariant, configs []DriverConfig, files []UbuntuAutoinstallSummary) error {
	if item.BootProfileID <= 0 || item.BootProfileID != profile.ID {
		return fmt.Errorf("invalid boot profile")
	}
	if !safeMenuText(item.Title, 80) || !isASCII(item.Title) || validateMenuFolder(item.Folder) != nil || !isASCII(item.Folder) {
		return fmt.Errorf("title and menu folder must be valid ASCII menu text")
	}
	if item.AutoinstallID < 0 {
		return fmt.Errorf("invalid Ubuntu Autoinstall file")
	}
	if item.BootImageID < 0 || item.InstallImageID < 0 {
		return fmt.Errorf("invalid Windows WIM image")
	}
	if item.AnswerID < 0 || item.DriverConfigID < 0 || (item.AnswerID > 0 && item.DriverConfigID > 0) {
		return fmt.Errorf("choose either an answer or a driver configuration")
	}
	if _, err := normalizeAfterInstallSetting(item.AfterInstallServer); err != nil {
		return err
	}
	if _, err := normalizeAfterInstallSetting(item.AfterInstallClient); err != nil {
		return err
	}
	switch profile.Kind {
	case BootProfileUbuntuBuiltin, BootProfileUbuntuISO:
		if profile.Kind == BootProfileUbuntuISO && (profile.UbuntuSourceID <= 0 || profile.UbuntuStorageID <= 0 || profile.UbuntuPath == "" || !ubuntuSourceDigest.MatchString(profile.UbuntuSHA256)) {
			return fmt.Errorf("Ubuntu source identity is invalid")
		}
		if item.AutoinstallID > 0 {
			validated := false
			for _, file := range files {
				if file.ID == item.AutoinstallID && file.State == "validated" {
					validated = true
					break
				}
			}
			if !validated {
				return fmt.Errorf("Ubuntu Autoinstall file is missing or not validated")
			}
		}
		if profile.WindowsProfileID != 0 || item.AnswerID != 0 || item.DriverConfigID != 0 || item.BootImageID != 0 || item.InstallImageID != 0 {
			return fmt.Errorf("Ubuntu does not support Windows options")
		}
	case BootProfileWindowsISO, BootProfileWinPEISO:
		if profile.Kind == BootProfileWinPEISO && (item.AnswerID != 0 || item.BootImageID != 0 || item.InstallImageID != 0) {
			return fmt.Errorf("service WinPE does not support installer answers or WIM overrides")
		}
		if item.AutoinstallID != 0 {
			return fmt.Errorf("Windows does not support Ubuntu Autoinstall files")
		}
		if profile.WindowsProfileID <= 0 {
			return fmt.Errorf("Windows boot profile has no ISO")
		}
		if item.AnswerID > 0 && !installationAnswerExists(item.AnswerID, answers) {
			return fmt.Errorf("answer scenario does not exist")
		}
		if item.DriverConfigID > 0 {
			for _, config := range configs {
				if config.ID == item.DriverConfigID && config.ProfileID == profile.WindowsProfileID {
					if profile.Kind == BootProfileWinPEISO && config.AnswerID != 0 {
						return fmt.Errorf("service WinPE driver configuration cannot contain installer answers")
					}
					if config.AnswerID > 0 && !installationAnswerExists(config.AnswerID, answers) {
						return fmt.Errorf("driver configuration answer scenario does not exist")
					}
					return nil
				}
			}
			return fmt.Errorf("driver configuration does not belong to the selected Windows profile")
		}
	case BootProfileWindowsWIM:
		if item.AutoinstallID != 0 {
			return fmt.Errorf("Windows does not support Ubuntu Autoinstall files")
		}
		if profile.InstallImageID <= 0 {
			return fmt.Errorf("Windows WIM boot profile has no install image")
		}
		if item.BootImageID <= 0 {
			return fmt.Errorf("standalone Windows WIM installation requires a boot.wim")
		}
		if item.InstallImageID <= 0 || item.InstallImageID != profile.InstallImageID {
			return fmt.Errorf("standalone Windows WIM installation requires matching install_image_id")
		}
		if item.AnswerID > 0 && !installationAnswerExists(item.AnswerID, answers) {
			return fmt.Errorf("answer scenario does not exist")
		}
		if item.DriverConfigID > 0 {
			for _, config := range configs {
				if config.ID == item.DriverConfigID {
					if config.AnswerID > 0 && !installationAnswerExists(config.AnswerID, answers) {
						return fmt.Errorf("driver configuration answer scenario does not exist")
					}
					return nil
				}
			}
			return fmt.Errorf("driver configuration does not exist")
		}
	case BootProfileCustomWinPEISO:
		if item.AutoinstallID != 0 || item.AnswerID != 0 || item.DriverConfigID != 0 || item.BootImageID != 0 || item.InstallImageID != 0 {
			return fmt.Errorf("custom WinPE ISO boots as-is and does not support answers, drivers, or WIM overrides")
		}
		if profile.WindowsProfileID <= 0 {
			return fmt.Errorf("custom WinPE boot profile has no ISO")
		}
	case BootProfileCustomWinPEWIM:
		if item.AutoinstallID != 0 || item.AnswerID != 0 || item.DriverConfigID != 0 || item.InstallImageID != 0 {
			return fmt.Errorf("custom WinPE WIM boots as-is and does not support answers, drivers, or install.wim")
		}
		if profile.BootImageID <= 0 {
			return fmt.Errorf("custom WinPE boot profile has no boot.wim")
		}
		if item.BootImageID > 0 && item.BootImageID != profile.BootImageID {
			return fmt.Errorf("custom WinPE WIM installation requires matching boot_image_id")
		}
	case BootProfileMemtestISO:
		if profile.MemtestSourceID <= 0 || profile.MemtestStorageID <= 0 || profile.MemtestPath == "" || !ubuntuSourceDigest.MatchString(profile.MemtestSHA256) {
			return fmt.Errorf("Memtest86+ source identity is invalid")
		}
		if item.AutoinstallID != 0 || item.AnswerID != 0 || item.DriverConfigID != 0 || item.BootImageID != 0 || item.InstallImageID != 0 {
			return fmt.Errorf("Memtest86+ does not support answers, drivers, or WIM options")
		}
		if item.OSDriversMode != "" && item.OSDriversMode != OSDriversModeOff {
			return fmt.Errorf("Memtest86+ does not support OS drivers")
		}
		if _, err := ValidateMemtestCmdline(item.KernelCmdline); err != nil {
			return err
		}
	case BootProfileLinuxISO:
		if profile.LinuxSourceID <= 0 || profile.LinuxStorageID <= 0 || profile.LinuxPath == "" || !ubuntuSourceDigest.MatchString(profile.LinuxSHA256) {
			return fmt.Errorf("Linux ISO source identity is invalid")
		}
		if !IsLinuxBootableFamily(profile.LinuxFamily) {
			return fmt.Errorf("Linux boot source must be a bootable netboot or Live image")
		}
		if item.AutoinstallID != 0 || item.AnswerID != 0 || item.DriverConfigID != 0 || item.BootImageID != 0 || item.InstallImageID != 0 {
			return fmt.Errorf("Linux ISO does not support Windows or Ubuntu Autoinstall options")
		}
		if item.OSDriversMode != "" && item.OSDriversMode != OSDriversModeOff {
			return fmt.Errorf("Linux ISO does not support Windows OS drivers")
		}
		if IsLinuxLiveFamily(profile.LinuxFamily) {
			if item.LinuxAnswerID != 0 || item.LinuxRepoSourceID != 0 {
				return fmt.Errorf("service Live Linux does not support answer scripts or apt repository ISOs")
			}
		} else if IsLinuxSelfHostedRepoFamily(profile.LinuxFamily) {
			mode := item.LinuxRepoMode
			if mode == "" {
				mode = "iso"
			}
			switch mode {
			case "iso":
			case "mirror":
				if _, err := ValidateLinuxMirrorURL(item.LinuxMirrorURL); err != nil {
					return err
				}
			case "none":
			default:
				return fmt.Errorf("invalid Linux repository mode %q", mode)
			}
		} else {
			mode := item.LinuxRepoMode
			if mode == "" {
				mode = "mirror"
			}
			switch mode {
			case "iso":
				if item.LinuxRepoSourceID <= 0 {
					return fmt.Errorf("choose a local Debian repository ISO")
				}
			case "mirror":
				if _, err := ValidateLinuxMirrorURL(item.LinuxMirrorURL); err != nil {
					return err
				}
			case "none":
			default:
				return fmt.Errorf("invalid Linux repository mode %q", mode)
			}
		}
		if _, err := ValidateLinuxCmdline(item.KernelCmdline); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported boot profile kind %q", profile.Kind)
	}
	return nil
}

func installationAnswerExists(id int64, answers []WindowsAnswerVariant) bool {
	for _, answer := range answers {
		if answer.ID == id {
			return true
		}
	}
	return false
}

func isISOBootKind(kind string) bool {
	return kind == BootProfileWindowsISO || kind == BootProfileWinPEISO || kind == BootProfileCustomWinPEISO
}

func isCustomWinPEKind(kind string) bool {
	return kind == BootProfileCustomWinPEISO || kind == BootProfileCustomWinPEWIM
}

func isWindowsBootKind(kind string) bool {
	return kind == BootProfileWindowsISO || kind == BootProfileWinPEISO || kind == BootProfileCustomWinPEISO || kind == BootProfileCustomWinPEWIM || kind == BootProfileWindowsWIM
}
