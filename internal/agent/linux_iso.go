package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultLinuxAssetRoot = "/srv/omb/tftp/linux-sources"
	DefaultLinuxMountRoot = "/mnt/omb-linux"
	maxLinuxShimBytes     = 16 << 20 // 16 MiB safety cap for bootx64.efi
)

// LinuxSourceMeta stores relative paths and feature flags discovered inside a Linux ISO.
type LinuxSourceMeta struct {
	KernelPath   string `json:"kernel_path,omitempty"`
	InitrdPath   string `json:"initrd_path,omitempty"`
	SquashFSPath string `json:"squashfs_path,omitempty"`
	ShimPath     string `json:"shim_path,omitempty"`
	ShimInEFIImg bool   `json:"shim_in_efi_img,omitempty"`
	EFIImgPath   string `json:"efi_img_path,omitempty"`
	HasPool      bool   `json:"has_pool,omitempty"`
	HasDists     bool   `json:"has_dists,omitempty"`
	HasLocalRepo bool   `json:"has_local_repo,omitempty"`
}

// LinuxISOInspection holds metadata returned by InspectISO when kind == "linux".
type LinuxISOInspection struct {
	SHA256   string          `json:"sha256,omitempty"`
	Family   string          `json:"family,omitempty"`
	Distro   string          `json:"distro,omitempty"`
	Version  string          `json:"version,omitempty"`
	Codename string          `json:"codename,omitempty"`
	Arch     string          `json:"arch,omitempty"`
	Edition  string          `json:"edition,omitempty"`
	Meta     LinuxSourceMeta `json:"meta,omitempty"`
}

// LinuxISOPrepareRequest asks omb-agent to extract boot assets or loop-mount a Linux ISO.
type LinuxISOPrepareRequest struct {
	WindowsISORequest
	SHA256 string          `json:"sha256"`
	Family string          `json:"family"`
	Meta   LinuxSourceMeta `json:"meta,omitempty"`
}

type linuxSourceManifest struct {
	ISOSha256    string `json:"iso_sha256"`
	Family       string `json:"family"`
	HasShim      bool   `json:"has_shim"`
	VmlinuzSha   string `json:"vmlinuz_sha256,omitempty"`
	InitrdSha    string `json:"initrd_sha256,omitempty"`
	ShimSha      string `json:"shim_sha256,omitempty"`
	MountPoint   string `json:"mount_point,omitempty"`
}

// LinuxISOManager extracts kernel/initrd/shim for netboot Linux ISOs and
// maintains read-only loop mounts for local APT repository ISOs.
type LinuxISOManager struct {
	mu          sync.Mutex
	SourceRoots []string
	LocalRoot   string
	AssetRoot   string
	MountRoot   string
	UnitDir     string
	Systemctl   SMBSystemctl
	Mounter     WindowsISOMounter
	OnMutation  func()
}

var (
	debianVersionRe  = regexp.MustCompile(`\b(\d+\.\d+(?:\.\d+)?)\b`)
	debianQuotedRe   = regexp.MustCompile(`"([A-Za-z][A-Za-z0-9_-]{2,31})"`)
	knownDebianCodes = []string{"bookworm", "trixie", "forky", "bullseye", "sid"}
)

func isLinuxLiveFamily(family string) bool {
	switch family {
	case "live_sysrescue", "live_clonezilla", "live_gparted", "live_debian":
		return true
	default:
		return false
	}
}

func inspectMountedLinuxISO(mountRoot string) (LinuxISOInspection, error) {
	if det, ok := inspectMountedSysRescueISO(mountRoot); ok {
		return det, nil
	}
	if det, ok := inspectMountedDebianLiveFamilyISO(mountRoot); ok {
		return det, nil
	}
	if det, ok := inspectMountedRHELAnacondaISO(mountRoot); ok {
		return det, nil
	}
	if det, ok := inspectMountedAstraISO(mountRoot); ok {
		return det, nil
	}
	if det, ok := inspectMountedALTISO(mountRoot); ok {
		return det, nil
	}
	if det, ok := inspectMountedDebianRepoISO(mountRoot); ok {
		return det, nil
	}
	if det, ok := inspectMountedDebianNetbootISO(mountRoot); ok {
		return det, nil
	}
	return LinuxISOInspection{}, errUnsupportedISO
}

func inspectMountedAstraISO(mountRoot string) (LinuxISOInspection, bool) {
	var combined strings.Builder
	for _, mf := range []string{".disk/info", "boot/grub/grub.cfg", "isolinux/isolinux.cfg", "isolinux/txt.cfg"} {
		if abs, ok := findMountedISOFile(mountRoot, mf); ok {
			if raw, err := readLimitedRegularFile(abs, 16384); err == nil {
				combined.WriteString("\n")
				combined.Write(raw)
			}
		}
	}
	allText := combined.String()
	lowerAll := strings.ToLower(allText)
	if !strings.Contains(lowerAll, "astra") {
		return LinuxISOInspection{}, false
	}

	candidates := [][2]string{
		{"netinst/linux", "netinst/initrd.gz"},
		{"install.amd/netboot/linux", "install.amd/netboot/initrd.gz"},
		{"install.amd/vmlinuz", "install.amd/initrd.gz"},
		{"install/vmlinuz", "install/initrd.gz"},
		{"linux", "initrd.gz"},
	}
	kRel, iRel := "", ""
	for _, pair := range candidates {
		kAbs, okK := findMountedISOFile(mountRoot, pair[0])
		iAbs, okI := findMountedISOFile(mountRoot, pair[1])
		if okK && okI {
			kr, _ := filepath.Rel(mountRoot, kAbs)
			ir, _ := filepath.Rel(mountRoot, iAbs)
			kRel = filepath.ToSlash(kr)
			iRel = filepath.ToSlash(ir)
			break
		}
	}
	if kRel == "" || iRel == "" {
		return LinuxISOInspection{}, false
	}

	version := ""
	if m := debianVersionRe.FindStringSubmatch(allText); len(m) == 2 {
		version = m[1]
	}
	codename := findDebianDistCodename(mountRoot)
	if codename == "" {
		for _, code := range []string{"smolensk", "voronezh", "orel", "1.8_x86-64", "1.7_x86-64"} {
			if strings.Contains(lowerAll, code) {
				codename = code
				break
			}
		}
	}
	hasLocalRepo := hasMountedISODir(mountRoot, "pool") && hasMountedISODir(mountRoot, "dists")
	edition := "se"
	if strings.Contains(lowerAll, "common edition") || strings.Contains(lowerAll, "orel") {
		edition = "ce"
	}

	meta := LinuxSourceMeta{
		KernelPath:   kRel,
		InitrdPath:   iRel,
		HasPool:      hasMountedISODir(mountRoot, "pool"),
		HasDists:     hasMountedISODir(mountRoot, "dists"),
		HasLocalRepo: hasLocalRepo,
	}
	populateLinuxShimMeta(mountRoot, &meta)
	return LinuxISOInspection{
		Family:   "astra_installer",
		Distro:   "astra",
		Version:  version,
		Codename: codename,
		Arch:     "amd64",
		Edition:  edition,
		Meta:     meta,
	}, true
}

