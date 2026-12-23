package control

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/drivers"
	"omb/internal/images"
)

type newInstallStore struct {
	inspections map[string]ImageInspection
	*draftStore
	packages           []DriverPackage
	created            []DriverConfig
	bootProfiles       []BootProfile
	installations      []Installation
	ubuntuAutoinstalls []UbuntuAutoinstallSummary
	bootImages         []WindowsBootImage
	installImages      []WindowsInstallImage
}

func (s *newInstallStore) ListWindowsBootImages(context.Context) ([]WindowsBootImage, error) {
	return s.bootImages, nil
}
func (s *newInstallStore) GetWindowsBootImage(_ context.Context, id int64) (WindowsBootImage, error) {
	for _, img := range s.bootImages {
		if img.ID == id {
			return img, nil
		}
	}
	return WindowsBootImage{}, fmt.Errorf("boot image %d not found", id)
}
func (s *newInstallStore) UpsertFileBootImage(context.Context, WindowsBootImageSource) (WindowsBootImage, error) {
	return WindowsBootImage{}, nil
}
func (s *newInstallStore) SetBootImageReady(context.Context, int64, string, bool, agent.WindowsWIMInfo) error {
	return nil
}
func (s *newInstallStore) SetBootImageError(context.Context, int64, string, string) error {
	return nil
}
func (s *newInstallStore) SetBootImageTitle(context.Context, int64, string) error { return nil }
func (s *newInstallStore) DeleteWindowsBootImage(context.Context, int64) error    { return nil }
func (s *newInstallStore) ListWindowsInstallImages(context.Context) ([]WindowsInstallImage, error) {
	return s.installImages, nil
}
func (s *newInstallStore) GetWindowsInstallImage(_ context.Context, id int64) (WindowsInstallImage, error) {
	for _, img := range s.installImages {
		if img.ID == id {
			return img, nil
		}
	}
	return WindowsInstallImage{}, fmt.Errorf("install image %d not found", id)
}
func (s *newInstallStore) UpsertWindowsInstallImage(context.Context, WindowsInstallImageSource) (WindowsInstallImage, error) {
	return WindowsInstallImage{}, nil
}
func (s *newInstallStore) SetInstallImageReady(context.Context, int64, string, agent.WindowsWIMInfo) error {
	return nil
}
func (s *newInstallStore) SetInstallImageError(context.Context, int64, string, string) error {
	return nil
}
func (s *newInstallStore) SetInstallImageTitle(context.Context, int64, string) error { return nil }
func (s *newInstallStore) DeleteWindowsInstallImage(context.Context, int64) error    { return nil }

func (s *newInstallStore) DriverPackages(context.Context) ([]DriverPackage, error) {
	return s.packages, nil
}
func (s *newInstallStore) CreateDriverConfig(_ context.Context, c DriverConfig) (DriverConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.ID = 40 + int64(len(s.created))
	s.created = append(s.created, c)
	s.configs = append(s.configs, c)
	return c, nil
}

func (s *newInstallStore) BootProfiles(context.Context) ([]BootProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]BootProfile(nil), s.bootProfiles...), nil
}
func (s *newInstallStore) Installations(context.Context) ([]Installation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Installation(nil), s.installations...), nil
}
func (s *newInstallStore) CreateInstallation(_ context.Context, item Installation) (Installation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item.ID = 100 + int64(len(s.installations))
	s.installations = append(s.installations, item)
	return item, nil
}
func (s *newInstallStore) UpdateInstallation(_ context.Context, item Installation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.installations {
		if s.installations[i].ID == item.ID {
			s.installations[i] = item
			return nil
		}
	}
	return fmt.Errorf("installation %d not found", item.ID)
}
func (s *newInstallStore) UbuntuAutoinstalls(context.Context) ([]UbuntuAutoinstallSummary, error) {
	return s.ubuntuAutoinstalls, nil
}

func newInstallServer(t *testing.T) (*Server, *newInstallStore) {
	t.Helper()
	base := newDraftStore(t, "operator", nil)
	base.profiles = append(base.profiles, WindowsProfile{ID: 1, WindowsProfileSource: WindowsProfileSource{StorageID: 7, StorageRoot: "/mnt/omb-smb/key7", Path: "win10.iso", Size: 12, Modified: base.profiles[0].Modified, Title: "Windows 10 x64"}, State: "ready", InstallFile: "install.wim"})
	store := &newInstallStore{draftStore: base, packages: []DriverPackage{{SHA256: strings.Repeat("a", 64), Inventory: drivers.Inventory{INFs: []drivers.INF{
		{Path: "NetKVM/netkvm.inf", Architecture: "amd64"}, {Path: "vioscsi/vioscsi.inf", Architecture: "amd64"}, {Path: "x86/old.inf", Architecture: "x86"},
	}}}}}
	s, _ := draftServer(t, store.draftStore)
	store.bootProfiles = []BootProfile{{ID: 50, Kind: BootProfileWindowsISO, WindowsProfileID: 1, Title: "Windows 10 x64"}, {ID: 51, Kind: BootProfileWindowsISO, WindowsProfileID: 17, Title: "Windows 11"}, {ID: 52, Kind: BootProfileUbuntuBuiltin, Title: "Ubuntu Desktop"}}
	s.Store = store
	for _, p := range store.profiles {
		s.Images.(*fakeImagesAPI).catalog.Images = append(s.Images.(*fakeImagesAPI).catalog.Images, images.Image{StorageID: p.StorageID, Path: p.Path, Size: p.Size, Modified: p.Modified, Present: true})
	}
	s.UbuntuReadiness = HTTPUbuntuReadiness{BaseURL: ubuntuBootResources(t, "")}
	t.Cleanup(func() { waitQueues(t, s) })
	return s, store
}

