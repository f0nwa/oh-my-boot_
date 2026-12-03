package localstorage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiscoverDisksFiltersPseudoAndSortsNonRootFirst(t *testing.T) {
	mountsRaw := strings.Join([]string{
		"sysfs /sys sysfs rw,nosuid,nodev,noexec,relatime 0 0",
		"proc /proc proc rw,nosuid,nodev,noexec,relatime 0 0",
		"tmpfs /run tmpfs rw,nosuid,nodev,noexec,relatime 0 0",
		"/dev/sda3 / ext4 rw,relatime 0 0",
		"/dev/sda2 /boot/efi vfat rw,relatime 0 0",
		"/dev/loop0 /snap/core22 squashfs ro,nodev,relatime 0 0",
		"/dev/sdb1 /data ext4 rw,relatime 0 0",
		"/dev/nvme0n1p1 /mnt/nvme xfs rw,relatime 0 0",
		"//nas.local/iso /mnt/omb-smb/nas cifs ro,relatime 0 0",
		"nas.local:/export /mnt/omb-nfs/nas nfs4 rw,relatime 0 0",
		"/dev/sdb1 /var/lib/omb-images/iso ext4 rw,relatime 0 0",
		"overlay /var/lib/docker/overlay2/abc/merged overlay rw 0 0",
	}, "\n")

	type statInfo struct {
		dev   uint64
		total uint64
		free  uint64
	}
	stats := map[string]statInfo{
		"/":         {dev: 1, total: 50 << 30, free: 28 << 30},
		"/data":     {dev: 2, total: 200 << 30, free: 194 << 30},
		"/mnt/nvme": {dev: 3, total: 500 << 30, free: 427 << 30},
	}

	disks := DiscoverDisksWith(mountsRaw, func(path string) (uint64, uint64, uint64, error) {
		s, ok := stats[path]
		if !ok {
			return 0, 0, 0, os.ErrNotExist
		}
		return s.dev, s.total, s.free, nil
	})

	if len(disks) != 3 {
		t.Fatalf("expected 3 disks, got %d: %+v", len(disks), disks)
	}
	if disks[0].MountPoint != "/mnt/nvme" || disks[0].IsRoot || disks[0].FSType != "xfs" {
		t.Fatalf("unexpected first disk: %+v", disks[0])
	}
	if disks[1].MountPoint != "/data" || disks[1].IsRoot || disks[1].FSType != "ext4" {
		t.Fatalf("unexpected second disk: %+v", disks[1])
	}
	if disks[2].MountPoint != "/" || !disks[2].IsRoot {
		t.Fatalf("expected root disk last, got %+v", disks[2])
	}
}

func TestValidateHostPathRejectsForbiddenAndSymlinks(t *testing.T) {
	fakeRoot := t.TempDir()
	realDir := filepath.Join(fakeRoot, "data", "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(fakeRoot, "data", "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	valid := []string{
		"/data/iso",
		"/mnt/big-disk/omb",
		"/srv/custom-iso",
		"/data/real/iso",
	}
	for _, p := range valid {
		got, err := ValidateHostPathInRoot(fakeRoot, p)
		if err != nil {
			t.Errorf("ValidateHostPathInRoot(%q) unexpected error: %v", p, err)
		}
		if got != filepath.Clean(p) {
			t.Errorf("ValidateHostPathInRoot(%q) = %q, want %q", p, got, filepath.Clean(p))
		}
	}

	invalid := []string{
		"",
		"/",
		"relative/path",
		"/data/../etc/passwd",
		"/etc/omb",
		"/usr/share/omb",
		"/home/user/iso",
		"/root/iso",
		"/tmp/iso",
		"/var/lib/omb",
		"/var/lib/omb-images/iso",
		"/srv/omb",
		"/srv/omb/tftp",
		"/mnt/omb-local/x",
		"/mnt/omb-smb/nas",
		"/data/iso\n",
		"/data/link",
		"/data/link/sub",
	}
	for _, p := range invalid {
		if got, err := ValidateHostPathInRoot(fakeRoot, p); err == nil {
			t.Errorf("ValidateHostPathInRoot(%q) succeeded with %q, expected error", p, got)
		}
	}
}

func TestMountUnitNameEscapesSystemdRules(t *testing.T) {
	cases := []struct {
		where string
		want  string
	}{
		{"/var/lib/omb-images/iso", `var-lib-omb\x2dimages-iso.mount`},
		{"/srv/omb/tftp", "srv-omb-tftp.mount"},
		{"/var/lib/omb-agent/drivers", `var-lib-omb\x2dagent-drivers.mount`},
		{"/var/lib/omb-agent/uefica-usb", `var-lib-omb\x2dagent-uefica\x2dusb.mount`},
		{"/mnt/omb-local/big_disk", `mnt-omb\x2dlocal-big_disk.mount`},
		{"/mnt/my disk", `mnt-my\x20disk.mount`},
	}
	for _, tc := range cases {
		if got := MountUnitName(tc.where); got != tc.want {
			t.Errorf("MountUnitName(%q) = %q, want %q", tc.where, got, tc.want)
		}
	}
}

func TestPathsOverlapAndFindMountForPath(t *testing.T) {
	if !PathsOverlap("/data/omb", "/data/omb/iso") {
		t.Fatal("expected /data/omb and /data/omb/iso to overlap")
	}
	if !PathsOverlap("/data/omb/iso", "/data/omb") {
		t.Fatal("expected /data/omb/iso and /data/omb to overlap")
	}
	if PathsOverlap("/data/omb", "/data/omb2") {
		t.Fatal("expected /data/omb and /data/omb2 not to overlap")
	}

	mounts := ParseProcMounts("/dev/sda3 / ext4 rw 0 0\n/dev/sdb1 /data ext4 rw 0 0\n/dev/sdc1 /data/fast xfs rw 0 0\n")
	m, ok := FindMountForPath("/data/fast/iso", mounts)
	if !ok || m.MountPoint != "/data/fast" || m.FSType != "xfs" {
		t.Fatalf("expected /data/fast xfs, got %+v (ok=%v)", m, ok)
	}
	m, ok = FindMountForPath("/data/omb/iso", mounts)
	if !ok || m.MountPoint != "/data" || m.FSType != "ext4" {
		t.Fatalf("expected /data ext4, got %+v (ok=%v)", m, ok)
	}
}

func TestDataRootStateRoundTripAndMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data-root.json")
	st, err := LoadDataRootState(path)
	if err != nil {
		t.Fatalf("LoadDataRootState missing returned err: %v", err)
	}
	if st.DataDir != "" {
		t.Fatalf("expected empty DataDir, got %q", st.DataDir)
	}

	want := DataRootState{
		DataDir:        "/data/omb",
		MountPoint:     "/data",
		FSType:         "ext4",
		ConfiguredAt:   time.Date(2026, 12, 3, 20, 15, 0, 0, time.UTC),
		PreviousBackup: "/var/lib/omb-deployment/relocate-backup-20261203T201500Z",
	}
	if err := SaveDataRootState(path, want); err != nil {
		t.Fatalf("SaveDataRootState: %v", err)
	}
	got, err := LoadDataRootState(path)
	if err != nil {
		t.Fatalf("LoadDataRootState: %v", err)
	}
	if got.DataDir != want.DataDir || got.MountPoint != want.MountPoint || got.FSType != want.FSType || got.PreviousBackup != want.PreviousBackup {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", got, want)
	}
}
