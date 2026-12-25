package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"omb/internal/agent"
	"omb/internal/images"
	"omb/internal/unattend"
)

// editorStore is a store with one ready profile, its answers and an audit log.
type editorStore struct {
	*answerPageStore
	audit []string
}

func (s *editorStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	s.audit = append(s.audit, action+" "+result+" "+detail)
	return nil
}

func (s *editorStore) WindowsAnswer(_ context.Context, id int64) (WindowsAnswerVariant, error) {
	for _, a := range s.answers {
		if a.ID == id {
			return a, nil
		}
	}
	return WindowsAnswerVariant{}, os.ErrNotExist
}

// editorAgent stores answer files and gives them back.
type editorAgent struct {
	answerAgent
	files map[int64][]byte
}

func (a *editorAgent) PrepareWindowsAnswer(ctx context.Context, req agent.WindowsAnswerRequest) error {
	if a.files == nil {
		a.files = map[int64][]byte{}
	}
	a.files[req.ID] = req.XML
	return a.answerAgent.PrepareWindowsAnswer(ctx, req)
}

func (a *editorAgent) WindowsAnswerXML(_ context.Context, req agent.WindowsAnswerCheck) ([]byte, error) {
	if data, ok := a.files[req.ID]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

func editorServer(role, lang string) (*Server, *editorStore, *editorAgent) {
	store := &editorStore{answerPageStore: &answerPageStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Username: "u", Role: role, Enabled: true, Language: lang}},
	}}
	ag := &editorAgent{}
	return &Server{Store: store, WindowsAnswers: ag, Images: &fakeImagesAPI{catalog: images.Catalog{}}}, store, ag
}

func editorGet(s *Server, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	return res
}

func editorPost(s *Server, path string, form url.Values) *httptest.ResponseRecorder {
	form.Set("csrf", CSRFToken("test-token"))
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	return res
}

func labConfig() unattend.Config {
	c := unattend.Default()
	c.LanguageSettings = unattend.UnattendedLanguageSettings{
		ImageLanguage:      "ru-RU",
		LocaleAndKeyboard:  unattend.LocaleAndKeyboard{Locale: "ru-RU", Keyboard: "00000419"},
		LocaleAndKeyboard2: &unattend.LocaleAndKeyboard{Locale: "en-US", Keyboard: "00000409"},
		GeoLocation:        "203",
	}
	c.TimeZoneSettings = unattend.ExplicitTimeZoneSettings{TimeZone: "Russian Standard Time"}
	c.PESettings = unattend.DefaultPESettings{EditionSettings: unattend.UnattendedEditionSettings{Edition: "pro"}, BypassRequirementsCheck: true}
	c.AccountSettings = unattend.UnattendedAccountSettings{Accounts: []unattend.Account{{Name: "admin", Group: "Administrators"}}, AutoLogonSettings: unattend.OwnAutoLogonSettings{}, ObscurePasswords: true}
	c.WifiSettings = unattend.SkipWifiSettings{}
	c.BypassNetworkCheck = true
	c.LaunchToThisPC = true
	c.ShowFileExtensions = true
	return c
}

func labForm() url.Values {
	form := unattend.FormValues(labConfig())
	form.Set("title", "Windows 11 Lab")
	form.Set("folder", "Windows")
	return form
}

func TestEditorPageForEveryRole(t *testing.T) {
	for _, role := range []string{"admin", "operator", "observer"} {
		s, _, _ := editorServer(role, "ru")
		res := editorGet(s, "/answers/editor")
		body := res.Body.String()
		if res.Code != http.StatusOK || !strings.Contains(body, "Редактор файла ответов") || !strings.Contains(body, "Экспорт autounattend.xml") {
			t.Fatalf("%s: %d", role, res.Code)
		}
		if canSave := strings.Contains(body, `formaction="/answers/editor/save"`); canSave != (role != "observer") {
			t.Errorf("%s: save button shown=%t", role, canSave)
		}
	}
	s, _, _ := editorServer("observer", "ru")
	if res := editorPost(s, "/answers/editor/save", labForm()); res.Code != http.StatusForbidden {
		t.Fatalf("observer saved: %d", res.Code)
	}
}

