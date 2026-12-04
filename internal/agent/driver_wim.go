package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"omb/internal/drivers"
	"omb/internal/winpe"
)

type SelectedINF struct {
	PackageSHA256 string `json:"package_sha256"`
	INFPath       string `json:"inf_path"`
}

type DriverBuildRequest struct {
	ConfigID       int64         `json:"config_id"`
	ProfileID      int64         `json:"profile_id"`
	BootImageID    int64         `json:"boot_image_id,omitempty"`
	BootProfileID  int64         `json:"boot_profile_id,omitempty"`
	InstallImageID int64         `json:"install_image_id,omitempty"`
	InstallFile    string        `json:"install_file,omitempty"`
	AnswerID       int64         `json:"answer_id"`
	PackageINFs    []SelectedINF `json:"package_infs"`
}

type DriverBuildResult struct {
	WIMKey       string `json:"wim_key"`
	WIMSHA256    string `json:"wim_sha256"`
	ScriptSHA256 string `json:"script_sha256"`
}

type DriverBuildCheck struct {
	Request DriverBuildRequest `json:"request"`
	Result  DriverBuildResult  `json:"result"`
}

type driverConfigManifest struct {
	Request DriverBuildRequest `json:"request"`
	Result  DriverBuildResult  `json:"result"`
}

type DriverCommandRunner interface {
	Run(context.Context, string, string, ...string) ([]byte, error)
}

type ExecDriverCommandRunner struct{}

func (ExecDriverCommandRunner) Run(ctx context.Context, input, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s failed: %w: %s", name, err, string(out))
	}
	return out, nil
}

var bootIndexLine = regexp.MustCompile(`(?m)^Boot Index:\s*([0-9]+)\s*$`)

func (m *DriverManager) bootImageRoot() string {
	if m.BootImageRoot != "" {
		return m.BootImageRoot
	}
	if m.ProfileRoot != "" {
		return filepath.Join(filepath.Dir(m.ProfileRoot), "windows-boot-images")
	}
	return ""
}

func (m *DriverManager) sourceBootWIM(req DriverBuildRequest) (string, error) {
	if req.BootImageID > 0 {
		root := m.bootImageRoot()
		if root == "" {
			return "", fmt.Errorf("boot image root is unavailable")
		}
		source := filepath.Join(root, strconv.FormatInt(req.BootImageID, 10), "boot.wim")
		if err := requireRegularISOFile(filepath.Dir(source), "boot.wim"); err != nil {
			return "", err
		}
		return source, nil
	}
	profileID := req.ProfileID
	if req.BootProfileID > 0 {
		profileID = req.BootProfileID
	}
	source := filepath.Join(m.ProfileRoot, strconv.FormatInt(profileID, 10), "boot.wim")
	if err := requireRegularISOFile(filepath.Dir(source), "boot.wim"); err != nil {
		return "", err
	}
	return source, nil
}

func (m *DriverManager) PrepareConfig(ctx context.Context, req DriverBuildRequest) (DriverBuildResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.validateBuildRequest(req); err != nil {
		return DriverBuildResult{}, err
	}
	source, err := m.sourceBootWIM(req)
	if err != nil {
		return DriverBuildResult{}, err
	}
	sourceHash, sourceSize, err := m.cachedHashFile(source)
	if err != nil {
		return DriverBuildResult{}, err
	}
	script, err := m.driverScript(req)
	if err != nil {
		return DriverBuildResult{}, err
	}
	key := driverWIMKey(sourceHash, req.PackageINFs)
	if err := os.MkdirAll(m.WIMRoot, 0755); err != nil {
		return DriverBuildResult{}, err
	}
	if err := os.MkdirAll(m.ConfigRoot, 0750); err != nil {
		return DriverBuildResult{}, err
	}
	wimHash, err := m.ensureDriverWIM(ctx, source, sourceSize, key, req.PackageINFs)
	if err != nil {
		return DriverBuildResult{}, err
	}
	scriptSum := sha256.Sum256(script)
	result := DriverBuildResult{WIMKey: key, WIMSHA256: wimHash, ScriptSHA256: hex.EncodeToString(scriptSum[:])}
	if err := m.publishDriverConfig(req, result, script); err != nil {
		return DriverBuildResult{}, err
	}
	return result, nil
}

