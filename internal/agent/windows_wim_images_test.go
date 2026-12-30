package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeWIMImageRunner struct {
	infoOut map[string]string
	dirOut  map[string]string
	dirErr  map[string]error
	verify  error
	calls   []string
}

func (f *fakeWIMImageRunner) Run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if name != "wimlib-imagex" || len(args) < 2 {
		return nil, errors.New("unexpected command: " + call)
	}
	sub := args[0]
	target := args[1]
	switch sub {
	case "info":
		if out, ok := f.infoOut[target]; ok {
			return []byte(out), nil
		}
		if out, ok := f.infoOut["*"]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("no fake info output for " + target)
	case "dir":
		if err, ok := f.dirErr[target]; ok {
			return nil, err
		}
		if err, ok := f.dirErr["*"]; ok {
			return nil, err
		}
		if out, ok := f.dirOut[target]; ok {
			return []byte(out), nil
		}
		if out, ok := f.dirOut["*"]; ok {
			return []byte(out), nil
		}
		return []byte(""), nil
	case "verify":
		return nil, f.verify
	default:
		return nil, errors.New("unexpected wimlib-imagex subcommand: " + sub)
	}
}

type fakeInstallMounter struct {
	mounted      map[string]string // target -> source
	mountCalls   []string
	unmountCalls []string
	failMount    error
}

func newFakeInstallMounter() *fakeInstallMounter {
	return &fakeInstallMounter{mounted: map[string]string{}}
}

func (f *fakeInstallMounter) IsMounted(_ context.Context, target string) (bool, error) {
	_, ok := f.mounted[target]
	return ok, nil
}

func (f *fakeInstallMounter) BindMountRO(_ context.Context, source, target string) error {
	f.mountCalls = append(f.mountCalls, source+" -> "+target)
	if f.failMount != nil {
		return f.failMount
	}
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("bind-mount target file must exist as a regular file")
	}
	f.mounted[target] = source
	return nil
}

func (f *fakeInstallMounter) Unmount(_ context.Context, target string) error {
	f.unmountCalls = append(f.unmountCalls, target)
	delete(f.mounted, target)
	return nil
}

const sampleBootWIMWithSetupInfo = `WIM Information:
----------------
Image Count:    2
Boot Index:     2

Available Images:
-----------------
Index:                  1
Name:                   Microsoft Windows PE (amd64)
Architecture:           x86_64
Flags:                  9
Build:                  26100

Index:                  2
Name:                   Microsoft Windows Setup (amd64)
Architecture:           x86_64
Flags:                  2
Build:                  26100
`

const sampleADKBootWIMInfo = `WIM Information:
----------------
Image Count:    1
Boot Index:     1

Available Images:
-----------------
Index:                  1
Name:                   Microsoft Windows PE (amd64)
Architecture:           x86_64
Flags:                  9
Build:                  26100
`

const sampleInstallWIMInfo = `WIM Information:
----------------
Image Count:    1
Boot Index:     0

Available Images:
-----------------
Index:                  1
Name:                   Windows 11 Pro
Display Name:           Windows 11 Pro
Architecture:           x86_64
Edition ID:             Professional
Build:                  26100
Languages:              en-US
Default Language:       en-US
`

const sampleWinPEZeroBootIndexInfo = `WIM Information:
----------------
Image Count:    1
Boot Index:     0

Available Images:
-----------------
Index:                  1
Name:                   Microsoft Windows PE (amd64)
Architecture:           x86_64
Flags:                  WindowsPE
Build:                  26100
`

func writeSourceWIM(t *testing.T, dir, rel string, content []byte) (string, os.FileInfo) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, content, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	return full, info
}

