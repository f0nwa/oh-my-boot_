package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omb/internal/localstorage"
)

type fakeRelocateRunner struct {
	calls  [][]string
	active bool
}

func (f *fakeRelocateRunner) Run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name == "systemctl" && len(args) >= 2 && args[0] == "is-active" {
		if f.active {
			return nil, nil
		}
		return nil, errors.New("inactive")
	}
	return nil, nil
}

func TestDataRelocateManagerInfoStartAndCleanup(t *testing.T) {
	root := t.TempDir()
	isoDir := filepath.Join(root, "var/lib/omb/images/iso")
	if err := os.MkdirAll(isoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(isoDir, "win11.iso"), bytes.Repeat([]byte("a"), 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRelocateRunner{}
	mgr := &DataRelocateManager{
		RootDir: root,
		Runner:  runner,
		DiscoverDisks: func() ([]localstorage.MountedDisk, error) {
			return []localstorage.MountedDisk{
				{MountPoint: "/", FSType: "ext4", TotalBytes: 80 << 30, FreeBytes: 30 << 30, UsedPercent: 62, IsRoot: true},
				{MountPoint: "/data", FSType: "ext4", TotalBytes: 200 << 30, FreeBytes: 185 << 30, UsedPercent: 7, IsRoot: false},
				{MountPoint: "/mnt/tiny", FSType: "ext4", TotalBytes: 1 << 30, FreeBytes: 100 << 20, UsedPercent: 90, IsRoot: false},
			}, nil
		},
		FreeSpace: func(string) (uint64, error) { return 185 << 30, nil },
		Now:       func() time.Time { return time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC) },
	}

	info, err := mgr.Info(context.Background())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if !info.HasSuitableTarget {
		t.Fatalf("expected HasSuitableTarget=true, got %+v", info)
	}
	if info.RootDisk == nil || !info.RootDisk.IsRoot {
		t.Fatalf("expected RootDisk populated, got %+v", info.RootDisk)
	}
	if len(info.Candidates) != 2 || !info.Candidates[0].EnoughSpace || info.Candidates[1].EnoughSpace {
		t.Fatalf("unexpected candidates: %+v", info.Candidates)
	}
	if info.Candidates[0].SuggestedPath != "/data/omb" {
		t.Fatalf("suggested path = %q", info.Candidates[0].SuggestedPath)
	}

	st, err := mgr.Start(context.Background(), "/data/omb")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if st.State != "running" || st.TargetDir != "/data/omb" {
		t.Fatalf("unexpected status: %+v", st)
	}
	foundRun := false
	for _, c := range runner.calls {
		if len(c) > 0 && c[0] == "systemd-run" && strings.Contains(strings.Join(c, " "), "relocate-data --yes /data/omb") {
			foundRun = true
		}
	}
	if !foundRun {
		t.Fatalf("expected systemd-run invocation, got %v", runner.calls)
	}

	// Simulate completed relocation with backup and test CleanupOld.
	bkRel := "/var/lib/omb/deployment/relocate-backup-20261207T190000Z"
	if err := os.MkdirAll(filepath.Join(root, strings.TrimPrefix(bkRel, "/"), "iso"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := localstorage.SaveDataRootState(mgr.dataRootPath(), localstorage.DataRootState{
		DataDir:        "/data/omb",
		MountPoint:     "/data",
		FSType:         "ext4",
		PreviousBackup: bkRel,
	}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.CleanupOld(context.Background()); err != nil {
		t.Fatalf("CleanupOld: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, strings.TrimPrefix(bkRel, "/"))); !os.IsNotExist(err) {
		t.Fatalf("expected backup dir removed, err=%v", err)
	}
	afterSt, _ := localstorage.LoadDataRootState(mgr.dataRootPath())
	if afterSt.PreviousBackup != "" {
		t.Fatalf("expected PreviousBackup cleared, got %q", afterSt.PreviousBackup)
	}
}

func TestHandlerWithDataRelocateEndpoints(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "data"), 0o755)
	mgr := &DataRelocateManager{
		RootDir: root,
		Runner:  &fakeRelocateRunner{},
		DiscoverDisks: func() ([]localstorage.MountedDisk, error) {
			return []localstorage.MountedDisk{
				{MountPoint: "/", FSType: "ext4", TotalBytes: 80 << 30, FreeBytes: 30 << 30, IsRoot: true},
			}, nil
		},
		FreeSpace: func(string) (uint64, error) { return 100 << 30, nil },
	}
	h := HandlerWithDataRelocate(http.NotFoundHandler(), mgr)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/data-root/relocate-info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /data-root/relocate-info = %d: %s", rec.Code, rec.Body.String())
	}
	var info DataRelocateInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.HasSuitableTarget {
		t.Fatalf("expected HasSuitableTarget=false when only root disk exists")
	}
}
