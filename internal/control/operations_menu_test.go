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

	"github.com/jackc/pgx/v5"

	"omb/internal/agent"
)

type delayedMenuTransport struct {
	http.RoundTripper
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (d *delayedMenuTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/publish" {
		d.once.Do(func() { close(d.started) })
		select {
		case <-d.release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	return d.RoundTripper.RoundTrip(r)
}

func delayMenuPublication(s *Server) (<-chan struct{}, func()) {
	delay := &delayedMenuTransport{
		RoundTripper: s.Boot.http.Transport,
		started:      make(chan struct{}), release: make(chan struct{}),
	}
	s.Boot.http.Transport = delay
	return delay.started, sync.OnceFunc(func() { close(delay.release) })
}

func postMenuOperation(s *Server, ctx context.Context, path string, form url.Values, jsonResponse bool) *httptest.ResponseRecorder {
	req := accountRequest(http.MethodPost, path, form).WithContext(ctx)
	if jsonResponse {
		req.Header.Set("Accept", "application/json")
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func awaitMenuHTTP(t *testing.T, result <-chan *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	select {
	case rec := <-result:
		return rec
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("menu request waited for the background publication")
		return nil
	}
}

func currentMenuOperations(t *testing.T, s *Server) OperationsSnapshot {
	t.Helper()
	rec := operationsRequest(s, http.MethodGet, "/api/operations", "test-token", false)
	var status OperationsSnapshot
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &status) != nil {
		t.Fatalf("operations: %d %s", rec.Code, rec.Body.String())
	}
	return status
}

type blockedMenuDriverBuild struct {
	started chan struct{}
	release chan struct{}
}

func (b blockedMenuDriverBuild) PrepareDriverConfig(ctx context.Context, _ agent.DriverBuildRequest) (agent.DriverBuildResult, error) {
	close(b.started)
	select {
	case <-b.release:
		hash := strings.Repeat("a", 64)
		return agent.DriverBuildResult{WIMKey: hash, WIMSHA256: hash, ScriptSHA256: hash}, nil
	case <-ctx.Done():
		return agent.DriverBuildResult{}, ctx.Err()
	}
}

func (b blockedMenuDriverBuild) CheckDriverConfig(context.Context, agent.DriverBuildCheck) error {
	return nil
}

func TestMenuPublishExplainsWinPEPreparationAndAllowsRetry(t *testing.T) {
	s, store := newInstallServer(t)
	const title = "Windows 11 RU test"
	store.installations = []Installation{{ID: 100, BootProfileID: 50, Title: title}}
	store.draft = &MenuDraft{Title: productMenuTitle, Label: "Diagnostics", Message: "Ready", Items: []MenuDraftItem{{InstallationID: 100, Title: title}}}
	if rec := menuPost(t, s, "/menu/publish", url.Values{}); rec.Code != http.StatusSeeOther {
		t.Fatalf("initial publication: %d %s", rec.Code, rec.Body.String())
	}
	build := blockedMenuDriverBuild{started: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(build.release) })
	defer release()
	s.DriverConfigs = build
	s.DriverPackages = &recordingPackageCheck{}
	if rec := menuPost(t, s, "/installations/100", url.Values{
		"boot_profile_id": {"50"}, "title": {title}, "package": {strings.Repeat("a", 64)},
	}); rec.Code != http.StatusSeeOther {
		t.Fatalf("save existing boot entry: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-build.started:
	case <-time.After(4 * time.Second):
		t.Fatal("WinPE preparation did not start")
	}
	for _, check := range []struct{ lang, message string }{
		{langRU, "WinPE для «Windows 11 RU test» ещё готовится. Дождитесь окончания сборки и повторите публикацию."},
		{langEN, "WinPE for “Windows 11 RU test” is still being prepared. Wait for the build to finish, then publish again."},
	} {
		store.user.Language = check.lang
		rec := postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true)
		var result struct{ Detail string }
		if rec.Code != http.StatusBadRequest || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Detail != check.message {
			t.Errorf("publish during WinPE preparation (%s): %d %s", check.lang, rec.Code, rec.Body.String())
		}
	}
	if len(store.versions) != 1 {
		t.Fatalf("published during preparation: %d versions", len(store.versions))
	}
	release()
	waitQueues(t, s)
	if rec := postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true); rec.Code != http.StatusAccepted {
		t.Fatalf("retry after preparation: %d %s", rec.Code, rec.Body.String())
	}
	if !s.WaitOperationsIdle(5 * time.Second) {
		t.Fatal("retried menu publication did not finish")
	}
	if len(store.versions) != 2 {
		t.Fatalf("retry did not publish: %+v", currentMenuOperations(t, s).Items)
	}
}

func TestMenuPublishRunsInBackgroundAndBlocksDraftEdits(t *testing.T) {
	store := newDraftStore(t, "admin", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	store.user.Username = "operator"
	s, scripts := draftServer(t, store)
	started, release := delayMenuPublication(s)
	defer release()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- postMenuOperation(s, ctx, "/menu/publish", url.Values{}, true) }()
	rec := awaitMenuHTTP(t, response)
	var accepted struct {
		Operation Operation `json:"operation"`
	}
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &accepted) != nil ||
		accepted.Operation.Kind != "menu_publish" || accepted.Operation.ID == "" {
		t.Fatalf("publish submission: %d %s", rec.Code, rec.Body.String())
	}
	cancel()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("background publish never called Boot")
	}
	for _, check := range []struct {
		path string
		form url.Values
	}{
		{"/menu/publish", url.Values{}},
		{"/menu/rollback", url.Values{"id": {"32"}}},
		{"/menu/items/install_1017/move", url.Values{"dir": {"up"}}},
		{"/menu/discard", url.Values{"confirm": {"yes"}}},
		{"/installations/install_1017/add", url.Values{}},
		{"/installations/menu-batch", url.Values{"action": {"remove"}, "item": {"1017"}}},
		{"/installations/1017", url.Values{}},
		{"/installations", url.Values{"add_to_menu": {"1"}}},
		{"/installations/1017/remove-delete", url.Values{"confirm": {"yes"}}},
		{"/installations/delete-batch", url.Values{"item": {"1017"}}},
	} {
		response := make(chan *httptest.ResponseRecorder, 1)
		go func() { response <- postMenuOperation(s, t.Context(), check.path, check.form, true) }()
		if rec := awaitMenuHTTP(t, response); rec.Code != http.StatusConflict {
			t.Fatalf("%s = %d, want conflict", check.path, rec.Code)
		}
	}
	status := currentMenuOperations(t, s)
	if !status.MenuPublishing || status.MenuPublishAuthor != "operator" ||
		len(status.Items) != 1 || status.Items[0].State != "running" {
		t.Fatalf("running menu publication: %+v", status)
	}
	release()
	if !s.WaitOperationsIdle(3 * time.Second) {
		t.Fatal("background menu operation did not finish")
	}
	status = currentMenuOperations(t, s)
	if status.MenuPublishing || len(status.Items) != 1 || status.Items[0].State != "done" || len(*scripts) != 1 {
		t.Fatalf("finished menu publication: %+v; scripts=%d", status, len(*scripts))
	}
	if rec := postMenuOperation(s, t.Context(), "/menu/discard", url.Values{"confirm": {"yes"}}, false); rec.Code != http.StatusSeeOther {
		t.Fatalf("discard after publish: %d %s", rec.Code, rec.Body.String())
	}
}

