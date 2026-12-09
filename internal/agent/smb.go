package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"omb/internal/smbstorage"
)

type SMBMountRequest struct {
	Key      string `json:"key"`
	Server   string `json:"server"`
	Share    string `json:"share"`
	Subpath  string `json:"subpath"`
	Username string `json:"username"`
	Password string `json:"password"`
	Domain   string `json:"domain"`
}

type SMBAccountInfo struct {
	Username string `json:"username"`
	Domain   string `json:"domain,omitempty"`
}

type SMBSystemctl interface {
	Run(context.Context, ...string) error
}

type SMBCommandSystemctl struct{}

func (SMBCommandSystemctl) Run(ctx context.Context, args ...string) error {
	return run(ctx, "systemctl", args...)
}

type SMBManager struct {
	mu             sync.Mutex
	CredentialsDir string
	UnitDir        string
	MountRoot      string
	UploadRoot     string
	ImagesUID      string
	ImagesGID      string
	Systemctl      SMBSystemctl
	// Probe checks that a mounted share can be read. Nil uses probeDir.
	Probe      func(path string) error
	WriteProbe func(path string) error
	// SupportsUTF8 reports whether the kernel can mount CIFS with iocharset=utf8 (nls_utf8).
	// Nil uses kernelSupportsNLSUTF8.
	SupportsUTF8 func(context.Context) bool
}

func (m *SMBManager) supportsUTF8(ctx context.Context) bool {
	if m.SupportsUTF8 != nil {
		return m.SupportsUTF8(ctx)
	}
	return kernelSupportsNLSUTF8(ctx)
}

func kernelSupportsNLSUTF8(ctx context.Context) bool {
	if _, err := os.Stat("/sys/module/nls_utf8"); err == nil {
		return true
	}
	cmd := exec.CommandContext(ctx, "modinfo", "-n", "nls_utf8")
	return cmd.Run() == nil
}

func (m *SMBManager) EnableUpload(ctx context.Context, key, server, share, subpath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := smbstorage.Validate(key, server, share, subpath); err != nil {
		return err
	}
	if m.Systemctl == nil || m.UploadRoot == "" || m.ImagesUID == "" || m.ImagesGID == "" {
		return fmt.Errorf("SMB upload mount manager is not configured")
	}
	readUnitPath := filepath.Join(m.UnitDir, smbUnitName(filepath.Join(m.MountRoot, key)))
	readUnit, err := os.ReadFile(readUnitPath)
	if err != nil {
		return err
	}
	source := "//" + server + "/" + share
	if subpath != "" {
		source += "/" + subpath
	}
	if !strings.Contains(string(readUnit), "What="+source+"\n") {
		return fmt.Errorf("SMB upload source does not match existing storage")
	}
	credPath := filepath.Join(m.CredentialsDir, key+".cred")
	if info, err := os.Lstat(credPath); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("SMB credentials unavailable")
	}
	target := filepath.Join(m.UploadRoot, key)
	unitName := smbUnitName(target)
	unitPath := filepath.Join(m.UnitDir, unitName)
	utf8OK := m.supportsUTF8(ctx)
	if !utf8OK {
		log.Printf("oh my boot_: kernel module nls_utf8 is unavailable; mounting SMB upload %s without iocharset=utf8 (install linux-modules-extra for Cyrillic paths)", key)
	}
	if info, err := os.Lstat(unitPath); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular upload mount unit")
		}
		if _, err := syncMountUnitIOCharsetUTF8(unitPath, utf8OK); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		if err := os.MkdirAll(target, 0755); err != nil {
			return err
		}
		options := "credentials=" + credPath + ",rw,nosuid,nodev,noexec,uid=" + m.ImagesUID + ",gid=" + m.ImagesGID + ",file_mode=0640,dir_mode=0750"
		if utf8OK {
			options += ",iocharset=utf8"
		}
		unit := "[Unit]\nDescription=oh my boot_ SMB ISO upload " + key + "\nAfter=network-online.target\nWants=network-online.target\n\n" +
			"[Mount]\nWhat=" + source + "\nWhere=" + target + "\nType=cifs\nOptions=" + options + "\n\n" +
			"[Install]\nWantedBy=multi-user.target\n"
		if err := writeAtomic(unitPath, []byte(unit), 0644); err != nil {
			return err
		}
	}
	if err := m.Systemctl.Run(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := m.Systemctl.Run(ctx, "enable", "--now", unitName); err != nil {
		return err
	}
	probe := m.WriteProbe
	if probe == nil {
		probe = probeSMBWrite
	}
	if err := probe(target); err != nil {
		_ = m.Systemctl.Run(ctx, "disable", "--now", unitName)
		_ = os.Remove(unitPath)
		_ = m.Systemctl.Run(ctx, "daemon-reload")
		return fmt.Errorf("SMB share is not writable: %w", err)
	}
	return nil
}

