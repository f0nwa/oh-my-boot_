package localstorage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	// DefaultDataRootStatePath records the active relocated data directory.
	DefaultDataRootStatePath = "/etc/omb/data-root.json"
	// DefaultRelocateStatusPath records the latest async relocate-data run status.
	DefaultRelocateStatusPath = "/var/lib/omb/deployment/relocate-status.json"
	// DataMountsDropInName is the systemd drop-in name added to OMB services.
	DataMountsDropInName = "10-omb-data-mounts.conf"
	// LocalMountsRoot is the parent directory for admin-attached local folders.
	LocalMountsRoot = "/mnt/omb-local"
)

// DataMountServices lists systemd units that depend on the core data bind-mounts.
var DataMountServices = []string{
	"omb-agent.service",
	"omb-boot.service",
	"omb-control.service",
	"omb-images.service",
	"omb-dnsmasq.service",
	"smbd.service",
}

// DataBinding describes one heavy OMB directory bound into a custom data root.
type DataBinding struct {
	Key    string
	Target string
	Owner  string
	Group  string
	Mode   os.FileMode
}

// CoreDataBindings lists the heavy OMB directories moved to --data-dir.
var CoreDataBindings = []DataBinding{
	{Key: "iso", Target: "/var/lib/omb/images/iso", Owner: "root", Group: "omb-images", Mode: os.ModeSetgid | 0o770},
	{Key: "tftp", Target: "/srv/omb/tftp", Owner: "root", Group: "root", Mode: 0o755},
	{Key: "drivers", Target: "/var/lib/omb/agent/drivers", Owner: "root", Group: "omb-control", Mode: 0o750},
	{Key: "os-drivers", Target: "/var/lib/omb/os-drivers", Owner: "root", Group: "omb-images", Mode: os.ModeSetgid | 0o775},
	{Key: "uefica-usb", Target: "/var/lib/omb/agent/uefica-usb", Owner: "root", Group: "omb-control", Mode: 0o750},
}

// DataRootState persists metadata about a custom OMB data directory.
type DataRootState struct {
	DataDir        string    `json:"data_dir"`
	MountPoint     string    `json:"mount_point,omitempty"`
	FSType         string    `json:"fs_type,omitempty"`
	ConfiguredAt   time.Time `json:"configured_at,omitempty"`
	PreviousBackup string    `json:"previous_backup,omitempty"`
}

// LoadDataRootState reads DataRootState from path. Missing file returns empty state.
func LoadDataRootState(path string) (DataRootState, error) {
	if path == "" {
		path = DefaultDataRootStatePath
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DataRootState{}, nil
		}
		return DataRootState{}, fmt.Errorf("read data-root state: %w", err)
	}
	var st DataRootState
	if err := json.Unmarshal(raw, &st); err != nil {
		return DataRootState{}, fmt.Errorf("parse data-root state: %w", err)
	}
	return st, nil
}

// SaveDataRootState atomically writes DataRootState to path with mode 0644.
func SaveDataRootState(path string, st DataRootState) error {
	if path == "" {
		path = DefaultDataRootStatePath
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal data-root state: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create data-root dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".data-root-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp data-root: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}

// RelocateStatus records the latest asynchronous or CLI data relocation status.
type RelocateStatus struct {
	State      string    `json:"state"` // "running", "ok", "error"
	TargetDir  string    `json:"target_dir,omitempty"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// LoadRelocateStatus reads RelocateStatus from path. Missing file returns empty status.
func LoadRelocateStatus(path string) (RelocateStatus, error) {
	if path == "" {
		path = DefaultRelocateStatusPath
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RelocateStatus{}, nil
		}
		return RelocateStatus{}, fmt.Errorf("read relocate status: %w", err)
	}
	var st RelocateStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return RelocateStatus{}, fmt.Errorf("parse relocate status: %w", err)
	}
	return st, nil
}

// SaveRelocateStatus atomically writes RelocateStatus to path with mode 0644.
func SaveRelocateStatus(path string, st RelocateStatus) error {
	if path == "" {
		path = DefaultRelocateStatusPath
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal relocate status: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create relocate status dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".relocate-status-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp relocate status: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
