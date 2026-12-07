package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/images"
)

type sysEventTestStore struct {
	authOnlyStore
	events []SystemEvent
	pruned int
}

func (m *sysEventTestStore) RecordSystemEvent(_ context.Context, ev SystemEvent) error {
	ev.ID = int64(len(m.events) + 1)
	m.events = append(m.events, ev)
	return nil
}

func (m *sysEventTestStore) SystemEventsPaged(_ context.Context, filter SystemEventFilter, limit int) ([]SystemEvent, error) {
	var out []SystemEvent
	for i := len(m.events) - 1; i >= 0; i-- {
		ev := m.events[i]
		if filter.Severity == "active" {
			if ev.Severity != "error" || ev.ResolvedAt != nil {
				continue
			}
		} else if filter.Severity != "" && filter.Severity != "all" && ev.Severity != filter.Severity {
			continue
		}
		if filter.Category != "" && filter.Category != "all" && ev.Category != filter.Category {
			continue
		}
		if filter.Query != "" && !strings.Contains(strings.ToLower(ev.Title+" "+ev.Detail), strings.ToLower(filter.Query)) {
			continue
		}
		out = append(out, ev)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *sysEventTestStore) CountRecentSystemErrors(_ context.Context, since time.Time) (int, error) {
	n := 0
	for _, ev := range m.events {
		if ev.Severity == "error" && !ev.OccurredAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (m *sysEventTestStore) CountActiveSystemErrors(_ context.Context) (int, error) {
	n := 0
	for _, ev := range m.events {
		if ev.Severity == "error" && ev.ResolvedAt == nil {
			n++
		}
	}
	return n, nil
}

func (m *sysEventTestStore) ResolveSystemEvents(_ context.Context, sourceKey string, resolvedAt time.Time) error {
	for i := range m.events {
		if m.events[i].SourceKey == sourceKey && m.events[i].ResolvedAt == nil && (m.events[i].Severity == "error" || m.events[i].Severity == "warning") {
			t := resolvedAt
			m.events[i].ResolvedAt = &t
		}
	}
	return nil
}

func (m *sysEventTestStore) ResolveOrphanStorageEvents(_ context.Context, activeSourceKeys []string, resolvedAt time.Time) error {
	active := make(map[string]bool, len(activeSourceKeys))
	for _, k := range activeSourceKeys {
		active[k] = true
	}
	for i := range m.events {
		ev := &m.events[i]
		if ev.Category == "storage" && strings.HasPrefix(ev.SourceKey, "storage:") && ev.ResolvedAt == nil && (ev.Severity == "error" || ev.Severity == "warning") && !active[ev.SourceKey] {
			t := resolvedAt
			ev.ResolvedAt = &t
		}
	}
	return nil
}

func (m *sysEventTestStore) PruneSystemEvents(_ context.Context, _ time.Time) error {
	m.pruned++
	return nil
}

func (m *sysEventTestStore) PruneResolvedSystemEvents(_ context.Context) (int64, error) {
	var kept []SystemEvent
	var deleted int64
	for _, ev := range m.events {
		if ev.ResolvedAt != nil {
			deleted++
		} else {
			kept = append(kept, ev)
		}
	}
	m.events = kept
	return deleted, nil
}

func (m *sysEventTestStore) ClearAllSystemEvents(_ context.Context) (int64, error) {
	n := int64(len(m.events))
	m.events = nil
	return n, nil
}

func (m *sysEventTestStore) CountResolvableSystemEvents(_ context.Context) (int, error) {
	n := 0
	for _, ev := range m.events {
		if ev.ResolvedAt == nil && (ev.Severity == "error" || ev.Severity == "warning") {
			n++
		}
	}
	return n, nil
}

func (m *sysEventTestStore) ResolveSystemEventByID(_ context.Context, id int64, resolvedAt time.Time) (int64, error) {
	for i := range m.events {
		if m.events[i].ID == id && m.events[i].ResolvedAt == nil && (m.events[i].Severity == "error" || m.events[i].Severity == "warning") {
			t := resolvedAt
			m.events[i].ResolvedAt = &t
			return 1, nil
		}
	}
	return 0, nil
}

func (m *sysEventTestStore) ResolveAllActiveSystemEvents(_ context.Context, resolvedAt time.Time) (int64, error) {
	var n int64
	for i := range m.events {
		if m.events[i].ResolvedAt == nil && (m.events[i].Severity == "error" || m.events[i].Severity == "warning") {
			t := resolvedAt
			m.events[i].ResolvedAt = &t
			n++
		}
	}
	return n, nil
}

type switchableImagesAPI struct {
	fakeImagesAPI
	catalog images.Catalog
	err     error
}

func (a *switchableImagesAPI) Catalog(context.Context) (images.Catalog, error) {
	if a.err != nil {
		return images.Catalog{}, a.err
	}
	return a.catalog, nil
}

func TestSystemEventMonitorStorageAndServiceTransitions(t *testing.T) {
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
	}
	imgAPI := &switchableImagesAPI{
		catalog: images.Catalog{
			Storages: []images.Storage{{ID: 2, Name: "NAS", Kind: "smb", State: "ready"}},
		},
	}
	s := &Server{Store: store, Images: imgAPI}
	mon := NewSystemEventMonitor(s)
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

	// 1. Initial healthy tick -> 0 events
	mon.CheckOnce(context.Background(), now)
	if len(store.events) != 0 {
		t.Fatalf("expected 0 events on healthy baseline, got %+v", store.events)
	}

	// 2. Storage goes unavailable -> 1 error event
	imgAPI.catalog.Storages[0].State = "unavailable"
	imgAPI.catalog.Storages[0].Error = "mount timeout"
	mon.CheckOnce(context.Background(), now.Add(30*time.Second))
	if len(store.events) != 1 || store.events[0].Severity != "error" || store.events[0].Category != "storage" {
		t.Fatalf("expected 1 storage error event, got %+v", store.events)
	}

	// 3. Repeated tick while still unavailable -> no duplicate
	mon.CheckOnce(context.Background(), now.Add(60*time.Second))
	if len(store.events) != 1 {
		t.Fatalf("expected no duplicate event while still unavailable, got %d", len(store.events))
	}

	// 4. Storage recovers -> 1 info event
	imgAPI.catalog.Storages[0].State = "ready"
	imgAPI.catalog.Storages[0].Error = ""
	mon.CheckOnce(context.Background(), now.Add(90*time.Second))
	if len(store.events) != 2 || store.events[1].Severity != "info" || !strings.Contains(store.events[1].Title, "восстановлено") {
		t.Fatalf("expected recovery info event, got %+v", store.events)
	}
	if store.events[0].ResolvedAt == nil {
		t.Fatalf("expected storage error to be marked resolved, got nil ResolvedAt")
	}
	if active := s.activeSystemErrorCount(context.Background()); active != 0 {
		t.Fatalf("expected 0 active system errors after recovery, got %d", active)
	}

	// 5. omb-images service goes down -> 1 service error event
	imgAPI.err = errors.New("connect refused")
	mon.CheckOnce(context.Background(), now.Add(120*time.Second))
	if len(store.events) != 3 || store.events[2].Category != "service" || store.events[2].Severity != "error" {
		t.Fatalf("expected service error event, got %+v", store.events)
	}
	if active := s.activeSystemErrorCount(context.Background()); active != 1 {
		t.Fatalf("expected 1 active system error while service is down, got %d", active)
	}

	// 6. omb-images service recovers -> 1 service info event
	imgAPI.err = nil
	mon.CheckOnce(context.Background(), now.Add(150*time.Second))
	if len(store.events) != 4 || store.events[3].Category != "service" || store.events[3].Severity != "info" {
		t.Fatalf("expected service recovery event, got %+v", store.events)
	}
	if store.events[2].ResolvedAt == nil {
		t.Fatalf("expected service error to be marked resolved, got nil ResolvedAt")
	}
	if active := s.activeSystemErrorCount(context.Background()); active != 0 {
		t.Fatalf("expected 0 active system errors after service recovery, got %d", active)
	}
}

func TestSystemEventsTabAndFiltering(t *testing.T) {
	now := time.Now().UTC()
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "observer", Enabled: true}},
		events: []SystemEvent{
			{ID: 1, OccurredAt: now.Add(-10 * time.Minute), Severity: "info", Category: "storage", Title: "Хранилище «NAS» восстановлено", Link: "/storages"},
			{ID: 2, OccurredAt: now.Add(-5 * time.Minute), Severity: "error", Category: "storage", Title: "Хранилище «NAS» недоступно", Detail: "SMB timeout", Link: "/storages"},
			{ID: 3, OccurredAt: now.Add(-1 * time.Minute), Severity: "warning", Category: "network", Title: "Обнаружен DHCP-флуд от aa:bb:cc:dd:ee:ff", Link: "/events/machines/aa:bb:cc:dd:ee:ff"},
		},
	}
	s := &Server{Store: store}
	h := s.Handler()
	token := "test-token"

	// Full page with tab=system shows tab-badge with 1 recent error
	req := httptest.NewRequest("GET", "/events?tab=system", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events?tab=system = %d", res.Code)
	}
	body := res.Body.String()
	if !strings.Contains(body, `tab-badge`) || !strings.Contains(body, `/events/content?tab=system`) {
		t.Fatalf("expected tab-badge and async system content url in /events?tab=system")
	}

	// Filtered content by sev=error&cat=storage
	req = httptest.NewRequest("GET", "/events/content?tab=system&sev=error&cat=storage", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events/content = %d", res.Code)
	}
	body = res.Body.String()
	if !strings.Contains(body, "SMB timeout") || strings.Contains(body, "DHCP-флуд") {
		t.Fatalf("unexpected filtered system events body: %s", body)
	}

	// Partial infinite scroll fragment
	req = httptest.NewRequest("GET", "/events/content?tab=system&partial=1", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "events-sentinel") {
		t.Fatalf("partial system events failed: %d", res.Code)
	}
}

