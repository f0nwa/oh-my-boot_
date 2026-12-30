package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectMountedDebianRepoISO(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, ".disk", "info"), []byte(`Debian GNU/Linux 12.10.0 "Bookworm" - Official amd64 DVD Binary-1 with firmware 20250315-10:22`))
	mustMkdirAll(t, filepath.Join(root, "pool", "main", "a"))
	mustWriteFile(t, filepath.Join(root, "dists", "bookworm", "Release"), []byte("Suite: stable\nCodename: bookworm\n"))
	mustWriteFile(t, filepath.Join(root, "EFI", "boot", "bootx64.efi"), []byte("MZ-shim-stub"))

	got, err := inspectMountedLinuxISO(root)
	if err != nil {
		t.Fatalf("inspectMountedLinuxISO: %v", err)
	}
	if got.Family != "debian_repo" || got.Distro != "debian" || got.Version != "12.10.0" || got.Codename != "bookworm" || got.Edition != "dvd" {
		t.Fatalf("unexpected detection: %+v", got)
	}
	if !got.Meta.HasPool || !got.Meta.HasDists || got.Meta.ShimPath == "" {
		t.Fatalf("unexpected meta: %+v", got.Meta)
	}
}

func TestInspectMountedDebianNetbootISO(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "linux"), []byte("kernel-bytes"))
	mustWriteFile(t, filepath.Join(root, "initrd.gz"), []byte("initrd-bytes"))
	mustWriteFile(t, filepath.Join(root, "boot", "grub", "grub.cfg"), []byte("menuentry 'Install Debian 12.10 bookworm' {\n}\n"))
	mustWriteFile(t, filepath.Join(root, "boot", "grub", "efi.img"), []byte("fat-efi-img"))

	got, err := inspectMountedLinuxISO(root)
	if err != nil {
		t.Fatalf("inspectMountedLinuxISO: %v", err)
	}
	if got.Family != "debian_netboot" || got.Distro != "debian" || got.Codename != "bookworm" || got.Version != "12.10" || got.Edition != "mini" {
		t.Fatalf("unexpected detection: %+v", got)
	}
	if got.Meta.KernelPath != "linux" || got.Meta.InitrdPath != "initrd.gz" || !got.Meta.ShimInEFIImg || got.Meta.EFIImgPath != "boot/grub/efi.img" {
		t.Fatalf("unexpected meta: %+v", got.Meta)
	}
}

type fakeLinuxMounter struct {
	populate func(source, target string) error
	mounted  map[string]string
}

func (f *fakeLinuxMounter) Mount(_ context.Context, source, target string) error {
	if f.mounted == nil {
		f.mounted = map[string]string{}
	}
	f.mounted[target] = source
	if f.populate != nil {
		return f.populate(source, target)
	}
	return nil
}

func (f *fakeLinuxMounter) IsMounted(_ context.Context, target string) (bool, error) {
	_, ok := f.mounted[target]
	return ok, nil
}

func (f *fakeLinuxMounter) Unmount(_ context.Context, target string) error {
	delete(f.mounted, target)
	return nil
}