func (m *DriverManager) CheckConfig(ctx context.Context, req DriverBuildRequest, result DriverBuildResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.validateBuildRequest(req); err != nil {
		return err
	}
	source, err := m.sourceBootWIM(req)
	if err != nil {
		return err
	}
	sourceHash, _, err := m.cachedHashFile(source)
	if err != nil {
		return err
	}
	if driverWIMKey(sourceHash, req.PackageINFs) != result.WIMKey {
		return fmt.Errorf("driver WIM key differs")
	}
	actualWIM, _, err := m.cachedHashFile(filepath.Join(m.WIMRoot, result.WIMKey, "boot.wim"))
	if err != nil || actualWIM != result.WIMSHA256 {
		return fmt.Errorf("derived WinPE WIM differs")
	}
	final := filepath.Join(m.ConfigRoot, strconv.FormatInt(req.ConfigID, 10))
	stored, err := os.ReadFile(filepath.Join(final, "build.json"))
	if err != nil {
		return err
	}
	var manifest driverConfigManifest
	if err := json.Unmarshal(stored, &manifest); err != nil {
		return err
	}
	if !sameDriverBuild(req, manifest.Request) || manifest.Result != result {
		return fmt.Errorf("driver configuration differs")
	}
	actual, err := os.ReadFile(filepath.Join(final, "omb-setup.cmd"))
	if err != nil {
		return fmt.Errorf("published WinPE script is unavailable")
	}
	// Published configurations freeze their script as well as their WIM. Check
	// those bytes against the manifest and caller snapshot, not a newer recipe.
	scriptSum := sha256.Sum256(actual)
	if hex.EncodeToString(scriptSum[:]) != result.ScriptSHA256 {
		return fmt.Errorf("published WinPE script differs")
	}
	return ctx.Err()
}

// WarmConfigHashes preloads source and derived boot.wim digests into hashCache
// at startup so initial menu verification avoids recomputing ~600 MB WIM files.
func (m *DriverManager) WarmConfigHashes(ctx context.Context) {
	if m == nil || m.ConfigRoot == "" {
		return
	}
	entries, err := os.ReadDir(m.ConfigRoot)
	if err != nil {
		return
	}
	seen := make(map[string]bool)
	paths := make([]string, 0, len(entries)*2)
	addPath := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(m.ConfigRoot, entry.Name(), "build.json"))
		if err != nil {
			continue
		}
		var manifest driverConfigManifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			continue
		}
		if src, err := m.sourceBootWIM(manifest.Request); err == nil {
			addPath(src)
		}
		if m.WIMRoot != "" && validDriverHash(manifest.Result.WIMKey) {
			addPath(filepath.Join(m.WIMRoot, manifest.Result.WIMKey, "boot.wim"))
		}
	}
	for _, p := range paths {
		if ctx.Err() != nil {
			return
		}
		_, _, _ = m.cachedHashFile(p)
	}
}