func inspectMountedALTISO(mountRoot string) (LinuxISOInspection, bool) {
	candidates := [][2]string{
		{"boot/vmlinuz", "boot/full.cz"},
		{"syslinux/alt0/vmlinuz", "syslinux/alt0/full.cz"},
	}
	kRel, iRel := "", ""
	for _, pair := range candidates {
		kAbs, okK := findMountedISOFile(mountRoot, pair[0])
		iAbs, okI := findMountedISOFile(mountRoot, pair[1])
		if okK && okI {
			kr, _ := filepath.Rel(mountRoot, kAbs)
			ir, _ := filepath.Rel(mountRoot, iAbs)
			kRel = filepath.ToSlash(kr)
			iRel = filepath.ToSlash(ir)
			break
		}
	}
	if kRel == "" || iRel == "" {
		return LinuxISOInspection{}, false
	}

	hasAltInst := false
	if _, ok := findMountedISOFile(mountRoot, "altinst"); ok {
		hasAltInst = true
	}
	var combined strings.Builder
	for _, mf := range []string{".disk/info", "syslinux/syslinux.cfg", "EFI/BOOT/grub.cfg", "boot/grub/grub.cfg"} {
		if abs, ok := findMountedISOFile(mountRoot, mf); ok {
			if raw, err := readLimitedRegularFile(abs, 16384); err == nil {
				combined.WriteString("\n")
				combined.Write(raw)
			}
		}
	}
	allText := combined.String()
	lowerAll := strings.ToLower(allText)
	if !hasAltInst && !strings.Contains(lowerAll, "alt ") && !strings.Contains(lowerAll, "altlinux") && !strings.Contains(lowerAll, "simply linux") && !strings.Contains(lowerAll, "альт") {
		return LinuxISOInspection{}, false
	}

	version := ""
	if m := debianVersionRe.FindStringSubmatch(allText); len(m) == 2 {
		version = m[1]
	}
	edition := "dvd"
	switch {
	case strings.Contains(lowerAll, "server") || strings.Contains(lowerAll, "сервер"):
		edition = "server"
	case strings.Contains(lowerAll, "workstation") || strings.Contains(lowerAll, "рабочая станция"):
		edition = "workstation"
	case strings.Contains(lowerAll, "education") || strings.Contains(lowerAll, "образование"):
		edition = "education"
	case strings.Contains(lowerAll, "simply"):
		edition = "simply"
	}

	meta := LinuxSourceMeta{
		KernelPath:   kRel,
		InitrdPath:   iRel,
		HasLocalRepo: true,
	}
	populateLinuxShimMeta(mountRoot, &meta)
	return LinuxISOInspection{
		Family:  "alt_propagator",
		Distro:  "alt",
		Version: version,
		Arch:    "amd64",
		Edition: edition,
		Meta:    meta,
	}, true
}

func inspectMountedRHELAnacondaISO(mountRoot string) (LinuxISOInspection, bool) {
	kAbs, okK := findMountedISOFile(mountRoot, "images/pxeboot/vmlinuz")
	iAbs, okI := findMountedISOFile(mountRoot, "images/pxeboot/initrd.img")
	if !okK || !okI {
		return LinuxISOInspection{}, false
	}

	var combined strings.Builder
	for _, mf := range []string{".treeinfo", ".discinfo", "EFI/BOOT/grub.cfg", "isolinux/isolinux.cfg"} {
		if abs, ok := findMountedISOFile(mountRoot, mf); ok {
			if raw, err := readLimitedRegularFile(abs, 16384); err == nil {
				combined.WriteString("\n")
				combined.Write(raw)
			}
		}
	}
	allText := combined.String()
	lowerAll := strings.ToLower(allText)
	if allText == "" {
		return LinuxISOInspection{}, false
	}

	// Reject non-x86_64 architectures if explicitly stated.
	if strings.Contains(lowerAll, "aarch64") && !strings.Contains(lowerAll, "x86_64") {
		return LinuxISOInspection{}, false
	}

	distro := ""
	switch {
	case strings.Contains(lowerAll, "red os") || strings.Contains(lowerAll, "redos") || strings.Contains(lowerAll, "ред ос"):
		distro = "redos"
	case strings.Contains(lowerAll, "rocky"):
		distro = "rocky"
	case strings.Contains(lowerAll, "almalinux") || strings.Contains(lowerAll, "alma linux"):
		distro = "almalinux"
	case strings.Contains(lowerAll, "fedora"):
		distro = "fedora"
	case strings.Contains(lowerAll, "centos"):
		distro = "centos"
	case strings.Contains(lowerAll, "red hat enterprise linux") || strings.Contains(lowerAll, "rhel"):
		distro = "rhel"
	default:
		// Require at least an Anaconda marker (.treeinfo / inst.stage2) for generic RHEL-compatible ISOs.
		if !strings.Contains(lowerAll, "inst.stage2") && !strings.Contains(lowerAll, "[general]") {
			return LinuxISOInspection{}, false
		}
		distro = "rhel"
	}

	version := parseTreeinfoField(allText, "version")
	if version == "" {
		if m := debianVersionRe.FindStringSubmatch(allText); len(m) == 2 {
			version = m[1]
		}
	}

	hasLocalRepo := hasMountedISODir(mountRoot, "BaseOS/repodata") ||
		hasMountedISODir(mountRoot, "Packages") ||
		hasMountedISODir(mountRoot, "repodata")

	edition := "boot"
	if hasLocalRepo {
		if strings.Contains(lowerAll, "minimal") {
			edition = "minimal"
		} else {
			edition = "dvd"
		}
	}

	kRel, _ := filepath.Rel(mountRoot, kAbs)
	iRel, _ := filepath.Rel(mountRoot, iAbs)
	meta := LinuxSourceMeta{
		KernelPath:   filepath.ToSlash(kRel),
		InitrdPath:   filepath.ToSlash(iRel),
		HasLocalRepo: hasLocalRepo,
	}
	populateLinuxShimMeta(mountRoot, &meta)

	return LinuxISOInspection{
		Family:  "rhel_anaconda",
		Distro:  distro,
		Version: version,
		Arch:    "amd64",
		Edition: edition,
		Meta:    meta,
	}, true
}