type blockingWindowsISOCheck struct {
	WindowsISOAPI
	started chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	calls   int
}

func (b *blockingWindowsISOCheck) CheckWindowsISO(ctx context.Context, _ agent.WindowsISORequest) (agent.WindowsISOResult, error) {
	b.mu.Lock()
	b.calls++
	b.mu.Unlock()
	b.once.Do(func() { close(b.started) })
	select {
	case <-b.release:
		return agent.WindowsISOResult{}, nil
	case <-ctx.Done():
		return agent.WindowsISOResult{}, ctx.Err()
	}
}

func TestMenuPublishEnqueuesBeforeVerificationAndRunsVerifyOnce(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	s, scripts := draftServer(t, store)
	check := &blockingWindowsISOCheck{started: make(chan struct{}), release: make(chan struct{})}
	s.WindowsISO = check
	release := sync.OnceFunc(func() { close(check.release) })
	defer release()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- postMenuOperation(s, ctx, "/menu/publish", url.Values{}, true) }()
	rec := awaitMenuHTTP(t, response)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("publish during slow verification: %d %s", rec.Code, rec.Body.String())
	}
	cancel()

	select {
	case <-check.started:
	case <-time.After(3 * time.Second):
		t.Fatal("background publish never started verification")
	}
	status := currentMenuOperations(t, s)
	if !status.MenuPublishing || len(status.Items) != 1 || status.Items[0].State != "running" || status.Items[0].Stage != "validate" {
		t.Fatalf("operations during verification: %+v", status)
	}
	release()
	if !s.WaitOperationsIdle(3 * time.Second) {
		t.Fatal("background publish did not finish")
	}
	check.mu.Lock()
	calls := check.calls
	check.mu.Unlock()
	if calls != 1 {
		t.Fatalf("CheckWindowsISO calls = %d, want 1", calls)
	}
	status = currentMenuOperations(t, s)
	if status.MenuPublishing || len(status.Items) != 1 || status.Items[0].State != "done" || len(*scripts) != 1 {
		t.Fatalf("finished publish: %+v; scripts=%d", status, len(*scripts))
	}
}