func (m *DriverManager) validateBuildRequest(req DriverBuildRequest) error {
	if req.ConfigID <= 0 || req.ProfileID < 0 || req.BootImageID < 0 || req.BootProfileID < 0 || (req.ProfileID <= 0 && req.BootImageID <= 0 && req.BootProfileID <= 0) || req.InstallImageID < 0 || req.AnswerID < 0 || len(req.PackageINFs) == 0 || len(req.PackageINFs) > 128 {
		return fmt.Errorf("invalid driver configuration")
	}
	checkedPkg := make(map[string]bool, len(req.PackageINFs))
	for _, selected := range req.PackageINFs {
		if !validDriverHash(selected.PackageSHA256) || selected.INFPath == "" || path.IsAbs(selected.INFPath) || path.Clean(selected.INFPath) != selected.INFPath || strings.ContainsAny(selected.INFPath, "\\\x00") {
			return fmt.Errorf("invalid INF selection")
		}
		if !checkedPkg[selected.PackageSHA256] {
			if err := m.checkPackage(selected.PackageSHA256); err != nil {
				return err
			}
			checkedPkg[selected.PackageSHA256] = true
		}
		data, err := os.ReadFile(filepath.Join(m.Root, selected.PackageSHA256, "inventory.json"))
		if err != nil {
			return err
		}
		var inventory drivers.Inventory
		if err := json.Unmarshal(data, &inventory); err != nil {
			return err
		}
		found := false
		for _, inf := range inventory.INFs {
			if inf.Path == selected.INFPath && inf.Architecture == "amd64" {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("selected INF is missing or not x64")
		}
	}
	return nil
}

func (m *DriverManager) driverScript(req DriverBuildRequest) ([]byte, error) {
	var base []byte
	var err error
	shareSubdir := ""
	if req.InstallImageID > 0 {
		tmpl, password, ok := resolveWinPETemplateAndPassword(m.Template, m.Password)
		if req.InstallFile == "" || !ok {
			return nil, fmt.Errorf("split install driver startup requires install_file, WinPE template, and SMB password")
		}
		shareSubdir = installImageDirName(req.InstallImageID)
		setupSource := `X:\sources\setup.exe`
		if req.ProfileID > 0 {
			setupSource = fmt.Sprintf(`Y:\%d\sources\setup.exe`, req.ProfileID)
		}
		base, err = winpe.RenderSplitInstallStartup(tmpl, password, setupSource, shareSubdir, req.InstallFile)
		if err != nil {
			return nil, err
		}
	} else if req.ProfileID > 0 {
		root := filepath.Join(m.ProfileRoot, strconv.FormatInt(req.ProfileID, 10))
		if err := requireRegularISOFile(root, "omb-setup.cmd"); err != nil {
			return nil, err
		}
		base, err = os.ReadFile(filepath.Join(root, "omb-setup.cmd"))
		if err != nil {
			return nil, err
		}
		shareSubdir = strconv.FormatInt(req.ProfileID, 10)
	} else {
		return nil, fmt.Errorf("standalone boot image driver startup requires install_image_id or profile_id")
	}
	if req.AnswerID > 0 {
		base, err = winpe.RenderAnswerStartupSubdir(base, shareSubdir)
		if err != nil {
			return nil, err
		}
	}
	paths := make([]string, 0, len(req.PackageINFs))
	for _, selected := range req.PackageINFs {
		paths = append(paths, path.Join("omb-drivers", selected.PackageSHA256, selected.INFPath))
	}
	return winpe.RenderDriverStartup(base, paths)
}

func driverWIMKey(sourceHash string, selected []SelectedINF) string {
	h := sha256.New()
	_, _ = io.WriteString(h, sourceHash+"\x00")
	for _, item := range selected {
		_, _ = io.WriteString(h, item.PackageSHA256+"\x00"+item.INFPath+"\x00")
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m *DriverManager) ensureDriverWIM(ctx context.Context, source string, sourceSize int64, key string, selected []SelectedINF) (string, error) {
	final := filepath.Join(m.WIMRoot, key)
	if _, err := os.Lstat(final); err == nil {
		return m.readCachedDriverWIM(final)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	free := m.FreeBytes
	if free == nil {
		free = driverFreeBytes
	}
	available, err := free(m.WIMRoot)
	if err != nil {
		return "", err
	}
	if available < uint64(sourceSize)*2+(512<<20) {
		return "", fmt.Errorf("insufficient space for derived WinPE WIM")
	}
	stage, err := os.MkdirTemp(m.WIMRoot, ".driver-wim-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	copyPath := filepath.Join(stage, "boot.wim")
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	out, err := os.OpenFile(copyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		in.Close()
		return "", err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := in.Close()
	writeCloseErr := out.Close()
	if copyErr != nil || closeErr != nil || writeCloseErr != nil {
		return "", fmt.Errorf("copy source WinPE WIM failed")
	}
	runner := m.Runner
	if runner == nil {
		runner = ExecDriverCommandRunner{}
	}
	info, err := runner.Run(ctx, "", "wimlib-imagex", "info", copyPath)
	if err != nil {
		return "", err
	}
	match := bootIndexLine.FindSubmatch(info)
	if len(match) != 2 || string(match[1]) == "0" {
		return "", fmt.Errorf("WinPE WIM has no boot index")
	}
	var commands strings.Builder
	seen := map[string]bool{}
	for _, item := range selected {
		if seen[item.PackageSHA256] {
			continue
		}
		seen[item.PackageSHA256] = true
		src := filepath.Join(m.Root, item.PackageSHA256, "files")
		if strings.ContainsAny(src, "\"\r\n") {
			return "", fmt.Errorf("driver storage path cannot be quoted")
		}
		fmt.Fprintf(&commands, "add \"%s\" \"/Windows/System32/omb-drivers/%s\"\n", src, item.PackageSHA256)
	}
	if _, err := runner.Run(ctx, commands.String(), "wimlib-imagex", "update", copyPath, string(match[1])); err != nil {
		return "", err
	}
	if _, err := runner.Run(ctx, "", "wimlib-imagex", "verify", copyPath); err != nil {
		return "", err
	}
	wimHash, _, err := hashFile(copyPath)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stage, "sha256"), []byte(wimHash), 0644); err != nil {
		return "", err
	}
	if err := os.Chmod(stage, 0755); err != nil {
		return "", err
	}
	if err := os.Rename(stage, final); err != nil {
		return "", err
	}
	return wimHash, nil
}

func (m *DriverManager) readCachedDriverWIM(root string) (string, error) {
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("cached WinPE WIM is unavailable")
	}
	want, err := os.ReadFile(filepath.Join(root, "sha256"))
	if err != nil {
		return "", err
	}
	if !validDriverHash(string(want)) {
		return "", fmt.Errorf("cached WinPE WIM hash is invalid")
	}
	actual, _, err := m.cachedHashFile(filepath.Join(root, "boot.wim"))
	if err != nil || actual != string(want) {
		return "", fmt.Errorf("cached WinPE WIM differs")
	}
	return actual, nil
}

// DefaultDriverConfigsRoot stores rendered WinPE driver startup scripts outside
// /srv/omb/tftp so dnsmasq TFTP cannot serve credentials bypassing omb-boot HTTP
// subnet access policy.
const DefaultDriverConfigsRoot = "/var/lib/omb/windows-driver-configs"

// LegacyDriverConfigsRoot is the pre-hardening path inside /srv/omb/tftp.
const LegacyDriverConfigsRoot = "/srv/omb/tftp/windows-driver-configs"

// MigrateDriverConfigsRoot moves existing numeric driver config directories from
// oldRoot (/srv/omb/tftp/windows-driver-configs) to newRoot (/var/lib/omb/windows-driver-configs)
// with restricted permissions (0750 dirs, 0640 files) and removes the legacy directory
// once empty. It is safe to call on every startup.
func MigrateDriverConfigsRoot(oldRoot, newRoot string) error {
	if newRoot == "" {
		return nil
	}
	if err := os.MkdirAll(newRoot, 0750); err != nil {
		return err
	}
	_ = os.Chmod(newRoot, 0750)
	if oldRoot == "" || filepath.Clean(oldRoot) == filepath.Clean(newRoot) {
		return nil
	}
	info, err := os.Lstat(oldRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(oldRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !isNumericDirName(name) {
			continue
		}
		srcDir := filepath.Join(oldRoot, name)
		srcInfo, lerr := os.Lstat(srcDir)
		if lerr != nil || srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.IsDir() {
			continue
		}
		dstDir := filepath.Join(newRoot, name)
		if _, derr := os.Lstat(dstDir); derr == nil {
			// Already migrated; remove stale copy from TFTP root.
			_ = os.RemoveAll(srcDir)
			continue
		}
		if rerr := os.Rename(srcDir, dstDir); rerr != nil {
			if cerr := copyPlainDir(srcDir, dstDir, 0750, 0640); cerr != nil {
				return fmt.Errorf("migrate driver config %s: %w", name, cerr)
			}
			_ = os.RemoveAll(srcDir)
		}
		_ = tightenDirPerms(dstDir, 0750, 0640)
	}
	_ = os.Remove(oldRoot)
	return nil
}

func isNumericDirName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}

func copyPlainDir(srcDir, dstDir string, dirMode, fileMode os.FileMode) error {
	stage := dstDir + ".migrate-tmp"
	_ = os.RemoveAll(stage)
	if err := os.MkdirAll(stage, dirMode); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	for _, e := range entries {
		srcPath := filepath.Join(srcDir, e.Name())
		fi, err := os.Lstat(srcPath)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(srcPath)
		if err != nil {
			_ = os.RemoveAll(stage)
			return err
		}
		if err := os.WriteFile(filepath.Join(stage, e.Name()), data, fileMode); err != nil {
			_ = os.RemoveAll(stage)
			return err
		}
	}
	if err := os.Chmod(stage, dirMode); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	if err := os.Rename(stage, dstDir); err != nil {
		_ = os.RemoveAll(stage)
		return err
	}
	return nil
}

func tightenDirPerms(dir string, dirMode, fileMode os.FileMode) error {
	_ = os.Chmod(dir, dirMode)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
			_ = os.Chmod(p, fileMode)
		}
	}
	return nil
}