func TestSystemEventsActiveFilterAndResolvedRendering(t *testing.T) {
	now := time.Now().UTC()
	resolvedAt := now.Add(-2 * time.Minute)
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		events: []SystemEvent{
			{ID: 1, OccurredAt: now.Add(-10 * time.Minute), Severity: "error", Category: "storage", SourceKey: "storage:1", Title: "Хранилище «NAS» недоступно", ResolvedAt: &resolvedAt},
			{ID: 2, OccurredAt: now.Add(-5 * time.Minute), Severity: "error", Category: "storage", SourceKey: "storage:2", Title: "Хранилище «DSM» недоступно"}, // active (ResolvedAt == nil)
		},
	}
	s := &Server{Store: store}
	h := s.Handler()
	token := "admin-token"

	// 1. Tab badge should reflect active errors count (1, not 2)
	req := httptest.NewRequest("GET", "/events?tab=system&full=1", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events?tab=system&full=1 = %d", res.Code)
	}
	body := res.Body.String()
	if !strings.Contains(body, `<span class="tab-badge mono">1</span>`) {
		t.Fatalf("expected tab-badge with count 1, got body: %s", body)
	}
	// Check for admin clear button and dialog
	if !strings.Contains(body, "data-system-events-clear-open") || !strings.Contains(body, "system-events-clear-dialog") {
		t.Fatalf("expected admin to see data-system-events-clear-open and system-events-clear-dialog")
	}

	// 2. Render content with sev=active: only active event (ID 2) returned
	req = httptest.NewRequest("GET", "/events/content?tab=system&sev=active", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events/content?sev=active = %d", res.Code)
	}
	body = res.Body.String()
	if !strings.Contains(body, "Хранилище «DSM» недоступно") || strings.Contains(body, "Хранилище «NAS» недоступно") {
		t.Fatalf("sev=active filter should only show unresolved events: %s", body)
	}

	// 3. Render content with sev=all: resolved event has .row-ev-resolved and .badge-resolved
	req = httptest.NewRequest("GET", "/events/content?tab=system&sev=all", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events/content?sev=all = %d", res.Code)
	}
	body = res.Body.String()
	if !strings.Contains(body, "row-ev-resolved") || !strings.Contains(body, "badge-resolved") || !strings.Contains(body, "✓ Исправлено") {
		t.Fatalf("expected resolved row to have row-ev-resolved and badge-resolved: %s", body)
	}
}

