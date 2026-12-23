package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestResolveInstallationSoftwareItems_OrderAndDedupe(t *testing.T) {
	pkgs := map[int64]SoftwarePackage{
		1: {ID: 1, Slug: "ca", Name: "Root CA"},
		2: {ID: 2, Slug: "7zip", Name: "7-Zip"},
		3: {ID: 3, Slug: "chrome", Name: "Chrome"},
		4: {ID: 4, Slug: "1c", Name: "1C"},
		5: {ID: 5, Slug: "zabbix", Name: "Zabbix"},
	}
	bundles := map[int64]SoftwareBundle{
		10: {ID: 10, Name: "Base", TargetOS: SoftwareOSWindows, PackageIDs: []int64{1, 2, 3}},
		20: {ID: 20, Name: "Accounting", TargetOS: SoftwareOSWindows, PackageIDs: []int64{2, 4}},
	}
	items := []InstallationSoftwareItem{
		{Kind: InstallationSoftwareKindBundle, BundleID: 10},
		{Kind: InstallationSoftwareKindPackage, PackageID: 5},
		{Kind: InstallationSoftwareKindBundle, BundleID: 20},
		{Kind: InstallationSoftwareKindPackage, PackageID: 3},
	}
	got := ResolveInstallationSoftwareItems(items, bundles, pkgs)
	want := []int64{1, 2, 3, 5, 4}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveInstallationSoftwareItems() = %v, want %v", got, want)
	}
}

func TestSoftwareBundleAllowsPackageOS(t *testing.T) {
	cases := []struct {
		bundleOS, pkgOS string
		want            bool
	}{
		{SoftwareOSWindows, SoftwareOSWindows, true},
		{SoftwareOSWindows, SoftwareOSAny, true},
		{SoftwareOSWindows, SoftwareOSUbuntu, false},
		{SoftwareOSUbuntu, SoftwareOSUbuntu, true},
		{SoftwareOSUbuntu, SoftwareOSAny, true},
		{SoftwareOSUbuntu, SoftwareOSWindows, false},
		{SoftwareOSAny, SoftwareOSAny, true},
		{SoftwareOSAny, SoftwareOSWindows, false},
		{SoftwareOSAny, SoftwareOSUbuntu, false},
	}
	for _, tc := range cases {
		if got := SoftwareBundleAllowsPackageOS(tc.bundleOS, tc.pkgOS); got != tc.want {
			t.Errorf("SoftwareBundleAllowsPackageOS(%q, %q) = %v, want %v", tc.bundleOS, tc.pkgOS, got, tc.want)
		}
	}
}

func TestParseInstallationSoftwareItemTokens(t *testing.T) {
	got := ParseInstallationSoftwareItemTokens([]string{"bundle:2", "package:5", "bundle:2", "7", "package:5", "bad"})
	want := []InstallationSoftwareItem{
		{Kind: InstallationSoftwareKindBundle, BundleID: 2},
		{Kind: InstallationSoftwareKindPackage, PackageID: 5},
		{Kind: InstallationSoftwareKindPackage, PackageID: 7},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseInstallationSoftwareItemTokens() = %+v, want %+v", got, want)
	}
}

type softwareBundleTestStore struct {
	*newInstallStore
	pkgs    map[int64]SoftwarePackage
	bundles map[int64]SoftwareBundle
	nextBID int64
	items   map[int64][]InstallationSoftwareItem
	audits  []string
}

