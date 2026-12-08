package control

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type historyUIStore struct {
	*newInstallStore
	historyByID map[int64][]InstallationRevision
	historyErr  error
}

func (s *historyUIStore) SaveInstallation(_ context.Context, item Installation, opts InstallationSaveOptions) (Installation, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item.ID == 0 {
		item.ID = 100 + int64(len(s.installations))
		s.installations = append(s.installations, item)
		s.historyByID[item.ID] = []InstallationRevision{
			{
				InstallationID: item.ID,
				Version:        1,
				ChangedAt:      time.Date(2026, 12, 4, 11, 10, 0, 0, time.UTC),
				ActorName:      opts.Actor.Username,
				Kind:           InstallationRevisionCreated,
			},
		}
		return item, true, nil
	}
	for i := range s.installations {
		if s.installations[i].ID == item.ID {
			prev := s.installations[i]
			s.installations[i] = item
			var changes []InstallationChange
			if prev.Folder != item.Folder {
				changes = append(changes, InstallationChange{
					Field: InstallationFieldFolder,
					Op:    InstallationChangeChanged,
					Old:   &InstallationChangeValue{Key: prev.Folder, Label: prev.Folder},
					New:   &InstallationChangeValue{Key: item.Folder, Label: item.Folder},
				})
			}
			if prev.Title != item.Title {
				changes = append(changes, InstallationChange{
					Field: InstallationFieldTitle,
					Op:    InstallationChangeChanged,
					Old:   &InstallationChangeValue{Key: prev.Title, Label: prev.Title},
					New:   &InstallationChangeValue{Key: item.Title, Label: item.Title},
				})
			}
			if len(changes) == 0 {
				return item, false, nil
			}
			ver := int64(len(s.historyByID[item.ID]) + 1)
			s.historyByID[item.ID] = append(s.historyByID[item.ID], InstallationRevision{
				InstallationID: item.ID,
				Version:        ver,
				ChangedAt:      time.Date(2026, 12, 4, 14, 32, 0, 0, time.UTC),
				ActorName:      opts.Actor.Username,
				Kind:           InstallationRevisionEdited,
				Changes:        changes,
			})
			return item, true, nil
		}
	}
	return Installation{}, false, errors.New("not found")
}

