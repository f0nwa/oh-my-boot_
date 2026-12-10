package update

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const statusFilename = "status.json"

type Release struct {
	CurrentCommit string `json:"current_commit,omitempty"`
	Current       string `json:"current,omitempty"`
	Target        string `json:"target,omitempty"`
	Channel       string `json:"channel,omitempty"`
	Commit        string `json:"commit,omitempty"`
	Services      string `json:"services,omitempty"`
}

type Status struct {
	ID            string     `json:"id,omitempty"`
	State         string     `json:"state"`
	Phase         string     `json:"phase,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	Detail        string     `json:"detail,omitempty"`
	LogBytes      int64      `json:"log_bytes,omitempty"`
	DownloadDone  int64      `json:"download_done,omitempty"`
	DownloadTotal int64      `json:"download_total,omitempty"`
	Release       Release    `json:"release"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

// OnlineCheckResult describes the outcome of checking GitHub Releases for an online update.
type OnlineCheckResult struct {
	State          string `json:"state"`
	Repo           string `json:"repo,omitempty"`
	Channel        string `json:"channel,omitempty"`
	OSVersion      string `json:"os_version,omitempty"`
	CurrentVersion string `json:"current_version,omitempty"`
	TargetVersion  string `json:"target_version,omitempty"`
	Tag            string `json:"tag,omitempty"`
	ReleaseURL     string `json:"release_url,omitempty"`
	PublishedAt    string `json:"published_at,omitempty"`
	AssetName      string `json:"asset_name,omitempty"`
	AssetSize      int64  `json:"asset_size,omitempty"`
	Error          string `json:"error,omitempty"`
}

func loadStatus(dir string) (Status, error) {
	data, err := os.ReadFile(filepath.Join(dir, statusFilename))
	if errors.Is(err, os.ErrNotExist) {
		return Status{State: "idle"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	var status Status
	err = json.Unmarshal(data, &status)
	return status, err
}

func writeStatus(dir string, status Status) error {
	file, err := os.CreateTemp(dir, ".status-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := json.NewEncoder(file).Encode(status); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, statusFilename))
}
