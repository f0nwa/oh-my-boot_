package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsManualInstallWithOSDriversUsesMinimalAnswerXML(t *testing.T) {
	var out strings.Builder
	writeProfileBoot(&out, menuProfile{
		kind:             BootProfileWindowsISO,
		id:               "install_42",
		title:            "Windows 11 Manual",
		base:             "http://10.30.0.10:8080",
		windowsISOID:     17,
		osDriversEnabled: true,
	})
	menu := out.String()
	for _, want := range []string{
		"/assets/windows-profiles/17/omb-answer-setup.cmd",
		"initrd -n omb-answer.xml http://10.30.0.10:8080/boot/os-drivers-answer.xml?installation=42&mac=${netX/mac}",
	} {
		if !strings.Contains(menu, want) {
			t.Fatalf("menu missing %q:\n%s", want, menu)
		}
	}
}

func TestSFTPSanitizePathVirtualOSDrivers(t *testing.T) {
	isoDir := t.TempDir()
	drvDir := t.TempDir()
	srv := NewLocalSFTPServer(isoDir, filepath.Join(t.TempDir(), "host_key"), SFTPHooks{})
	srv.SetOSDriversRoot(drvDir)

	rel, abs, st := srv.sanitizePath("/os-drivers/_common/net.inf")
	if st != sftpStatusOK {
		t.Fatalf("expected sftpStatusOK, got %d", st)
	}
	if rel != "os-drivers/_common/net.inf" {
		t.Fatalf("unexpected rel: %q", rel)
	}
	wantAbs := filepath.Join(srv.osDriversRoot, "_common", "net.inf")
	if abs != wantAbs {
		t.Fatalf("abs = %q, want %q", abs, wantAbs)
	}

	// Traversal out of virtual /os-drivers must be rejected.
	if _, _, st := srv.sanitizePath("/os-drivers/../../etc/passwd"); st == sftpStatusOK {
		t.Fatal("expected traversal out of /os-drivers to be rejected")
	}

	// Symlink inside /os-drivers must be rejected.
	linkPath := filepath.Join(drvDir, "evil")
	if err := os.Symlink("/etc", linkPath); err == nil {
		if _, _, st := srv.sanitizePath("/os-drivers/evil/passwd"); st == sftpStatusOK {
			t.Fatal("expected symlink inside /os-drivers to be rejected")
		}
	}
}
