package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type fakeInstallRestoreStore struct {
	Storage
	installations []Installation
	revs          map[int64]InstallationRevision
	answers       map[int64]WindowsAnswerVariant
	swPkgs        map[int64]SoftwarePackage
	swBundles     map[int64]SoftwareBundle
	instSw        map[int64][]InstallationSoftwareItem
	savedItem     *Installation
	savedOpts     *InstallationSaveOptions
	audits        []string
}

func (f *fakeInstallRestoreStore) Installations(_ context.Context) ([]Installation, error) {
	return f.installations, nil
}
func (f *fakeInstallRestoreStore) WindowsAnswer(_ context.Context, id int64) (WindowsAnswerVariant, error) {
	v, ok := f.answers[id]
	if !ok {
		return WindowsAnswerVariant{}, pgx.ErrNoRows
	}
	return v, nil
}
func (f *fakeInstallRestoreStore) MenuDraft(_ context.Context) (MenuDraft, bool, error) {
	return MenuDraft{}, false, nil
}
func (f *fakeInstallRestoreStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	f.audits = append(f.audits, action+":"+result+":"+detail)
	return nil
}
func (f *fakeInstallRestoreStore) InstallationRevision(_ context.Context, _ int64, version int64) (InstallationRevision, error) {
	r, ok := f.revs[version]
	if !ok {
		return InstallationRevision{}, pgx.ErrNoRows
	}
	return r, nil
}
func (f *fakeInstallRestoreStore) InstallationHistory(_ context.Context, _ int64, _ int64, _ int) (InstallationHistoryPage, error) {
	var maxV int64
	for v := range f.revs {
		if v > maxV {
			maxV = v
		}
	}
	return InstallationHistoryPage{LatestVersion: maxV}, nil
}
func (f *fakeInstallRestoreStore) LatestInstallationEdits(_ context.Context, _ []int64) (map[int64]InstallationLatestEdit, error) {
	return nil, nil
}
func (f *fakeInstallRestoreStore) SaveInstallation(_ context.Context, item Installation, opts InstallationSaveOptions) (Installation, bool, error) {
	cp := item
	ocp := opts
	f.savedItem = &cp
	f.savedOpts = &ocp
	var maxV int64
	for v := range f.revs {
		if v > maxV {
			maxV = v
		}
	}
	f.revs[maxV+1] = InstallationRevision{
		InstallationID:      item.ID,
		Version:             maxV + 1,
		Kind:                InstallationRevisionRestored,
		RestoredFromVersion: opts.RestoredFromVersion,
	}
	return item, true, nil
}

// SoftwareStore subset
func (f *fakeInstallRestoreStore) ListSoftwarePackages(_ context.Context) ([]SoftwarePackage, error) {
	var out []SoftwarePackage
	for _, p := range f.swPkgs {
		out = append(out, p)
	}
	return out, nil
}
func (f *fakeInstallRestoreStore) GetSoftwarePackage(_ context.Context, id int64) (SoftwarePackage, bool, error) {
	p, ok := f.swPkgs[id]
	return p, ok, nil
}
func (f *fakeInstallRestoreStore) GetSoftwarePackageBySlug(_ context.Context, _ string) (SoftwarePackage, bool, error) {
	return SoftwarePackage{}, false, nil
}
func (f *fakeInstallRestoreStore) CreateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	return p, nil
}
func (f *fakeInstallRestoreStore) UpdateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	return p, nil
}
func (f *fakeInstallRestoreStore) UpdateSoftwarePackageFiles(_ context.Context, _ int64, _ []SoftwarePackageFile, _ int64, _ string) (SoftwarePackage, error) {
	return SoftwarePackage{}, nil
}
func (f *fakeInstallRestoreStore) DeleteSoftwarePackage(_ context.Context, _ int64) error { return nil }
func (f *fakeInstallRestoreStore) ListSoftwareBundles(_ context.Context) ([]SoftwareBundle, error) {
	var out []SoftwareBundle
	for _, b := range f.swBundles {
		out = append(out, b)
	}
	return out, nil
}
func (f *fakeInstallRestoreStore) GetSoftwareBundle(_ context.Context, id int64) (SoftwareBundle, bool, error) {
	b, ok := f.swBundles[id]
	return b, ok, nil
}
func (f *fakeInstallRestoreStore) CreateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	return b, nil
}
func (f *fakeInstallRestoreStore) UpdateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	return b, nil
}
func (f *fakeInstallRestoreStore) DeleteSoftwareBundle(_ context.Context, _ int64) error { return nil }
func (f *fakeInstallRestoreStore) ListInstallationSoftwareItems(_ context.Context, instID int64) ([]InstallationSoftwareItem, error) {
	return f.instSw[instID], nil
}
func (f *fakeInstallRestoreStore) ListAllInstallationSoftwareItems(_ context.Context) (map[int64][]InstallationSoftwareItem, error) {
	return f.instSw, nil
}
func (f *fakeInstallRestoreStore) SetInstallationSoftwareItems(_ context.Context, instID int64, items []InstallationSoftwareItem) error {
	f.instSw[instID] = items
	return nil
}

