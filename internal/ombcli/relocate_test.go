package ombcli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omb/internal/localstorage"
	"omb/internal/setup"
)

type relocateRunnerFunc func(ctx context.Context, spec setup.CmdSpec) ([]byte, error)

func (f relocateRunnerFunc) Run(ctx context.Context, spec setup.CmdSpec) ([]byte, error) {
	return f(ctx, spec)
}

func seedFakeOMBData(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"var/lib/omb/images/iso/win11.iso":         "iso-payload-data",
		"srv/omb/tftp/windows/wimboot":             "wimboot-bin",
		"var/lib/omb/agent/drivers/pkg1/net.inf":   "driver-inf",
		"var/lib/omb/agent/uefica-usb/cache.bin":   "usb-cache",
		"etc/omb/control.env":                      "OMB_CONTROL_LISTEN=192.168.10.135:8443\n",
	}
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "var/lib/omb/deployment"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRelocateDataSuccessCopiesSwitchesAndRecordsBackup(t *testing.T) {
	root := t.TempDir()
	seedFakeOMBData(t, root)
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	var cmds [][]string
	app := &App{
		RootDir:  root,
		StateDir: filepath.Join(root, "var/lib/omb/deployment"),
		Lang:     "ru",
		Out:      &out,
		ErrOut:   &out,
		Euid:     func() int { return 0 },
		Now:      func() time.Time { return time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC) },
		Runner: relocateRunnerFunc(func(_ context.Context, spec setup.CmdSpec) ([]byte, error) {
			cmds = append(cmds, append([]string{spec.Name}, spec.Args...))
			return nil, nil
		}),
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sda3 / ext4 rw 0 0\n/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		FreeSpace:   func(string) (uint64, error) { return 200 << 30, nil },
		HealthCheck: func(context.Context, string) error { return nil },
	}

	if err := app.RelocateData(context.Background(), RelocateOptions{TargetDir: "/data/omb", Yes: true}); err != nil {
		t.Fatalf("RelocateData failed: %v\noutput:\n%s", err, out.String())
	}

	osDrvMountUnit := localstorage.MountUnitName("/mnt/omb-iso/profiles/os-drivers")
	stoppedOSDrv, startedOSDrv := false, false
	for _, c := range cmds {
		if len(c) == 3 && c[0] == "systemctl" && c[1] == "stop" && c[2] == osDrvMountUnit {
			stoppedOSDrv = true
		}
		if len(c) == 3 && c[0] == "systemctl" && c[1] == "start" && c[2] == osDrvMountUnit {
			startedOSDrv = true
		}
	}
	if !stoppedOSDrv || !startedOSDrv {
		t.Fatalf("expected relocate-data to stop and restart %s (stopped=%v started=%v)", osDrvMountUnit, stoppedOSDrv, startedOSDrv)
	}

	// Verify copied files exist in /data/omb
	if raw, err := os.ReadFile(filepath.Join(root, "data/omb/iso/win11.iso")); err != nil || string(raw) != "iso-payload-data" {
		t.Fatalf("copied ISO missing or corrupted: err=%v raw=%q", err, string(raw))
	}
	if raw, err := os.ReadFile(filepath.Join(root, "data/omb/tftp/windows/wimboot")); err != nil || string(raw) != "wimboot-bin" {
		t.Fatalf("copied tftp missing: err=%v", err)
	}

	// Verify 4 mount units + data-root.json + backup
	for _, b := range localstorage.CoreDataBindings {
		uPath := filepath.Join(root, "etc/systemd/system", localstorage.MountUnitName(b.Target))
		if _, err := os.Stat(uPath); err != nil {
			t.Fatalf("missing mount unit %s: %v", uPath, err)
		}
	}
	st, err := localstorage.LoadDataRootState(filepath.Join(root, "etc/omb/data-root.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st.DataDir != "/data/omb" || st.MountPoint != "/data" || st.PreviousBackup == "" {
		t.Fatalf("unexpected data-root.json: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(st.PreviousBackup, "iso/win11.iso")); err != nil {
		t.Fatalf("expected original ISO in backup %s: %v", st.PreviousBackup, err)
	}

	// Test --status and --cleanup-old
	out.Reset()
	if err := app.RelocateData(context.Background(), RelocateOptions{Status: true}); err != nil {
		t.Fatalf("--status failed: %v", err)
	}
	if !strings.Contains(out.String(), "/data/omb") {
		t.Fatalf("--status output missing /data/omb:\n%s", out.String())
	}

	backupPath := st.PreviousBackup
	if err := app.RelocateData(context.Background(), RelocateOptions{CleanupOld: true, Yes: true}); err != nil {
		t.Fatalf("--cleanup-old failed: %v", err)
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("expected backup %s to be deleted", backupPath)
	}
	st2, _ := localstorage.LoadDataRootState(filepath.Join(root, "etc/omb/data-root.json"))
	if st2.PreviousBackup != "" {
		t.Fatalf("expected PreviousBackup cleared, got %q", st2.PreviousBackup)
	}
}

func TestRelocateDataRollsBackOnHealthCheckFailure(t *testing.T) {
	root := t.TempDir()
	seedFakeOMBData(t, root)
	os.MkdirAll(filepath.Join(root, "data"), 0o755)

	var out bytes.Buffer
	app := &App{
		RootDir:  root,
		StateDir: filepath.Join(root, "var/lib/omb/deployment"),
		Lang:     "en",
		Out:      &out,
		ErrOut:   &out,
		Euid:     func() int { return 0 },
		Now:      func() time.Time { return time.Date(2026, 12, 3, 21, 5, 0, 0, time.UTC) },
		Runner: relocateRunnerFunc(func(_ context.Context, _ setup.CmdSpec) ([]byte, error) {
			return nil, nil
		}),
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		FreeSpace:   func(string) (uint64, error) { return 200 << 30, nil },
		HealthCheck: func(context.Context, string) error { return errors.New("https probe failed") },
	}

	err := app.RelocateData(context.Background(), RelocateOptions{TargetDir: "/data/omb", Yes: true})
	if err == nil {
		t.Fatal("expected error when health check fails")
	}

	// Original data must be restored in place and mount units/state removed.
	if raw, err := os.ReadFile(filepath.Join(root, "var/lib/omb/images/iso/win11.iso")); err != nil || string(raw) != "iso-payload-data" {
		t.Fatalf("original ISO not restored after rollback: err=%v raw=%q", err, string(raw))
	}
	if _, err := os.Stat(filepath.Join(root, "etc/omb/data-root.json")); !os.IsNotExist(err) {
		t.Fatal("data-root.json must be removed on rollback")
	}
	for _, b := range localstorage.CoreDataBindings {
		uPath := filepath.Join(root, "etc/systemd/system", localstorage.MountUnitName(b.Target))
		if _, err := os.Stat(uPath); !os.IsNotExist(err) {
			t.Fatalf("mount unit %s must be removed on rollback", uPath)
		}
	}
}

func TestRelocateDataRejectsNonEmptyOrInsufficientSpaceOrPendingUpdate(t *testing.T) {
	root := t.TempDir()
	seedFakeOMBData(t, root)
	os.MkdirAll(filepath.Join(root, "data/nonempty"), 0o755)
	os.WriteFile(filepath.Join(root, "data/nonempty/a.txt"), []byte("x"), 0o644)

	var out bytes.Buffer
	app := &App{
		RootDir:  root,
		StateDir: filepath.Join(root, "var/lib/omb/deployment"),
		Out:      &out,
		ErrOut:   &out,
		Euid:     func() int { return 0 },
		FreeSpace: func(string) (uint64, error) {
			return 100 << 20, nil // 100 MiB < 512 MiB margin
		},
	}

	if err := app.RelocateData(context.Background(), RelocateOptions{TargetDir: "/data/nonempty", Yes: true}); err == nil {
		t.Fatal("expected error for non-empty target")
	}
	if err := app.RelocateData(context.Background(), RelocateOptions{TargetDir: "/data/fresh", Yes: true}); err == nil {
		t.Fatal("expected error for insufficient free space")
	}
	os.WriteFile(filepath.Join(root, "var/lib/omb/deployment/PENDING"), []byte("1"), 0o600)
	app.FreeSpace = func(string) (uint64, error) { return 200 << 30, nil }
	if err := app.RelocateData(context.Background(), RelocateOptions{TargetDir: "/data/fresh", Yes: true}); err == nil {
		t.Fatal("expected error when PENDING marker exists")
	}
}

func TestCopyTreePreservesOwnershipForDirsFilesAndSymlinks(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "data.bin"), []byte("payload"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("data.bin", filepath.Join(src, "sub", "link.bin")); err != nil {
		t.Fatal(err)
	}

	chowned := map[string]bool{}
	err := copyTreeWithChown(src, dst, func(path string, uid, gid int) error {
		rel, relErr := filepath.Rel(dst, path)
		if relErr != nil {
			return relErr
		}
		chowned[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		t.Fatalf("copyTreeWithChown: %v", err)
	}
	for _, want := range []string{".", "sub", "sub/data.bin", "sub/link.bin"} {
		if !chowned[want] {
			t.Fatalf("expected lchown for %q, got %v", want, chowned)
		}
	}
}

func TestRelocateDataRecalculatesSizeAfterStoppingServices(t *testing.T) {
	root := t.TempDir()
	seedFakeOMBData(t, root)
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}

	extraWritten := false
	var out bytes.Buffer
	app := &App{
		RootDir:  root,
		StateDir: filepath.Join(root, "var/lib/omb/deployment"),
		Lang:     "en",
		Out:      &out,
		ErrOut:   &out,
		Euid:     func() int { return 0 },
		Now:      func() time.Time { return time.Date(2026, 12, 7, 18, 30, 0, 0, time.UTC) },
		Runner: relocateRunnerFunc(func(_ context.Context, spec setup.CmdSpec) ([]byte, error) {
			// Simulate a file finishing upload right as omb-control is being stopped.
			if !extraWritten && spec.Name == "systemctl" && len(spec.Args) >= 2 && spec.Args[0] == "stop" {
				extraWritten = true
				_ = os.WriteFile(filepath.Join(root, "var/lib/omb/images/iso/late.iso"), []byte("late-upload"), 0o644)
			}
			return nil, nil
		}),
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sda3 / ext4 rw 0 0\n/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
		FreeSpace:   func(string) (uint64, error) { return 200 << 30, nil },
		HealthCheck: func(context.Context, string) error { return nil },
	}

	if err := app.RelocateData(context.Background(), RelocateOptions{TargetDir: "/data/omb", Yes: true}); err != nil {
		t.Fatalf("RelocateData should succeed when file appears before services stop: %v\noutput:\n%s", err, out.String())
	}
	if raw, err := os.ReadFile(filepath.Join(root, "data/omb/iso/late.iso")); err != nil || string(raw) != "late-upload" {
		t.Fatalf("late file missing in relocated data: err=%v raw=%q", err, string(raw))
	}
}
