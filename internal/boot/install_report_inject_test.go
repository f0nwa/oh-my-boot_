package boot

import (
	"encoding/base64"
	"html"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestInjectWindowsInstallReportAlongsideUEFIBootOrder(t *testing.T) {
	baseXML := []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="oobeSystem">
    <component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS" />
  </settings>
</unattend>`)

	withUEFI := injectWindowsUEFIBootFirst(baseXML)
	withBoth := injectWindowsInstallReport(withUEFI, "10.30.0.10:8080", "tok_test_12345678901234567890123456789012")
	if !xmlIsWellFormed(withBoth) {
		t.Fatalf("resulting XML is not well-formed:\n%s", string(withBoth))
	}
	s := string(withBoth)
	if !strings.Contains(s, "bcdedit /set {fwbootmgr}") {
		t.Fatal("lost UEFI boot order command")
	}
	if !strings.Contains(s, "OMB first-boot install report (1/6)") || !strings.Contains(s, "<Order>2</Order>") || !strings.Contains(s, "<Order>7</Order>") {
		t.Fatalf("expected Orders 2..7 report commands, got:\n%s", s)
	}
	matches := regexp.MustCompile(`<Description>OMB first-boot install report \([1-6]/6\)</Description>\s*<Path>([^<]+)</Path>`).FindAllStringSubmatch(s, -1)
	if len(matches) != 6 {
		t.Fatalf("expected 6 injected Path elements, got %d:\n%s", len(matches), s)
	}
	var paths []string
	for _, m := range matches {
		p := html.UnescapeString(m[1])
		if len(p) >= maxWindowsRunSyncPathLen {
			t.Fatalf("RunSynchronousCommand Path length = %d, must be < %d:\n%s", len(p), maxWindowsRunSyncPathLen, p)
		}
		paths = append(paths, p)
	}
	joined := strings.Join(paths, "\n")
	for _, want := range []string{
		"http://10.30.0.10:8080/boot/ir-script.ps1",
		WindowsInstallReportScriptSHA256(),
		"Get-FileHash $p -Algorithm SHA256",
		"foreach($i in 1..18){",
		"http://10.30.0.10:8080/boot/ir?t=tok_test_12345678901234567890123456789012",
		"schtasks /Delete /TN OMBReport /F",
		"schtasks /Create /F /SC ONSTART /RU SYSTEM /TN OMBReport",
		"Set-ScheduledTask -TaskName OMBReport -Settings (New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries)",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("injected commands missing %q:\n%s", want, joined)
		}
	}
	for _, want := range []string{
		"Get-PnpDevice -PresentOnly",
		"Win32_PnPSignedDriver",
		"Win32_BIOS",
		"Win32_Processor",
		"Win32_PhysicalMemory",
		"SMBIOSMemoryType",
		"Get-PhysicalDisk",
		"Win32_VideoController",
		"HardwareInformation.qwMemorySize",
		`Panther\setuperr.log`,
		`Panther\omb-drivers.log`,
		`[IO.File]::ReadAllBytes($df)`,
		`New-Object Text.UTF8Encoding($false, $true)`,
		`OEMCP`,
		`OEMCodePage`,
		`powercfg.exe /batteryreport /xml /output $batXml`,
		`omb-bat.xml`,
		`$b.SerialNumber`,
		`Get-WmiObject -Namespace 'root\wmi' -Class BatteryStaticData`,
		`$sd.SerialNumber`,
		`Get-CimInstance Win32_Battery`,
		`PartNumber`,
		`SerialNumber`,
		`"$bank / $dev"`,
		"[Text.Encoding]::UTF8.GetBytes",
	} {
		if !strings.Contains(WindowsInstallReportScript, want) {
			t.Fatalf("WindowsInstallReportScript missing %q", want)
		}
	}
	if strings.Contains(WindowsInstallReportScript, "BatteryStaticData -EA 0 | Select-Object -First 1") {
		t.Fatal("WindowsInstallReportScript must not truncate BatteryStaticData with Select-Object -First 1")
	}
	if strings.Contains(WindowsInstallReportScript, "Get-Content $df") {
		t.Fatal("WindowsInstallReportScript must not read omb-drivers.log with ANSI-default Get-Content")
	}
	if strings.Contains(joined, "|%{") {
		t.Fatalf("must not use ForEach-Object pipeline with break (skips cleanup):\n%s", joined)
	}

	// Longest IPv4:port + real generated token must still stay under 259 chars.
	rawTok, _, err := GenerateInstallReportToken()
	if err != nil {
		t.Fatalf("GenerateInstallReportToken: %v", err)
	}
	withMaxHost := injectWindowsInstallReport(baseXML, "255.255.255.255:65535", rawTok)
	maxMatches := regexp.MustCompile(`<Description>OMB first-boot install report \([1-6]/6\)</Description>\s*<Path>([^<]+)</Path>`).FindAllStringSubmatch(string(withMaxHost), -1)
	if len(maxMatches) != 6 {
		t.Fatalf("expected 6 injected commands for max-length host+token, got %d", len(maxMatches))
	}
	for _, m := range maxMatches {
		p := html.UnescapeString(m[1])
		if len(p) >= maxWindowsRunSyncPathLen {
			t.Fatalf("max-length Path = %d, must be < %d:\n%s", len(p), maxWindowsRunSyncPathLen, p)
		}
	}

	// Malformed XML is returned untouched.
	bad := []byte("<unattend><broken>")
	if string(injectWindowsInstallReport(bad, "10.30.0.10:8080", "tok")) != string(bad) {
		t.Fatal("expected malformed XML to stay untouched")
	}
}

func TestInjectUbuntuInstallReportAddsSystemdUnit(t *testing.T) {
	baseYAML := []byte("#cloud-config\nautoinstall:\n  version: 1\n  late-commands:\n    - echo hi\n")
	out := injectUbuntuInstallReport(baseYAML, "10.30.0.10:8080", "tok_ubu_12345678901234567890123456789012")
	var parsed map[string]any
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("invalid yaml output: %v\n%s", err, string(out))
	}
	s := string(out)
	if !strings.Contains(s, "omb-install-report.service") || !strings.Contains(s, "systemctl enable omb-install-report.service") {
		t.Fatalf("missing systemd setup command:\n%s", s)
	}
	// Verify script content decodes cleanly and includes curl + python3 fallback + cleanup.
	m := regexp.MustCompile(`printf "%s" "([A-Za-z0-9+/=]+)" \| base64 -d > /target/usr/local/sbin/omb-install-report.sh`).FindStringSubmatch(s)
	if len(m) != 2 {
		t.Fatalf("missing base64 script in late-commands:\n%s", s)
	}
	decoded, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		t.Fatalf("decode script: %v", err)
	}
	sh := string(decoded)
	for _, want := range []string{"http://10.30.0.10:8080/boot/install-report", "tok_ubu_12345678901234567890123456789012", "/sys/class/dmi/id/product_serial", `"serial"`, "dmidecode", "Part Number", "Serial Number", "lsblk", "lspci", "mem_info_vram_total", "nvidia-smi", "/sys/class/power_supply/*", `!= "Battery"`, `== "device"`, `"serial_number"`, "curl", "python3", "systemctl disable omb-install-report.service"} {
		if !strings.Contains(sh, want) {
			t.Fatalf("ubuntu script missing %q:\n%s", want, sh)
		}
	}

	// Malformed YAML stays untouched.
	bad := []byte(":::broken:::[")
	if string(injectUbuntuInstallReport(bad, "10.30.0.10:8080", "tok")) != string(bad) {
		t.Fatal("expected invalid YAML to stay untouched")
	}
}
