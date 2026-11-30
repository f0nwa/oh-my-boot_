package network

import "fmt"

const (
	AfterInstallServerMenu  = "menu"
	AfterInstallServerPause = "pause"
	AfterInstallServerDisk  = "disk"

	DefaultAfterInstallPauseSeconds = 3
	minAfterInstallPauseSeconds     = 1
	maxAfterInstallPauseSeconds     = 30

	DefaultAfterInstallLocalBootWindowMinutes = 60
	minAfterInstallLocalBootWindowMinutes     = 5
	maxAfterInstallLocalBootWindowMinutes     = 1440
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

// EffectiveAfterInstallLocalBootWindow returns the lifetime of a menu-choice
// mark in minutes.
func (c Config) EffectiveAfterInstallLocalBootWindow() int {
	if c.AfterInstallLocalBootWindowMinutes == 0 {
		return DefaultAfterInstallLocalBootWindowMinutes
	}
	return c.AfterInstallLocalBootWindowMinutes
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
	window := c.EffectiveAfterInstallLocalBootWindow()
	if window < minAfterInstallLocalBootWindowMinutes || window > maxAfterInstallLocalBootWindowMinutes {
		return fmt.Errorf("local boot window must be between %d and %d minutes", minAfterInstallLocalBootWindowMinutes, maxAfterInstallLocalBootWindowMinutes)
	}
	return nil
}
