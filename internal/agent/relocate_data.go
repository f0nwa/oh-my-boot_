package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"omb/internal/localstorage"
)

const (
	relocateUnitName       = "omb-relocate-data.service"
	minRelocateMarginBytes = 512 << 20 // 512 MiB
)

// RelocateDiskCandidate describes a mounted non-root filesystem available for
// relocating OMB heavy data directories.
type RelocateDiskCandidate struct {
	MountPoint    string `json:"mount_point"`
	Device        string `json:"device,omitempty"`
	FSType        string `json:"fs_type"`
	TotalBytes    uint64 `json:"total_bytes"`
	FreeBytes     uint64 `json:"free_bytes"`
	UsedPercent   int    `json:"used_percent"`
	SuggestedPath string `json:"suggested_path"`
	EnoughSpace   bool   `json:"enough_space"`
}

// DataRelocateInfo describes current OMB data location, relocation eligibility,
// mounted target disks, backup cleanup state, and last relocation status.
type DataRelocateInfo struct {
	DataRoot          *localstorage.DataRootState  `json:"data_root,omitempty"`
	RootDisk          *localstorage.MountedDisk    `json:"root_disk,omitempty"`
	Status            *localstorage.RelocateStatus `json:"status,omitempty"`
	Running           bool                         `json:"running"`
	DataBytes         uint64                       `json:"data_bytes"`
	DataFiles         int64                        `json:"data_files"`
	RequiredBytes     uint64                       `json:"required_bytes"`
	BackupBytes       uint64                       `json:"backup_bytes"`
	BackupExists      bool                         `json:"backup_exists"`
	PendingUpdate     bool                         `json:"pending_update"`
	HasSuitableTarget bool                         `json:"has_suitable_target"`
	Candidates        []RelocateDiskCandidate      `json:"candidates"`
}

// DataRelocateManager coordinates asynchronous OMB data directory relocation
// and post-relocation backup cleanup from omb-agent.
type DataRelocateManager struct {
	mu                sync.Mutex
	RootDir           string
	DataRootStatePath string
	StateDir          string
	OMBBinary         string
	Runner            CommandRunner
	DiscoverDisks     func() ([]localstorage.MountedDisk, error)
	FreeSpace         func(path string) (uint64, error)
	Now               func() time.Time
	OnMutation        func()
}

func (m *DataRelocateManager) rootDir() string {
	if m.RootDir != "" {
		return m.RootDir
	}
	return "/"
}

func (m *DataRelocateManager) resolve(abs string) string {
	if m.RootDir == "" || m.RootDir == "/" {
		return abs
	}
	return filepath.Join(m.RootDir, strings.TrimPrefix(filepath.Clean(abs), "/"))
}

func (m *DataRelocateManager) dataRootPath() string {
	if m.DataRootStatePath != "" {
		return m.DataRootStatePath
	}
	return m.resolve(localstorage.DefaultDataRootStatePath)
}

func (m *DataRelocateManager) stateDir() string {
	if m.StateDir != "" {
		return m.StateDir
	}
	return m.resolve("/var/lib/omb/deployment")
}

func (m *DataRelocateManager) statusPath() string {
	return filepath.Join(m.stateDir(), "relocate-status.json")
}

func (m *DataRelocateManager) ombBinary() string {
	if m.OMBBinary != "" {
		return m.OMBBinary
	}
	return "/usr/local/bin/omb"
}

func (m *DataRelocateManager) runner() CommandRunner {
	if m.Runner != nil {
		return m.Runner
	}
	return ExecDriverCommandRunner{}
}

func (m *DataRelocateManager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *DataRelocateManager) discoverDisks() ([]localstorage.MountedDisk, error) {
	if m.DiscoverDisks != nil {
		return m.DiscoverDisks()
	}
	return localstorage.DiscoverDisks()
}