func TestEditorDownloadAndSave(t *testing.T) {
	s, store, ag := editorServer("operator", "ru")
	form := labForm()
	form.Set("do", "download")
	res := editorPost(s, "/answers/editor", form)
	downloaded := res.Body.Bytes()
	if res.Code != http.StatusOK || !strings.Contains(res.Header().Get("Content-Disposition"), "autounattend.xml") || !strings.Contains(string(downloaded), `<Editor version="1"`) {
		t.Fatalf("download: %d %s", res.Code, res.Header())
	}
	res = editorPost(s, "/answers/editor/save", labForm())
	if res.Code != http.StatusSeeOther || len(store.answers) != 1 {
		t.Fatalf("save: %d %s", res.Code, res.Body.String())
	}
	if string(ag.files[7]) != string(downloaded) {
		t.Fatal("the agent got other bytes than the download")
	}
	if a := store.answers[0]; a.Title != "Windows 11 Lab" || len(a.Target.Architectures) == 0 || a.State != "ready" {
		t.Fatalf("answer %+v", a)
	}
	found := false
	for _, line := range store.audit {
		found = found || (strings.HasPrefix(line, "windows-answer.create ok") && strings.HasSuffix(line, "editor=1"))
	}
	if !found {
		t.Fatalf("audit %v", store.audit)
	}
	// Saved by the editor, the file opens exactly.
	page := editorGet(s, "/answers/7/edit")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "открыт без потерь") {
		t.Fatalf("edit page: %d", page.Code)
	}
}

func TestEditorEditSavesNewVariant(t *testing.T) {
	s, store, ag := editorServer("operator", "ru")
	editorPost(s, "/answers/editor/save", labForm())
	store.answers[0].ID = 3 // the stored one
	ag.files[3] = ag.files[7]
	delete(ag.files, 7)
	page := editorGet(s, "/answers/3/edit")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `name="source_id" value="3"`) {
		t.Fatalf("edit page: %d", page.Code)
	}
	form := labForm()
	form.Set("ComputerNameSettings.$type", "CustomComputerNameSettings")
	form.Set("ComputerNameSettings.CustomComputerNameSettings.Name", "LAB-01")
	form.Set("source_id", "3")
	res := editorPost(s, "/answers/editor/save", form)
	if res.Code != http.StatusSeeOther || len(store.answers) != 2 || store.answers[0].ID != 3 || store.answers[1].ID != 7 {
		t.Fatalf("save: %d %+v", res.Code, store.answers)
	}
	if !strings.Contains(string(ag.files[7]), "LAB-01") || strings.Contains(string(ag.files[3]), "LAB-01") {
		t.Fatal("the old file changed or the new one lacks the change")
	}
}

func TestEditorKeepsInputOnGeneratorError(t *testing.T) {
	s, store, _ := editorServer("operator", "ru")
	form := labForm()
	script := "echo " + strings.Repeat("x", 300)
	form.Set("PESettings.$type", "ScriptPESetttings")
	form.Set("PESettings.ScriptPESetttings.Script", script)
	form.Set("section", "disk")
	res := editorPost(s, "/answers/editor/save", form)
	body := res.Body.String()
	if res.Code != http.StatusUnprocessableEntity || !strings.Contains(body, "is too long") || !strings.Contains(body, script) || len(store.answers) != 0 {
		t.Fatalf("status %d, answers %d", res.Code, len(store.answers))
	}
	// Not a number: the field keeps what was typed.
	form = labForm()
	form.Set("PESettings.$type", "GeneratePESettings")
	form.Set("PESettings.GeneratePESettings.PartitionSettings.UnattendedPartitionSettings.SystemSize", "много")
	body = editorPost(s, "/answers/editor", form).Body.String()
	if !strings.Contains(body, "Нужно целое число в поле SystemSize") || !strings.Contains(body, `value="много"`) {
		t.Fatal("number error or typed value missing")
	}
}

func TestEditorRefusesFilesOver1MB(t *testing.T) {
	s, store, _ := editorServer("operator", "ru")
	form := labForm()
	form.Set("ScriptSettings.Scripts.0.Content", strings.Repeat("rem padding\n", 50000))
	form.Set("ScriptSettings.Scripts.0.Phase", "System")
	form.Set("ScriptSettings.Scripts.0.Type", "Cmd")
	res := editorPost(s, "/answers/editor/save", form)
	if res.Code != http.StatusRequestEntityTooLarge || !strings.Contains(res.Body.String(), "Файл больше 1 МБ") || len(store.answers) != 0 {
		t.Fatalf("status %d", res.Code)
	}
	form.Set("do", "download")
	if res := editorPost(s, "/answers/editor", form); res.Code != http.StatusOK || res.Header().Get("Content-Disposition") == "" {
		t.Fatalf("download refused: %d", res.Code)
	}
}

