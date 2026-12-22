package boot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct {
	Pool *pgxpool.Pool
}

func (s PostgresStore) Recent(limit int) ([]Event, error) {
	if limit < 1 || limit > 1000 {
		limit = 30
	}
	return s.RecentPaged(limit, nil, 0, "")
}

func (s PostgresStore) RecentPaged(limit int, beforeTime *time.Time, beforeID int64, mac string) ([]Event, error) {
	return s.RecentPagedQuery(limit, beforeTime, beforeID, mac, "")
}

func (s PostgresStore) RecentPagedQuery(limit int, beforeTime *time.Time, beforeID int64, mac, q string) ([]Event, error) {
	return s.RecentPagedFilter(limit, beforeTime, beforeID, mac, "", q)
}

func (s PostgresStore) RecentPagedFilter(limit int, beforeTime *time.Time, beforeID int64, mac, machineKey, q string) ([]Event, error) {
	if limit < 1 || limit > 1000 {
		limit = 50
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var conditions []string
	var args []any
	argIdx := 1

	if beforeTime != nil && !beforeTime.IsZero() && beforeID > 0 {
		conditions = append(conditions, fmt.Sprintf("(occurred_at, id) < ($%d, $%d)", argIdx, argIdx+1))
		args = append(args, *beforeTime, beforeID)
		argIdx += 2
	} else if beforeTime != nil && !beforeTime.IsZero() {
		conditions = append(conditions, fmt.Sprintf("occurred_at < $%d", argIdx))
		args = append(args, *beforeTime)
		argIdx++
	} else if beforeID > 0 {
		conditions = append(conditions, fmt.Sprintf("id < $%d", argIdx))
		args = append(args, beforeID)
		argIdx++
	}

	if machineKey != "" {
		conditions = append(conditions, fmt.Sprintf("machine_key = $%d", argIdx))
		args = append(args, machineKey)
		argIdx++
	} else if mac != "" {
		conditions = append(conditions, fmt.Sprintf("mac = $%d", argIdx))
		args = append(args, mac)
		argIdx++
	}

	for _, tok := range strings.Fields(strings.TrimSpace(q)) {
		conditions = append(conditions, fmt.Sprintf("(kind ILIKE $%d OR path ILIKE $%d OR remote_addr ILIKE $%d OR mac ILIKE $%d OR machine_key ILIKE $%d)", argIdx, argIdx, argIdx, argIdx, argIdx))
		args = append(args, "%"+tok+"%")
		argIdx++
	}

	query := "SELECT id, occurred_at, kind, path, remote_addr, mac, machine_key, status, bytes, size FROM boot_events"
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY occurred_at DESC, id DESC LIMIT $%d", argIdx)
	args = append(args, limit)

	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := make([]Event, 0, limit)
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Path, &e.RemoteAddr, &e.MAC, &e.MachineKey, &e.Status, &e.Bytes, &e.Size); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s PostgresStore) Insert(ctx context.Context, event Event) error {
	mk := event.MachineKey
	if mk == "" && event.MAC != "" {
		if m, ok := NormalizeMAC(event.MAC); ok {
			mk = "mac:" + m
		}
	}
	_, err := s.Pool.Exec(ctx,
		"INSERT INTO boot_events (occurred_at, kind, path, remote_addr, mac, machine_key, status, bytes, size) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)",
		event.At, event.Kind, event.Path, event.RemoteAddr, event.MAC, mk, event.Status, event.Bytes, event.Size,
	)
	if err == nil {
		switch event.Kind {
		case "os_drivers", "os_drivers_run":
			s.recordOSDriverEventStats(ctx, event, mk)
		case "asset":
			s.recordAnswerScriptEventStats(ctx, event)
		}
	}
	return err
}

// DeleteBefore removes requests logged before the given time.
func (s PostgresStore) DeleteBefore(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, "DELETE FROM boot_events WHERE occurred_at < $1", before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// DeleteMachineEvents removes boot_events belonging to a single machine key
// (and optionally legacy rows with empty machine_key matching its unique MAC).
func (s PostgresStore) DeleteMachineEvents(ctx context.Context, machineKey, legacyMAC string) (int64, error) {
	normKey, ok := NormalizeMachineKey(machineKey)
	if !ok {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if mac, ok := NormalizeMAC(legacyMAC); ok {
		tag, err := s.Pool.Exec(ctx,
			"DELETE FROM boot_events WHERE machine_key = $1 OR ((machine_key = '' OR machine_key = $3) AND mac = $2)",
			normKey, mac, "mac:"+mac,
		)
		if err != nil {
			return 0, err
		}
		return tag.RowsAffected(), nil
	}
	tag, err := s.Pool.Exec(ctx, "DELETE FROM boot_events WHERE machine_key = $1", normKey)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// Stats counts the requests, finds the oldest and measures the table.
func (s PostgresStore) Stats(ctx context.Context) (JournalStats, error) {
	var stats JournalStats
	err := s.Pool.QueryRow(ctx, "SELECT count(*), min(occurred_at), pg_total_relation_size('boot_events') FROM boot_events").Scan(&stats.Count, &stats.Oldest, &stats.Bytes)
	return stats, err
}