func parseTreeinfoField(text, key string) string {
	prefix := strings.ToLower(key) + "="
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
			continue
		}
		// Match "version = 9.5" or "version=9.5"
		if eq := strings.IndexByte(trimmed, '='); eq > 0 {
			k := strings.ToLower(strings.TrimSpace(trimmed[:eq]))
			if k+"=" == prefix {
				v := strings.TrimSpace(trimmed[eq+1:])
				if v != "" {
					return v
				}
			}
		}
	}
	return ""
}

func inspectMountedSysRescueISO(mountRoot string) (LinuxISOInspection, bool) {
	kAbs, okK := findMountedISOFile(mountRoot, "sysresccd/boot/x86_64/vmlinuz")
	iAbs, okI := findMountedISOFile(mountRoot, "sysresccd/boot/x86_64/sysresccd.img")
	sAbs, okS := findMountedISOFile(mountRoot, "sysresccd/x86_64/airootfs.sfs")
	if !okK || !okI || !okS {
		return LinuxISOInspection{}, false
	}
	kRel, _ := filepath.Rel(mountRoot, kAbs)
	iRel, _ := filepath.Rel(mountRoot, iAbs)
	sRel, _ := filepath.Rel(mountRoot, sAbs)

	version := ""
	for _, vf := range []string{"sysresccd/version", "boot/grub/grub.cfg", ".disk/info"} {
		if abs, ok := findMountedISOFile(mountRoot, vf); ok {
			if raw, err := readLimitedRegularFile(abs, 8192); err == nil {
				if m := debianVersionRe.FindStringSubmatch(string(raw)); len(m) == 2 {
					version = m[1]
					break
				}
			}
		}
	}

	meta := LinuxSourceMeta{
		KernelPath:   filepath.ToSlash(kRel),
		InitrdPath:   filepath.ToSlash(iRel),
		SquashFSPath: filepath.ToSlash(sRel),
	}
	populateLinuxShimMeta(mountRoot, &meta)
	return LinuxISOInspection{
		Family:  "live_sysrescue",
		Distro:  "sysrescue",
		Version: version,
		Arch:    "amd64",
		Edition: "live",
		Meta:    meta,
	}, true
}

func inspectMountedDebianLiveFamilyISO(mountRoot string) (LinuxISOInspection, bool) {
	sAbs, okS := findMountedISOFile(mountRoot, "live/filesystem.squashfs")
	if !okS {
		return LinuxISOInspection{}, false
	}
	kRel, iRel, ok := findLiveKernelAndInitrd(mountRoot)
	if !ok {
		return LinuxISOInspection{}, false
	}
	sRel, _ := filepath.Rel(mountRoot, sAbs)

	meta := LinuxSourceMeta{
		KernelPath:   kRel,
		InitrdPath:   iRel,
		SquashFSPath: filepath.ToSlash(sRel),
	}
	populateLinuxShimMeta(mountRoot, &meta)

	// 1. Clonezilla Live
	if czAbs, ok := findMountedISOFile(mountRoot, "Clonezilla-Live-Version"); ok {
		version := extractVersionFromFile(czAbs)
		return LinuxISOInspection{
			Family:  "live_clonezilla",
			Distro:  "clonezilla",
			Version: version,
			Arch:    "amd64",
			Edition: "live",
			Meta:    meta,
		}, true
	}
	// 2. GParted Live
	if gpAbs, ok := findMountedISOFile(mountRoot, "GParted-Live-Version"); ok {
		version := extractVersionFromFile(gpAbs)
		return LinuxISOInspection{
			Family:  "live_gparted",
			Distro:  "gparted",
			Version: version,
			Arch:    "amd64",
			Edition: "live",
			Meta:    meta,
		}, true
	}

	// Fallback marker scan in grub/syslinux/.disk/info
	var combined strings.Builder
	for _, mf := range []string{".disk/info", "boot/grub/grub.cfg", "syslinux/isolinux.cfg", "isolinux/isolinux.cfg"} {
		if abs, ok := findMountedISOFile(mountRoot, mf); ok {
			if raw, err := readLimitedRegularFile(abs, 16384); err == nil {
				combined.WriteString("\n")
				combined.Write(raw)
			}
		}
	}
	allText := combined.String()
	lowerAll := strings.ToLower(allText)

	if strings.Contains(lowerAll, "clonezilla") {
		ver := ""
		if m := debianVersionRe.FindStringSubmatch(allText); len(m) == 2 {
			ver = m[1]
		}
		return LinuxISOInspection{
			Family:  "live_clonezilla",
			Distro:  "clonezilla",
			Version: ver,
			Arch:    "amd64",
			Edition: "live",
			Meta:    meta,
		}, true
	}
	if strings.Contains(lowerAll, "gparted") {
		ver := ""
		if m := debianVersionRe.FindStringSubmatch(allText); len(m) == 2 {
			ver = m[1]
		}
		return LinuxISOInspection{
			Family:  "live_gparted",
			Distro:  "gparted",
			Version: ver,
			Arch:    "amd64",
			Edition: "live",
			Meta:    meta,
		}, true
	}
	if strings.Contains(lowerAll, "debian") {
		ver := ""
		if m := debianVersionRe.FindStringSubmatch(allText); len(m) == 2 {
			ver = m[1]
		}
		codename := ""
		for _, code := range knownDebianCodes {
			if strings.Contains(lowerAll, code) {
				codename = code
				break
			}
		}
		return LinuxISOInspection{
			Family:   "live_debian",
			Distro:   "debian",
			Version:  ver,
			Codename: codename,
			Arch:     "amd64",
			Edition:  "live",
			Meta:     meta,
		}, true
	}
	return LinuxISOInspection{}, false
}

