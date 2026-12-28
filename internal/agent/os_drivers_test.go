package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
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
	if len(scan.DirNames) != 2 || scan.DirNames[0] != "Chipset" || scan.DirNames[1] != "WLAN" || scan.HasRootINF {
		t.Fatalf("unexpected DirNames/HasRootINF: %+v", scan)
	}
	// Verify root INF detection.
	if err := os.WriteFile(filepath.Join(root, "ThinkPad_T14", "root.inf"), []byte("[Version]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rescanned, err := mgr.Scan(context.Background())
	if err != nil || len(rescanned) != 1 || !rescanned[0].HasRootINF {
		t.Fatalf("expected HasRootINF=true after adding root.inf, got %+v (err=%v)", rescanned, err)
	}
	_ = os.Remove(filepath.Join(root, "ThinkPad_T14", "root.inf"))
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

func TestOSDriverManagerInspectAddAndDeleteEntries(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	// Create initial pack with two subfolders + one loose file.
	packDir := filepath.Join(root, "Lenovo_E14")
	for rel, body := range map[string]string{
		"Chipset/iaLPSS.inf": "[Version]\nSignature=\"$Windows NT$\"\n",
		"Chipset/iaLPSS.sys": "binary-chipset",
		"WLAN/Netwtw6e.inf":  "[Version]\nSignature=\"$Windows NT$\"\n",
		"readme.txt":         "notes",
	} {
		dst := filepath.Join(packDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	contents, err := mgr.InspectPack(ctx, "Lenovo_E14")
	if err != nil {
		t.Fatalf("InspectPack: %v", err)
	}
	if contents.INFCount != 2 || contents.FileCount != 4 || len(contents.Entries) != 3 {
		t.Fatalf("unexpected contents summary: %+v", contents)
	}
	if contents.Entries[0].Name != "Chipset" || contents.Entries[0].Kind != "dir" || len(contents.Entries[0].INFs) != 1 {
		t.Fatalf("unexpected first entry: %+v", contents.Entries[0])
	}
	if contents.Entries[2].Name != "readme.txt" || contents.Entries[2].Kind != "file" {
		t.Fatalf("unexpected root file entry: %+v", contents.Entries[2])
	}

	// Add a new subfolder via multipart ZIP.
	zipPath := filepath.Join(t.TempDir(), "audio.zip")
	if err := writeTestZIP(zipPath, map[string]string{
		"AudioPack/HDXRT.inf": "[Version]\nSignature=\"$Windows NT$\"\n",
		"AudioPack/HDXRT.sys": "audio-driver-bytes",
	}); err != nil {
		t.Fatal(err)
	}
	var bodyBuf bytes.Buffer
	mw := multipart.NewWriter(&bodyBuf)
	fw, err := mw.CreateFormFile("archive", "audio.zip")
	if err != nil {
		t.Fatal(err)
	}
	zf, err := os.Open(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(fw, zf)
	_ = zf.Close()
	_ = mw.Close()

	scan, err := mgr.AddToPackMultipart(ctx, "Lenovo_E14", "", "Audio", multipart.NewReader(&bodyBuf, mw.Boundary()))
	if err != nil {
		t.Fatalf("AddToPackMultipart: %v", err)
	}
	if scan.INFCount != 3 || scan.FileCount != 6 {
		t.Fatalf("unexpected scan after add: %+v", scan)
	}

	// Reject traversal in DeletePackEntries.
	if _, err := mgr.DeletePackEntries(ctx, "Lenovo_E14", []string{"../escape"}); !errors.Is(err, ErrOSDriverUnsafeArchive) {
		t.Fatalf("expected ErrOSDriverUnsafeArchive for traversal, got %v", err)
	}

	// Delete WLAN and readme.txt.
	scan, err = mgr.DeletePackEntries(ctx, "Lenovo_E14", []string{"WLAN", "readme.txt"})
	if err != nil {
		t.Fatalf("DeletePackEntries: %v", err)
	}
	if scan.INFCount != 2 || scan.FileCount != 4 {
		t.Fatalf("unexpected scan after delete: %+v", scan)
	}
	contents, err = mgr.InspectPack(ctx, "Lenovo_E14")
	if err != nil {
		t.Fatalf("InspectPack after delete: %v", err)
	}
	if len(contents.Entries) != 2 || contents.Entries[0].Name != "Audio" || contents.Entries[1].Name != "Chipset" {
		t.Fatalf("unexpected entries after delete: %+v", contents.Entries)
	}

	// CreateEmptyPack creates a new empty pack dir and is idempotent on existing dirs.
	emptyScan, err := mgr.CreateEmptyPack(ctx, "HP_ProBook_640")
	if err != nil {
		t.Fatalf("CreateEmptyPack: %v", err)
	}
	if emptyScan.Slug != "HP_ProBook_640" || emptyScan.INFCount != 0 || emptyScan.FileCount != 0 {
		t.Fatalf("unexpected empty pack scan: %+v", emptyScan)
	}
	if _, err := os.Stat(filepath.Join(root, "HP_ProBook_640")); err != nil {
		t.Fatalf("expected empty pack dir to exist: %v", err)
	}
}

func TestOSDriverManagerExport(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	// Create two packs with subfolders and a symlink to verify symlinks are skipped.
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("Dell_5440/Audio/hda.inf", "[Version]")
	writeFile("Dell_5440/Audio/hda.sys", "SYS")
	writeFile("Dell_5440/WLAN/wifi.inf", "[Version]")
	writeFile("Dell_5440/readme.txt", "notes")
	writeFile("_common/Net/e1d.inf", "[Version]")
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "Dell_5440", "Audio", "evil.lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Empty_Pack"), 0o755); err != nil {
		t.Fatal(err)
	}

	readZIP := func(items []OSDriverExportItem) map[string]string {
		t.Helper()
		exp, err := mgr.PrepareExport(ctx, items)
		if err != nil {
			t.Fatalf("PrepareExport(%+v): %v", items, err)
		}
		var buf bytes.Buffer
		if err := exp.Stream(ctx, &buf); err != nil {
			t.Fatalf("Stream(%+v): %v", items, err)
		}
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatalf("zip.NewReader: %v", err)
		}
		got := make(map[string]string, len(zr.File))
		for _, f := range zr.File {
			if f.Method != zip.Store {
				t.Fatalf("expected zip.Store for %s, got method %d", f.Name, f.Method)
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			got[f.Name] = string(b)
		}
		return got
	}

	// 1. Single pack export
	single := readZIP([]OSDriverExportItem{{Slug: "Dell_5440"}})
	if len(single) != 4 || single["Dell_5440/Audio/hda.inf"] != "[Version]" || single["Dell_5440/readme.txt"] != "notes" {
		t.Fatalf("unexpected single pack ZIP: %+v", single)
	}
	if _, hasSymlink := single["Dell_5440/Audio/evil.lnk"]; hasSymlink {
		t.Fatalf("symlink must not be exported")
	}

	// 2. Single subfolder entry export
	sub := readZIP([]OSDriverExportItem{{Slug: "Dell_5440", Entry: "Audio"}})
	if len(sub) != 2 || sub["Audio/hda.inf"] != "[Version]" || sub["Audio/hda.sys"] != "SYS" {
		t.Fatalf("unexpected subfolder ZIP: %+v", sub)
	}

	// 3. Single root file entry export
	rootFile := readZIP([]OSDriverExportItem{{Slug: "Dell_5440", Entry: "readme.txt"}})
	if len(rootFile) != 1 || rootFile["readme.txt"] != "notes" {
		t.Fatalf("unexpected root file ZIP: %+v", rootFile)
	}

	// 4. Multi-pack export
	multi := readZIP([]OSDriverExportItem{{Slug: "Dell_5440"}, {Slug: "_common"}})
	if len(multi) != 5 || multi["_common/Net/e1d.inf"] != "[Version]" {
		t.Fatalf("unexpected multi-pack ZIP: %+v", multi)
	}

	// 5. Reject traversal / empty pack
	if _, err := mgr.PrepareExport(ctx, []OSDriverExportItem{{Slug: "../etc"}}); err == nil {
		t.Fatal("expected error for traversal slug")
	}
	if _, err := mgr.PrepareExport(ctx, []OSDriverExportItem{{Slug: "Dell_5440", Entry: "../_common"}}); err == nil {
		t.Fatal("expected error for traversal entry")
	}
	if _, err := mgr.PrepareExport(ctx, []OSDriverExportItem{{Slug: "Empty_Pack"}}); !errors.Is(err, ErrOSDriverExportEmpty) {
		t.Fatalf("expected ErrOSDriverExportEmpty, got %v", err)
	}
}

func TestOSDriverManagerCP866ZIPAndNonASCIIInspect(t *testing.T) {
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	// Build a ZIP with a legacy Windows CP866 non-UTF8 entry name: "Сеть/wifi.inf"
	// CP866: С=0x91, е=0xA5, т=0xE2, ь=0xEC
	cp866Name := string([]byte{0x91, 0xA5, 0xE2, 0xEC}) + "/wifi.inf"
	zipPath := filepath.Join(t.TempDir(), "cp866.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.CreateHeader(&zip.FileHeader{
		Name:    cp866Name,
		Method:  zip.Store,
		NonUTF8: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("[Version]\n"))
	w2, err := zw.Create("ASCII/lan.inf")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w2.Write([]byte("[Version]\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	scan, err := mgr.ImportZIP(ctx, "Lenovo_E14", zipPath)
	if err != nil {
		t.Fatalf("ImportZIP CP866 failed: %v", err)
	}
	if scan.INFCount != 2 {
		t.Fatalf("expected 2 INFs, got %+v", scan)
	}
	if _, err := os.Stat(filepath.Join(root, "Lenovo_E14", "Сеть", "wifi.inf")); err != nil {
		t.Fatalf("expected CP866 path decoded to UTF-8 Сеть/wifi.inf: %v", err)
	}

	contents, err := mgr.InspectPack(ctx, "Lenovo_E14")
	if err != nil {
		t.Fatalf("InspectPack failed: %v", err)
	}
	if contents.NonASCIICount != 1 {
		t.Fatalf("expected NonASCIICount=1, got %+v", contents)
	}
	foundCyrillic := false
	for _, e := range contents.Entries {
		if e.Name == "Сеть" {
			foundCyrillic = true
			if e.NonASCIICount != 1 {
				t.Fatalf("expected entry Сеть NonASCIICount=1, got %+v", e)
			}
		} else if e.Name == "ASCII" && e.NonASCIICount != 0 {
			t.Fatalf("expected entry ASCII NonASCIICount=0, got %+v", e)
		}
	}
	if !foundCyrillic {
		t.Fatalf("expected Сеть entry in %+v", contents.Entries)
	}
}

func TestOSDriverManagerRenamePackEntry(t *testing.T) {
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}
	packDir := filepath.Join(root, "Latitude_5440")
	if err := os.MkdirAll(filepath.Join(packDir, "Драйверы Wi-Fi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "Драйверы Wi-Fi", "wifi.inf"), []byte("[Version]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(packDir, "Chipset"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "Chipset", "chip.inf"), []byte("[Version]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "readme.txt"), []byte("info"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	// 1. Rename non-ASCII/space folder to clean ASCII.
	scan, err := mgr.RenamePackEntry(ctx, "Latitude_5440", "Драйверы Wi-Fi", "wlan")
	if err != nil {
		t.Fatalf("RenamePackEntry cyrillic->ascii failed: %v", err)
	}
	if scan.INFCount != 2 {
		t.Fatalf("expected 2 INFs, got %+v", scan)
	}
	if _, err := os.Stat(filepath.Join(packDir, "wlan", "wifi.inf")); err != nil {
		t.Fatalf("expected renamed folder wlan/wifi.inf: %v", err)
	}
	contents, err := mgr.InspectPack(ctx, "Latitude_5440")
	if err != nil {
		t.Fatal(err)
	}
	if contents.NonASCIICount != 0 {
		t.Fatalf("expected NonASCIICount=0 after rename, got %d", contents.NonASCIICount)
	}

	// 2. Case-only rename (wlan -> WLAN) must work on both case-sensitive and case-insensitive FS.
	if _, err := mgr.RenamePackEntry(ctx, "Latitude_5440", "wlan", "WLAN"); err != nil {
		t.Fatalf("case-only rename failed: %v", err)
	}
	entries, err := os.ReadDir(packDir)
	if err != nil {
		t.Fatal(err)
	}
	foundUpper := false
	for _, de := range entries {
		if de.Name() == "WLAN" {
			foundUpper = true
		}
	}
	if !foundUpper {
		t.Fatalf("expected exact folder name WLAN after case-only rename")
	}

	// 3. Reject renaming a root file.
	if _, err := mgr.RenamePackEntry(ctx, "Latitude_5440", "readme.txt", "notes"); !errors.Is(err, ErrOSDriverEntryNotDir) {
		t.Fatalf("expected ErrOSDriverEntryNotDir for file, got %v", err)
	}

	// 4. Reject collision (including case-insensitive collision).
	if _, err := mgr.RenamePackEntry(ctx, "Latitude_5440", "WLAN", "chipset"); !errors.Is(err, ErrOSDriverEntryExists) {
		t.Fatalf("expected ErrOSDriverEntryExists for case-insensitive clash, got %v", err)
	}

	// 5. Reject non-ASCII / unsafe new names.
	for _, bad := range []string{"Сеть", "with space", ".hidden", "../escape", ""} {
		if _, err := mgr.RenamePackEntry(ctx, "Latitude_5440", "WLAN", bad); !errors.Is(err, ErrInvalidOSDriverSlug) {
			t.Fatalf("expected ErrInvalidOSDriverSlug for %q, got %v", bad, err)
		}
	}

	// 6. Reject missing source folder.
	if _, err := mgr.RenamePackEntry(ctx, "Latitude_5440", "Missing", "Other"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist for missing folder, got %v", err)
	}
}

type fakeOSDriverRunner struct {
	calls [][]string
	fn    func(name string, args ...string) ([]byte, error)
}

func (f *fakeOSDriverRunner) Run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	cmd := append([]string{name}, args...)
	f.calls = append(f.calls, cmd)
	if f.fn != nil {
		return f.fn(name, args...)
	}
	return nil, nil
}

func TestOSDriverManagerEnsureMountRequiresMountsForAndRestartsStaleBindMount(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "var-os-drivers")
	target := filepath.Join(base, "mnt-os-drivers")
	unitDir := filepath.Join(base, "systemd")

	runner := &fakeOSDriverRunner{}
	mgr := &OSDriverManager{
		Root:        root,
		MountTarget: target,
		UnitDir:     unitDir,
		Runner:      runner,
	}

	if err := mgr.EnsureMount(context.Background()); err != nil {
		t.Fatalf("EnsureMount failed: %v", err)
	}

	unitName := systemdMountUnitName(target)
	unitBytes, err := os.ReadFile(filepath.Join(unitDir, unitName))
	if err != nil {
		t.Fatalf("read unit file: %v", err)
	}
	unitText := string(unitBytes)
	if !strings.Contains(unitText, "RequiresMountsFor="+root) {
		t.Fatalf("expected RequiresMountsFor=%s in mount unit:\n%s", root, unitText)
	}

	restarted := false
	for _, c := range runner.calls {
		if len(c) == 3 && c[0] == "systemctl" && c[1] == "restart" && c[2] == unitName {
			restarted = true
		}
	}
	if !restarted {
		t.Fatalf("expected systemctl restart %s when active mount target has different inode from root; calls=%v", unitName, runner.calls)
	}

	// When root and target point to the same inode, active unit must NOT be restarted.
	runner.calls = nil
	sameMgr := &OSDriverManager{
		Root:        root,
		MountTarget: root,
		UnitDir:     unitDir,
		Runner:      runner,
	}
	if err := sameMgr.EnsureMount(context.Background()); err != nil {
		t.Fatalf("EnsureMount (same inode) failed: %v", err)
	}
	for _, c := range runner.calls {
		if len(c) >= 2 && c[0] == "systemctl" && c[1] == "restart" {
			t.Fatalf("did not expect systemctl restart when root and target share inode; calls=%v", runner.calls)
		}
	}
}

func TestOSDriverManagerDeletePackINFsAndMetadata(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("qemu/virtio/Balloon/balloon.inf", "[Version]\n")
	writeFile("qemu/virtio/Balloon/balloon.sys", "SYS1")
	writeFile("qemu/virtio/Balloon/balloon.cat", "CAT1")
	writeFile("qemu/virtio/NDIS68/net1.inf", "[Version]\n")
	writeFile("qemu/virtio/NDIS68/net2.inf", "[Version]\n")
	writeFile("qemu/virtio/NDIS68/helper.dll", "DLL1")
	writeFile("qemu/virtio/root.inf", "[Version]\n")
	writeFile("qemu/top.inf", "[Version]\n")

	contents, err := mgr.InspectPack(ctx, "qemu")
	if err != nil {
		t.Fatalf("InspectPack: %v", err)
	}
	byPath := map[string]OSDriverINFFile{}
	for _, e := range contents.Entries {
		for _, inf := range e.INFs {
			byPath[inf.Path] = inf
		}
	}
	if b := byPath["virtio/Balloon/balloon.inf"]; b.DeleteKind != "dir" || b.DeleteTarget != "virtio/Balloon" || b.DeleteFileCount != 3 || b.DeleteSizeBytes != int64(len("[Version]\n")+4+4) {
		t.Fatalf("unexpected delete meta for Balloon/balloon.inf: %+v", b)
	}
	if n1 := byPath["virtio/NDIS68/net1.inf"]; n1.DeleteKind != "file" || n1.DeleteTarget != "virtio/NDIS68/net1.inf" || n1.DeleteFileCount != 1 {
		t.Fatalf("unexpected delete meta for NDIS68/net1.inf: %+v", n1)
	}
	if r := byPath["virtio/root.inf"]; r.DeleteKind != "file" || r.DeleteTarget != "virtio/root.inf" || r.DeleteFileCount != 1 {
		t.Fatalf("unexpected delete meta for virtio/root.inf: %+v", r)
	}
	if top := byPath["top.inf"]; top.DeleteKind != "file" || top.DeleteTarget != "top.inf" {
		t.Fatalf("unexpected delete meta for top.inf: %+v", top)
	}

	// Reject unsafe paths.
	for _, bad := range []string{"../escape.inf", "/abs.inf", `virtio\Balloon\balloon.inf`, "virtio/Balloon/balloon.sys", "virtio/.hidden.inf", ""} {
		if _, _, err := mgr.DeletePackINFs(ctx, "qemu", []string{bad}); !errors.Is(err, ErrOSDriverUnsafeArchive) {
			t.Fatalf("expected ErrOSDriverUnsafeArchive for %q, got %v", bad, err)
		}
	}

	// Symlink traversal must be rejected.
	if err := os.Symlink(filepath.Join(root, "qemu", "virtio", "Balloon"), filepath.Join(root, "qemu", "virtio", "linkdir")); err == nil {
		if _, _, err := mgr.DeletePackINFs(ctx, "qemu", []string{"virtio/linkdir/balloon.inf"}); !errors.Is(err, ErrOSDriverUnsafeArchive) {
			t.Fatalf("expected ErrOSDriverUnsafeArchive for symlink segment, got %v", err)
		}
		_ = os.Remove(filepath.Join(root, "qemu", "virtio", "linkdir"))
	}

	// Deleting a single-INF nested folder removes the whole nested folder.
	scan, deleted, err := mgr.DeletePackINFs(ctx, "qemu", []string{"virtio/Balloon/balloon.inf"})
	if err != nil {
		t.Fatalf("DeletePackINFs Balloon: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "virtio/Balloon" {
		t.Fatalf("expected deleted=[virtio/Balloon], got %v", deleted)
	}
	if _, err := os.Stat(filepath.Join(root, "qemu", "virtio", "Balloon")); !os.IsNotExist(err) {
		t.Fatalf("expected Balloon folder to be deleted")
	}
	if scan.INFCount != 4 {
		t.Fatalf("expected 4 INFs remaining, got %+v", scan)
	}

	// Deleting both sibling INFs from NDIS68 uses pre-delete snapshot: removes only the 2 INF files, keeping NDIS68/helper.dll.
	scan, deleted, err = mgr.DeletePackINFs(ctx, "qemu", []string{"virtio/NDIS68/net1.inf", "virtio/NDIS68/net2.inf"})
	if err != nil {
		t.Fatalf("DeletePackINFs siblings: %v", err)
	}
	if len(deleted) != 2 {
		t.Fatalf("expected 2 deleted files, got %v", deleted)
	}
	if _, err := os.Stat(filepath.Join(root, "qemu", "virtio", "NDIS68", "helper.dll")); err != nil {
		t.Fatalf("expected helper.dll in shared folder to survive: %v", err)
	}
	if scan.INFCount != 2 {
		t.Fatalf("expected 2 INFs remaining, got %+v", scan)
	}

	// Deleting root.inf inside top-level entry dir keeps the top-level entry dir.
	if _, _, err := mgr.DeletePackINFs(ctx, "qemu", []string{"virtio/root.inf"}); err != nil {
		t.Fatalf("DeletePackINFs virtio/root.inf: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "qemu", "virtio")); err != nil {
		t.Fatalf("expected top-level virtio dir to survive: %v", err)
	}
}

func TestOSDriverManagerMovePackINFs(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("qemu/src/Balloon/balloon.inf", "[Version]\n")
	writeFile("qemu/src/Balloon/balloon.sys", "SYS1")
	writeFile("qemu/src/viostor/viostor.inf", "[Version]\n")
	writeFile("qemu/src/viostor/viostor.cat", "CAT1")
	writeFile("qemu/src/NDIS68/net1.inf", "[Version]\n")
	writeFile("qemu/src/NDIS68/net2.inf", "[Version]\n")
	writeFile("qemu/src/root.inf", "[Version]\n")
	writeFile("qemu/dst/existing/other.inf", "[Version]\n")
	writeFile("qemu/dst/balloon/dup.inf", "[Version]\n")

	// Reject case-insensitive conflict in target dir (Balloon vs balloon).
	if _, _, err := mgr.MovePackINFs(ctx, "qemu", []string{"src/viostor/viostor.inf", "src/Balloon/balloon.inf"}, "dst"); !errors.Is(err, ErrOSDriverEntryExists) {
		t.Fatalf("expected ErrOSDriverEntryExists for conflict, got %v", err)
	}
	// Atomicity: viostor must still be in src/ because the whole batch failed validation.
	if _, err := os.Stat(filepath.Join(root, "qemu", "src", "viostor", "viostor.inf")); err != nil {
		t.Fatalf("expected viostor to remain in src after rejected batch: %v", err)
	}

	// Reject shared-folder INF and root INF.
	if _, _, err := mgr.MovePackINFs(ctx, "qemu", []string{"src/NDIS68/net1.inf"}, "dst"); !errors.Is(err, ErrOSDriverINFNotMovable) {
		t.Fatalf("expected ErrOSDriverINFNotMovable for shared dir INF, got %v", err)
	}
	if _, _, err := mgr.MovePackINFs(ctx, "qemu", []string{"src/root.inf"}, "dst"); !errors.Is(err, ErrOSDriverINFNotMovable) {
		t.Fatalf("expected ErrOSDriverINFNotMovable for root INF, got %v", err)
	}
	// Reject moving into the same top-level folder.
	if _, _, err := mgr.MovePackINFs(ctx, "qemu", []string{"src/viostor/viostor.inf"}, "src"); !errors.Is(err, ErrInvalidOSDriverSlug) {
		t.Fatalf("expected ErrInvalidOSDriverSlug for same-folder move, got %v", err)
	}

	// Valid move of viostor/ into dst/.
	scan, moved, err := mgr.MovePackINFs(ctx, "qemu", []string{"src/viostor/viostor.inf"}, "dst")
	if err != nil {
		t.Fatalf("MovePackINFs valid: %v", err)
	}
	if len(moved) != 1 || moved[0] != "src/viostor -> dst/viostor" {
		t.Fatalf("unexpected moved: %v", moved)
	}
	if _, err := os.Stat(filepath.Join(root, "qemu", "dst", "viostor", "viostor.cat")); err != nil {
		t.Fatalf("expected sibling viostor.cat to move with folder: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "qemu", "src", "viostor")); !os.IsNotExist(err) {
		t.Fatalf("expected src/viostor to be gone")
	}
	if scan.INFCount != 7 {
		t.Fatalf("expected INF count unchanged (7), got %+v", scan)
	}
}

func TestOSDriverManagerCreatePackFolder(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	if _, err := mgr.CreateEmptyPack(ctx, "qemu"); err != nil {
		t.Fatalf("CreateEmptyPack: %v", err)
	}

	// Reject invalid folder names.
	for _, bad := range []string{"", ".hidden", "..", "a/b", "a\\b", "новая папка", "bad name"} {
		if _, err := mgr.CreatePackFolder(ctx, "qemu", bad); !errors.Is(err, ErrInvalidOSDriverSlug) {
			t.Fatalf("CreatePackFolder(%q) = %v; want ErrInvalidOSDriverSlug", bad, err)
		}
	}

	// Reject missing pack.
	if _, err := mgr.CreatePackFolder(ctx, "missing", "storage-extra"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CreatePackFolder missing pack = %v; want os.ErrNotExist", err)
	}

	// Create valid empty folder.
	scan, err := mgr.CreatePackFolder(ctx, "qemu", "storage-extra")
	if err != nil {
		t.Fatalf("CreatePackFolder valid: %v", err)
	}
	if len(scan.DirNames) != 1 || scan.DirNames[0] != "storage-extra" {
		t.Fatalf("expected DirNames=[storage-extra], got %v", scan.DirNames)
	}

	// Reject case-insensitive duplicate.
	if _, err := mgr.CreatePackFolder(ctx, "qemu", "Storage-Extra"); !errors.Is(err, ErrOSDriverEntryExists) {
		t.Fatalf("CreatePackFolder duplicate = %v; want ErrOSDriverEntryExists", err)
	}

	// InspectPack must expose the empty folder.
	contents, err := mgr.InspectPack(ctx, "qemu")
	if err != nil {
		t.Fatalf("InspectPack: %v", err)
	}
	if len(contents.Entries) != 1 || contents.Entries[0].Name != "storage-extra" || contents.Entries[0].Kind != "dir" || contents.Entries[0].FileCount != 0 {
		t.Fatalf("unexpected InspectPack entries: %+v", contents.Entries)
	}

	// Delete the empty folder via DeletePackEntries.
	if _, err := mgr.DeletePackEntries(ctx, "qemu", []string{"storage-extra"}); err != nil {
		t.Fatalf("DeletePackEntries: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "qemu", "storage-extra")); !os.IsNotExist(err) {
		t.Fatalf("expected storage-extra to be removed")
	}
}

func TestOSDriverManagerAddRawFilesAndNestedZIPIntoFolder(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := &OSDriverManager{Root: root}

	if _, err := mgr.CreateEmptyPack(ctx, "latitude"); err != nil {
		t.Fatalf("CreateEmptyPack: %v", err)
	}
	if _, err := mgr.CreatePackFolder(ctx, "latitude", "storage-extra"); err != nil {
		t.Fatalf("CreatePackFolder: %v", err)
	}

	makeRawFilesBody := func(files map[string]string) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for name, content := range files {
			fw, err := mw.CreateFormFile("files", name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fw.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		return &buf, mw.Boundary()
	}

	// 1. Reject uploading only non-INF file into an empty folder.
	buf, boundary := makeRawFilesBody(map[string]string{"readme.txt": "notes"})
	if _, err := mgr.AddToPackMultipart(ctx, "latitude", "storage-extra", "", multipart.NewReader(buf, boundary)); !errors.Is(err, ErrOSDriverPackEmpty) {
		t.Fatalf("expected ErrOSDriverPackEmpty for non-INF into empty folder, got %v", err)
	}

	// 2. Upload multiple loose raw files directly into empty folder (no ZIP).
	buf, boundary = makeRawFilesBody(map[string]string{
		"iaStorVD.inf": "[Version]\nSignature=\"$Windows NT$\"\n",
		"iaStorVD.sys": "sys-payload",
		"iaStorVD.cat": "cat-payload",
	})
	scan, err := mgr.AddToPackMultipart(ctx, "latitude", "storage-extra", "", multipart.NewReader(buf, boundary))
	if err != nil {
		t.Fatalf("AddToPackMultipart raw files: %v", err)
	}
	if scan.INFCount != 1 || scan.FileCount != 3 {
		t.Fatalf("unexpected scan after raw files: %+v", scan)
	}
	for _, name := range []string{"iaStorVD.inf", "iaStorVD.sys", "iaStorVD.cat"} {
		if _, err := os.Stat(filepath.Join(root, "latitude", "storage-extra", name)); err != nil {
			t.Fatalf("expected %s directly in storage-extra: %v", name, err)
		}
	}

	// 3. Upload companion file (including a .zip that must NOT be unpacked in field="files" mode) into folder that already has an INF.
	buf, boundary = makeRawFilesBody(map[string]string{
		"extra.dll": "dll-bytes",
		"keep.zip":  "not-unpacked",
	})
	scan, err = mgr.AddToPackMultipart(ctx, "latitude", "storage-extra", "", multipart.NewReader(buf, boundary))
	if err != nil {
		t.Fatalf("AddToPackMultipart companion files: %v", err)
	}
	if scan.INFCount != 1 || scan.FileCount != 5 {
		t.Fatalf("expected existing files preserved + 2 added, got %+v", scan)
	}
	if got, err := os.ReadFile(filepath.Join(root, "latitude", "storage-extra", "keep.zip")); err != nil || string(got) != "not-unpacked" {
		t.Fatalf("expected keep.zip stored verbatim, got %q (err=%v)", string(got), err)
	}

	// 4. Upload a ZIP into a nested subfolder inside storage-extra without wiping loose files.
	zip1 := filepath.Join(t.TempDir(), "rst.zip")
	if err := writeTestZIP(zip1, map[string]string{"rst/rst.inf": "[Version]\n", "rst/rst.sys": "s1"}); err != nil {
		t.Fatal(err)
	}
	var zbuf bytes.Buffer
	zmw := multipart.NewWriter(&zbuf)
	fw, _ := zmw.CreateFormFile("archive", "rst.zip")
	data, _ := os.ReadFile(zip1)
	_, _ = fw.Write(data)
	_ = zmw.Close()
	scan, err = mgr.AddToPackMultipart(ctx, "latitude", "storage-extra", "rst", multipart.NewReader(&zbuf, zmw.Boundary()))
	if err != nil {
		t.Fatalf("AddToPackMultipart nested zip: %v", err)
	}
	if scan.INFCount != 2 || scan.FileCount != 7 {
		t.Fatalf("expected nested zip added alongside existing files, got %+v", scan)
	}
	if _, err := os.Stat(filepath.Join(root, "latitude", "storage-extra", "iaStorVD.inf")); err != nil {
		t.Fatalf("expected existing loose file to survive nested zip upload: %v", err)
	}

	// 5. Reject missing parent, traversal parent, and file parent.
	buf, boundary = makeRawFilesBody(map[string]string{"a.inf": "[Version]\n"})
	if _, err := mgr.AddToPackMultipart(ctx, "latitude", "missing", "", multipart.NewReader(buf, boundary)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist for missing parent, got %v", err)
	}
	buf, boundary = makeRawFilesBody(map[string]string{"a.inf": "[Version]\n"})
	if _, err := mgr.AddToPackMultipart(ctx, "latitude", "../escape", "", multipart.NewReader(buf, boundary)); !errors.Is(err, ErrOSDriverUnsafeArchive) {
		t.Fatalf("expected ErrOSDriverUnsafeArchive for traversal parent, got %v", err)
	}
	buf, boundary = makeRawFilesBody(map[string]string{"a.inf": "[Version]\n"})
	if err := os.WriteFile(filepath.Join(root, "latitude", "plain.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.AddToPackMultipart(ctx, "latitude", "plain.txt", "", multipart.NewReader(buf, boundary)); !errors.Is(err, ErrOSDriverEntryNotDir) {
		t.Fatalf("expected ErrOSDriverEntryNotDir for file parent, got %v", err)
	}
}

func TestInspectPackExtensionID(t *testing.T) {
	mgr := &OSDriverManager{Root: t.TempDir()}
	dir := filepath.Join(mgr.Root, "fixture", "extensions")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const guid = "{12345678-1234-4321-8765-123456789ABC}"
	raw := "[Other]\nExtensionId=ignored\n[Version]\nClass=Extension\nEXTENSIONID = %Id% ; comment\n[Strings]\nid=\"" + guid + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "ext.inf"), []byte(raw), 0644); err != nil {
		t.Fatal(err)
	}
	pack, err := mgr.InspectPack(t.Context(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(pack.Entries[0].INFs[0])
	if err != nil || !bytes.Contains(data, []byte(`"extension_id":"`+guid+`"`)) {
		t.Fatalf("missing ExtensionId in agent response %s (%v)", data, err)
	}
}
