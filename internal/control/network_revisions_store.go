package control

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"omb/internal/network"
)

const (
	NetworkRevApplied  = "applied"
	NetworkRevRestored = "restored"

	NetworkRevisionMaxKeep = 20
)

// NetworkConfigRevision is a persisted snapshot of a successfully applied PXE network config.
type NetworkConfigRevision struct {
	Version             int64          `json:"version"`
	AppliedAt           time.Time      `json:"applied_at"`
	ActorID             int64          `json:"actor_id,omitempty"`
	ActorName           string         `json:"actor_name"`
	Kind                string         `json:"kind"`
	RestoredFromVersion int64          `json:"restored_from_version,omitempty"`
	Summary             string         `json:"summary"`
	Config              network.Config `json:"config"`
}

// NetworkRevisionStore is an optional Store capability for PXE network snapshots.
type NetworkRevisionStore interface {
	RecordNetworkRevision(ctx context.Context, rev NetworkConfigRevision) (NetworkConfigRevision, error)
	ListNetworkRevisions(ctx context.Context, limit int) ([]NetworkConfigRevision, error)
	GetNetworkRevision(ctx context.Context, version int64) (NetworkConfigRevision, error)
}

func (s *Server) networkRevisionStore() (NetworkRevisionStore, bool) {
	if s == nil || s.Store == nil {
		return nil, false
	}
	ns, ok := s.Store.(NetworkRevisionStore)
	return ns, ok
}

func (s Store) RecordNetworkRevision(ctx context.Context, rev NetworkConfigRevision) (NetworkConfigRevision, error) {
	if rev.Kind == "" {
		rev.Kind = NetworkRevApplied
	}
	rawCfg, err := json.Marshal(rev.Config)
	if err != nil {
		return NetworkConfigRevision{}, err
	}

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return NetworkConfigRevision{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `LOCK TABLE network_config_revisions IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return NetworkConfigRevision{}, err
	}

	actorName := strings.TrimSpace(rev.ActorName)
	if rev.ActorID > 0 && actorName == "" {
		var dbName string
		if err := tx.QueryRow(ctx, `SELECT username FROM users WHERE id = $1`, rev.ActorID).Scan(&dbName); err == nil {
			actorName = strings.TrimSpace(dbName)
		}
	}

	var nextVer int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM network_config_revisions`).Scan(&nextVer); err != nil {
		return NetworkConfigRevision{}, err
	}

	var actorID any
	if rev.ActorID > 0 {
		actorID = rev.ActorID
	}
	var restoredFrom any
	if rev.RestoredFromVersion > 0 {
		restoredFrom = rev.RestoredFromVersion
	}

	var (
		out         NetworkConfigRevision
		actorOut    *int64
		restoredOut *int64
		outCfg      []byte
	)
	err = tx.QueryRow(ctx, `
		INSERT INTO network_config_revisions (version, actor_id, actor_name, kind, restored_from_version, summary, config)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING version, applied_at, actor_id, actor_name, kind, restored_from_version, summary, config`,
		nextVer, actorID, actorName, rev.Kind, restoredFrom, rev.Summary, rawCfg,
	).Scan(&out.Version, &out.AppliedAt, &actorOut, &out.ActorName, &out.Kind, &restoredOut, &out.Summary, &outCfg)
	if err != nil {
		return NetworkConfigRevision{}, err
	}
	if actorOut != nil {
		out.ActorID = *actorOut
	}
	if restoredOut != nil {
		out.RestoredFromVersion = *restoredOut
	}
	_ = json.Unmarshal(outCfg, &out.Config)

	_, err = tx.Exec(ctx, `
		DELETE FROM network_config_revisions
		 WHERE version IN (
		     SELECT version FROM network_config_revisions
		      ORDER BY version DESC
		      OFFSET $1
		 )`, NetworkRevisionMaxKeep)
	if err != nil {
		return NetworkConfigRevision{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return NetworkConfigRevision{}, err
	}
	return out, nil
}

func (s Store) ListNetworkRevisions(ctx context.Context, limit int) ([]NetworkConfigRevision, error) {
	if limit <= 0 || limit > NetworkRevisionMaxKeep {
		limit = NetworkRevisionMaxKeep
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT version, applied_at, actor_id, actor_name, kind, restored_from_version, summary, config
		  FROM network_config_revisions
		 ORDER BY version DESC
		 LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []NetworkConfigRevision
	for rows.Next() {
		var (
			rev         NetworkConfigRevision
			actorOut    *int64
			restoredOut *int64
			rawCfg      []byte
		)
		if err := rows.Scan(&rev.Version, &rev.AppliedAt, &actorOut, &rev.ActorName, &rev.Kind, &restoredOut, &rev.Summary, &rawCfg); err != nil {
			return nil, err
		}
		if actorOut != nil {
			rev.ActorID = *actorOut
		}
		if restoredOut != nil {
			rev.RestoredFromVersion = *restoredOut
		}
		_ = json.Unmarshal(rawCfg, &rev.Config)
		list = append(list, rev)
	}
	return list, rows.Err()
}

func (s Store) GetNetworkRevision(ctx context.Context, version int64) (NetworkConfigRevision, error) {
	var (
		rev         NetworkConfigRevision
		actorOut    *int64
		restoredOut *int64
		rawCfg      []byte
	)
	err := s.Pool.QueryRow(ctx, `
		SELECT version, applied_at, actor_id, actor_name, kind, restored_from_version, summary, config
		  FROM network_config_revisions
		 WHERE version = $1`, version,
	).Scan(&rev.Version, &rev.AppliedAt, &actorOut, &rev.ActorName, &rev.Kind, &restoredOut, &rev.Summary, &rawCfg)
	if err != nil {
		return NetworkConfigRevision{}, err
	}
	if actorOut != nil {
		rev.ActorID = *actorOut
	}
	if restoredOut != nil {
		rev.RestoredFromVersion = *restoredOut
	}
	_ = json.Unmarshal(rawCfg, &rev.Config)
	return rev, nil
}