func TestPrepareBootImageDetectsSetupExeAndRejectsNonBootWIM(t *testing.T) {
	base := canonicalTestDir(t)
	smbRoot := filepath.Join(base, "smb")
	storage := filepath.Join(smbRoot, "nas1")
	bootRoot := filepath.Join(base, "tftp", "windows-boot-images")

	bootBytes := []byte("fake boot.wim with setup.exe")
	_, bootInfo := writeSourceWIM(t, storage, "win11/boot.wim", bootBytes)
	wantSum := sha256.Sum256(bootBytes)
	wantSHA := hex.EncodeToString(wantSum[:])

	runner := &fakeWIMImageRunner{
		infoOut: map[string]string{"*": sampleBootWIMWithSetupInfo},
		dirOut:  map[string]string{"*": "/sources\n/sources/setup.exe\n/sources/spwizeng.dll\n"},
	}
	m := &WindowsISOManager{
		SourceRoots:   []string{smbRoot},
		BootImageRoot: bootRoot,
		WIMCommands:   runner,
	}

	// 1. WIM with Boot Index: 2 and /sources/setup.exe -> HasSetupExe = true, copied, SHA-256 computed.
	res, err := m.PrepareBootImage(context.Background(), WindowsBootImageRequest{
		ID:           10,
		StorageRoot:  storage,
		RelativePath: "win11/boot.wim",
		Size:         bootInfo.Size(),
		Modified:     bootInfo.ModTime(),
	})
	if err != nil {
		t.Fatalf("PrepareBootImage with setup.exe failed: %v", err)
	}
	if !res.HasSetupExe {
		t.Fatalf("expected HasSetupExe=true, got false")
	}
	if res.SHA256 != wantSHA {
		t.Fatalf("SHA256 = %q, want %q", res.SHA256, wantSHA)
	}
	if !res.WIMInfo.Known || len(res.WIMInfo.Images) != 2 {
		t.Fatalf("unexpected WIMInfo: %+v", res.WIMInfo)
	}
	copied, err := os.ReadFile(filepath.Join(bootRoot, "10", "boot.wim"))
	if err != nil || !bytes.Equal(copied, bootBytes) {
		t.Fatalf("boot.wim not copied properly: err=%v len=%d", err, len(copied))
	}

	// 2. Pure ADK WIM with Boot Index: 1 and no /sources/setup.exe -> HasSetupExe = false, succeeds.
	adkBytes := []byte("fake adk winpe boot.wim")
	_, adkInfo := writeSourceWIM(t, storage, "adk/winpe.wim", adkBytes)
	m.WIMCommands = &fakeWIMImageRunner{
		infoOut: map[string]string{"*": sampleADKBootWIMInfo},
		dirErr:  map[string]error{"*": errors.New("path /sources not found in image")},
	}
	resADK, err := m.PrepareBootImage(context.Background(), WindowsBootImageRequest{
		ID:           11,
		StorageRoot:  storage,
		RelativePath: "adk/winpe.wim",
		Size:         adkInfo.Size(),
		Modified:     adkInfo.ModTime(),
	})
	if err != nil {
		t.Fatalf("PrepareBootImage for pure ADK failed: %v", err)
	}
	if resADK.HasSetupExe {
		t.Fatalf("expected HasSetupExe=false for ADK WinPE, got true")
	}

	// 3. Regular install.wim with Boot Index: 0 -> rejected (Review Focus #1).
	installBytes := []byte("fake install.wim uploaded to boot tab")
	_, installInfo := writeSourceWIM(t, storage, "wrong/install.wim", installBytes)
	m.WIMCommands = &fakeWIMImageRunner{
		infoOut: map[string]string{"*": sampleInstallWIMInfo},
	}
	_, err = m.PrepareBootImage(context.Background(), WindowsBootImageRequest{
		ID:           12,
		StorageRoot:  storage,
		RelativePath: "wrong/install.wim",
		Size:         installInfo.Size(),
		Modified:     installInfo.ModTime(),
	})
	if err == nil || !errors.Is(err, ErrInvalidWIMType) {
		t.Fatalf("expected ErrInvalidWIMType for Boot Index: 0, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(bootRoot, "12")); !os.IsNotExist(statErr) {
		t.Fatalf("rejected boot image left directory behind: %v", statErr)
	}

	// 4. RemoveBootImage deletes /windows-boot-images/<id>.
	if err := m.RemoveBootImage(context.Background(), 10); err != nil {
		t.Fatalf("RemoveBootImage failed: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(bootRoot, "10")); !os.IsNotExist(statErr) {
		t.Fatalf("boot image 10 was not removed: %v", statErr)
	}
}

func TestPrepareInstallImageMountsReadOnlyAndRejectsPureWinPE(t *testing.T) {
	base := canonicalTestDir(t)
	smbRoot := filepath.Join(base, "smb")
	storage := filepath.Join(smbRoot, "nas1")
	mountRoot := filepath.Join(base, "mnt", "profiles")
	configRoot := filepath.Join(base, "etc", "winiso")

	wimSrc, wimInfo := writeSourceWIM(t, storage, "win11/install.wim", []byte("fake install.wim"))
	esdSrc, esdInfo := writeSourceWIM(t, storage, "win11/custom.esd", []byte("fake install.esd"))
	_, bootInfo := writeSourceWIM(t, storage, "win11/boot.wim", []byte("fake boot.wim"))

	mounter := newFakeInstallMounter()
	m := &WindowsISOManager{
		SourceRoots:    []string{smbRoot},
		MountRoot:      mountRoot,
		ConfigRoot:     configRoot,
		InstallMounter: mounter,
		WIMCommands: &fakeWIMImageRunner{
			infoOut: map[string]string{
				wimSrc: sampleInstallWIMInfo,
				esdSrc: sampleInstallWIMInfo,
			},
		},
	}

	// 1. Valid install.wim -> bind-mounted ro under install-5/sources/install.wim.
	res, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           5,
		StorageRoot:  storage,
		RelativePath: "win11/install.wim",
		Size:         wimInfo.Size(),
		Modified:     wimInfo.ModTime(),
	})
	if err != nil {
		t.Fatalf("PrepareInstallImage (.wim) failed: %v", err)
	}
	if res.InstallFile != "install.wim" || !res.WIMInfo.Known || len(res.WIMInfo.Images) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantTarget := filepath.Join(mountRoot, "install-5", "sources", "install.wim")
	if mounter.mounted[wantTarget] != wimSrc {
		t.Fatalf("expected bind mount %s -> %s, got %+v", wimSrc, wantTarget, mounter.mounted)
	}

	// 2. Valid .esd -> bind-mounted as install.esd.
	resESD, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           6,
		StorageRoot:  storage,
		RelativePath: "win11/custom.esd",
		Size:         esdInfo.Size(),
		Modified:     esdInfo.ModTime(),
	})
	if err != nil {
		t.Fatalf("PrepareInstallImage (.esd) failed: %v", err)
	}
	if resESD.InstallFile != "install.esd" {
		t.Fatalf("InstallFile = %q, want install.esd", resESD.InstallFile)
	}
	wantESDTarget := filepath.Join(mountRoot, "install-6", "sources", "install.esd")
	if mounter.mounted[wantESDTarget] != esdSrc {
		t.Fatalf("expected bind mount %s -> %s, got %+v", esdSrc, wantESDTarget, mounter.mounted)
	}

	// 3. Pure boot.wim (Boot Index > 0) -> rejected (Review Focus #1).
	m.WIMCommands = &fakeWIMImageRunner{
		infoOut: map[string]string{"*": sampleBootWIMWithSetupInfo},
	}
	_, err = m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           7,
		StorageRoot:  storage,
		RelativePath: "win11/boot.wim",
		Size:         bootInfo.Size(),
		Modified:     bootInfo.ModTime(),
	})
	if err == nil || !errors.Is(err, ErrInvalidWIMType) {
		t.Fatalf("expected ErrInvalidWIMType for boot.wim with Boot Index > 0, got %v", err)
	}

	// 4. WinPE WIM with Boot Index: 0 and Flags: WindowsPE -> rejected (Review Focus #1).
	m.WIMCommands = &fakeWIMImageRunner{
		infoOut: map[string]string{"*": sampleWinPEZeroBootIndexInfo},
	}
	_, err = m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           8,
		StorageRoot:  storage,
		RelativePath: "win11/boot.wim",
		Size:         bootInfo.Size(),
		Modified:     bootInfo.ModTime(),
	})
	if err == nil || !errors.Is(err, ErrInvalidWIMType) {
		t.Fatalf("expected ErrInvalidWIMType for WinPE Flags, got %v", err)
	}

	// 5. RemoveInstallImage unmounts and removes directory + config.
	if err := m.RemoveInstallImage(context.Background(), 5); err != nil {
		t.Fatalf("RemoveInstallImage failed: %v", err)
	}
	if _, stillMounted := mounter.mounted[wantTarget]; stillMounted {
		t.Fatalf("install image 5 still mounted after removal")
	}
	if _, statErr := os.Stat(filepath.Join(mountRoot, "install-5")); !os.IsNotExist(statErr) {
		t.Fatalf("install-5 directory was not removed: %v", statErr)
	}
}