func TestSystemEventsClearEndpoint(t *testing.T) {
	now := time.Now().UTC()
	resolvedAt := now.Add(-2 * time.Minute)
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		events: []SystemEvent{
			{ID: 1, OccurredAt: now.Add(-10 * time.Minute), Severity: "error", SourceKey: "storage:1", Title: "Хранилище «NAS» недоступно", ResolvedAt: &resolvedAt},
			{ID: 2, OccurredAt: now.Add(-5 * time.Minute), Severity: "error", SourceKey: "storage:2", Title: "Хранилище «DSM» недоступно"}, // active
		},
	}
	s := &Server{Store: store}
	h := s.Handler()
	token := "admin-token"

	// 1. Clear resolved: should remove ID 1, keep ID 2
	form := url.Values{"csrf": {CSRFToken(token)}, "scope": {"resolved"}, "admin_password": {testAdminConfirmPassword}}
	req := httptest.NewRequest("POST", "/events/system/clear", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /events/system/clear status = %d, want %d", res.Code, http.StatusSeeOther)
	}
	if len(store.events) != 1 || store.events[0].ID != 2 {
		t.Fatalf("expected only active event ID 2 to remain, got %+v", store.events)
	}

	// 2. Clear all: should remove everything
	form = url.Values{"csrf": {CSRFToken(token)}, "scope": {"all"}, "admin_password": {testAdminConfirmPassword}}
	req = httptest.NewRequest("POST", "/events/system/clear", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /events/system/clear all status = %d, want %d", res.Code, http.StatusSeeOther)
	}
	if len(store.events) != 0 {
		t.Fatalf("expected 0 events after clear all, got %d", len(store.events))
	}
}

type testAgentRT func(*http.Request) (*http.Response, error)

