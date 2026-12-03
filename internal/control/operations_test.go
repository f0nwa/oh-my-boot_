package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"omb/internal/images"
	"omb/internal/update"
)

func operationsRequest(s *Server, method, path, token string, csrf bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	req.Header.Set("Accept", "application/json")
	if csrf {
		req.Header.Set("X-CSRF-Token", CSRFToken(token))
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func operationsTestLogin(t *testing.T, store Store, username, role string) string {
	t.Helper()
	const password = "OperationsTest123!"
	if err := store.CreateUser(context.Background(), username, password, role); err != nil {
		t.Fatal(err)
	}
	_, token, err := store.Login(context.Background(), username, password)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func operationsMigrationFixture(t *testing.T, state string) (*Server, *migrationMockImages, string) {
	t.Helper()
	store := installationTestStore(t)
	token := operationsTestLogin(t, store, "operationsadmin", "admin")
	mock := &migrationMockImages{
		fakeImagesAPI: fakeImagesAPI{catalog: images.Catalog{
			Storages: []images.Storage{{ID: 1, Root: "/source"}, {ID: 2, Root: "/target"}},
		}},
		migrations: map[string]*images.MigrationJob{
			"move": {ID: "move", State: state, Path: "windows.iso", SourceStorageID: 1, TargetStorageID: 2},
		},
	}
	return &Server{Store: store, Images: mock}, mock, token
}

func TestOperationCenterStatusGETsDoNotFinalizeMigrations(t *testing.T) {
	s, mock, token := operationsMigrationFixture(t, "ready_to_rebind")
	for _, path := range []string{"/api/images/migrations", "/api/operations"} {
		rec := operationsRequest(s, http.MethodGet, path, token, false)
		if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if len(mock.committed) != 0 || mock.migrations["move"].State != "ready_to_rebind" {
		t.Fatalf("status GET changed the migration: %+v, commits %v", mock.migrations["move"], mock.committed)
	}
}

func TestOperationCenterCancelUsesPermissionsAndCSRF(t *testing.T) {
	s, mock, admin := operationsMigrationFixture(t, "copying")
	operator := operationsTestLogin(t, s.Store.(Store), "operationsoperator", "operator")
	s.ops().SyncExternalNow(t.Context())
	const migrationPath = "/api/operations/mig:move/cancel"
	for _, tc := range []struct {
		token string
		csrf  bool
	}{
		{admin, false},
		{operator, true},
	} {
		rec := operationsRequest(s, http.MethodPost, migrationPath, tc.token, tc.csrf)
		if rec.Code != http.StatusForbidden || mock.migrations["move"].State != "copying" {
			t.Fatalf("denied cancellation: %d %s, migration %+v", rec.Code, rec.Body.String(), mock.migrations["move"])
		}
	}
	rec := operationsRequest(s, http.MethodPost, migrationPath, admin, true)
	if rec.Code != http.StatusOK || mock.migrations["move"].State != "canceled" {
		t.Fatalf("admin cancellation: %d %s, migration %+v", rec.Code, rec.Body.String(), mock.migrations["move"])
	}
	var afterCancel struct {
		Items []struct {
			ID         string `json:"id"`
			Cancelable bool   `json:"cancelable"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &afterCancel); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range afterCancel.Items {
		if item.ID == "mig:move" {
			found = true
			if item.Cancelable {
				t.Fatal("canceling migration remained cancelable in the response")
			}
		}
	}
	if !found {
		t.Fatal("migration missing from the cancellation response")
	}
	rec = operationsRequest(s, http.MethodPost, "/api/operations/mig:missing/cancel", admin, true)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown migration: %d %s", rec.Code, rec.Body.String())
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := s.urlDownloadsManager().reserve(URLDownloadJob{ID: "download", State: "running"}, cancel); err != nil {
		t.Fatal(err)
	}
	rec = operationsRequest(s, http.MethodPost, "/api/operations/url:download/cancel", operator, true)
	if rec.Code != http.StatusOK || ctx.Err() == nil {
		t.Fatalf("operator URL cancellation: %d %s, context %v", rec.Code, rec.Body.String(), ctx.Err())
	}
}

func TestOperationCenterCompletesMigrationWithoutHTTP(t *testing.T) {
	s, mock, _ := operationsMigrationFixture(t, "ready_to_rebind")
	s.ops().SyncExternalNow(t.Context())
	s.ops().SyncExternalNow(t.Context())
	if len(mock.committed) != 1 || mock.migrations["move"].State != "completed" {
		t.Fatalf("background migration: %+v, commits %v", mock.migrations["move"], mock.committed)
	}
	snap := s.ops().Snapshot("admin", langEN)
	for _, item := range snap.Items {
		if item.ID == "mig:move" && item.State == "done" {
			return
		}
	}
	t.Fatalf("migration missing from history: %+v", snap.Items)
}

func TestOperationCenterRedactsUpdateDetails(t *testing.T) {
	s := &Server{updateClient: &http.Client{Transport: updateRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"state":"installing","id":"update-id","phase":"restricted-phase","release":{"target":"restricted-version"}}`)),
		}, nil
	})}}
	s.ops().SyncExternalNow(t.Context())
	for _, role := range []string{"admin", "operator", "observer"} {
		snap := s.ops().Snapshot(role, langEN)
		if len(snap.Items) != 1 || snap.Items[0].Kind != "system_update" || snap.Items[0].State != "running" {
			t.Fatalf("%s snapshot = %+v", role, snap.Items)
		}
		data, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		for _, detail := range []string{"restricted-version", "restricted-phase", "/system"} {
			if strings.Contains(string(data), detail) != (role == "admin") {
				t.Errorf("%s snapshot exposes unexpected details: %s", role, data)
			}
		}
	}
}

