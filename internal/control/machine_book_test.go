package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
)

type bookStore struct {
	authOnlyStore
	machines map[string]MachineInfo
	nextID   int64
	audits   []string
}

func (b *bookStore) ensureID(m *MachineInfo) {
	if m.ID <= 0 {
		b.nextID++
		m.ID = b.nextID
	}
}

func (b *bookStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	b.audits = append(b.audits, action+" "+result+" "+detail)
	return nil
}

func (b *bookStore) Machines(context.Context) ([]MachineInfo, error) {
	var out []MachineInfo
	for k, m := range b.machines {
		if m.ID <= 0 {
			b.ensureID(&m)
			b.machines[k] = m
		}
		out = append(out, m)
	}
	return out, nil
}

func (b *bookStore) SeeMachines(_ context.Context, seen []MachineSeen) error {
	for _, s := range seen {
		key := s.effectiveKey()
		m, ok := b.machines[key]
		if !ok {
			m, ok = b.machines[s.MAC]
		}
		if !ok {
			m = MachineInfo{MachineKey: key, MAC: s.MAC, FirstSeen: s.At}
			b.ensureID(&m)
		}
		m.MachineKey = key
		m.MAC = s.MAC
		m.LastSeen, m.LastIP, m.Firmware, m.Manual = s.At, s.IP, s.Firmware, false
		if !s.DetectedAt.IsZero() && (m.DetectedAt == nil || s.DetectedAt.After(*m.DetectedAt)) {
			at := s.DetectedAt
			m.Manufacturer, m.Product, m.Serial, m.UUID, m.DetectedAt = s.Manufacturer, s.Product, s.Serial, s.UUID, &at
		}
		delete(b.machines, s.MAC)
		b.machines[key] = m
	}
	return nil
}

func (b *bookStore) EditMachine(_ context.Context, id int64, e MachineEdit) error {
	for k, m := range b.machines {
		if m.ID == id {
			m.Name, m.Note, m.ManufacturerOverride, m.ProductOverride = e.Name, e.Note, e.Manufacturer, e.Product
			b.machines[k] = m
			return nil
		}
	}
	return nil
}

func (b *bookStore) AddMachine(_ context.Context, mac string, e MachineEdit) (bool, error) {
	for _, m := range b.machines {
		if m.MAC == mac {
			return false, nil
		}
	}
	now := time.Now()
	m := MachineInfo{MachineKey: "mac:" + mac, MAC: mac, FirstSeen: now, LastSeen: now, Manual: true, Name: e.Name, Note: e.Note, ManufacturerOverride: e.Manufacturer, ProductOverride: e.Product}
	b.ensureID(&m)
	b.machines[m.MachineKey] = m
	return true, nil
}

func (b *bookStore) ApplyMachineImport(ctx context.Context, items []machineImportChange) error {
	for _, it := range items {
		if it.Add {
			_, _ = b.AddMachine(ctx, it.MAC, it.Edit)
			continue
		}
		_ = b.EditMachine(ctx, it.MachineID, it.Edit)
	}
	return nil
}

func (b *bookStore) DeleteMachine(_ context.Context, id int64) error {
	for k, m := range b.machines {
		if m.ID == id {
			delete(b.machines, k)
			return nil
		}
	}
	return nil
}

func helloEvent(mac string, at time.Time, query string) boot.Event {
	return boot.Event{Kind: "hello", MAC: mac, At: at, RemoteAddr: "10.30.0.17:1", Path: "/boot/hello?" + query}
}

