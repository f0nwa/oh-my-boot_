package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fakeEntityHistStore struct {
	Storage
	rows []AuditHistoryRecord
}

func (f *fakeEntityHistStore) ListAuditByActions(_ context.Context, actions []string, entityMatch, query string, beforeID int64, limit int) ([]AuditHistoryRecord, bool, error) {
	allowed := map[string]bool{}
	for _, a := range actions {
		allowed[a] = true
	}
	var entityRe *regexp.Regexp
	if entityMatch != "" {
		entityRe = regexp.MustCompile(`(?i)` + entityHistoryMatchPattern(entityMatch))
	}
	var out []AuditHistoryRecord
	for _, r := range f.rows {
		if !allowed[r.Action] {
			continue
		}
		if beforeID > 0 && r.ID >= beforeID {
			continue
		}
		if entityRe != nil && !entityRe.MatchString(r.Detail) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(r.Detail+" "+r.Action+" "+r.ActorName), strings.ToLower(query)) {
			continue
		}
		out = append(out, r)
	}
	hasMore := false
	if len(out) > limit {
		hasMore = true
		out = out[:limit]
	}
	return out, hasMore, nil
}

func TestEntityHistoryAPI_ScopesPermissionsAndFilters(t *testing.T) {
	st := &fakeEntityHistStore{
		rows: []AuditHistoryRecord{
			{ID: 3, OccurredAt: time.Now(), ActorName: "admin", Action: "software.upload", Result: "ok", Detail: "7zip-x64 7z.msi"},
			{ID: 2, OccurredAt: time.Now(), ActorName: "operator1", Action: "software.create", Result: "ok", Detail: "telegram"},
			{ID: 1, OccurredAt: time.Now(), ActorName: "admin", Action: "user.create", Result: "ok", Detail: "operator2"},
		},
	}
	srv := &Server{Store: st}

	// 1. Observer can view software history filtered by entity slug.
	rec := httptest.NewRecorder()
	req := newScriptRevTestRequest(http.MethodGet, "/history/software?entity=7zip-x64", "observer", nil)
	req.SetPathValue("scope", "software")
	srv.entityHistoryAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("software history status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK    bool                   `json:"ok"`
		Items []entityHistoryRowJSON `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK || len(resp.Items) != 1 || resp.Items[0].Label != "Загружены файлы пакета ПО" {
		t.Fatalf("unexpected software history response: %s", rec.Body.String())
	}

	// 2. Observer gets 403 for admin-only scope "users".
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodGet, "/history/users", "observer", nil)
	req.SetPathValue("scope", "users")
	srv.entityHistoryAPI(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for observer on users history, got %d", rec.Code)
	}

	// 3. Admin can view "users" history.
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodGet, "/history/users", "admin", nil)
	req.SetPathValue("scope", "users")
	srv.entityHistoryAPI(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Создан пользователь") {
		t.Fatalf("unexpected admin users history: %d %s", rec.Code, rec.Body.String())
	}
}

func TestEntityHistoryAPI_OSDriverActionsComplete(t *testing.T) {
	now := time.Now()
	st := &fakeEntityHistStore{
		rows: []AuditHistoryRecord{
			{ID: 5, OccurredAt: now, ActorName: "admin", Action: "os_drivers.toggle_pack", Result: "ok", Detail: "id=3 slug=qemu enabled=true"},
			{ID: 4, OccurredAt: now, ActorName: "admin", Action: "os_drivers.toggle_batch", Result: "ok", Detail: "ids=3,4 slugs=qemu,qemu-vm enabled=false count=2"},
			{ID: 3, OccurredAt: now, ActorName: "admin", Action: "os_drivers.delete_infs", Result: "ok", Detail: "id=4 slug=qemu-vm deleted=virtio/qemupciserial inf=8 files=23 size=663850"},
			{ID: 2, OccurredAt: now, ActorName: "operator", Action: "os_drivers.move_infs", Result: "ok", Detail: "id=4 slug=qemu-vm target=net moved=virtio/netkvm"},
			{ID: 1, OccurredAt: now, ActorName: "operator", Action: "os_drivers.create_folder", Result: "ok", Detail: "id=4 slug=qemu-vm folder=net"},
		},
	}
	srv := &Server{Store: st}

	wantLabels := map[string]string{
		"os_drivers.toggle_pack":   "Переключён пакет драйверов ОС",
		"os_drivers.toggle_batch":  "Массовое переключение пакетов драйверов ОС",
		"os_drivers.delete_infs":   "Удалены драйверы (INF) из пакета драйверов ОС",
		"os_drivers.move_infs":     "Перенесены драйверы (INF) в пакете драйверов ОС",
		"os_drivers.create_folder": "Создана подпапка в пакете драйверов ОС",
	}

	// Token-boundary check: entity=qemu must not match qemu-vm rows.
	rec := httptest.NewRecorder()
	req := newScriptRevTestRequest(http.MethodGet, "/history/os_drivers?entity=qemu", "observer", nil)
	req.SetPathValue("scope", "os_drivers")
	srv.entityHistoryAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("os_drivers(qemu) status=%d body=%s", rec.Code, rec.Body.String())
	}
	var qemuResp struct {
		OK    bool                   `json:"ok"`
		Items []entityHistoryRowJSON `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &qemuResp); err != nil {
		t.Fatalf("unmarshal qemu resp: %v", err)
	}
	if len(qemuResp.Items) != 2 || qemuResp.Items[0].ID != 5 || qemuResp.Items[1].ID != 4 {
		t.Fatalf("entity=qemu should match only id=5 and id=4, got: %s", rec.Body.String())
	}

	for _, scope := range []string{"os_drivers", "drivers"} {
		rec := httptest.NewRecorder()
		req := newScriptRevTestRequest(http.MethodGet, "/history/"+scope+"?entity=qemu-vm", "observer", nil)
		req.SetPathValue("scope", scope)
		srv.entityHistoryAPI(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s history status=%d body=%s", scope, rec.Code, rec.Body.String())
		}
		var resp struct {
			OK    bool                   `json:"ok"`
			Items []entityHistoryRowJSON `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s unmarshal: %v", scope, err)
		}
		if len(resp.Items) != 4 {
			t.Fatalf("%s: got %d items, want 4: %s", scope, len(resp.Items), rec.Body.String())
		}
		for _, item := range resp.Items {
			want := wantLabels[item.Action]
			if item.Label != want {
				t.Fatalf("%s action %s: got label %q, want %q", scope, item.Action, item.Label, want)
			}
			if en := translate("en", want); en == "" || en == want {
				t.Fatalf("missing English translation for history label %q", want)
			}
		}
	}
}

func TestEntityHistoryAPI_AdditionalScopesComplete(t *testing.T) {
	now := time.Now()
	st := &fakeEntityHistStore{
		rows: []AuditHistoryRecord{
			{ID: 8, OccurredAt: now, ActorName: "admin", Action: "software.rescan", Result: "ok", Detail: "slug=7zip-x64 files=2 bytes=1024"},
			{ID: 7, OccurredAt: now, ActorName: "admin", Action: "linux-source.inspect", Result: "ok", Detail: "id=10 family=debian_repo"},
			{ID: 6, OccurredAt: now, ActorName: "admin", Action: "memtest-source.inspect", Result: "ok", Detail: "id=11"},
			{ID: 5, OccurredAt: now, ActorName: "admin", Action: "iso.migrate_start", Result: "ok", Detail: "1 a.iso -> 2"},
			{ID: 4, OccurredAt: now, ActorName: "admin", Action: "iso.migrate_cancel", Result: "ok", Detail: "job-1"},
			{ID: 3, OccurredAt: now, ActorName: "admin", Action: "boot-wim.delete", Result: "ok", Detail: "id=5 delete_file=true"},
			{ID: 2, OccurredAt: now, ActorName: "admin", Action: "install-wim.delete", Result: "ok", Detail: "id=6 delete_file=false"},
			{ID: 1, OccurredAt: now, ActorName: "admin", Action: "storage.local_dir.delete", Result: "ok", Detail: "3"},
		},
	}
	srv := &Server{Store: st}

	checks := []struct {
		scope string
		want  int
	}{
		{scope: "software", want: 1},
		{scope: "images", want: 6},
		{scope: "storages", want: 1},
	}
	for _, tc := range checks {
		rec := httptest.NewRecorder()
		req := newScriptRevTestRequest(http.MethodGet, "/history/"+tc.scope, "observer", nil)
		req.SetPathValue("scope", tc.scope)
		srv.entityHistoryAPI(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", tc.scope, rec.Code, rec.Body.String())
		}
		var resp struct {
			OK    bool                   `json:"ok"`
			Items []entityHistoryRowJSON `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s unmarshal: %v", tc.scope, err)
		}
		if len(resp.Items) != tc.want {
			t.Fatalf("%s: got %d items, want %d: %s", tc.scope, len(resp.Items), tc.want, rec.Body.String())
		}
		for _, item := range resp.Items {
			if item.Label == item.Action {
				t.Fatalf("%s action %s missing Russian label", tc.scope, item.Action)
			}
			if en := translate("en", item.Label); en == "" || en == item.Label {
				t.Fatalf("%s label %q missing English translation", tc.scope, item.Label)
			}
		}
	}
}

func TestEntityHistoryAssetEndpoint(t *testing.T) {
	rec := httptest.NewRecorder()
	entityHistoryScript(rec, httptest.NewRequest(http.MethodGet, "/assets/entity-history.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "entity-history-dialog") {
		t.Fatalf("unexpected entity-history.js response: %d", rec.Code)
	}
}
