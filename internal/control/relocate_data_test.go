package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"omb/internal/agent"
	"omb/internal/images"
	"omb/internal/localstorage"
)

type fakeDataRelocateAPI struct {
	info       agent.DataRelocateInfo
	startedDir string
	cleanedUp  bool
	startErr   error
	cleanupErr error
}

func (f *fakeDataRelocateAPI) RelocateInfo(context.Context) (agent.DataRelocateInfo, error) {
	return f.info, nil
}

func (f *fakeDataRelocateAPI) StartRelocate(_ context.Context, targetDir string) (localstorage.RelocateStatus, error) {
	f.startedDir = targetDir
	if f.startErr != nil {
		return localstorage.RelocateStatus{}, f.startErr
	}
	return localstorage.RelocateStatus{State: "running", TargetDir: targetDir}, nil
}

func (f *fakeDataRelocateAPI) CleanupOldBackup(context.Context) error {
	f.cleanedUp = true
	return f.cleanupErr
}

func TestStoragesPageRelocateButtonRootDiskAndBackupStrip(t *testing.T) {
	// 1. No suitable target disk -> button hidden.
	relAPI := &fakeDataRelocateAPI{
		info: agent.DataRelocateInfo{
			HasSuitableTarget: false,
			RootDisk:          &localstorage.MountedDisk{MountPoint: "/", TotalBytes: 80 << 30, FreeBytes: 30 << 30, UsedPercent: 62, IsRoot: true},
		},
	}
	s := sampleSpaceTestServer("admin", langRU, fakeDiskUsageAPI{
		report: agent.DiskUsageReport{
			Filesystems: []agent.LocalFilesystem{{ID: "1", TotalBytes: 80 << 30, FreeBytes: 30 << 30}},
		},
	})
	s.DataRelocate = relAPI
	s.Images = &fakeImagesAPI{catalog: images.Catalog{Storages: []images.Storage{{ID: 1, Name: "Local", Kind: "local", State: "ready", Root: "/var/lib/omb/images/iso"}}}}

	body := libraryGet(t, s, "/storages")
	if strings.Contains(body, "data-relocate-open") {
		t.Fatalf("expected relocate button hidden when HasSuitableTarget=false")
	}
	if strings.Contains(body, "root-disk-strip") {
		t.Fatalf("expected root-disk-strip hidden when data is on root disk")
	}

	// 2. Relocated to /data/omb with backup + another suitable disk -> button, root-disk-strip, and backup-strip shown.
	relAPI.info = agent.DataRelocateInfo{
		DataRoot:          &localstorage.DataRootState{DataDir: "/data/omb", MountPoint: "/data", FSType: "ext4", PreviousBackup: "/var/lib/omb/deployment/relocate-backup-1"},
		RootDisk:          &localstorage.MountedDisk{MountPoint: "/", TotalBytes: 80 << 30, FreeBytes: 20 << 30, UsedPercent: 75, IsRoot: true},
		HasSuitableTarget: true,
		BackupExists:      true,
		BackupBytes:       4 << 30,
		DataBytes:         4 << 30,
		RequiredBytes:     5 << 30,
	}
	body2 := libraryGet(t, s, "/storages")
	for _, want := range []string{"data-relocate-open", "root-disk-strip", "backup-strip", "data-relocate-cleanup-open", "/var/lib/omb/deployment/relocate-backup-1"} {
		if !strings.Contains(body2, want) {
			t.Fatalf("expected %q in /storages HTML", want)
		}
	}
}

func TestStoragesRelocateStartAndCleanupRequireAdminConfirm(t *testing.T) {
	relAPI := &fakeDataRelocateAPI{
		info: agent.DataRelocateInfo{HasSuitableTarget: true},
	}
	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 1, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true},
		},
		adminPassword: "SecretPassword!1",
	}
	s := &Server{Store: store, DataRelocate: relAPI}

	postForm := func(path string, vals url.Values) *httptest.ResponseRecorder {
		vals.Set("csrf", CSRFToken("test-token"))
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	// Missing ack -> 400
	rec := postForm("/storages/relocate", url.Values{"target_dir": {"/data/omb"}, "admin_password": {"SecretPassword!1"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing confirm_ack = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// Valid request with ack + password -> 202 JSON
	rec2 := postForm("/storages/relocate", url.Values{"target_dir": {"/data/omb"}, "confirm_ack": {"1"}, "admin_password": {"SecretPassword!1"}})
	if rec2.Code != http.StatusAccepted {
		t.Fatalf("POST /storages/relocate = %d: %s", rec2.Code, rec2.Body.String())
	}
	if relAPI.startedDir != "/data/omb" {
		t.Fatalf("startedDir = %q, want /data/omb", relAPI.startedDir)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &payload); err != nil || payload["ok"] != true {
		t.Fatalf("unexpected JSON response: %s", rec2.Body.String())
	}

	// Cleanup old backup -> 200 JSON
	rec3 := postForm("/storages/relocate/cleanup-old", url.Values{"admin_password": {"SecretPassword!1"}})
	if rec3.Code != http.StatusOK || !relAPI.cleanedUp {
		t.Fatalf("POST /storages/relocate/cleanup-old = %d cleanedUp=%v body=%s", rec3.Code, relAPI.cleanedUp, rec3.Body.String())
	}
}
