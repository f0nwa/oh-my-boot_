package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"omb/internal/localstorage"
)

var (
	localMountKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

	ErrLocalMountBadRequest = errors.New("invalid local mount request")
	ErrLocalMountConflict   = errors.New("local mount path overlaps an existing managed path")
	ErrLocalMountForbidden  = errors.New("local folder is not readable by omb-images")
)

// LocalMountRequest describes a host directory to bind-mount under /mnt/omb-local/<key>.
type LocalMountRequest struct {
	Key             string `json:"key"`
	HostPath        string `json:"host_path"`
	CreateIfMissing bool   `json:"create_if_missing"`
}

// LocalMountResult reports the created bind-mount target and detected properties.
type LocalMountResult struct {
	MountTarget string `json:"mount_target"`
	MountPoint  string `json:"mount_point"`
	FSType      string `json:"fs_type"`
	Writable    bool   `json:"writable"`
}

// LocalDisksResponse is returned by GET /local-disks.
type LocalDisksResponse struct {
	DataRoot *localstorage.DataRootState `json:"data_root,omitempty"`
	Disks    []localstorage.MountedDisk  `json:"disks"`
}

type localMountMetadata struct {
	Key        string `json:"key"`
	HostPath   string `json:"host_path"`
	MountPoint string `json:"mount_point"`
	FSType     string `json:"fs_type"`
	ReadOnly   bool   `json:"read_only"`
}

// LocalMountManager manages systemd bind-mount units for admin-attached local folders.
type LocalMountManager struct {
	mu                sync.Mutex
	RootDir           string
	ConfigDir         string
	UnitDir           string
	MountRoot         string
	DataRootStatePath string
	ImagesUID         string
	ImagesGID         string
	Systemctl         SMBSystemctl

	DiscoverDisks func() ([]localstorage.MountedDisk, error)
	ReadMounts    func() ([]localstorage.MountEntry, error)
	ChownImages   func(path string) error
	ReadProbe     func(path string) error
	WriteProbe    func(path string) error
}

func (m *LocalMountManager) rootDir() string {
	if m.RootDir == "" {
		return "/"
	}
	return filepath.Clean(m.RootDir)
}

func (m *LocalMountManager) resolveHost(p string) string {
	root := m.rootDir()
	if root == "/" {
		return p
	}
	return filepath.Join(root, strings.TrimPrefix(p, "/"))
}

func (m *LocalMountManager) configDir() string {
	if m.ConfigDir != "" {
		return m.ConfigDir
	}
	return "/etc/omb/local-mounts"
}

func (m *LocalMountManager) unitDir() string {
	if m.UnitDir != "" {
		return m.UnitDir
	}
	return "/etc/systemd/system"
}

func (m *LocalMountManager) mountRoot() string {
	if m.MountRoot != "" {
		return m.MountRoot
	}
	return localstorage.LocalMountsRoot
}

func (m *LocalMountManager) dataRootPath() string {
	if m.DataRootStatePath != "" {
		return m.DataRootStatePath
	}
	return localstorage.DefaultDataRootStatePath
}

func (m *LocalMountManager) readMounts() ([]localstorage.MountEntry, error) {
	if m.ReadMounts != nil {
		return m.ReadMounts()
	}
	return localstorage.ReadProcMounts()
}

func (m *LocalMountManager) discoverDisks() ([]localstorage.MountedDisk, error) {
	if m.DiscoverDisks != nil {
		return m.DiscoverDisks()
	}
	return localstorage.DiscoverDisks()
}

func (m *LocalMountManager) chownCreatedDir(path string) error {
	if m.ChownImages != nil {
		return m.ChownImages(path)
	}
	if m.ImagesGID == "" {
		return nil
	}
	gid, err := strconv.Atoi(m.ImagesGID)
	if err != nil {
		return fmt.Errorf("invalid omb-images gid: %w", err)
	}
	if err := os.Chown(path, 0, gid); err != nil {
		return err
	}
	return os.Chmod(path, os.ModeSetgid|0o770)
}

