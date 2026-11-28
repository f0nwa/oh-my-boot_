package network

import "fmt"

const (
	AfterInstallServerMenu  = "menu"
	AfterInstallServerPause = "pause"
	AfterInstallServerDisk  = "disk"

	DefaultAfterInstallPauseSeconds = 3
	minAfterInstallPauseSeconds     = 1
	maxAfterInstallPauseSeconds     = 30
)

// EffectiveAfterInstallServerMode returns how omb-boot handles marked machines
// on subsequent network boots, defaulting to AfterInstallServerPause ("pause").
func (c Config) EffectiveAfterInstallServerMode() string {
	switch c.AfterInstallServerMode {
	case AfterInstallServerMenu:
		return AfterInstallServerMenu
	case AfterInstallServerDisk:
		return AfterInstallServerDisk
	default:
		return AfterInstallServerPause
	}
}

// EffectiveAfterInstallPause returns the pause duration in seconds before
// booting from local disk in pause mode, defaulting to 3 seconds.
func (c Config) EffectiveAfterInstallPause() int {
	if c.AfterInstallPauseSeconds == 0 {
		return DefaultAfterInstallPauseSeconds
	}
	return c.AfterInstallPauseSeconds
}

func validateAfterInstall(c Config) error {
	switch c.AfterInstallServerMode {
	case "", AfterInstallServerMenu, AfterInstallServerPause, AfterInstallServerDisk:
	default:
		return fmt.Errorf("after-install server mode must be menu, pause, or disk")
	}
	if c.AfterInstallPauseSeconds != 0 && (c.AfterInstallPauseSeconds < minAfterInstallPauseSeconds || c.AfterInstallPauseSeconds > maxAfterInstallPauseSeconds) {
		return fmt.Errorf("after-install pause must be between %d and %d seconds", minAfterInstallPauseSeconds, maxAfterInstallPauseSeconds)
	}
	return nil
}
