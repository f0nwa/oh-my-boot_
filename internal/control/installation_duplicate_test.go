package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"omb/internal/agent"
	"omb/internal/drivers"
	"omb/internal/images"
)

func TestComposeDuplicateTitle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"Windows 11 Pro", "Windows 11 Pro (copy)"},
		{"  Ubuntu 24.04  ", "Ubuntu 24.04 (copy)"},
		{strings.Repeat("A", 80), strings.Repeat("A", 73) + " (copy)"},
		{strings.Repeat("B", 73), strings.Repeat("B", 73) + " (copy)"},
		{strings.Repeat("C", 74), strings.Repeat("C", 73) + " (copy)"},
	}
	for _, tc := range cases {
		got := composeDuplicateTitle(tc.in)
		if got != tc.want {
			t.Errorf("composeDuplicateTitle(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got != "" && (!safeMenuText(got, 80) || !isASCII(got)) {
			t.Errorf("composeDuplicateTitle(%q) = %q failed menu text validation", tc.in, got)
		}
	}
}

func newDuplicateServerWithRole(t *testing.T, role string) (*Server, *newInstallStore) {
	t.Helper()
	base := newDraftStore(t, role, nil)
	base.profiles = append(base.profiles, WindowsProfile{
		ID: 1,
		WindowsProfileSource: WindowsProfileSource{
			StorageID:   7,
			StorageRoot: "/mnt/omb-smb/key7",
			Path:        "win10.iso",
			Size:        12,
			Modified:    base.profiles[0].Modified,
			Title:       "Windows 10 x64",
		},
		State:       "ready",
		InstallFile: "install.wim",
	})
	pkgSHA := strings.Repeat("a", 64)
	base.configs = append(base.configs, DriverConfig{
		ID:        30,
		ProfileID: 1,
		AnswerID:  31,
		Title:     "Windows 10 Corp",
		Folder:    "Windows",
		State:     "ready",
		PackageINFs: []agent.SelectedINF{
			{PackageSHA256: pkgSHA, INFPath: "NetKVM/netkvm.inf"},
		},
	})
	store := &newInstallStore{
		draftStore: base,
		packages: []DriverPackage{{
			SHA256: pkgSHA,
			Title:  "VirtIO",
			Inventory: drivers.Inventory{INFs: []drivers.INF{
				{Path: "NetKVM/netkvm.inf", Architecture: "amd64"},
				{Path: "vioscsi/vioscsi.inf", Architecture: "amd64"},
			}},
		}},
		bootProfiles: []BootProfile{
			{ID: 50, Kind: BootProfileWindowsISO, WindowsProfileID: 1, Title: "Windows 10 x64"},
			{ID: 51, Kind: BootProfileWindowsISO, WindowsProfileID: 17, Title: "Windows 11"},
			{ID: 52, Kind: BootProfileUbuntuBuiltin, Title: "Ubuntu Desktop"},
		},
		installations: []Installation{
			{
				ID:                 5,
				BootProfileID:      50,
				DriverConfigID:     30,
				Title:              "Windows 10 Corp",
				Folder:             "Windows",
				AfterInstallServer: "on",
				AfterInstallClient: "off",
			},
		},
	}
	s, _ := draftServer(t, store.draftStore)
	s.Store = store
	for _, p := range store.profiles {
		s.Images.(*fakeImagesAPI).catalog.Images = append(s.Images.(*fakeImagesAPI).catalog.Images, images.Image{
			StorageID: p.StorageID, Path: p.Path, Size: p.Size, Modified: p.Modified, Present: true,
		})
	}
	s.UbuntuReadiness = HTTPUbuntuReadiness{BaseURL: ubuntuBootResources(t, "")}
	t.Cleanup(func() { waitQueues(t, s) })
	return s, store
}

func authedGet(t *testing.T, s *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, accountRequest(http.MethodGet, target, nil))
	return rec
}

