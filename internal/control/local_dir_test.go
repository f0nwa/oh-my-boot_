package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/images"
	"omb/internal/localstorage"
)

type fakeLocalMountsAPI struct {
	mu        sync.Mutex
	disksResp agent.LocalDisksResponse
	disksErr  error
	mountRes  agent.LocalMountResult
	mountErr  error
	removeErr error
	mounted   []agent.LocalMountRequest
	removed   []string
}

func (f *fakeLocalMountsAPI) LocalDisks(_ context.Context) (agent.LocalDisksResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.disksResp, f.disksErr
}

func (f *fakeLocalMountsAPI) MountLocalDir(_ context.Context, req agent.LocalMountRequest) (agent.LocalMountResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mounted = append(f.mounted, req)
	if f.mountErr != nil {
		return agent.LocalMountResult{}, f.mountErr
	}
	res := f.mountRes
	if res.MountTarget == "" {
		res.MountTarget = "/mnt/omb-local/" + req.Key
	}
	return res, nil
}

func (f *fakeLocalMountsAPI) RemoveLocalDir(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, key)
	return f.removeErr
}

type fakeLocalDirImagesAPI struct {
	fakeImagesAPI
	mu      sync.Mutex
	created []images.LocalDirStorageInput
	deleted []int64
}

func (f *fakeLocalDirImagesAPI) Catalog(ctx context.Context) (images.Catalog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fakeImagesAPI.Catalog(ctx)
}

func (f *fakeLocalDirImagesAPI) Scan(ctx context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fakeImagesAPI.Scan(ctx, id)
}

func (f *fakeLocalDirImagesAPI) CreateLocalDir(_ context.Context, input images.LocalDirStorageInput) (images.Storage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, input)
	st := images.Storage{
		ID:             12,
		Name:           input.Name,
		Kind:           "local_dir",
		Root:           input.Root,
		Key:            input.Key,
		HostPath:       input.HostPath,
		MountPoint:     input.MountPoint,
		FSType:         input.FSType,
		UploadsEnabled: input.UploadsEnabled,
		Uploads:        input.UploadsEnabled,
		State:          "ready",
	}
	f.catalog.Storages = append(f.catalog.Storages, st)
	return st, nil
}

func (f *fakeLocalDirImagesAPI) DeleteLocalDir(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, id)
	return nil
}

