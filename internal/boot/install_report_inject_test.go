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
	if !strings.Contains(s, "OMB first-boot install report") || !strings.Contains(s, "<Order>2</Order>") {
		t.Fatalf("expected Order 2 report command, got:\n%s", s)
	}
	m := regexp.MustCompile(`<Description>OMB first-boot install report</Description>\s*<Path>([^<]+)</Path>`).FindStringSubmatch(s)
	if len(m) != 2 {
		t.Fatalf("missing injected Path in XML:\n%s", s)
	}
	cmdPath := html.UnescapeString(m[1])
	if len(cmdPath) >= maxWindowsRunSyncPathLen {
		t.Fatalf("RunSynchronousCommand Path length = %d, must be < %d:\n%s", len(cmdPath), maxWindowsRunSyncPathLen, cmdPath)
	}
	for _, want := range []string{"http://10.30.0.10:8080/boot/ir?t=tok_test_12345678901234567890123456789012&h=", "start \"\" /b", "irm -Method Post"} {
		if !strings.Contains(cmdPath, want) {
			t.Fatalf("cmdPath missing %q:\n%s", want, cmdPath)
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
	for _, want := range []string{"http://10.30.0.10:8080/boot/install-report", "tok_ubu_12345678901234567890123456789012", "curl", "python3", "systemctl disable omb-install-report.service"} {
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
