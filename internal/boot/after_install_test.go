package boot

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestAfterInstallManagerResolveGatePriority(t *testing.T) {
	m := NewAfterInstallManager("")
	now := time.Now()
	if err := m.Update(AfterInstallPolicy{
		ServerMode:   AfterInstallServerMenu,
		PauseSeconds: 5,
		Installations: map[int64]AfterInstallInstallationPolicy{
			10: {ID: 10, Title: "Windows 11", Server: AfterInstallInherit},
			11: {ID: 11, Title: "Ubuntu 24.04", Server: AfterInstallOn},
			12: {ID: 12, Title: "Lab Win10", Server: AfterInstallOff},
		},
	}); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	// No mark -> menu.
	g := m.ResolveGate(LocalBootMark{}, false, now)
	if g.Mode != AfterInstallServerMenu || g.Active || g.Suspended {
		t.Fatalf("no mark: got %+v", g)
	}

	// Manual mark beats global menu -> pause with global pause seconds.
	g = m.ResolveGate(LocalBootMark{MAC: "52:54:00:aa:bb:01", Source: LocalBootSourceManual, SetBy: "admin"}, true, now)
	if g.Mode != AfterInstallServerPause || g.PauseSeconds != 5 || !g.Active || g.Suspended {
		t.Fatalf("manual under global menu: got %+v", g)
	}

	// Choice mark with inherit under global menu -> suspended, shows menu.
	g = m.ResolveGate(LocalBootMark{MAC: "52:54:00:aa:bb:02", InstallationID: 10, Source: LocalBootSourceChoice, SetAt: now}, true, now)
	if g.Mode != AfterInstallServerMenu || g.Active || !g.Suspended || g.InstallationTitle != "Windows 11" {
		t.Fatalf("inherit under global menu: got %+v", g)
	}

	// Choice mark with explicit on beats global menu -> pause with global pause seconds.
	g = m.ResolveGate(LocalBootMark{MAC: "52:54:00:aa:bb:03", InstallationID: 11, Source: LocalBootSourceChoice, SetAt: now}, true, now)
	if g.Mode != AfterInstallServerPause || g.PauseSeconds != 5 || !g.Active || g.Suspended || g.InstallationTitle != "Ubuntu 24.04" {
		t.Fatalf("explicit on under global menu: got %+v", g)
	}

	// Switch global to disk: manual and explicit on both use disk; explicit off is suspended.
	if err := m.Update(AfterInstallPolicy{
		ServerMode:   AfterInstallServerDisk,
		PauseSeconds: 4,
		Installations: map[int64]AfterInstallInstallationPolicy{
			10: {ID: 10, Title: "Windows 11", Server: AfterInstallInherit},
			11: {ID: 11, Title: "Ubuntu 24.04", Server: AfterInstallOn},
			12: {ID: 12, Title: "Lab Win10", Server: AfterInstallOff},
		},
	}); err != nil {
		t.Fatalf("Update disk failed: %v", err)
	}

	g = m.ResolveGate(LocalBootMark{MAC: "52:54:00:aa:bb:01", Source: LocalBootSourceManual}, true, now)
	if g.Mode != AfterInstallServerDisk || !g.Active {
		t.Fatalf("manual under global disk: got %+v", g)
	}
	g = m.ResolveGate(LocalBootMark{MAC: "52:54:00:aa:bb:03", InstallationID: 11, Source: LocalBootSourceChoice, SetAt: now}, true, now)
	if g.Mode != AfterInstallServerDisk || !g.Active {
		t.Fatalf("explicit on under global disk: got %+v", g)
	}
	g = m.ResolveGate(LocalBootMark{MAC: "52:54:00:aa:bb:04", InstallationID: 12, Source: LocalBootSourceChoice, SetAt: now}, true, now)
	if g.Mode != AfterInstallServerMenu || g.Active || !g.Suspended {
		t.Fatalf("explicit off under global disk: got %+v", g)
	}

	// Deleted installation (ID 999 absent from map) falls back to inherit (global disk), empty title.
	g = m.ResolveGate(LocalBootMark{MAC: "52:54:00:aa:bb:05", InstallationID: 999, Source: LocalBootSourceChoice, SetAt: now}, true, now)
	if g.Mode != AfterInstallServerDisk || !g.Active || g.InstallationTitle != "" {
		t.Fatalf("deleted installation under global disk: got %+v", g)
	}
}

