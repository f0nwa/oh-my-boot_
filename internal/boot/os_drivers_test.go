package boot

import (
	"bytes"
	"encoding/xml"
	"html"
	"io"
	"os"
	"path/filepath"
	"strconv"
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

	// 4. Self-closing <settings pass="offlineServicing" /> is expanded cleanly (no duplicate pass).
	selfClosing := []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="offlineServicing" />
  <settings pass="windowsPE"></settings>
</unattend>`)
	expanded := injectWindowsOSDriverPaths(selfClosing, paths)
	if err := xml.Unmarshal(expanded, new(any)); err != nil {
		t.Fatalf("self-closing expanded XML invalid: %v\n%s", err, expanded)
	}
	if strings.Count(string(expanded), `pass="offlineServicing"`) != 1 || !strings.Contains(string(expanded), `Y:\os-drivers\ThinkPad_T14_Gen4`) {
		t.Fatalf("self-closing offlineServicing did not expand cleanly:\n%s", expanded)
	}
}

func TestInjectPECmdOSDriversOnGoldenFiles(t *testing.T) {
	longSlug := strings.Repeat("a", 120)
	paths := []string{`Y:\os-drivers\_common`, `Y:\os-drivers\Lenovo_E14_intel`, `Y:\os-drivers\` + longSlug}

	matches, err := filepath.Glob(filepath.Join("..", "unattend", "testdata", "golden", "pe-*.xml"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("expected pe-*.xml golden files, got %v (err=%v)", matches, err)
	}

	for _, file := range matches {
		baseName := filepath.Base(file)
		t.Run(baseName, func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("read %s: %v", file, err)
			}
			// Empty paths must leave XML byte-for-byte untouched.
			if unchanged := injectWindowsOSDriverPaths(raw, nil); !bytes.Equal(unchanged, raw) {
				t.Fatalf("empty driver paths modified %s", baseName)
			}

			out := injectWindowsOSDriverPathsWithReport(raw, paths, "198.51.100.10:8080", "aa:bb:cc:dd:ee:ff")
			if err := xml.Unmarshal(out, new(any)); err != nil {
				t.Fatalf("injected %s is not valid XML: %v", baseName, err)
			}

			// Idempotent on second pe.cmd injection pass.
			if out2 := injectPECmdOSDrivers(out, []OSDriverTarget{{Path: paths[0], Label: "_common", Recurse: true}}, "198.51.100.10:8080", "aa:bb:cc:dd:ee:ff"); !bytes.Equal(out2, out) {
				t.Fatalf("injectPECmdOSDrivers is not idempotent on %s", baseName)
			}

			s := string(out)
			if !strings.Contains(s, `Microsoft-Windows-PnpCustomizationsNonWinPE`) {
				t.Fatalf("%s missing offlineServicing DriverPaths", baseName)
			}
			if !strings.Contains(s, `X:\pe.cmd`) {
				// Non-pe.cmd golden file (e.g. pe-default-firmware-nobypass.xml) must NOT get X:\omb-drv.cmd.
				if strings.Contains(s, `X:\omb-drv.cmd`) {
					t.Fatalf("non-pe.cmd file %s unexpectedly got X:\\omb-drv.cmd", baseName)
				}
				return
			}

			// Verify all <Path> values in the entire XML stay below Windows Setup's 259-char MAX_PATH limit,
			// and verify sequential <Order> and command ordering inside windowsPE.
			dec := xml.NewDecoder(bytes.NewReader(out))
			var (
				inWindowsPE bool
				inRunSync   bool
				peOrders    []int
				pePaths     []string
			)
			for {
				tok, err := dec.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("xml decode %s: %v", baseName, err)
				}
				switch v := tok.(type) {
				case xml.StartElement:
					if v.Name.Local == "settings" {
						inWindowsPE = false
						for _, attr := range v.Attr {
							if attr.Name.Local == "pass" && attr.Value == "windowsPE" {
								inWindowsPE = true
							}
						}
					} else if inWindowsPE && v.Name.Local == "RunSynchronous" {
						inRunSync = true
					} else if v.Name.Local == "Path" {
						var text string
						if err := dec.DecodeElement(&text, &v); err != nil {
							t.Fatalf("decode Path: %v", err)
						}
						if len(text) >= 259 {
							t.Fatalf("%s has <Path> length %d (>= 259): %q", baseName, len(text), text)
						}
						if inRunSync {
							pePaths = append(pePaths, text)
						}
					} else if inRunSync && v.Name.Local == "Order" {
						var text string
						if err := dec.DecodeElement(&text, &v); err != nil {
							t.Fatalf("decode Order: %v", err)
						}
						n, err := strconv.Atoi(strings.TrimSpace(text))
						if err != nil {
							t.Fatalf("invalid Order %q: %v", text, err)
						}
						peOrders = append(peOrders, n)
					}
				case xml.EndElement:
					if v.Name.Local == "RunSynchronous" {
						inRunSync = false
					} else if v.Name.Local == "settings" {
						inWindowsPE = false
					}
				}
			}

			for i, ord := range peOrders {
				if ord != i+1 {
					t.Fatalf("%s windowsPE orders not sequential at index %d: got %v", baseName, i, peOrders)
				}
			}

			callIdx, rebootIdx, setupIdx, execIdx := -1, -1, -1, -1
			joined := strings.Join(pePaths, "\n")
			for i, p := range pePaths {
				if strings.Contains(p, `echo:call X:\omb-drv.cmd`) && callIdx < 0 {
					callIdx = i
				}
				if (strings.Contains(p, `echo:wpeutil.exe reboot`) || strings.Contains(p, `echo:wpeutil reboot`)) && rebootIdx < 0 {
					rebootIdx = i
				}
				if strings.Contains(p, `>X:\omb-drv.cmd echo:@echo off`) && setupIdx < 0 {
					setupIdx = i
				}
				if strings.EqualFold(strings.TrimSpace(p), `cmd.exe /c "X:\pe.cmd"`) && execIdx < 0 {
					execIdx = i
				}
			}
			if callIdx < 0 || rebootIdx < 0 || callIdx >= rebootIdx {
				t.Fatalf("%s expected call X:\\omb-drv.cmd (%d) before wpeutil.exe reboot (%d)", baseName, callIdx, rebootIdx)
			}
			if setupIdx < 0 || execIdx < 0 || setupIdx >= execIdx {
				t.Fatalf("%s expected X:\\omb-drv.cmd setup (%d) before X:\\pe.cmd exec (%d)", baseName, setupIdx, execIdx)
			}
			for _, want := range []string{
				`>X:\omb-ping.vbs echo:On Error Resume Next`,
				`WinHttp.WinHttpRequest.5.1`,
				`MSXML2.ServerXMLHTTP`,
				`cscript.exe //nologo //b X:\omb-ping.vbs`,
				`>>X:\omb-drv.cmd echo:chcp 65001 ^>nul 2^>^&1`,
				`set ^"OMB_R=Y:\os-drivers^"`,
				`call :add ^"_common^"`,
				`call :add ^"Lenovo_E14_intel^"`,
				`set ^"OMB_URL=http://198.51.100.10:8080/boot/os-drivers-report?mac=aa:bb:cc:dd:ee:ff^"`,
				`dism.exe /Add-Driver /Image:W:\ /Driver:^"^%OMB_P^%^" ^%OMB_REC^% ^>^>W:\Windows\Panther\omb-drivers.log 2^>^&1`,
			} {
				if !strings.Contains(joined, want) {
					t.Fatalf("%s missing %q in windowsPE paths", baseName, want)
				}
			}
			if strings.Contains(joined, `curl.exe`) {
				t.Fatalf("%s must not rely on curl.exe in WinPE", baseName)
			}
		})
	}
}

