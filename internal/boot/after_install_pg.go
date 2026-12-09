package boot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s PostgresStore) GetLocalBootMark(ctx context.Context, key string) (LocalBootMark, bool, error) {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return LocalBootMark{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var m LocalBootMark
	err := s.Pool.QueryRow(ctx,
		`SELECT machine_key, mac, installation_id, source, set_by, set_at FROM machine_local_boot WHERE machine_key = $1`,
		norm,
	).Scan(&m.MachineKey, &m.MAC, &m.InstallationID, &m.Source, &m.SetBy, &m.SetAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return LocalBootMark{}, false, nil
	}
	if err != nil {
		return LocalBootMark{}, false, err
	}
	return m, true, nil
}

func (s PostgresStore) ListLocalBootMarks(ctx context.Context) ([]LocalBootMark, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := s.Pool.Query(ctx,
		`SELECT machine_key, mac, installation_id, source, set_by, set_at FROM machine_local_boot ORDER BY machine_key`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LocalBootMark{}
	for rows.Next() {
		var m LocalBootMark
		if err := rows.Scan(&m.MachineKey, &m.MAC, &m.InstallationID, &m.Source, &m.SetBy, &m.SetAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s PostgresStore) SetLocalBootMark(ctx context.Context, mark LocalBootMark) error {
	key, err := normalizeLocalBootMarkKey(&mark)
	if err != nil {
		return err
	}
	if mark.Source != LocalBootSourceChoice && mark.Source != LocalBootSourceManual {
		return fmt.Errorf("invalid mark source %q", mark.Source)
	}
	if mark.SetAt.IsZero() {
		mark.SetAt = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO machine_local_boot (machine_key, mac, installation_id, source, set_by, set_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (machine_key) DO UPDATE
		 SET mac = CASE WHEN EXCLUDED.mac <> '' THEN EXCLUDED.mac ELSE machine_local_boot.mac END,
		     installation_id = EXCLUDED.installation_id,
		     source = EXCLUDED.source,
		     set_by = EXCLUDED.set_by,
		     set_at = EXCLUDED.set_at`,
		key, mark.MAC, mark.InstallationID, mark.Source, mark.SetBy, mark.SetAt,
	)
	return err
}

func (s PostgresStore) SetLocalBootChoice(ctx context.Context, mark LocalBootMark) error {
	key, err := normalizeLocalBootMarkKey(&mark)
	if err != nil {
		return err
	}
	if mark.SetAt.IsZero() {
		mark.SetAt = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO machine_local_boot (machine_key, mac, installation_id, source, set_by, set_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (machine_key) DO UPDATE
		 SET mac = CASE WHEN EXCLUDED.mac <> '' THEN EXCLUDED.mac ELSE machine_local_boot.mac END,
		     installation_id = EXCLUDED.installation_id,
		     source = EXCLUDED.source,
		     set_by = EXCLUDED.set_by,
		     set_at = EXCLUDED.set_at
		 WHERE machine_local_boot.source <> 'manual'`,
		key, mark.MAC, mark.InstallationID, LocalBootSourceChoice, mark.SetBy, mark.SetAt,
	)
	return err
}

func (s PostgresStore) DeleteLocalBootMark(ctx context.Context, key string) error {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return fmt.Errorf("invalid machine key %q", key)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.Pool.Exec(ctx, `DELETE FROM machine_local_boot WHERE machine_key = $1`, norm)
	return err
}

func (s PostgresStore) DeleteLocalBootChoice(ctx context.Context, key string) error {
	norm, ok := NormalizeMachineKey(key)
	if !ok {
		return fmt.Errorf("invalid machine key %q", key)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.Pool.Exec(ctx, `DELETE FROM machine_local_boot WHERE machine_key = $1 AND source <> 'manual'`, norm)
	return err
}

func (s PostgresStore) DeleteLocalBootChoiceIfUnchanged(ctx context.Context, mark LocalBootMark) (bool, error) {
	key, err := normalizeLocalBootMarkKey(&mark)
	if err != nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	result, err := s.Pool.Exec(ctx, `DELETE FROM machine_local_boot
		WHERE machine_key = $1 AND source = $2 AND installation_id = $3 AND set_at = $4`,
		key, LocalBootSourceChoice, mark.InstallationID, mark.SetAt)
	return result.RowsAffected() == 1, err
}