func TestLinuxISOManagerPrepareAndReadShim(t *testing.T) {
	base := t.TempDir()
	isoDir := filepath.Join(base, "iso")
	mustMkdirAll(t, isoDir)
	isoPath := filepath.Join(isoDir, "debian-mini.iso")
	isoBytes := []byte("fake-debian-mini-iso-content")
	mustWriteFile(t, isoPath, isoBytes)
	info, err := os.Stat(isoPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(isoBytes)
	isoSHA := hex.EncodeToString(sum[:])

	assetRoot := filepath.Join(base, "assets")
	mountRoot := filepath.Join(base, "mnt")
	mounter := &fakeLinuxMounter{
		populate: func(_ string, target string) error {
			mustWriteFile(t, filepath.Join(target, "linux"), []byte("vmlinuz-data"))
			mustWriteFile(t, filepath.Join(target, "initrd.gz"), []byte("initrd-data"))
			mustWriteFile(t, filepath.Join(target, "EFI", "boot", "bootx64.efi"), []byte("MZ-debian-shim"))
			mustWriteFile(t, filepath.Join(target, "boot", "grub", "grub.cfg"), []byte("Debian bookworm"))
			return nil
		},
	}

	mgr := &LinuxISOManager{
		SourceRoots: []string{base},
		LocalRoot:   isoDir,
		AssetRoot:   assetRoot,
		MountRoot:   mountRoot,
		Mounter:     mounter,
	}

	req := LinuxISOPrepareRequest{
		WindowsISORequest: WindowsISORequest{
			ID:           42,
			StorageRoot:  isoDir,
			RelativePath: "debian-mini.iso",
			Size:         info.Size(),
			Modified:    info.ModTime(),
		},
		SHA256: isoSHA,
		Family: "debian_netboot",
	}

	h := HandlerWithLinuxISO(http.NotFoundHandler(), mgr)
	body, _ := json.Marshal(req)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/linux-iso/prepare", bytes.NewReader(body)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("prepare status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Read shim via HTTP handler.
	recShim := httptest.NewRecorder()
	h.ServeHTTP(recShim, httptest.NewRequest(http.MethodGet, "/linux-iso/shim/42/"+isoSHA, nil))
	if recShim.Code != http.StatusOK || recShim.Body.String() != "MZ-debian-shim" {
		t.Fatalf("shim status = %d, body = %q", recShim.Code, recShim.Body.String())
	}

	// Verify vmlinuz and initrd exist.
	if got, err := os.ReadFile(filepath.Join(assetRoot, "42", isoSHA, "vmlinuz")); err != nil || string(got) != "vmlinuz-data" {
		t.Fatalf("vmlinuz = %q, err = %v", string(got), err)
	}
	if got, err := os.ReadFile(filepath.Join(assetRoot, "42", isoSHA, "initrd")); err != nil || string(got) != "initrd-data" {
		t.Fatalf("initrd = %q, err = %v", string(got), err)
	}

	// Unmount & cleanup.
	recUnm := httptest.NewRecorder()
	h.ServeHTTP(recUnm, httptest.NewRequest(http.MethodPost, "/linux-iso/unmount", bytes.NewReader([]byte(`{"id":42}`))))
	if recUnm.Code != http.StatusNoContent {
		t.Fatalf("unmount status = %d, body = %s", recUnm.Code, recUnm.Body.String())
	}
	if _, err := os.Stat(filepath.Join(assetRoot, "42")); !os.IsNotExist(err) {
		t.Fatalf("expected source dir removed, err=%v", err)
	}
}

func TestInspectMountedLiveLinuxISOs(t *testing.T) {
	t.Run("SystemRescue", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "sysresccd", "boot", "x86_64", "vmlinuz"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "sysresccd", "boot", "x86_64", "sysresccd.img"), []byte("i"))
		mustWriteFile(t, filepath.Join(root, "sysresccd", "x86_64", "airootfs.sfs"), []byte("sfs"))
		mustWriteFile(t, filepath.Join(root, "sysresccd", "version"), []byte("11.02\n"))
		mustWriteFile(t, filepath.Join(root, "EFI", "boot", "bootx64.efi"), []byte("MZ"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "live_sysrescue" || got.Distro != "sysrescue" || got.Version != "11.02" || got.Meta.SquashFSPath != "sysresccd/x86_64/airootfs.sfs" {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("Clonezilla", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "live", "vmlinuz"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "live", "initrd.img"), []byte("i"))
		mustWriteFile(t, filepath.Join(root, "live", "filesystem.squashfs"), []byte("sq"))
		mustWriteFile(t, filepath.Join(root, "Clonezilla-Live-Version"), []byte("clonezilla-live-3.2.0-5-amd64\n"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "live_clonezilla" || got.Distro != "clonezilla" || got.Version != "3.2.0" {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("GParted", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "live", "vmlinuz"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "live", "initrd.img"), []byte("i"))
		mustWriteFile(t, filepath.Join(root, "live", "filesystem.squashfs"), []byte("sq"))
		mustWriteFile(t, filepath.Join(root, "GParted-Live-Version"), []byte("gparted-live-1.6.0-10-amd64\n"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "live_gparted" || got.Distro != "gparted" || got.Version != "1.6.0" {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("DebianLive", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "live", "vmlinuz-6.1.0-31-amd64"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "live", "initrd.img-6.1.0-31-amd64"), []byte("i"))
		mustWriteFile(t, filepath.Join(root, "live", "filesystem.squashfs"), []byte("sq"))
		mustWriteFile(t, filepath.Join(root, ".disk", "info"), []byte(`Official Debian GNU/Linux Live 12.10.0 standard 2025-03-15 (bookworm)`))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "live_debian" || got.Distro != "debian" || got.Version != "12.10.0" || got.Codename != "bookworm" || got.Meta.KernelPath != "live/vmlinuz-6.1.0-31-amd64" {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("RockyLinuxDVD", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "images", "pxeboot", "vmlinuz"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "images", "pxeboot", "initrd.img"), []byte("i"))
		mustMkdirAll(t, filepath.Join(root, "BaseOS", "repodata"))
		mustWriteFile(t, filepath.Join(root, ".treeinfo"), []byte("[general]\nfamily = Rocky Linux\nversion = 9.5\narch = x86_64\n"))
		mustWriteFile(t, filepath.Join(root, "EFI", "BOOT", "BOOTX64.EFI"), []byte("MZ"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "rhel_anaconda" || got.Distro != "rocky" || got.Version != "9.5" || got.Edition != "dvd" || !got.Meta.HasLocalRepo || got.Meta.ShimPath == "" {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("FedoraBootISO", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "images", "pxeboot", "vmlinuz"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "images", "pxeboot", "initrd.img"), []byte("i"))
		mustWriteFile(t, filepath.Join(root, ".treeinfo"), []byte("[general]\nfamily = Fedora\nversion = 41\narch = x86_64\n"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "rhel_anaconda" || got.Distro != "fedora" || got.Version != "41" || got.Edition != "boot" || got.Meta.HasLocalRepo {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("RedOS", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "images", "pxeboot", "vmlinuz"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "images", "pxeboot", "initrd.img"), []byte("i"))
		mustMkdirAll(t, filepath.Join(root, "Packages"))
		mustWriteFile(t, filepath.Join(root, ".treeinfo"), []byte("[general]\nfamily = RED OS\nversion = 8.0\narch = x86_64\n"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "rhel_anaconda" || got.Distro != "redos" || got.Version != "8.0" || !got.Meta.HasLocalRepo {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("AstraLinuxSE", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "netinst", "linux"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "netinst", "initrd.gz"), []byte("i"))
		mustMkdirAll(t, filepath.Join(root, "pool", "main"))
		mustWriteFile(t, filepath.Join(root, "dists", "1.7_x86-64", "Release"), []byte("Codename: 1.7_x86-64\n"))
		mustWriteFile(t, filepath.Join(root, ".disk", "info"), []byte("Astra Linux Special Edition 1.7.5 (smolensk) amd64"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "astra_installer" || got.Distro != "astra" || got.Version != "1.7.5" || !got.Meta.HasLocalRepo {
			t.Fatalf("unexpected: %+v", got)
		}
	})
	t.Run("ALTLinuxServer", func(t *testing.T) {
		root := t.TempDir()
		mustWriteFile(t, filepath.Join(root, "boot", "vmlinuz"), []byte("k"))
		mustWriteFile(t, filepath.Join(root, "boot", "full.cz"), []byte("i"))
		mustWriteFile(t, filepath.Join(root, "altinst"), []byte("sq"))
		mustWriteFile(t, filepath.Join(root, ".disk", "info"), []byte("ALT Server 10.4 x86_64"))
		got, err := inspectMountedLinuxISO(root)
		if err != nil {
			t.Fatal(err)
		}
		if got.Family != "alt_propagator" || got.Distro != "alt" || got.Version != "10.4" || got.Edition != "server" {
			t.Fatalf("unexpected: %+v", got)
		}
	})
}

func mustMkdirAll(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWriteFile(t *testing.T, p string, data []byte) {
	t.Helper()
	mustMkdirAll(t, filepath.Dir(p))
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

type recordingSystemctl struct {
	calls [][]string
}

func (r *recordingSystemctl) Run(_ context.Context, args ...string) error {
	cp := make([]string, len(args))
	copy(cp, args)
	r.calls = append(r.calls, cp)
	return nil
}

func TestLinuxISOManagerPersistentSystemdMount(t *testing.T) {
	root := t.TempDir()
	mountRoot := filepath.Join(root, "mnt", "omb-linux")
	unitDir := filepath.Join(root, "systemd")
	isoPath := filepath.Join(root, "iso", "Astra Linux 1.7.iso")
	mustWriteFile(t, isoPath, []byte("fake-iso"))

	sc := &recordingSystemctl{}
	m := &LinuxISOManager{
		MountRoot: mountRoot,
		AssetRoot: filepath.Join(root, "assets"),
		UnitDir:   unitDir,
		Systemctl: sc,
		Mounter:   noopMounter{},
	}

	target := filepath.Join(mountRoot, "42")
	if err := m.mountPersistentISO(context.Background(), 42, isoPath, target); err != nil {
		t.Fatalf("mountPersistentISO: %v", err)
	}

	unitName := systemdMountUnitName(target)
	unitPath := filepath.Join(unitDir, unitName)
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read mount unit: %v", err)
	}
	unitText := string(raw)
	for _, want := range []string{
		"What=" + isoPath,
		"Where=" + target,
		"Type=auto",
		"Options=loop,ro,nosuid,nodev,noexec",
		`RequiresMountsFor="` + filepath.Dir(isoPath) + `"`,
		"WantedBy=multi-user.target",
	} {
		if !strings.Contains(unitText, want) {
			t.Fatalf("mount unit missing %q:\n%s", want, unitText)
		}
	}
	if len(sc.calls) != 3 || sc.calls[0][0] != "daemon-reload" || sc.calls[1][0] != "restart" || sc.calls[2][0] != "enable" {
		t.Fatalf("unexpected systemctl calls: %#v", sc.calls)
	}

	sc.calls = nil
	if err := m.Unmount(context.Background(), 42); err != nil {
		t.Fatalf("Unmount: %v", err)
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("expected unit file %s to be removed, err=%v", unitPath, err)
	}
	if len(sc.calls) != 2 || sc.calls[0][0] != "disable" || sc.calls[1][0] != "daemon-reload" {
		t.Fatalf("unexpected unmount systemctl calls: %#v", sc.calls)
	}
}

type noopMounter struct{}

func (noopMounter) IsMounted(context.Context, string) (bool, error) { return false, nil }
func (noopMounter) Mount(context.Context, string, string) error     { return nil }
func (noopMounter) Unmount(context.Context, string) error           { return nil }
