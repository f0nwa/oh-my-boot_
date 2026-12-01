package network

import "testing"

func TestConfigAfterInstallDefaultsAndValidation(t *testing.T) {
	base := Config{
		Mode: "proxy", Interface: "eth0", ServerIP: "10.30.0.10",
		Subnet: "10.30.0.0/24", BootURL: "http://10.30.0.10/boot/menu.ipxe", TFTPRoot: "/srv/omb/tftp",
	}
	if got := base.EffectiveAfterInstallServerMode(); got != AfterInstallServerPause {
		t.Fatalf("default mode = %q, want %q", got, AfterInstallServerPause)
	}
	if got := base.EffectiveAfterInstallPause(); got != DefaultAfterInstallPauseSeconds {
		t.Fatalf("default pause = %d, want %d", got, DefaultAfterInstallPauseSeconds)
	}
	if err := Validate(base); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	for _, bad := range []Config{
		func() Config { c := base; c.AfterInstallServerMode = "auto"; return c }(),
		func() Config { c := base; c.AfterInstallPauseSeconds = -1; return c }(),
		func() Config { c := base; c.AfterInstallPauseSeconds = 31; return c }(),
	} {
		if err := Validate(bad); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
	okCfg := base
	okCfg.AfterInstallServerMode = AfterInstallServerDisk
	okCfg.AfterInstallPauseSeconds = 10
	okCfg.AfterInstallClientUEFIFirst = true
	if err := Validate(okCfg); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestLocalBootWindowDefaultsAndValidation(t *testing.T) {
	for _, tt := range []struct {
		input int
		want  int
		valid bool
	}{
		{0, 60, true}, {5, 5, true}, {1440, 1440, true},
		{4, 0, false}, {1441, 0, false}, {-1, 0, false},
	} {
		c := Config{AfterInstallLocalBootWindowMinutes: tt.input}
		if err := validateAfterInstall(c); (err == nil) != tt.valid {
			t.Errorf("validate window %d: %v, want valid=%v", tt.input, err, tt.valid)
		}
		if tt.valid && c.EffectiveAfterInstallLocalBootWindow() != tt.want {
			t.Errorf("effective window for %d = %d, want %d", tt.input, c.EffectiveAfterInstallLocalBootWindow(), tt.want)
		}
	}
}
