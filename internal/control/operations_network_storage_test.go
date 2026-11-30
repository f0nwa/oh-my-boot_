package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
	"omb/internal/images"
)

type networkStorageOperationStore struct {
	sysEventTestStore
	audits []string
}

func (s *networkStorageOperationStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	s.audits = append(s.audits, action+"|"+result+"|"+detail)
	return nil
}
func (s *networkStorageOperationStore) WindowsProfiles(context.Context) ([]WindowsProfile, error) {
	return nil, nil
}
func (s *networkStorageOperationStore) DriverConfigs(context.Context) ([]DriverConfig, error) {
	return nil, nil
}
func (s *networkStorageOperationStore) Installations(context.Context) ([]Installation, error) {
	return nil, nil
}
func (s *networkStorageOperationStore) BootProfiles(context.Context) ([]BootProfile, error) {
	return nil, nil
}

func networkStorageOperationTestStore() *networkStorageOperationStore {
	return &networkStorageOperationStore{sysEventTestStore: sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
	}}
}

func TestNetworkApplyRunsInBackground(t *testing.T) {
	original := InterfaceIPs
	InterfaceIPs = func(string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}
	t.Cleanup(func() { InterfaceIPs = original })

	values := url.Values{
		"mode": {"proxy"}, "interface": {"enp2s0"}, "server_ip": {"192.0.2.10"}, "subnet": {"192.0.2.0/24"},
		"boot_url": {"http://192.0.2.10:8080/boot/menu.ipxe"}, "tftp_root": {"/srv/omb/tftp"},
		"after_install_pause": {"30"}, "after_install_local_boot_window": {"120"},
	}
	cfg := networkForm(accountRequest(http.MethodPost, "/network/apply", values))
	values.Set("confirmation", networkConfirmation("test-token", cfg))
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	bootPaths := make(chan string, 4)
	var bootPolicy boot.AfterInstallPolicy
	store := networkStorageOperationTestStore()
	s := &Server{
		Store: store,
		Agent: &AgentClient{http: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			switch r.URL.Path {
			case "/apply":
				var applied struct {
					LocalBootWindowMinutes int `json:"after_install_local_boot_window_minutes"`
				}
				if err := json.NewDecoder(r.Body).Decode(&applied); err != nil || applied.LocalBootWindowMinutes != 120 {
					return nil, fmt.Errorf("Agent applied unexpected local boot window: %+v, %v", applied, err)
				}
				close(started)
				select {
				case <-release:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				_, _ = rec.WriteString(`{"driver_updates":[]}`)
			case "/config":
				_, _ = rec.WriteString(`{"mode":"proxy","after_install_pause_seconds":30,"after_install_local_boot_window_minutes":120}`)
			default:
				rec.WriteHeader(http.StatusNotFound)
			}
			return rec.Result(), nil
		})}},
		Boot: &BootClient{http: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			bootPaths <- r.URL.Path
			if r.URL.Path == "/after-install/policy" {
				if err := json.NewDecoder(r.Body).Decode(&bootPolicy); err != nil {
					return nil, err
				}
			}
			rec := httptest.NewRecorder()
			rec.WriteHeader(http.StatusNoContent)
			return rec.Result(), nil
		})}},
		AllowedInterfaces: map[string]bool{"enp2s0": true},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reply := make(chan *httptest.ResponseRecorder, 1)
	go func() { reply <- postMenuOperation(s, ctx, "/network/apply", values, true) }()
	select {
	case rec := <-reply:
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"kind":"network_apply"`) {
			t.Fatalf("network submission: %d", rec.Code)
		}
	case <-time.After(time.Second):
		t.Fatal("network submission waited for Agent")
	}
	cancel()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("network task did not start")
	}
	duplicate := postMenuOperation(s, t.Context(), "/network/apply", values, true)
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("duplicate network apply: %d", duplicate.Code)
	}
	unblock()
	if !s.WaitOperationsIdle(3 * time.Second) {
		t.Fatal("network worker did not finish")
	}
	if got := currentMenuOperations(t, s).Items; len(got) != 1 || got[0].State != "done" {
		t.Fatalf("network operation: %+v", got)
	}
	if len(bootPaths) != 2 || <-bootPaths != "/access" || <-bootPaths != "/after-install/policy" {
		t.Fatal("network task did not synchronize both Boot policies")
	}
	if bootPolicy.LocalBootWindowMinutes != 120 {
		t.Fatalf("synced boot policy = %+v", bootPolicy)
	}
	if !strings.Contains(strings.Join(store.audits, "\n"), "after_install_window=120") {
		t.Fatalf("missing network audit: %v", store.audits)
	}
}

type blockedStorageRecovery struct {
	fakeRecoveryAPI
	started chan struct{}
	release chan struct{}
}

func (f *blockedStorageRecovery) RunStorageRecovery(ctx context.Context) (agent.RecoveryStatus, error) {
	f.runs++
	if f.runs == 1 {
		close(f.started)
		select {
		case <-f.release:
			return agent.RecoveryStatus{LastError: "test mount failure"}, nil
		case <-ctx.Done():
			return agent.RecoveryStatus{}, ctx.Err()
		}
	}
	return agent.RecoveryStatus{}, nil
}

func TestStorageRecoveryRunsInBackgroundAndResolvesAfterRetry(t *testing.T) {
	store := networkStorageOperationTestStore()
	recovery := &blockedStorageRecovery{started: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(recovery.release) })
	defer release()
	s := &Server{Store: store, Images: &fakeImagesAPI{}, StorageRecovery: recovery}
	reply := make(chan *httptest.ResponseRecorder, 1)
	go func() { reply <- postMenuOperation(s, t.Context(), "/images/storage-recovery/run", url.Values{}, true) }()
	select {
	case rec := <-reply:
		if rec.Code != http.StatusAccepted {
			t.Fatalf("recovery submission: %d", rec.Code)
		}
	case <-time.After(time.Second):
		t.Fatal("recovery submission waited for Agent")
	}
	select {
	case <-recovery.started:
	case <-time.After(time.Second):
		t.Fatal("recovery worker did not start")
	}
	rec := postMenuOperation(s, t.Context(), "/images/storage-recovery/run", url.Values{}, true)
	if rec.Code != http.StatusAccepted || len(currentMenuOperations(t, s).Items) != 1 {
		t.Fatalf("recovery was not deduplicated: %d", rec.Code)
	}
	release()
	if !s.WaitOperationsIdle(3*time.Second) || recovery.runs != 1 {
		t.Fatal("expected one completed run")
	}
	if got := currentMenuOperations(t, s).Items; len(got) != 1 || got[0].State != "error" || got[0].Error != "test mount failure" {
		t.Fatalf("recovery error not shown: %+v", got)
	}
	if len(store.events) != 1 || store.events[0].ResolvedAt != nil {
		t.Fatalf("missing active recovery event: %+v", store.events)
	}
	rec = postMenuOperation(s, t.Context(), "/images/storage-recovery/run", url.Values{}, true)
	if rec.Code != http.StatusAccepted || !s.WaitOperationsIdle(3*time.Second) || store.events[0].ResolvedAt == nil {
		t.Fatal("successful recovery did not resolve its previous error")
	}
}

func TestSMBCreateAndRetryKeepCredentialsOutOfStatusAndLogs(t *testing.T) {
	for _, tc := range []struct{ path, events string }{
		{"/images/smb", "reserve,mount,mark-error"},
		{"/images/smb/7/retry", "mount,mark-error"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			const password = "synthetic-password-12345"
			store := networkStorageOperationTestStore()
			events := []string{}
			api := &fakeManagedImages{events: &events}
			if tc.path != "/images/smb" {
				api.catalog.Storages = []images.Storage{{
					ID: 7, Kind: "smb", Key: "0123456789abcdef0123456789abcdef",
					Server: "192.168.10.10", Share: "Downloads", Subpath: "iso",
				}}
			}
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			mount := &fakeSMBMountAPI{
				events: &events, mountStarted: make(chan struct{}), mountRelease: release,
				mountErr: errors.New("synthetic mount output containing " + password),
			}
			s := &Server{Store: store, Images: api, SMB: mount}
			values := smbForm()
			values.Set("password", password)
			reply := make(chan *httptest.ResponseRecorder, 1)
			go func() { reply <- postMenuOperation(s, t.Context(), tc.path, values, true) }()
			select {
			case rec := <-reply:
				if rec.Code != http.StatusAccepted || strings.Contains(rec.Body.String(), password) {
					t.Fatalf("SMB submission: %d", rec.Code)
				}
			case <-time.After(time.Second):
				t.Fatal("SMB submission waited for mount")
			}
			select {
			case <-mount.mountStarted:
			case <-time.After(time.Second):
				t.Fatal("SMB mount did not start")
			}
			for _, when := range []string{"running", "error"} {
				rec := operationsRequest(s, http.MethodGet, "/api/operations", "test-token", false)
				var snapshot OperationsSnapshot
				if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), password) ||
					json.Unmarshal(rec.Body.Bytes(), &snapshot) != nil || len(snapshot.Items) != 1 || snapshot.Items[0].State != when {
					t.Fatalf("unexpected SMB operation in state %s", when)
				}
				if when == "running" {
					unblock()
					if !s.WaitOperationsIdle(3 * time.Second) {
						t.Fatal("SMB task did not finish")
					}
				}
			}
			if len(store.events) != 1 || strings.Contains(fmt.Sprint(store.events, store.audits), password) {
				t.Fatal("expected a sanitized SMB failure in the journal")
			}
			if strings.Join(events, ",") != tc.events {
				t.Fatalf("failed mount did not preserve a retryable storage: %v", events)
			}
		})
	}
}

func TestQueuedSMBCreateCanBeCanceledWithoutReservingStorage(t *testing.T) {
	events := []string{}
	api := &fakeManagedImages{events: &events}
	s := &Server{Store: networkStorageOperationTestStore(), Images: api, SMB: &fakeSMBMountAPI{events: &events}}
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	_, _, err := s.ops().runner.Enqueue(TaskRequest{
		Lane: "storage", Kind: "storage_connect",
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

	rec := postMenuOperation(s, t.Context(), "/images/smb", smbForm(), true)
	var accepted struct{ Operation Operation }
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &accepted) != nil ||
		accepted.Operation.State != "queued" || !accepted.Operation.Cancelable {
		t.Fatalf("SMB create was not queued for cancellation: %d %s", rec.Code, rec.Body.String())
	}
	rec = operationsRequest(s, http.MethodPost, "/api/operations/"+accepted.Operation.ID+"/cancel", "test-token", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("queued cancellation: %d %s", rec.Code, rec.Body.String())
	}
	unblock()
	if !s.WaitOperationsIdle(3*time.Second) || len(events) != 0 || len(api.catalog.Storages) != 0 {
		t.Fatalf("canceled operation touched storage: %v", events)
	}
}

func requireStorageOperationError(t *testing.T, s *Server, detail string) {
	t.Helper()
	items := currentMenuOperations(t, s).Items
	if len(items) != 1 || items[0].State != "error" || !strings.Contains(items[0].Error, detail) ||
		strings.Contains(items[0].Error, "secret") {
		t.Fatalf("storage failure: %+v", items)
	}
}

type blockedStorageEventStore struct {
	*networkStorageOperationStore
	started chan struct{}
	release <-chan struct{}
}

func (s *blockedStorageEventStore) RecordSystemEvent(ctx context.Context, event SystemEvent) error {
	close(s.started)
	<-s.release
	return s.networkStorageOperationStore.RecordSystemEvent(ctx, event)
}

func TestSMBRemovalResolvesConcurrentConnectionError(t *testing.T) {
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	store := &blockedStorageEventStore{
		networkStorageOperationStore: networkStorageOperationTestStore(),
		started:                      make(chan struct{}), release: release,
	}
	events := []string{}
	api := &fakeManagedImages{events: &events, deleted: make(chan struct{})}
	s := &Server{Store: store, Images: api, SMB: &fakeSMBMountAPI{events: &events, mountErr: errors.New("test mount failed")}}
	if rec := postMenuOperation(s, t.Context(), "/images/smb", smbForm(), true); rec.Code != http.StatusAccepted {
		t.Fatalf("create SMB: %d", rec.Code)
	}
	select {
	case <-store.started:
	case <-time.After(time.Second):
		t.Fatal("connection error was not reported")
	}

	removed := make(chan *httptest.ResponseRecorder, 1)
	go func() { removed <- postMenuOperation(s, t.Context(), "/images/smb/7/remove", smbForm(), false) }()
	select {
	case <-api.deleted:
		<-removed
		t.Fatal("removal completed before the connection error was recorded")
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	select {
	case rec := <-removed:
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("remove SMB: %d %s", rec.Code, rec.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("removal waited after journal write")
	}
	if !s.WaitOperationsIdle(3*time.Second) || len(store.events) != 1 || store.events[0].ResolvedAt == nil {
		t.Fatalf("removal left an active storage error: %+v", store.events)
	}
}