func findLiveKernelAndInitrd(mountRoot string) (kernelRel, initrdRel string, ok bool) {
	// Fast exact paths (Clonezilla, GParted, standard Debian Live)
	if kAbs, okK := findMountedISOFile(mountRoot, "live/vmlinuz"); okK {
		if iAbs, okI := findMountedISOFile(mountRoot, "live/initrd.img"); okI {
			kr, _ := filepath.Rel(mountRoot, kAbs)
			ir, _ := filepath.Rel(mountRoot, iAbs)
			return filepath.ToSlash(kr), filepath.ToSlash(ir), true
		}
	}
	// Versioned paths (official Debian Live: live/vmlinuz-6.1.* and live/initrd.img-6.1.*)
	liveDir := filepath.Join(mountRoot, "live")
	entries, err := os.ReadDir(liveDir)
	if err != nil {
		return "", "", false
	}
	for _, e := range entries {
		name := e.Name()
		lower := strings.ToLower(name)
		if kernelRel == "" && strings.HasPrefix(lower, "vmlinuz") {
			if info, err := os.Lstat(filepath.Join(liveDir, name)); err == nil && info.Mode().IsRegular() {
				kernelRel = "live/" + name
			}
		}
		if initrdRel == "" && strings.HasPrefix(lower, "initrd") {
			if info, err := os.Lstat(filepath.Join(liveDir, name)); err == nil && info.Mode().IsRegular() {
				initrdRel = "live/" + name
			}
		}
	}
	return kernelRel, initrdRel, kernelRel != "" && initrdRel != ""
}

func populateLinuxShimMeta(mountRoot string, meta *LinuxSourceMeta) {
	if shimAbs, ok := findMountedISOFile(mountRoot, "EFI/boot/bootx64.efi"); ok {
		if rel, err := filepath.Rel(mountRoot, shimAbs); err == nil {
			meta.ShimPath = filepath.ToSlash(rel)
			return
		}
	}
	for _, efiCandidate := range []string{"boot/grub/efi.img", "efi.img"} {
		if efiAbs, ok := findMountedISOFile(mountRoot, efiCandidate); ok {
			if rel, err := filepath.Rel(mountRoot, efiAbs); err == nil {
				meta.ShimInEFIImg = true
				meta.EFIImgPath = filepath.ToSlash(rel)
			}
			return
		}
	}
}

func extractVersionFromFile(absPath string) string {
	raw, err := readLimitedRegularFile(absPath, 4096)
	if err != nil {
		return ""
	}
	if m := debianVersionRe.FindStringSubmatch(string(raw)); len(m) == 2 {
		return m[1]
	}
	return ""
}

func inspectMountedDebianRepoISO(mountRoot string) (LinuxISOInspection, bool) {
	infoData, err := readUbuntuISOFile(mountRoot, ".disk/info", 4096)
	if err != nil {
		return LinuxISOInspection{}, false
	}
	infoText := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(string(infoData), "\r", " "), "\n", " "))
	lowerInfo := strings.ToLower(infoText)
	if !strings.HasPrefix(lowerInfo, "debian gnu/linux") {
		return LinuxISOInspection{}, false
	}
	if !hasMountedISODir(mountRoot, "pool/main") || !hasMountedISODir(mountRoot, "dists") {
		return LinuxISOInspection{}, false
	}
	// Require amd64 architecture.
	hasAMD64 := false
	for _, word := range strings.Fields(lowerInfo) {
		if word == "amd64" || word == "x86_64" {
			hasAMD64 = true
			break
		}
	}
	if !hasAMD64 {
		return LinuxISOInspection{}, false
	}

	codename := findDebianDistCodename(mountRoot)
	if codename == "" {
		if m := debianQuotedRe.FindStringSubmatch(infoText); len(m) == 2 {
			codename = strings.ToLower(m[1])
		}
	}
	if codename == "" {
		return LinuxISOInspection{}, false
	}

	version := ""
	if m := debianVersionRe.FindStringSubmatch(infoText); len(m) == 2 {
		version = m[1]
	}
	edition := "netinst"
	if strings.Contains(lowerInfo, "dvd") {
		edition = "dvd"
	} else if strings.Contains(lowerInfo, "bd") {
		edition = "bd"
	}

	meta := LinuxSourceMeta{
		HasPool:  true,
		HasDists: true,
	}
	if shimAbs, ok := findMountedISOFile(mountRoot, "EFI/boot/bootx64.efi"); ok {
		if rel, err := filepath.Rel(mountRoot, shimAbs); err == nil {
			meta.ShimPath = filepath.ToSlash(rel)
		}
	}

	return LinuxISOInspection{
		Family:   "debian_repo",
		Distro:   "debian",
		Version:  version,
		Codename: codename,
		Arch:     "amd64",
		Edition:  edition,
		Meta:     meta,
	}, true
}