func (f testAgentRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSystemEventMonitorCheckAgentUsesStatusEndpoint(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"applied":false}`))
	})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	client := &http.Client{Transport: testAgentRT(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Result(), nil
	})}

	store := &sysEventTestStore{}
	srv := &Server{
		Store: store,
		Agent: &AgentClient{http: client},
	}
	mon := NewSystemEventMonitor(srv)
	mon.CheckOnce(context.Background(), time.Now())

	if len(store.events) != 0 {
		t.Fatalf("expected 0 errors when agent /status is 200 and /config is 404, got: %+v", store.events)
	}
}

func TestSystemEventMonitorResolvesOrphanStorageEvents(t *testing.T) {
	now := time.Date(2026, 11, 25, 11, 0, 0, 0, time.UTC)
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		events: []SystemEvent{
			// Pre-existing orphan event from a storage deleted before monitor restart.
			{ID: 1, OccurredAt: now.Add(-1 * time.Hour), Severity: "error", Category: "storage", SourceKey: "storage:99", Title: "Хранилище «//truenas.local/ISO» недоступно"},
			// Unrelated active service error must not be resolved by storage cleanup.
			{ID: 2, OccurredAt: now.Add(-30 * time.Minute), Severity: "error", Category: "service", SourceKey: "service:omb-boot", Title: "Служба omb-boot недоступна"},
		},
	}
	imgAPI := &switchableImagesAPI{
		catalog: images.Catalog{
			Storages: []images.Storage{
				{ID: 1, Name: "local", Kind: "local", State: "ready"},
				{ID: 2, Name: "//192.0.2.2/iso_share/iso", Kind: "smb", State: "unavailable", Error: "not mounted"},
			},
		},
	}
	s := &Server{Store: store, Images: imgAPI}
	mon := NewSystemEventMonitor(s)

	// 1. First tick: orphan storage:99 resolved, storage:2 recorded as active, service:omb-boot untouched.
	mon.CheckOnce(context.Background(), now)
	if store.events[0].ResolvedAt == nil {
		t.Fatalf("expected pre-existing orphan storage:99 event to be resolved")
	}
	if store.events[1].ResolvedAt != nil {
		t.Fatalf("expected unrelated service event to remain active")
	}
	if len(store.events) != 3 || store.events[2].SourceKey != "storage:2" || store.events[2].ResolvedAt != nil {
		t.Fatalf("expected active event for storage:2, got %+v", store.events)
	}

	// 2. Storage 2 is deleted from catalog -> next tick resolves storage:2 so it can be pruned.
	imgAPI.catalog.Storages = imgAPI.catalog.Storages[:1]
	mon.CheckOnce(context.Background(), now.Add(30*time.Second))
	if store.events[2].ResolvedAt == nil {
		t.Fatalf("expected deleted storage:2 event to be resolved")
	}
	deleted, err := store.PruneResolvedSystemEvents(context.Background())
	if err != nil || deleted != 2 {
		t.Fatalf("PruneResolvedSystemEvents = %d, %v; want 2, nil", deleted, err)
	}
}

func TestSystemEventMonitorResolvesStorageErrorAfterScan(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	store := &sysEventTestStore{}
	api := &switchableImagesAPI{catalog: images.Catalog{Storages: []images.Storage{
		{ID: 2, Name: "shared ISO", Kind: "smb", State: "unavailable"},
	}}}
	monitor := NewSystemEventMonitor(&Server{Store: store, Images: api})
	monitor.CheckOnce(ctx, now)
	api.catalog.Storages[0].State = "scanning"
	monitor.CheckOnce(ctx, now.Add(30*time.Second))
	if len(store.events) != 1 || store.events[0].ResolvedAt != nil {
		t.Fatalf("scanning was reported as recovery: %+v", store.events)
	}
	api.catalog.Storages[0].State = "ready"
	monitor.CheckOnce(ctx, now.Add(time.Minute))
	if len(store.events) != 1 || store.events[0].ResolvedAt == nil {
		t.Fatalf("scan completion did not resolve the outage: %+v", store.events)
	}
}

func TestRemoveSMBAndNFSResolvesStorageSystemEvents(t *testing.T) {
	now := time.Now().UTC()
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		events: []SystemEvent{
			{ID: 1, OccurredAt: now.Add(-10 * time.Minute), Severity: "error", Category: "storage", SourceKey: "storage:7", Title: "Хранилище «//truenas.local/ISO» недоступно"},
			{ID: 2, OccurredAt: now.Add(-5 * time.Minute), Severity: "error", Category: "storage", SourceKey: "storage:8", Title: "Хранилище «nfs-bad» недоступно"},
		},
	}
	smbKey := "0123456789abcdef0123456789abcdef"
	nfsKey := "fedcba9876543210fedcba9876543210"
	var events []string
	imgAPI := &fakeNFSImages{
		fakeImagesAPI: fakeImagesAPI{
			catalog: images.Catalog{
				Storages: []images.Storage{
					{ID: 7, Key: smbKey, Name: "//truenas.local/ISO", Kind: "smb", Server: "truenas.local", Share: "ISO", State: "unavailable"},
					{ID: 8, Key: nfsKey, Name: "nfs-bad", Kind: "nfs", Server: "192.0.2.20", ExportPath: "/iso", NFSVersion: "4.1", State: "unavailable"},
				},
			},
		},
		events: &events,
	}
	s := &Server{
		Store:  store,
		Images: imgAPI,
		SMB:    &fakeSMBMountAPI{events: &events},
		NFS:    &fakeNFSMountAPI{events: &events},
	}
	h := s.Handler()
	token := "admin-token"

	// Remove SMB storage 7
	form := url.Values{"csrf": {CSRFToken(token)}, "admin_password": {testAdminConfirmPassword}}
	req := httptest.NewRequest("POST", "/images/smb/7/remove", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /images/smb/7/remove = %d (%s), want 303", res.Code, res.Body.String())
	}
	if store.events[0].ResolvedAt == nil {
		t.Fatalf("expected SMB removal to resolve storage:7 event immediately")
	}
	if store.events[1].ResolvedAt != nil {
		t.Fatalf("expected storage:8 event to remain active until NFS removal")
	}

	// Remove NFS storage 8
	req = httptest.NewRequest("POST", "/images/nfs/8/remove", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /images/nfs/8/remove = %d (%s), want 303", res.Code, res.Body.String())
	}
	if store.events[1].ResolvedAt == nil {
		t.Fatalf("expected NFS removal to resolve storage:8 event immediately")
	}
	active, _ := store.CountActiveSystemErrors(context.Background())
	if active != 0 {
		t.Fatalf("CountActiveSystemErrors = %d, want 0", active)
	}
}

func TestSystemEventsLiveSearchMarkupAndNoShowButton(t *testing.T) {
	now := time.Now().UTC()
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		events: []SystemEvent{
			{ID: 1, OccurredAt: now.Add(-5 * time.Minute), Severity: "error", Category: "storage", Title: "Хранилище «NAS» недоступно", Detail: "SMB timeout", Link: "/storages"},
			{ID: 2, OccurredAt: now.Add(-1 * time.Minute), Severity: "warning", Category: "network", Title: "Обнаружен DHCP-флуд от aa:bb:cc:dd:ee:ff", Link: "/events/machines/aa:bb:cc:dd:ee:ff"},
		},
	}
	s := &Server{Store: store}
	h := s.Handler()
	token := "admin-token"

	req := httptest.NewRequest("GET", "/events/content?tab=system&q=SMB", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events/content?tab=system&q=SMB = %d", res.Code)
	}
	body := res.Body.String()

	if strings.Contains(body, `>Показать</button>`) || strings.Contains(body, `>Show</button>`) {
		t.Fatalf("expected Show/Показать button to be removed from system events toolbar: %s", body)
	}
	for _, want := range []string{
		`class="system-events-search-box"`,
		`name="q" value="SMB"`,
		`autocomplete="off"`,
		`<span class="search-spinner" aria-hidden="true"></span>`,
		`id="system-events-results"`,
		`SMB timeout`,
		`&amp;q=SMB`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected system events response to contain %q, got: %s", want, body)
		}
	}
	if strings.Contains(body, "DHCP-флуд") {
		t.Fatalf("expected query filter q=SMB to exclude non-matching event, got: %s", body)
	}

	css := libraryGet(t, s, "/assets/style.css")
	for _, want := range []string{
		`.system-events-search-box`,
		`.system-events-filter.is-loading .system-events-search-box .search-spinner`,
		`#system-events-results.is-loading`,
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("style.css missing %q", want)
		}
	}
}