func TestPrepareInstallImageSysprepBootIndexAndRealWinPE(t *testing.T) {
	base := canonicalTestDir(t)
	smbRoot := filepath.Join(base, "smb")
	storage := filepath.Join(smbRoot, "nas1")
	mountRoot := filepath.Join(base, "mnt", "profiles")
	configRoot := filepath.Join(base, "etc", "winiso")

	sysprepWithEdition, sysprepWithEditionInfo := writeSourceWIM(t, storage, "golden/with-edition.wim", []byte("sysprep1"))
	sysprepNoEdition, sysprepNoEditionInfo := writeSourceWIM(t, storage, "golden/no-edition.wim", []byte("sysprep2"))
	realBootWIM, realBootWIMInfo := writeSourceWIM(t, storage, "golden/real-boot.wim", []byte("bootwim"))
	customWinPE, customWinPEInfo := writeSourceWIM(t, storage, "golden/custom-pe.wim", []byte("custompe"))

	const sysprepWithEditionOut = `WIM Information:
----------------
Image Count:    1
Boot Index:     1

Available Images:
-----------------
Index:                  1
Name:                   Beshtau Golden
Architecture:           x86_64
Edition ID:             Professional
Installation Type:      Client
Build:                  26100
`
	const sysprepNoEditionOut = `WIM Information:
----------------
Image Count:    1
Boot Index:     1

Available Images:
-----------------
Index:                  1
Name:                   Golden Sysprep
Architecture:           x86_64
Build:                  26100
`
	const realBootWIMOut = `WIM Information:
----------------
Image Count:    2
Boot Index:     2

Available Images:
-----------------
Index:                  1
Name:                   Microsoft Windows PE (x64)
Architecture:           x86_64
Edition ID:             WindowsPE
Installation Type:      WindowsPE
Flags:                  9
Build:                  26100

Index:                  2
Name:                   Microsoft Windows Setup (x64)
Architecture:           x86_64
Edition ID:             WindowsPE
Installation Type:      WindowsPE
Flags:                  2
Build:                  26100
`
	const customWinPEOut = `WIM Information:
----------------
Image Count:    1
Boot Index:     1

Available Images:
-----------------
Index:                  1
Name:                   Custom Rescue
Architecture:           x86_64
Build:                  26100
`

	mounter := newFakeInstallMounter()
	m := &WindowsISOManager{
		SourceRoots:    []string{smbRoot},
		MountRoot:      mountRoot,
		ConfigRoot:     configRoot,
		InstallMounter: mounter,
		WIMCommands: &fakeWIMImageRunner{
			infoOut: map[string]string{
				sysprepWithEdition: sysprepWithEditionOut,
				sysprepNoEdition:   sysprepNoEditionOut,
				realBootWIM:        realBootWIMOut,
				customWinPE:        customWinPEOut,
			},
			dirOut: map[string]string{
				customWinPE: "/Windows/System32/winpeshl.exe\n",
			},
		},
	}

	// 1. Sysprep golden image with Boot Index: 1 and OS Edition ID -> accepted.
	res1, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           10,
		StorageRoot:  storage,
		RelativePath: "golden/with-edition.wim",
		Size:         sysprepWithEditionInfo.Size(),
		Modified:     sysprepWithEditionInfo.ModTime(),
	})
	if err != nil {
		t.Fatalf("PrepareInstallImage (sysprep with edition + Boot Index 1) failed: %v", err)
	}
	if !res1.WIMInfo.Known || len(res1.WIMInfo.Images) != 1 || res1.WIMInfo.Images[0].InstallationType != "Client" {
		t.Fatalf("unexpected WIMInfo for sysprep with edition: %+v", res1.WIMInfo)
	}

	// 2. Sysprep golden image with Boot Index: 1, no Edition ID, no winpeshl.exe -> accepted.
	res2, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           11,
		StorageRoot:  storage,
		RelativePath: "golden/no-edition.wim",
		Size:         sysprepNoEditionInfo.Size(),
		Modified:     sysprepNoEditionInfo.ModTime(),
	})
	if err != nil {
		t.Fatalf("PrepareInstallImage (sysprep without edition + Boot Index 1) failed: %v", err)
	}
	if !res2.WIMInfo.Known || len(res2.WIMInfo.Images) != 1 || res2.WIMInfo.Images[0].Index != 1 {
		t.Fatalf("unexpected WIMInfo for sysprep without edition: %+v", res2.WIMInfo)
	}

	// 3. Real Windows 11 boot.wim (Edition ID: WindowsPE, Installation Type: WindowsPE) -> rejected.
	if _, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           12,
		StorageRoot:  storage,
		RelativePath: "golden/real-boot.wim",
		Size:         realBootWIMInfo.Size(),
		Modified:     realBootWIMInfo.ModTime(),
	}); err == nil || !errors.Is(err, ErrInvalidWIMType) {
		t.Fatalf("expected ErrInvalidWIMType for real WindowsPE boot.wim, got %v", err)
	}

	// 4. Custom WinPE without metadata flags, detected by winpeshl.exe -> rejected.
	if _, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           13,
		StorageRoot:  storage,
		RelativePath: "golden/custom-pe.wim",
		Size:         customWinPEInfo.Size(),
		Modified:     customWinPEInfo.ModTime(),
	}); err == nil || !errors.Is(err, ErrInvalidWIMType) {
		t.Fatalf("expected ErrInvalidWIMType for custom WinPE with winpeshl.exe, got %v", err)
	}
}

