package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"omb/internal/autoinstall"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeScriptRevStore struct {
	Storage
	revs       []ScriptRevision
	batches    []PostScriptSyncBatch
	nextRevID  int64
	nextBatch  int64
	posts      map[int64]PostScript
	ubuntus    map[int64]UbuntuAutoinstallFile
	links      []PostScriptLink
	audits     []string
}

func newFakeScriptRevStore() *fakeScriptRevStore {
	return &fakeScriptRevStore{
		posts:   map[int64]PostScript{},
		ubuntus: map[int64]UbuntuAutoinstallFile{},
	}
}

func (f *fakeScriptRevStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	f.audits = append(f.audits, action+":"+result+":"+detail)
	return nil
}

func (f *fakeScriptRevStore) RecordScriptRevision(_ context.Context, rev ScriptRevision) (ScriptRevision, error) {
	if rev.Kind == ScriptRevMetadata {
		rev.Content = nil
	}
	var maxV int64
	for _, r := range f.revs {
		if r.EntityKind == rev.EntityKind && r.EntityID == rev.EntityID && r.Version > maxV {
			maxV = r.Version
		}
	}
	f.nextRevID++
	rev.ID = f.nextRevID
	rev.Version = maxV + 1
	if rev.ChangedAt.IsZero() {
		rev.ChangedAt = time.Now()
	}
	rev.Meta = normalizeScriptMeta(rev.Meta)
	f.revs = append(f.revs, rev)

	// Retain at most ScriptRevisionMaxKeep per entity.
	var matching []ScriptRevision
	var others []ScriptRevision
	for _, r := range f.revs {
		if r.EntityKind == rev.EntityKind && r.EntityID == rev.EntityID {
			matching = append(matching, r)
		} else {
			others = append(others, r)
		}
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].Version > matching[j].Version })
	if len(matching) > ScriptRevisionMaxKeep {
		matching = matching[:ScriptRevisionMaxKeep]
	}
	f.revs = append(others, matching...)
	return rev, nil
}