func (m *SMBManager) Mount(ctx context.Context, req SMBMountRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := smbstorage.Validate(req.Key, req.Server, req.Share, req.Subpath); err != nil {
		return err
	}
	if !validCredential(req.Username, false) || !validCredential(req.Password, false) || !validCredential(req.Domain, true) {
		return fmt.Errorf("invalid SMB credentials")
	}
	if m.Systemctl == nil || m.ImagesUID == "" || m.ImagesGID == "" {
		return fmt.Errorf("SMB mount manager is not configured")
	}
	target := filepath.Join(m.MountRoot, req.Key)
	unitName := smbUnitName(target)
	unitPath := filepath.Join(m.UnitDir, unitName)
	credPath := filepath.Join(m.CredentialsDir, req.Key+".cred")
	source := "//" + req.Server + "/" + req.Share
	if req.Subpath != "" {
		source += "/" + req.Subpath
	}
	var uploadUnitName string
	if m.UploadRoot != "" {
		uploadUnitName = smbUnitName(filepath.Join(m.UploadRoot, req.Key))
		uploadUnitPath := filepath.Join(m.UnitDir, uploadUnitName)
		if info, err := os.Lstat(uploadUnitPath); err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("refusing to replace non-regular upload mount unit")
			}
			unit, err := os.ReadFile(uploadUnitPath)
			if err != nil || !strings.Contains(string(unit), "What="+source+"\n") {
				return fmt.Errorf("existing upload mount source differs from SMB storage")
			}
			if err := m.Systemctl.Run(ctx, "stop", uploadUnitName); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		} else {
			uploadUnitName = ""
		}
	}
	if err := os.MkdirAll(m.CredentialsDir, 0700); err != nil {
		return err
	}
	if err := os.MkdirAll(m.UnitDir, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0755); err != nil {
		return err
	}
	if info, err := os.Lstat(unitPath); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular mount unit")
		}
		if err := m.Systemctl.Run(ctx, "stop", unitName); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeAtomic(credPath, []byte("username="+req.Username+"\npassword="+req.Password+"\n"+optionalDomain(req.Domain)), 0600); err != nil {
		return err
	}
	options := "credentials=" + credPath + ",ro,nosuid,nodev,noexec,uid=" + m.ImagesUID + ",gid=" + m.ImagesGID + ",file_mode=0440,dir_mode=0550"
	if m.supportsUTF8(ctx) {
		options += ",iocharset=utf8"
	} else {
		log.Printf("oh my boot_: kernel module nls_utf8 is unavailable; mounting SMB %s without iocharset=utf8 (install linux-modules-extra for Cyrillic paths)", req.Key)
	}
	unit := "[Unit]\nDescription=oh my boot_ SMB ISO storage " + req.Key + "\nAfter=network-online.target\nWants=network-online.target\n\n" +
		"[Mount]\nWhat=" + source + "\nWhere=" + target + "\nType=cifs\nOptions=" + options + "\n\n" +
		"[Install]\nWantedBy=multi-user.target\n"
	if err := writeAtomic(unitPath, []byte(unit), 0644); err != nil {
		return err
	}
	if err := m.Systemctl.Run(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := m.Systemctl.Run(ctx, "enable", "--now", unitName); err != nil {
		return err
	}
	probe := m.Probe
	if probe == nil {
		probe = probeDir
	}
	if err := probe(target); err != nil {
		return fmt.Errorf("SMB share is not readable: %w", err)
	}
	if uploadUnitName != "" {
		return m.Systemctl.Run(ctx, "enable", "--now", uploadUnitName)
	}
	return nil
}