func TestAfterInstallWindowPolicy(t *testing.T) {
	for _, tt := range []struct {
		input int
		want  int
		valid bool
	}{
		{0, 60, true}, {5, 5, true}, {1440, 1440, true},
		{4, 0, false}, {1441, 0, false}, {-1, 0, false},
	} {
		got, err := validateAfterInstallPolicy(AfterInstallPolicy{LocalBootWindowMinutes: tt.input})
		if (err == nil) != tt.valid || got.LocalBootWindowMinutes != tt.want {
			t.Errorf("window for %d = %d, err=%v, want %d (valid=%t)", tt.input, got.LocalBootWindowMinutes, err, tt.want, tt.valid)
		}
	}
}

func TestResolveGateExpiresChoiceAtWindowBoundary(t *testing.T) {
	setAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	expiresAt := setAt.Add(30 * time.Minute)
	policy := AfterInstallPolicy{
		ServerMode:             AfterInstallServerDisk,
		LocalBootWindowMinutes: 30,
		Installations: map[int64]AfterInstallInstallationPolicy{
			1: {Server: AfterInstallOff},
		},
	}
	mark := LocalBootMark{Source: LocalBootSourceChoice, SetAt: setAt}
	if got := policy.ResolveGate(mark, true, expiresAt.Add(-time.Nanosecond)); !got.Active || got.Expired || !got.ExpiresAt.Equal(expiresAt) {
		t.Fatalf("gate before expiry: %+v", got)
	}
	for _, id := range []int64{0, 1} {
		mark.InstallationID = id
		if got := policy.ResolveGate(mark, true, expiresAt); got.Mode != AfterInstallServerMenu || !got.Expired || got.Active || got.Suspended || got.Reason != "expired" {
			t.Fatalf("gate for installation %d at expiry: %+v", id, got)
		}
	}
	mark.Source = LocalBootSourceManual
	if got := policy.ResolveGate(mark, true, expiresAt); got.Mode != AfterInstallServerDisk || !got.Active || got.Expired || !got.ExpiresAt.IsZero() {
		t.Fatalf("manual gate: %+v", got)
	}
}

func TestDeleteLocalBootChoicePreservesReplacement(t *testing.T) {
	store := NewMemoryLocalBootStore()
	const mac = "52:54:00:11:22:33"
	expired := LocalBootMark{MachineKey: "mac:" + mac, MAC: mac, Source: LocalBootSourceChoice, InstallationID: 1, SetAt: time.Now().Add(-time.Hour)}
	fresh := expired
	fresh.SetAt = fresh.SetAt.Add(time.Hour)
	manual := expired
	manual.Source = LocalBootSourceManual
	for _, replacement := range []LocalBootMark{fresh, manual} {
		if err := store.SetLocalBootMark(t.Context(), expired); err != nil {
			t.Fatal(err)
		}
		if err := store.SetLocalBootMark(t.Context(), replacement); err != nil {
			t.Fatal(err)
		}
		if deleted, err := store.DeleteLocalBootChoiceIfUnchanged(t.Context(), expired); err != nil || deleted {
			t.Fatalf("delete expired snapshot: deleted=%v err=%v", deleted, err)
		}
		if got, found, err := store.GetLocalBootMark(t.Context(), mac); err != nil || !found || got != replacement {
			t.Fatalf("replacement lost: got %+v found=%v err=%v", got, found, err)
		}
	}
}