func (f *fakeScriptRevStore) ListScriptRevisions(_ context.Context, entityKind string, entityID int64, limit int) ([]ScriptRevision, error) {
	var out []ScriptRevision
	for _, r := range f.revs {
		if r.EntityKind == entityKind && r.EntityID == entityID {
			cp := r
			cp.Content = nil
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeScriptRevStore) GetScriptRevision(_ context.Context, entityKind string, entityID, version int64) (ScriptRevision, error) {
	for _, r := range f.revs {
		if r.EntityKind == entityKind && r.EntityID == entityID && r.Version == version {
			return r, nil
		}
	}
	return ScriptRevision{}, pgx.ErrNoRows
}

func (f *fakeScriptRevStore) LatestScriptRevision(_ context.Context, entityKind string, entityID int64) (ScriptRevision, error) {
	var found bool
	var best ScriptRevision
	for _, r := range f.revs {
		if r.EntityKind == entityKind && r.EntityID == entityID {
			if !found || r.Version > best.Version {
				best = r
				found = true
			}
		}
	}
	if !found {
		return ScriptRevision{}, pgx.ErrNoRows
	}
	return best, nil
}

func (f *fakeScriptRevStore) LatestScriptTextRevision(_ context.Context, entityKind string, entityID int64) (ScriptRevision, error) {
	var found bool
	var best ScriptRevision
	for _, r := range f.revs {
		if r.EntityKind == entityKind && r.EntityID == entityID && r.Content != nil {
			if !found || r.Version > best.Version {
				best = r
				found = true
			}
		}
	}
	if !found {
		return ScriptRevision{}, pgx.ErrNoRows
	}
	return best, nil
}

func (f *fakeScriptRevStore) PreviousScriptTextRevision(_ context.Context, entityKind string, entityID, beforeVersion int64) (ScriptRevision, error) {
	var found bool
	var best ScriptRevision
	for _, r := range f.revs {
		if r.EntityKind == entityKind && r.EntityID == entityID && r.Version < beforeVersion && r.Content != nil {
			if !found || r.Version > best.Version {
				best = r
				found = true
			}
		}
	}
	if !found {
		return ScriptRevision{}, pgx.ErrNoRows
	}
	return best, nil
}

func (f *fakeScriptRevStore) DeleteScriptRevisions(_ context.Context, entityKind string, entityID int64) error {
	var keep []ScriptRevision
	for _, r := range f.revs {
		if r.EntityKind == entityKind && r.EntityID == entityID {
			continue
		}
		keep = append(keep, r)
	}
	f.revs = keep
	return nil
}

func (f *fakeScriptRevStore) CreatePostScriptSyncBatch(_ context.Context, batch PostScriptSyncBatch) (PostScriptSyncBatch, error) {
	f.nextBatch++
	batch.ID = f.nextBatch
	if batch.CreatedAt.IsZero() {
		batch.CreatedAt = time.Now()
	}
	f.batches = append(f.batches, batch)
	return batch, nil
}

func (f *fakeScriptRevStore) ListPostScriptSyncBatches(_ context.Context, postScriptID int64, limit int) ([]PostScriptSyncBatch, error) {
	var out []PostScriptSyncBatch
	for _, b := range f.batches {
		if b.PostScriptID == postScriptID {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeScriptRevStore) GetPostScriptSyncBatch(_ context.Context, batchID int64) (PostScriptSyncBatch, error) {
	for _, b := range f.batches {
		if b.ID == batchID {
			return b, nil
		}
	}
	return PostScriptSyncBatch{}, pgx.ErrNoRows
}

func (f *fakeScriptRevStore) ListSyncBatchRevisions(_ context.Context, batchID int64) ([]ScriptRevision, error) {
	var out []ScriptRevision
	for _, r := range f.revs {
		if r.SyncBatchID == batchID {
			cp := r
			cp.Content = nil
			out = append(out, cp)
		}
	}
	return out, nil
}

func (f *fakeScriptRevStore) MarkPostScriptSyncBatchRolledBack(_ context.Context, batchID int64) error {
	now := time.Now()
	for i := range f.batches {
		if f.batches[i].ID == batchID {
			f.batches[i].RolledBackAt = &now
		}
	}
	return nil
}

// PostScriptStore subset
func (f *fakeScriptRevStore) ListPostScripts(_ context.Context, _ string) ([]PostScript, error) {
	var out []PostScript
	for _, p := range f.posts {
		out = append(out, p)
	}
	return out, nil
}

func (f *fakeScriptRevStore) PostScript(_ context.Context, id int64) (PostScript, error) {
	p, ok := f.posts[id]
	if !ok {
		return PostScript{}, pgx.ErrNoRows
	}
	return p, nil
}

func (f *fakeScriptRevStore) CreatePostScript(_ context.Context, in PostScript) (PostScript, error) {
	in.ID = int64(len(f.posts) + 1)
	in.CreatedAt = time.Now()
	in.UpdatedAt = in.CreatedAt
	f.posts[in.ID] = in
	return in, nil
}

func (f *fakeScriptRevStore) UpdatePostScript(_ context.Context, in PostScript) (PostScript, error) {
	prev, ok := f.posts[in.ID]
	if !ok {
		return PostScript{}, pgx.ErrNoRows
	}
	in.CreatedAt = prev.CreatedAt
	in.CreatedBy = prev.CreatedBy
	in.UpdatedAt = time.Now()
	f.posts[in.ID] = in
	return in, nil
}

func (f *fakeScriptRevStore) DeletePostScript(_ context.Context, id int64) error {
	delete(f.posts, id)
	return f.DeleteScriptRevisions(context.Background(), ScriptEntityPostScript, id)
}

func (f *fakeScriptRevStore) ListPostScriptLinks(_ context.Context, _ int64) ([]PostScriptLink, error) {
	return f.links, nil
}

func (f *fakeScriptRevStore) ListAnswerPostScriptLinks(_ context.Context, kind string, answerID int64) ([]PostScriptLink, error) {
	var out []PostScriptLink
	for _, l := range f.links {
		if l.AnswerKind == kind && l.AnswerID == answerID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakeScriptRevStore) ReplaceAnswerPostScriptLinks(_ context.Context, kind string, answerID int64, links []PostScriptLink) error {
	var keep []PostScriptLink
	for _, l := range f.links {
		if l.AnswerKind == kind && l.AnswerID == answerID {
			continue
		}
		keep = append(keep, l)
	}
	f.links = append(keep, links...)
	return nil
}

func (f *fakeScriptRevStore) DeleteAnswerPostScriptLinks(_ context.Context, kind string, answerID int64) error {
	return f.ReplaceAnswerPostScriptLinks(context.Background(), kind, answerID, nil)
}

// UbuntuAutoinstall subset
func (f *fakeScriptRevStore) UbuntuAutoinstall(_ context.Context, id int64) (UbuntuAutoinstallFile, error) {
	u, ok := f.ubuntus[id]
	if !ok {
		return UbuntuAutoinstallFile{}, pgx.ErrNoRows
	}
	return u, nil
}

func (f *fakeScriptRevStore) UpdateUbuntuAutoinstall(_ context.Context, in UbuntuAutoinstallFile) (UbuntuAutoinstallFile, error) {
	for id, u := range f.ubuntus {
		if id != in.ID && u.SHA256 == in.SHA256 {
			return UbuntuAutoinstallFile{}, &pgconn.PgError{Code: "23505"}
		}
	}
	prev, ok := f.ubuntus[in.ID]
	if !ok {
		return UbuntuAutoinstallFile{}, pgx.ErrNoRows
	}
	in.CreatedAt = prev.CreatedAt
	f.ubuntus[in.ID] = in
	return in, nil
}

func (f *fakeScriptRevStore) SetUbuntuAutoinstallMetadata(_ context.Context, id int64, title, description string) error {
	u, ok := f.ubuntus[id]
	if !ok {
		return pgx.ErrNoRows
	}
	u.Title = title
	u.Description = description
	f.ubuntus[id] = u
	return nil
}

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func newScriptRevTestRequest(method, target string, role string, form url.Values) *http.Request {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	info := requestContext{
		User: User{ID: 1, Username: "admin", Role: role, Language: "ru"},
		CSRF: "tok",
	}
	return req.WithContext(context.WithValue(req.Context(), ctxKey{}, info))
}

func TestScriptRevisions_RetentionAndMetadataSkip(t *testing.T) {
	st := newFakeScriptRevStore()
	ctx := context.Background()

	// Insert 55 revisions -> only last 50 kept.
	for i := 1; i <= 55; i++ {
		c := "line-" + strings.Repeat("x", i)
		if _, err := st.RecordScriptRevision(ctx, ScriptRevision{
			EntityKind: ScriptEntityPostScript,
			EntityID:   1,
			Kind:       ScriptRevEdited,
			Content:    &c,
			SHA256:     shaHex(c),
		}); err != nil {
			t.Fatalf("record #%d: %v", i, err)
		}
	}
	list, err := st.ListScriptRevisions(ctx, ScriptEntityPostScript, 1, 100)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != ScriptRevisionMaxKeep {
		t.Fatalf("expected %d revisions retained, got %d", ScriptRevisionMaxKeep, len(list))
	}
	if list[0].Version != 55 || list[len(list)-1].Version != 6 {
		t.Fatalf("unexpected retained version window: newest=%d oldest=%d", list[0].Version, list[len(list)-1].Version)
	}

	// Add metadata revision -> content must be nil, PreviousScriptTextRevision skips it.
	if _, err := st.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind: ScriptEntityPostScript,
		EntityID:   2,
		Kind:       ScriptRevCreated,
		Title:      "Old",
		Content:    strPtr("echo v1\n"),
		SHA256:     shaHex("echo v1\n"),
	}); err != nil {
		t.Fatal(err)
	}
	metaRev, err := st.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind: ScriptEntityPostScript,
		EntityID:   2,
		Kind:       ScriptRevMetadata,
		Title:      "New",
		Content:    strPtr("should-be-cleared"),
		SHA256:     shaHex("echo v1\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if metaRev.Content != nil {
		t.Fatalf("metadata revision must not store content")
	}
	if _, err := st.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind: ScriptEntityPostScript,
		EntityID:   2,
		Kind:       ScriptRevEdited,
		Title:      "New",
		Content:    strPtr("echo v3\n"),
		SHA256:     shaHex("echo v3\n"),
	}); err != nil {
		t.Fatal(err)
	}
	prevText, err := st.PreviousScriptTextRevision(ctx, ScriptEntityPostScript, 2, 3)
	if err != nil || prevText.Version != 1 || *prevText.Content != "echo v1\n" {
		t.Fatalf("expected v1 as previous text revision, got %+v err=%v", prevText, err)
	}
}

func TestScriptRevisions_HTTPDiffRestoreAndSyncRollback(t *testing.T) {
	st := newFakeScriptRevStore()
	ctx := context.Background()

	// Seed a post-script with v1 (created), v2 (metadata), v3 (edited phase + content).
	st.posts[1] = PostScript{
		ID:         1,
		OSKind:     "windows",
		Name:       "Setup SSH",
		ScriptType: "Ps1",
		Phase:      "System",
		Content:    "echo new\n",
		SHA256:     shaHex("echo new\n"),
		CreatedAt:  time.Now(),
	}
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind: ScriptEntityPostScript, EntityID: 1, Kind: ScriptRevCreated,
		Title: "Setup", Meta: marshalRevMeta(postScriptRevMeta{OSKind: "windows", ScriptType: "Ps1", Phase: "FirstLogon"}),
		Content: strPtr("echo old\n"), SHA256: shaHex("echo old\n"),
	})
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind: ScriptEntityPostScript, EntityID: 1, Kind: ScriptRevMetadata,
		Title: "Setup SSH", Meta: marshalRevMeta(postScriptRevMeta{OSKind: "windows", ScriptType: "Ps1", Phase: "FirstLogon"}),
		SHA256: shaHex("echo old\n"),
	})
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind: ScriptEntityPostScript, EntityID: 1, Kind: ScriptRevEdited,
		Title: "Setup SSH", Meta: marshalRevMeta(postScriptRevMeta{OSKind: "windows", ScriptType: "Ps1", Phase: "System"}),
		Content: strPtr("echo new\n"), SHA256: shaHex("echo new\n"),
	})

	// Seed two Ubuntu files touched by a sync batch; #20 is modified manually afterward.
	u10v1 := "#cloud-config\nautoinstall:\n  version: 1\n  # old10\n"
	u10v2 := "#cloud-config\nautoinstall:\n  version: 1\n  # synced10\n"
	u20v1 := "#cloud-config\nautoinstall:\n  version: 1\n  # old20\n"
	u20v2 := "#cloud-config\nautoinstall:\n  version: 1\n  # synced20\n"
	u20v3 := "#cloud-config\nautoinstall:\n  version: 1\n  # manual20\n"

	st.ubuntus[10] = UbuntuAutoinstallFile{ID: 10, Title: "Ubuntu A", SourceKind: "editor", Values: autoinstall.Values{PostInstallScript: "new"}, UserData: []byte(u10v2), SHA256: shaHex(u10v2), State: "validated"}
	st.ubuntus[20] = UbuntuAutoinstallFile{ID: 20, Title: "Ubuntu B", SourceKind: "editor", Values: autoinstall.Values{PostInstallScript: "manual"}, UserData: []byte(u20v3), SHA256: shaHex(u20v3), State: "validated"}

	batch, _ := st.CreatePostScriptSyncBatch(ctx, PostScriptSyncBatch{PostScriptID: 1, PostScriptVersion: 3, ActorID: 1, ActorName: "admin"})
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{EntityKind: ScriptEntityUbuntu, EntityID: 10, Kind: ScriptRevCreated, Title: "Ubuntu A", Content: strPtr(u10v1), SHA256: shaHex(u10v1)})
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{EntityKind: ScriptEntityUbuntu, EntityID: 10, Kind: ScriptRevSynced, SyncBatchID: batch.ID, Title: "Ubuntu A", Content: strPtr(u10v2), SHA256: shaHex(u10v2)})
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{EntityKind: ScriptEntityUbuntu, EntityID: 20, Kind: ScriptRevCreated, Title: "Ubuntu B", Content: strPtr(u20v1), SHA256: shaHex(u20v1)})
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{EntityKind: ScriptEntityUbuntu, EntityID: 20, Kind: ScriptRevSynced, SyncBatchID: batch.ID, Title: "Ubuntu B", Content: strPtr(u20v2), SHA256: shaHex(u20v2)})
	_, _ = st.RecordScriptRevision(ctx, ScriptRevision{EntityKind: ScriptEntityUbuntu, EntityID: 20, Kind: ScriptRevEdited, ActorName: "operator1", Title: "Ubuntu B", Content: strPtr(u20v3), SHA256: shaHex(u20v3)})

	srv := &Server{Store: st}

	// 1. GET list for post-script includes sync_batches with default_check=true for #10 and false for #20.
	rec := httptest.NewRecorder()
	req := newScriptRevTestRequest(http.MethodGet, "/script-revisions/post/1", "admin", nil)
	req.SetPathValue("kind", "post")
	req.SetPathValue("id", "1")
	srv.scriptRevisionsList(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		OK          bool            `json:"ok"`
		Revisions   []any           `json:"revisions"`
		SyncBatches []syncBatchJSON `json:"sync_batches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || !listResp.OK || len(listResp.Revisions) != 3 || len(listResp.SyncBatches) != 1 {
		t.Fatalf("unexpected list response: %s", rec.Body.String())
	}
	for _, tgt := range listResp.SyncBatches[0].Targets {
		if tgt.EntityID == 10 && (!tgt.DefaultCheck || tgt.ModifiedAfter) {
			t.Fatalf("expected #10 clean & checked by default, got %+v", tgt)
		}
		if tgt.EntityID == 20 && (tgt.DefaultCheck || !tgt.ModifiedAfter) {
			t.Fatalf("expected #20 modified & unchecked by default, got %+v", tgt)
		}
	}

	// 2. GET detail for v3 skips v2 metadata and diffs against v1 (including phase change).
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodGet, "/script-revisions/post/1/3?mode=diff&compare=prev", "observer", nil)
	req.SetPathValue("kind", "post")
	req.SetPathValue("id", "1")
	req.SetPathValue("version", "3")
	srv.scriptRevisionDetail(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"compare_version":1`) || !strings.Contains(rec.Body.String(), `phase: System`) {
		t.Fatalf("expected diff against v1 with phase change, got %s", rec.Body.String())
	}

	// 3. POST restore v1 for post-script creates v4 and restores content.
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodPost, "/script-revisions/post/1/restore", "operator", url.Values{"version": {"1"}})
	req.SetPathValue("kind", "post")
	req.SetPathValue("id", "1")
	srv.scriptRevisionRestore(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	if st.posts[1].Content != "echo old\n" || st.posts[1].Phase != "FirstLogon" {
		t.Fatalf("post-script not restored: %+v", st.posts[1])
	}

	// 4. POST sync batch rollback for only ubuntu:10 restores #10 and leaves #20 untouched.
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodPost, "/scripts/1/sync-batches/1/rollback", "admin", url.Values{"target": {"ubuntu:10"}})
	req.SetPathValue("id", "1")
	req.SetPathValue("batch_id", "1")
	srv.postScriptSyncBatchRollback(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync rollback status=%d body=%s", rec.Code, rec.Body.String())
	}
	if string(st.ubuntus[10].UserData) != u10v1 {
		t.Fatalf("ubuntu #10 was not rolled back: %q", string(st.ubuntus[10].UserData))
	}
	if string(st.ubuntus[20].UserData) != u20v3 {
		t.Fatalf("ubuntu #20 should remain untouched: %q", string(st.ubuntus[20].UserData))
	}

	// 5. Conflict 409 when another Ubuntu file already has the target SHA-256.
	st.ubuntus[30] = UbuntuAutoinstallFile{ID: 30, Title: "Clone", UserData: []byte(u10v2), SHA256: shaHex(u10v2), State: "validated"}
	rec = httptest.NewRecorder()
	req = newScriptRevTestRequest(http.MethodPost, "/script-revisions/ubuntu/10/restore", "admin", url.Values{"version": {"2"}})
	req.SetPathValue("kind", "ubuntu")
	req.SetPathValue("id", "10")
	srv.scriptRevisionRestore(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on duplicate SHA256, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestScriptHistoryAssetEndpoint(t *testing.T) {
	rec := httptest.NewRecorder()
	scriptHistoryScript(rec, httptest.NewRequest(http.MethodGet, "/assets/script-history.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "script-history-dialog") {
		t.Fatalf("unexpected script-history.js response: %d", rec.Code)
	}
}
