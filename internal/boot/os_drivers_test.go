package boot

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestMatchOSDriverPacksAutoAndManual(t *testing.T) {
	policy := OSDriversPolicy{
		Packs: []OSDriverPackPolicy{
			{ID: 1, Slug: "_common", IsCommon: true},
			{ID: 2, Slug: "ThinkPad_T14_Gen4", ModelPatterns: []string{"21HD*", "ThinkPad T14 Gen 4"}},
			{ID: 3, Slug: "Dell_Latitude_5440", ModelPatterns: []string{"Latitude 5440", "*5440*"}},
		},
		Installations: map[int64]OSDriversInstallationPolicy{
			10: {ID: 10, Mode: OSDriversModeAuto},
			11: {ID: 11, Mode: OSDriversModeManual, PackIDs: []int64{3, 1}},
			12: {ID: 12, Mode: OSDriversModeOff},
		},
	}

	// Auto mode matches _common + ThinkPad by prefix wildcard (case-insensitive).
	got := MatchOSDriverPacks(policy, 10, "LENOVO", "21hd0012ru")
	if strings.Join(got, ",") != "_common,ThinkPad_T14_Gen4" {
		t.Fatalf("auto match Lenovo = %v, want [_common ThinkPad_T14_Gen4]", got)
	}

	// Auto mode matches Lenovo ThinkPad by SMBIOS Type 1 version when product is MTM code.
	got = MatchOSDriverPacks(policy, 10, "LENOVO", "21HM002CRT", "ThinkPad T14 Gen 4")
	if strings.Join(got, ",") != "_common,ThinkPad_T14_Gen4" {
		t.Fatalf("auto match Lenovo by SMBIOS version = %v, want [_common ThinkPad_T14_Gen4]", got)
	}

	// Unknown model in auto mode still gets _common.
	got = MatchOSDriverPacks(policy, 10, "QEMU", "Standard PC")
	if strings.Join(got, ",") != "_common" {
		t.Fatalf("auto match unknown = %v, want [_common]", got)
	}

	// Manual mode returns selected packs with _common first.
	got = MatchOSDriverPacks(policy, 11, "LENOVO", "21HD0012RU")
	if strings.Join(got, ",") != "_common,Dell_Latitude_5440" {
		t.Fatalf("manual match = %v, want [_common Dell_Latitude_5440]", got)
	}

	// Off mode returns nothing.
	if got := MatchOSDriverPacks(policy, 12, "LENOVO", "21HD0012RU"); len(got) != 0 {
		t.Fatalf("off mode = %v, want empty", got)
	}
}

func TestInjectWindowsOSDriverPaths(t *testing.T) {
	paths := []string{`Y:\os-drivers\_common`, `Y:\os-drivers\ThinkPad_T14_Gen4`}

	// 1. Empty XML -> minimal valid unattend.xml.
	minimal := injectWindowsOSDriverPaths(nil, paths)
	if err := xml.Unmarshal(minimal, new(any)); err != nil {
		t.Fatalf("minimal XML invalid: %v\n%s", err, minimal)
	}
	if !strings.Contains(string(minimal), `pass="offlineServicing"`) || !strings.Contains(string(minimal), `Y:\os-drivers\ThinkPad_T14_Gen4`) {
		t.Fatalf("minimal XML missing expected content:\n%s", minimal)
	}

	// 2. Existing unattend without offlineServicing pass.
	base := []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="windowsPE">
    <component name="Microsoft-Windows-Setup" processorArchitecture="amd64"/>
  </settings>
</unattend>`)
	injected := injectWindowsOSDriverPaths(base, paths)
	if err := xml.Unmarshal(injected, new(any)); err != nil {
		t.Fatalf("injected XML invalid: %v\n%s", err, injected)
	}
	if !strings.Contains(string(injected), `Microsoft-Windows-PnpCustomizationsNonWinPE`) || !strings.Contains(string(injected), `wcm:keyValue="omb-2"`) {
		t.Fatalf("injected XML missing expected driver paths:\n%s", injected)
	}

	// 3. Existing offlineServicing + PnpCustomizationsNonWinPE + DriverPaths merges cleanly.
	existing := []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">
  <settings pass="offlineServicing">
    <component name="Microsoft-Windows-PnpCustomizationsNonWinPE" processorArchitecture="amd64">
      <DriverPaths>
        <PathAndCredentials wcm:action="add" wcm:keyValue="1">
          <Path>C:\CustomDrivers</Path>
        </PathAndCredentials>
      </DriverPaths>
    </component>
  </settings>
</unattend>`)
	merged := injectWindowsOSDriverPaths(existing, paths)
	if err := xml.Unmarshal(merged, new(any)); err != nil {
		t.Fatalf("merged XML invalid: %v\n%s", err, merged)
	}
	s := string(merged)
	if !strings.Contains(s, `C:\CustomDrivers`) || !strings.Contains(s, `Y:\os-drivers\_common`) || strings.Count(s, "<DriverPaths>") != 1 {
		t.Fatalf("merged XML did not preserve and merge DriverPaths:\n%s", s)
	}
}
