package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/images"
)

type pacedBatchImages struct {
	fakeImagesAPI
	started chan string
	release <-chan struct{}
}

func (a *pacedBatchImages) DeleteImage(ctx context.Context, storageID int64, path string) error {
	a.started <- path
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.release:
	}
	return a.fakeImagesAPI.DeleteImage(ctx, storageID, path)
}

func TestBatchDeleteRunsInBackgroundReportsItemsProgressAndDoesNotHoldAllLocks(t *testing.T) {
	base := &deletionStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true}}}
	s := deletionTestServer(base, &deletionCleaner{})
	store := &referencedDeletionStore{deletionStore: base}
	s.Store = store
	release := make(chan struct{}, 2)
	defer close(release)
	api := &pacedBatchImages{started: make(chan string, 3), release: release}
	api.catalog = images.Catalog{
		Storages: []images.Storage{localStorage(true)},
		Images: []images.Image{
			{StorageID: 3, Path: "a.iso", Present: true},
			{StorageID: 3, Path: "b.iso", Present: true},
			{StorageID: 3, Path: "used.iso", Present: true},
		},
	}
	s.Images = api
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reply := make(chan *httptest.ResponseRecorder, 1)
	values := url.Values{"item": {"3:a.iso", "3:b.iso", "3:used.iso"}, "return_to": {"/images?show=free&message=stale"}}
	go func() { reply <- postMenuOperation(s, ctx, "/images/delete-batch", values, true) }()
	select {
	case rec := <-reply:
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "batch_delete") {
			t.Fatalf("batch acceptance: %d %s", rec.Code, rec.Body)
		}
		target, err := url.Parse(rec.Header().Get("Location"))
		if err != nil || target.Path != "/images" || target.Query().Get("show") != "free" ||
			target.Query().Get("operation") == "" || strings.Contains(target.String(), "stale") {
			t.Fatalf("bad return location: %s", rec.Header().Get("Location"))
		}
	case <-time.After(time.Second):
		t.Fatal("POST waited for an image to be deleted")
	}
	cancel()

	waitForDelete := func(want string) {
		t.Helper()
		select {
		case path := <-api.started:
			if path != want {
				t.Fatalf("deletion has path %q, want %q", path, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("deletion did not reach %q", want)
		}
	}
	waitForDelete("a.iso")
	for _, lock := range []interface {
		TryLock() bool
		Unlock()
	}{&s.smbMu, &s.nfsMu} {
		if !lock.TryLock() {
			t.Fatal("local image deletion held an unrelated lock")
		}
		lock.Unlock()
	}
	release <- struct{}{}
	waitForDelete("b.iso")
	items := currentMenuOperations(t, s).Items
	if len(items) != 1 || items[0].State != "running" || items[0].ItemsDone != 1 || items[0].ItemsTotal != 3 {
		t.Fatalf("batch progress: %+v", items)
	}
	// The next item must load dependencies again after releasing its
	// predecessor. The release channel publishes this change to the worker.
	store.source = InstallationMenuSources{
		BootProfiles:  []BootProfile{{ID: 90, Kind: BootProfileUbuntuISO, UbuntuStorageID: 3, UbuntuPath: "used.iso"}},
		Installations: []Installation{{ID: 91, BootProfileID: 90}},
	}
	release <- struct{}{}
	if !s.WaitOperationsIdle(3 * time.Second) {
		t.Fatal("batch worker did not finish")
	}
	items = currentMenuOperations(t, s).Items
	if len(items) != 1 || items[0].State != "done" || items[0].ItemsDone != 3 ||
		items[0].Meta["deleted"] != "2" || items[0].Meta["skipped"] != "1" || len(api.deleted) != 2 {
		t.Fatalf("batch result: %+v, deleted: %+v", items, api.deleted)
	}
}

func TestBatchDeleteRespectsValidationBeforeEnqueue(t *testing.T) {
	s, _, _ := newFakeWIMStore(t, "admin")
	for _, tc := range []struct{ path, badItem string }{
		{"/images/delete-batch", "bad"},
		{"/images/boot/delete-batch", "file:bad:boot.wim"},
		{"/images/install/delete-batch", "id:-1"},
		{"/answers/delete-batch", "windows:0"},
		{"/installations/delete-batch", "-1"},
		{"/drivers/packages/delete-batch", "not-a-hash"},
		{"/drivers/configs/delete-batch", "bad"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, items := range [][]string{nil, {tc.badItem}} {
				rec := postMenuOperation(s, t.Context(), tc.path, url.Values{"item": items}, true)
				if rec.Code != http.StatusBadRequest {
					t.Errorf("invalid selection %+v: status %d", items, rec.Code)
				}
				if got := currentMenuOperations(t, s).Items; len(got) != 0 {
					t.Fatalf("validation queued work: %+v", got)
				}
			}
		})
	}
}