func lastDraftKey(store *newInstallStore) string {
	if store.draft == nil || len(store.draft.Items) == 0 {
		return ""
	}
	return menuDraftItemKey(store.draft.Items[len(store.draft.Items)-1])
}

func TestNewInstallationImageOnly(t *testing.T) {
	s, store := newInstallServer(t)
	res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"50"}, "title": {"Windows 10 x64"}})
	if res.Code != http.StatusSeeOther || len(store.installations) != 1 || lastDraftKey(store) != "" {
		t.Fatalf("status=%d draft=%+v body=%s", res.Code, store.draft, res.Body.String())
	}
}

func TestUbuntuISOChoicesShowVerifiedFileAndHideUnverified(t *testing.T) {
	s, _ := newInstallServer(t)
	profiles := []BootProfile{
		{ID: 61, Kind: BootProfileUbuntuISO, Title: "Ubuntu 24", UbuntuSourceID: 3, UbuntuStorageID: 7, UbuntuPath: "linux/ubuntu.iso", UbuntuSHA256: strings.Repeat("a", 64), UbuntuState: "verified"},
		{ID: 62, Kind: BootProfileUbuntuISO, Title: "Unchecked", UbuntuSourceID: 4, UbuntuStorageID: 7, UbuntuPath: "unchecked.iso", UbuntuSHA256: strings.Repeat("b", 64), UbuntuState: "unverified"},
	}
	choices := s.bootProfileChoices(context.Background(), profiles, nil)
	if len(choices) != 2 || !choices[0].Selectable() || choices[0].Path != "linux/ubuntu.iso" || choices[1].Selectable() {
		t.Fatalf("choices=%+v", choices)
	}
}

func TestNewInstallationWithAnswer(t *testing.T) {
	s, store := newInstallServer(t)
	res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "answer_id": {"31"}, "title": {"Win11 Lab"}})
	if res.Code != http.StatusSeeOther || len(store.installations) != 1 || store.installations[0].Title != "Win11 Lab" || lastDraftKey(store) != "" {
		t.Fatalf("status=%d draft=%+v body=%s", res.Code, store.draft, res.Body.String())
	}
}

func TestNewInstallationCompatibilityEnforcement(t *testing.T) {
	// Cross-profile usage of a compatible unbound script works on create and edit.
	s, store := newInstallServer(t)
	store.profiles[0].WIMInfo = agent.WindowsWIMInfo{
		Known:  true,
		Images: []agent.WindowsWIMImage{{Index: 1, Name: "Windows 11 Pro", DisplayName: "Windows 11 Pro", EditionID: "Professional", Architecture: "amd64", Languages: []string{"ru-RU"}, Build: 26100}},
	}
	store.profiles[1].WIMInfo = agent.WindowsWIMInfo{
		Known:  true,
		Images: []agent.WindowsWIMImage{{Index: 1, Name: "Windows 10 Pro", DisplayName: "Windows 10 Pro", EditionID: "Professional", Architecture: "amd64", Languages: []string{"ru-RU"}, Build: 19045}},
	}
	store.answers = []WindowsAnswerVariant{
		{ID: 31, Title: "Pro RU", State: "ready", Target: WindowsAnswerTarget{Architectures: []string{"amd64"}, ImageMode: "edition", EditionID: "pro", ImageLanguage: "ru-RU"}},
		{ID: 32, Title: "Win11 Only", State: "ready", Target: WindowsAnswerTarget{Architectures: []string{"amd64"}, ImageMode: "edition", EditionID: "pro", Win11Only: true}},
		{ID: 33, Title: "ARM64 Ent", State: "ready", Target: WindowsAnswerTarget{Architectures: []string{"arm64"}, ImageMode: "edition", EditionID: "enterprise"}},
	}

	// Compatible unbound script attaches to any matching image (profile 1 on boot_profile 50).
	res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"50"}, "answer_id": {"31"}, "title": {"CrossProfile"}})
	if res.Code != http.StatusSeeOther || len(store.installations) != 1 || store.installations[0].AnswerID != 31 {
		t.Fatalf("cross-profile create status=%d installations=%+v body=%s", res.Code, store.installations, res.Body.String())
	}

	// Incompatible script is blocked on both create and edit.
	res = menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"50"}, "answer_id": {"33"}, "title": {"Incompatible"}})
	if res.Code != http.StatusBadRequest || len(store.installations) != 1 {
		t.Fatalf("incompatible create status=%d body=%s", res.Code, res.Body.String())
	}
	res = menuPost(t, s, "/installations/100", url.Values{"boot_profile_id": {"50"}, "answer_id": {"33"}, "title": {"CrossProfile"}})
	if res.Code != http.StatusBadRequest || store.installations[0].AnswerID != 31 {
		t.Fatalf("incompatible edit status=%d body=%s", res.Code, res.Body.String())
	}

	// Warning script (Win11Only on Windows 10) requires confirm_warnings=1 on both create and edit.
	res = menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"50"}, "answer_id": {"32"}, "title": {"WarnUnconfirmed"}})
	if res.Code != http.StatusBadRequest || len(store.installations) != 1 {
		t.Fatalf("unconfirmed warning create status=%d body=%s", res.Code, res.Body.String())
	}
	res = menuPost(t, s, "/installations/100", url.Values{"boot_profile_id": {"50"}, "answer_id": {"32"}, "title": {"WarnEdit"}})
	if res.Code != http.StatusBadRequest || store.installations[0].AnswerID != 31 {
		t.Fatalf("unconfirmed warning edit status=%d body=%s", res.Code, res.Body.String())
	}
	res = menuPost(t, s, "/installations/100", url.Values{"boot_profile_id": {"50"}, "answer_id": {"32"}, "title": {"WarnEditOK"}, "confirm_warnings": {"1"}})
	if res.Code != http.StatusSeeOther || store.installations[0].AnswerID != 32 {
		t.Fatalf("confirmed warning edit status=%d installations=%+v body=%s", res.Code, store.installations, res.Body.String())
	}
}