func newSoftwareBundleTestStore() *softwareBundleTestStore {
	return &softwareBundleTestStore{
		newInstallStore: &newInstallStore{},
		pkgs: map[int64]SoftwarePackage{
			1: {ID: 1, Slug: "7zip", Name: "7-Zip", TargetOS: SoftwareOSWindows, ActionMode: "install", ExecContext: "system", InstallCommand: "7z.exe /S", TotalBytes: 1024, CreatedAt: time.Now()},
			2: {ID: 2, Slug: "chrome", Name: "Chrome", TargetOS: SoftwareOSWindows, ActionMode: "install", ExecContext: "system", InstallCommand: "chrome.msi /qn", TotalBytes: 2048, CreatedAt: time.Now()},
			3: {ID: 3, Slug: "docker", Name: "Docker", TargetOS: SoftwareOSUbuntu, ActionMode: "install", ExecContext: "system", InstallCommand: "bash install.sh", TotalBytes: 4096, CreatedAt: time.Now()},
		},
		bundles: map[int64]SoftwareBundle{},
		nextBID: 10,
		items:   map[int64][]InstallationSoftwareItem{},
	}
}

func (s *softwareBundleTestStore) Installations(context.Context) ([]Installation, error) {
	return append([]Installation(nil), s.newInstallStore.installations...), nil
}
func (s *softwareBundleTestStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	s.audits = append(s.audits, action+":"+result+":"+detail)
	return nil
}
func (s *softwareBundleTestStore) ListSoftwarePackages(context.Context) ([]SoftwarePackage, error) {
	var out []SoftwarePackage
	for _, p := range s.pkgs {
		out = append(out, p)
	}
	return out, nil
}
func (s *softwareBundleTestStore) GetSoftwarePackage(_ context.Context, id int64) (SoftwarePackage, bool, error) {
	p, ok := s.pkgs[id]
	return p, ok, nil
}
func (s *softwareBundleTestStore) GetSoftwarePackageBySlug(_ context.Context, slug string) (SoftwarePackage, bool, error) {
	for _, p := range s.pkgs {
		if p.Slug == slug {
			return p, true, nil
		}
	}
	return SoftwarePackage{}, false, nil
}
func (s *softwareBundleTestStore) CreateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	return p, nil
}
func (s *softwareBundleTestStore) UpdateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	s.pkgs[p.ID] = p
	return p, nil
}
func (s *softwareBundleTestStore) UpdateSoftwarePackageFiles(context.Context, int64, []SoftwarePackageFile, int64, string) (SoftwarePackage, error) {
	return SoftwarePackage{}, nil
}
func (s *softwareBundleTestStore) DeleteSoftwarePackage(_ context.Context, id int64) error {
	delete(s.pkgs, id)
	return nil
}
func (s *softwareBundleTestStore) ListSoftwareBundles(context.Context) ([]SoftwareBundle, error) {
	var out []SoftwareBundle
	for _, b := range s.bundles {
		out = append(out, b)
	}
	return out, nil
}
func (s *softwareBundleTestStore) GetSoftwareBundle(_ context.Context, id int64) (SoftwareBundle, bool, error) {
	b, ok := s.bundles[id]
	return b, ok, nil
}
func (s *softwareBundleTestStore) CreateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	s.nextBID++
	b.ID = s.nextBID
	b.CreatedAt = time.Now()
	s.bundles[b.ID] = b
	return b, nil
}
func (s *softwareBundleTestStore) UpdateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	now := time.Now()
	b.UpdatedAt = &now
	s.bundles[b.ID] = b
	return b, nil
}
func (s *softwareBundleTestStore) DeleteSoftwareBundle(_ context.Context, id int64) error {
	delete(s.bundles, id)
	return nil
}
func (s *softwareBundleTestStore) ListInstallationSoftwareItems(_ context.Context, instID int64) ([]InstallationSoftwareItem, error) {
	return append([]InstallationSoftwareItem(nil), s.items[instID]...), nil
}
func (s *softwareBundleTestStore) ListAllInstallationSoftwareItems(context.Context) (map[int64][]InstallationSoftwareItem, error) {
	return s.items, nil
}
func (s *softwareBundleTestStore) SetInstallationSoftwareItems(_ context.Context, instID int64, items []InstallationSoftwareItem) error {
	s.items[instID] = append([]InstallationSoftwareItem(nil), items...)
	return nil
}

