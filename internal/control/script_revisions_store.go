package control

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	ScriptEntityWindows     = "windows_answer"
	ScriptEntityUbuntu      = "ubuntu_autoinstall"
	ScriptEntityPostScript  = "post_script"
	ScriptEntityLinuxAnswer = "linux_answer"

	ScriptRevCreated  = "created"
	ScriptRevEdited   = "edited"
	ScriptRevMetadata = "metadata"
	ScriptRevSynced   = "synced"
	ScriptRevRestored = "restored"

	ScriptRevisionMaxKeep = 50
)

// ScriptRevision is a persisted revision of a Windows answer XML, Ubuntu autoinstall
// YAML, or reusable post-install script.
type ScriptRevision struct {
	ID                  int64           `json:"id"`
	EntityKind          string          `json:"entity_kind"`
	EntityID            int64           `json:"entity_id"`
	Version             int64           `json:"version"`
	ChangedAt           time.Time       `json:"changed_at"`
	ActorID             int64           `json:"actor_id,omitempty"`
	ActorName           string          `json:"actor_name"`
	Kind                string          `json:"kind"`
	RestoredFromVersion int64           `json:"restored_from_version,omitempty"`
	SyncBatchID         int64           `json:"sync_batch_id,omitempty"`
	Note                string          `json:"note,omitempty"`
	Title               string          `json:"title"`
	Description         string          `json:"description"`
	Meta                json.RawMessage `json:"meta,omitempty"`
	Content             *string         `json:"content,omitempty"`
	SHA256              string          `json:"sha256"`
}

// PostScriptSyncBatch tracks a single bulk POST /scripts/{id}/sync invocation.
type PostScriptSyncBatch struct {
	ID                int64      `json:"id"`
	PostScriptID      int64      `json:"post_script_id"`
	PostScriptVersion int64      `json:"post_script_version"`
	ActorID           int64      `json:"actor_id,omitempty"`
	ActorName         string     `json:"actor_name"`
	CreatedAt         time.Time  `json:"created_at"`
	RolledBackAt      *time.Time `json:"rolled_back_at,omitempty"`
}

// ScriptRevisionStore is an optional Store capability for script revision history
// and bulk post-script sync batch tracking.
type ScriptRevisionStore interface {
	RecordScriptRevision(ctx context.Context, rev ScriptRevision) (ScriptRevision, error)
	ListScriptRevisions(ctx context.Context, entityKind string, entityID int64, limit int) ([]ScriptRevision, error)
	GetScriptRevision(ctx context.Context, entityKind string, entityID, version int64) (ScriptRevision, error)
	LatestScriptRevision(ctx context.Context, entityKind string, entityID int64) (ScriptRevision, error)
	LatestScriptTextRevision(ctx context.Context, entityKind string, entityID int64) (ScriptRevision, error)
	PreviousScriptTextRevision(ctx context.Context, entityKind string, entityID, beforeVersion int64) (ScriptRevision, error)
	DeleteScriptRevisions(ctx context.Context, entityKind string, entityID int64) error

	CreatePostScriptSyncBatch(ctx context.Context, batch PostScriptSyncBatch) (PostScriptSyncBatch, error)
	ListPostScriptSyncBatches(ctx context.Context, postScriptID int64, limit int) ([]PostScriptSyncBatch, error)
	GetPostScriptSyncBatch(ctx context.Context, batchID int64) (PostScriptSyncBatch, error)
	ListSyncBatchRevisions(ctx context.Context, batchID int64) ([]ScriptRevision, error)
	MarkPostScriptSyncBatchRolledBack(ctx context.Context, batchID int64) error
}

func (s *Server) scriptRevisionStore() (ScriptRevisionStore, bool) {
	if s == nil || s.Store == nil {
		return nil, false
	}
	rs, ok := s.Store.(ScriptRevisionStore)
	return rs, ok
}

func validScriptEntityKind(kind string) bool {
	switch kind {
	case ScriptEntityWindows, ScriptEntityUbuntu, ScriptEntityPostScript, ScriptEntityLinuxAnswer:
		return true
	default:
		return false
	}
}

func normalizeScriptMeta(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(trimmed)
}