func inspectMountedDebianNetbootISO(mountRoot string) (LinuxISOInspection, bool) {
	// Must not be a repo ISO with pool/main.
	if hasMountedISODir(mountRoot, "pool/main") {
		return LinuxISOInspection{}, false
	}

	kernelRel, initrdRel := "", ""
	candidates := [][2]string{
		{"linux", "initrd.gz"},
		{"debian-installer/amd64/linux", "debian-installer/amd64/initrd.gz"},
	}
	for _, pair := range candidates {
		kAbs, okK := findMountedISOFile(mountRoot, pair[0])
		iAbs, okI := findMountedISOFile(mountRoot, pair[1])
		if okK && okI {
			if kr, err := filepath.Rel(mountRoot, kAbs); err == nil {
				kernelRel = filepath.ToSlash(kr)
			}
			if ir, err := filepath.Rel(mountRoot, iAbs); err == nil {
				initrdRel = filepath.ToSlash(ir)
			}
			break
		}
	}
	if kernelRel == "" || initrdRel == "" {
		return LinuxISOInspection{}, false
	}

	// Confirm Debian markers in config/metadata files.
	markerFiles := []string{"boot/grub/grub.cfg", "txt.cfg", "version.info", ".disk/info", "isolinux.cfg"}
	var combined strings.Builder
	isDebian := false
	for _, rel := range markerFiles {
		abs, ok := findMountedISOFile(mountRoot, rel)
		if !ok {
			continue
		}
		raw, err := readLimitedRegularFile(abs, 16384)
		if err != nil {
			continue
		}
		text := string(raw)
		combined.WriteString("\n")
		combined.WriteString(text)
		if strings.Contains(strings.ToLower(text), "debian") {
			isDebian = true
		}
	}
	if !isDebian {
		return LinuxISOInspection{}, false
	}

	allText := combined.String()
	lowerAll := strings.ToLower(allText)
	codename := ""
	for _, code := range knownDebianCodes {
		if strings.Contains(lowerAll, code) {
			codename = code
			break
		}
	}
	version := ""
	if m := debianVersionRe.FindStringSubmatch(allText); len(m) == 2 {
		version = m[1]
	}

	meta := LinuxSourceMeta{
		KernelPath: kernelRel,
		InitrdPath: initrdRel,
	}
	if shimAbs, ok := findMountedISOFile(mountRoot, "EFI/boot/bootx64.efi"); ok {
		if rel, err := filepath.Rel(mountRoot, shimAbs); err == nil {
			meta.ShimPath = filepath.ToSlash(rel)
		}
	} else {
		for _, efiCandidate := range []string{"boot/grub/efi.img", "efi.img"} {
			if efiAbs, ok := findMountedISOFile(mountRoot, efiCandidate); ok {
				if rel, err := filepath.Rel(mountRoot, efiAbs); err == nil {
					meta.ShimInEFIImg = true
					meta.EFIImgPath = filepath.ToSlash(rel)
				}
				break
			}
		}
	}

	return LinuxISOInspection{
		Family:   "debian_netboot",
		Distro:   "debian",
		Version:  version,
		Codename: codename,
		Arch:     "amd64",
		Edition:  "mini",
		Meta:     meta,
	}, true
}

func formatLinuxISOSummary(info LinuxISOInspection) string {
	name := "Linux"
	switch strings.ToLower(info.Distro) {
	case "debian":
		name = "Debian"
	case "sysrescue":
		name = "SystemRescue"
	case "clonezilla":
		name = "Clonezilla Live"
	case "gparted":
		name = "GParted Live"
	case "rocky":
		name = "Rocky Linux"
	case "almalinux":
		name = "AlmaLinux"
	case "fedora":
		name = "Fedora"
	case "centos":
		name = "CentOS Stream"
	case "rhel":
		name = "RHEL"
	case "redos":
		name = "РЕД ОС"
	case "astra":
		name = "Astra Linux"
	case "alt":
		name = "ALT Linux"
	}
	if info.Version != "" {
		name += " " + info.Version
	}
	if info.Codename != "" {
		name += " (" + info.Codename + ")"
	}
	switch info.Family {
	case "debian_netboot":
		return name + " · netboot (mini.iso)"
	case "debian_repo":
		switch info.Edition {
		case "dvd":
			return name + " · DVD-1 (apt-репозиторий)"
		case "bd":
			return name + " · BD (apt-репозиторий)"
		default:
			return name + " · netinst (apt-репозиторий)"
		}
	case "live_sysrescue", "live_clonezilla", "live_gparted", "live_debian":
		return name + " · Live (сервисный)"
	case "rhel_anaconda":
		switch info.Edition {
		case "minimal":
			return name + " · Minimal (Anaconda)"
		case "boot":
			return name + " · Boot / Netinstall (Anaconda)"
		default:
			return name + " · DVD (Anaconda)"
		}
	case "astra_installer":
		return name + " · ISO (debian-installer)"
	case "alt_propagator":
		return name + " · ISO (propagator)"
	default:
		return name
	}
}

func hasMountedISODir(mountRoot, rel string) bool {
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	cur := mountRoot
	for _, part := range parts {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return false
		}
		matched := ""
		for _, e := range entries {
			if strings.EqualFold(e.Name(), part) {
				matched = e.Name()
				break
			}
		}
		if matched == "" {
			return false
		}
		next := filepath.Join(cur, matched)
		info, err := os.Lstat(next)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		cur = next
	}
	return true
}

func findDebianDistCodename(mountRoot string) string {
	distsDir := filepath.Join(mountRoot, "dists")
	entries, err := os.ReadDir(distsDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		info, err := os.Lstat(filepath.Join(distsDir, name))
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if _, ok := findMountedISOFile(mountRoot, "dists/"+name+"/Release"); ok {
			return strings.ToLower(name)
		}
	}
	return ""
}

