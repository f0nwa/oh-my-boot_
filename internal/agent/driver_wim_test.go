package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"omb/internal/winpe"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeDriverRunner struct {
	calls []string
	fail  string
}

func (f *fakeDriverRunner) Run(_ context.Context, input, name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if f.fail != "" && strings.Contains(call, f.fail) {
		return nil, errors.New("simulated wimlib failure")
	}
	if strings.Contains(call, " info ") {
		return []byte("Image Count: 2\nBoot Index: 2\n"), nil
	}
	return nil, nil
}

func setupDriverBuild(t *testing.T) (*DriverManager, string) {
	t.Helper()
	m := &DriverManager{Root: t.TempDir(), ProfileRoot: t.TempDir(), WIMRoot: t.TempDir(), ConfigRoot: t.TempDir(), Runner: &fakeDriverRunner{}}
	parent := filepath.Join(m.ProfileRoot, "17")
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "boot.wim"), []byte("fake source WIM"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "omb-setup.cmd"), []byte("@echo off\r\nwpeinit\r\nnet use Y: \\\\10.30.0.10\\ombwinpe AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA /user:omb-iso\r\nY:\\17\\sources\\setup.exe /InstallFrom:Y:\\17\\sources\\install.wim\r\n:failed\r\ncmd /k\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	archive := driverArchive(t)
	inventory, err := m.Import(context.Background(), bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	return m, inventory.SHA256
}

func TestDriverWIMReusesIdenticalSelection(t *testing.T) {
	m, hash := setupDriverBuild(t)
	req := DriverBuildRequest{ConfigID: 1, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	first, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	req.ConfigID = 2
	second, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if first.WIMKey != second.WIMKey || first.WIMSHA256 != second.WIMSHA256 {
		t.Fatalf("cache not reused: %+v %+v", first, second)
	}
	if err := m.CheckConfig(context.Background(), req, second); err != nil {
		t.Fatal(err)
	}
	updates := 0
	for _, call := range m.Runner.(*fakeDriverRunner).calls {
		if strings.Contains(call, " update ") {
			updates++
		}
	}
	if updates != 1 {
		t.Fatalf("expected one WIM build, got %d", updates)
	}
}

func TestDriverWIMFailureLeavesNoPublishedConfig(t *testing.T) {
	m, hash := setupDriverBuild(t)
	m.Runner = &fakeDriverRunner{fail: " update "}
	req := DriverBuildRequest{ConfigID: 3, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	if _, err := m.PrepareConfig(context.Background(), req); err == nil {
		t.Fatal("accepted failed wimlib update")
	}
	items, err := os.ReadDir(m.WIMRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("failed WIM was published: %v", items)
	}
	if _, err := os.Stat(filepath.Join(m.ConfigRoot, "3")); !os.IsNotExist(err) {
		t.Fatalf("failed config was published: %v", err)
	}
}

func TestDriverWIMRejectsLowFreeSpace(t *testing.T) {
	m, hash := setupDriverBuild(t)
	m.FreeBytes = func(string) (uint64, error) { return 0, nil }
	req := DriverBuildRequest{ConfigID: 4, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	if _, err := m.PrepareConfig(context.Background(), req); err == nil {
		t.Fatal("accepted insufficient space")
	}
}

func TestDriverWIMRejectsTamperedPackage(t *testing.T) {
	m, hash := setupDriverBuild(t)
	if err := os.WriteFile(filepath.Join(m.Root, hash, "files", "net.sys"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	req := DriverBuildRequest{ConfigID: 5, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	if _, err := m.PrepareConfig(context.Background(), req); err == nil {
		t.Fatal("accepted tampered package")
	}
}

func TestDriverWIMSelectionChangesCacheKey(t *testing.T) {
	m, firstHash := setupDriverBuild(t)
	var data bytes.Buffer
	zw := zip.NewWriter(&data)
	inf, err := zw.Create("storage.inf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inf.Write([]byte("[Version]\nClass=SCSIAdapter\n[Models.NTamd64]\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := m.Import(context.Background(), bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	base := DriverBuildRequest{ConfigID: 6, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: firstHash, INFPath: "net.inf"}}}
	a, err := m.PrepareConfig(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	base.ConfigID = 7
	base.PackageINFs = []SelectedINF{{PackageSHA256: second.SHA256, INFPath: "storage.inf"}}
	b, err := m.PrepareConfig(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if a.WIMKey == b.WIMKey {
		t.Fatal("different selections reused one WIM")
	}
}

func TestDriverWIMCheckRejectsCorruptedOutput(t *testing.T) {
	m, hash := setupDriverBuild(t)
	req := DriverBuildRequest{ConfigID: 8, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	result, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.WIMRoot, result.WIMKey, "boot.wim"), []byte("corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfig(context.Background(), req, result); err == nil {
		t.Fatal("accepted corrupted derived WIM")
	}
}

func TestDriverWIMSupportsStrelecNativeStartup(t *testing.T) {
	m, hash := setupDriverBuild(t)
	native := []byte("net use Z: \\\\demo\\share /user:demo demo\r\nZ:\\SSTR\\MInst\\Portable\\x64\\Files_11_x64.exe\r\nexit\r\n")
	template := []byte("net use Y: \\\\10.30.0.10\\ombwinpe __OMB_ISO_PASSWORD__ /user:omb-iso\r\n")
	base, err := winpe.RenderStrelecNetwork(native, template, strings.Repeat("A", 32), 17)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.ProfileRoot, "17", "omb-setup.cmd"), base, 0644); err != nil {
		t.Fatal(err)
	}
	req := DriverBuildRequest{ConfigID: 9, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	result, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfig(context.Background(), req, result); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(m.ConfigRoot, "9", "omb-setup.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(script, []byte("drvload")) || !bytes.Contains(script, []byte("Files_11_x64.exe")) || bytes.Contains(script, []byte("setup.exe")) {
		t.Fatal("invalid service driver script")
	}
	original, _ := os.ReadFile(filepath.Join(m.ProfileRoot, "17", "omb-setup.cmd"))
	if !bytes.Equal(original, base) {
		t.Fatal("source startup was modified")
	}
}

func TestPublishedDriverConfigKeepsItsFrozenStartupAfterRecipeChange(t *testing.T) {
	m, hash := setupDriverBuild(t)
	req := DriverBuildRequest{ConfigID: 12, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	result, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.ProfileRoot, "17", "omb-setup.cmd"), []byte("updated source startup"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfig(context.Background(), req, result); err != nil {
		t.Fatalf("published config depends on a newer startup recipe: %v", err)
	}
	if err := os.WriteFile(filepath.Join(m.ConfigRoot, "12", "omb-setup.cmd"), []byte("tampered frozen script"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfig(context.Background(), req, result); err == nil {
		t.Fatal("accepted tampered published script")
	}
}

func TestDriverWIMWithAnswerRendersAnswerStartupFromProfile(t *testing.T) {
	m, hash := setupDriverBuild(t)
	req := DriverBuildRequest{ConfigID: 15, ProfileID: 17, AnswerID: 42, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	result, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfig(context.Background(), req, result); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(m.ConfigRoot, "15", "omb-setup.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"drvload", `/Unattend:X:\Windows\System32\omb-answer.xml`, "copy /y X:\\Windows\\System32\\omb-answer.xml X:\\autounattend.xml"} {
		if !strings.Contains(string(script), want) {
			t.Fatalf("driver script with answer missing %q:\n%s", want, script)
		}
	}
}

func TestDriverWIMBuildsFromStandaloneBootImage(t *testing.T) {
	m, hash := setupDriverBuild(t)
	m.BootImageRoot = t.TempDir()
	// Place identical boot.wim bytes in standalone boot image 9 as in ISO profile 17
	// to verify shared SHA-256 deduplication across ISO and standalone boot.wim.
	bootDir := filepath.Join(m.BootImageRoot, "9")
	if err := os.MkdirAll(bootDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bootDir, "boot.wim"), []byte("fake source WIM"), 0644); err != nil {
		t.Fatal(err)
	}
	reqStandalone := DriverBuildRequest{
		ConfigID:    21,
		ProfileID:   17,
		BootImageID: 9,
		PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}},
	}
	resStandalone, err := m.PrepareConfig(context.Background(), reqStandalone)
	if err != nil {
		t.Fatalf("PrepareConfig from standalone boot.wim failed: %v", err)
	}
	if err := m.CheckConfig(context.Background(), reqStandalone, resStandalone); err != nil {
		t.Fatalf("CheckConfig for standalone boot.wim failed: %v", err)
	}

	// Second config using ISO profile 17 (same boot.wim bytes) must reuse the exact same WIMKey.
	reqISO := DriverBuildRequest{
		ConfigID:    22,
		ProfileID:   17,
		PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}},
	}
	resISO, err := m.PrepareConfig(context.Background(), reqISO)
	if err != nil {
		t.Fatalf("PrepareConfig from ISO boot.wim failed: %v", err)
	}
	if resStandalone.WIMKey != resISO.WIMKey || resStandalone.WIMSHA256 != resISO.WIMSHA256 {
		t.Fatalf("expected shared SHA-256 deduplication, got standalone=%+v iso=%+v", resStandalone, resISO)
	}
	updates := 0
	for _, call := range m.Runner.(*fakeDriverRunner).calls {
		if strings.Contains(call, " update ") {
			updates++
		}
	}
	if updates != 1 {
		t.Fatalf("expected 1 wimlib update across standalone+ISO with identical boot.wim, got %d", updates)
	}
}

func TestDriverWIMSplitInstallStartupAndFailFast(t *testing.T) {
	m, hash := setupDriverBuild(t)
	m.BootImageRoot = t.TempDir()
	bootDir := filepath.Join(m.BootImageRoot, "9")
	if err := os.MkdirAll(bootDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bootDir, "boot.wim"), []byte("standalone boot.wim"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Missing Template/Password/InstallFile must fail fast (never silently fall back to ISO omb-setup.cmd).
	badReqISOOverride := DriverBuildRequest{
		ConfigID:       30,
		ProfileID:      17,
		InstallImageID: 5,
		InstallFile:    "install.wim",
		PackageINFs:    []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}},
	}
	if _, err := m.PrepareConfig(context.Background(), badReqISOOverride); err == nil {
		t.Fatal("expected error when Template/Password missing for InstallImageID > 0, got nil")
	}

	// 2. Configure Template & Password; missing InstallFile still fails fast.
	m.Template = []byte("@echo off\r\nwpeinit\r\nnet use Y: \\\\10.30.0.10\\ombwinpe __OMB_ISO_PASSWORD__ /user:omb-iso\r\n:media_ready\r\nY:\\__OMB_PROFILE_ID__\\sources\\setup.exe /InstallFrom:Y:\\__OMB_PROFILE_ID__\\sources\\__OMB_INSTALL_FILE__\r\n:failed\r\ncmd /k\r\n")
	m.Password = strings.Repeat("A", 32)
	badReqNoFile := DriverBuildRequest{
		ConfigID:       31,
		BootImageID:    9,
		InstallImageID: 5,
		PackageINFs:    []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}},
	}
	if _, err := m.PrepareConfig(context.Background(), badReqNoFile); err == nil {
		t.Fatal("expected error when InstallFile is empty for InstallImageID > 0, got nil")
	}

	// 3. Bare install.wim + standalone boot.wim (ProfileID == 0, BootImageID > 0, InstallImageID > 0) with answer.
	bareReq := DriverBuildRequest{
		ConfigID:       32,
		BootImageID:    9,
		InstallImageID: 5,
		InstallFile:    "install.esd",
		AnswerID:       7,
		PackageINFs:    []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}},
	}
	res, err := m.PrepareConfig(context.Background(), bareReq)
	if err != nil {
		t.Fatalf("PrepareConfig for bare split install failed: %v", err)
	}
	if err := m.CheckConfig(context.Background(), bareReq, res); err != nil {
		t.Fatalf("CheckConfig for bare split install failed: %v", err)
	}
	script, err := os.ReadFile(filepath.Join(m.ConfigRoot, "32", "omb-setup.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"drvload",
		`X:\sources\setup.exe /InstallFrom:Y:\install-5\sources\install.esd /Unattend:X:\Windows\System32\omb-answer.xml`,
		`net use I: \\10.30.0.10\ombwinpe\install-5`,
	} {
		if !strings.Contains(string(script), want) {
			t.Fatalf("bare split driver script missing %q:\n%s", want, script)
		}
	}
}

func TestDriverHashCacheReusesStatAndInvalidatesOnChange(t *testing.T) {
	dir := t.TempDir()
	smallPath := filepath.Join(dir, "small.bin")
	if err := os.WriteFile(smallPath, []byte("small-payload"), 0644); err != nil {
		t.Fatal(err)
	}
	var defaultCache fileHashCache
	if _, _, err := defaultCache.hashFile(smallPath); err != nil {
		t.Fatal(err)
	}
	if len(defaultCache.entries) != 0 {
		t.Fatalf("small file cached under default threshold: %d entries", len(defaultCache.entries))
	}

	bigPath := filepath.Join(dir, "boot.wim")
	bigData := bytes.Repeat([]byte("A"), int(defaultDriverHashCacheMinBytes))
	if err := os.WriteFile(bigPath, bigData, 0644); err != nil {
		t.Fatal(err)
	}
	wantSum := sha256.Sum256(bigData)
	wantHex := hex.EncodeToString(wantSum[:])
	gotHex, gotSize, err := defaultCache.hashFile(bigPath)
	if err != nil || gotHex != wantHex || gotSize != int64(len(bigData)) {
		t.Fatalf("initial cached hash = (%q, %d, %v), want (%q, %d, nil)", gotHex, gotSize, err, wantHex, len(bigData))
	}

	// Prove a stat-matching lookup hits the in-memory entry instead of re-reading bytes.
	entry := defaultCache.entries[bigPath]
	entry.hash = "cached-sentinel"
	defaultCache.entries[bigPath] = entry
	hitHex, _, err := defaultCache.hashFile(bigPath)
	if err != nil || hitHex != "cached-sentinel" {
		t.Fatalf("stat-matching lookup bypassed cache: hash=%q err=%v", hitHex, err)
	}

	// Changing mtime must invalidate the cache and re-hash the file.
	later := entry.info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(bigPath, later, later); err != nil {
		t.Fatal(err)
	}
	missHex, _, err := defaultCache.hashFile(bigPath)
	if err != nil || missHex != wantHex {
		t.Fatalf("mtime change did not invalidate cache: hash=%q err=%v", missHex, err)
	}

	// End-to-end CheckConfig: cached derived WIM succeeds once cached, then rejects tampering.
	m, hash := setupDriverBuild(t)
	m.hashCache.minBytes = 1
	req := DriverBuildRequest{ConfigID: 41, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	result, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfig(context.Background(), req, result); err != nil {
		t.Fatalf("CheckConfig after PrepareConfig: %v", err)
	}
	derivedPath := filepath.Join(m.WIMRoot, result.WIMKey, "boot.wim")
	if err := os.WriteFile(derivedPath, []byte("corrupt-derived-wim"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckConfig(context.Background(), req, result); err == nil {
		t.Fatal("CheckConfig accepted tampered cached derived WIM")
	}
}

func TestDriverWarmConfigHashesPreloadsCache(t *testing.T) {
	m, hash := setupDriverBuild(t)
	req := DriverBuildRequest{ConfigID: 42, ProfileID: 17, PackageINFs: []SelectedINF{{PackageSHA256: hash, INFPath: "net.inf"}}}
	result, err := m.PrepareConfig(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}

	warmed := &DriverManager{Root: m.Root, ProfileRoot: m.ProfileRoot, WIMRoot: m.WIMRoot, ConfigRoot: m.ConfigRoot}
	warmed.hashCache.minBytes = 1

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	warmed.WarmConfigHashes(cancelled)
	if len(warmed.hashCache.entries) != 0 {
		t.Fatalf("cancelled WarmConfigHashes populated %d entries", len(warmed.hashCache.entries))
	}

	warmed.WarmConfigHashes(context.Background())
	sourcePath := filepath.Join(m.ProfileRoot, "17", "boot.wim")
	derivedPath := filepath.Join(m.WIMRoot, result.WIMKey, "boot.wim")
	if _, ok := warmed.hashCache.entries[sourcePath]; !ok {
		t.Fatalf("source boot.wim %s was not preloaded by WarmConfigHashes", sourcePath)
	}
	if got, ok := warmed.hashCache.entries[derivedPath]; !ok || got.hash != result.WIMSHA256 {
		t.Fatalf("derived boot.wim cache = (%+v, %v), want hash %s", got, ok, result.WIMSHA256)
	}
	if err := warmed.CheckConfig(context.Background(), req, result); err != nil {
		t.Fatalf("CheckConfig after WarmConfigHashes: %v", err)
	}
}

func TestMigrateDriverConfigsRootMovesAndTightensPerms(t *testing.T) {
	base := t.TempDir()
	oldRoot := filepath.Join(base, "tftp", "windows-driver-configs")
	newRoot := filepath.Join(base, "var", "lib", "omb", "windows-driver-configs")
	if err := os.MkdirAll(filepath.Join(oldRoot, "17"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldRoot, "17", "omb-setup.cmd"), []byte("net use \\\\10.30.0.10\\iso secret"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldRoot, "17", "build.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}

	if err := MigrateDriverConfigsRoot(oldRoot, newRoot); err != nil {
		t.Fatalf("MigrateDriverConfigsRoot: %v", err)
	}
	if _, err := os.Stat(oldRoot); !os.IsNotExist(err) {
		t.Fatalf("expected legacy TFTP driver configs dir to be removed, stat err=%v", err)
	}
	data, err := os.ReadFile(filepath.Join(newRoot, "17", "omb-setup.cmd"))
	if err != nil || !strings.Contains(string(data), "secret") {
		t.Fatalf("migrated script read err=%v data=%q", err, string(data))
	}
	info, err := os.Stat(filepath.Join(newRoot, "17", "omb-setup.cmd"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0640 {
		t.Fatalf("migrated script perm=%o want 0640", perm)
	}
	dirInfo, err := os.Stat(filepath.Join(newRoot, "17"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0750 {
		t.Fatalf("migrated dir perm=%o want 0750", perm)
	}
	// Second run is idempotent.
	if err := MigrateDriverConfigsRoot(oldRoot, newRoot); err != nil {
		t.Fatalf("second MigrateDriverConfigsRoot: %v", err)
	}
}