func (s Store) RecordScriptRevision(ctx context.Context, rev ScriptRevision) (ScriptRevision, error) {
	if !validScriptEntityKind(rev.EntityKind) || rev.EntityID <= 0 {
		return ScriptRevision{}, errors.New("invalid script revision target")
	}
	if rev.Kind == "" {
		rev.Kind = ScriptRevEdited
	}
	if rev.Kind == ScriptRevMetadata {
		rev.Content = nil
	}
	rev.Meta = normalizeScriptMeta(rev.Meta)

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return ScriptRevision{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize version numbering per (entity_kind, entity_id).
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2::int)`, rev.EntityKind, int32(rev.EntityID))
	if err != nil {
		return ScriptRevision{}, err
	}

	actorName := strings.TrimSpace(rev.ActorName)
	if rev.ActorID > 0 && actorName == "" {
		var dbName string
		if err := tx.QueryRow(ctx, `SELECT username FROM users WHERE id = $1`, rev.ActorID).Scan(&dbName); err == nil {
			actorName = strings.TrimSpace(dbName)
		}
	}

	var nextVersion int64
	if err := tx.QueryRow(ctx,
		`SELECT COALESCE(MAX(version), 0) + 1 FROM script_revisions WHERE entity_kind = $1 AND entity_id = $2`,
		rev.EntityKind, rev.EntityID,
	).Scan(&nextVersion); err != nil {
		return ScriptRevision{}, err
	}

	var actorID any
	if rev.ActorID > 0 {
		actorID = rev.ActorID
	}
	var restoredFrom any
	if rev.RestoredFromVersion > 0 {
		restoredFrom = rev.RestoredFromVersion
	}
	var syncBatchID any
	if rev.SyncBatchID > 0 {
		syncBatchID = rev.SyncBatchID
	}

	var out ScriptRevision
	var rawMeta []byte
	var restoredOut, batchOut *int64
	var actorOut *int64
	if !rev.ChangedAt.IsZero() {
		err = tx.QueryRow(ctx, `
			INSERT INTO script_revisions (
				entity_kind, entity_id, version, changed_at, actor_id, actor_name,
				kind, restored_from_version, sync_batch_id, note, title, description,
				meta, content, sha256
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			RETURNING id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
			          kind, restored_from_version, sync_batch_id, note, title, description,
			          meta, content, sha256`,
			rev.EntityKind, rev.EntityID, nextVersion, rev.ChangedAt, actorID, actorName,
			rev.Kind, restoredFrom, syncBatchID, rev.Note, rev.Title, rev.Description,
			[]byte(rev.Meta), rev.Content, rev.SHA256,
		).Scan(
			&out.ID, &out.EntityKind, &out.EntityID, &out.Version, &out.ChangedAt, &actorOut, &out.ActorName,
			&out.Kind, &restoredOut, &batchOut, &out.Note, &out.Title, &out.Description,
			&rawMeta, &out.Content, &out.SHA256,
		)
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO script_revisions (
				entity_kind, entity_id, version, actor_id, actor_name,
				kind, restored_from_version, sync_batch_id, note, title, description,
				meta, content, sha256
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
			RETURNING id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
			          kind, restored_from_version, sync_batch_id, note, title, description,
			          meta, content, sha256`,
			rev.EntityKind, rev.EntityID, nextVersion, actorID, actorName,
			rev.Kind, restoredFrom, syncBatchID, rev.Note, rev.Title, rev.Description,
			[]byte(rev.Meta), rev.Content, rev.SHA256,
		).Scan(
			&out.ID, &out.EntityKind, &out.EntityID, &out.Version, &out.ChangedAt, &actorOut, &out.ActorName,
			&out.Kind, &restoredOut, &batchOut, &out.Note, &out.Title, &out.Description,
			&rawMeta, &out.Content, &out.SHA256,
		)
	}
	if err != nil {
		return ScriptRevision{}, err
	}
	if actorOut != nil {
		out.ActorID = *actorOut
	}
	if restoredOut != nil {
		out.RestoredFromVersion = *restoredOut
	}
	if batchOut != nil {
		out.SyncBatchID = *batchOut
	}
	out.Meta = normalizeScriptMeta(rawMeta)

	// Retain at most ScriptRevisionMaxKeep revisions per entity.
	_, err = tx.Exec(ctx, `
		DELETE FROM script_revisions
		 WHERE entity_kind = $1 AND entity_id = $2
		   AND id IN (
		       SELECT id FROM script_revisions
		        WHERE entity_kind = $1 AND entity_id = $2
		        ORDER BY version DESC
		        OFFSET $3
		   )`, rev.EntityKind, rev.EntityID, ScriptRevisionMaxKeep)
	if err != nil {
		return ScriptRevision{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return ScriptRevision{}, err
	}
	return out, nil
}

