package control

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/drivers"
)

func TestMakeSortCol(t *testing.T) {
	// Inactive column with default asc
	q := url.Values{"q": []string{"dell"}}
	col1 := MakeSortCol("/installations", "used", "desc", "title", "Название", "asc", q)
	if col1.Active {
		t.Errorf("expected inactive col, got active")
	}
	if col1.Desc {
		t.Errorf("expected Desc=false for default asc")
	}
	if col1.Link != "/installations?dir=asc&q=dell&sort=title" {
		t.Errorf("unexpected link: %s", col1.Link)
	}

	// Active column with current dir asc -> next is desc
	col2 := MakeSortCol("/installations", "title", "asc", "title", "Название", "asc", q)
	if !col2.Active {
		t.Errorf("expected active col")
	}
	if col2.Desc {
		t.Errorf("expected current Desc=false")
	}
	if col2.Link != "/installations?dir=desc&q=dell&sort=title" {
		t.Errorf("unexpected link: %s", col2.Link)
	}

	// Active column with current dir desc -> next is asc
	col3 := MakeSortCol("/installations", "title", "desc", "title", "Название", "asc", q)
	if !col3.Active {
		t.Errorf("expected active col")
	}
	if !col3.Desc {
		t.Errorf("expected current Desc=true")
	}
	if col3.Link != "/installations?dir=asc&q=dell&sort=title" {
		t.Errorf("unexpected link: %s", col3.Link)
	}

	// Inactive column with default desc (e.g. used count)
	col4 := MakeSortCol("/installations", "title", "asc", "used", "Выбирали", "desc", q)
	if col4.Active {
		t.Errorf("expected inactive col")
	}
	if !col4.Desc {
		t.Errorf("expected default Desc=true")
	}
	if col4.Link != "/installations?dir=desc&q=dell&sort=used" {
		t.Errorf("unexpected link: %s", col4.Link)
	}
}

func TestCompareHelpers(t *testing.T) {
	// Strings
	if compareStrings("Alpha", "Beta", false) >= 0 {
		t.Errorf("expected Alpha < Beta")
	}
	if compareStrings("Alpha", "Beta", true) <= 0 {
		t.Errorf("expected Alpha > Beta when desc")
	}
	if compareStrings("", "Alpha", false) <= 0 {
		t.Errorf("expected empty string last")
	}
	if compareStrings("Beta", "", false) >= 0 {
		t.Errorf("expected non-empty before empty")
	}

	// Ints
	if compareInts(10, 20, false) >= 0 {
		t.Errorf("expected 10 < 20")
	}
	if compareInts(10, 20, true) <= 0 {
		t.Errorf("expected 10 > 20 when desc")
	}

	// Int64s
	if compareInt64s(100, 200, false) >= 0 {
		t.Errorf("expected 100 < 200")
	}
	if compareInt64s(100, 200, true) <= 0 {
		t.Errorf("expected 100 > 200 when desc")
	}

	// Times
	now := time.Now()
	later := now.Add(time.Hour)
	if compareTimes(now, later, false) >= 0 {
		t.Errorf("expected now < later")
	}
	if compareTimes(now, later, true) <= 0 {
		t.Errorf("expected now > later when desc")
	}
	if compareTimes(time.Time{}, now, false) <= 0 {
		t.Errorf("expected zero time last")
	}
}