func TestEditorDiskDefaultsAndFixedIndexWarning(t *testing.T) {
	s, _, _ := editorServer("operator", "ru")
	form := unattend.FormValues(unattend.Default())
	form.Set("PESettings.$type", "GeneratePESettings")
	form.Set("PESettings.GeneratePESettings.InstallFromSettings.$type", "EditionInstallFromSettings")
	form.Set("PESettings.GeneratePESettings.InstallFromSettings.EditionInstallFromSettings.Edition", "pro")
	form.Set("section", "disk")

	// Default target disk for GeneratePESettings must be GeneratedTargetDiskSettings (not USB, fixed media).
	if got := form.Get("PESettings.GeneratePESettings.PartitionSettings.UnattendedPartitionSettings.TargetDiskSettings.$type"); got != "GeneratedTargetDiskSettings" {
		t.Fatalf("default TargetDiskSettings.$type = %q, want GeneratedTargetDiskSettings", got)
	}
	if form.Get("PESettings.GeneratePESettings.PartitionSettings.UnattendedPartitionSettings.TargetDiskSettings.GeneratedTargetDiskSettings.AssertInterfaceType") != "true" {
		t.Fatal("expected AssertInterfaceType=true by default")
	}
	if form.Get("PESettings.GeneratePESettings.PartitionSettings.UnattendedPartitionSettings.TargetDiskSettings.GeneratedTargetDiskSettings.AssertMediaType") != "true" {
		t.Fatal("expected AssertMediaType=true by default")
	}

	// Switching to FixedTargetDiskSettings must emit a disk warning about attached USB drives.
	form.Set("PESettings.GeneratePESettings.PartitionSettings.UnattendedPartitionSettings.TargetDiskSettings.$type", "FixedTargetDiskSettings")
	form.Set("PESettings.GeneratePESettings.PartitionSettings.UnattendedPartitionSettings.TargetDiskSettings.FixedTargetDiskSettings.Index", "0")
	body := editorPost(s, "/answers/editor", form).Body.String()
	if !strings.Contains(body, "Указан жёсткий номер диска 0") {
		t.Fatal("expected warning when FixedTargetDiskSettings is selected")
	}
}

func TestEditorSectionsRowsAndPreview(t *testing.T) {
	s, _, _ := editorServer("operator", "ru")
	form := labForm()
	form.Set("section", "accounts")
	form.Set("add", "AccountSettings.UnattendedAccountSettings.Accounts")
	body := editorPost(s, "/answers/editor", form).Body.String()
	if !strings.Contains(body, `data-section="accounts">`) || !strings.Contains(body, "AccountSettings.UnattendedAccountSettings.Accounts.3.Name") {
		t.Fatal("section or added row missing")
	}
	if strings.Contains(body, "ed-presets") {
		t.Fatal("preset bar should not be rendered")
	}
	if !strings.Contains(body, `data-code-preview data-preview-source="#ed-xml" data-lang="xml" data-title="autounattend.xml"`) {
		t.Fatal("expected XML button to open CodeMirror preview")
	}
	form = labForm()
	form.Set("do", "preview")
	res := editorPost(s, "/answers/editor", form)
	var preview struct {
		Error   string
		XML     string
		Summary []editorLine
		Marks   map[string]map[string]any
	}
	if err := json.Unmarshal(res.Body.Bytes(), &preview); err != nil || preview.Error != "" || !strings.Contains(preview.XML, "<unattend") || len(preview.Summary) == 0 || preview.Marks["accounts"]["mark"] != "changed" {
		t.Fatalf("preview %v %+v", err, preview)
	}
	// A removed row goes away.
	form = labForm()
	form.Set("AccountSettings.UnattendedAccountSettings.Accounts.1.Name", "extra")
	form.Set("AccountSettings.UnattendedAccountSettings.Accounts.1.Group", "Users")
	form.Set("AccountSettings.UnattendedAccountSettings.Accounts.1.remove", "true")
	form.Set("do", "download")
	if xml := editorPost(s, "/answers/editor", form).Body.String(); strings.Contains(xml, "<Name>extra</Name>") {
		t.Fatal("removed row is in the file")
	}
}

func TestEditorEnglishPageHasNoRussian(t *testing.T) {
	s, _, ag := editorServer("admin", "en")
	for _, path := range []string{"/answers/editor"} {
		body := editorGet(s, path).Body.String()
		if found := cyrillic.FindAllString(body, 5); len(found) > 0 {
			t.Errorf("%s has Russian text %q", path, found)
		}
	}
	// An opened foreign file, with its report.
	raw, err := os.ReadFile("../unattend/testdata/foreign/schneegans-old.xml")
	if err != nil {
		t.Fatal(err)
	}
	ag.files = map[int64][]byte{5: raw}
	store := s.Store.(*editorStore)
	store.answers = []WindowsAnswerVariant{{ID: 5, Title: "Old", Folder: "Windows", State: "ready"}}
	body := editorGet(s, "/answers/5/edit").Body.String()
	if !strings.Contains(body, "was not made by the editor") {
		t.Fatal("no import report")
	}
	if found := cyrillic.FindAllString(body, 5); len(found) > 0 {
		t.Errorf("opened file page has Russian text %q", found)
	}
}

