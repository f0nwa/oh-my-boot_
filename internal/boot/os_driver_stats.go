package boot

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxOSDriverRecentRuns = 10

// OSDriverPackRecentRun records one recent machine application of an OS driver pack.
type OSDriverPackRecentRun struct {
	MachineKey string    `json:"machine_key,omitempty"`
	MAC        string    `json:"mac,omitempty"`
	Status     string    `json:"status"`
	Code       int       `json:"code,omitempty"`
	At         time.Time `json:"at"`
}

// OSDriverPackStats holds cumulative application counters for one OS driver pack.
type OSDriverPackStats struct {
	PackSlug      string                  `json:"pack_slug"`
	AppliedCount  int64                   `json:"applied_count"`
	OKCount       int64                   `json:"ok_count"`
	ErrorCount    int64                   `json:"error_count"`
	LastAppliedAt *time.Time              `json:"last_applied_at,omitempty"`
	Recent        []OSDriverPackRecentRun `json:"recent,omitempty"`
}

// OSDriverStatsReader reads cumulative OS driver pack application statistics.
type OSDriverStatsReader interface {
	OSDriverPackStats(ctx context.Context) ([]OSDriverPackStats, error)
}

func normalizeOSDriverPackSlug(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, "/\\"); idx >= 0 {
		s = s[:idx]
	}
	if !validOSDriverSlug(s) {
		return ""
	}
	return s
}

func parseOSDriversEventPacks(rawPath string) []string {
	u, err := url.Parse(rawPath)
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(u.Query().Get("packs"))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		slug := normalizeOSDriverPackSlug(p)
		if slug == "" {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}
		out = append(out, slug)
	}
	return out
}

func parseOSDriversRunEvent(rawPath string) (packSlug, status string, code int, ok bool) {
	u, err := url.Parse(rawPath)
	if err != nil {
		return "", "", 0, false
	}
	q := u.Query()
	slug := normalizeOSDriverPackSlug(q.Get("pack"))
	if slug == "" {
		return "", "", 0, false
	}
	st := strings.ToLower(strings.TrimSpace(q.Get("status")))
	switch st {
	case "ok", "error", "missing":
	default:
		st = "error"
	}
	if rawCode := strings.TrimSpace(q.Get("code")); rawCode != "" {
		if parsed, err := strconv.Atoi(rawCode); err == nil {
			code = parsed
		}
	}
	return slug, st, code, true
}

func sameOSDriverRunMachine(a, b OSDriverPackRecentRun) bool {
	if a.MachineKey != "" && b.MachineKey != "" {
		return strings.EqualFold(a.MachineKey, b.MachineKey)
	}
	if a.MAC != "" && b.MAC != "" {
		return strings.EqualFold(a.MAC, b.MAC)
	}
	return false
}

func mergeOSDriverRecentRuns(existing []OSDriverPackRecentRun, entry OSDriverPackRecentRun, limit int) []OSDriverPackRecentRun {
	if limit <= 0 {
		limit = maxOSDriverRecentRuns
	}
	// When a DISM completion report arrives shortly after pack assignment for the
	// same machine, upgrade the pending "assigned" entry in place instead of duplicating it.
	if entry.Status != "assigned" {
		for i, cur := range existing {
			if cur.Status == "assigned" && sameOSDriverRunMachine(cur, entry) {
				diff := entry.At.Sub(cur.At)
				if diff >= -5*time.Minute && diff <= 2*time.Hour {
					out := make([]OSDriverPackRecentRun, 0, len(existing))
					out = append(out, entry)
					for j, item := range existing {
						if j == i {
							continue
						}
						out = append(out, item)
					}
					if len(out) > limit {
						out = out[:limit]
					}
					return out
				}
			}
		}
	}
	out := make([]OSDriverPackRecentRun, 0, min(len(existing)+1, limit))
	out = append(out, entry)
	for _, cur := range existing {
		if len(out) >= limit {
			break
		}
		out = append(out, cur)
	}
	return out
}