func TestParseOSDriversLog(t *testing.T) {
	log := strings.Join([]string{
		`[OMB] Adding drivers: Y:\os-drivers\_common`,
		`The operation completed successfully.`,
		`[OMB] Exit code: 0`,
		`[OMB] Adding drivers: Y:\os-drivers\Lenovo_E14_intel`,
		`Error: 2`,
		`[OMB] Exit code: 2`,
		`[OMB] Missing folder: Y:\os-drivers\Missing_Pack`,
	}, "\n")
	runs := parseOSDriversLog(log)
	if len(runs) != 3 {
		t.Fatalf("expected 3 runs, got %+v", runs)
	}
	if runs[0].Pack != "_common" || runs[0].Status != "ok" || runs[0].ExitCode != 0 {
		t.Fatalf("unexpected run 0: %+v", runs[0])
	}
	if runs[1].Pack != "Lenovo_E14_intel" || runs[1].Status != "error" || runs[1].ExitCode != 2 {
		t.Fatalf("unexpected run 1: %+v", runs[1])
	}
	if runs[2].Pack != "Missing_Pack" || runs[2].Status != "missing" || runs[2].ExitCode != 2 {
		t.Fatalf("unexpected run 2: %+v", runs[2])
	}
	detail := InstallReportDetail{OSDriverRuns: runs}
	if !detail.HasOSDriverErrors() {
		t.Fatal("expected HasOSDriverErrors() = true")
	}

	subLog := "[OMB] Adding drivers: Y:\\os-drivers\\t14\\chipset\n[OMB] Exit code: 0\n"
	subRuns := parseOSDriversLog(subLog)
	if len(subRuns) != 1 || subRuns[0].Pack != "t14/chipset" || subRuns[0].Status != "ok" {
		t.Fatalf("unexpected subfolder run: %+v", subRuns)
	}
}

