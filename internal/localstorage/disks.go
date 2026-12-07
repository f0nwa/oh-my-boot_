package localstorage

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// MountedDisk describes a mounted local block filesystem eligible for OMB storage.
type MountedDisk struct {
	MountPoint  string `json:"mount_point"`
	Device      string `json:"device"`
	FSType      string `json:"fs_type"`
	TotalBytes  uint64 `json:"total_bytes"`
	FreeBytes   uint64 `json:"free_bytes"`
	UsedPercent int    `json:"used_percent"`
	IsRoot      bool   `json:"is_root"`
}

// MountEntry is one parsed line from /proc/mounts.
type MountEntry struct {
	Device     string
	MountPoint string
	FSType     string
	Options    string
}

var ignoredFSTypes = map[string]struct{}{
	"proc": {}, "sysfs": {}, "tmpfs": {}, "devtmpfs": {}, "devpts": {},
	"cgroup": {}, "cgroup2": {}, "pstore": {}, "securityfs": {}, "debugfs": {},
	"tracefs": {}, "configfs": {}, "fusectl": {}, "mqueue": {}, "hugetlbfs": {},
	"ramfs": {}, "squashfs": {}, "overlay": {}, "autofs": {}, "nsfs": {},
	"efivarfs": {}, "bpf": {}, "binfmt_misc": {}, "rpc_pipefs": {}, "selinuxfs": {},
	"nfs": {}, "nfs4": {}, "cifs": {}, "smb3": {}, "smbfs": {}, "9p": {}, "vboxsf": {},
	"fuse.lxcfs": {}, "fuse.portal": {}, "fuse.gvfsd-fuse": {}, "fuse.snapfuse": {},
}

// ParseProcMounts parses /proc/mounts content, decoding octal escapes (\040 etc.).
func ParseProcMounts(raw string) []MountEntry {
	var out []MountEntry
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		out = append(out, MountEntry{
			Device:     unescapeMountField(fields[0]),
			MountPoint: filepath.Clean(unescapeMountField(fields[1])),
			FSType:     fields[2],
			Options:    fields[3],
		})
	}
	return out
}

func unescapeMountField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// DiscoverDisks reads /proc/mounts and returns eligible mounted local filesystems.
func DiscoverDisks() ([]MountedDisk, error) {
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return DiscoverDisksWith(string(raw), defaultStatFS), nil
}

// ReadProcMounts reads and parses /proc/mounts.
func ReadProcMounts() ([]MountEntry, error) {
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return nil, err
	}
	return ParseProcMounts(string(raw)), nil
}

func defaultStatFS(path string) (devID uint64, totalBytes, freeBytes uint64, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, 0, err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		devID = uint64(st.Dev)
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return 0, 0, 0, err
	}
	bsize := uint64(fs.Bsize)
	return devID, fs.Blocks * bsize, fs.Bavail * bsize, nil
}

func isIgnoredMountPoint(mp string) bool {
	mp = filepath.Clean(mp)
	if mp == "/" {
		return false
	}
	for _, prefix := range []string{
		"/boot", "/snap", "/run", "/dev", "/proc", "/sys", "/srv/omb",
	} {
		if mp == prefix || strings.HasPrefix(mp, prefix+"/") {
			return true
		}
	}
	if strings.HasPrefix(mp, "/mnt/omb-") || strings.HasPrefix(mp, "/var/lib/omb") {
		return true
	}
	return false
}

func isEligibleFSType(device, fsType string) bool {
	if _, skip := ignoredFSTypes[fsType]; skip {
		return false
	}
	if strings.HasPrefix(fsType, "fuse.") && !strings.HasPrefix(device, "/dev/") {
		return false
	}
	return true
}

// DiscoverDisksWith filters /proc/mounts using a custom statfs callback for testing.
func DiscoverDisksWith(mountsRaw string, statfs func(path string) (devID, totalBytes, freeBytes uint64, err error)) []MountedDisk {
	entries := ParseProcMounts(mountsRaw)
	byDev := make(map[uint64]MountedDisk)
	var noDev []MountedDisk
	seenMP := make(map[string]struct{})

	for _, e := range entries {
		if !isEligibleFSType(e.Device, e.FSType) || isIgnoredMountPoint(e.MountPoint) {
			continue
		}
		if _, dup := seenMP[e.MountPoint]; dup {
			continue
		}
		seenMP[e.MountPoint] = struct{}{}

		devID, total, free, err := statfs(e.MountPoint)
		if err != nil || total == 0 {
			continue
		}
		usedPct := 0
		if total > 0 && free <= total {
			usedPct = int(((total - free) * 100) / total)
		}
		disk := MountedDisk{
			MountPoint:  e.MountPoint,
			Device:      e.Device,
			FSType:      e.FSType,
			TotalBytes:  total,
			FreeBytes:   free,
			UsedPercent: usedPct,
			IsRoot:      e.MountPoint == "/",
		}
		if devID == 0 {
			noDev = append(noDev, disk)
			continue
		}
		if existing, ok := byDev[devID]; ok {
			// Prefer "/" if present, otherwise prefer shorter mount point.
			if disk.IsRoot || (!existing.IsRoot && len(disk.MountPoint) < len(existing.MountPoint)) {
				byDev[devID] = disk
			}
		} else {
			byDev[devID] = disk
		}
	}

	out := make([]MountedDisk, 0, len(byDev)+len(noDev))
	for _, d := range byDev {
		out = append(out, d)
	}
	out = append(out, noDev...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsRoot != out[j].IsRoot {
			return !out[i].IsRoot
		}
		if out[i].FreeBytes != out[j].FreeBytes {
			return out[i].FreeBytes > out[j].FreeBytes
		}
		return out[i].MountPoint < out[j].MountPoint
	})
	return out
}

// FindMountForPath finds the longest mount point prefix matching target.
func FindMountForPath(target string, mounts []MountEntry) (MountEntry, bool) {
	clean := filepath.Clean(target)
	var best MountEntry
	found := false
	for _, m := range mounts {
		mp := filepath.Clean(m.MountPoint)
		matches := mp == "/" || clean == mp || strings.HasPrefix(clean, mp+"/")
		if !matches {
			continue
		}
		if !found || len(mp) > len(best.MountPoint) {
			best = m
			best.MountPoint = mp
			found = true
		}
	}
	return best, found
}
