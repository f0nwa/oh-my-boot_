package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"omb/internal/drivers"
	"omb/internal/images"
	"omb/internal/ueficausb"
)

type blockedUSBBuilder struct {
	*fakeUEFICAUSB
	started chan struct{}
	release <-chan struct{}
}

func (b *blockedUSBBuilder) BuildUEFICAUSB(ctx context.Context, id int64, loader string) (ueficausb.Result, error) {
	close(b.started)
	select {
	case <-b.release:
	case <-ctx.Done():
		return ueficausb.Result{}, ctx.Err()
	}
	res, err := b.fakeUEFICAUSB.BuildUEFICAUSB(ctx, id, loader)
	b.cached = res.Key
	return res, err
}

func TestUEFICAUSBCacheHitStreamsZipAndColdBuildQueues(t *testing.T) {
	s, _, usb := ueficaServer("observer")
	values := url.Values{"profile_id": {"17"}, "loader": {"2011"}}
	usb.cached = "17-2011-0123456789abcdef"
	res := postMenuOperation(s, t.Context(), "/usb/uefica", values, true)
	if res.Code != http.StatusOK || res.Body.String() != usb.data || len(usb.builds) != 0 {
		t.Fatalf("cache hit: status %d, builds %v", res.Code, usb.builds)
	}
	usb.cached = ""
	usb.archives = []ueficausb.Archive{{ProfileID: 17, Loader: "2011", Size: 42}}
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	b := &blockedUSBBuilder{fakeUEFICAUSB: usb, started: make(chan struct{}), release: release}
	s.UEFICAUSB = b
	reply := make(chan *httptest.ResponseRecorder, 1)
	go func() { reply <- postMenuOperation(s, t.Context(), "/usb/uefica", values, true) }()
	select {
	case res = <-reply:
		if res.Code != http.StatusAccepted || !strings.Contains(res.Body.String(), "usb_build") {
			t.Fatalf("cache miss: %d %s", res.Code, res.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("POST waited for the USB builder")
	}
	select {
	case <-b.started:
	case <-time.After(time.Second):
		t.Fatal("USB worker did not start")
	}
	dup := postMenuOperation(s, t.Context(), "/usb/uefica", values, true)
	if dup.Code != http.StatusAccepted || len(currentMenuOperations(t, s).Items) != 1 {
		t.Fatalf("USB build was not deduplicated: %d", dup.Code)
	}
	unblock()
	if !s.WaitOperationsIdle(3 * time.Second) {
		t.Fatal("USB build did not finish")
	}
	items := currentMenuOperations(t, s).Items
	if len(items) != 1 || items[0].State != "done" || len(items[0].Actions) != 1 || items[0].Actions[0].Kind != "download" {
		t.Fatalf("USB download action: %+v", items)
	}
	if got := libraryGet(t, s, items[0].Actions[0].Href); got != usb.data {
		t.Fatalf("downloaded ZIP = %q", got)
	}
}

type blockedDriverImport struct {
	fakeDriverAgent
	archive chan string
	release <-chan struct{}
}

func (d *blockedDriverImport) ImportDriverPackage(ctx context.Context, body io.Reader, size int64) (drivers.Inventory, error) {
	archive, ok := body.(*os.File)
	if !ok {
		return drivers.Inventory{}, errors.New("expected an independent temporary file")
	}
	d.archive <- archive.Name()
	select {
	case <-d.release:
	case <-ctx.Done():
		return drivers.Inventory{}, ctx.Err()
	}
	return d.fakeDriverAgent.ImportDriverPackage(ctx, body, size)
}

func TestDriversImportSpoolsUploadRunsWorkerInBackgroundAndCleansTempFile(t *testing.T) {
	store := &driverPageStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "operator", Enabled: true}}}
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	agent := &blockedDriverImport{archive: make(chan string, 1), release: release}
	s := &Server{Store: store, DriverPackages: agent}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := testDriverUpload(t, "zip", CSRFToken("test-token"), "driver.zip", oneDriverZIP(t)).WithContext(ctx)
	req.Header.Set("Accept", "application/json")
	res := httptest.NewRecorder()
	reply := make(chan struct{})
	go func() { s.Handler().ServeHTTP(res, req); close(reply) }()
	select {
	case <-reply:
		if res.Code != http.StatusAccepted {
			t.Fatalf("driver HTTP status %d: %s", res.Code, res.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("POST waited for driver import")
	}
	cancel()
	var path string
	select {
	case path = <-agent.archive:
	case <-time.After(time.Second):
		t.Fatal("driver import did not start")
	}
	unblock()
	if !s.WaitOperationsIdle(3*time.Second) || len(store.packages) != 1 {
		t.Fatal("driver package was not imported")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary archive left at %s: %v", path, err)
	}
	var accepted struct{ Operation Operation }
	if err := json.Unmarshal(res.Body.Bytes(), &accepted); err != nil {
		t.Fatal(err)
	}
	for _, op := range currentMenuOperations(t, s).Items {
		if op.ID == accepted.Operation.ID && op.Kind == "driver_import" && op.State == "done" {
			return
		}
	}
	t.Fatal("completed driver operation is missing")
}

type blockedISOUpload struct {
	fakeImagesAPI
	started chan struct{}
	release <-chan struct{}
}

func (f *blockedISOUpload) UploadISO(ctx context.Context, id int64, folder, name string, body io.Reader, size int64) (images.UploadResult, error) {
	close(f.started)
	<-f.release
	return f.fakeImagesAPI.UploadISO(ctx, id, folder, name, body, size)
}

func TestUploadTrackerCapturesImagesAndSystemUpdateWithAdminRedaction(t *testing.T) {
	for _, system := range []bool{false, true} {
		t.Run(map[bool]string{true: "update", false: "ISO"}[system], func(t *testing.T) {
			role, path, name, code := "operator", "/images/upload/3?name=private.iso", "private.iso", http.StatusCreated
			if system {
				role, path, name, code = "admin", "/system/update/upload", "private.tar.gz", http.StatusOK
			}
			started, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			s := &Server{Store: authOnlyStore{user: User{ID: 1, Username: role, Role: role, Enabled: true}}}
			if system {
				s.updateClient = &http.Client{Transport: updateRoundTrip(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/upload" {
						close(started)
						<-release
						_, _ = io.Copy(io.Discard, r.Body)
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"state":"ready"}`))}, nil
				})}
			} else {
				s.Images = &blockedISOUpload{fakeImagesAPI: fakeImagesAPI{catalog: images.Catalog{Storages: []images.Storage{localStorage(true)}}}, started: started, release: release}
			}
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("sample data"))
			req.Header.Set("X-CSRF-Token", CSRFToken("test-token"))
			req.Header.Set("Content-Type", "application/gzip")
			req.Header.Set("Content-Disposition", "attachment; filename="+name)
			req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
			rec := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { s.Handler().ServeHTTP(rec, req); close(done) }()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("upload did not reach the receiver")
			}
			items := currentMenuOperations(t, s).Items
			if len(items) != 1 || items[0].Kind != "upload" || items[0].Object != name || items[0].State != "running" {
				t.Errorf("active upload = %+v", items)
			} else if system {
				admin := items[0]
				redacted := s.ops().Snapshot("operator", langRU).Items[0]
				if len(admin.Actions) != 1 || admin.Actions[0].Href != "/system" || redacted.Title != "Обновление сервера OMB" || redacted.Object != "" || redacted.Author != "" || len(redacted.Actions) != 0 {
					t.Errorf("admin=%+v non-admin=%+v", admin, redacted)
				}
			}
			unblock()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("request did not return")
			}
			if rec.Code != code {
				t.Fatalf("upload responded with %d: %s", rec.Code, rec.Body.String())
			}
			items = currentMenuOperations(t, s).Items
			if len(items) != 1 || items[0].State != "done" || items[0].BytesDone != req.ContentLength {
				t.Errorf("completed upload = %+v", items)
			}
		})
	}
}

func TestQueuedDriverImportCleansDuplicateAndCanceledArchives(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	store := &driverPageStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "operator", Enabled: true}}}
	s := &Server{Store: store, DriverPackages: &fakeDriverAgent{}}
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	_, _, err := s.ops().runner.Enqueue(TaskRequest{
		Lane: "drivers", Kind: "driver_import",
		Run: func(ctx context.Context, _ *TaskProgress) (TaskResult, error) {
			select {
			case <-release:
				return TaskResult{}, nil
			case <-ctx.Done():
				return TaskResult{}, ctx.Err()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var taskID string
	for i := range 2 {
		req := testDriverUpload(t, "zip", CSRFToken("test-token"), "driver.zip", oneDriverZIP(t))
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-CSRF-Token", CSRFToken("test-token"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		var accepted struct{ Operation Operation }
		if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &accepted) != nil ||
			accepted.Operation.State != "queued" || !accepted.Operation.Cancelable {
			t.Fatalf("import %d not queued: %d %s", i, rec.Code, rec.Body.String())
		}
		if i == 0 {
			taskID = accepted.Operation.ID
		} else if accepted.Operation.ID != taskID {
			t.Fatal("duplicate upload got a new driver task")
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("want one staged archive, got %v, %v", entries, err)
	}
	cancel := operationsRequest(s, http.MethodPost, "/api/operations/"+taskID+"/cancel", "test-token", true)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", cancel.Code, cancel.Body.String())
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("canceled import left a staged archive: %v, %v", entries, err)
	}
	unblock()
	if !s.WaitOperationsIdle(3*time.Second) || len(store.packages) != 0 {
		t.Fatal("canceled import created a driver package")
	}
}

func TestDriversImportRejectsBadHeaderBeforeTrackingOrReading(t *testing.T) {
	store := &driverPageStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "operator", Enabled: true}}}
	s := &Server{Store: store, DriverPackages: &fakeDriverAgent{}}
	r := httptest.NewRequest(http.MethodPost, "/drivers/import", unreadUpload{t})
	r.Header.Set("Content-Type", "multipart/form-data; boundary=unused")
	r.Header.Set("X-CSRF-Token", "invalid")
	r.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, r)
	if res.Code != http.StatusForbidden || len(currentMenuOperations(t, s).Items) != 0 {
		t.Fatalf("invalid upload was admitted: %d", res.Code)
	}
}

func TestShutdownOperationsDiscardsQueuedInputWhileLaneIsBusy(t *testing.T) {
	s := &Server{}
	service, stop := context.WithCancel(t.Context())
	defer stop()
	runner := s.ops().runner
	runner.setServiceContext(service)
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	_, _, err := runner.Enqueue(TaskRequest{
		Lane: "drivers", Kind: "driver_import",
		Run: func(context.Context, *TaskProgress) (TaskResult, error) {
			close(started)
			<-release
			return TaskResult{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("driver lane did not start")
	}

	path := t.TempDir() + "/staged.zip"
	if err := os.WriteFile(path, []byte("temporary input"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err = runner.Enqueue(TaskRequest{
		Lane: "drivers", Kind: "driver_import", Cleanup: func() { _ = os.Remove(path) },
		Run: func(context.Context, *TaskProgress) (TaskResult, error) {
			return TaskResult{}, errors.New("queued input ran during shutdown")
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	stop()
	if s.ShutdownOperations(20 * time.Millisecond) {
		t.Fatal("shutdown reported idle while the active operation was blocked")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shutdown left queued input on disk: %v", err)
	}
	unblock()
	if !runner.WaitIdle(time.Second) {
		t.Fatal("runner did not stop after releasing the active operation")
	}
}
