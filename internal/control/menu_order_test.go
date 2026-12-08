package control

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMenuOrderSavesNewOrder(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{Title: "oh my boot_", Label: "Diagnostics", Message: "Ready", Items: []MenuDraftItem{{InstallationID: 1017, Title: "A"}, {InstallationID: 2031, Title: "B"}, {InstallationID: 3001, Title: "C", Folder: "Lab"}}}
	s, published := draftServer(t, store)
	res := menuPost(t, s, "/menu/order", url.Values{"key": {"install_3001", "install_1017", "install_2031"}})
	got := []string{}
	for _, item := range store.draft.Items {
		got = append(got, menuDraftItemKey(item)+"|"+item.Title+"|"+item.Folder)
	}
	if res.Code != http.StatusSeeOther || strings.Join(got, ",") != "install_3001|C|Lab,install_1017|A|,install_2031|B|" || len(*published) != 0 {
		t.Fatalf("status=%d order=%v body=%s", res.Code, got, res.Body.String())
	}
}

func TestMenuOrderRejectsDifferentItems(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{Title: "oh my boot_", Label: "Diagnostics", Message: "Ready", Items: []MenuDraftItem{{InstallationID: 1017}, {InstallationID: 2031}}}
	s, _ := draftServer(t, store)
	for _, keys := range [][]string{{"install_1017"}, {"install_1017", "install_1017"}, {"install_1017", "install_3001"}} {
		res := menuPost(t, s, "/menu/order", url.Values{"key": keys})
		if res.Code < 400 || menuDraftItemKey(store.draft.Items[0]) != "install_1017" {
			t.Fatalf("%v accepted: %d", keys, res.Code)
		}
	}
}

func TestMenuStructureIsDraggableAndInspectorEdits(t *testing.T) {
	body := renderPage("menu", samplePageData(langRU))
	for _, want := range []string{`id="menu-items"`, `data-key="install_1002" data-parent="folder_1"`, `class="drag-handle"`, `/assets/menu-order.js`, `action="/menu/items/install_1002/title"`, `name="title" value="Windows 11"`, `name="folder"`, `action="/menu/items/install_1002/move"`, `class="screen-row selected"`, "!! WIPES DISK", `<small class="mono">install_2003</small>`} {
		if !strings.Contains(body, want) {
			t.Fatalf("menu lacks %q: %s", want, body)
		}
	}
	if strings.Contains(body, `data-key="diagnostics"`) {
		t.Fatal("built-in items must not be draggable")
	}
}

func TestObserverMenuRowsAreReadOnly(t *testing.T) {
	data := samplePageData(langRU)
	data.Info.User.Role = "observer"
	body := renderPage("menu", data)
	if strings.Contains(body, "drag-handle") || strings.Contains(body, `name="title"`) || strings.Contains(body, "/move") {
		t.Fatalf("observer can edit: %s", body)
	}
}

func TestRestoreFromMenuPageStaysOnMenu(t *testing.T) {
	store := newDraftStore(t, "operator", []MenuDraftItem{{InstallationID: 1017, Title: "Windows 11"}})
	store.draft = &MenuDraft{Title: "oh my boot_", Label: "Diagnostics", Message: "Ready"}
	s, _ := draftServer(t, store)
	body := libraryGet(t, s, "/menu")
	if !strings.Contains(body, `action="/menu/items/install_1017/restore"`) {
		t.Fatalf("restore form missing: %s", body)
	}
	res := menuPost(t, s, "/menu/items/install_1017/restore", url.Values{})
	if res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/menu?") || len(store.draft.Items) != 1 {
		t.Fatalf("status=%d location=%q draft=%+v", res.Code, res.Header().Get("Location"), store.draft)
	}
}

func TestMenuOrderUpdatesFoldersAndOrderAtomically(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{
		Title: "oh my boot_", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{
			{InstallationID: 1017, Title: "Win11", Folder: "Windows/Workstations"},
			{InstallationID: 2031, Title: "Ubuntu", Folder: "Linux"},
			{InstallationID: 3001, Title: "Strelec", Folder: ""},
		},
	}
	s, published := draftServer(t, store)
	res := menuPost(t, s, "/menu/order", url.Values{
		"key":    {"install_2031", "install_3001", "install_1017"},
		"folder": {"", "Linux", "Windows"},
	})
	var got []string
	for _, item := range store.draft.Items {
		got = append(got, menuDraftItemKey(item)+"|"+item.Title+"|"+item.Folder)
	}
	want := "install_2031|Ubuntu|,install_3001|Strelec|Linux,install_1017|Win11|Windows"
	if res.Code != http.StatusSeeOther || strings.Join(got, ",") != want || len(*published) != 0 {
		t.Fatalf("status=%d got=%v want=%s body=%s", res.Code, got, want, res.Body.String())
	}
}