func (m *DataRelocateManager) freeSpaceAt(path string) (uint64, error) {
	if m.FreeSpace != nil {
		return m.FreeSpace(path)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

func (m *DataRelocateManager) isRelocateUnitActive(ctx context.Context) bool {
	_, err := m.runner().Run(ctx, "", "systemctl", "is-active", "--quiet", relocateUnitName)
	return err == nil
}

func (m *DataRelocateManager) measureCoreData() (uint64, int64, uint64) {
	var totalBytes uint64
	var totalFiles int64
	for _, b := range localstorage.CoreDataBindings {
		bytesN, filesN, err := dirSizeAndFiles(m.resolve(b.Target))
		if err != nil {
			continue
		}
		totalBytes += bytesN
		totalFiles += filesN
	}
	margin := totalBytes / 10
	if margin < minRelocateMarginBytes {
		margin = minRelocateMarginBytes
	}
	return totalBytes, totalFiles, totalBytes + margin
}

// Info inspects mounted disks, current OMB data size, backup state and relocation status.
func (m *DataRelocateManager) Info(ctx context.Context) (DataRelocateInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	info := DataRelocateInfo{
		Candidates: []RelocateDiskCandidate{},
	}
	st, err := localstorage.LoadDataRootState(m.dataRootPath())
	if err != nil {
		return DataRelocateInfo{}, err
	}
	if st.DataDir != "" {
		stCopy := st
		info.DataRoot = &stCopy
	}
	relSt, err := localstorage.LoadRelocateStatus(m.statusPath())
	if err == nil && relSt.State != "" {
		relCopy := relSt
		info.Status = &relCopy
		if relSt.State == "running" {
			if m.isRelocateUnitActive(ctx) || (!relSt.StartedAt.IsZero() && m.now().Sub(relSt.StartedAt) < 15*time.Second) {
				info.Running = true
			}
		}
	}
	if _, err := os.Stat(filepath.Join(m.stateDir(), "PENDING")); err == nil {
		info.PendingUpdate = true
	}

	info.DataBytes, info.DataFiles, info.RequiredBytes = m.measureCoreData()

	if st.PreviousBackup != "" {
		bkPath := m.resolve(st.PreviousBackup)
		if fi, err := os.Stat(bkPath); err == nil && fi.IsDir() {
			info.BackupExists = true
			bkBytes, _, _ := dirSizeAndFiles(bkPath)
			info.BackupBytes = bkBytes
		}
	}

	currentMount := "/"
	if st.DataDir != "" && st.MountPoint != "" {
		currentMount = filepath.Clean(st.MountPoint)
	}

	disks, err := m.discoverDisks()
	if err == nil {
		for _, d := range disks {
			mp := filepath.Clean(d.MountPoint)
			if d.IsRoot || mp == "/" {
				dCopy := d
				info.RootDisk = &dCopy
				continue
			}
			if mp == currentMount {
				continue
			}
			enough := d.FreeBytes >= info.RequiredBytes
			if enough && !info.PendingUpdate {
				info.HasSuitableTarget = true
			}
			info.Candidates = append(info.Candidates, RelocateDiskCandidate{
				MountPoint:    mp,
				Device:        d.Device,
				FSType:        d.FSType,
				TotalBytes:    d.TotalBytes,
				FreeBytes:     d.FreeBytes,
				UsedPercent:   d.UsedPercent,
				SuggestedPath: filepath.Join(mp, "omb"),
				EnoughSpace:   enough,
			})
		}
	}
	return info, nil
}

// Start validates targetDir and launches `omb relocate-data --yes <targetDir>`
// inside an independent transient systemd unit so it can safely stop OMB services.
func (m *DataRelocateManager) Start(ctx context.Context, rawTarget string) (localstorage.RelocateStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := os.Stat(filepath.Join(m.stateDir(), "PENDING")); err == nil {
		return localstorage.RelocateStatus{}, fmt.Errorf("pending update marker detected")
	}
	if m.isRelocateUnitActive(ctx) {
		return localstorage.RelocateStatus{}, fmt.Errorf("data relocation is already in progress")
	}
	targetDir, err := localstorage.ValidateHostPathInRoot(m.rootDir(), strings.TrimSpace(rawTarget))
	if err != nil {
		return localstorage.RelocateStatus{}, err
	}
	prevState, err := localstorage.LoadDataRootState(m.dataRootPath())
	if err != nil {
		return localstorage.RelocateStatus{}, err
	}
	if prevState.DataDir != "" && localstorage.PathsOverlap(targetDir, prevState.DataDir) {
		return localstorage.RelocateStatus{}, fmt.Errorf("target directory overlaps current data directory (%s)", prevState.DataDir)
	}
	resolvedTarget := m.resolve(targetDir)
	if entries, err := os.ReadDir(resolvedTarget); err == nil {
		if len(entries) > 0 {
			return localstorage.RelocateStatus{}, fmt.Errorf("target directory is not empty: %s", targetDir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return localstorage.RelocateStatus{}, err
	}

	_, _, requiredBytes := m.measureCoreData()
	probeDir := nearestExistingAncestorDir(resolvedTarget)
	freeBytes, err := m.freeSpaceAt(probeDir)
	if err != nil {
		return localstorage.RelocateStatus{}, fmt.Errorf("check free space: %w", err)
	}
	if freeBytes < requiredBytes {
		return localstorage.RelocateStatus{}, fmt.Errorf("insufficient free space: need %.1f GiB, available %.1f GiB", float64(requiredBytes)/(1<<30), float64(freeBytes)/(1<<30))
	}

	status := localstorage.RelocateStatus{
		State:     "running",
		TargetDir: targetDir,
		StartedAt: m.now().UTC(),
	}
	if err := localstorage.SaveRelocateStatus(m.statusPath(), status); err != nil {
		return localstorage.RelocateStatus{}, err
	}

	// Reset any previous failed transient unit name before starting a new one.
	_, _ = m.runner().Run(ctx, "", "systemctl", "reset-failed", relocateUnitName)
	out, err := m.runner().Run(ctx, "", "systemd-run",
		"--unit=omb-relocate-data",
		"--collect",
		"--no-block",
		"--property=Type=oneshot",
		m.ombBinary(), "relocate-data", "--yes", targetDir,
	)
	if err != nil {
		errStatus := localstorage.RelocateStatus{
			State:      "error",
			TargetDir:  targetDir,
			Error:      strings.TrimSpace(string(out)),
			StartedAt:  status.StartedAt,
			FinishedAt: m.now().UTC(),
		}
		if errStatus.Error == "" {
			errStatus.Error = err.Error()
		}
		_ = localstorage.SaveRelocateStatus(m.statusPath(), errStatus)
		return localstorage.RelocateStatus{}, fmt.Errorf("start relocation unit: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return status, nil
}

// CleanupOld removes the previous relocation backup directory and clears PreviousBackup.
func (m *DataRelocateManager) CleanupOld(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.isRelocateUnitActive(ctx) {
		return fmt.Errorf("data relocation is currently in progress")
	}
	st, err := localstorage.LoadDataRootState(m.dataRootPath())
	if err != nil {
		return err
	}
	if st.PreviousBackup == "" {
		return fmt.Errorf("no previous data backup found")
	}
	cleanBk := filepath.Clean(st.PreviousBackup)
	if cleanBk == "/" || cleanBk == "." || strings.Contains(cleanBk, "..") {
		return fmt.Errorf("refusing to remove unsafe backup path: %s", st.PreviousBackup)
	}
	if st.DataDir != "" && localstorage.PathsOverlap(cleanBk, st.DataDir) {
		return fmt.Errorf("refusing to remove backup overlapping active data dir")
	}
	if err := os.RemoveAll(m.resolve(cleanBk)); err != nil {
		return fmt.Errorf("remove previous backup: %w", err)
	}
	st.PreviousBackup = ""
	if err := localstorage.SaveDataRootState(m.dataRootPath(), st); err != nil {
		return err
	}
	if m.OnMutation != nil {
		m.OnMutation()
	}
	return nil
}

func nearestExistingAncestorDir(path string) string {
	cur := filepath.Clean(path)
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "/"
		}
		cur = parent
	}
}

func dirSizeAndFiles(root string) (uint64, int64, error) {
	var total uint64
	var files int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return nil
			}
			total += uint64(info.Size())
			files++
		}
		return nil
	})
	return total, files, err
}
