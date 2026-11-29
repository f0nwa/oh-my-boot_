package unattend

import (
	"errors"
	"strings"
	"testing"
)

func TestWifiSSIDEscapingInSpecializeScript(t *testing.T) {
	d, err := LoadData()
	if err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	cfg.WifiSettings = ParameterizedWifiSettings{
		Name:                 `Corp"$env:PATH` + "`calc'net",
		Authentication:       "Open",
		ConnectAutomatically: true,
	}
	doc, err := Generate(d, cfg)
	if err != nil {
		t.Fatalf("Generate with special SSID failed: %v", err)
	}
	out := string(Serialize(doc))
	if strings.Contains(out, `name="Corp"$env:PATH`) {
		t.Fatalf("SSID was interpolated unsafely into double-quoted PowerShell string:\n%s", out)
	}
	if !strings.Contains(out, `('name=' + 'Corp"$env:PATH`+"`calc''net')") {
		t.Fatalf("expected single-quoted PowerShell escaping for special SSID, got:\n%s", out)
	}
}

func TestValidateConfigRejectsUnsafeColorsImportedScriptsAndComponentXPath(t *testing.T) {
	d, err := LoadData()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("invalid AccentColor", func(t *testing.T) {
		cfg := Default()
		cfg.ColorSettings = CustomColorSettings{
			SystemTheme: "Dark",
			AppsTheme:   "Dark",
			AccentColor: "#000000'; Start-Process calc; '",
		}
		_, err := Generate(d, cfg)
		var ce *ConfigurationError
		if !errors.As(err, &ce) {
			t.Fatalf("expected ConfigurationError for AccentColor, got %v", err)
		}
	})

	t.Run("invalid SolidWallpaperSettings Color", func(t *testing.T) {
		cfg := Default()
		cfg.WallpaperSettings = SolidWallpaperSettings{Color: "not-a-color'"}
		_, err := Generate(d, cfg)
		var ce *ConfigurationError
		if !errors.As(err, &ce) {
			t.Fatalf("expected ConfigurationError for SolidWallpaperSettings.Color, got %v", err)
		}
	})

	t.Run("invalid ImportedScript Name", func(t *testing.T) {
		cfg := Default()
		cfg.ImportedScripts = []ImportedScript{{
			Name:    "bad'script.ps1",
			Phase:   "System",
			Content: "Write-Host ok",
		}}
		_, err := Generate(d, cfg)
		var ce *ConfigurationError
		if !errors.As(err, &ce) {
			t.Fatalf("expected ConfigurationError for ImportedScript.Name, got %v", err)
		}
	})

	t.Run("invalid ComponentSetting Pass and Component", func(t *testing.T) {
		cfg := Default()
		cfg.Components = []ComponentSetting{{
			Key:   ComponentAndPass{Pass: "specialize']", Component: "Microsoft-Windows-Shell-Setup"},
			Value: "<ComputerName>PC</ComputerName>",
		}}
		_, err := Generate(d, cfg)
		var ce *ConfigurationError
		if !errors.As(err, &ce) {
			t.Fatalf("expected ConfigurationError for ComponentSetting Pass, got %v", err)
		}

		cfg2 := Default()
		cfg2.Components = []ComponentSetting{{
			Key:   ComponentAndPass{Pass: "specialize", Component: "Bad'Component"},
			Value: "<ComputerName>PC</ComputerName>",
		}}
		_, err = Generate(d, cfg2)
		if !errors.As(err, &ce) {
			t.Fatalf("expected ConfigurationError for ComponentSetting Component, got %v", err)
		}
	})
}