func TestHelloReportsFillTheBookButAreNotBootSteps(t *testing.T) {
	t0 := time.Date(2026, 10, 23, 15, 0, 0, 0, time.UTC)
	mac := "bc:24:11:52:02:37"
	events := []boot.Event{
		{At: t0, Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.17:1", Path: "/boot/menu.ipxe"},
		helloEvent(mac, t0.Add(time.Second), "manufacturer=To+Be+Filled+By+O.E.M.&product=QEMU+Standard+PC&serial=&uuid=00000000-0000-0000-0000-000000000000"),
		helloEvent(mac, t0.Add(time.Minute), "manufacturer=Dell+Inc.&product=OptiPlex+7090&serial=7XK2JQ3"),
	}
	rows := machineRows(events, nil, nil)
	if len(rows) != 1 || rows[0].Stage != "menu" {
		t.Fatalf("a hello report counted as a boot step: %+v", rows)
	}
	seen := machinesSeen(rows, events)
	if len(seen) != 1 || seen[0].Manufacturer != "Dell Inc." || seen[0].Product != "OptiPlex 7090" || seen[0].Serial != "7XK2JQ3" || !seen[0].DetectedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("seen=%+v", seen)
	}
	if _, product, version, _, _, uuid, _ := helloDetails(events[1]); product != "QEMU Standard PC" || version != "" || uuid != "" {
		t.Fatalf("placeholders kept: %q %q %q", product, version, uuid)
	}
	if _, product, version, bios, _, _, ok := helloDetails(helloEvent(mac, t0, "manufacturer=LENOVO&product=21HM002CRT&version=ThinkPad+T14+Gen+4&bios=N3XET55W+(1.30)")); !ok || product != "21HM002CRT" || version != "ThinkPad T14 Gen 4" || bios != "N3XET55W (1.30)" {
		t.Fatalf("lenovo version/bios parse failed: %q %q %q %v", product, version, bios, ok)
	}
	info := MachineInfo{MAC: mac, Manufacturer: "Dell Inc.", Product: "OptiPlex 7090"}
	if got := machineLabel(&info, mac); got != "Dell Inc. OptiPlex 7090" {
		t.Fatalf("label=%q", got)
	}
	info.ProductOverride = "OptiPlex 7090 (бухгалтерия)"
	if got := machineLabel(&info, mac); got != "Dell Inc. OptiPlex 7090 (бухгалтерия)" {
		t.Fatalf("override label=%q", got)
	}
	if got := machineLabel(nil, mac); got != "Proxmox Server Solutions GmbH" {
		t.Fatalf("nic label=%q", got)
	}
	// The cache writes a machine again only when something moved.
	var cache machineBookCache
	if changed := cache.changed(seen); len(changed) != 1 {
		t.Fatal("new machine not written")
	}
	cache.remember(seen)
	if changed := cache.changed(seen); len(changed) != 0 {
		t.Fatal("unchanged machine written again")
	}
}