func TestMatchOSDriverTargetsRespectsDisabledAndPartial(t *testing.T) {
	disabled := false
	enabled := true
	pol := OSDriversPolicy{
		Packs: []OSDriverPackPolicy{
			{ID: 1, Slug: "_common", IsCommon: true, Enabled: &disabled},
			{ID: 2, Slug: "qemu", ModelPatterns: []string{"*QEMU*"}, Enabled: &enabled},
			{ID: 3, Slug: "t14", ModelPatterns: []string{"*T14*"}, Enabled: &enabled, Partial: true, IncludeRoot: true, Subdirs: []string{"chipset", "lan"}},
			{ID: 4, Slug: "alloff", ModelPatterns: []string{"*T14*"}, Enabled: &enabled, Partial: true},
		},
		Installations: map[int64]OSDriversInstallationPolicy{
			10: {ID: 10, Mode: OSDriversModeAuto},
			11: {ID: 11, Mode: OSDriversModeManual, PackIDs: []int64{1, 2, 4}},
		},
	}

	// Auto mode for QEMU: disabled _common is skipped, enabled qemu is whole-pack recursive.
	gotAuto := MatchOSDriverTargets(pol, 10, "QEMU", "Standard PC")
	if len(gotAuto) != 1 || gotAuto[0].Path != `Y:\os-drivers\qemu` || gotAuto[0].Label != "qemu" || !gotAuto[0].Recurse {
		t.Fatalf("unexpected auto targets for qemu: %+v", gotAuto)
	}

	// Auto mode for T14: partial pack yields flat root + recursive enabled subdirs; all-disabled partial pack is skipped.
	gotT14 := MatchOSDriverTargets(pol, 10, "LENOVO", "ThinkPad T14 Gen 4")
	if len(gotT14) != 3 {
		t.Fatalf("expected 3 targets for T14, got %+v", gotT14)
	}
	if gotT14[0].Path != `Y:\os-drivers\t14` || gotT14[0].Label != "t14" || gotT14[0].Recurse {
		t.Fatalf("unexpected root target: %+v", gotT14[0])
	}
	if gotT14[1].Path != `Y:\os-drivers\t14\chipset` || gotT14[1].Label != "t14/chipset" || !gotT14[1].Recurse {
		t.Fatalf("unexpected subdir 1 target: %+v", gotT14[1])
	}
	if gotT14[2].Path != `Y:\os-drivers\t14\lan` || gotT14[2].Label != "t14/lan" || !gotT14[2].Recurse {
		t.Fatalf("unexpected subdir 2 target: %+v", gotT14[2])
	}

	// Manual mode: disabled pack (1) and all-subdirs-disabled pack (4) are both skipped; only pack 2 remains.
	gotManual := MatchOSDriverTargets(pol, 11, "", "")
	if len(gotManual) != 1 || gotManual[0].Label != "qemu" {
		t.Fatalf("unexpected manual targets: %+v", gotManual)
	}
}

func TestInjectWindowsOSDriverTargetsWithReport(t *testing.T) {
	baseXML := []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="windowsPE">
    <component name="Microsoft-Windows-Setup">
      <RunSynchronous>
        <RunSynchronousCommand wcm:action="add">
          <Order>1</Order>
          <Path>cmd.exe /c &gt;&gt;X:\pe.cmd (echo:dism /Apply-Image /ApplyDir:W:\ &amp; echo:wpeutil.exe reboot)</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>2</Order>
          <Path>cmd.exe /c "X:\pe.cmd"</Path>
        </RunSynchronousCommand>
      </RunSynchronous>
    </component>
  </settings>
</unattend>`)
	targets := []OSDriverTarget{
		{Path: `Y:\os-drivers\t14`, Label: "t14", Recurse: false},
		{Path: `Y:\os-drivers\t14\chipset`, Label: "t14/chipset", Recurse: true},
	}
	out := string(injectWindowsOSDriverTargetsWithReport(baseXML, targets, "198.51.100.10:8080", "aa:bb:cc:dd:ee:ff"))
	if strings.Contains(out, `<Path>Y:\os-drivers\t14</Path>`) {
		t.Fatal("non-recursive root target must not be added to offlineServicing <DriverPaths>")
	}
	if !strings.Contains(out, `<Path>Y:\os-drivers\t14\chipset</Path>`) {
		t.Fatal("recursive subdir target missing from offlineServicing <DriverPaths>")
	}
	unescaped := html.UnescapeString(out)
	for _, want := range []string{
		`call :add_flat ^"t14^"`,
		`call :add ^"t14\chipset^"`,
		`:add_flat`,
		`^&pack=^%OMB_L^%^&status=^%OMB_ST^%`,
	} {
		if !strings.Contains(unescaped, want) {
			t.Fatalf("expected %q in injected XML", want)
		}
	}
}