func TestDriversAndSoftwareTableSortAndAlignment(t *testing.T) {
	t1 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	// 1. WinPE DriverPackages sorting
	pkgs := []DriverPackage{
		{SHA256: "bbbb", Title: "Zeta", Inventory: drivers.Inventory{Files: []drivers.File{{Path: "a.sys", Size: 100}}}, CreatedAt: t1},
		{SHA256: "aaaa", Title: "Alpha", Inventory: drivers.Inventory{Files: []drivers.File{{Path: "b.sys", Size: 500}}}, CreatedAt: t2},
	}
	usage := driverUsage{
		Available: true,
		Packages:  map[string][]int64{"bbbb": {1, 2}, "aaaa": {3}},
		Configs:   map[int64][]driverUse{1: {{ID: 10, Title: "Win11"}}},
	}
	pkgEdited := map[string]ResourceEdit{
		"bbbb": {At: t2, Actor: "admin"},
		"aaaa": {At: t1, Actor: "admin"},
	}
	sortDriverPackages(pkgs, usage, pkgEdited, "package", "asc")
	if pkgs[0].Title != "Alpha" {
		t.Fatalf("pkg package asc: got %q", pkgs[0].Title)
	}
	sortDriverPackages(pkgs, usage, pkgEdited, "configs", "desc")
	if pkgs[0].SHA256 != "bbbb" {
		t.Fatalf("pkg configs desc: got %q", pkgs[0].SHA256)
	}
	sortDriverPackages(pkgs, usage, pkgEdited, "size", "desc")
	if pkgs[0].SHA256 != "aaaa" {
		t.Fatalf("pkg size desc: got %q", pkgs[0].SHA256)
	}
	sortDriverPackages(pkgs, usage, pkgEdited, "updated", "desc")
	if pkgs[0].SHA256 != "bbbb" {
		t.Fatalf("pkg updated desc: got %q", pkgs[0].SHA256)
	}

	// 2. WinPE DriverConfigs sorting by drivers
	cfgs := []DriverConfig{
		{ID: 1, Title: "C1", PackageINFs: []agent.SelectedINF{{INFPath: "vioscsi.inf", PackageSHA256: "bbbb"}}},
		{ID: 2, Title: "C2", PackageINFs: []agent.SelectedINF{{INFPath: "netkvm.inf", PackageSHA256: "aaaa"}}},
	}
	sortDriverConfigs(cfgs, usage, "drivers", "asc")
	if cfgs[0].ID != 2 {
		t.Fatalf("cfg drivers asc: got ID=%d", cfgs[0].ID)
	}

	// 3. OSDriverPacks sorting
	osPacks := []OSDriverPack{
		{ID: 1, Slug: "pack_b", Title: "Zeta", ModelPatterns: []string{"ThinkPad*"}, SizeBytes: 200, SourceKind: "web", CreatedAt: t1, Enabled: true},
		{ID: 2, Slug: "pack_a", Title: "Alpha", IsCommon: true, SizeBytes: 900, SourceKind: "smb", CreatedAt: t2, Enabled: true},
	}
	osUsage := map[int64]OSDriverPackUsage{
		1: {Manual: []OSDriverUseRef{{ID: 1, Title: "W1"}, {ID: 2, Title: "W2"}}},
		2: {Auto: []OSDriverUseRef{{ID: 3, Title: "W3"}}},
	}
	osEdited := map[int64]ResourceEdit{1: {At: t2}, 2: {At: t1}}
	osStats := map[string]OSDriverPackStatView{
		"pack_b": {AppliedCount: 3, LastAppliedAt: &t1},
		"pack_a": {AppliedCount: 12, OKCount: 10, ErrorCount: 2, LastAppliedAt: &t2},
	}
	sortOSDriverPacks(osPacks, osUsage, osStats, osEdited, "package", "asc")
	if osPacks[0].ID != 2 {
		t.Fatalf("os package asc: got ID=%d", osPacks[0].ID)
	}
	sortOSDriverPacks(osPacks, osUsage, osStats, osEdited, "uses", "desc")
	if osPacks[0].ID != 1 {
		t.Fatalf("os uses desc: got ID=%d", osPacks[0].ID)
	}
	sortOSDriverPacks(osPacks, osUsage, osStats, osEdited, "applied", "desc")
	if osPacks[0].ID != 2 {
		t.Fatalf("os applied desc: got ID=%d", osPacks[0].ID)
	}
	sortOSDriverPacks(osPacks, osUsage, osStats, osEdited, "models", "asc")
	if osPacks[0].ID != 2 {
		t.Fatalf("os models asc: got ID=%d", osPacks[0].ID)
	}

	// 4. Software rows sorting
	swRows := []softwareRow{
		{ID: 1, Name: "Zebra", TargetOS: "ubuntu", ActionMode: "install", Usages: []softwareUsageRef{{ID: 1}, {ID: 2}}, CreatedAt: t1, UpdatedAt: &t2},
		{ID: 2, Name: "Alpha", TargetOS: "windows", ActionMode: "copy", Usages: nil, CreatedAt: t2, UpdatedAt: &t1},
	}
	sortSoftwareRows(swRows, "name", "asc")
	if swRows[0].ID != 2 {
		t.Fatalf("sw name asc: got ID=%d", swRows[0].ID)
	}
	sortSoftwareRows(swRows, "uses", "desc")
	if swRows[0].ID != 1 {
		t.Fatalf("sw uses desc: got ID=%d", swRows[0].ID)
	}
	sortSoftwareRows(swRows, "os", "asc")
	if swRows[0].ID != 1 {
		t.Fatalf("sw os asc: got ID=%d", swRows[0].ID)
	}

	// 5. Render WinPE drivers tab: check pkg_sort links, drivers sort, and left-aligned Где используется
	recWinPE := httptest.NewRecorder()
	render(recWinPE, "drivers", pageData{
		Info:           requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers"},
		ActiveTab:      "winpe",
		DriverPackages: pkgs,
		DriverConfigs:  cfgs,
		DriverUsage:    usage,
	})
	winpeHTML := recWinPE.Body.String()
	for _, want := range []string{
		`pkg_sort=package`,
		`pkg_sort=size`,
		`pkg_sort=configs`,
		`pkg_sort=sha`,
		`pkg_sort=created`,
		`pkg_sort=updated`,
		`sort=drivers`,
		`<th><a href="/drivers?dir=desc&amp;sort=uses">Где используется</a></th>`,
		`<td id="driver-usage-1">`,
	} {
		if !strings.Contains(winpeHTML, want) {
			t.Fatalf("winpe drivers HTML missing %q", want)
		}
	}
	if strings.Contains(winpeHTML, `<td id="driver-usage-1" class="col-mid">`) {
		t.Fatalf("winpe driver-usage cell should be left-aligned, not col-mid")
	}

	// 6. Render OS drivers tab: check sort links preserve tab=os
	recOS := httptest.NewRecorder()
	render(recOS, "drivers", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers"},
		ActiveTab:     "os",
		OSDriverPacks: osPacks,
		OSDriverUsage: osUsage,
	})
	osHTML := recOS.Body.String()
	for _, want := range []string{
		`href="/drivers?dir=asc&amp;sort=package&amp;tab=os"`,
		`href="/drivers?dir=asc&amp;sort=models&amp;tab=os"`,
		`href="/drivers?dir=desc&amp;sort=size&amp;tab=os"`,
		`href="/drivers?dir=asc&amp;sort=source&amp;tab=os"`,
		`href="/drivers?dir=desc&amp;sort=uses&amp;tab=os"`,
		`href="/drivers?dir=desc&amp;sort=created&amp;tab=os"`,
		`href="/drivers?dir=desc&amp;sort=updated&amp;tab=os"`,
	} {
		if !strings.Contains(osHTML, want) {
			t.Fatalf("os drivers HTML missing %q", want)
		}
	}

	// 7. Render Software page: check sort links preserve show & q
	recSW := httptest.NewRecorder()
	render(recSW, "software", pageData{
		Info:     requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/software"},
		Tab:      "windows",
		Query:    "7z",
		Software: &softwarePageData{Show: "windows", Query: "7z", Rows: swRows},
	})
	swHTML := recSW.Body.String()
	for _, want := range []string{
		`href="/software?dir=asc&amp;q=7z&amp;show=windows&amp;sort=name"`,
		`href="/software?dir=asc&amp;q=7z&amp;show=windows&amp;sort=os"`,
		`href="/software?dir=asc&amp;q=7z&amp;show=windows&amp;sort=action"`,
		`href="/software?dir=desc&amp;q=7z&amp;show=windows&amp;sort=uses"`,
		`href="/software?dir=desc&amp;q=7z&amp;show=windows&amp;sort=created"`,
		`href="/software?dir=desc&amp;q=7z&amp;show=windows&amp;sort=updated"`,
	} {
		if !strings.Contains(swHTML, want) {
			t.Fatalf("software HTML missing %q", want)
		}
	}
}