func TestStoragesPageShowsLocalDirMenuDialogAndDataRoot(t *testing.T) {
	for _, lang := range []string{langRU, langEN} {
		srv := &Server{
			Store: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Language: lang, Enabled: true}},
			Images: &fakeLocalDirImagesAPI{
				fakeImagesAPI: fakeImagesAPI{
					catalog: images.Catalog{
						Storages: []images.Storage{
							{ID: 1, Name: "Local", Kind: "local", Root: "/var/lib/omb-images/iso", State: "ready", Uploads: true, Total: 200 << 30, Free: 180 << 30},
							{ID: 2, Name: "Archive", Kind: "local_dir", Root: "/mnt/omb-local/ld_1", Key: "ld_1", HostPath: "/mnt/nvme/iso-archive", MountPoint: "/mnt/nvme", FSType: "xfs", State: "ready", Uploads: true, UploadsEnabled: true, Total: 500 << 30, Free: 420 << 30},
						},
					},
				},
			},
			DiskUsage: fakeDiskUsageAPI{
				report: agent.DiskUsageReport{
					Filesystems: []agent.LocalFilesystem{{ID: "dev2", MountSample: "/srv/omb/tftp", TotalBytes: 200 << 30, FreeBytes: 180 << 30}},
				},
			},
			LocalMounts: &fakeLocalMountsAPI{
				disksResp: agent.LocalDisksResponse{
					DataRoot: &localstorage.DataRootState{DataDir: "/data/omb", MountPoint: "/data", FSType: "ext4"},
				},
			},
		}

		body := libraryGet(t, srv, "/storages")
		for _, want := range []string{
			"data-local-dir-add",
			`id="local-dir-create-dialog"`,
			"/data/omb",
			"/data/omb/iso",
			"/mnt/nvme/iso-archive",
			`data-storage-delete-kind="local_dir"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET /storages (%s) missing %q", lang, want)
			}
		}
		if strings.Contains(body, "<details") || strings.Contains(body, "<summary") {
			t.Errorf("GET /storages (%s) must not contain <details> or <summary>", lang)
		}
	}
}

func TestLocalDisksAPIAdminOnlyAndFallback(t *testing.T) {
	lm := &fakeLocalMountsAPI{
		disksResp: agent.LocalDisksResponse{
			Disks: []localstorage.MountedDisk{{MountPoint: "/data", Device: "/dev/sdb1", FSType: "ext4", TotalBytes: 200 << 30, FreeBytes: 194 << 30, UsedPercent: 3}},
		},
	}

	// Observer gets 403
	obsSrv := &Server{Store: authOnlyStore{user: User{ID: 2, Username: "obs", Role: "observer", Enabled: true}}, LocalMounts: lm}
	req := httptest.NewRequest(http.MethodGet, "/api/storages/local-disks", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec := httptest.NewRecorder()
	obsSrv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("observer GET /api/storages/local-disks = %d, want 403", rec.Code)
	}

	// Admin gets 200 with disks
	adminSrv := &Server{Store: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true}}, LocalMounts: lm}
	req = httptest.NewRequest(http.MethodGet, "/api/storages/local-disks", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	adminSrv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /api/storages/local-disks = %d", rec.Code)
	}
	var resp agent.LocalDisksResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Disks) != 1 || resp.Disks[0].MountPoint != "/data" {
		t.Fatalf("unexpected disks response: %+v", resp)
	}

	// Agent error falls back cleanly to empty disks list (200)
	lm.disksErr = errors.New("agent offline")
	req = httptest.NewRequest(http.MethodGet, "/api/storages/local-disks", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	adminSrv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("fallback GET /api/storages/local-disks = %d, want 200", rec.Code)
	}
}

func TestLocalDirCreateAndRemoveFlow(t *testing.T) {
	img := &fakeLocalDirImagesAPI{}
	lm := &fakeLocalMountsAPI{
		mountRes: agent.LocalMountResult{MountPoint: "/data", FSType: "ext4", Writable: true},
	}
	srv := &Server{
		Store:       authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true}},
		Images:      img,
		LocalMounts: lm,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.StartOperations(ctx)
	h := srv.Handler()

	csrf := CSRFToken("test-token")
	form := url.Values{
		"csrf":              {csrf},
		"host_path":         {"/data/iso-archive"},
		"create_if_missing": {"on"},
		"name":              {"Archive"},
	}
	req := httptest.NewRequest(http.MethodPost, "/images/local-dir", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /images/local-dir = %d: %s", rec.Code, rec.Body.String())
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		img.mu.Lock()
		n := len(img.created)
		img.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	lm.mu.Lock()
	mounted := append([]agent.LocalMountRequest(nil), lm.mounted...)
	lm.mu.Unlock()
	img.mu.Lock()
	created := append([]images.LocalDirStorageInput(nil), img.created...)
	img.mu.Unlock()
	if len(mounted) != 1 || mounted[0].HostPath != "/data/iso-archive" || !mounted[0].CreateIfMissing {
		t.Fatalf("expected MountLocalDir call, got %+v", mounted)
	}
	if len(created) != 1 || created[0].Name != "Archive" || !created[0].UploadsEnabled {
		t.Fatalf("expected CreateLocalDir call, got %+v", created)
	}

	// Remove storage
	rmForm := url.Values{"csrf": {csrf}, "admin_password": {testAdminConfirmPassword}}
	req = httptest.NewRequest(http.MethodPost, "/images/local-dir/12/remove", strings.NewReader(rmForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /images/local-dir/12/remove = %d: %s", rec.Code, rec.Body.String())
	}
	if len(lm.removed) != 1 || len(img.deleted) != 1 || img.deleted[0] != 12 {
		t.Fatalf("expected remove + delete calls, got removed=%v deleted=%v", lm.removed, img.deleted)
	}
}