func awaitBatchDelete(t *testing.T, s *Server, rec *httptest.ResponseRecorder) Operation {
	t.Helper()
	target, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || target.Query().Get("operation") == "" {
		t.Fatalf("batch redirect: %q (%v)", rec.Header().Get("Location"), err)
	}
	if !s.WaitOperationsIdle(5 * time.Second) {
		t.Fatal("delete batch did not finish")
	}
	for _, item := range s.ops().Snapshot("admin", langRU).Items {
		if item.ID == target.Query().Get("operation") && item.Kind == "batch_delete" {
			return item
		}
	}
	t.Fatal("batch result not found")
	return Operation{}
}

func holdBatchLane(t *testing.T, s *Server) func() {
	t.Helper()
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	if _, _, err := s.ops().runner.Enqueue(TaskRequest{
		Lane: "batch", Kind: "test",
		Run: func(ctx context.Context, _ *TaskProgress) (TaskResult, error) {
			select {
			case <-release:
				return TaskResult{}, nil
			case <-ctx.Done():
				return TaskResult{}, ctx.Err()
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	return unblock
}

func TestBatchDeleteSkipsReplacementAndReplaysReceipt(t *testing.T) {
	const submissionID = "00112233445566778899aabbccddeeff"
	store := &deletionStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}}}
	s := deletionTestServer(store, &deletionCleaner{})
	api := &fakeImagesAPI{catalog: images.Catalog{
		Storages: []images.Storage{localStorage(true)},
		Images:   []images.Image{{StorageID: 3, Path: "one.iso", Present: true, Size: 9}},
	}}
	s.Images = api
	unblock := holdBatchLane(t, s)
	post := func() *httptest.ResponseRecorder {
		r := accountRequest(http.MethodPost, "/images/delete-batch", url.Values{"item": {"3:one.iso"}})
		r.Header.Set("Accept", "application/json")
		r.Header.Set("X-OMB-Submission-ID", submissionID)
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, r)
		if res.Code != http.StatusAccepted {
			t.Fatalf("post: %d %s", res.Code, res.Body.String())
		}
		return res
	}
	reply := post()
	api.catalog.Images[0].Size = 20
	unblock()
	op := awaitBatchDelete(t, s, reply)
	if op.State != "error" || op.Meta["submission_id"] != submissionID || op.Meta["skipped"] != "1" || len(api.deleted) != 0 {
		t.Fatalf("replacement was not protected: %+v, deleted %+v", op, api.deleted)
	}
	if !strings.Contains(strings.Join(store.audits, "\n"), `batch.delete|skipped|route=/images/delete-batch item="3:one.iso"`) {
		t.Fatalf("missing per-item skip audit: %v", store.audits)
	}
	if replay := awaitBatchDelete(t, s, post()); replay.ID != op.ID || len(api.deleted) != 0 {
		t.Fatalf("replay performed another deletion: %+v", replay)
	}
}

func TestBatchDeleteSkipsRepreparedWIMAtSameID(t *testing.T) {
	s, store, _ := newFakeWIMStore(t, "admin")
	s.DeletionMenu = bulkInitialMenuStub{baseURL: s.BootBaseURL}
	store.bootImages = []WindowsBootImage{
		{ID: 2, SourceKind: WIMSourceKindFile, StorageID: 7, Path: "wim/boot.wim", State: "ready", SHA256: "first"},
	}
	unblock := holdBatchLane(t, s)
	rec := postMenuOperation(s, t.Context(), "/images/boot/delete-batch", url.Values{"item": {"id:2"}}, true)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("post: %d %s", rec.Code, rec.Body.String())
	}
	store.bootImages[0].SHA256 = "second"
	unblock()
	op := awaitBatchDelete(t, s, rec)
	if op.State != "error" || !strings.Contains(op.Error, "Образ изменился") || len(store.bootImages) != 1 {
		t.Fatalf("reprepared WIM was not protected: %+v", op)
	}
}