func TestOperationCenterShowsRecordedUpdateFinishTime(t *testing.T) {
	SetServerTimezone("Europe/Moscow")
	t.Cleanup(func() { SetServerTimezone("") })
	finished := time.Date(2026, 12, 1, 21, 54, 0, 0, time.UTC)
	now := finished.Add(2 * time.Minute)

	for _, tc := range []struct {
		name, status, want string
	}{
		{"recorded", `{"state":"installed","id":"update-id","finished_at":"2026-12-01T21:54:00Z"}`, "2026-12-02 00:54"},
		{"legacy", `{"state":"installed","id":"update-id"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var status update.Status
			if err := json.Unmarshal([]byte(tc.status), &status); err != nil {
				t.Fatal(err)
			}
			var external operationExternalState
			external.setUpdate(status, now)
			items := external.operations(now)
			if len(items) != 1 || items[0].State != "done" {
				t.Fatalf("update history = %+v", items)
			}
			op := items[0].forViewer("admin", langRU, now)
			if op.FinishedAtDisplay != tc.want {
				t.Errorf("displayed finish = %q, want %q", op.FinishedAtDisplay, tc.want)
			}
			if tc.want != "" && (op.FinishedAt == nil || !op.FinishedAt.Equal(finished)) {
				t.Errorf("finish = %v, want %v", op.FinishedAt, finished)
			}
			if op.StartedAt != nil {
				t.Errorf("first seen as done, started_at = %v", op.StartedAt)
			}
			external.setUpdate(status, now.Add(operationHistoryTTL))
			if items := external.operations(now.Add(operationHistoryTTL)); len(items) != 0 {
				t.Errorf("expired history = %+v", items)
			}
		})
	}
}

func TestTaskRunnerFIFODedupAndCancel(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	runner := newTaskRunner(func() time.Time { return time.Unix(0, clock.Load()) }, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		if !runner.WaitIdle(time.Second) {
			t.Error("runner did not become idle")
		}
	})
	first := TaskRequest{Lane: "menu", DedupKey: "first", Cancelable: true, Permission: "menu",
		Run: func(context.Context, *TaskProgress) (TaskResult, error) {
			close(started)
			<-release
			return TaskResult{}, nil
		}}
	firstID, duplicate, err := runner.Enqueue(first)
	if err != nil || duplicate {
		t.Fatalf("enqueue: id=%s duplicate=%t err=%v", firstID, duplicate, err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker not started")
	}
	id, duplicate, err := runner.Enqueue(first)
	if err != nil || !duplicate || id != firstID {
		t.Fatalf("dedup: id=%s duplicate=%t err=%v", id, duplicate, err)
	}
	if found, canceled := runner.Cancel(firstID); !found || canceled {
		t.Fatalf("running task cancel: found=%t canceled=%t", found, canceled)
	}

	order := make(chan string, 2)
	for _, key := range []string{"second", "third", "cancel"} {
		id, _, err := runner.Enqueue(TaskRequest{Lane: "menu", DedupKey: key, Cancelable: true, Permission: "menu",
			Run: func(context.Context, *TaskProgress) (TaskResult, error) {
				if key == "cancel" {
					t.Error("canceled task ran")
					return TaskResult{}, nil
				}
				order <- key
				return TaskResult{}, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		if key == "cancel" {
			if found, canceled := runner.Cancel(id); !found || !canceled {
				t.Fatalf("queued cancel: found=%t canceled=%t", found, canceled)
			}
		}
	}

	other := make(chan struct{})
	_, _, err = runner.Enqueue(TaskRequest{Lane: "network", Run: func(context.Context, *TaskProgress) (TaskResult, error) {
		close(other)
		return TaskResult{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-other:
	case <-time.After(time.Second):
		t.Fatal("independent lane blocked")
	}
	close(release)
	if !runner.WaitIdle(time.Second) || len(order) != 2 || <-order != "second" || <-order != "third" {
		t.Fatal("menu queue did not run in FIFO order")
	}
	if n := len(runner.operations()); n != 5 {
		t.Fatalf("recent count = %d, want 5", n)
	}
	clock.Add(int64(31 * time.Minute))
	if n := len(runner.operations()); n != 0 {
		t.Fatalf("recent count after TTL = %d", n)
	}
}

func TestTaskRunnerSurvivesCanceledHTTPContextAndRecordsSystemEvent(t *testing.T) {
	store := &sysEventTestStore{}
	s := &Server{Store: store}
	start := make(chan struct{})
	accepted := make(chan error, 1)
	httpCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, err := s.ops().runner.Enqueue(TaskRequest{Lane: "menu", Title: "Публикация меню",
			Run: func(ctx context.Context, _ *TaskProgress) (TaskResult, error) {
				<-start
				accepted <- ctx.Err()
				return TaskResult{}, errors.New("background failure")
			}})
		if err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequestWithContext(httpCtx, http.MethodPost, "/", nil))
	cancel()
	close(start)
	if rec.Code != http.StatusAccepted || !s.WaitOperationsIdle(time.Second) {
		t.Fatal("background task did not finish")
	}
	if err := <-accepted; err != nil {
		t.Fatalf("task inherited canceled request context: %v", err)
	}
	events, err := store.SystemEventsPaged(t.Context(), SystemEventFilter{}, 10)
	if err != nil || len(events) != 1 || events[0].Category != "task" || events[0].Severity != "error" {
		t.Fatalf("events = %+v, err = %v", events, err)
	}
}

func TestActiveUploadTrackerTracksBytesAndClientAbort(t *testing.T) {
	now := time.Now()
	tracker := newActiveUploadTracker(func() time.Time { return now })
	body, finish := tracker.WrapReader("images", "Загрузка ISO-образа", "windows.iso", "operator",
		io.NopCloser(strings.NewReader("1234567890")), 10, false)
	buf := make([]byte, 4)
	if _, err := io.ReadFull(body, buf[:2]); err != nil {
		t.Fatal(err)
	}
	if items := tracker.operations(); len(items) != 1 || items[0].BytesDone != 0 {
		t.Fatalf("upload progress published before the sampling interval: %+v", items)
	}
	now = now.Add(350 * time.Millisecond)
	if _, err := io.ReadFull(body, buf[2:]); err != nil {
		t.Fatal(err)
	}
	if items := tracker.operations(); len(items) != 1 || items[0].State != "running" || items[0].BytesDone != 4 {
		t.Fatalf("running upload: %+v", items)
	}
	if _, err := io.ReadFull(body, buf[:2]); err != nil {
		t.Fatal(err)
	}
	finish(context.Canceled)
	if items := tracker.operations(); len(items) != 1 || items[0].State != "error" || items[0].BytesDone != 6 ||
		items[0].Error != "Передача прервана клиентом" {
		t.Fatalf("interrupted upload: %+v", items)
	}
}

func TestOperationCenterTaskCancellationStates(t *testing.T) {
	s := &Server{Store: newDraftStore(t, "operator", nil)}
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	req := TaskRequest{Lane: "menu", Cancelable: true, Permission: "menu", Run: func(context.Context, *TaskProgress) (TaskResult, error) {
		close(started)
		<-release
		return TaskResult{}, nil
	}}
	id, _, err := s.ops().runner.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("worker not started")
	}
	rec := operationsRequest(s, http.MethodPost, "/api/operations/"+id+"/cancel", "test-token", true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("running cancellation: %d %s", rec.Code, rec.Body.String())
	}

	queued, _, err := s.ops().runner.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	rec = operationsRequest(s, http.MethodPost, "/api/operations/"+queued+"/cancel", "test-token", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("queued cancellation: %d %s", rec.Code, rec.Body.String())
	}
}

func TestOperationCenterKnownUploadIsNotCancelable(t *testing.T) {
	s := &Server{Store: newDraftStore(t, "admin", nil)}
	_, finish := s.ops().uploads.WrapReader("images", "Загрузка ISO-образа", "test.iso", "",
		io.NopCloser(strings.NewReader("")), 0, false)
	defer finish(nil)
	id := s.ops().uploads.operations()[0].ID
	rec := operationsRequest(s, http.MethodPost, "/api/operations/"+id+"/cancel", "test-token", true)
	if rec.Code != http.StatusConflict {
		t.Fatalf("noncancelable upload: %d %s", rec.Code, rec.Body.String())
	}
}

type operationBlockingImages struct {
	*migrationMockImages
	started chan struct{}
	finish  chan struct{}
}

func (m operationBlockingImages) CommitDeleteSource(ctx context.Context, _ string) error {
	close(m.started)
	select {
	case <-m.finish:
		return errors.New("source temporarily unavailable")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestOperationCenterPollsWhileMigrationFinalizes(t *testing.T) {
	s, mock, _ := operationsMigrationFixture(t, "ready_to_rebind")
	blocked := operationBlockingImages{migrationMockImages: mock, started: make(chan struct{}), finish: make(chan struct{})}
	s.Images = blocked
	updateReads := make(chan struct{}, 4)
	s.updateClient = &http.Client{Transport: updateRoundTrip(func(*http.Request) (*http.Response, error) {
		updateReads <- struct{}{}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"state":"idle"}`))}, nil
	})}
	ctx, cancel := context.WithCancel(t.Context())
	defer close(blocked.finish)
	defer cancel()
	s.StartOperations(ctx)
	select {
	case <-blocked.started:
	case <-time.After(5 * time.Second):
		t.Fatal("background worker did not start")
	}
	<-updateReads
	s.ops().NotifyExternal()
	select {
	case <-updateReads:
	case <-time.After(2 * time.Second):
		t.Fatal("update polling blocked on migration")
	}
}

func TestOperationsKeepMigrationStartedDuringCatalogPoll(t *testing.T) {
	var cached operationExternalState
	now := time.Now()
	job := &images.MigrationJob{
		ID: "new", State: "copying", StartedAt: now, UpdatedAt: now,
	}
	cached.recordMigrationStart(job, now)
	cached.setMigrations(nil, now.Add(-time.Second))
	if got := cached.operations(now); len(got) != 1 || got[0].ID != "mig:new" {
		t.Fatalf("stale catalog dropped a newly started migration: %+v", got)
	}
	cached.setMigrations([]*images.MigrationJob{job}, now.Add(time.Second))
	if got := cached.operations(now); len(got) != 1 || got[0].ID != "mig:new" {
		t.Fatalf("catalog did not replace the seeded migration: %+v", got)
	}
	cached.setMigrations(nil, now.Add(time.Second))
	if got := cached.operations(now); len(got) != 0 {
		t.Fatalf("catalog no longer reports migration: %+v", got)
	}
}