func TestMenuPublishFormRedirectWithoutFetch(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	s, scripts := draftServer(t, store)
	_, release := delayMenuPublication(s)
	defer release()

	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, false) }()
	rec := awaitMenuHTTP(t, response)
	target, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusSeeOther || err != nil || target.Path != "/menu" || !strings.Contains(target.Query().Get("message"), "в фоне") {
		t.Fatalf("form redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	release()
	if !s.WaitOperationsIdle(3*time.Second) || len(*scripts) != 1 {
		t.Fatal("form publication did not finish")
	}
}

func TestMenuRollbackQueuesOnMenuLane(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 2031, Title: "Lab"}})
	s, scripts := draftServer(t, store)
	savedAnswers := store.answers
	store.answers = nil
	rec := postMenuOperation(s, t.Context(), "/menu/rollback", url.Values{"id": {"32"}}, true)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"kind":"menu_rollback"`) || !s.WaitOperationsIdle(3*time.Second) {
		t.Fatalf("unrestorable version submission: %d %s", rec.Code, rec.Body.String())
	}
	status := currentMenuOperations(t, s)
	if len(*scripts) != 0 || len(status.Items) != 1 || status.Items[0].State != "error" || status.Items[0].Kind != "menu_rollback" {
		t.Fatalf("unrestorable version result: scripts=%d status=%+v", len(*scripts), status)
	}
	store.answers = savedAnswers
	store.draft = &MenuDraft{Title: productMenuTitle, Message: "Draft only"}

	response := make(chan *httptest.ResponseRecorder, 1)
	_, release := delayMenuPublication(s)
	defer release()
	go func() {
		response <- postMenuOperation(s, t.Context(), "/menu/rollback", url.Values{"id": {"32"}}, true)
	}()
	rec = awaitMenuHTTP(t, response)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"kind":"menu_rollback"`) {
		t.Fatalf("rollback submission: %d %s", rec.Code, rec.Body.String())
	}
	release()
	if !s.WaitOperationsIdle(3*time.Second) || len(*scripts) != 1 || len(store.draft.Items) != 1 ||
		store.draft.Items[0].InstallationID != 2031 {
		t.Fatalf("rollback did not restore the draft: %+v", store.draft)
	}
}