func TestPrepareInstallImageReprepareUnmountsStaleSourceAndSwitchExt(t *testing.T) {
	base := canonicalTestDir(t)
	smbRoot := filepath.Join(base, "smb")
	storage := filepath.Join(smbRoot, "nas1")
	mountRoot := filepath.Join(base, "mnt", "profiles")
	configRoot := filepath.Join(base, "etc", "winiso")

	wimSrc1, wimInfo1 := writeSourceWIM(t, storage, "v1/install.wim", []byte("install v1"))
	wimSrc2, wimInfo2 := writeSourceWIM(t, storage, "v2/install.wim", []byte("install v2 longer"))
	esdSrc, esdInfo := writeSourceWIM(t, storage, "v3/install.esd", []byte("install v3 esd"))

	mounter := newFakeInstallMounter()
	m := &WindowsISOManager{
		SourceRoots:    []string{smbRoot},
		MountRoot:      mountRoot,
		ConfigRoot:     configRoot,
		InstallMounter: mounter,
		WIMCommands:    &fakeWIMImageRunner{infoOut: map[string]string{"*": sampleInstallWIMInfo}},
	}

	// Initial prepare: v1/install.wim
	if _, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           9,
		StorageRoot:  storage,
		RelativePath: "v1/install.wim",
		Size:         wimInfo1.Size(),
		Modified:     wimInfo1.ModTime(),
	}); err != nil {
		t.Fatal(err)
	}
	wimTarget := filepath.Join(mountRoot, "install-9", "sources", "install.wim")
	esdTarget := filepath.Join(mountRoot, "install-9", "sources", "install.esd")
	if mounter.mounted[wimTarget] != wimSrc1 {
		t.Fatalf("expected v1 mounted, got %+v", mounter.mounted)
	}

	// Re-prepare same ID with changed source v2/install.wim -> must unmount v1 and bind-mount v2.
	if _, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           9,
		StorageRoot:  storage,
		RelativePath: "v2/install.wim",
		Size:         wimInfo2.Size(),
		Modified:     wimInfo2.ModTime(),
	}); err != nil {
		t.Fatalf("re-prepare with changed .wim source failed: %v", err)
	}
	if mounter.mounted[wimTarget] != wimSrc2 {
		t.Fatalf("stale bind-mount kept v1 instead of v2: %+v", mounter.mounted)
	}

	// Re-prepare same ID switching .wim -> .esd -> must unmount and remove install.wim, bind-mount install.esd.
	res, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           9,
		StorageRoot:  storage,
		RelativePath: "v3/install.esd",
		Size:         esdInfo.Size(),
		Modified:     esdInfo.ModTime(),
	})
	if err != nil {
		t.Fatalf("re-prepare switching .wim -> .esd failed: %v", err)
	}
	if res.InstallFile != "install.esd" {
		t.Fatalf("InstallFile = %q, want install.esd", res.InstallFile)
	}
	if _, staleWIM := mounter.mounted[wimTarget]; staleWIM {
		t.Fatalf("old install.wim mount was left orphaned: %+v", mounter.mounted)
	}
	if _, err := os.Stat(wimTarget); !os.IsNotExist(err) {
		t.Fatalf("old install.wim placeholder was not removed: %v", err)
	}
	if mounter.mounted[esdTarget] != esdSrc {
		t.Fatalf("expected install.esd mounted from v3, got %+v", mounter.mounted)
	}
}