func TestNewInstallationWithPackageCreatesConfig(t *testing.T) {
	s, store := newInstallServer(t)
	res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "package": {strings.Repeat("a", 64)}, "title": {"Win11 VirtIO"}})
	if res.Code != http.StatusSeeOther || len(store.created) != 1 || len(store.created[0].PackageINFs) != 2 || len(store.installations) != 1 || lastDraftKey(store) != "" {
		t.Fatalf("status=%d created=%+v draft=%+v body=%s", res.Code, store.created, store.draft, res.Body.String())
	}
}

func TestNewInstallationAllowsTwoUbuntuChoicesWithoutPublishing(t *testing.T) {
	s, store := newInstallServer(t)
	boot, published := fakeBoot(t)
	s.Boot = boot
	for _, title := range []string{"Ubuntu Lab", "Ubuntu Recovery"} {
		res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"52"}, "title": {title}, "folder": {"Linux/" + strings.TrimPrefix(title, "Ubuntu ")}})
		if res.Code != http.StatusSeeOther {
			t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
		}
	}
	if len(store.installations) != 2 || store.installations[0].BootProfileID != 52 || store.installations[1].BootProfileID != 52 || lastDraftKey(store) != "" || len(*published) != 0 {
		t.Fatalf("installations=%+v draft=%+v published=%v", store.installations, store.draft, *published)
	}
}

func TestNewInstallationWindowsXMLPersistsComponentsWithoutPublishing(t *testing.T) {
	s, store := newInstallServer(t)
	boot, published := fakeBoot(t)
	s.Boot = boot
	for _, title := range []string{"Windows Lab", "Windows Recovery"} {
		res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "answer_id": {"31"}, "title": {title}})
		if res.Code != http.StatusSeeOther {
			t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
		}
	}
	if len(store.installations) != 2 || store.installations[0].AnswerID != 31 || store.installations[1].AnswerID != 31 || lastDraftKey(store) != "" || len(*published) != 0 {
		t.Fatalf("installations=%+v draft=%+v published=%v", store.installations, store.draft, *published)
	}
}

func TestNewInstallationReusesDriverSelection(t *testing.T) {
	s, store := newInstallServer(t)
	for _, title := range []string{"Windows Lab", "Windows Recovery"} {
		res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "inf": {strings.Repeat("a", 64) + ":NetKVM/netkvm.inf"}, "title": {title}})
		if res.Code != http.StatusSeeOther {
			t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
		}
		waitQueues(t, s)
		store.configs = append(store.configs, store.created...)
	}
	if len(store.created) != 1 || len(store.installations) != 2 || store.installations[0].DriverConfigID != 40 || store.installations[1].DriverConfigID != 40 {
		t.Fatalf("configs=%+v installations=%+v", store.created, store.installations)
	}
}

func TestNewInstallationUbuntuRejectsWindowsComponents(t *testing.T) {
	for _, field := range []string{"answer_id", "package", "inf"} {
		t.Run(field, func(t *testing.T) {
			s, store := newInstallServer(t)
			res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"52"}, field: {"31"}, "title": {"Ubuntu"}})
			if res.Code != http.StatusBadRequest || len(store.installations) != 0 {
				t.Fatalf("status=%d installations=%+v", res.Code, store.installations)
			}
		})
	}
}

func TestNewInstallationFormListsChoices(t *testing.T) {
	s, store := newInstallServer(t)
	shaA, shaB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	store.packages = append(store.packages, DriverPackage{SHA256: shaB, Inventory: drivers.Inventory{INFs: []drivers.INF{
		{Path: "Intel/e1d68x64.inf", Architecture: "amd64", Class: "Net"},
		{Path: "Intel/e1d68x86.inf", Architecture: "x86", Class: "Net"},
	}}})
	body := libraryGet(t, s, "/installations/new")
	formHTML := body
	if i := strings.Index(body, "<form id=\"installation-form\""); i >= 0 {
		formHTML = body[i:]
	}
	for _, want := range []string{
		`name="boot_profile_id"`, `value="51"`, `/assets/installation-form.js`,
		`Скрипт установки`,
		`Добавить скрипт…`,
		`Без скрипта`,
		`name="package" value="` + shaA + `"`,
		`data-package="` + shaA + `" name="inf" value="` + shaA + `:NetKVM/netkvm.inf"`,
		`data-package="` + shaA + `" name="inf" value="` + shaA + `:vioscsi/vioscsi.inf"`,
		`name="inf" value="` + shaB + `:Intel/e1d68x64.inf"`,
		`Intel/e1d68x64.inf · Net`,
	} {
		if !strings.Contains(formHTML, want) {
			t.Fatalf("form lacks %q: %s", want, formHTML)
		}
	}
	for _, forbidden := range []string{`<details`, `<summary`, `Выбрать отдельные INF`, `Без файла ответов — установка вручную`, `name="package" value="` + shaB + `"`, `data-package="` + shaB + `"`} {
		if strings.Contains(formHTML, forbidden) {
			t.Fatalf("form contains forbidden %q: %s", forbidden, formHTML)
		}
	}
}