func TestInstallationHistory_SoftwarePackagesDiff(t *testing.T) {
	before := installationSnapshot{
		Title: "Win 11",
		SoftwarePackages: []InstallationChangeValue{
			{Key: "1", Label: "7-Zip"},
		},
	}
	after := installationSnapshot{
		Title: "Win 11",
		SoftwarePackages: []InstallationChangeValue{
			{Key: "2", Label: "Telegram"},
		},
	}
	changes := diffInstallationSnapshots(before, after)
	if len(changes) != 2 {
		t.Fatalf("expected 2 software changes, got %+v", changes)
	}
	vAdd := buildInstallationChangeView("ru", changes[0])
	vRem := buildInstallationChangeView("ru", changes[1])
	if vAdd.Prefix != "Добавлен пакет ПО" || vRem.Prefix != "Удалён пакет ПО" {
		t.Fatalf("unexpected change views: add=%+v rem=%+v", vAdd, vRem)
	}
}

func TestInstallationRestore_PreflightAndRestore(t *testing.T) {
	st := &fakeInstallRestoreStore{
		installations: []Installation{
			{ID: 5, BootProfileID: 10, Title: "Win 11 New", Folder: "os", AnswerID: 2},
		},
		answers: map[int64]WindowsAnswerVariant{
			1: {ID: 1, Title: "Win XML v1", State: "ready"},
			2: {ID: 2, Title: "Win XML v2", State: "ready"},
		},
		swPkgs: map[int64]SoftwarePackage{
			100: {ID: 100, Name: "7-Zip"},
			200: {ID: 200, Name: "Telegram"},
		},
		instSw: map[int64][]InstallationSoftwareItem{
			5: {{Kind: InstallationSoftwareKindPackage, PackageID: 200}},
		},
		revs: map[int64]InstallationRevision{
			1: {
				InstallationID: 5, Version: 1, ChangedAt: time.Now(), ActorName: "admin", Kind: InstallationRevisionCreated,
				HasSnapshot: true,
				Snapshot: &InstallationRevisionSnapshot{
					BootProfileID: 10, Title: "Win 11 Old", Folder: "os", AnswerID: 1, SoftwarePackageIDs: []int64{100},
				},
			},
			2: {
				InstallationID: 5, Version: 2, ChangedAt: time.Now(), ActorName: "admin", Kind: InstallationRevisionEdited,
				HasSnapshot: true,
				Snapshot: &InstallationRevisionSnapshot{
					BootProfileID: 10, Title: "Win 11 New", Folder: "os", AnswerID: 2, SoftwarePackageIDs: []int64{200},
				},
			},
		},
	}
	srv := &Server{Store: st}

	// 1. Restore check passes when all resources exist.
	rec := httptest.NewRecorder()
	req := newScriptRevTestRequest(http.MethodGet, "/installations/5/revisions/1/restore-check", "admin", nil)
	req.SetPathValue("id", "5")
	req.SetPathValue("version", "1")
	srv.installationRevisionRestoreCheck(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore-check status=%d body=%s", rec.Code, rec.Body.String())
	}
	var chk struct {
		OK         bool                            `json:"ok"`
		CanRestore bool                            `json:"can_restore"`
		Missing    []string                        `json:"missing"`
		Changes    []installationRestoreChangeJSON `json:"changes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &chk); err != nil || !chk.OK || !chk.CanRestore || len(chk.Missing) != 0 || len(chk.Changes) == 0 {
		t.Fatalf("unexpected restore-check response: %s", rec.Body.String())
	}

	// 2. Delete software package #100 -> preflight blocks restore with 409.
	delete(st.swPkgs, 100)
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodPost, "/installations/5/revisions/1/restore", "admin", nil)
	req.SetPathValue("id", "5")
	req.SetPathValue("version", "1")
	srv.installationRevisionRestore(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "#100") {
		t.Fatalf("expected 409 mentioning #100, got %d: %s", rec.Code, rec.Body.String())
	}
	if st.savedItem != nil {
		t.Fatal("SaveInstallation must not be called when resources are missing")
	}

	// 3. Re-add software package #100 -> restore succeeds and records RestoredFromVersion=1.
	st.swPkgs[100] = SoftwarePackage{ID: 100, Name: "7-Zip"}
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodPost, "/installations/5/revisions/1/restore", "operator", nil)
	req.SetPathValue("id", "5")
	req.SetPathValue("version", "1")
	srv.installationRevisionRestore(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	if st.savedItem == nil || st.savedItem.Title != "Win 11 Old" || st.savedItem.AnswerID != 1 {
		t.Fatalf("unexpected saved item: %+v", st.savedItem)
	}
	if st.savedOpts == nil || st.savedOpts.RestoredFromVersion != 1 || len(st.savedOpts.SoftwareItems) != 1 || st.savedOpts.SoftwareItems[0].PackageID != 100 {
		t.Fatalf("unexpected saved opts: %+v", st.savedOpts)
	}
}

func TestInstallationHistoryAssetEndpoint(t *testing.T) {
	rec := httptest.NewRecorder()
	installationHistoryScript(rec, httptest.NewRequest(http.MethodGet, "/assets/installation-history.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "installation-restore-dialog") {
		t.Fatalf("unexpected installation-history.js response: %d", rec.Code)
	}
}