func TestUsersTableSort(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	pol := PasswordPolicy{MaxAgeDays: 90, WarnDays: 7, TOTPPolicy: TOTPPolicyAdmins}
	baseUsers := func() []User {
		return []User{
			{ID: 1, Username: "zoe", AuthSource: AuthSourceKeycloak, Role: "observer", Enabled: false, FSAccessMode: "none"},
			{ID: 2, Username: "bob", AuthSource: AuthSourceLocal, Role: "operator", Enabled: true, PasswordPolicyMode: PasswordModeNever, PasswordChangedAt: now.AddDate(0, 0, -10), TOTPEnabled: false, FSAccessMode: "ro"},
			{ID: 3, Username: "alice", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, PasswordPolicyMode: PasswordModePolicy, PasswordChangedAt: now.AddDate(0, 0, -100), TOTPEnabled: false, FSAccessMode: "rw"},
			{ID: 4, Username: "carol", AuthSource: AuthSourceLDAP, Role: "admin", Enabled: true, FSAccessMode: "none"},
			{ID: 5, Username: "dave", AuthSource: AuthSourceLocal, Role: "observer", Enabled: false, PasswordPolicyMode: PasswordModeNever, PasswordChangedAt: now.AddDate(0, 0, -30), TOTPEnabled: true, FSAccessMode: "none"},
		}
	}

	// username asc / desc
	u := baseUsers()
	sortUsers(u, pol, now, "username", "asc")
	if u[0].Username != "alice" || u[len(u)-1].Username != "zoe" {
		t.Fatalf("username asc: got first=%q last=%q", u[0].Username, u[len(u)-1].Username)
	}
	sortUsers(u, pol, now, "username", "desc")
	if u[0].Username != "zoe" || u[len(u)-1].Username != "alice" {
		t.Fatalf("username desc: got first=%q last=%q", u[0].Username, u[len(u)-1].Username)
	}

	// source asc: local -> ldap -> keycloak
	u = baseUsers()
	sortUsers(u, pol, now, "source", "asc")
	if u[0].AuthSource != AuthSourceLocal || u[3].AuthSource != AuthSourceLDAP || u[4].AuthSource != AuthSourceKeycloak {
		t.Fatalf("source asc: got %v, %v, %v", u[0].AuthSource, u[3].AuthSource, u[4].AuthSource)
	}

	// role asc: admin -> operator -> observer
	u = baseUsers()
	sortUsers(u, pol, now, "role", "asc")
	if u[0].Role != "admin" || u[1].Role != "admin" || u[2].Role != "operator" || u[3].Role != "observer" {
		t.Fatalf("role asc: got %q %q %q %q", u[0].Role, u[1].Role, u[2].Role, u[3].Role)
	}

	// status desc: enabled first, then disabled
	u = baseUsers()
	sortUsers(u, pol, now, "status", "desc")
	if !u[0].Enabled || !u[2].Enabled || u[3].Enabled || u[4].Enabled {
		t.Fatalf("status desc: unexpected order %+v", u)
	}

	// password asc: expired (alice) -> never older (dave) -> never newer (bob) -> external (carol, zoe)
	u = baseUsers()
	sortUsers(u, pol, now, "password", "asc")
	if u[0].Username != "alice" || u[1].Username != "dave" || u[2].Username != "bob" {
		t.Fatalf("password asc: got %q, %q, %q", u[0].Username, u[1].Username, u[2].Username)
	}

	// totp desc: enabled (dave) -> required (alice, local admin) -> off (bob) -> external (carol, zoe)
	u = baseUsers()
	sortUsers(u, pol, now, "totp", "desc")
	if u[0].Username != "dave" || u[1].Username != "alice" || u[2].Username != "bob" {
		t.Fatalf("totp desc: got %q, %q, %q", u[0].Username, u[1].Username, u[2].Username)
	}

	// fs desc: rw (alice) -> ro (bob) -> none
	u = baseUsers()
	sortUsers(u, pol, now, "fs", "desc")
	if u[0].Username != "alice" || u[1].Username != "bob" {
		t.Fatalf("fs desc: got %q, %q", u[0].Username, u[1].Username)
	}

	// Render /users template and verify sortable header links and aria-sort
	rec := httptest.NewRecorder()
	render(rec, "users", pageData{
		Info:           requestContext{User: User{ID: 3, Username: "alice", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/users"},
		Users:          baseUsers(),
		PasswordPolicy: pol,
		NowTime:        now,
		Query:          "adm",
		Sort:           "role",
		Dir:            "asc",
	})
	html := rec.Body.String()
	for _, want := range []string{
		`href="/users?dir=asc&amp;q=adm&amp;sort=username"`,
		`href="/users?dir=asc&amp;q=adm&amp;sort=source"`,
		`<th aria-sort="ascending"><a href="/users?dir=desc&amp;q=adm&amp;sort=role" class="sorted">Роль ↑</a></th>`,
		`href="/users?dir=desc&amp;q=adm&amp;sort=status"`,
		`href="/users?dir=asc&amp;q=adm&amp;sort=password"`,
		`href="/users?dir=desc&amp;q=adm&amp;sort=totp"`,
		`href="/users?dir=desc&amp;q=adm&amp;sort=fs"`,
		`id="user-search" type="search" value="adm"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("users HTML missing %q", want)
		}
	}
}