func TestMenuPublishRejectsNilBootAndReportsUnreachableBootInBackground(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	s, scripts := draftServer(t, store)
	savedBoot := s.Boot
	s.Boot = nil
	rec := postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true)
	if rec.Code != http.StatusServiceUnavailable || !json.Valid(rec.Body.Bytes()) || len(*scripts) != 0 ||
		len(currentMenuOperations(t, s).Items) != 0 {
		t.Fatalf("nil boot: %d, body=%q", rec.Code, rec.Body.String())
	}

	s.Boot = savedBoot
	bootTransport := s.Boot.http.Transport
	s.Boot.http.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/menu" {
			return nil, errors.New("boot socket unavailable")
		}
		return bootTransport.RoundTrip(r)
	})
	rec = postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true)
	if rec.Code != http.StatusAccepted || !s.WaitOperationsIdle(3*time.Second) {
		t.Fatalf("unreachable boot submission: %d, body=%q", rec.Code, rec.Body.String())
	}
	status := currentMenuOperations(t, s)
	if len(*scripts) != 0 || len(status.Items) != 1 || status.Items[0].State != "error" ||
		!strings.Contains(status.Items[0].Error, "Не удалось получить текущее меню") {
		t.Fatalf("unreachable boot result: scripts=%d status=%+v", len(*scripts), status)
	}
}

type resyncMenuDraftStore struct {
	*draftStore
	resync chan struct{}
}

func (s resyncMenuDraftStore) SyncWinPEDriverScripts(context.Context, []agent.DriverScriptUpdate) (string, error) {
	close(s.resync)
	return "", nil
}

func TestWinPEMenuResyncWaitsForPublication(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	s, _ := draftServer(t, store)
	resync := make(chan struct{})
	s.Store = resyncMenuDraftStore{draftStore: store, resync: resync}
	started, release := delayMenuPublication(s)
	defer release()
	rec := postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("publish: %d", rec.Code)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("background publish never called Boot")
	}
	done := make(chan error, 1)
	go func() {
		done <- s.syncWinPEDriverScripts(t.Context(), []agent.DriverScriptUpdate{{ConfigID: 1}})
	}()
	select {
	case <-resync:
		t.Error("WinPE sync changed menu versions during publication")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("WinPE sync did not resume")
	}
	if !s.WaitOperationsIdle(3 * time.Second) {
		t.Fatal("menu lane did not finish")
	}
}

func TestPreparedInstallationJoinsDraftAfterPublication(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	s, _ := draftServer(t, store)
	started, release := delayMenuPublication(s)
	defer release()
	if rec := postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true); rec.Code != http.StatusAccepted {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("background publish never called Boot")
	}

	added := make(chan error, 1)
	go func() { added <- s.addPreparedInstallationToMenuDraft(t.Context(), 2031, 1) }()
	select {
	case err := <-added:
		t.Fatalf("automatic placement finished before publication: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case err := <-added:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("automatic placement did not resume")
	}
	if !s.WaitOperationsIdle(3*time.Second) || len(store.versions) != 2 || len(store.versions[1].Items) != 1 ||
		store.draft == nil || store.draft.InstallationIndex(2031) < 0 {
		t.Fatalf("automatic placement was not preserved as a draft change: draft=%+v", store.draft)
	}
}

type gatedDraftReadStore struct {
	*draftStore
	started chan struct{}
	admit   chan struct{}
	once    sync.Once
}

func (s *gatedDraftReadStore) MenuDraft(ctx context.Context) (MenuDraft, bool, error) {
	s.once.Do(func() {
		close(s.started)
		<-s.admit
	})
	return s.draftStore.MenuDraft(ctx)
}