func TestQueuedBatchDeleteCanBeCanceled(t *testing.T) {
	store := &deletionStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}}}
	s := deletionTestServer(store, &deletionCleaner{})
	api := &fakeImagesAPI{catalog: images.Catalog{
		Storages: []images.Storage{localStorage(true)},
		Images:   []images.Image{{StorageID: 3, Path: "one.iso", Present: true}},
	}}
	s.Images = api
	unblock := holdBatchLane(t, s)
	rec := postMenuOperation(s, t.Context(), "/images/delete-batch", url.Values{"item": {"3:one.iso"}}, true)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("post: %d %s", rec.Code, rec.Body.String())
	}
	target, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/operations/" + target.Query().Get("operation") + "/cancel"
	store.user.Role = "operator"
	if res := operationsRequest(s, http.MethodPost, path, "test-token", true); res.Code != http.StatusForbidden {
		t.Fatalf("operator cancel: %d", res.Code)
	}
	store.user.Role = "admin"
	if res := operationsRequest(s, http.MethodPost, path, "test-token", true); res.Code != http.StatusOK {
		t.Fatalf("admin cancel: %d %s", res.Code, res.Body.String())
	}
	unblock()
	op := awaitBatchDelete(t, s, rec)
	if op.State != "canceled" || op.ItemsTotal != 1 || len(api.deleted) != 0 {
		t.Fatalf("cancellation: %+v, deleted %+v", op, api.deleted)
	}
}

func TestDriverDeleteBatchProtectsPackagesAndReleasesSharedWIM(t *testing.T) {
	t.Run("package dependencies", func(t *testing.T) {
		used, free := strings.Repeat("a", 64), strings.Repeat("b", 64)
		store := &packageDeleteStore{driverConfigStore: configFixture()}
		store.user.Role = "admin"
		store.packages = []DriverPackage{{SHA256: used}, {SHA256: free}}
		store.configs = []DriverConfig{{ID: 1, PackageINFs: []agent.SelectedINF{{PackageSHA256: used}}}}
		s := &Server{Store: store, Cleanup: bulkCleanupStub{}}
		rec := postMenuOperation(s, t.Context(), "/drivers/packages/delete-batch", url.Values{"item": {used, free}}, true)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("post: %d %s", rec.Code, rec.Body.String())
		}
		op := awaitBatchDelete(t, s, rec)
		if op.Meta["deleted"] != "1" || op.Meta["skipped"] != "1" || len(store.packages) != 1 || store.packages[0].SHA256 != used {
			t.Fatalf("package result: %+v, packages %+v", op, store.packages)
		}
	})

	t.Run("shared configurations", func(t *testing.T) {
		key := strings.Repeat("a", 64)
		store := &deletionStore{
			authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
			configs: []DriverConfig{
				{ID: 2, Build: agent.DriverBuildResult{WIMKey: key}},
				{ID: 3, Build: agent.DriverBuildResult{WIMKey: key}},
			},
		}
		cleanup := &deletionCleaner{}
		s := deletionTestServer(store, cleanup)
		rec := postMenuOperation(s, t.Context(), "/drivers/configs/delete-batch", url.Values{"item": {"2", "3"}}, true)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("post: %d %s", rec.Code, rec.Body.String())
		}
		op := awaitBatchDelete(t, s, rec)
		if op.Meta["deleted"] != "2" || len(store.configs) != 0 || !cleanup.removeWIM {
			t.Fatalf("configuration result: %+v, configs %+v, last WIM removed %v", op, store.configs, cleanup.removeWIM)
		}
	})
}

type batchAnswerDraftStore struct {
	*deletionStore
	draft MenuDraft
}

func (s *batchAnswerDraftStore) MenuDraft(context.Context) (MenuDraft, bool, error) {
	return s.draft, true, nil
}

func TestBatchDeleteProtectsAnswerReferencedOnlyInDraft(t *testing.T) {
	base := &deletionStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		answers:       []WindowsAnswerVariant{{ID: 4, Title: "Windows XML"}},
		installations: []Installation{{ID: 17}},
	}
	store := &batchAnswerDraftStore{
		deletionStore: base,
		draft: MenuDraft{Items: []MenuDraftItem{
			{InstallationID: 17, Components: &InstallationComponents{AnswerID: 4}},
		}},
	}
	cleaner := &deletionCleaner{}
	s := deletionTestServer(base, cleaner)
	s.Store = store
	rec := postMenuOperation(s, t.Context(), "/answers/delete-batch", url.Values{"item": {"windows:4"}}, true)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("post: %d %s", rec.Code, rec.Body.String())
	}
	op := awaitBatchDelete(t, s, rec)
	if op.State != "error" || !strings.Contains(op.Error, "черновике меню") || len(cleaner.calls) != 0 || len(base.answers) != 1 {
		t.Fatalf("draft answer was not protected: %+v, cleanup %v, answers %+v", op, cleaner.calls, base.answers)
	}
}
