package control

import (
	"context"
	"regexp"
	"strings"
	"time"
)

// AuditHistoryRecord is a single row from audit_events joined with actor username.
type AuditHistoryRecord struct {
	ID         int64
	OccurredAt time.Time
	ActorName  string
	Action     string
	Result     string
	Detail     string
}

// EntityHistoryStore is an optional Store capability for scoped audit history queries.
type EntityHistoryStore interface {
	ListAuditByActions(ctx context.Context, actions []string, entityMatch, query string, beforeID int64, limit int) ([]AuditHistoryRecord, bool, error)
}

func (s *Server) entityHistoryStore() (EntityHistoryStore, bool) {
	if s == nil || s.Store == nil {
		return nil, false
	}
	hs, ok := s.Store.(EntityHistoryStore)
	return hs, ok
}

func entityHistoryMatchPattern(entity string) string {
	return `(^|[^a-zA-Z0-9_-])` + regexp.QuoteMeta(entity) + `([^a-zA-Z0-9_-]|$)`
}

func (s Store) ListAuditByActions(ctx context.Context, actions []string, entityMatch, query string, beforeID int64, limit int) ([]AuditHistoryRecord, bool, error) {
	if len(actions) == 0 {
		return nil, false, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	entityMatch = strings.TrimSpace(entityMatch)
	entityPattern := ""
	if entityMatch != "" {
		entityPattern = entityHistoryMatchPattern(entityMatch)
	}
	query = strings.TrimSpace(query)

	rows, err := s.Pool.Query(ctx, `
		SELECT a.id, a.occurred_at, COALESCE(u.username, ''), a.action, a.result, a.detail
		  FROM audit_events a
		  LEFT JOIN users u ON u.id = a.actor_id
		 WHERE a.action = ANY($1)
		   AND ($2 <= 0 OR a.id < $2)
		   AND ($3 = '' OR a.detail ~* $3)
		   AND ($4 = '' OR a.detail ILIKE '%' || $4 || '%' OR a.action ILIKE '%' || $4 || '%' OR COALESCE(u.username, '') ILIKE '%' || $4 || '%')
		 ORDER BY a.id DESC
		 LIMIT $5`,
		actions, beforeID, entityPattern, query, limit+1,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var list []AuditHistoryRecord
	for rows.Next() {
		var r AuditHistoryRecord
		if err := rows.Scan(&r.ID, &r.OccurredAt, &r.ActorName, &r.Action, &r.Result, &r.Detail); err != nil {
			return nil, false, err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := false
	if len(list) > limit {
		hasMore = true
		list = list[:limit]
	}
	return list, hasMore, nil
}