func (m *DriverManager) publishDriverConfig(req DriverBuildRequest, result DriverBuildResult, script []byte) error {
	final := filepath.Join(m.ConfigRoot, strconv.FormatInt(req.ConfigID, 10))
	if _, err := os.Lstat(final); err == nil {
		stored, err := os.ReadFile(filepath.Join(final, "build.json"))
		if err != nil {
			return err
		}
		var manifest driverConfigManifest
		if err := json.Unmarshal(stored, &manifest); err != nil {
			return err
		}
		if !sameDriverBuild(req, manifest.Request) || manifest.Result != result {
			return fmt.Errorf("driver configuration is immutable")
		}
		actual, err := os.ReadFile(filepath.Join(final, "omb-setup.cmd"))
		if err != nil || !bytes.Equal(actual, script) {
			return fmt.Errorf("existing driver script differs")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(m.ConfigRoot, ".driver-config-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	manifest, err := json.Marshal(driverConfigManifest{Request: req, Result: result})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "build.json"), manifest, 0640); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stage, "omb-setup.cmd"), script, 0640); err != nil {
		return err
	}
	if err := os.Chmod(stage, 0750); err != nil {
		return err
	}
	return os.Rename(stage, final)
}

func sameDriverBuild(a, b DriverBuildRequest) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Equal(left, right)
}

func hashFile(name string) (string, int64, error) {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", 0, fmt.Errorf("required file is unavailable: %s", name)
	}
	f, err := os.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

func driverFreeBytes(root string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}