func TestSystemEventsManualResolveAndPermissions(t *testing.T) {
	now := time.Now().UTC()
	resolvedAt := now.Add(-15 * time.Minute)
	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true}},
		events: []SystemEvent{
			{ID: 1, OccurredAt: now.Add(-20 * time.Minute), Severity: "info", Category: "task", SourceKey: "storage:file_server", Title: "Настройки файлового сервера обновлены", Link: "/storages"},
			{ID: 2, OccurredAt: now.Add(-10 * time.Minute), Severity: "error", Category: "storage", SourceKey: "storage:1", Title: "Хранилище «NAS» недоступно", ResolvedAt: &resolvedAt},
			{ID: 3, OccurredAt: now.Add(-5 * time.Minute), Severity: "warning", Category: "network", SourceKey: "stale_smb:11", Title: "Зависшая SMB-сессия WinPE", Link: "/events/machines/aa:bb:cc:dd:ee:ff"},
			{ID: 4, OccurredAt: now.Add(-1 * time.Minute), Severity: "error", Category: "task", SourceKey: "inspect:install_wim:1:install.wim", Title: "Ошибка проверки install.wim «install.wim»", Link: "/images?tab=install"},
		},
	}
	s := &Server{Store: store}
	s.RefreshNavBadges(context.Background())
	h := s.Handler()
	token := "admin-token"

	// 1. Admin view shows Действия column, Resolve button for active error/warning, Resolve All button + dialog
	req := httptest.NewRequest("GET", "/events/content?tab=system&sev=all", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET /events/content?tab=system = %d", res.Code)
	}
	body := res.Body.String()
	for _, want := range []string{
		`<th>Действия</th>`,
		`data-system-events-resolve-all-open`,
		`id="system-events-resolve-all-dialog"`,
		`action="/events/system/resolve"`,
		`name="id" value="3"`,
		`name="id" value="4"`,
		`Разрешить все`,
		`(2)`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected admin system events HTML to contain %q, got:\n%s", want, body)
		}
	}
	// Resolved (ID 2) and info (ID 1) must not have per-row resolve inputs
	for _, forbid := range []string{`name="id" value="1"`, `name="id" value="2"`} {
		if strings.Contains(body, forbid) {
			t.Fatalf("did not expect resolve form %q for resolved/info event", forbid)
		}
	}

	// 2. Non-admin (operator) must NOT see resolve controls and gets 403 on POST /events/system/resolve
	store.authOnlyStore.user.Role = "operator"
	req = httptest.NewRequest("GET", "/events/content?tab=system&sev=all", nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("operator GET /events/content = %d", res.Code)
	}
	opBody := res.Body.String()
	if strings.Contains(opBody, `data-system-events-resolve-all-open`) || strings.Contains(opBody, `/events/system/resolve`) || !strings.Contains(opBody, `<th>Переход</th>`) {
		t.Fatalf("operator must not see manual resolve controls: %s", opBody)
	}
	form := url.Values{"csrf": {CSRFToken(token)}, "id": {"4"}}
	req = httptest.NewRequest("POST", "/events/system/resolve", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("operator POST /events/system/resolve = %d, want 403", res.Code)
	}

	// 3. Admin resolves single error (ID 4) via JSON request
	store.authOnlyStore.user.Role = "admin"
	form = url.Values{"csrf": {CSRFToken(token)}, "id": {"4"}}
	req = httptest.NewRequest("POST", "/events/system/resolve", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("JSON POST /events/system/resolve id=4 = %d (%s)", res.Code, res.Body.String())
	}
	var payload struct {
		OK           bool   `json:"ok"`
		Resolved     int64  `json:"resolved"`
		ActiveErrors int    `json:"active_errors"`
		Resolvable   int    `json:"resolvable"`
		Message      string `json:"message"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON response: %v (%s)", err, res.Body.String())
	}
	if !payload.OK || payload.Resolved != 1 || payload.ActiveErrors != 0 || payload.Resolvable != 1 {
		t.Fatalf("unexpected resolve JSON payload: %+v", payload)
	}
	if store.events[3].ResolvedAt == nil {
		t.Fatalf("expected event ID 4 to be resolved")
	}
	if store.events[2].ResolvedAt != nil {
		t.Fatalf("expected warning ID 3 to remain active")
	}
	if badges := s.navBadges("ru"); badges["/events"].Count != 0 {
		t.Fatalf("expected /events nav badge count 0 after resolving error, got %+v", badges["/events"])
	}

	// 4. Admin resolves all remaining active errors/warnings via form redirect preserving return_to
	form = url.Values{
		"csrf":      {CSRFToken(token)},
		"scope":     {"all"},
		"return_to": {"/events?tab=system&sev=all&cat=network&q=WinPE&evil=1"},
	}
	req = httptest.NewRequest("POST", "/events/system/resolve", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: token})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /events/system/resolve scope=all = %d, want 303", res.Code)
	}
	loc := res.Header().Get("Location")
	if !strings.HasPrefix(loc, "/events?") || !strings.Contains(loc, "cat=network") || !strings.Contains(loc, "q=WinPE") || strings.Contains(loc, "evil=1") {
		t.Fatalf("unexpected redirect location: %q", loc)
	}
	if store.events[2].ResolvedAt == nil {
		t.Fatalf("expected warning ID 3 to be resolved by scope=all")
	}
	if store.events[0].ResolvedAt != nil {
		t.Fatalf("info event ID 1 must remain without resolved_at")
	}
	if n, _ := store.CountResolvableSystemEvents(context.Background()); n != 0 {
		t.Fatalf("CountResolvableSystemEvents = %d, want 0", n)
	}
}

type wimSysEventTestStore struct {
	*fakeWIMStore
	ev *sysEventTestStore
}

func (w *wimSysEventTestStore) RecordSystemEvent(ctx context.Context, ev SystemEvent) error {
	return w.ev.RecordSystemEvent(ctx, ev)
}
func (w *wimSysEventTestStore) SystemEventsPaged(ctx context.Context, filter SystemEventFilter, limit int) ([]SystemEvent, error) {
	return w.ev.SystemEventsPaged(ctx, filter, limit)
}
func (w *wimSysEventTestStore) CountRecentSystemErrors(ctx context.Context, since time.Time) (int, error) {
	return w.ev.CountRecentSystemErrors(ctx, since)
}
func (w *wimSysEventTestStore) CountActiveSystemErrors(ctx context.Context) (int, error) {
	return w.ev.CountActiveSystemErrors(ctx)
}
func (w *wimSysEventTestStore) CountResolvableSystemEvents(ctx context.Context) (int, error) {
	return w.ev.CountResolvableSystemEvents(ctx)
}
func (w *wimSysEventTestStore) ResolveSystemEvents(ctx context.Context, sourceKey string, resolvedAt time.Time) error {
	return w.ev.ResolveSystemEvents(ctx, sourceKey, resolvedAt)
}
func (w *wimSysEventTestStore) ResolveSystemEventByID(ctx context.Context, id int64, resolvedAt time.Time) (int64, error) {
	return w.ev.ResolveSystemEventByID(ctx, id, resolvedAt)
}
func (w *wimSysEventTestStore) ResolveAllActiveSystemEvents(ctx context.Context, resolvedAt time.Time) (int64, error) {
	return w.ev.ResolveAllActiveSystemEvents(ctx, resolvedAt)
}
func (w *wimSysEventTestStore) ResolveOrphanStorageEvents(ctx context.Context, activeSourceKeys []string, resolvedAt time.Time) error {
	return w.ev.ResolveOrphanStorageEvents(ctx, activeSourceKeys, resolvedAt)
}
func (w *wimSysEventTestStore) PruneSystemEvents(ctx context.Context, olderThan time.Time) error {
	return w.ev.PruneSystemEvents(ctx, olderThan)
}
func (w *wimSysEventTestStore) PruneResolvedSystemEvents(ctx context.Context) (int64, error) {
	return w.ev.PruneResolvedSystemEvents(ctx)
}
func (w *wimSysEventTestStore) ClearAllSystemEvents(ctx context.Context) (int64, error) {
	return w.ev.ClearAllSystemEvents(ctx)
}
func (w *wimSysEventTestStore) DeleteInstallation(_ context.Context, id int64) error {
	for i := range w.installations {
		if w.installations[i].ID == id {
			w.installations = append(w.installations[:i], w.installations[i+1:]...)
			return nil
		}
	}
	return errors.New("not found")
}

func TestAutoResolveSystemEventsOnLifecycleActions(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("delete_boot_and_install_wim_resolves_inspect_errors", func(t *testing.T) {
		s, ws, _ := newFakeWIMStore(t, "admin")
		evStore := &sysEventTestStore{
			events: []SystemEvent{
				{ID: 1, OccurredAt: now, Severity: "error", Category: "task", SourceKey: "inspect:boot_wim:7:wim/boot.wim", Title: "Ошибка проверки boot.wim"},
				{ID: 2, OccurredAt: now, Severity: "error", Category: "task", SourceKey: "inspect:install_wim:7:wim/install.wim", Title: "Ошибка проверки install.wim"},
			},
		}
		s.Store = &wimSysEventTestStore{fakeWIMStore: ws, ev: evStore}
		ws.bootImages = []WindowsBootImage{{ID: 11, SourceKind: WIMSourceKindFile, StorageID: 7, Path: "wim/boot.wim", Title: "Bad Boot", State: "error"}}
		ws.installImages = []WindowsInstallImage{{ID: 21, StorageID: 7, Path: "wim/install.wim", Title: "Bad Install", State: "error"}}

		if res := wimPost(t, s, "/images/boot/delete", url.Values{"id": {"11"}}); res.Code != http.StatusSeeOther {
			t.Fatalf("boot delete = %d (%s)", res.Code, res.Body.String())
		}
		if evStore.events[0].ResolvedAt == nil {
			t.Fatalf("expected inspect:boot_wim error to be resolved after boot.wim deletion")
		}
		if evStore.events[1].ResolvedAt != nil {
			t.Fatalf("expected unrelated install_wim error to remain active")
		}

		if res := wimPost(t, s, "/images/install/delete", url.Values{"id": {"21"}}); res.Code != http.StatusSeeOther {
			t.Fatalf("install delete = %d (%s)", res.Code, res.Body.String())
		}
		if evStore.events[1].ResolvedAt == nil {
			t.Fatalf("expected inspect:install_wim error to be resolved after install.wim deletion")
		}
	})

	t.Run("reinspect_boot_and_install_wim_success_resolves_previous_error", func(t *testing.T) {
		s, ws, api := newFakeWIMStore(t, "admin")
		evStore := &sysEventTestStore{}
		s.Store = &wimSysEventTestStore{fakeWIMStore: ws, ev: evStore}
		s.Images.(*fakeImagesAPI).catalog.Storages = []images.Storage{{ID: 7, Name: "Local", Kind: "local", Root: "/srv/omb/iso", State: "ready"}}
		s.Images.(*fakeImagesAPI).catalog.Images = []images.Image{
			{StorageID: 7, Path: "wim/boot.wim", Size: 100, Modified: now, Present: true, Kind: images.ImageKindWIM},
			{StorageID: 7, Path: "wim/install.wim", Size: 200, Modified: now, Present: true, Kind: images.ImageKindWIM},
		}

		// 1. Failing inspections record errors
		api.prepareBootErr = agent.ErrInvalidWIMType
		api.prepareInstallErr = agent.ErrInvalidWIMType
		_ = wimPost(t, s, "/images/boot/inspect", url.Values{"storage_id": {"7"}, "path": {"wim/boot.wim"}})
		_ = wimPost(t, s, "/images/install/inspect", url.Values{"storage_id": {"7"}, "path": {"wim/install.wim"}})
		waitQueues(t, s)
		if active, _ := evStore.CountActiveSystemErrors(context.Background()); active != 2 {
			t.Fatalf("expected 2 active inspect errors, got %d", active)
		}

		// 2. Successful re-inspections resolve both errors
		api.prepareBootErr = nil
		api.prepareBootRes = agent.WindowsBootImageResult{SHA256: strings.Repeat("b", 64), WIMInfo: agent.WindowsWIMInfo{Known: true}}
		api.prepareInstallErr = nil
		api.prepareInstallRes = agent.WindowsInstallImageResult{InstallFile: "install.wim", WIMInfo: agent.WindowsWIMInfo{Known: true}}
		_ = wimPost(t, s, "/images/boot/inspect", url.Values{"storage_id": {"7"}, "path": {"wim/boot.wim"}})
		_ = wimPost(t, s, "/images/install/inspect", url.Values{"storage_id": {"7"}, "path": {"wim/install.wim"}})
		waitQueues(t, s)
		if active, _ := evStore.CountActiveSystemErrors(context.Background()); active != 0 {
			t.Fatalf("expected 0 active errors after successful re-inspect, got %d (%+v)", active, evStore.events)
		}
	})

	t.Run("delete_iso_or_file_resolves_iso_and_wim_inspect_errors", func(t *testing.T) {
		s, ws, _ := newFakeWIMStore(t, "admin")
		evStore := &sysEventTestStore{
			events: []SystemEvent{
				{ID: 1, OccurredAt: now, Severity: "error", Category: "task", SourceKey: "inspect:iso:7:bad.iso", Title: "Ошибка проверки ISO"},
				{ID: 2, OccurredAt: now, Severity: "error", Category: "task", SourceKey: "inspect:install_wim:7:wim/install.wim", Title: "Ошибка проверки install.wim"},
			},
		}
		s.Store = &wimSysEventTestStore{fakeWIMStore: ws, ev: evStore}
		s.Images.(*fakeImagesAPI).catalog.Storages = []images.Storage{{ID: 7, Name: "Local", Kind: "local", Root: "/srv/omb/iso", State: "ready"}}
		s.Images.(*fakeImagesAPI).catalog.Images = []images.Image{
			{StorageID: 7, Path: "bad.iso", Size: 100, Modified: now, Present: true, Kind: images.ImageKindISO},
			{StorageID: 7, Path: "wim/install.wim", Size: 200, Modified: now, Present: true, Kind: images.ImageKindWIM},
		}

		if res := wimPost(t, s, "/images/delete", url.Values{"storage_id": {"7"}, "path": {"bad.iso"}}); res.Code != http.StatusSeeOther {
			t.Fatalf("delete bad.iso = %d (%s)", res.Code, res.Body.String())
		}
		if res := wimPost(t, s, "/images/delete", url.Values{"storage_id": {"7"}, "path": {"wim/install.wim"}}); res.Code != http.StatusSeeOther {
			t.Fatalf("delete wim/install.wim = %d (%s)", res.Code, res.Body.String())
		}
		if active, _ := evStore.CountActiveSystemErrors(context.Background()); active != 0 {
			t.Fatalf("expected 0 active errors after deleting ISO/WIM files, got %d (%+v)", active, evStore.events)
		}
	})

	t.Run("delete_installation_resolves_prepare_errors", func(t *testing.T) {
		s, ws, _ := newFakeWIMStore(t, "admin")
		evStore := &sysEventTestStore{
			events: []SystemEvent{
				{ID: 1, OccurredAt: now, Severity: "error", Category: "task", SourceKey: "prepare:15", Title: "Ошибка подготовки загрузки"},
				{ID: 2, OccurredAt: now, Severity: "warning", Category: "task", SourceKey: "prepare-menu:15", Title: "Не удалось добавить в меню"},
			},
		}
		s.Store = &wimSysEventTestStore{fakeWIMStore: ws, ev: evStore}
		s.DeletionMenu = bulkInitialMenuStub{baseURL: s.BootBaseURL}
		ws.installations = []Installation{{ID: 15, Title: "Win11"}}
		ws.draft = &MenuDraft{Title: "PXE"}

		if res := wimPost(t, s, "/installations/15/delete", url.Values{"confirm": {"yes"}}); res.Code != http.StatusSeeOther {
			t.Fatalf("delete installation = %d (%s)", res.Code, res.Body.String())
		}
		if res, _ := evStore.CountResolvableSystemEvents(context.Background()); res != 0 {
			t.Fatalf("expected 0 resolvable events after installation delete, got %d (%+v)", res, evStore.events)
		}
	})
}
