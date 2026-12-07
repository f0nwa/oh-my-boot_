package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/localstorage"
)

type fakeLocalMountSystemctl struct {
	calls [][]string
	fail  map[string]error
}

func (f *fakeLocalMountSystemctl) Run(_ context.Context, args ...string) error {
	cp := append([]string(nil), args...)
	f.calls = append(f.calls, cp)
	if f.fail != nil {
		key := strings.Join(args, " ")
		if err, ok := f.fail[key]; ok {
			return err
		}
	}
	return nil
}

func TestLocalMountManagerMountCreatesNewDirRW(t *testing.T) {
	fakeRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fakeRoot, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(t.TempDir(), "local-mounts")
	unitDir := filepath.Join(t.TempDir(), "units")
	mountRoot := filepath.Join(t.TempDir(), "omb-local")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sys := &fakeLocalMountSystemctl{}
	var chownedPath string
	mgr := &LocalMountManager{
		RootDir:    fakeRoot,
		ConfigDir:  configDir,
		UnitDir:    unitDir,
		MountRoot:  mountRoot,
		Systemctl:  sys,
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sda3 / ext4 rw 0 0\n/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		ChownImages: func(path string) error {
			chownedPath = path
			return nil
		},
		ReadProbe:  func(path string) error { return nil },
		WriteProbe: func(path string) error { return nil },
	}

	res, err := mgr.Mount(context.Background(), LocalMountRequest{
		Key:             "data_iso",
		HostPath:        "/data/iso",
		CreateIfMissing: true,
	})
	if err != nil {
		t.Fatalf("Mount failed: %v", err)
	}
	if !res.Writable || res.MountPoint != "/data" || res.FSType != "ext4" {
		t.Fatalf("unexpected MountResult: %+v", res)
	}
	if res.MountTarget != filepath.Join(mountRoot, "data_iso") {
		t.Fatalf("MountTarget = %q, want %q", res.MountTarget, filepath.Join(mountRoot, "data_iso"))
	}
	if chownedPath != filepath.Join(fakeRoot, "data", "iso") {
		t.Fatalf("expected ChownImages on created dir, got %q", chownedPath)
	}
	unitPath := filepath.Join(unitDir, localstorage.MountUnitName(res.MountTarget))
	unitBytes, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("unit file missing: %v", err)
	}
	unitText := string(unitBytes)
	if !strings.Contains(unitText, "RequiresMountsFor=/data\n") || !strings.Contains(unitText, "Options=bind,nosuid,nodev,noexec\n") {
		t.Fatalf("unexpected unit content:\n%s", unitText)
	}
}

func TestLocalMountManagerExistingReadOnlyPreservesPerms(t *testing.T) {
	fakeRoot := t.TempDir()
	existing := filepath.Join(fakeRoot, "data", "ro-isos")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	unitDir := filepath.Join(t.TempDir(), "units")
	os.MkdirAll(unitDir, 0o755)
	chownCalled := false
	mgr := &LocalMountManager{
		RootDir:   fakeRoot,
		ConfigDir: filepath.Join(t.TempDir(), "cfg"),
		UnitDir:   unitDir,
		MountRoot: filepath.Join(t.TempDir(), "mnt"),
		Systemctl: &fakeLocalMountSystemctl{},
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		ChownImages: func(string) error {
			chownCalled = true
			return nil
		},
		ReadProbe:  func(string) error { return nil },
		WriteProbe: func(string) error { return os.ErrPermission },
	}

	res, err := mgr.Mount(context.Background(), LocalMountRequest{
		Key:             "ro_isos",
		HostPath:        "/data/ro-isos",
		CreateIfMissing: true,
	})
	if err != nil {
		t.Fatalf("Mount RO failed: %v", err)
	}
	if res.Writable {
		t.Fatal("expected Writable=false for read-only folder")
	}
	if chownCalled {
		t.Fatal("must not chown an already existing directory")
	}
	unitBytes, err := os.ReadFile(filepath.Join(unitDir, localstorage.MountUnitName(res.MountTarget)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unitBytes), "Options=bind,ro,nosuid,nodev,noexec\n") {
		t.Fatalf("expected bind,ro unit options, got:\n%s", string(unitBytes))
	}
}

