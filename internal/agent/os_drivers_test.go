package agent

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidOSDriverSlug(t *testing.T) {
	valid := []string{"_common", "ThinkPad-T14-Gen4", "Dell_Latitude_5440", "v1.2"}
	for _, s := range valid {
		if !ValidOSDriverSlug(s) {
			t.Errorf("expected slug %q to be valid", s)
		}
	}
	invalid := []string{"", ".", "..", ".hidden", "../etc", "a/b", "a b", "pack*1", strings.Repeat("a", 121)}
	for _, s := range invalid {
		if ValidOSDriverSlug(s) {
			t.Errorf("expected slug %q to be invalid", s)
		}
	}
}

func TestOSDriverManagerImportScanDelete(t *testing.T) {
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	zipPath := filepath.Join(t.TempDir(), "pack.zip")
	if err := writeTestZIP(zipPath, map[string]string{
		"ThinkPad_T14/Chipset/chipset.inf": "[Version]\nSignature=$WINDOWS NT$\n",
		"ThinkPad_T14/Chipset/chipset.sys": "binary-payload",
		"ThinkPad_T14/WLAN/wifi.INF":       "[Version]\n",
		"__MACOSX/._chipset.inf":           "junk",
	}); err != nil {
		t.Fatal(err)
	}

	scan, err := mgr.ImportZIP(context.Background(), "ThinkPad_T14", zipPath)
	if err != nil {
		t.Fatalf("ImportZIP failed: %v", err)
	}
	if scan.Slug != "ThinkPad_T14" || scan.INFCount != 2 || scan.FileCount != 3 {
		t.Fatalf("unexpected scan: %+v", scan)
	}
	// Verify single top-level folder was flattened.
	if _, err := os.Stat(filepath.Join(root, "ThinkPad_T14", "Chipset", "chipset.inf")); err != nil {
		t.Fatalf("expected flattened chipset.inf: %v", err)
	}

	// Create _common folder directly (as if uploaded via SMB/SFTP).
	commonDir := filepath.Join(root, "_common", "Intel")
	if err := os.MkdirAll(commonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(commonDir, "e1d.inf"), []byte("[Version]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	packs, err := mgr.Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(packs) != 2 {
		t.Fatalf("expected 2 packs, got %d", len(packs))
	}
	if packs[0].Slug != "_common" || packs[1].Slug != "ThinkPad_T14" {
		t.Fatalf("expected _common first, got %+v", packs)
	}

	if err := mgr.Delete(context.Background(), "ThinkPad_T14"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	packs, err = mgr.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(packs) != 1 || packs[0].Slug != "_common" {
		t.Fatalf("unexpected packs after delete: %+v", packs)
	}
}

func TestOSDriverManagerRejectsZipSlipAndEmpty(t *testing.T) {
	mgr := &OSDriverManager{Root: t.TempDir()}

	badZip := filepath.Join(t.TempDir(), "slip.zip")
	if err := writeTestZIP(badZip, map[string]string{
		"../evil.inf": "boom",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ImportZIP(context.Background(), "bad", badZip); !errors.Is(err, ErrOSDriverUnsafeArchive) {
		t.Fatalf("expected ErrOSDriverUnsafeArchive, got %v", err)
	}

	emptyZip := filepath.Join(t.TempDir(), "noinf.zip")
	if err := writeTestZIP(emptyZip, map[string]string{
		"readme.txt": "hello",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.ImportZIP(context.Background(), "noinf", emptyZip); !errors.Is(err, ErrOSDriverPackEmpty) {
		t.Fatalf("expected ErrOSDriverPackEmpty, got %v", err)
	}
}

func TestLocalSMBConfigIncludesOSDriversShare(t *testing.T) {
	conf := renderEnabledSMBConf(renderSMBOptions{
		pxeIface:      "eth0",
		pxeSubnet:     "10.0.0.0/24",
		listenIP:      "192.168.10.135",
		userMapPath:   "/etc/omb/samba-usermap.conf",
		isoRoot:       "/var/lib/omb/images/iso",
		osDriversRoot: "/var/lib/omb/os-drivers",
		users:         []LocalSMBUser{{ID: 1, Username: "admin", Mode: "rw"}},
	})
	for _, want := range []string{
		"[os-drivers]",
		"path = /var/lib/omb/os-drivers",
		"valid users = omb-fs-1",
		"write list = omb-fs-1",
		"force user = omb-images",
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("rendered smb.conf missing %q:\n%s", want, conf)
		}
	}
	tmp := filepath.Join(t.TempDir(), "custom.conf")
	if err := os.WriteFile(tmp, []byte("[os-drivers]\npath = /tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateCustomSMBFile(tmp); err == nil {
		t.Fatal("expected validateCustomSMBFile to reject reserved [os-drivers] section")
	}
}

func writeTestZIP(dst string, files map[string]string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if _, err := w.Write([]byte(body)); err != nil {
			_ = zw.Close()
			return err
		}
	}
	return zw.Close()
}