func TestEditorScriptsEmptyStateAndDeleteButton(t *testing.T) {
	s, _, _ := editorServer("admin", "ru")
	body := editorGet(s, "/answers/editor").Body.String()
	if !strings.Contains(body, `data-scripts-empty`) || !strings.Contains(body, "Скрипты не добавлены") {
		t.Fatal("expected scripts empty state block on new editor")
	}
	if !strings.Contains(body, `<template data-row-template="ScriptSettings.Scripts">`) {
		t.Fatal("expected script row template for zero-row initialization")
	}
	if !strings.Contains(body, `data-scripts-table-wrap hidden><table class="ed-table" data-rows="ScriptSettings.Scripts"><thead>`) {
		t.Fatal("expected scripts table wrap to start hidden when there are no scripts")
	}
	if !strings.Contains(body, `<tbody></tbody></table>`) {
		t.Fatal("expected empty tbody when there are no scripts")
	}

	// When a script is present, the table is shown and includes the × delete button.
	form := labForm()
	form.Set("section", "scripts")
	form.Set("ScriptSettings.Scripts.0.Name", "Setup RDP")
	form.Set("ScriptSettings.Scripts.0.Content", "Write-Host ok")
	form.Set("ScriptSettings.Scripts.0.Phase", "System")
	form.Set("ScriptSettings.Scripts.0.Type", "Ps1")
	posted := editorPost(s, "/answers/editor", form).Body.String()
	if !strings.Contains(posted, `data-scripts-table-wrap><table class="ed-table" data-rows="ScriptSettings.Scripts">`) {
		t.Fatal("expected scripts table wrap to be visible when scripts exist")
	}
	if !strings.Contains(posted, `data-script-delete`) {
		t.Fatal("expected × delete button on script row")
	}

	// English localization check.
	sEN, _, _ := editorServer("admin", "en")
	bodyEN := editorGet(sEN, "/answers/editor").Body.String()
	if !strings.Contains(bodyEN, "No scripts added") {
		t.Fatal("expected English scripts empty state text")
	}
}

func TestEditorImportedScriptsAndCustomXMLCompactLayout(t *testing.T) {
	s, _, _ := editorServer("admin", "ru")

	// Empty custom components state on a fresh editor page.
	fresh := editorGet(s, "/answers/editor").Body.String()
	if !strings.Contains(fresh, "Кодировки UTF-8, UTF-16 и Windows-1251 определяются автоматически.") {
		t.Fatal("expected shortened encoding hint in scripts section")
	}
	if !strings.Contains(fresh, `data-components-empty`) || !strings.Contains(fresh, "Свои компоненты не добавлены") {
		t.Fatal("expected custom components empty state block")
	}
	if !strings.Contains(fresh, `<template data-row-template="Components">`) {
		t.Fatal("expected custom component row template")
	}
	if !strings.Contains(fresh, `data-components-table-wrap hidden><table class="ed-table" data-rows="Components"><thead>`) {
		t.Fatal("expected custom components table wrap to start hidden when empty")
	}

	// ImportedScripts + ExtraXML + custom Components present.
	form := labForm()
	form.Set("section", "scripts")
	form.Set("ImportedScripts.0.Name", "Specialize.ps1")
	form.Set("ImportedScripts.0.Phase", "System")
	form.Set("ImportedScripts.0.Content", "Write-Host 'one'\nWrite-Host 'two'")
	form.Set("ExtraXML.0.Pass", "oobeSystem")
	form.Set("ExtraXML.0.Component", "Microsoft-Windows-Shell-Setup")
	form.Set("ExtraXML.0.Path", "OOBE")
	form.Set("ExtraXML.0.XML", "<HideEULAPage>true</HideEULAPage>\n<ProtectYourPC>3</ProtectYourPC>")
	form.Set("Components.0.Key.Component", "Microsoft-Windows-Deployment")
	form.Set("Components.0.Key.Pass", "specialize")
	form.Set("Components.0.Value", "<RunSynchronous/>")

	posted := editorPost(s, "/answers/editor", form).Body.String()
	for _, want := range []string{
		`data-kept-block="ImportedScripts"`,
		`data-kept-undo="ImportedScripts"`,
		`data-kept-label="Specialize.ps1"`,
		`<span class="chip">Система</span>`,
		`data-code-preview data-lang="powershell" data-title="Specialize.ps1"`,
		`data-kept-block="ExtraXML"`,
		`data-kept-undo="ExtraXML"`,
		`Microsoft-Windows-Shell-Setup / OOBE`,
		`<span class="chip mono">oobeSystem</span>`,
		`data-code-preview data-lang="xml" data-title="Microsoft-Windows-Shell-Setup / OOBE"`,
		`data-components-table-wrap><table class="ed-table" data-rows="Components">`,
		`data-component-delete`,
	} {
		if !strings.Contains(posted, want) {
			t.Errorf("expected %q in rendered editor page", want)
		}
	}

	// English localization check for both sections.
	sEN, _, _ := editorServer("admin", "en")
	postedEN := editorPost(sEN, "/answers/editor", form).Body.String()
	for _, want := range []string{
		"UTF-8, UTF-16, and Windows-1251 encodings are detected automatically.",
		"From the original file",
		"Read-only · kept on build",
		"Read-only · overrides form settings",
		"No custom components added",
		"Add component",
	} {
		if !strings.Contains(postedEN, want) {
			t.Errorf("expected English text %q in rendered editor page", want)
		}
	}
	if found := cyrillic.FindAllString(postedEN, 5); len(found) > 0 {
		t.Errorf("English editor page with imported scripts and custom XML contains Cyrillic: %q", found)
	}
}

