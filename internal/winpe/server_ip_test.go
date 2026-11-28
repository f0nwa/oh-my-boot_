package winpe

import (
	"os"
	"strings"
	"testing"
)

func TestUpdateStartupServerIP(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/boot-assets/windows-profiles/omb-setup.cmd.in")
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	updated, changed, err := UpdateStartupServerIP(raw, "192.168.10.135")
	if err != nil {
		t.Fatalf("UpdateStartupServerIP: %v", err)
	}
	if !changed {
		t.Fatal("expected template to change")
	}
	text := string(updated)
	if strings.Contains(text, `\\10.30.0.10\ombwinpe`) || strings.Contains(text, `ombisos`) {
		t.Fatalf("legacy IP or share name still present:\n%s", text)
	}
	if strings.Count(text, `\\192.168.10.135\ombwinpe`) != 2 {
		t.Fatalf("expected 2 updated UNC paths, got:\n%s", text)
	}

	// Idempotent when applied again with the same IP.
	again, changedAgain, err := UpdateStartupServerIP(updated, "192.168.10.135")
	if err != nil {
		t.Fatalf("second UpdateStartupServerIP: %v", err)
	}
	if changedAgain || string(again) != text {
		t.Fatal("expected idempotent update")
	}

	// Also handles Strelec and answer I: mappings with profile suffix, including legacy ombisos.
	strelec := []byte("net use Z: \\\\10.30.0.10\\ombisos\\12 pw /user:omb-iso\r\nnet use I: \\\\10.30.0.10\\ombwinpe\\12 pw\r\n")
	out, changed, err := UpdateStartupServerIP(strelec, "10.50.0.10")
	if err != nil || !changed {
		t.Fatalf("strelec update failed: changed=%v err=%v", changed, err)
	}
	if strings.Count(string(out), `\\10.50.0.10\ombwinpe\12`) != 2 || strings.Contains(string(out), `10.30.0.10`) || strings.Contains(string(out), `ombisos`) {
		t.Fatalf("unexpected strelec output: %s", out)
	}
}

func TestMigrateStartupShareName(t *testing.T) {
	legacy := []byte("net use Y: \\\\192.168.10.135\\ombisos pw /user:omb-iso\r\nnet use I: \\\\192.168.10.135\\ombisos\\install-5 pw\r\n")
	migrated, changed := MigrateStartupShareName(legacy)
	if !changed {
		t.Fatal("expected legacy share to migrate")
	}
	text := string(migrated)
	if strings.Contains(text, "ombisos") {
		t.Fatalf("legacy share still present: %s", text)
	}
	if !strings.Contains(text, `\\192.168.10.135\ombwinpe pw`) || !strings.Contains(text, `\\192.168.10.135\ombwinpe\install-5`) {
		t.Fatalf("unexpected migrated script: %s", text)
	}
	again, changedAgain := MigrateStartupShareName(migrated)
	if changedAgain || string(again) != text {
		t.Fatal("expected MigrateStartupShareName to be idempotent")
	}
}