func TestNewInstallationFormStepLimitAndSearchActivation(t *testing.T) {
	s, store := newInstallServer(t)
	// <= 5 items: searches stay hidden & disabled and no expand button is rendered.
	body := libraryGet(t, s, "/installations/new?boot_profile_id=50")
	formBody := body
	if i := strings.Index(body, "<form id=\"installation-form\""); i >= 0 {
		formBody = body[i:]
	}
	for _, searchID := range []string{`id="iso-picker-search"`, `id="windows-driver-search"`, `id="windows-answer-search"`, `id="ubuntu-answer-search"`} {
		if !strings.Contains(formBody, searchID) {
			t.Fatalf("missing search input %s", searchID)
		}
	}
	for _, forbidden := range []string{`data-step-more="`, `<details`, `<summary`} {
		if strings.Contains(formBody, forbidden) {
			t.Fatalf("<=5 items must not render %q", forbidden)
		}
	}

	// > 5 items in each section: searches become active (not hidden) and Показать ещё N appears.
	for i := 0; i < 6; i++ {
		id := int64(200 + i)
		store.profiles = append(store.profiles, WindowsProfile{ID: id, WindowsProfileSource: WindowsProfileSource{StorageID: 7, Path: fmt.Sprintf("win%d.iso", i), Title: fmt.Sprintf("Windows Extra %d", i)}, State: "ready", InstallFile: "install.wim"})
		store.bootProfiles = append(store.bootProfiles, BootProfile{ID: 300 + int64(i), Kind: BootProfileWindowsISO, WindowsProfileID: id, Title: fmt.Sprintf("Windows Extra %d", i)})
		store.packages = append(store.packages, DriverPackage{SHA256: strings.Repeat(fmt.Sprintf("%x", i+3), 64)[:64], Inventory: drivers.Inventory{INFs: []drivers.INF{{Path: fmt.Sprintf("drv%d.inf", i), Architecture: "amd64"}}}})
		store.answers = append(store.answers, WindowsAnswerVariant{ID: 400 + int64(i), Title: fmt.Sprintf("Script %d", i), State: "ready"})
		store.ubuntuAutoinstalls = append(store.ubuntuAutoinstalls, UbuntuAutoinstallSummary{ID: 500 + int64(i), Title: fmt.Sprintf("Ubuntu Script %d", i), State: "validated"})
	}
	bodyMany := libraryGet(t, s, "/installations/new?boot_profile_id=50")
	for _, want := range []string{
		`id="iso-picker-filters"`,
		`data-step-more="boot-profiles"`,
		`data-step-more="windows-drivers"`,
		`data-step-more="windows-answers"`,
		`data-step-more="ubuntu-autoinstall"`,
	} {
		if !strings.Contains(bodyMany, want) {
			t.Fatalf(">5 items form lacks %q", want)
		}
	}
	for _, searchPrefix := range []string{`id="iso-picker-search"`, `id="windows-driver-search"`, `id="windows-answer-search"`, `id="ubuntu-answer-search"`} {
		idx := strings.Index(bodyMany, searchPrefix)
		if idx < 0 {
			t.Fatalf("missing %s", searchPrefix)
		}
		tag := bodyMany[idx:]
		if end := strings.Index(tag, ">"); end > 0 {
			tag = tag[:end]
		}
		if strings.Contains(tag, " hidden") || strings.Contains(tag, " disabled") {
			t.Fatalf("search %s must be active when >5 items: %s", searchPrefix, tag)
		}
	}
}