func TestEditorMoreOptionsSubtabsNoDetails(t *testing.T) {
	s, _, _ := editorServer("admin", "ru")
	fresh := editorGet(s, "/answers/editor").Body.String()
	for _, forbidden := range []string{"<details", "<summary", "step-more"} {
		if strings.Contains(fresh, forbidden) {
			t.Errorf("answer editor must not render %q", forbidden)
		}
	}
	for _, want := range []string{
		`data-subtabs="disk"`,
		`data-subpanel="disk:main"`,
		`data-subpanel="disk:more"`,
		`data-subtabs="accounts"`,
		`data-subpanel="accounts:main"`,
		`data-subpanel="accounts:more"`,
		`data-subtabs="explorer"`,
		`data-subpanel="explorer:main"`,
		`data-subpanel="explorer:more"`,
		`data-subtabs="look"`,
		`data-subpanel="look:main"`,
		`data-subpanel="look:more"`,
	} {
		if !strings.Contains(fresh, want) {
			t.Errorf("expected %q in rendered editor page", want)
		}
	}

	// Modify options in secondary sub-tabs and check both HTML badges and JSON preview marks.
	form := labForm()
	form.Set("PasswordExpirationSettings.$type", "UnlimitedPasswordExpirationSettings")
	form.Set("StartPinsSettings.$type", "EmptyStartPinsSettings")
	form.Set("TaskbarIcons.$type", "EmptyTaskbarIcons")
	form.Set("TurnOffSystemSounds", "true")

	posted := editorPost(s, "/answers/editor", form).Body.String()
	for _, want := range []string{
		`data-subtab-count="accounts">1</span>`,
		`data-subtab-count="explorer">2</span>`,
		`data-subtab-count="look">1</span>`,
	} {
		if !strings.Contains(posted, want) {
			t.Errorf("expected subtab counter %q in rendered editor page", want)
		}
	}

	previewForm := url.Values{}
	for k, vals := range form {
		previewForm[k] = append([]string(nil), vals...)
	}
	previewForm.Set("do", "preview")
	rec := editorPost(s, "/answers/editor", previewForm)
	var resp struct {
		Marks map[string]struct {
			More int `json:"more"`
		} `json:"marks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode preview json: %v", err)
	}
	if resp.Marks["accounts"].More != 1 || resp.Marks["explorer"].More != 2 || resp.Marks["look"].More != 1 {
		t.Fatalf("unexpected more counts in preview marks: %+v", resp.Marks)
	}

	// English localization check.
	sEN, _, _ := editorServer("admin", "en")
	freshEN := editorGet(sEN, "/answers/editor").Body.String()
	for _, want := range []string{"Main", "Advanced", "Password policy", "Pins and icons", "Effects and input"} {
		if !strings.Contains(freshEN, want) {
			t.Errorf("expected English subtab label %q", want)
		}
	}
	if found := cyrillic.FindAllString(freshEN, 5); len(found) > 0 {
		t.Errorf("English editor page with subtabs contains Cyrillic: %q", found)
	}
}