func TestLocalMountManagerExistingUnreadableReturnsClearError(t *testing.T) {
	fakeRoot := t.TempDir()
	existing := filepath.Join(fakeRoot, "data", "secret")
	if err := os.MkdirAll(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	chownCalled := false
	mgr := &LocalMountManager{
		RootDir:   fakeRoot,
		ConfigDir: filepath.Join(t.TempDir(), "cfg"),
		UnitDir:   t.TempDir(),
		MountRoot: t.TempDir(),
		Systemctl: &fakeLocalMountSystemctl{},
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		ChownImages: func(string) error {
			chownCalled = true
			return nil
		},
		ReadProbe: func(string) error { return errors.New("permission denied") },
	}

	_, err := mgr.Mount(context.Background(), LocalMountRequest{
		Key:             "secret",
		HostPath:        "/data/secret",
		CreateIfMissing: true,
	})
	if err == nil {
		t.Fatal("expected error for unreadable existing directory")
	}
	if chownCalled {
		t.Fatal("must not chown an unreadable existing directory")
	}
	if !strings.Contains(err.Error(), "omb-images") {
		t.Fatalf("expected clear error mentioning omb-images, got: %v", err)
	}
}

func TestLocalMountManagerRejectsOverlapWithDataRootAndExisting(t *testing.T) {
	fakeRoot := t.TempDir()
	os.MkdirAll(filepath.Join(fakeRoot, "data", "omb", "iso"), 0o755)
	os.MkdirAll(filepath.Join(fakeRoot, "data", "archive", "sub"), 0o755)

	dataRootPath := filepath.Join(t.TempDir(), "data-root.json")
	if err := localstorage.SaveDataRootState(dataRootPath, localstorage.DataRootState{DataDir: "/data/omb"}); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	mgr := &LocalMountManager{
		RootDir:           fakeRoot,
		ConfigDir:         cfgDir,
		UnitDir:           t.TempDir(),
		MountRoot:         t.TempDir(),
		DataRootStatePath: dataRootPath,
		Systemctl:         &fakeLocalMountSystemctl{},
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		ReadProbe:  func(string) error { return nil },
		WriteProbe: func(string) error { return nil },
	}

	if _, err := mgr.Mount(context.Background(), LocalMountRequest{Key: "overlap1", HostPath: "/data/omb/iso"}); err == nil {
		t.Fatal("expected error when overlapping data_dir")
	}
	if _, err := mgr.Mount(context.Background(), LocalMountRequest{Key: "arch", HostPath: "/data/archive"}); err != nil {
		t.Fatalf("first mount failed: %v", err)
	}
	if _, err := mgr.Mount(context.Background(), LocalMountRequest{Key: "arch2", HostPath: "/data/archive/sub"}); err == nil {
		t.Fatal("expected error when overlapping existing local mount")
	}
}

func TestLocalMountManagerRemoveKeepsHostFiles(t *testing.T) {
	fakeRoot := t.TempDir()
	hostDir := filepath.Join(fakeRoot, "data", "keep")
	os.MkdirAll(hostDir, 0o755)
	sentinel := filepath.Join(hostDir, "win11.iso")
	os.WriteFile(sentinel, []byte("iso-data"), 0o644)

	unitDir := t.TempDir()
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	mntRoot := filepath.Join(t.TempDir(), "mnt")
	mgr := &LocalMountManager{
		RootDir:   fakeRoot,
		ConfigDir: cfgDir,
		UnitDir:   unitDir,
		MountRoot: mntRoot,
		Systemctl: &fakeLocalMountSystemctl{},
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		ReadProbe:  func(string) error { return nil },
		WriteProbe: func(string) error { return nil },
	}

	res, err := mgr.Mount(context.Background(), LocalMountRequest{Key: "keep", HostPath: "/data/keep"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Remove(context.Background(), "keep"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("host file was deleted or damaged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(unitDir, localstorage.MountUnitName(res.MountTarget))); !os.IsNotExist(err) {
		t.Fatal("expected unit file to be removed")
	}
	if _, err := os.Stat(filepath.Join(cfgDir, "keep.json")); !os.IsNotExist(err) {
		t.Fatal("expected config file to be removed")
	}
}

func TestAgentHTTPLocalDisksAndLocalMounts(t *testing.T) {
	fakeRoot := t.TempDir()
	os.MkdirAll(filepath.Join(fakeRoot, "data", "iso"), 0o755)
	dataRootPath := filepath.Join(t.TempDir(), "data-root.json")
	_ = localstorage.SaveDataRootState(dataRootPath, localstorage.DataRootState{
		DataDir:    "/data/omb",
		MountPoint: "/data",
		FSType:     "ext4",
	})
	mgr := &LocalMountManager{
		RootDir:           fakeRoot,
		ConfigDir:         filepath.Join(t.TempDir(), "cfg"),
		UnitDir:           t.TempDir(),
		MountRoot:         t.TempDir(),
		DataRootStatePath: dataRootPath,
		Systemctl:         &fakeLocalMountSystemctl{},
		DiscoverDisks: func() ([]localstorage.MountedDisk, error) {
			return []localstorage.MountedDisk{{MountPoint: "/data", Device: "/dev/sdb1", FSType: "ext4", TotalBytes: 200 << 30, FreeBytes: 194 << 30, UsedPercent: 3}}, nil
		},
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		ReadProbe:  func(string) error { return nil },
		WriteProbe: func(string) error { return nil },
	}
	h := HandlerWithLocalMounts(http.NotFoundHandler(), mgr)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/local-disks", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /local-disks = %d: %s", rec.Code, rec.Body.String())
	}
	var resp LocalDisksResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.DataRoot == nil || resp.DataRoot.DataDir != "/data/omb" || len(resp.Disks) != 1 {
		t.Fatalf("unexpected /local-disks response: %+v", resp)
	}

	body := bytes.NewBufferString(`{"key":"extra","host_path":"/data/iso","create_if_missing":false}`)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/local-mounts/mount", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /local-mounts/mount = %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/local-mounts/remove", bytes.NewBufferString(`{"key":"extra"}`)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /local-mounts/remove = %d: %s", rec.Code, rec.Body.String())
	}
}