func TestStopAndRecoverInstallImagesOnSMBReconnect(t *testing.T) {
	base := canonicalTestDir(t)
	smbRoot := filepath.Join(base, "smb")
	storageA := filepath.Join(smbRoot, "nas-a")
	storageB := filepath.Join(smbRoot, "nas-b")
	mountRoot := filepath.Join(base, "mnt", "profiles")
	configRoot := filepath.Join(base, "etc", "winiso")

	srcA, infoA := writeSourceWIM(t, storageA, "win11/install.wim", []byte("install A"))
	srcB, infoB := writeSourceWIM(t, storageB, "win10/install.wim", []byte("install B"))

	mounter := newFakeInstallMounter()
	ctl := &recoverySystemctl{active: map[string]bool{}}
	m := &WindowsISOManager{
		SourceRoots:    []string{smbRoot},
		MountRoot:      mountRoot,
		ConfigRoot:     configRoot,
		Systemctl:      ctl,
		InstallMounter: mounter,
		WIMCommands:    &fakeWIMImageRunner{infoOut: map[string]string{"*": sampleInstallWIMInfo}},
	}

	if _, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           21,
		StorageRoot:  storageA,
		RelativePath: "win11/install.wim",
		Size:         infoA.Size(),
		Modified:     infoA.ModTime(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID:           22,
		StorageRoot:  storageB,
		RelativePath: "win10/install.wim",
		Size:         infoB.Size(),
		Modified:     infoB.ModTime(),
	}); err != nil {
		t.Fatal(err)
	}

	targetA := filepath.Join(mountRoot, "install-21", "sources", "install.wim")
	targetB := filepath.Join(mountRoot, "install-22", "sources", "install.wim")

	// StopProfilesOn storageA must unmount install-21 but leave install-22 mounted.
	stopped, err := m.StopProfilesOn(context.Background(), []string{storageA})
	if err != nil {
		t.Fatalf("StopProfilesOn failed: %v", err)
	}
	if len(stopped) == 0 {
		t.Fatalf("expected stop action for install-21, got none")
	}
	if _, ok := mounter.mounted[targetA]; ok {
		t.Fatalf("install-21 was not unmounted on StopProfilesOn")
	}
	if mounter.mounted[targetB] != srcB {
		t.Fatalf("install-22 on unrelated storage was unmounted")
	}

	// RecoverProfiles must restore install-21 bind-mount.
	recovered, err := m.RecoverProfiles(context.Background())
	if err != nil {
		t.Fatalf("RecoverProfiles failed: %v", err)
	}
	if len(recovered) == 0 {
		t.Fatalf("expected recovery action for install-21, got none")
	}
	if mounter.mounted[targetA] != srcA {
		t.Fatalf("install-21 was not remounted by RecoverProfiles: %+v", mounter.mounted)
	}
}