func (s *historyUIStore) InstallationHistory(_ context.Context, installationID, throughVersion int64, limit int) (InstallationHistoryPage, error) {
	if s.historyErr != nil {
		return InstallationHistoryPage{}, s.historyErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.historyByID[installationID]
	var filtered []InstallationRevision
	var hasNewer bool
	for i := len(all) - 1; i >= 0; i-- {
		if throughVersion > 0 && all[i].Version > throughVersion {
			hasNewer = true
			continue
		}
		filtered = append(filtered, all[i])
	}
	page := InstallationHistoryPage{ThroughVersion: throughVersion, HasNewer: hasNewer}
	if len(filtered) > limit {
		page.HasMore = true
		filtered = filtered[:limit]
		page.NextVersion = filtered[len(filtered)-1].Version - 1
	}
	page.Revisions = filtered
	return page, nil
}

func (s *historyUIStore) LatestInstallationEdits(_ context.Context, installationIDs []int64) (map[int64]InstallationLatestEdit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[int64]InstallationLatestEdit{}
	for _, id := range installationIDs {
		revs := s.historyByID[id]
		for i := len(revs) - 1; i >= 0; i-- {
			if revs[i].Kind == InstallationRevisionEdited {
				out[id] = InstallationLatestEdit{
					InstallationID: id,
					Version:        revs[i].Version,
					ChangedAt:      revs[i].ChangedAt,
					ActorName:      revs[i].ActorName,
				}
				break
			}
		}
	}
	return out, nil
}

func TestInstallationHistoryUICardAndTable(t *testing.T) {
	SetServerTimezone("UTC")
	t.Cleanup(func() { SetServerTimezone("") })

	baseSrv, baseStore := newInstallServer(t)
	hStore := &historyUIStore{
		newInstallStore: baseStore,
		historyByID:     map[int64][]InstallationRevision{},
	}
	hStore.bootProfiles = []BootProfile{
		{ID: 1, Kind: BootProfileWindowsISO, Title: "Windows 11 26H2", WindowsProfileID: 10},
	}
	hStore.profiles = []WindowsProfile{
		{ID: 10, WindowsProfileSource: WindowsProfileSource{StorageID: 1, Path: "win11.iso", Title: "Windows 11 26H2"}, State: "ready"},
	}
	hStore.installations = []Installation{
		{ID: 8, BootProfileID: 1, Title: "Win11 VirtIO", Folder: "Windows/Tests"},
		{ID: 9, BootProfileID: 1, Title: "Win11 Legacy", Folder: "Windows"},
	}
	hStore.historyByID[8] = []InstallationRevision{
		{
			InstallationID: 8, Version: 1,
			ChangedAt: time.Date(2026, 12, 4, 11, 10, 0, 0, time.UTC),
			ActorName: "vlad", Kind: InstallationRevisionCreated,
		},
		{
			InstallationID: 8, Version: 2,
			ChangedAt: time.Date(2026, 12, 4, 12, 6, 0, 0, time.UTC),
			ActorName: "petrova", Kind: InstallationRevisionEdited,
			Changes: []InstallationChange{
				{Field: InstallationFieldFolder, Op: InstallationChangeChanged, Old: &InstallationChangeValue{Key: "Windows"}, New: &InstallationChangeValue{Key: "Windows/Tests"}},
			},
		},
		{
			InstallationID: 8, Version: 3,
			ChangedAt: time.Date(2026, 12, 4, 14, 32, 0, 0, time.UTC),
			ActorName: "ivanov", Kind: InstallationRevisionEdited,
			Changes: []InstallationChange{
				{Field: InstallationFieldWinPEDriver, Op: InstallationChangeAdded, New: &InstallationChangeValue{Key: "sha:vioscsi.inf", Label: "vioscsi"}},
				{Field: InstallationFieldScript, Op: InstallationChangeRemoved, Old: &InstallationChangeValue{Key: "win:5", Label: "Lab XML"}},
			},
		},
	}
	baseSrv.Store = hStore

	// 1. Card with history renders after #after-install-step.
	rec := authedGet(t, baseSrv, "/installations/8/edit")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /installations/8/edit = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	afterIdx := strings.Index(body, `id="after-install-step"`)
	histIdx := strings.Index(body, `id="installation-history"`)
	if afterIdx < 0 || histIdx < 0 || histIdx < afterIdx {
		t.Fatalf("history block not placed after after-install-step (after=%d hist=%d)", afterIdx, histIdx)
	}
	for _, want := range []string{
		`id="installation-revision-3"`,
		`Версия 3 · ivanov`,
		`Добавлен драйвер`,
		`<code>vioscsi</code>`,
		`Удалён скрипт установки`,
		`«Lab XML»`,
		`Загрузка создана`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in card HTML", want)
		}
	}

	// 2. Card without revisions shows empty state.
	rec = authedGet(t, baseSrv, "/installations/9/edit")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "История появится после первого изменения загрузки.") {
		t.Fatalf("legacy card empty state missing: code=%d", rec.Code)
	}

	// 3. Create page does NOT show history block.
	rec = authedGet(t, baseSrv, "/installations/new")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `id="installation-history"`) {
		t.Fatalf("create page should not show history block: code=%d", rec.Code)
	}

	// 4. Table shows "Создана" and "Изменена" columns (without "Каталог" or inline "Автор загрузки:"),
	// links editor to exact version, and supports ?q=ivanov.
	rec = authedGet(t, baseSrv, "/installations?q=ivanov")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /installations?q=ivanov = %d", rec.Code)
	}
	tableHTML := rec.Body.String()
	wantLink := `/installations/8/edit?history_version=3#installation-revision-3`
	if !strings.Contains(tableHTML, wantLink) || strings.Contains(tableHTML, "Win11 Legacy") {
		t.Fatalf("expected filtered row with %q in table", wantLink)
	}
	for _, want := range []string{`>Создана</a></th>`, `>Изменена</a></th>`} {
		if !strings.Contains(tableHTML, want) {
			t.Fatalf("missing %q in /installations table", want)
		}
	}
	for _, unwanted := range []string{`>Каталог</a></th>`, `Автор загрузки:`} {
		if strings.Contains(tableHTML, unwanted) {
			t.Fatalf("unexpected %q in /installations table", unwanted)
		}
	}

	// 5. Opening ?history_version=2 shows v2 and "Показать последние изменения".
	rec = authedGet(t, baseSrv, "/installations/8/edit?history_version=2")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET ?history_version=2 = %d", rec.Code)
	}
	v2Body := rec.Body.String()
	if strings.Contains(v2Body, `id="installation-revision-3"`) || !strings.Contains(v2Body, `id="installation-revision-2"`) || !strings.Contains(v2Body, "Показать последние изменения") {
		t.Fatalf("unexpected ?history_version=2 output")
	}

	// 6. Invalid history_version returns 400.
	rec = authedGet(t, baseSrv, "/installations/8/edit?history_version=abc")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid history_version = %d, want 400", rec.Code)
	}

	// 7. Observer sees editor name without link and cannot open /edit.
	obsDraft := newDraftStore(t, "observer", nil)
	obsDraft.profiles = hStore.profiles
	obsSrv, _ := draftServer(t, obsDraft)
	obsStore := &historyUIStore{
		newInstallStore: &newInstallStore{
			draftStore:    obsDraft,
			bootProfiles:  hStore.bootProfiles,
			installations: hStore.installations,
		},
		historyByID: hStore.historyByID,
	}
	obsSrv.Store = obsStore
	rec = authedGet(t, obsSrv, "/installations")
	obsHTML := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(obsHTML, `<span class="answer-who">ivanov</span>`) || strings.Contains(obsHTML, wantLink) {
		t.Fatalf("observer table should show plain editor without link: code=%d", rec.Code)
	}
	rec = authedGet(t, obsSrv, "/installations/8/edit")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("observer GET /edit = %d, want 403", rec.Code)
	}

	// 8. Edit via POST updates history and table immediately without publishing.
	form := url.Values{
		"boot_profile_id":      {"1"},
		"title":                {"Win11 VirtIO"},
		"folder":               {"Windows/Prod"},
		"after_install_server": {"inherit"},
		"after_install_client": {"inherit"},
		"os_drivers_mode":      {"off"},
	}
	rec = menuPost(t, baseSrv, "/installations/8", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /installations/8 = %d: %s", rec.Code, rec.Body.String())
	}
	if got := len(hStore.historyByID[8]); got != 4 {
		t.Fatalf("expected 4 revisions after POST edit, got %d", got)
	}

	// 9. History load error renders distinct error state.
	hStore.historyErr = errors.New("db down")
	rec = authedGet(t, baseSrv, "/installations/8/edit")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Не удалось загрузить историю изменений.") {
		t.Fatalf("expected load error state, code=%d", rec.Code)
	}
}