func TestAfterInstallManagerChoiceAction(t *testing.T) {
	m := NewAfterInstallManager("")
	if err := m.Update(AfterInstallPolicy{
		ServerMode:   AfterInstallServerPause,
		PauseSeconds: 3,
		Installations: map[int64]AfterInstallInstallationPolicy{
			1: {ID: 1, Title: "Strelec", IsService: true, Server: AfterInstallInherit},
			2: {ID: 2, Title: "Win11", Server: AfterInstallInherit},
			3: {ID: 3, Title: "Lab", Server: AfterInstallOff},
			4: {ID: 4, Title: "Ubu", Server: AfterInstallOn},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if got, ok := m.ServerMarksOnChoice(1); !ok || got != "keep" {
		t.Fatalf("service WinPE: got %q, %v; want keep", got, ok)
	}
	if got, ok := m.ServerMarksOnChoice(2); !ok || got != "set" {
		t.Fatalf("OS inherit under pause: got %q, %v; want set", got, ok)
	}
	if got, ok := m.ServerMarksOnChoice(3); !ok || got != "clear" {
		t.Fatalf("OS explicit off: got %q, %v; want clear", got, ok)
	}

	// Under global menu: inherit clears, explicit on still sets, service still keeps.
	if err := m.Update(AfterInstallPolicy{
		ServerMode:   AfterInstallServerMenu,
		PauseSeconds: 3,
		Installations: map[int64]AfterInstallInstallationPolicy{
			1: {ID: 1, Title: "Strelec", IsService: true, Server: AfterInstallInherit},
			2: {ID: 2, Title: "Win11", Server: AfterInstallInherit},
			4: {ID: 4, Title: "Ubu", Server: AfterInstallOn},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if got, ok := m.ServerMarksOnChoice(1); !ok || got != "keep" {
		t.Fatalf("service under menu: got %q, %v; want keep", got, ok)
	}
	if got, ok := m.ServerMarksOnChoice(2); !ok || got != "clear" {
		t.Fatalf("OS inherit under menu: got %q, %v; want clear", got, ok)
	}
	if got, ok := m.ServerMarksOnChoice(4); !ok || got != "set" {
		t.Fatalf("OS explicit on under menu: got %q, %v; want set", got, ok)
	}
}

func TestAfterInstallPolicyPersistenceAndControlAPI(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "after-install.json")
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAfterInstall(NewAfterInstallManager(policyPath))
	pub.SetLocalBootStore(NewMemoryLocalBootStore())
	h := ControlHandler(pub, nil, nil)

	// PUT /after-install/policy
	payload := AfterInstallPolicy{
		ServerMode:             AfterInstallServerDisk,
		PauseSeconds:           6,
		LocalBootWindowMinutes: 120,
		ClientUEFIFirst:        true,
		Installations: map[int64]AfterInstallInstallationPolicy{
			7: {ID: 7, Title: "Ubuntu 24.04", Server: AfterInstallOn, Client: AfterInstallOff},
		},
	}
	raw, _ := json.Marshal(payload)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/after-install/policy", bytes.NewReader(raw)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT policy status = %d: %s", rec.Code, rec.Body.String())
	}

	// Reload from disk to verify atomic persistence.
	reloaded := NewAfterInstallManager(policyPath)
	got := reloaded.Current()
	if got.ServerMode != AfterInstallServerDisk || got.PauseSeconds != 6 || got.LocalBootWindowMinutes != 120 || !got.ClientUEFIFirst {
		t.Fatalf("reloaded policy mismatch: %+v", got)
	}
	if got.ClientUEFIFirstFor(7) {
		t.Fatalf("expected installation 7 client override off to beat global true")
	}
	if !got.ClientUEFIFirstFor(99) {
		t.Fatalf("expected unknown installation to inherit global client true")
	}

	// PUT /after-install/marks/{mac} with invalid MAC -> 400
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/after-install/marks/not-a-mac", bytes.NewBufferString(`{"source":"manual","set_by":"admin"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid MAC status = %d, want 400", rec.Code)
	}

	// PUT /after-install/marks/{mac} valid
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/after-install/marks/52:54:00:AA:BB:CC", bytes.NewBufferString(`{"source":"manual","set_by":"admin"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT mark status = %d: %s", rec.Code, rec.Body.String())
	}

	// GET /after-install/marks
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/after-install/marks", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET marks status = %d", rec.Code)
	}
	var marks []LocalBootMark
	if err := json.NewDecoder(rec.Body).Decode(&marks); err != nil {
		t.Fatal(err)
	}
	if len(marks) != 1 || marks[0].MAC != "52:54:00:aa:bb:cc" || marks[0].Source != LocalBootSourceManual || marks[0].SetBy != "admin" || marks[0].SetAt.IsZero() {
		t.Fatalf("unexpected marks: %+v", marks)
	}
	if time.Since(marks[0].SetAt) > time.Minute {
		t.Fatalf("unexpected SetAt: %v", marks[0].SetAt)
	}

	// DELETE /after-install/marks/{mac}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/after-install/marks/52:54:00:aa:bb:cc", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE mark status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/after-install/marks", nil))
	marks = nil
	_ = json.NewDecoder(rec.Body).Decode(&marks)
	if len(marks) != 0 {
		t.Fatalf("expected 0 marks after delete, got %+v", marks)
	}
}