func TestWindowsWIMImagesHTTPEndpoints(t *testing.T) {
	base := canonicalTestDir(t)
	smbRoot := filepath.Join(base, "smb")
	storage := filepath.Join(smbRoot, "nas1")
	mountRoot := filepath.Join(base, "mnt", "profiles")
	configRoot := filepath.Join(base, "etc", "winiso")
	bootRoot := filepath.Join(base, "tftp", "windows-boot-images")

	_, bootInfo := writeSourceWIM(t, storage, "boot.wim", []byte("boot wim"))
	_, instInfo := writeSourceWIM(t, storage, "install.wim", []byte("install wim"))

	mounter := newFakeInstallMounter()
	windows := &WindowsISOManager{
		SourceRoots:    []string{smbRoot},
		MountRoot:      mountRoot,
		ConfigRoot:     configRoot,
		BootImageRoot:  bootRoot,
		InstallMounter: mounter,
		WIMCommands: &fakeWIMImageRunner{
			infoOut: map[string]string{"*": sampleBootWIMWithSetupInfo},
			dirOut:  map[string]string{"*": "/sources/setup.exe\n"},
		},
	}
	h := HandlerWithManagers(nil, nil, windows)

	// POST /windows/boot-image/prepare
	body, _ := json.Marshal(WindowsBootImageRequest{
		ID:           1,
		StorageRoot:  storage,
		RelativePath: "boot.wim",
		Size:         bootInfo.Size(),
		Modified:     bootInfo.ModTime(),
	})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/windows/boot-image/prepare", bytes.NewReader(body)))
	if res.Code != http.StatusOK {
		t.Fatalf("boot-image prepare status=%d body=%s", res.Code, res.Body.String())
	}
	var bootRes WindowsBootImageResult
	if err := json.Unmarshal(res.Body.Bytes(), &bootRes); err != nil || !bootRes.HasSetupExe || bootRes.SHA256 == "" {
		t.Fatalf("unexpected boot-image response: %+v err=%v", bootRes, err)
	}

	// POST /windows/install-image/prepare with boot.wim info -> 400 Bad Request
	instBody, _ := json.Marshal(WindowsInstallImageRequest{
		ID:           2,
		StorageRoot:  storage,
		RelativePath: "install.wim",
		Size:         instInfo.Size(),
		Modified:     instInfo.ModTime(),
	})
	resBad := httptest.NewRecorder()
	h.ServeHTTP(resBad, httptest.NewRequest(http.MethodPost, "/windows/install-image/prepare", bytes.NewReader(instBody)))
	if resBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for WinPE in install-image/prepare, got %d body=%s", resBad.Code, resBad.Body.String())
	}

	// Switch runner to install.wim info -> 200 OK
	windows.WIMCommands = &fakeWIMImageRunner{infoOut: map[string]string{"*": sampleInstallWIMInfo}}
	resOK := httptest.NewRecorder()
	h.ServeHTTP(resOK, httptest.NewRequest(http.MethodPost, "/windows/install-image/prepare", bytes.NewReader(instBody)))
	if resOK.Code != http.StatusOK {
		t.Fatalf("install-image prepare status=%d body=%s", resOK.Code, resOK.Body.String())
	}
	var instRes WindowsInstallImageResult
	if err := json.Unmarshal(resOK.Body.Bytes(), &instRes); err != nil || instRes.InstallFile != "install.wim" {
		t.Fatalf("unexpected install-image response: %+v err=%v", instRes, err)
	}

	// POST /windows/boot-image/remove & /windows/install-image/remove
	rmBoot := httptest.NewRecorder()
	h.ServeHTTP(rmBoot, httptest.NewRequest(http.MethodPost, "/windows/boot-image/remove", strings.NewReader(`{"id":1}`)))
	if rmBoot.Code != http.StatusNoContent {
		t.Fatalf("boot-image remove status=%d body=%s", rmBoot.Code, rmBoot.Body.String())
	}
	rmInst := httptest.NewRecorder()
	h.ServeHTTP(rmInst, httptest.NewRequest(http.MethodPost, "/windows/install-image/remove", strings.NewReader(`{"id":2}`)))
	if rmInst.Code != http.StatusNoContent {
		t.Fatalf("install-image remove status=%d body=%s", rmInst.Code, rmInst.Body.String())
	}
}

