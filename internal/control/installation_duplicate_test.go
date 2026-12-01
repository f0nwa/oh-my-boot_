package control

import (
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