func (m *SMBManager) Remove(ctx context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := smbstorage.Validate(key, "127.0.0.1", "placeholder", ""); err != nil {
		return err
	}
	if m.Systemctl == nil {
		return fmt.Errorf("SMB mount manager is not configured")
	}
	target := filepath.Join(m.MountRoot, key)
	unitPath := filepath.Join(m.UnitDir, smbUnitName(target))
	credPath := filepath.Join(m.CredentialsDir, key+".cred")
	if m.UploadRoot != "" {
		uploadTarget := filepath.Join(m.UploadRoot, key)
		uploadUnitPath := filepath.Join(m.UnitDir, smbUnitName(uploadTarget))
		if _, err := os.Lstat(uploadUnitPath); err == nil {
			if err := m.Systemctl.Run(ctx, "disable", "--now", filepath.Base(uploadUnitPath)); err != nil {
				return err
			}
			if err := os.Remove(uploadTarget); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := os.Remove(uploadUnitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if _, err := os.Lstat(unitPath); err == nil {
		if err := m.Systemctl.Run(ctx, "disable", "--now", filepath.Base(unitPath)); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := m.Systemctl.Run(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := os.Remove(credPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (m *SMBManager) ListAccounts() map[string]SMBAccountInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]SMBAccountInfo)
	if m.CredentialsDir == "" {
		return out
	}
	files, err := filepath.Glob(filepath.Join(m.CredentialsDir, "*.cred"))
	if err != nil {
		return out
	}
	for _, path := range files {
		key := strings.TrimSuffix(filepath.Base(path), ".cred")
		if key == "" || strings.ContainsAny(key, "/\\") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var info SMBAccountInfo
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.HasPrefix(line, "username=") {
				info.Username = strings.TrimPrefix(line, "username=")
			} else if strings.HasPrefix(line, "domain=") {
				info.Domain = strings.TrimPrefix(line, "domain=")
			}
		}
		if info.Username != "" {
			out[key] = info
		}
	}
	return out
}

func optionalDomain(domain string) string {
	if domain == "" {
		return ""
	}
	return "domain=" + domain + "\n"
}

func validCredential(value string, optional bool) bool {
	if value == "" {
		return optional
	}
	return len(value) <= 1024 && !strings.HasPrefix(value, " ") && !strings.ContainsAny(value, "\x00\r\n")
}

// EnsureIOCharsetUTF8 synchronizes iocharset=utf8 across existing managed SMB
// mount unit files based on kernel nls_utf8 availability, then reloads systemd
// without unmounting active shares. When nls_utf8 is available, missing
// iocharset=utf8 is added; when nls_utf8 is absent, iocharset=utf8 is removed
// so shares do not fail with mount error(79) after reboot.
func (m *SMBManager) EnsureIOCharsetUTF8(ctx context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	updated, _, err := m.ensureIOCharsetUTF8Locked(ctx)
	return updated, err
}

func (m *SMBManager) ensureIOCharsetUTF8Locked(ctx context.Context) (int, bool, error) {
	if m.Systemctl == nil || m.UnitDir == "" || m.CredentialsDir == "" || m.MountRoot == "" {
		return 0, false, nil
	}
	utf8OK := m.supportsUTF8(ctx)
	updated := 0
	var problems []error
	for _, target := range m.mountTargets() {
		unitPath := filepath.Join(m.UnitDir, smbUnitName(target))
		changed, err := syncMountUnitIOCharsetUTF8(unitPath, utf8OK)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", filepath.Base(unitPath), err))
			continue
		}
		if changed {
			updated++
		}
	}
	if !utf8OK && (updated > 0 || len(m.mountTargets()) > 0) {
		log.Printf("oh my boot_: kernel module nls_utf8 is unavailable; SMB mounts will omit iocharset=utf8 (install linux-modules-extra for Cyrillic paths)")
	}
	if updated > 0 {
		if err := m.Systemctl.Run(ctx, "daemon-reload"); err != nil {
			problems = append(problems, err)
		}
	}
	return updated, utf8OK, errors.Join(problems...)
}

func syncMountUnitIOCharsetUTF8(unitPath string, wantUTF8 bool) (bool, error) {
	data, err := os.ReadFile(unitPath)
	if err != nil {
		return false, err
	}
	lines := strings.Split(string(data), "\n")
	inMount := false
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inMount = trimmed == "[Mount]"
			continue
		}
		if !inMount || !strings.HasPrefix(line, "Options=") {
			continue
		}
		opts := strings.TrimSpace(strings.TrimPrefix(line, "Options="))
		if wantUTF8 {
			hasCharset := false
			for _, part := range strings.Split(opts, ",") {
				if strings.HasPrefix(strings.TrimSpace(part), "iocharset=") {
					hasCharset = true
					break
				}
			}
			if hasCharset {
				return false, nil
			}
			if opts == "" {
				lines[i] = "Options=iocharset=utf8"
			} else {
				lines[i] = "Options=" + opts + ",iocharset=utf8"
			}
			changed = true
			break
		}
		// Kernel lacks nls_utf8: strip iocharset=utf8 so remounts/reboots succeed.
		parts := strings.Split(opts, ",")
		kept := make([]string, 0, len(parts))
		for _, part := range parts {
			if strings.EqualFold(strings.TrimSpace(part), "iocharset=utf8") {
				changed = true
				continue
			}
			if strings.TrimSpace(part) != "" {
				kept = append(kept, part)
			}
		}
		if !changed {
			return false, nil
		}
		lines[i] = "Options=" + strings.Join(kept, ",")
		break
	}
	if !changed {
		return false, nil
	}
	if err := writeAtomic(unitPath, []byte(strings.Join(lines, "\n")), 0644); err != nil {
		return false, err
	}
	return true, nil
}

func smbUnitName(target string) string {
	return systemdMountUnitName(target)
}