func scanScriptRevision(row pgx.Row, includeContent bool) (ScriptRevision, error) {
	var (
		out         ScriptRevision
		actorOut    *int64
		restoredOut *int64
		batchOut    *int64
		rawMeta     []byte
		err         error
	)
	if includeContent {
		err = row.Scan(
			&out.ID, &out.EntityKind, &out.EntityID, &out.Version, &out.ChangedAt, &actorOut, &out.ActorName,
			&out.Kind, &restoredOut, &batchOut, &out.Note, &out.Title, &out.Description,
			&rawMeta, &out.Content, &out.SHA256,
		)
	} else {
		err = row.Scan(
			&out.ID, &out.EntityKind, &out.EntityID, &out.Version, &out.ChangedAt, &actorOut, &out.ActorName,
			&out.Kind, &restoredOut, &batchOut, &out.Note, &out.Title, &out.Description,
			&rawMeta, &out.SHA256,
		)
	}
	if err != nil {
		return ScriptRevision{}, err
	}
	if actorOut != nil {
		out.ActorID = *actorOut
	}
	if restoredOut != nil {
		out.RestoredFromVersion = *restoredOut
	}
	if batchOut != nil {
		out.SyncBatchID = *batchOut
	}
	out.Meta = normalizeScriptMeta(rawMeta)
	return out, nil
}

// ListScriptRevisions returns metadata-only revisions (without content) newest first.
func (s Store) ListScriptRevisions(ctx context.Context, entityKind string, entityID int64, limit int) ([]ScriptRevision, error) {
	if limit <= 0 || limit > ScriptRevisionMaxKeep {
		limit = ScriptRevisionMaxKeep
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
		       kind, restored_from_version, sync_batch_id, note, title, description,
		       meta, sha256
		  FROM script_revisions
		 WHERE entity_kind = $1 AND entity_id = $2
		 ORDER BY version DESC
		 LIMIT $3`, entityKind, entityID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ScriptRevision
	for rows.Next() {
		rev, err := scanScriptRevision(rows, false)
		if err != nil {
			return nil, err
		}
		list = append(list, rev)
	}
	return list, rows.Err()
}

func (s Store) GetScriptRevision(ctx context.Context, entityKind string, entityID, version int64) (ScriptRevision, error) {
	row := s.Pool.QueryRow(ctx, `
		SELECT id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
		       kind, restored_from_version, sync_batch_id, note, title, description,
		       meta, content, sha256
		  FROM script_revisions
		 WHERE entity_kind = $1 AND entity_id = $2 AND version = $3`, entityKind, entityID, version)
	return scanScriptRevision(row, true)
}

func (s Store) LatestScriptRevision(ctx context.Context, entityKind string, entityID int64) (ScriptRevision, error) {
	row := s.Pool.QueryRow(ctx, `
		SELECT id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
		       kind, restored_from_version, sync_batch_id, note, title, description,
		       meta, content, sha256
		  FROM script_revisions
		 WHERE entity_kind = $1 AND entity_id = $2
		 ORDER BY version DESC
		 LIMIT 1`, entityKind, entityID)
	return scanScriptRevision(row, true)
}

func (s Store) LatestScriptTextRevision(ctx context.Context, entityKind string, entityID int64) (ScriptRevision, error) {
	row := s.Pool.QueryRow(ctx, `
		SELECT id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
		       kind, restored_from_version, sync_batch_id, note, title, description,
		       meta, content, sha256
		  FROM script_revisions
		 WHERE entity_kind = $1 AND entity_id = $2 AND content IS NOT NULL
		 ORDER BY version DESC
		 LIMIT 1`, entityKind, entityID)
	return scanScriptRevision(row, true)
}

func (s Store) PreviousScriptTextRevision(ctx context.Context, entityKind string, entityID, beforeVersion int64) (ScriptRevision, error) {
	row := s.Pool.QueryRow(ctx, `
		SELECT id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
		       kind, restored_from_version, sync_batch_id, note, title, description,
		       meta, content, sha256
		  FROM script_revisions
		 WHERE entity_kind = $1 AND entity_id = $2 AND version < $3 AND content IS NOT NULL
		 ORDER BY version DESC
		 LIMIT 1`, entityKind, entityID, beforeVersion)
	return scanScriptRevision(row, true)
}

func (s Store) DeleteScriptRevisions(ctx context.Context, entityKind string, entityID int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM script_revisions WHERE entity_kind = $1 AND entity_id = $2`, entityKind, entityID)
	return err
}

