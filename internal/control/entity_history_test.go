package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	var out []AuditHistoryRecord
	for _, r := range f.rows {
		if !allowed[r.Action] {
			continue
		}
		if beforeID > 0 && r.ID >= beforeID {
			continue
		}
		if entityMatch != "" && !strings.Contains(strings.ToLower(r.Detail), strings.ToLower(entityMatch)) {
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

func TestEntityHistoryAssetEndpoint(t *testing.T) {
	rec := httptest.NewRecorder()
	entityHistoryScript(rec, httptest.NewRequest(http.MethodGet, "/assets/entity-history.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "entity-history-dialog") {
		t.Fatalf("unexpected entity-history.js response: %d", rec.Code)
	}
}