func TestMenuOrderRejectsInvalidFolders(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{
		Title: "oh my boot_", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{
			{InstallationID: 1017, Title: "A", Folder: "Windows"},
			{InstallationID: 2031, Title: "B", Folder: "Linux"},
		},
	}
	s, _ := draftServer(t, store)
	cases := []struct {
		name    string
		folders []string
	}{
		{name: "length mismatch", folders: []string{"Windows"}},
		{name: "non-ascii", folders: []string{"Каталог", "Linux"}},
		{name: "dotdot", folders: []string{"Windows/../Linux", "Linux"}},
		{name: "too deep", folders: []string{"A/B/C/D/E/F", "Linux"}},
	}
	for _, tc := range cases {
		res := menuPost(t, s, "/menu/order", url.Values{
			"key":    {"install_2031", "install_1017"},
			"folder": tc.folders,
		})
		if res.Code < 400 {
			t.Fatalf("%s: expected 4xx, got %d", tc.name, res.Code)
		}
		if store.draft.Items[0].InstallationID != 1017 || store.draft.Items[0].Folder != "Windows" {
			t.Fatalf("%s: draft mutated on error: %+v", tc.name, store.draft.Items)
		}
	}
}

func TestMenuItemMoveUpDownAmongSameFolderSiblings(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{
		Title: "oh my boot_", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{
			{InstallationID: 1001, Title: "Win1", Folder: "Windows"},
			{InstallationID: 2001, Title: "Ubu1", Folder: "Linux"},
			{InstallationID: 1002, Title: "Win2", Folder: "Windows"},
			{InstallationID: 3001, Title: "Root1", Folder: ""},
		},
	}
	s, _ := draftServer(t, store)

	// Moving Win2 up must swap with Win1 (skipping Ubu1 in Linux).
	res := menuPost(t, s, "/menu/items/install_1002/move", url.Values{"dir": {"up"}})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("up status=%d body=%s", res.Code, res.Body.String())
	}
	if store.draft.Items[0].InstallationID != 1002 || store.draft.Items[1].InstallationID != 2001 || store.draft.Items[2].InstallationID != 1001 {
		t.Fatalf("after up: %+v", store.draft.Items)
	}

	// Moving Win2 up again at the top of Windows must be a no-op.
	res = menuPost(t, s, "/menu/items/install_1002/move", url.Values{"dir": {"up"}})
	if res.Code != http.StatusSeeOther || store.draft.Items[0].InstallationID != 1002 {
		t.Fatalf("second up: status=%d items=%+v", res.Code, store.draft.Items)
	}

	// Moving Win2 down swaps back with Win1 (skipping Ubu1).
	res = menuPost(t, s, "/menu/items/install_1002/move", url.Values{"dir": {"down"}})
	if res.Code != http.StatusSeeOther || store.draft.Items[0].InstallationID != 1001 || store.draft.Items[2].InstallationID != 1002 {
		t.Fatalf("down: status=%d items=%+v", res.Code, store.draft.Items)
	}
}

func TestMenuItemMoveParentMovesOneLevelUpAndToRoot(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{
		Title: "oh my boot_", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{
			{InstallationID: 1001, Title: "Win11", Folder: "Windows/Workstations"},
		},
	}
	s, _ := draftServer(t, store)

	res := menuPost(t, s, "/menu/items/install_1001/move", url.Values{"dir": {"parent"}})
	if res.Code != http.StatusSeeOther || store.draft.Items[0].Folder != "Windows" {
		t.Fatalf("first parent move: status=%d folder=%q", res.Code, store.draft.Items[0].Folder)
	}

	res = menuPost(t, s, "/menu/items/install_1001/move", url.Values{"dir": {"parent"}})
	if res.Code != http.StatusSeeOther || store.draft.Items[0].Folder != "" {
		t.Fatalf("second parent move: status=%d folder=%q", res.Code, store.draft.Items[0].Folder)
	}

	// Already in root: remains empty without error.
	res = menuPost(t, s, "/menu/items/install_1001/move", url.Values{"dir": {"parent"}})
	if res.Code != http.StatusSeeOther || store.draft.Items[0].Folder != "" {
		t.Fatalf("root parent move: status=%d folder=%q", res.Code, store.draft.Items[0].Folder)
	}
}

func TestMenuPageFolderQueryAndNavigationControls(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.profiles = []WindowsProfile{
		{ID: 1, WindowsProfileSource: WindowsProfileSource{Title: "Win11", Folder: "Windows/Workstations"}, State: "ready", InstallFile: "install.wim"},
		{ID: 2, WindowsProfileSource: WindowsProfileSource{Title: "Win10", Folder: "Windows/Workstations"}, State: "ready", InstallFile: "install.wim"},
		{ID: 3, WindowsProfileSource: WindowsProfileSource{Title: "Linux1", Folder: "Linux"}, State: "ready", InstallFile: "install.wim"},
	}
	store.draft = &MenuDraft{
		Title: "oh my boot_", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{
			{InstallationID: 1001, Title: "Win11", Folder: "Windows/Workstations"},
			{InstallationID: 1003, Title: "Linux1", Folder: "Linux"},
			{InstallationID: 1002, Title: "Win10", Folder: "Windows/Workstations"},
		},
	}
	s, _ := draftServer(t, store)

	// GET /menu?folder=Windows/Workstations opens that folder screen with breadcrumbs, up button, root node and folder handles.
	body := libraryGet(t, s, "/menu?folder=Windows/Workstations")
	for _, want := range []string{
		`data-drop-root="1"`,
		`data-folder-path="Windows"`,
		`data-folder-path="Windows/Workstations"`,
		`data-parent-folder="Windows/Workstations"`,
		`class="screen-nav"`,
		`class="breadcrumbs"`,
		`Workstations</a></li>`,
		`На уровень выше</a>`,
		`oh my boot_ / Windows / Workstations`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("GET /menu?folder=Windows/Workstations missing %q", want)
		}
	}

	// Selecting item in Windows/Workstations shows folder-scoped position (1 / 2) and parent move button.
	itemBody := libraryGet(t, s, "/menu?item=install_1001")
	for _, want := range []string{
		`пункт 1 / 2`,
		`name="dir" value="parent"`,
		`↑ В «Windows»`,
	} {
		if !strings.Contains(itemBody, want) {
			t.Fatalf("GET /menu?item=install_1001 missing %q", want)
		}
	}
}