func TestPrepareBootAndInstallImageWriteStartupAssetsAndUpdateWait(t *testing.T) {
	base := canonicalTestDir(t)
	smbRoot := filepath.Join(base, "smb")
	storage := filepath.Join(smbRoot, "storage")
	if err := os.MkdirAll(storage, 0o755); err != nil {
		t.Fatal(err)
	}
	bootSrc := filepath.Join(storage, "boot.wim")
	instSrc := filepath.Join(storage, "install.wim")
	if err := os.WriteFile(bootSrc, []byte("boot-wim-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(instSrc, []byte("install-wim-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	bootInfo, _ := os.Stat(bootSrc)
	instInfo, _ := os.Stat(instSrc)

	tftpRoot := filepath.Join(base, "tftp")
	profileRoot := filepath.Join(tftpRoot, "windows-profiles")
	bootRoot := filepath.Join(tftpRoot, "windows-boot-images")
	installAssetRoot := filepath.Join(tftpRoot, "windows-install-images")
	tmpl, err := os.ReadFile("../../deploy/boot-assets/windows-profiles/omb-setup.cmd.in")
	if err != nil {
		t.Fatal(err)
	}
	customTmplPath := filepath.Join(base, "omb-setup.cmd.in")
	if err := os.WriteFile(customTmplPath, tmpl, 0o644); err != nil {
		t.Fatal(err)
	}

	m := &WindowsISOManager{
		SourceRoots:       []string{smbRoot},
		AssetRoot:         profileRoot,
		BootImageRoot:     bootRoot,
		InstallAssetRoot:  installAssetRoot,
		InstallConfigRoot: filepath.Join(base, "install-cfg"),
		InstallMountRoot:  filepath.Join(base, "mounts"),
		Template:          tmpl,
		Password:          strings.Repeat("A", 32),
		InstallMounter:    newFakeInstallMounter(),
		WIMCommands: &fakeWIMImageRunner{
			infoOut: map[string]string{
				"*": sampleBootWIMWithSetupInfo,
			},
			dirOut: map[string]string{"*": "setup.exe\n"},
		},
	}

	// 1. PrepareBootImage writes winpeshl.ini alongside boot.wim
	if _, err := m.PrepareBootImage(context.Background(), WindowsBootImageRequest{
		ID: 10, StorageRoot: storage, RelativePath: "boot.wim", Size: bootInfo.Size(), Modified: bootInfo.ModTime(),
	}); err != nil {
		t.Fatalf("PrepareBootImage: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(bootRoot, "10", "winpeshl.ini")); err != nil || !strings.Contains(string(data), "omb-setup.cmd") {
		t.Fatalf("missing boot image winpeshl.ini: err=%v data=%q", err, string(data))
	}

	// 2. PrepareInstallImage writes bare + ISO-swapped omb-setup*.cmd and winpeshl.ini
	m.WIMCommands = &fakeWIMImageRunner{infoOut: map[string]string{"*": sampleInstallWIMInfo}}
	if _, err := m.PrepareInstallImage(context.Background(), WindowsInstallImageRequest{
		ID: 20, StorageRoot: storage, RelativePath: "install.wim", Size: instInfo.Size(), Modified: instInfo.ModTime(), ISOProfileID: 17,
	}); err != nil {
		t.Fatalf("PrepareInstallImage: %v", err)
	}
	bareCmd, err := os.ReadFile(filepath.Join(installAssetRoot, "20", "omb-setup.cmd"))
	if err != nil || !strings.Contains(string(bareCmd), `X:\sources\setup.exe`) || !strings.Contains(string(bareCmd), `Y:\install-20\sources\install.wim`) {
		t.Fatalf("unexpected bare omb-setup.cmd: err=%v content=%s", err, string(bareCmd))
	}
	isoCmd, err := os.ReadFile(filepath.Join(installAssetRoot, "20", "omb-setup-iso-17.cmd"))
	if err != nil || !strings.Contains(string(isoCmd), `Y:\17\sources\setup.exe`) || !strings.Contains(string(isoCmd), `Y:\install-20\sources\install.wim`) {
		t.Fatalf("unexpected iso-swapped omb-setup-iso-17.cmd: err=%v content=%s", err, string(isoCmd))
	}
	if _, err := os.ReadFile(filepath.Join(installAssetRoot, "20", "omb-answer-setup-iso-17.cmd")); err != nil {
		t.Fatalf("missing omb-answer-setup-iso-17.cmd: %v", err)
	}

	// 3. WinPEWaitUpdater updates windows-install-images/*/omb-*.cmd
	updater := &WinPEWaitUpdater{
		CustomTemplatePath:  customTmplPath,
		DefaultTemplatePath: customTmplPath,
		ProfileRoot:         profileRoot,
	}
	if _, _, err := updater.apply(context.Background(), 45, 7, "cmd", "10.30.0.99"); err != nil {
		t.Fatalf("WinPEWaitUpdater.apply: %v", err)
	}
	for _, name := range []string{"omb-setup.cmd", "omb-answer-setup.cmd", "omb-setup-iso-17.cmd", "omb-answer-setup-iso-17.cmd"} {
		updated, err := os.ReadFile(filepath.Join(installAssetRoot, "20", name))
		if err != nil {
			t.Fatalf("read updated %s: %v", name, err)
		}
		text := string(updated)
		if !strings.Contains(text, "10.30.0.99") || !strings.Contains(text, "%OMB_ATTEMPT%/45") || !strings.Contains(text, "ping -n 8 ") {
			t.Fatalf("%s was not updated by WinPEWaitUpdater:\n%s", name, text)
		}
	}
}

func TestInspectProfileBootWIMAndHTTPEndpoint(t *testing.T) {
	assetRoot := t.TempDir()
	profileDir := filepath.Join(assetRoot, "7")
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "boot.wim"), []byte("wim"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &WindowsISOManager{
		AssetRoot: assetRoot,
		WIMCommands: &fakeWIMImageRunner{
			infoOut: map[string]string{"*": sampleADKBootWIMInfo},
		},
	}

	info, err := m.InspectProfileBootWIM(context.Background(), 7)
	if err != nil {
		t.Fatalf("InspectProfileBootWIM: %v", err)
	}
	if !info.Known || len(info.Images) == 0 || info.Images[0].Build == 0 {
		t.Fatalf("unexpected boot.wim info: %+v", info)
	}
	if _, err := m.InspectProfileBootWIM(context.Background(), 999); err == nil {
		t.Fatalf("expected error for missing profile boot.wim")
	}

	h := HandlerWithManagers(nil, nil, m)
	req := httptest.NewRequest(http.MethodPost, "/windows/profile/inspect-boot", strings.NewReader(`{"id":7}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /windows/profile/inspect-boot = %d, body=%s", rec.Code, rec.Body.String())
	}
	var decoded WindowsWIMInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !decoded.Known || len(decoded.Images) == 0 || decoded.Images[0].Build != info.Images[0].Build {
		t.Fatalf("decoded info = %+v", decoded)
	}

	badReq := httptest.NewRequest(http.MethodPost, "/windows/profile/inspect-boot", strings.NewReader(`{"id":0}`))
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for id=0, got %d", badRec.Code)
	}
}

func TestSystemdInstallImageMounterBindAndUnmount(t *testing.T) {
	root := t.TempDir()
	unitDir := filepath.Join(root, "systemd")
	source := filepath.Join(root, "iso", "Win 11", "install.wim")
	target := filepath.Join(root, "mnt", "omb-iso", "profiles", "install-7", "sources", "install.wim")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("wim"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	sc := &recordingSystemctl{}
	m := &WindowsISOManager{
		InstallUnitDir: unitDir,
		Systemctl:      sc,
	}
	mounter := m.installMounter()
	if _, ok := mounter.(systemdInstallImageMounter); !ok {
		t.Fatalf("expected systemdInstallImageMounter when Systemctl is set, got %T", mounter)
	}
	sm := mounter.(systemdInstallImageMounter)
	sm.fallback = noopInstallImageMounter{}

	if err := sm.BindMountRO(context.Background(), source, target); err != nil {
		t.Fatalf("BindMountRO: %v", err)
	}
	unitName := systemdMountUnitName(target)
	unitPath := filepath.Join(unitDir, unitName)
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read mount unit: %v", err)
	}
	text := string(raw)
	for _, want := range []string{
		"What=" + source,
		"Where=" + target,
		"Type=none",
		"Options=bind,ro,nosuid,nodev,noexec",
		`RequiresMountsFor="` + filepath.Dir(source) + `"`,
		"WantedBy=multi-user.target",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("mount unit missing %q:\n%s", want, text)
		}
	}
	if len(sc.calls) != 3 || sc.calls[0][0] != "daemon-reload" || sc.calls[1][0] != "restart" || sc.calls[2][0] != "enable" {
		t.Fatalf("unexpected systemctl calls: %#v", sc.calls)
	}

	sc.calls = nil
	if err := sm.Unmount(context.Background(), target); err != nil {
		t.Fatalf("Unmount: %v", err)
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("expected unit file %s to be removed, err=%v", unitPath, err)
	}
	if len(sc.calls) != 2 || sc.calls[0][0] != "disable" || sc.calls[1][0] != "daemon-reload" {
		t.Fatalf("unexpected unmount systemctl calls: %#v", sc.calls)
	}
}

type noopInstallImageMounter struct{}

func (noopInstallImageMounter) IsMounted(context.Context, string) (bool, error)   { return false, nil }
func (noopInstallImageMounter) BindMountRO(context.Context, string, string) error { return nil }
func (noopInstallImageMounter) Unmount(context.Context, string) error             { return nil }