func TestInstallationDuplicatePagePrefillsAndUnlocksSource(t *testing.T) {
	s, _ := newDuplicateServerWithRole(t, "operator")
	pkgSHA := strings.Repeat("a", 64)

	rec := authedGet(t, s, "/installations/new?from=5")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /installations/new?from=5: status %d, body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	for _, want := range []string{
		`class="copy-banner"`,
		`Windows 10 Corp`,
		`href="/installations/5/edit"`,
		`action="/installations"`,
		`value="Windows 10 Corp (copy)"`,
		`value="Windows"`,
		`value="` + pkgSHA + `:NetKVM/netkvm.inf" checked`,
		`name="answer_id" value="31"`,
		`name="after_install_server" value="on" checked`,
		`name="after_install_client" value="off" checked`,
		`id="install-submit-menu"`,
		`из исходной загрузки`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("duplicate page missing %q", want)
		}
	}

	// Step 1 radios must NOT be disabled in duplicate mode.
	idx := strings.Index(body, `name="boot_profile_id" value="51"`)
	if idx < 0 {
		t.Fatalf("expected second boot profile radio 51 in form")
	}
	end := idx + 320
	if end > len(body) {
		end = len(body)
	}
	if strings.Contains(body[idx:end], " disabled") {
		t.Errorf("second boot_profile_id radio should not be disabled in duplicate mode: %s", body[idx:end])
	}

	// Invalid and missing `from` query parameter.
	for _, tc := range []struct {
		target string
		code   int
	}{
		{"/installations/new?from=999999", http.StatusNotFound},
		{"/installations/new?from=abc", http.StatusBadRequest},
		{"/installations/new?from=-1", http.StatusBadRequest},
	} {
		w := authedGet(t, s, tc.target)
		if w.Code != tc.code {
			t.Errorf("GET %s: got %d, want %d", tc.target, w.Code, tc.code)
		}
	}
}

func TestInstallationDuplicateEntryPointsAndPermissions(t *testing.T) {
	for _, role := range []string{"operator", "admin"} {
		t.Run(role, func(t *testing.T) {
			s, _ := newDuplicateServerWithRole(t, role)

			recList := authedGet(t, s, "/installations")
			if recList.Code != http.StatusOK {
				t.Fatalf("GET /installations (%s): %d", role, recList.Code)
			}
			if !strings.Contains(recList.Body.String(), `href="/installations/new?from=5"`) {
				t.Errorf("/installations (%s) missing duplicate link", role)
			}

			recEdit := authedGet(t, s, "/installations/5/edit")
			if recEdit.Code != http.StatusOK {
				t.Fatalf("GET /installations/5/edit (%s): %d", role, recEdit.Code)
			}
			if !strings.Contains(recEdit.Body.String(), `href="/installations/new?from=5"`) {
				t.Errorf("/installations/5/edit (%s) missing duplicate link", role)
			}
		})
	}

	// Observer must not see duplicate links or access /installations/new?from=5.
	sObs, _ := newDuplicateServerWithRole(t, "observer")
	recList := authedGet(t, sObs, "/installations")
	if strings.Contains(recList.Body.String(), `/installations/new?from=`) {
		t.Errorf("observer /installations should not expose duplicate link")
	}

	recDup := authedGet(t, sObs, "/installations/new?from=5")
	if recDup.Code != http.StatusForbidden {
		t.Errorf("observer GET /installations/new?from=5: got %d, want 403", recDup.Code)
	}
}

func TestWIMModeSwitchButtonResetsGlobalMarginAndMinHeight(t *testing.T) {
	cssBytes, err := templateFS.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	want := ".wim-mode-btn{height:28px;min-height:0;margin:0;"
	if !strings.Contains(string(cssBytes), want) {
		t.Fatalf("style.css missing %q (global button margin-top/min-height would break .wim-mode-switch)", want)
	}
}

func TestInstallationFormEmptyWIMCatalogsRenderEmptyArrayNotNull(t *testing.T) {
	s, _ := newDuplicateServerWithRole(t, "operator")
	for _, target := range []string{"/installations/new", "/installations/new?from=5"} {
		rec := authedGet(t, s, target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", target, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, `data-boot-images="null"`) {
			t.Errorf("GET %s rendered data-boot-images=\"null\"; expected []", target)
		}
		if strings.Contains(body, `data-install-images="null"`) {
			t.Errorf("GET %s rendered data-install-images=\"null\"; expected []", target)
		}
		if !strings.Contains(body, `data-boot-images="[]"`) {
			t.Errorf("GET %s missing data-boot-images=\"[]\"", target)
		}
		if !strings.Contains(body, `data-install-images="[]"`) {
			t.Errorf("GET %s missing data-install-images=\"[]\"", target)
		}
	}
	if !strings.Contains(string(installationFormJS), "val === null || val === undefined ? fallback : val") {
		t.Errorf("installation_form.js parseJSON must treat JSON null as fallback")
	}
}

type duplicateSoftwareStore struct {
	*newInstallStore
	packages []SoftwarePackage
	bundles  []SoftwareBundle
	bindings map[int64][]InstallationSoftwareItem
}