func TestEditInstallationDriverSelectionState(t *testing.T) {
	shaA, shaB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct {
		name      string
		infs      []agent.SelectedINF
		want      []string
		forbidden []string
	}{
		{
			name: "full multi-inf package and single-inf package",
			infs: []agent.SelectedINF{
				{PackageSHA256: shaA, INFPath: "NetKVM/netkvm.inf"},
				{PackageSHA256: shaA, INFPath: "vioscsi/vioscsi.inf"},
				{PackageSHA256: shaB, INFPath: "Intel/e1d68x64.inf"},
			},
			want: []string{
				`name="package" value="` + shaA + `" checked`,
				`data-package="` + shaA + `" name="inf" value="` + shaA + `:NetKVM/netkvm.inf" checked`,
				`data-package="` + shaA + `" name="inf" value="` + shaA + `:vioscsi/vioscsi.inf" checked`,
				`name="inf" value="` + shaB + `:Intel/e1d68x64.inf" checked`,
			},
			forbidden: []string{`name="package" value="` + shaB + `"`},
		},
		{
			name: "partial multi-inf package",
			infs: []agent.SelectedINF{
				{PackageSHA256: shaA, INFPath: "NetKVM/netkvm.inf"},
			},
			want: []string{
				`data-package="` + shaA + `" name="inf" value="` + shaA + `:NetKVM/netkvm.inf" checked`,
			},
			forbidden: []string{
				`name="package" value="` + shaA + `" checked`,
				`data-package="` + shaA + `" name="inf" value="` + shaA + `:vioscsi/vioscsi.inf" checked`,
				`name="inf" value="` + shaB + `:Intel/e1d68x64.inf" checked`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store := newInstallServer(t)
			store.packages = append(store.packages, DriverPackage{SHA256: shaB, Inventory: drivers.Inventory{INFs: []drivers.INF{
				{Path: "Intel/e1d68x64.inf", Architecture: "amd64", Class: "Net"},
			}}})
			store.configs = []DriverConfig{{ID: 40, ProfileID: 17, Title: "Win11", Folder: "Windows", State: "ready", PackageINFs: tc.infs}}
			store.installations = []Installation{{ID: 100, BootProfileID: 51, Title: "Win11", Folder: "Windows", DriverConfigID: 40}}
			body := libraryGet(t, s, "/installations/100/edit")
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Fatalf("edit form lacks %q: %s", w, body)
				}
			}
			for _, f := range tc.forbidden {
				if strings.Contains(body, f) {
					t.Fatalf("edit form contains forbidden %q: %s", f, body)
				}
			}
		})
	}
}

func TestValidationErrorPreservesDriverSelection(t *testing.T) {
	s, store := newInstallServer(t)
	shaA, shaB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	store.packages = append(store.packages, DriverPackage{SHA256: shaB, Inventory: drivers.Inventory{INFs: []drivers.INF{
		{Path: "Intel/e1d68x64.inf", Architecture: "amd64", Class: "Net"},
	}}})
	res := menuPost(t, s, "/installations", url.Values{
		"boot_profile_id": {"51"},
		"title":           {"Кириллица"},
		"package":         {shaA, shaB},
	})
	if res.Code != http.StatusBadRequest {
		t.Fatalf("status=%d", res.Code)
	}
	body := res.Body.String()
	for _, want := range []string{
		`name="package" value="` + shaA + `" checked`,
		`data-package="` + shaA + `" name="inf" value="` + shaA + `:NetKVM/netkvm.inf" checked`,
		`data-package="` + shaA + `" name="inf" value="` + shaA + `:vioscsi/vioscsi.inf" checked`,
		`name="inf" value="` + shaB + `:Intel/e1d68x64.inf" checked`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("error form lacks %q: %s", want, body)
		}
	}
}

func TestDriversPageHasNoConfigurationForm(t *testing.T) {
	res := renderPage("drivers", samplePageData(langRU))
	if strings.Contains(res, `action="/drivers/configs"`) {
		t.Fatal("drivers page still creates configurations")
	}
}

func renderPage(name string, data pageData) string {
	res := httptest.NewRecorder()
	render(res, name, data)
	return res.Body.String()
}

func TestUbuntuInstallationFormHidesWindowsOptions(t *testing.T) {
	s, _ := newInstallServer(t)
	body := libraryGet(t, s, "/installations/new?boot_profile_id=52")
	for _, want := range []string{`value="52"`, `data-kind="ubuntu_builtin"`, `id="windows-drivers" hidden disabled`, `id="windows-answers" hidden disabled`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s: %s", want, body)
		}
	}
}

func TestNewInstallationDoesNotReuseUnbootableDriverConfig(t *testing.T) {
	s, store := newInstallServer(t)
	store.configs = []DriverConfig{{ID: 9, ProfileID: 17, State: "ready", PackageINFs: []agent.SelectedINF{{PackageSHA256: strings.Repeat("a", 64), INFPath: "NetKVM/netkvm.inf"}}}}
	res := menuPost(t, s, "/installations", url.Values{"boot_profile_id": {"51"}, "title": {"New drivers"}, "inf": {strings.Repeat("a", 64) + ":NetKVM/netkvm.inf"}})
	if res.Code != http.StatusSeeOther || len(store.created) != 1 || len(store.installations) != 1 || store.installations[0].DriverConfigID != 40 {
		t.Fatalf("status=%d configs=%+v installations=%+v", res.Code, store.created, store.installations)
	}
}

func TestNewInstallationRejectsUnavailableOrInvalidSelection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		form   url.Values
		mutate func(*newInstallStore)
	}{
		{name: "missing profile", form: url.Values{"boot_profile_id": {"999"}, "title": {"Lab"}}},
		{name: "unavailable Windows", form: url.Values{"boot_profile_id": {"51"}, "title": {"Lab"}}, mutate: func(s *newInstallStore) {
			s.profiles[0].State = "unavailable"
			s.profiles[0].Error = "Исходный ISO изменился или недоступен"
		}},
		{name: "non ASCII title", form: url.Values{"boot_profile_id": {"52"}, "title": {"Лаборатория"}}},
		{name: "non ASCII folder", form: url.Values{"boot_profile_id": {"52"}, "title": {"Lab"}, "folder": {"Лаборатория"}}},
		{name: "unsafe folder", form: url.Values{"boot_profile_id": {"52"}, "title": {"Lab"}, "folder": {"../Lab"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store := newInstallServer(t)
			if tc.mutate != nil {
				tc.mutate(store)
			}
			res := menuPost(t, s, "/installations", tc.form)
			if res.Code != http.StatusBadRequest || len(store.installations) != 0 || store.draft != nil {
				t.Fatalf("status=%d installations=%+v draft=%+v", res.Code, store.installations, store.draft)
			}
		})
	}
}