func (s PostgresStore) recordOSDriverEventStats(ctx context.Context, event Event, machineKey string) {
	if s.Pool == nil {
		return
	}
	at := event.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	switch event.Kind {
	case "os_drivers":
		packs := parseOSDriversEventPacks(event.Path)
		for _, slug := range packs {
			_ = s.upsertOSDriverPackStat(ctx, slug, 1, 0, 0, OSDriverPackRecentRun{
				MachineKey: machineKey,
				MAC:        event.MAC,
				Status:     "assigned",
				At:         at,
			})
		}
	case "os_drivers_run":
		slug, status, code, ok := parseOSDriversRunEvent(event.Path)
		if !ok {
			return
		}
		var okDelta, errDelta int64
		if status == "ok" {
			okDelta = 1
		} else {
			errDelta = 1
		}
		_ = s.upsertOSDriverPackStat(ctx, slug, 0, okDelta, errDelta, OSDriverPackRecentRun{
			MachineKey: machineKey,
			MAC:        event.MAC,
			Status:     status,
			Code:       code,
			At:         at,
		})
	}
}

func (s PostgresStore) upsertOSDriverPackStat(ctx context.Context, slug string, appliedDelta, okDelta, errDelta int64, entry OSDriverPackRecentRun) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Ensure row exists and lock it for atomic recent_json update.
	_, err = tx.Exec(ctx,
		`INSERT INTO os_driver_pack_stats (pack_slug, applied_count, ok_count, error_count, last_applied_at, recent_json)
		 VALUES ($1, 0, 0, 0, NULL, '[]'::jsonb)
		 ON CONFLICT (pack_slug) DO NOTHING`,
		slug,
	)
	if err != nil {
		return err
	}

	var applied, okCnt, errCnt int64
	var rawRecent []byte
	err = tx.QueryRow(ctx,
		`SELECT applied_count, ok_count, error_count, recent_json
		 FROM os_driver_pack_stats
		 WHERE pack_slug = $1
		 FOR UPDATE`,
		slug,
	).Scan(&applied, &okCnt, &errCnt, &rawRecent)
	if err != nil {
		return err
	}

	var recent []OSDriverPackRecentRun
	if len(rawRecent) > 0 {
		_ = json.Unmarshal(rawRecent, &recent)
	}
	recent = mergeOSDriverRecentRuns(recent, entry, maxOSDriverRecentRuns)
	nextRecent, err := json.Marshal(recent)
	if err != nil {
		return err
	}

	nextApplied := applied + appliedDelta
	nextOK := okCnt + okDelta
	nextErr := errCnt + errDelta
	if totalRuns := nextOK + nextErr; totalRuns > nextApplied {
		nextApplied = totalRuns
	}

	_, err = tx.Exec(ctx,
		`UPDATE os_driver_pack_stats
		 SET applied_count = $2,
		     ok_count = $3,
		     error_count = $4,
		     last_applied_at = CASE WHEN last_applied_at IS NULL OR last_applied_at < $5 THEN $5 ELSE last_applied_at END,
		     recent_json = $6
		 WHERE pack_slug = $1`,
		slug, nextApplied, nextOK, nextErr, entry.At, nextRecent,
	)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// OSDriverPackStats returns cumulative application counters for all OS driver packs.
func (s PostgresStore) OSDriverPackStats(ctx context.Context) ([]OSDriverPackStats, error) {
	if s.Pool == nil {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT pack_slug, applied_count, ok_count, error_count, last_applied_at, recent_json
		 FROM os_driver_pack_stats
		 ORDER BY applied_count DESC, pack_slug ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []OSDriverPackStats
	for rows.Next() {
		var st OSDriverPackStats
		var rawRecent []byte
		if err := rows.Scan(&st.PackSlug, &st.AppliedCount, &st.OKCount, &st.ErrorCount, &st.LastAppliedAt, &rawRecent); err != nil {
			return nil, err
		}
		if len(rawRecent) > 0 {
			_ = json.Unmarshal(rawRecent, &st.Recent)
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
