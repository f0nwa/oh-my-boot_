package control

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omb/internal/boot"
)

func TestMachinesSeenSeparatesTwoMachinesSharingOneMAC(t *testing.T) {
	sharedMAC := "00:e0:4c:68:01:2a"
	uuidA := "4c4c4544-0031-4210-8053-b1c04f323331"
	uuidB := "4c4c4544-0032-4210-8053-b2c04f323332"
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	events := []boot.Event{
		{
			Kind: "hello", MAC: sharedMAC, At: t0, RemoteAddr: "192.0.2.11:1234",
			MachineKey: "uuid:" + uuidA,
			Path:       "/boot/hello?manufacturer=Dell&product=Latitude+5440&serial=SN-A1&uuid=" + uuidA + "&platform=efi&mac=" + sharedMAC,
		},
		{
			Kind: "hello", MAC: sharedMAC, At: t0.Add(5 * time.Minute), RemoteAddr: "192.0.2.12:1235",
			MachineKey: "uuid:" + uuidB,
			Path:       "/boot/hello?manufacturer=Lenovo&product=ThinkPad+T14&serial=SN-B2&uuid=" + uuidB + "&platform=efi&mac=" + sharedMAC,
		},
	}

	seen := machinesSeen(nil, events)
	if len(seen) != 2 {
		t.Fatalf("expected 2 separate machines for shared MAC, got %d: %+v", len(seen), seen)
	}
	byKey := map[string]MachineSeen{}
	for _, item := range seen {
		byKey[item.MachineKey] = item
	}
	if a, ok := byKey["uuid:"+uuidA]; !ok || a.Serial != "SN-A1" || a.MAC != sharedMAC {
		t.Fatalf("machine A = %+v, ok=%v", a, ok)
	}
	if b, ok := byKey["uuid:"+uuidB]; !ok || b.Serial != "SN-B2" || b.MAC != sharedMAC {
		t.Fatalf("machine B = %+v, ok=%v", b, ok)
	}
}