func TestNewInstallationRequiresRoleAndCSRF(t *testing.T) {
	for _, tc := range []struct {
		name, role  string
		invalidCSRF bool
	}{{"observer", "observer", false}, {"csrf", "operator", true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, store := newInstallServer(t)
			store.user.Role = tc.role
			form := url.Values{"boot_profile_id": {"52"}, "title": {"Lab"}}
			req := accountRequest(http.MethodPost, "/installations", form)
			if tc.invalidCSRF {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Body = io.NopCloser(strings.NewReader("boot_profile_id=52&title=Lab&csrf=invalid"))
			}
			res := httptest.NewRecorder()
			s.Handler().ServeHTTP(res, req)
			if res.Code != http.StatusForbidden || len(store.installations) != 0 {
				t.Fatalf("status=%d installations=%+v", res.Code, store.installations)
			}
		})
	}
}

func (s *newInstallStore) SetDriverConfigResult(_ context.Context, id int64, state string, result agent.DriverBuildResult, problem string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.configs {
		if s.configs[i].ID == id {
			s.configs[i].State, s.configs[i].Build, s.configs[i].Error = state, result, problem
		}
	}
	return nil
}

func (s *newInstallStore) SetWindowsProfileResult(_ context.Context, id int64, state, install, problem string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.profiles {
		if s.profiles[i].ID == id {
			s.profiles[i].State, s.profiles[i].InstallFile, s.profiles[i].Error = state, install, problem
		}
	}
	return nil
}

func TestComposeMenuTitle(t *testing.T) {
	tests := []struct {
		name        string
		osTitle     string
		scriptTitle string
		want        string
	}{
		{"empty script keeps OS", "Windows 11 Pro 23H2", "", "Windows 11 Pro 23H2"},
		{"empty OS keeps script", "", "key no-disk test", "key no-disk test"},
		{"both empty returns empty", "", "", ""},
		{"simple composition", "Windows 10 x64", "key no-disk test", "Windows 10 x64 - key no-disk test"},
		{"deduplicate 2-word OS prefix", "Windows 11 Pro 23H2", "Windows 11 key no-disk test", "Windows 11 Pro 23H2 - key no-disk test"},
		{"deduplicate full OS prefix", "Windows 11 Pro 23H2", "Windows 11 Pro 23H2 - Autoinstall", "Windows 11 Pro 23H2 - Autoinstall"},
		{"deduplicate 1-word OS prefix", "Ubuntu 24.04 Server", "Ubuntu autoinstall serial", "Ubuntu 24.04 Server - autoinstall serial"},
		{"case insensitive prefix match", "Windows 11 Pro", "windows 11 minimal setup", "Windows 11 Pro - minimal setup"},
		{"strip leading punctuation and em-dash", "Windows 10 LTSC", "Windows 10 — unattended", "Windows 10 LTSC - unattended"},
		{"script matches OS completely", "Windows 11", "Windows 11", "Windows 11"},
		{"whitespace trimmed", "  Windows 11  ", "  Lab  ", "Windows 11 - Lab"},
		{"max length 80 enforced", strings.Repeat("A", 50), strings.Repeat("B", 50), strings.Repeat("A", 50) + " - " + strings.Repeat("B", 27)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := composeMenuTitle(tc.osTitle, tc.scriptTitle)
			if got != tc.want {
				t.Errorf("composeMenuTitle(%q, %q) = %q, want %q", tc.osTitle, tc.scriptTitle, got, tc.want)
			}
			if len([]rune(got)) > 80 {
				t.Errorf("len(got) = %d > 80", len([]rune(got)))
			}
		})
	}
}