func TestSoftwareBundlesHTTP_CRUDAndProtection(t *testing.T) {
	st := newSoftwareBundleTestStore()
	st.newInstallStore.installations = []Installation{{ID: 5, Title: "Win11 Office", BootProfileID: 1}}
	srv := &Server{Store: st}

	// 1. Create bundle with incompatible package (Ubuntu pkg in Windows bundle) -> rejected.
	formBad := url.Values{
		"name":       {"Office"},
		"target_os":  {"windows"},
		"package_id": {"1", "3"},
	}
	req := newScriptRevTestRequest(http.MethodPost, "/software-bundles/create", "operator", formBad)
	rec := httptest.NewRecorder()
	srv.softwareBundleCreate(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("expected redirect with error for incompatible OS, got %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	if len(st.bundles) != 0 {
		t.Fatalf("bundle must not be created on OS mismatch")
	}

	// 2. Create valid Windows bundle.
	formOK := url.Values{
		"name":        {"Base Office"},
		"target_os":   {"windows"},
		"description": {"Standard apps"},
		"package_id":  {"2", "1"},
	}
	req = newScriptRevTestRequest(http.MethodPost, "/software-bundles/create", "operator", formOK)
	rec = httptest.NewRecorder()
	srv.softwareBundleCreate(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "tab=bundles&msg=") {
		t.Fatalf("expected create success redirect, got %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	if len(st.bundles) != 1 {
		t.Fatalf("expected 1 bundle, got %d", len(st.bundles))
	}
	var bid int64
	for id, b := range st.bundles {
		bid = id
		if !reflect.DeepEqual(b.PackageIDs, []int64{2, 1}) {
			t.Fatalf("expected package order [2 1], got %v", b.PackageIDs)
		}
	}

	// 3. Deleting package #1 while inside bundle -> blocked.
	req = newScriptRevTestRequest(http.MethodPost, "/software/1/delete", "admin", nil)
	req.SetPathValue("id", "1")
	rec = httptest.NewRecorder()
	srv.softwareDelete(rec, req)
	if _, exists := st.pkgs[1]; !exists {
		t.Fatal("package #1 must not be deleted while included in a bundle")
	}

	// 4. Changing package #1 OS to ubuntu while inside Windows bundle -> blocked.
	formOS := url.Values{
		"name":            {"7-Zip"},
		"target_os":       {"ubuntu"},
		"action_mode":     {"install"},
		"exec_context":    {"system"},
		"install_command": {"7z.exe /S"},
	}
	req = newScriptRevTestRequest(http.MethodPost, "/software/1/update", "operator", formOS)
	req.SetPathValue("id", "1")
	rec = httptest.NewRecorder()
	srv.softwareUpdate(rec, req)
	if st.pkgs[1].TargetOS != SoftwareOSWindows {
		t.Fatalf("package #1 OS must not change to ubuntu while inside Windows bundle")
	}

	// 5. Bind bundle to installation #5 -> deleting bundle blocked.
	st.items[5] = []InstallationSoftwareItem{{Kind: InstallationSoftwareKindBundle, BundleID: bid}}
	req = newScriptRevTestRequest(http.MethodPost, "/software-bundles/11/delete", "admin", nil)
	req.SetPathValue("id", "11")
	rec = httptest.NewRecorder()
	srv.softwareBundleDelete(rec, req)
	if _, exists := st.bundles[bid]; !exists {
		t.Fatal("bundle must not be deleted while bound to an installation")
	}

	// 6. Unbind bundle -> deleting bundle succeeds.
	delete(st.items, 5)
	req = newScriptRevTestRequest(http.MethodPost, "/software-bundles/11/delete", "admin", nil)
	req.SetPathValue("id", "11")
	rec = httptest.NewRecorder()
	srv.softwareBundleDelete(rec, req)
	if _, exists := st.bundles[bid]; exists {
		t.Fatal("unbound bundle should be deleted")
	}
}