func TestMenuItemsRemoveBatchRemovesSelectedAndResetsDefault(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{
		Title:                 "oh my boot_",
		Label:                 "Diagnostics",
		Message:               "Ready",
		DefaultInstallationID: 2031,
		Items: []MenuDraftItem{
			{InstallationID: 1017, Title: "Win11", Folder: "Windows/Tests"},
			{InstallationID: 2031, Title: "Win10", Folder: "Windows/Tests"},
			{InstallationID: 3001, Title: "Ubuntu", Folder: "Linux"},
		},
	}
	s, published := draftServer(t, store)
	res := menuPost(t, s, "/menu/items/remove-batch", url.Values{
		"key": {"install_1017", "install_2031"},
	})
	if res.Code != http.StatusSeeOther || !strings.HasPrefix(res.Header().Get("Location"), "/menu?message=") {
		t.Fatalf("status=%d location=%q body=%s", res.Code, res.Header().Get("Location"), res.Body.String())
	}
	if len(*published) != 0 {
		t.Fatalf("batch remove must edit draft only, published=%d", len(*published))
	}
	if store.draft.DefaultInstallationID != 0 {
		t.Fatalf("default installation must reset to 0, got %d", store.draft.DefaultInstallationID)
	}
	if len(store.draft.Items) != 1 || store.draft.Items[0].InstallationID != 3001 {
		t.Fatalf("unexpected remaining items: %+v", store.draft.Items)
	}
}

func TestMenuItemsRemoveBatchRejectsEmptyAndUnknownKeys(t *testing.T) {
	store := newDraftStore(t, "operator", nil)
	store.draft = &MenuDraft{
		Title: "oh my boot_", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{{InstallationID: 1017, Title: "A"}},
	}
	s, _ := draftServer(t, store)
	for _, vals := range []url.Values{
		{},
		{"key": {""}},
		{"key": {"install_9999"}},
	} {
		res := menuPost(t, s, "/menu/items/remove-batch", vals)
		if res.Code < 400 || len(store.draft.Items) != 1 {
			t.Fatalf("vals=%v status=%d items=%+v", vals, res.Code, store.draft.Items)
		}
	}
}

func TestMenuItemsRemoveBatchForbiddenForObserver(t *testing.T) {
	store := newDraftStore(t, "observer", nil)
	store.draft = &MenuDraft{
		Title: "oh my boot_", Label: "Diagnostics", Message: "Ready",
		Items: []MenuDraftItem{{InstallationID: 1017, Title: "A"}},
	}
	s, _ := draftServer(t, store)
	res := menuPost(t, s, "/menu/items/remove-batch", url.Values{"key": {"install_1017"}})
	if res.Code != http.StatusForbidden || len(store.draft.Items) != 1 {
		t.Fatalf("observer status=%d items=%+v", res.Code, store.draft.Items)
	}
}

func TestMenuTreeRendersMultiSelectControlsForEditorOnly(t *testing.T) {
	ruBody := renderPage("menu", samplePageData(langRU))
	for _, want := range []string{
		`data-menu-select-enter`,
		`data-menu-select-bar`,
		`action="/menu/items/remove-batch"`,
		`data-tree-check-item="install_1002"`,
		`data-tree-check-folder="`,
	} {
		if !strings.Contains(ruBody, want) {
			t.Fatalf("RU menu missing %q", want)
		}
	}

	enBody := renderPage("menu", samplePageData(langEN))
	for _, want := range []string{`>Choose</button>`, `Remove from menu`, `Select item`} {
		if !strings.Contains(enBody, want) {
			t.Fatalf("EN menu missing %q", want)
		}
	}

	obsData := samplePageData(langRU)
	obsData.Info.User.Role = "observer"
	obsBody := renderPage("menu", obsData)
	for _, forbidden := range []string{`data-menu-select-enter`, `data-menu-select-bar`, `data-tree-check-item`, `remove-batch`} {
		if strings.Contains(obsBody, forbidden) {
			t.Fatalf("observer menu must not contain %q", forbidden)
		}
	}
}