func (s Store) CreatePostScriptSyncBatch(ctx context.Context, batch PostScriptSyncBatch) (PostScriptSyncBatch, error) {
	var actorID any
	if batch.ActorID > 0 {
		actorID = batch.ActorID
	}
	actorName := strings.TrimSpace(batch.ActorName)
	var (
		out      PostScriptSyncBatch
		actorOut *int64
	)
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO post_script_sync_batches (post_script_id, post_script_version, actor_id, actor_name)
		VALUES ($1, $2, $3, $4)
		RETURNING id, post_script_id, post_script_version, actor_id, actor_name, created_at, rolled_back_at`,
		batch.PostScriptID, batch.PostScriptVersion, actorID, actorName,
	).Scan(&out.ID, &out.PostScriptID, &out.PostScriptVersion, &actorOut, &out.ActorName, &out.CreatedAt, &out.RolledBackAt)
	if err != nil {
		return PostScriptSyncBatch{}, err
	}
	if actorOut != nil {
		out.ActorID = *actorOut
	}
	return out, nil
}

func (s Store) ListPostScriptSyncBatches(ctx context.Context, postScriptID int64, limit int) ([]PostScriptSyncBatch, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, post_script_id, post_script_version, actor_id, actor_name, created_at, rolled_back_at
		  FROM post_script_sync_batches
		 WHERE post_script_id = $1
		 ORDER BY created_at DESC, id DESC
		 LIMIT $2`, postScriptID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []PostScriptSyncBatch
	for rows.Next() {
		var (
			b        PostScriptSyncBatch
			actorOut *int64
		)
		if err := rows.Scan(&b.ID, &b.PostScriptID, &b.PostScriptVersion, &actorOut, &b.ActorName, &b.CreatedAt, &b.RolledBackAt); err != nil {
			return nil, err
		}
		if actorOut != nil {
			b.ActorID = *actorOut
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

func (s Store) GetPostScriptSyncBatch(ctx context.Context, batchID int64) (PostScriptSyncBatch, error) {
	var (
		b        PostScriptSyncBatch
		actorOut *int64
	)
	err := s.Pool.QueryRow(ctx, `
		SELECT id, post_script_id, post_script_version, actor_id, actor_name, created_at, rolled_back_at
		  FROM post_script_sync_batches
		 WHERE id = $1`, batchID,
	).Scan(&b.ID, &b.PostScriptID, &b.PostScriptVersion, &actorOut, &b.ActorName, &b.CreatedAt, &b.RolledBackAt)
	if err != nil {
		return PostScriptSyncBatch{}, err
	}
	if actorOut != nil {
		b.ActorID = *actorOut
	}
	return b, nil
}

func (s Store) ListSyncBatchRevisions(ctx context.Context, batchID int64) ([]ScriptRevision, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, entity_kind, entity_id, version, changed_at, actor_id, actor_name,
		       kind, restored_from_version, sync_batch_id, note, title, description,
		       meta, sha256
		  FROM script_revisions
		 WHERE sync_batch_id = $1
		 ORDER BY entity_kind, entity_id, version DESC`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ScriptRevision
	for rows.Next() {
		rev, err := scanScriptRevision(rows, false)
		if err != nil {
			return nil, err
		}
		list = append(list, rev)
	}
	return list, rows.Err()
}

func (s Store) MarkPostScriptSyncBatchRolledBack(ctx context.Context, batchID int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE post_script_sync_batches SET rolled_back_at = clock_timestamp() WHERE id = $1`, batchID)
	return err
}