func TestConcurrentMenuSubmissionAndEditsAreSerializedAtAcceptance(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	s, _ := draftServer(t, store)
	preflightStarted := make(chan struct{})
	admit := make(chan struct{})
	releasePreflight := sync.OnceFunc(func() { close(admit) })
	defer releasePreflight()
	s.Store = &gatedDraftReadStore{draftStore: store, started: preflightStarted, admit: admit}
	_, release := delayMenuPublication(s)
	defer release()
	publish := make(chan *httptest.ResponseRecorder, 1)
	go func() { publish <- postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true) }()
	select {
	case <-preflightStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("publication did not enter admission")
	}

	competing := make(chan *httptest.ResponseRecorder, 2)
	go func() {
		competing <- postMenuOperation(s, t.Context(), "/menu/rollback", url.Values{"id": {"32"}}, true)
	}()
	go func() {
		competing <- postMenuOperation(s, t.Context(), "/menu/items/install_1017/remove", url.Values{}, true)
	}()
	select {
	case rec := <-competing:
		t.Fatalf("competing request passed admission during draft capture: %d", rec.Code)
	case <-time.After(50 * time.Millisecond):
	}
	releasePreflight()
	if rec := awaitMenuHTTP(t, publish); rec.Code != http.StatusAccepted {
		t.Fatalf("first publication: %d %s", rec.Code, rec.Body.String())
	}
	for range 2 {
		if rec := awaitMenuHTTP(t, competing); rec.Code != http.StatusConflict {
			t.Fatalf("competing request: %d %s", rec.Code, rec.Body.String())
		}
	}
	release()
	if !s.WaitOperationsIdle(3*time.Second) || store.draft == nil ||
		len(store.draft.Items) != 1 || store.draft.Items[0].InstallationID != 1017 {
		t.Fatalf("competing requests changed the captured draft: %+v", store.draft)
	}
}

type menuCommitTestStore struct {
	*draftStore
	saveError error
	readError error
	probes    int
}

func (s *menuCommitTestStore) SaveMenuPublication(context.Context, int64, MenuVersion, MenuDraft) error {
	return s.saveError
}

func (s *menuCommitTestStore) MenuByID(context.Context, int64) (MenuVersion, error) {
	s.probes++
	return MenuVersion{}, s.readError
}

func TestMenuPublishRestoresOnlyAfterConfirmedDatabaseFailure(t *testing.T) {
	for _, test := range []struct {
		name        string
		saveError   error
		readError   error
		wantProbes  int
		wantScripts int
		errorText   string
	}{
		{"known failure", errors.New("draft insert failed"), errors.New("DB unavailable"), 0, 2, "старое меню восстановлено"},
		{"uncertain but absent", &menuCommitUncertain{errors.New("commit response lost")}, pgx.ErrNoRows, 1, 2, "старое меню восстановлено"},
		{"uncertain and unavailable", &menuCommitUncertain{errors.New("commit response lost")}, errors.New("DB unavailable"), 1, 1, "Не удалось подтвердить сохранение версии меню"},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
			s, scripts := draftServer(t, base)
			store := &menuCommitTestStore{draftStore: base, saveError: test.saveError, readError: test.readError}
			s.Store = store
			rec := postMenuOperation(s, t.Context(), "/menu/publish", url.Values{}, true)
			if rec.Code != http.StatusAccepted || !s.WaitOperationsIdle(3*time.Second) {
				t.Fatalf("publication: HTTP %d, body=%q", rec.Code, rec.Body.String())
			}
			snapshot := currentMenuOperations(t, s)
			if store.probes != test.wantProbes || len(*scripts) != test.wantScripts || len(snapshot.Items) != 1 ||
				snapshot.Items[0].State != "error" || !strings.Contains(snapshot.Items[0].Error, test.errorText) {
				t.Fatalf("probes=%d scripts=%d status=%+v", store.probes, len(*scripts), snapshot)
			}
		})
	}
}