func (m *LocalMountManager) probeRead(ctx context.Context, path string) error {
	if m.ReadProbe != nil {
		return m.ReadProbe(path)
	}
	cmd := exec.CommandContext(ctx, "runuser", "-u", "omb-images", "--", "test", "-r", path, "-a", "-x", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func (m *LocalMountManager) probeWrite(path string) error {
	if m.WriteProbe != nil {
		return m.WriteProbe(path)
	}
	return defaultNFSWriteProbe(path, m.ImagesUID, m.ImagesGID)
}

// ListDisks returns the active OMB data root (if relocated) and mounted local disks.
func (m *LocalMountManager) ListDisks() (LocalDisksResponse, error) {
	disks, err := m.discoverDisks()
	if err != nil {
		return LocalDisksResponse{}, err
	}
	if disks == nil {
		disks = []localstorage.MountedDisk{}
	}
	resp := LocalDisksResponse{Disks: disks}
	if st, err := localstorage.LoadDataRootState(m.dataRootPath()); err == nil && st.DataDir != "" {
		resp.DataRoot = &st
	}
	return resp, nil
}

func (m *LocalMountManager) existingMetadata() ([]localMountMetadata, error) {
	files, err := filepath.Glob(filepath.Join(m.configDir(), "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []localMountMetadata
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var meta localMountMetadata
		if json.Unmarshal(raw, &meta) == nil && meta.Key != "" && meta.HostPath != "" {
			out = append(out, meta)
		}
	}
	return out, nil
}

// Mount validates host_path, optionally creates it, detects read/write access for
// omb-images, and creates + enables a systemd bind-mount under /mnt/omb-local/<key>.
func (m *LocalMountManager) Mount(ctx context.Context, req LocalMountRequest) (LocalMountResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !localMountKeyRe.MatchString(req.Key) {
		return LocalMountResult{}, fmt.Errorf("%w: invalid storage key", ErrLocalMountBadRequest)
	}
	if m.Systemctl == nil {
		return LocalMountResult{}, fmt.Errorf("local mount manager is not configured")
	}
	hostPath, err := localstorage.ValidateHostPathInRoot(m.rootDir(), req.HostPath)
	if err != nil {
		return LocalMountResult{}, fmt.Errorf("%w: %v", ErrLocalMountBadRequest, err)
	}

	if st, err := localstorage.LoadDataRootState(m.dataRootPath()); err == nil && st.DataDir != "" {
		if localstorage.PathsOverlap(hostPath, st.DataDir) {
			return LocalMountResult{}, fmt.Errorf("%w: path overlaps OMB data directory %s", ErrLocalMountConflict, st.DataDir)
		}
	}
	existing, err := m.existingMetadata()
	if err != nil {
		return LocalMountResult{}, err
	}
	for _, meta := range existing {
		if meta.Key == req.Key || localstorage.PathsOverlap(hostPath, meta.HostPath) {
			return LocalMountResult{}, fmt.Errorf("%w: path overlaps mounted storage %s", ErrLocalMountConflict, meta.HostPath)
		}
	}

	resolved := m.resolveHost(hostPath)
	created := false
	info, statErr := os.Lstat(resolved)
	if statErr != nil {
		if !errors.Is(statErr, os.ErrNotExist) {
			return LocalMountResult{}, statErr
		}
		if !req.CreateIfMissing {
			return LocalMountResult{}, fmt.Errorf("%w: directory does not exist: %s", ErrLocalMountBadRequest, hostPath)
		}
		if err := os.MkdirAll(resolved, 0o770); err != nil {
			return LocalMountResult{}, fmt.Errorf("create directory %s: %w", hostPath, err)
		}
		if err := m.chownCreatedDir(resolved); err != nil {
			_ = os.Remove(resolved)
			return LocalMountResult{}, fmt.Errorf("set permissions on %s: %w", hostPath, err)
		}
		created = true
	} else {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return LocalMountResult{}, fmt.Errorf("%w: path is not a regular directory: %s", ErrLocalMountBadRequest, hostPath)
		}
	}

	if err := m.probeRead(ctx, resolved); err != nil {
		if created {
			_ = os.Remove(resolved)
		}
		return LocalMountResult{}, fmt.Errorf("%w: user omb-images cannot read %s (check directory permissions / group omb-images)", ErrLocalMountForbidden, hostPath)
	}

	writable := m.probeWrite(resolved) == nil

	mounts, _ := m.readMounts()
	mountEntry, _ := localstorage.FindMountForPath(hostPath, mounts)
	mountPoint := mountEntry.MountPoint
	if mountPoint == "" {
		mountPoint = "/"
	}
	fsType := mountEntry.FSType

	target := filepath.Join(m.mountRoot(), req.Key)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return LocalMountResult{}, fmt.Errorf("create mount target %s: %w", target, err)
	}

	unitName := localstorage.MountUnitName(target)
	unitPath := filepath.Join(m.unitDir(), unitName)
	unitContent := localstorage.RenderBindMountUnit(
		"oh my boot_ local storage "+req.Key,
		hostPath,
		target,
		mountPoint,
		!writable,
	)
	if err := writeAtomic(unitPath, []byte(unitContent), 0o644); err != nil {
		_ = os.Remove(target)
		return LocalMountResult{}, fmt.Errorf("write mount unit: %w", err)
	}
	if err := m.Systemctl.Run(ctx, "daemon-reload"); err != nil {
		_ = os.Remove(unitPath)
		_ = os.Remove(target)
		return LocalMountResult{}, fmt.Errorf("daemon-reload: %w", err)
	}
	if err := m.Systemctl.Run(ctx, "enable", "--now", unitName); err != nil {
		_ = m.Systemctl.Run(ctx, "disable", "--now", unitName)
		_ = os.Remove(unitPath)
		_ = m.Systemctl.Run(ctx, "daemon-reload")
		_ = os.Remove(target)
		return LocalMountResult{}, fmt.Errorf("start local mount unit: %w", err)
	}

	if err := os.MkdirAll(m.configDir(), 0o750); err != nil {
		return LocalMountResult{}, err
	}
	meta := localMountMetadata{
		Key:        req.Key,
		HostPath:   hostPath,
		MountPoint: mountPoint,
		FSType:     fsType,
		ReadOnly:   !writable,
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return LocalMountResult{}, err
	}
	metaBytes = append(metaBytes, '\n')
	if err := writeAtomic(filepath.Join(m.configDir(), req.Key+".json"), metaBytes, 0o600); err != nil {
		_ = m.Systemctl.Run(ctx, "disable", "--now", unitName)
		_ = os.Remove(unitPath)
		_ = m.Systemctl.Run(ctx, "daemon-reload")
		_ = os.Remove(target)
		return LocalMountResult{}, err
	}

	return LocalMountResult{
		MountTarget: target,
		MountPoint:  mountPoint,
		FSType:      fsType,
		Writable:    writable,
	}, nil
}

// Remove unmounts and removes the systemd bind-mount unit and metadata for key,
// never modifying or deleting files in the underlying host directory.
func (m *LocalMountManager) Remove(ctx context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !localMountKeyRe.MatchString(key) {
		return fmt.Errorf("%w: invalid storage key", ErrLocalMountBadRequest)
	}
	if m.Systemctl == nil {
		return fmt.Errorf("local mount manager is not configured")
	}

	target := filepath.Join(m.mountRoot(), key)
	unitName := localstorage.MountUnitName(target)
	unitPath := filepath.Join(m.unitDir(), unitName)

	_ = m.Systemctl.Run(ctx, "disable", "--now", unitName)
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = m.Systemctl.Run(ctx, "daemon-reload")
	if err := os.Remove(filepath.Join(m.configDir(), key+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(target)
	return nil
}

// RecoverMounts restarts inactive managed local bind-mount units.
func (m *LocalMountManager) RecoverMounts(ctx context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.Systemctl == nil {
		return nil, nil
	}
	metas, err := m.existingMetadata()
	if err != nil {
		return nil, err
	}
	var actions []string
	var problems []error
	for _, meta := range metas {
		target := filepath.Join(m.mountRoot(), meta.Key)
		unitName := localstorage.MountUnitName(target)
		if err := m.Systemctl.Run(ctx, "is-active", "--quiet", unitName); err == nil {
			continue
		}
		if err := m.Systemctl.Run(ctx, "start", unitName); err != nil {
			problems = append(problems, fmt.Errorf("local mount %s: %w", meta.Key, err))
			continue
		}
		actions = append(actions, "recovered local mount "+meta.Key)
	}
	return actions, errors.Join(problems...)
}

// HandlerWithLocalMounts adds GET /local-disks and POST /local-mounts/{mount,remove}.
func HandlerWithLocalMounts(base http.Handler, manager *LocalMountManager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /local-disks", func(w http.ResponseWriter, r *http.Request) {
		if manager == nil {
			http.Error(w, "local mounts unavailable", http.StatusServiceUnavailable)
			return
		}
		resp, err := manager.ListDisks()
		if err != nil {
			http.Error(w, "cannot list local disks", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("POST /local-mounts/mount", func(w http.ResponseWriter, r *http.Request) {
		if manager == nil {
			http.Error(w, "local mounts unavailable", http.StatusServiceUnavailable)
			return
		}
		var req LocalMountRequest
		if !decodeAgentRequest(w, r, &req, 4096) {
			return
		}
		res, err := manager.Mount(r.Context(), req)
		if err != nil {
			switch {
			case errors.Is(err, ErrLocalMountBadRequest):
				http.Error(w, err.Error(), http.StatusBadRequest)
			case errors.Is(err, ErrLocalMountConflict):
				http.Error(w, err.Error(), http.StatusConflict)
			case errors.Is(err, ErrLocalMountForbidden):
				http.Error(w, err.Error(), http.StatusForbidden)
			default:
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	})
	mux.HandleFunc("POST /local-mounts/remove", func(w http.ResponseWriter, r *http.Request) {
		if manager == nil {
			http.Error(w, "local mounts unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Key string `json:"key"`
		}
		if !decodeAgentRequest(w, r, &req, 4096) {
			return
		}
		if err := manager.Remove(r.Context(), req.Key); err != nil {
			if errors.Is(err, ErrLocalMountBadRequest) {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if base != nil {
		mux.Handle("/", base)
	}
	return mux
}