func readLimitedRegularFile(absPath string, limit int64) ([]byte, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func (m *LinuxISOManager) assetRoot() string {
	if m.AssetRoot != "" {
		return m.AssetRoot
	}
	return DefaultLinuxAssetRoot
}

func (m *LinuxISOManager) mountRoot() string {
	if m.MountRoot != "" {
		return m.MountRoot
	}
	return DefaultLinuxMountRoot
}

func (m *LinuxISOManager) mounter() WindowsISOMounter {
	if m.Mounter != nil {
		return m.Mounter
	}
	return CommandWindowsISOMounter{}
}

func (m *LinuxISOManager) unitDir() string {
	if m.UnitDir != "" {
		return m.UnitDir
	}
	return "/etc/systemd/system"
}

func escapeSystemdPercent(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}

func quoteSystemdPath(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = escapeSystemdPercent(escaped)
	return `"` + escaped + `"`
}

func renderLinuxISOMountUnit(id int64, sourcePath, mountTarget string) string {
	return fmt.Sprintf(
		"[Unit]\nDescription=oh my boot_ Linux ISO read-only mount (%d)\nAfter=local-fs.target remote-fs.target\nRequiresMountsFor=%s\n\n[Mount]\nWhat=%s\nWhere=%s\nType=auto\nOptions=loop,ro,nosuid,nodev,noexec\n\n[Install]\nWantedBy=multi-user.target\n",
		id,
		quoteSystemdPath(filepath.Dir(sourcePath)),
		escapeSystemdPercent(sourcePath),
		escapeSystemdPercent(mountTarget),
	)
}

// mountPersistentISO mounts sourcePath read-only onto mountTarget via a systemd .mount unit
// so the loop mount lives in the host mount namespace (visible to omb-boot) and persists
// across reboots. When Systemctl is nil (unit tests), it falls back to m.mounter().
func (m *LinuxISOManager) mountPersistentISO(ctx context.Context, id int64, sourcePath, mountTarget string) error {
	if err := os.MkdirAll(mountTarget, 0o755); err != nil {
		return err
	}
	if m.Systemctl == nil {
		mounter := m.mounter()
		_ = mounter.Unmount(ctx, mountTarget)
		return mounter.Mount(ctx, sourcePath, mountTarget)
	}
	// Clean up any legacy direct mount left inside omb-agent's own mount namespace.
	_ = m.mounter().Unmount(ctx, mountTarget)

	unitName := systemdMountUnitName(mountTarget)
	unitPath := filepath.Join(m.unitDir(), unitName)
	unitBody := renderLinuxISOMountUnit(id, sourcePath, mountTarget)

	if err := os.MkdirAll(m.unitDir(), 0o755); err != nil {
		return fmt.Errorf("create systemd unit dir: %w", err)
	}
	if err := writeAtomic(unitPath, []byte(unitBody), 0o644); err != nil {
		return fmt.Errorf("write linux mount unit: %w", err)
	}
	if err := m.Systemctl.Run(ctx, "daemon-reload"); err != nil {
		_ = os.Remove(unitPath)
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	if err := m.Systemctl.Run(ctx, "restart", unitName); err != nil {
		_ = m.Systemctl.Run(ctx, "disable", "--now", unitName)
		_ = os.Remove(unitPath)
		_ = m.Systemctl.Run(ctx, "daemon-reload")
		return fmt.Errorf("start %s: %w", unitName, err)
	}
	if err := m.Systemctl.Run(ctx, "enable", unitName); err != nil {
		return fmt.Errorf("enable %s: %w", unitName, err)
	}
	return nil
}

func (m *LinuxISOManager) unmountPersistentISO(ctx context.Context, mountTarget string) {
	if m.Systemctl != nil {
		unitName := systemdMountUnitName(mountTarget)
		unitPath := filepath.Join(m.unitDir(), unitName)
		_ = m.Systemctl.Run(ctx, "disable", "--now", unitName)
		if err := os.Remove(unitPath); err == nil {
			_ = m.Systemctl.Run(ctx, "daemon-reload")
		}
	}
	if _, err := os.Stat(mountTarget); err == nil {
		_ = m.mounter().Unmount(ctx, mountTarget)
		_ = os.Remove(mountTarget)
	}
}

// Prepare extracts vmlinuz/initrd/bootx64.efi for debian_netboot or mounts
// the ISO read-only under /mnt/omb-linux/<id> for debian_repo.
func (m *LinuxISOManager) Prepare(ctx context.Context, req LinuxISOPrepareRequest) error {
	if req.ID <= 0 {
		return fmt.Errorf("invalid linux source id")
	}
	if !validDriverHash(req.SHA256) {
		return fmt.Errorf("invalid linux source sha256")
	}
	if req.Family != "debian_netboot" && req.Family != "debian_repo" && req.Family != "rhel_anaconda" && req.Family != "astra_installer" && req.Family != "alt_propagator" && !isLinuxLiveFamily(req.Family) {
		return fmt.Errorf("unsupported linux source family %q", req.Family)
	}
	source, err := resolveWindowsISOSourceRoots(m.SourceRoots, req.WindowsISORequest, m.LocalRoot)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	before, err := os.Lstat(source)
	if err != nil || !before.Mode().IsRegular() {
		return fmt.Errorf("Linux ISO is unavailable")
	}
	iso, err := os.Open(source)
	if err != nil {
		return err
	}
	defer iso.Close()
	opened, err := iso.Stat()
	if err != nil || !os.SameFile(before, opened) || opened.Size() != req.Size || !opened.ModTime().Truncate(time.Microsecond).Equal(req.Modified.Truncate(time.Microsecond)) {
		return fmt.Errorf("Linux ISO changed before preparation")
	}

	switch req.Family {
	case "debian_netboot":
		return m.prepareNetboot(ctx, req, iso)
	case "debian_repo":
		return m.prepareRepo(ctx, req, source, iso)
	case "live_sysrescue", "live_clonezilla", "live_gparted", "live_debian", "rhel_anaconda", "astra_installer", "alt_propagator":
		return m.prepareLive(ctx, req, source)
	default:
		return fmt.Errorf("unsupported linux source family %q", req.Family)
	}
}

func (m *LinuxISOManager) prepareLive(ctx context.Context, req LinuxISOPrepareRequest, sourcePath string) error {
	// 1. Mount ISO read-only to /mnt/omb-linux/<id> so /assets/linux-repo/<id>/<sha>/ serves squashfs without copying.
	mountTarget := filepath.Join(m.mountRoot(), strconv.FormatInt(req.ID, 10))
	if err := m.mountPersistentISO(ctx, req.ID, sourcePath, mountTarget); err != nil {
		return fmt.Errorf("mount live linux iso: %w", err)
	}
	mounter := m.mounter()

	// 2. Extract kernel, initrd, and optional bootx64.efi into /srv/omb/tftp/linux-sources/<id>/<sha>/.
	sourceDir := filepath.Join(m.assetRoot(), strconv.FormatInt(req.ID, 10))
	targetDir := filepath.Join(sourceDir, req.SHA256)
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		return err
	}

	kernelRel := req.Meta.KernelPath
	initrdRel := req.Meta.InitrdPath
	if kernelRel == "" || initrdRel == "" {
		det, err := inspectMountedLinuxISO(mountTarget)
		if err != nil {
			return fmt.Errorf("mounted ISO is not a valid Live Linux image")
		}
		kernelRel = det.Meta.KernelPath
		initrdRel = det.Meta.InitrdPath
		if req.Meta.ShimPath == "" {
			req.Meta.ShimPath = det.Meta.ShimPath
		}
		if !req.Meta.ShimInEFIImg {
			req.Meta.ShimInEFIImg = det.Meta.ShimInEFIImg
			req.Meta.EFIImgPath = det.Meta.EFIImgPath
		}
	}
	kernelAbs, ok := findMountedISOFile(mountTarget, kernelRel)
	if !ok {
		return fmt.Errorf("kernel %q not found in Live ISO", kernelRel)
	}
	initrdAbs, ok := findMountedISOFile(mountTarget, initrdRel)
	if !ok {
		return fmt.Errorf("initrd %q not found in Live ISO", initrdRel)
	}

	stageDir, err := os.MkdirTemp(sourceDir, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	vmlinuzSha, err := copyFileAndHash(kernelAbs, filepath.Join(stageDir, "vmlinuz"), 0o644)
	if err != nil {
		return fmt.Errorf("extract vmlinuz: %w", err)
	}
	initrdSha, err := copyFileAndHash(initrdAbs, filepath.Join(stageDir, "initrd"), 0o644)
	if err != nil {
		return fmt.Errorf("extract initrd: %w", err)
	}

	shimSha := ""
	hasShim := false
	if req.Meta.ShimPath != "" {
		if shimAbs, ok := findMountedISOFile(mountTarget, req.Meta.ShimPath); ok {
			if s, err := copyFileAndHash(shimAbs, filepath.Join(stageDir, "bootx64.efi"), 0o644); err == nil {
				shimSha = s
				hasShim = true
			}
		}
	} else if req.Meta.ShimInEFIImg && req.Meta.EFIImgPath != "" {
		if efiAbs, ok := findMountedISOFile(mountTarget, req.Meta.EFIImgPath); ok {
			if s, err := extractShimFromEFIImage(ctx, mounter, efiAbs, filepath.Join(stageDir, "bootx64.efi")); err == nil {
				shimSha = s
				hasShim = true
			}
		}
	}

	manifest := linuxSourceManifest{
		ISOSha256:  req.SHA256,
		Family:     req.Family,
		HasShim:    hasShim,
		VmlinuzSha: vmlinuzSha,
		InitrdSha:  initrdSha,
		ShimSha:    shimSha,
		MountPoint: mountTarget,
	}
	if err := writeJSONAtomic(filepath.Join(stageDir, "manifest.json"), manifest, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(stageDir, 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(targetDir)
	if err := os.Rename(stageDir, targetDir); err != nil {
		return err
	}
	cleanupOldHashDirs(sourceDir, req.SHA256)
	if m.OnMutation != nil {
		m.OnMutation()
	}
	return nil
}

func (m *LinuxISOManager) prepareNetboot(ctx context.Context, req LinuxISOPrepareRequest, iso *os.File) error {
	sourceDir := filepath.Join(m.assetRoot(), strconv.FormatInt(req.ID, 10))
	targetDir := filepath.Join(sourceDir, req.SHA256)
	if existing, err := readLinuxManifest(filepath.Join(targetDir, "manifest.json")); err == nil && existing.ISOSha256 == req.SHA256 {
		if _, errK := os.Stat(filepath.Join(targetDir, "vmlinuz")); errK == nil {
			if _, errI := os.Stat(filepath.Join(targetDir, "initrd")); errI == nil {
				return nil
			}
		}
	}

	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		return err
	}
	mountDir, err := os.MkdirTemp("", "omb-linux-prep-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(mountDir)

	mounter := m.mounter()
	mountSource := fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), iso.Fd())
	if err := mounter.Mount(ctx, mountSource, mountDir); err != nil {
		return fmt.Errorf("mount linux iso: %w", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = mounter.Unmount(cleanupCtx, mountDir)
	}()

	// Locate kernel and initrd inside the mounted ISO.
	kernelRel := req.Meta.KernelPath
	initrdRel := req.Meta.InitrdPath
	if kernelRel == "" || initrdRel == "" {
		det, ok := inspectMountedDebianNetbootISO(mountDir)
		if !ok {
			return fmt.Errorf("mounted ISO is not a valid Debian netboot image")
		}
		kernelRel = det.Meta.KernelPath
		initrdRel = det.Meta.InitrdPath
		if req.Meta.ShimPath == "" {
			req.Meta.ShimPath = det.Meta.ShimPath
		}
		if !req.Meta.ShimInEFIImg {
			req.Meta.ShimInEFIImg = det.Meta.ShimInEFIImg
			req.Meta.EFIImgPath = det.Meta.EFIImgPath
		}
	}

	kernelAbs, ok := findMountedISOFile(mountDir, kernelRel)
	if !ok {
		return fmt.Errorf("kernel %q not found in ISO", kernelRel)
	}
	initrdAbs, ok := findMountedISOFile(mountDir, initrdRel)
	if !ok {
		return fmt.Errorf("initrd %q not found in ISO", initrdRel)
	}

	stageDir, err := os.MkdirTemp(sourceDir, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	vmlinuzSha, err := copyFileAndHash(kernelAbs, filepath.Join(stageDir, "vmlinuz"), 0o644)
	if err != nil {
		return fmt.Errorf("extract vmlinuz: %w", err)
	}
	initrdSha, err := copyFileAndHash(initrdAbs, filepath.Join(stageDir, "initrd"), 0o644)
	if err != nil {
		return fmt.Errorf("extract initrd: %w", err)
	}

	shimSha := ""
	hasShim := false
	if req.Meta.ShimPath != "" {
		if shimAbs, ok := findMountedISOFile(mountDir, req.Meta.ShimPath); ok {
			if s, err := copyFileAndHash(shimAbs, filepath.Join(stageDir, "bootx64.efi"), 0o644); err == nil {
				shimSha = s
				hasShim = true
			}
		}
	} else if req.Meta.ShimInEFIImg && req.Meta.EFIImgPath != "" {
		if efiAbs, ok := findMountedISOFile(mountDir, req.Meta.EFIImgPath); ok {
			if s, err := extractShimFromEFIImage(ctx, mounter, efiAbs, filepath.Join(stageDir, "bootx64.efi")); err == nil {
				shimSha = s
				hasShim = true
			}
		}
	}

	manifest := linuxSourceManifest{
		ISOSha256:  req.SHA256,
		Family:     req.Family,
		HasShim:    hasShim,
		VmlinuzSha: vmlinuzSha,
		InitrdSha:  initrdSha,
		ShimSha:    shimSha,
	}
	if err := writeJSONAtomic(filepath.Join(stageDir, "manifest.json"), manifest, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(stageDir, 0o755); err != nil {
		return err
	}
	_ = os.RemoveAll(targetDir)
	if err := os.Rename(stageDir, targetDir); err != nil {
		return err
	}
	cleanupOldHashDirs(sourceDir, req.SHA256)
	if m.OnMutation != nil {
		m.OnMutation()
	}
	return nil
}

func (m *LinuxISOManager) prepareRepo(ctx context.Context, req LinuxISOPrepareRequest, sourcePath string, iso *os.File) error {
	mountTarget := filepath.Join(m.mountRoot(), strconv.FormatInt(req.ID, 10))
	if err := m.mountPersistentISO(ctx, req.ID, sourcePath, mountTarget); err != nil {
		return fmt.Errorf("mount linux repo iso: %w", err)
	}

	// Also extract bootx64.efi if present so omb-control can use it as fallback shim.
	sourceDir := filepath.Join(m.assetRoot(), strconv.FormatInt(req.ID, 10))
	targetDir := filepath.Join(sourceDir, req.SHA256)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	shimSha := ""
	hasShim := false
	shimRel := req.Meta.ShimPath
	if shimRel == "" {
		shimRel = "EFI/boot/bootx64.efi"
	}
	if shimAbs, ok := findMountedISOFile(mountTarget, shimRel); ok {
		if s, err := copyFileAndHash(shimAbs, filepath.Join(targetDir, "bootx64.efi"), 0o644); err == nil {
			shimSha = s
			hasShim = true
		}
	}
	manifest := linuxSourceManifest{
		ISOSha256:  req.SHA256,
		Family:     req.Family,
		HasShim:    hasShim,
		ShimSha:    shimSha,
		MountPoint: mountTarget,
	}
	if err := writeJSONAtomic(filepath.Join(targetDir, "manifest.json"), manifest, 0o644); err != nil {
		return err
	}
	cleanupOldHashDirs(sourceDir, req.SHA256)
	_ = iso
	if m.OnMutation != nil {
		m.OnMutation()
	}
	return nil
}

// Unmount detaches any loop mount for the source ID and removes extracted assets.
func (m *LinuxISOManager) Unmount(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("invalid linux source id")
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	mountTarget := filepath.Join(m.mountRoot(), strconv.FormatInt(id, 10))
	m.unmountPersistentISO(ctx, mountTarget)
	sourceDir := filepath.Join(m.assetRoot(), strconv.FormatInt(id, 10))
	if err := os.RemoveAll(sourceDir); err != nil {
		return err
	}
	if m.OnMutation != nil {
		m.OnMutation()
	}
	return nil
}

// ReadShim reads the raw extracted bootx64.efi for a prepared source so
// omb-control can sign it with the active UEFI CA.
func (m *LinuxISOManager) ReadShim(id int64, digest string) ([]byte, error) {
	if id <= 0 || !validDriverHash(digest) {
		return nil, os.ErrNotExist
	}
	p := filepath.Join(m.assetRoot(), strconv.FormatInt(id, 10), digest, "bootx64.efi")
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLinuxShimBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxLinuxShimBytes {
		return nil, fmt.Errorf("invalid shim size")
	}
	return data, nil
}

func extractShimFromEFIImage(ctx context.Context, mounter WindowsISOMounter, efiImgPath, dstPath string) (string, error) {
	tmpMount, err := os.MkdirTemp("", "omb-efi-img-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpMount)
	if err := mounter.Mount(ctx, efiImgPath, tmpMount); err != nil {
		return "", err
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_ = mounter.Unmount(cleanupCtx, tmpMount)
	}()
	shimAbs, ok := findMountedISOFile(tmpMount, "EFI/BOOT/BOOTX64.EFI")
	if !ok {
		return "", os.ErrNotExist
	}
	return copyFileAndHash(shimAbs, dstPath, 0o644)
}

func copyFileAndHash(srcPath, dstPath string, mode os.FileMode) (string, error) {
	in, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readLinuxManifest(path string) (linuxSourceManifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return linuxSourceManifest{}, err
	}
	var m linuxSourceManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return linuxSourceManifest{}, err
	}
	return m, nil
}

func writeJSONAtomic(path string, v any, mode os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func cleanupOldHashDirs(sourceDir, keep string) {
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() == keep || strings.HasPrefix(e.Name(), ".stage-") {
			continue
		}
		_ = os.RemoveAll(filepath.Join(sourceDir, e.Name()))
	}
}

// HandlerWithLinuxISO registers Linux ISO preparation/unmount/shim endpoints on the local agent socket.
func HandlerWithLinuxISO(next http.Handler, manager *LinuxISOManager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /linux-iso/prepare", func(w http.ResponseWriter, r *http.Request) {
		if manager == nil {
			http.Error(w, "linux iso manager unavailable", http.StatusServiceUnavailable)
			return
		}
		var req LinuxISOPrepareRequest
		if !decodeAgentRequest(w, r, &req, 64<<10) {
			return
		}
		if err := manager.Prepare(r.Context(), req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /linux-iso/unmount", func(w http.ResponseWriter, r *http.Request) {
		if manager == nil {
			http.Error(w, "linux iso manager unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			ID int64 `json:"id"`
		}
		if !decodeAgentRequest(w, r, &req, 4096) {
			return
		}
		if err := manager.Unmount(r.Context(), req.ID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /linux-iso/shim/{id}/{sha256}", func(w http.ResponseWriter, r *http.Request) {
		if manager == nil {
			http.Error(w, "linux iso manager unavailable", http.StatusServiceUnavailable)
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid source id", http.StatusBadRequest)
			return
		}
		digest := r.PathValue("sha256")
		data, err := manager.ReadShim(id, digest)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				http.Error(w, "shim not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	})
	mux.Handle("/", next)
	return mux
}
