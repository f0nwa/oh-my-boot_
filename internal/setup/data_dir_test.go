package setup

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/localstorage"
)

func TestSetupDataDirCreatesBindMountsDropInsAndState(t *testing.T) {
	root := t.TempDir()
	var calls []string
	in := &Installer{
		RootDir: root,
		Runner: CmdRunnerFunc(func(_ context.Context, spec CmdSpec) ([]byte, error) {
			calls = append(calls, spec.Name+" "+strings.Join(spec.Args, " "))
			return nil, nil
		}),
		ReadMounts: func() ([]localstorage.MountEntry, error) {
			return localstorage.ParseProcMounts("/dev/sda3 / ext4 rw 0 0\n/dev/sdb1 /data ext4 rw 0 0\n"), nil
		},
	}

	if err := in.setupDataDir(context.Background(), "/data/omb"); err != nil {
		t.Fatalf("setupDataDir failed: %v", err)
	}

	for _, b := range localstorage.CoreDataBindings {
		unitPath := filepath.Join(root, "etc/systemd/system", localstorage.MountUnitName(b.Target))
		raw, err := os.ReadFile(unitPath)
		if err != nil {
			t.Fatalf("missing mount unit %s: %v", unitPath, err)
		}
		if !strings.Contains(string(raw), "RequiresMountsFor=/data\n") {
			t.Fatalf("mount unit %s missing RequiresMountsFor=/data:\n%s", unitPath, string(raw))
		}
		if !strings.Contains(string(raw), "What="+filepath.Join("/data/omb", b.Key)+"\n") {
			t.Fatalf("mount unit %s wrong What:\n%s", unitPath, string(raw))
		}
	}

	for _, svc := range localstorage.DataMountServices {
		dropPath := filepath.Join(root, "etc/systemd/system", svc+".d", localstorage.DataMountsDropInName)
		if _, err := os.Stat(dropPath); err != nil {
			t.Fatalf("missing drop-in %s: %v", dropPath, err)
		}
	}

	st, err := localstorage.LoadDataRootState(filepath.Join(root, "etc/omb/data-root.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st.DataDir != "/data/omb" || st.MountPoint != "/data" || st.FSType != "ext4" {
		t.Fatalf("unexpected data-root.json: %+v", st)
	}

	// Non-empty directory must be rejected
	nonEmpty := filepath.Join(root, "data", "occupied")
	os.MkdirAll(nonEmpty, 0o755)
	os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("x"), 0o644)
	if err := in.setupDataDir(context.Background(), "/data/occupied"); err == nil {
		t.Fatal("expected error for non-empty --data-dir")
	}
}

type CmdRunnerFunc func(ctx context.Context, spec CmdSpec) ([]byte, error)

func (f CmdRunnerFunc) Run(ctx context.Context, spec CmdSpec) ([]byte, error) {
	return f(ctx, spec)
}

func TestWizardOffersNonRootDiskByDefault(t *testing.T) {
	origCheck := wizardCheckTCPPort
	origDisks := wizardDiscoverDisks
	t.Cleanup(func() {
		wizardCheckTCPPort = origCheck
		wizardDiscoverDisks = origDisks
	})
	wizardCheckTCPPort = func(string) error { return nil }
	wizardDiscoverDisks = func() ([]localstorage.MountedDisk, error) {
		return []localstorage.MountedDisk{
			{MountPoint: "/data", Device: "/dev/sdb1", FSType: "ext4", TotalBytes: 200 << 30, FreeBytes: 194 << 30, UsedPercent: 3, IsRoot: false},
			{MountPoint: "/", Device: "/dev/sda3", FSType: "ext4", TotalBytes: 50 << 30, FreeBytes: 38 << 30, UsedPercent: 24, IsRoot: true},
		}, nil
	}

	ifaces := []NetIface{
		{Name: "eth0", IP: netip.MustParseAddr("192.168.10.135"), Prefix: netip.MustParsePrefix("192.168.10.0/24")},
	}
	// lang=1(ru), mgmt=1, port=""(443), pxe=skip(2), data=""(1 -> /data/omb), confirm=y
	in := strings.NewReader("1\n1\n\n2\n\ny\n")
	var out bytes.Buffer
	opts, ok, err := RunWizard(in, &out, func() (string, error) {
		return "StrongPassw0rd123", nil
	}, ifaces, Options{Version: "test"}, false)
	if err != nil {
		t.Fatalf("RunWizard failed: %v\noutput:\n%s", err, out.String())
	}
	if !ok {
		t.Fatal("expected confirmed=true")
	}
	if opts.DataDir != "/data/omb" {
		t.Fatalf("opts.DataDir = %q, want /data/omb", opts.DataDir)
	}
}
