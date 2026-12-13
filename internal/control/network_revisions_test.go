package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"omb/internal/network"

	"github.com/jackc/pgx/v5"
)

type fakeNetRevStore struct {
	Storage
	revs   []NetworkConfigRevision
	audits []string
}

func (f *fakeNetRevStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	f.audits = append(f.audits, action+":"+result+":"+detail)
	return nil
}

func (f *fakeNetRevStore) RecordNetworkRevision(_ context.Context, rev NetworkConfigRevision) (NetworkConfigRevision, error) {
	var maxV int64
	for _, r := range f.revs {
		if r.Version > maxV {
			maxV = r.Version
		}
	}
	rev.Version = maxV + 1
	if rev.AppliedAt.IsZero() {
		rev.AppliedAt = time.Now()
	}
	f.revs = append(f.revs, rev)
	sort.Slice(f.revs, func(i, j int) bool { return f.revs[i].Version > f.revs[j].Version })
	if len(f.revs) > NetworkRevisionMaxKeep {
		f.revs = f.revs[:NetworkRevisionMaxKeep]
	}
	return rev, nil
}

func (f *fakeNetRevStore) ListNetworkRevisions(_ context.Context, limit int) ([]NetworkConfigRevision, error) {
	out := append([]NetworkConfigRevision(nil), f.revs...)
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeNetRevStore) GetNetworkRevision(_ context.Context, version int64) (NetworkConfigRevision, error) {
	for _, r := range f.revs {
		if r.Version == version {
			return r, nil
		}
	}
	return NetworkConfigRevision{}, pgx.ErrNoRows
}

func TestNetworkRevisions_ListCompareAndAuthConfirm(t *testing.T) {
	st := &fakeNetRevStore{}
	ctx := context.Background()

	cfgV1 := network.Config{
		Mode: "proxy", Interface: "ens19", ServerIP: "192.0.2.1", Subnet: "192.0.2.0/24",
		DefaultDriver: "ipxe", BootURL: "http://192.0.2.1:8080/boot/menu.ipxe", TFTPRoot: "/srv/omb/tftp",
	}
	cfgV2 := network.Config{
		Mode: "full", Interface: "ens19", ServerIP: "192.0.2.1", Subnet: "192.0.2.0/24",
		DHCPStart: "192.0.2.100", DHCPEnd: "192.0.2.200",
		DefaultDriver: "snp", BootURL: "http://192.0.2.1:8080/boot/menu.ipxe", TFTPRoot: "/srv/omb/tftp",
	}
	_, _ = st.RecordNetworkRevision(ctx, NetworkConfigRevision{Kind: NetworkRevApplied, ActorName: "admin", Summary: "initial", Config: cfgV1})
	_, _ = st.RecordNetworkRevision(ctx, NetworkConfigRevision{Kind: NetworkRevApplied, ActorName: "admin", Summary: "full dhcp", Config: cfgV2})

	rawCfgV2, _ := json.Marshal(cfgV2)
	srv := &Server{
		Store: st,
		Agent: &AgentClient{http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Type", "application/json")
			_, _ = rec.Write(rawCfgV2)
			return rec.Result(), nil
		})}},
	}

	// 1. GET /network/revisions returns v2 (current, 0 diffs) and v1 (diffs > 0).
	rec := httptest.NewRecorder()
	req := newScriptRevTestRequest(http.MethodGet, "/network/revisions", "admin", nil)
	srv.networkRevisionsList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK        bool                      `json:"ok"`
		Revisions []networkRevisionItemJSON `json:"revisions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK || len(resp.Revisions) != 2 {
		t.Fatalf("unexpected list response: %s", rec.Body.String())
	}
	if !resp.Revisions[0].Current || resp.Revisions[0].DiffCount != 0 {
		t.Fatalf("expected v2 current with 0 diffs, got %+v", resp.Revisions[0])
	}
	if resp.Revisions[1].Current || resp.Revisions[1].DiffCount == 0 {
		t.Fatalf("expected v1 non-current with diffs > 0, got %+v", resp.Revisions[1])
	}

	// 2. POST restore with wrong Keycloak confirm token returns 403.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/network/revisions/1/restore", strings.NewReader(url.Values{"confirm_token": {"WRONG"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, requestContext{
		User: User{ID: 1, Username: "admin", Role: "admin", AuthSource: AuthSourceKeycloak, Language: "ru"},
		CSRF: "tok",
	}))
	req.SetPathValue("version", "1")
	srv.networkRevisionRestore(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on wrong confirm token, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Retention caps at 20 snapshots.
	for i := 0; i < 25; i++ {
		_, _ = st.RecordNetworkRevision(ctx, NetworkConfigRevision{Kind: NetworkRevApplied, Config: cfgV2})
	}
	list, _ := st.ListNetworkRevisions(ctx, 50)
	if len(list) != NetworkRevisionMaxKeep {
		t.Fatalf("expected %d revisions retained, got %d", NetworkRevisionMaxKeep, len(list))
	}
}

func TestNetworkHistoryAssetEndpoint(t *testing.T) {
	rec := httptest.NewRecorder()
	networkHistoryScript(rec, httptest.NewRequest(http.MethodGet, "/assets/network-history.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "network-history-dialog") || !strings.Contains(rec.Body.String(), "admin_password") {
		t.Fatalf("unexpected network-history.js response: %d", rec.Code)
	}
}