func TestMachinePageNamesAndEditsAMachine(t *testing.T) {
	mac := "bc:24:11:52:02:37"
	store := &bookStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "operator", Enabled: true}}, machines: map[string]MachineInfo{
		mac: {ID: 7, MachineKey: "mac:" + mac, MAC: mac, FirstSeen: time.Now().Add(-time.Hour), LastSeen: time.Now(), Manufacturer: "QEMU", Product: "Standard PC (Q35 + ICH9, 2009)", Serial: "SN1"},
	}}
	s := &Server{Store: store}
	page := libraryGet(t, s, "/events/machines/7")
	for _, want := range []string{"Standard PC (Q35 &#43; ICH9, 2009)", "SN1", "Proxmox Server Solutions GmbH", `data-edit-url="/events/machines/7/edit"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %q: %s", want, page)
		}
	}
	if strings.Contains(page, "/delete") {
		t.Fatal("operator sees delete")
	}
	res := menuPost(t, s, "/events/machines/7/edit", url.Values{"name": {"test-vm-17"}, "product": {"Lab VM"}, "note": {"стенд"}})
	if res.Code != http.StatusSeeOther || store.machines[mac].Name != "test-vm-17" || store.machines[mac].Model() != "Lab VM" {
		t.Fatalf("edit: %d %+v", res.Code, store.machines[mac])
	}
	if page := libraryGet(t, s, "/events/machines/7"); !strings.Contains(page, `><span>test-vm-17</span>`) {
		t.Fatalf("named page: %s", page)
	}
	// Inline AJAX edit returns JSON with updated effective and BIOS fields.
	form := url.Values{"name": {"test-vm-18"}, "manufacturer": {"Proxmox"}, "product": {""}, "note": {"новая заметка"}}
	req := accountRequest(http.MethodPost, "/events/machines/7/edit", form)
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("inline JSON edit: status=%d body=%s", w.Code, w.Body.String())
	}
	var payload machineEditJSONResponse
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode JSON edit: %v", err)
	}
	if !payload.OK || payload.Name != "test-vm-18" || payload.Maker != "Proxmox" || payload.Manufacturer != "QEMU" || payload.Model != "Standard PC (Q35 + ICH9, 2009)" || payload.ProductOverride != "" || payload.Note != "новая заметка" {
		t.Fatalf("unexpected JSON edit payload: %+v", payload)
	}
	if res := menuPost(t, s, "/events/machines/7/edit", url.Values{"name": {strings.Repeat("x", 81)}}); res.Code != http.StatusBadRequest {
		t.Fatalf("long name: %d", res.Code)
	}
	if res := menuPost(t, s, "/events/machines/7/delete", url.Values{}); res.Code != http.StatusForbidden {
		t.Fatalf("operator delete: %d", res.Code)
	}
	store.user.Role = "admin"
	if res := menuPost(t, s, "/events/machines/7/delete", url.Values{}); res.Code != http.StatusSeeOther || len(store.machines) != 0 {
		t.Fatalf("admin delete: %d", res.Code)
	}
}

func (b *bookStore) SetMachineNetworkDriver(_ context.Context, mac, driver string) error {
	m := b.machines[mac]
	m.NetworkDriver = driver
	b.machines[mac] = m
	return nil
}

func TestMachinesSeenCapturesOSHostnameAndFallbackSerial(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	mac := "bc:24:11:52:02:60"
	events := []boot.Event{
		{At: t0, Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.160:1", Path: "/boot/menu.ipxe"},
		helloEvent(mac, t0.Add(time.Second), "manufacturer=Dell+Inc.&product=Latitude+5440&serial=To+Be+Filled+By+O.E.M."),
		{At: t0.Add(15 * time.Minute), Kind: "install_complete", MAC: mac, RemoteAddr: "10.30.0.160:2", Path: "/boot/install-report?installation=3&os=windows&host=DESKTOP-5440&serial=7XK2JQ3", Status: 200},
	}
	rows := machineRows(events, nil, nil)
	seen := machinesSeen(rows, events)
	if len(seen) != 1 {
		t.Fatalf("seen=%+v", seen)
	}
	if seen[0].OSHostname != "DESKTOP-5440" || seen[0].OSHostnameOS != "windows" || !seen[0].OSHostnameAt.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("unexpected os hostname in seen: %+v", seen[0])
	}
	if seen[0].Serial != "7XK2JQ3" {
		t.Fatalf("expected fallback serial from install_complete, got %q", seen[0].Serial)
	}

	// Combined 1B display in /machines:
	// - Without operator Name: OSHostname is primary link, MAC on second line.
	// - With operator Name: Name is primary link, "MAC · OSHostname" on second line.
	macNamed := "bc:24:11:52:02:61"
	osAt := t0.Add(15 * time.Minute)
	store := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		machines: map[string]MachineInfo{
			mac:      {ID: 1, MachineKey: "mac:" + mac, MAC: mac, FirstSeen: t0, LastSeen: osAt, Serial: "7XK2JQ3", OSHostname: "DESKTOP-5440", OSHostnameOS: "windows", OSHostnameAt: &osAt},
			macNamed: {ID: 2, MachineKey: "mac:" + macNamed, MAC: macNamed, FirstSeen: t0, LastSeen: osAt, Name: "БУХ-ПК-07", Serial: "PF4A91K2", OSHostname: "NB-DEV-042", OSHostnameOS: "ubuntu", OSHostnameAt: &osAt},
		},
	}
	s := &Server{Store: store}
	page := libraryGet(t, s, "/machines")
	for _, want := range []string{
		`href="/events/machines/1" class="mono">DESKTOP-5440</a><br><small class="mono muted">` + mac + `</small>`,
		`href="/events/machines/2" class="machine-name-accent">БУХ-ПК-07</a><br><small class="mono muted">` + macNamed + ` · NB-DEV-042</small>`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("/machines missing combined 1B markup %q", want)
		}
	}
	// Search by OSHostname finds the machine.
	filtered := libraryGet(t, s, "/machines?q=DESKTOP-5440")
	if !strings.Contains(filtered, mac) || strings.Contains(filtered, macNamed) {
		t.Fatalf("search by OSHostname failed: %s", filtered)
	}
}