func TestSharedAndMultiMACUIAndByMACRedirect(t *testing.T) {
	sharedMAC := "00:e0:4c:68:01:2a"
	secondMAC := "a4:bb:6d:10:20:30"
	uuidA := "4c4c4544-0031-4210-8053-b1c04f323331"
	uuidB := "4c4c4544-0032-4210-8053-b2c04f323332"
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	store := &bookStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
		nextID:        2,
		machines: map[string]MachineInfo{
			"uuid:" + uuidA: {
				ID: 1, MachineKey: "uuid:" + uuidA, MAC: sharedMAC,
				FirstSeen: t0, LastSeen: t0.Add(10 * time.Minute), LastIP: "192.0.2.11",
				Name: "Ноутбук-А", Manufacturer: "Dell", Product: "Latitude 5440", Serial: "SN-A1", UUID: uuidA,
				MACs: []MachineMAC{
					{MAC: sharedMAC, FirstSeen: t0, LastSeen: t0.Add(10 * time.Minute)},
					{MAC: secondMAC, FirstSeen: t0.Add(-24 * time.Hour), LastSeen: t0.Add(-2 * time.Hour)},
				},
			},
			"uuid:" + uuidB: {
				ID: 2, MachineKey: "uuid:" + uuidB, MAC: sharedMAC,
				FirstSeen: t0, LastSeen: t0.Add(20 * time.Minute), LastIP: "192.0.2.12",
				Name: "Ноутбук-Б", Manufacturer: "Lenovo", Product: "ThinkPad T14", Serial: "SN-B2", UUID: uuidB,
				MACs: []MachineMAC{
					{MAC: sharedMAC, FirstSeen: t0, LastSeen: t0.Add(20 * time.Minute)},
				},
			},
		},
	}
	s := &Server{Store: store}

	// 1. /machines renders both machines with "общий MAC" chip and machine A with "+1 MAC".
	listPage := libraryGet(t, s, "/machines")
	for _, want := range []string{
		"Ноутбук-А",
		"Ноутбук-Б",
		"общий MAC",
		"+1 MAC",
		`href="/events/machines/1"`,
		`href="/events/machines/2"`,
	} {
		if !strings.Contains(listPage, want) {
			t.Fatalf("/machines missing %q", want)
		}
	}

	// 2. Machine A card shows MACs section, shared warning, and peer link to machine B.
	cardPage := libraryGet(t, s, "/events/machines/1")
	for _, want := range []string{
		"MAC-адреса",
		secondMAC,
		"mac-shared-note",
		`href="/events/machines/2"`,
		"Ноутбук-Б",
	} {
		if !strings.Contains(cardPage, want) {
			t.Fatalf("/events/machines/1 missing %q", want)
		}
	}

	// 3. /events/machines/by-mac redirects to /machines?q=<mac> when MAC is shared.
	reqShared := httptest.NewRequest(http.MethodGet, "/events/machines/by-mac?mac="+sharedMAC, nil)
	reqShared.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	resShared := httptest.NewRecorder()
	s.Handler().ServeHTTP(resShared, reqShared)
	if resShared.Code != http.StatusSeeOther || !strings.HasPrefix(resShared.Header().Get("Location"), "/machines?q=") {
		t.Fatalf("by-mac shared: status=%d loc=%q", resShared.Code, resShared.Header().Get("Location"))
	}

	// 4. /events/machines/by-mac redirects directly to /events/machines/1 for unique secondary MAC.
	reqUnique := httptest.NewRequest(http.MethodGet, "/events/machines/by-mac?mac="+secondMAC, nil)
	reqUnique.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	resUnique := httptest.NewRecorder()
	s.Handler().ServeHTTP(resUnique, reqUnique)
	if resUnique.Code != http.StatusSeeOther || resUnique.Header().Get("Location") != "/events/machines/1" {
		t.Fatalf("by-mac unique secondary: status=%d loc=%q", resUnique.Code, resUnique.Header().Get("Location"))
	}

	// 5. Global search finds machine A by its secondary MAC.
	searchPage := libraryGet(t, s, "/search?q="+secondMAC)
	if !strings.Contains(searchPage, "Ноутбук-А") || !strings.Contains(searchPage, `/events/machines/1`) {
		t.Fatalf("search by secondary MAC did not return machine A: %s", searchPage)
	}
}

func TestCSVImportRequiresUUIDForSharedMAC(t *testing.T) {
	sharedMAC := "00:e0:4c:68:01:2a"
	uuidA := "4c4c4544-0031-4210-8053-b1c04f323331"
	uuidB := "4c4c4544-0032-4210-8053-b2c04f323332"
	book := []MachineInfo{
		{ID: 1, MachineKey: "uuid:" + uuidA, MAC: sharedMAC, UUID: uuidA, Name: "Old-A"},
		{ID: 2, MachineKey: "uuid:" + uuidB, MAC: sharedMAC, UUID: uuidB, Name: "Old-B"},
	}

	// Without UUID: ambiguous shared MAC must become a row error.
	parsed, err := parseMachineCSV([]byte("MAC;Имя\n" + sharedMAC + ";New-A\n"))
	if err != nil {
		t.Fatal(err)
	}
	plan := planMachineImport(parsed, book)
	if len(plan.Items) != 0 || len(plan.Errors) != 1 || !strings.Contains(plan.Errors[0].Text, "общий MAC") {
		t.Fatalf("expected shared MAC error without UUID, got plan=%+v", plan)
	}

	// With UUID: matches exact machine ID.
	parsedWithUUID, err := parseMachineCSV([]byte("MAC;UUID;Имя\n" + sharedMAC + ";" + uuidB + ";New-B\n"))
	if err != nil {
		t.Fatal(err)
	}
	planWithUUID := planMachineImport(parsedWithUUID, book)
	if len(planWithUUID.Errors) != 0 || len(planWithUUID.Items) != 1 || planWithUUID.Items[0].MachineID != 2 || planWithUUID.Items[0].Edit.Name != "New-B" {
		t.Fatalf("expected UUID match to machine ID 2, got plan=%+v", planWithUUID)
	}
}