func (s *duplicateSoftwareStore) ListSoftwarePackages(context.Context) ([]SoftwarePackage, error) {
	return s.packages, nil
}
func (s *duplicateSoftwareStore) GetSoftwarePackage(_ context.Context, id int64) (SoftwarePackage, bool, error) {
	for _, p := range s.packages {
		if p.ID == id {
			return p, true, nil
		}
	}
	return SoftwarePackage{}, false, nil
}
func (s *duplicateSoftwareStore) GetSoftwarePackageBySlug(context.Context, string) (SoftwarePackage, bool, error) {
	return SoftwarePackage{}, false, nil
}
func (s *duplicateSoftwareStore) CreateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	return p, nil
}
func (s *duplicateSoftwareStore) UpdateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	return p, nil
}
func (s *duplicateSoftwareStore) UpdateSoftwarePackageFiles(context.Context, int64, []SoftwarePackageFile, int64, string) (SoftwarePackage, error) {
	return SoftwarePackage{}, nil
}
func (s *duplicateSoftwareStore) DeleteSoftwarePackage(context.Context, int64) error { return nil }
func (s *duplicateSoftwareStore) ListSoftwareBundles(context.Context) ([]SoftwareBundle, error) {
	return s.bundles, nil
}
func (s *duplicateSoftwareStore) GetSoftwareBundle(_ context.Context, id int64) (SoftwareBundle, bool, error) {
	for _, b := range s.bundles {
		if b.ID == id {
			return b, true, nil
		}
	}
	return SoftwareBundle{}, false, nil
}
func (s *duplicateSoftwareStore) CreateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	return b, nil
}
func (s *duplicateSoftwareStore) UpdateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	return b, nil
}
func (s *duplicateSoftwareStore) DeleteSoftwareBundle(context.Context, int64) error { return nil }
func (s *duplicateSoftwareStore) ListInstallationSoftwareItems(_ context.Context, installationID int64) ([]InstallationSoftwareItem, error) {
	return append([]InstallationSoftwareItem(nil), s.bindings[installationID]...), nil
}
func (s *duplicateSoftwareStore) ListAllInstallationSoftwareItems(context.Context) (map[int64][]InstallationSoftwareItem, error) {
	return s.bindings, nil
}
func (s *duplicateSoftwareStore) SetInstallationSoftwareItems(_ context.Context, installationID int64, items []InstallationSoftwareItem) error {
	s.bindings[installationID] = append([]InstallationSoftwareItem(nil), items...)
	return nil
}

func TestInstallationDuplicateCopiesSoftwarePackagesInOrder(t *testing.T) {
	s, baseStore := newDuplicateServerWithRole(t, "operator")
	s.Store = &duplicateSoftwareStore{
		newInstallStore: baseStore,
		packages: []SoftwarePackage{
			{ID: 11, Name: "7-Zip", Slug: "7zip", TargetOS: "windows", ExecContext: "system", ActionMode: "exec", TotalBytes: 1024},
			{ID: 22, Name: "Office", Slug: "office", TargetOS: "windows", ExecContext: "system", ActionMode: "exec", TotalBytes: 2048},
		},
		bundles: []SoftwareBundle{
			{ID: 3, Name: "Base", TargetOS: "windows", PackageIDs: []int64{11}},
		},
		bindings: map[int64][]InstallationSoftwareItem{
			5: {
				{Kind: InstallationSoftwareKindBundle, BundleID: 3},
				{Kind: InstallationSoftwareKindPackage, PackageID: 22},
				{Kind: InstallationSoftwareKindPackage, PackageID: 11},
			},
		},
	}

	rec := authedGet(t, s, "/installations/new?from=5")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /installations/new?from=5: status %d", rec.Code)
	}
	body := rec.Body.String()
	idxB3 := strings.Index(body, `data-sw-row="bundle:3"`)
	idx22 := strings.Index(body, `data-sw-row="package:22"`)
	idx11 := strings.Index(body, `data-sw-row="package:11"`)
	if idxB3 < 0 || idx22 < 0 || idx11 < 0 {
		t.Fatalf("duplicate page missing copied software items: idxB3=%d idx22=%d idx11=%d", idxB3, idx22, idx11)
	}
	if !(idxB3 < idx22 && idx22 < idx11) {
		t.Errorf("software item order not preserved: b3=%d 22=%d 11=%d", idxB3, idx22, idx11)
	}
}