func TestInstallationFormShowsWindowsComponentsOnlyForWindows(t *testing.T) {
	s, store := newInstallServer(t)
	store.profiles = append(store.profiles, WindowsProfile{
		ID: 18,
		WindowsProfileSource: WindowsProfileSource{
			StorageID: 7, StorageRoot: "/mnt/omb-smb/key7", Path: "strelec.iso",
			Size: 12, Modified: store.profiles[0].Modified, Title: "Strelec x64", BootMode: agent.ISOStrelecMode,
		},
		State: "ready",
	})
	store.bootImages = []WindowsBootImage{
		{
			ID: 10, SourceKind: WIMSourceKindFile, StorageID: 7, Path: "winpe/win11-boot.wim",
			Title: "Win11 Universal Boot", SHA256: strings.Repeat("b", 64), HasSetupExe: true, State: "ready",
			WIMInfo: agent.WindowsWIMInfo{Known: true, Images: []agent.WindowsWIMImage{{Index: 2, Architecture: "amd64", Build: 26100}}},
		},
	}
	store.installImages = []WindowsInstallImage{
		{
			ID: 20, StorageID: 7, Path: "wims/win11-corp.wim", InstallFile: "install.wim",
			Title: "Win11 Corp Gold", State: "ready",
			WIMInfo: agent.WindowsWIMInfo{Known: true, Images: []agent.WindowsWIMImage{{Index: 1, Name: "Windows 11 Pro", EditionID: "Professional", Architecture: "amd64", Build: 26100}}},
		},
	}
	store.bootProfiles = append(store.bootProfiles,
		BootProfile{ID: 53, Kind: BootProfileWinPEISO, WindowsProfileID: 18, Title: "Strelec x64"},
		BootProfile{ID: 55, Kind: BootProfileWindowsWIM, InstallImageID: 20, Title: "Win11 Corp Gold"},
	)

	cases := []struct {
		name         string
		profileID    string
		wantVisible  bool
		wantNoISOOpt bool
	}{
		{"windows_iso", "50", true, false},
		{"windows_wim", "55", true, true},
		{"ubuntu_builtin", "52", false, false},
		{"winpe_iso_strelec", "53", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := libraryGet(t, s, "/installations/new?boot_profile_id="+tc.profileID)
			if strings.Contains(body, "<details") || strings.Contains(body, "<summary") {
				t.Fatalf("form must not contain <details> or <summary>")
			}
			idx := strings.Index(body, `id="windows-wim-components"`)
			if idx < 0 {
				t.Fatalf("missing #windows-wim-components in body")
			}
			tagEnd := strings.Index(body[idx:], ">")
			if tagEnd < 0 {
				t.Fatalf("malformed #windows-wim-components tag")
			}
			tag := body[idx : idx+tagEnd+1]
			isHidden := strings.Contains(tag, " hidden")
			isDisabled := strings.Contains(tag, " disabled")
			if tc.wantVisible && (isHidden || isDisabled) {
				t.Fatalf("%s: expected #windows-wim-components visible and enabled, got tag: %s", tc.name, tag)
			}
			if !tc.wantVisible && (!isHidden || !isDisabled) {
				t.Fatalf("%s: expected #windows-wim-components hidden and disabled, got tag: %s", tc.name, tag)
			}
			if tc.wantVisible {
				if !strings.Contains(body, "Win11 Universal Boot") || !strings.Contains(body, "Win11 Corp Gold") {
					t.Fatalf("%s: expected boot.wim and install.wim options in form", tc.name)
				}
			}
			if tc.wantNoISOOpt {
				if !strings.Contains(body, `id="windows-drivers"`) || strings.Contains(body, `id="windows-drivers" hidden`) {
					t.Fatalf("%s: expected #windows-drivers visible for windows_wim", tc.name)
				}
				if !strings.Contains(body, `id="windows-answers"`) || strings.Contains(body, `id="windows-answers" hidden`) {
					t.Fatalf("%s: expected #windows-answers visible for windows_wim", tc.name)
				}
			}
		})
	}
}

func TestBuildBootWIMOptionEnrichesISOTitleAndMetadata(t *testing.T) {
	profiles := map[int64]WindowsProfile{
		7: {
			ID:                   7,
			WindowsProfileSource: WindowsProfileSource{StorageID: 2, Path: "win11/ru-ru_windows_11_26h2_x64.iso"},
			WIMInfo: agent.WindowsWIMInfo{
				Known: true,
				Images: []agent.WindowsWIMImage{
					{Index: 1, Name: "Windows 11 Pro", Architecture: "x86_64", Build: 26200},
				},
			},
		},
	}
	storages := map[int64]images.Storage{
		2: {ID: 2, Name: "NAS-ISO"},
	}
	names := map[string]string{
		imageAuthorKey(2, "win11/ru-ru_windows_11_26h2_x64.iso"): "Windows 11 26H2",
	}
	raw := WindowsBootImage{
		ID:               15,
		SourceKind:       WIMSourceKindISO,
		WindowsProfileID: 7,
		Title:            "Windows x64", // stale generic title in DB
		HasSetupExe:      true,
		State:            "ready",
	}
	opt := buildBootWIMOption(langRU, raw, profiles, storages, names)
	if opt.Title != "Windows 11 26H2" {
		t.Fatalf("expected enriched ISO title %q, got %q", "Windows 11 26H2", opt.Title)
	}
	if opt.Path != "win11/ru-ru_windows_11_26h2_x64.iso" {
		t.Fatalf("expected source ISO path, got %q", opt.Path)
	}
	if opt.StorageName != "NAS-ISO" {
		t.Fatalf("expected storage name NAS-ISO, got %q", opt.StorageName)
	}
	if opt.Arch != "x64" || opt.Build != 26200 {
		t.Fatalf("expected x64 / 26200, got %q / %d", opt.Arch, opt.Build)
	}

	// Without custom image_names entry, falls back to basename of ISO path instead of stale "Windows x64".
	optNoName := buildBootWIMOption(langRU, raw, profiles, storages, nil)
	if optNoName.Title != "ru-ru_windows_11_26h2_x64.iso" {
		t.Fatalf("expected basename fallback, got %q", optNoName.Title)
	}
}

func TestInstallationNewWIMPickerAndModeSwitch(t *testing.T) {
	s, store := newInstallServer(t)
	store.bootImages = []WindowsBootImage{
		{
			ID: 10, SourceKind: WIMSourceKindFile, StorageID: 7, Path: "wim/winpe-26200.wim",
			Title: "WinPE 26200 Custom", Size: 518 << 20, HasSetupExe: true, State: "ready",
			WIMInfo: agent.WindowsWIMInfo{Known: true, Images: []agent.WindowsWIMImage{{Index: 2, Architecture: "amd64", Build: 26200}}},
		},
	}
	store.installImages = []WindowsInstallImage{
		{
			ID: 20, StorageID: 7, Path: "install/win11-corp.wim", InstallFile: "install.wim",
			Title: "Win11 Corp Gold", Size: 5 << 30, State: "ready",
			WIMInfo: agent.WindowsWIMInfo{Known: true, Images: []agent.WindowsWIMImage{{Index: 1, Name: "Windows 11 Pro", Architecture: "amd64", Build: 26100}}},
		},
	}
	store.bootProfiles = append(store.bootProfiles, BootProfile{ID: 55, Kind: BootProfileWindowsWIM, InstallImageID: 20, Title: "Win11 Corp Gold"})
	body := libraryGet(t, s, "/installations/new")
	for _, want := range []string{
		`class="boot-source-tabs" role="tablist"`,
		`data-source-mode="iso"`,
		`data-source-mode="wim"`,
		`Образ ISO`,
		`<aside class="new-install-side"><fieldset class="step new-install-menu-fields">`,
		`class="choices choices-script" data-step-list="windows-answers"`,
		`id="wim-boot-slot"`,
		`id="wim-install-slot"`,
		`id="wim-picker-dialog"`,
		`name="boot_image_id"`,
		`name="install_image_id"`,
		`WinPE 26200 Custom`,
		`wim/winpe-26200.wim`,
		`Win11 Corp Gold`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected /installations/new to contain %q", want)
		}
	}
	// Starting directly on windows_wim profile activates WIM assembly mode.
	wimBody := libraryGet(t, s, "/installations/new?boot_profile_id=55")
	if strings.Contains(wimBody, `wim-panel-iso-collapsed" id="windows-wim-components"`) {
		t.Fatalf("expected #windows-wim-components visible when boot_profile_id points to windows_wim")
	}
	if !strings.Contains(wimBody, `id="wim-boot-slot"`) || !strings.Contains(wimBody, `id="wim-install-slot"`) {
		t.Fatalf("expected WIM assembly slots when boot_profile_id points to windows_wim")
	}
	if !strings.Contains(wimBody, `id="iso-source-section" hidden`) {
		t.Fatalf("expected #iso-source-section hidden when starting in windows_wim mode")
	}
}

type staticCatalogImages struct {
	ImagesAPI
	catalog images.Catalog
}

func (c staticCatalogImages) Catalog(context.Context) (images.Catalog, error) {
	return c.catalog, nil
}

func TestNewInstallationISOChoicesUniformRowAndRightInspectButton(t *testing.T) {
	s, store := newInstallServer(t)
	mod := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	s.Images = staticCatalogImages{
		catalog: images.Catalog{
			Storages: []images.Storage{
				{ID: 7, Name: "NFS", Kind: "nfs", State: "ready", Root: "/mnt/nfs"},
			},
			Images: []images.Image{
				{StorageID: 7, Path: "unverified.iso", Kind: "iso", Size: 100, Present: true, Modified: mod},
				{StorageID: 7, Path: "unsupported.iso", Kind: "iso", Size: 200, Present: true, Modified: mod},
			},
		},
	}
	store.inspections = map[string]ImageInspection{
		imageAuthorKey(7, "unsupported.iso"): {
			StorageID:   7,
			StorageRoot: "/mnt/nfs",
			Path:        "unsupported.iso",
			Size:        200,
			Modified:    mod,
			Kind:        "unsupported",
		},
	}

	body := libraryGet(t, s, "/installations/new")
	for _, want := range []string{
		`id="iso-picker-filters"`,
		`class="wim-picker-list iso-inline-list" id="iso-picker-list"`,
		`class="iso-picker-row choice-off"`,
		`<span class="wim-picker-title">unverified.iso</span>`,
		`<span class="iso-picker-storage" title="NFS">NFS</span>`,
		`<span class="dot dot-error"></span><span>Не поддерживается</span>`,
		`<button type="submit" class="btn btn-sm iso-inspect-btn" form="inspect-ubuntu-`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected /installations/new to contain %q", want)
		}
	}
	if strings.Contains(body, `>проверить</small>`) {
		t.Fatalf("expected no duplicate 'проверить' note next to 'Проверить ISO' button")
	}
	if strings.Contains(body, `class="secondary" form="inspect-ubuntu-`) {
		t.Fatalf("expected inspect button to use 'btn btn-sm iso-inspect-btn', not full-width borderless 'secondary'")
	}
}

func TestEditInstallationHeaderShowsCurrentTitle(t *testing.T) {
	s, store := newInstallServer(t)
	store.installations = []Installation{
		{ID: 100, BootProfileID: 51, Title: "Windows 11 Pro 24H2", Folder: "Windows"},
	}

	editBody := libraryGet(t, s, "/installations/100/edit")
	want := `<h1>Редактировать загрузку <span class="muted">·</span> Windows 11 Pro 24H2</h1>`
	if !strings.Contains(editBody, want) {
		t.Fatalf("expected edit header %q in response", want)
	}

	newBody := libraryGet(t, s, "/installations/new")
	wantNew := `<h1>Новая загрузка</h1>`
	if !strings.Contains(newBody, wantNew) {
		t.Fatalf("expected new header %q in response", wantNew)
	}
}
