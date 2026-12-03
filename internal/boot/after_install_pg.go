package boot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s PostgresStore) GetLocalBootMark(ctx context.Context, mac string) (LocalBootMark, bool, error) {
	norm, ok := NormalizeMAC(mac)
	if !ok {
		return LocalBootMark{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var m LocalBootMark
	err := s.Pool.QueryRow(ctx,
		`SELECT mac, installation_id, source, set_by, set_at FROM machine_local_boot WHERE mac = $1`,
		norm,
	).Scan(&m.MAC, &m.InstallationID, &m.Source, &m.SetBy, &m.SetAt)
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
		`SELECT mac, installation_id, source, set_by, set_at FROM machine_local_boot ORDER BY mac`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LocalBootMark{}
	for rows.Next() {
		var m LocalBootMark
		if err := rows.Scan(&m.MAC, &m.InstallationID, &m.Source, &m.SetBy, &m.SetAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s PostgresStore) SetLocalBootMark(ctx context.Context, mark LocalBootMark) error {
	norm, ok := NormalizeMAC(mark.MAC)
	if !ok {
		return fmt.Errorf("invalid MAC %q", mark.MAC)
	}
	if mark.Source != LocalBootSourceChoice && mark.Source != LocalBootSourceManual {
		return fmt.Errorf("invalid mark source %q", mark.Source)
	}
	if mark.SetAt.IsZero() {
		mark.SetAt = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO machine_local_boot (mac, installation_id, source, set_by, set_at)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (mac) DO UPDATE
		 SET installation_id = EXCLUDED.installation_id,
		     source = EXCLUDED.source,
		     set_by = EXCLUDED.set_by,
		     set_at = EXCLUDED.set_at`,
		norm, mark.InstallationID, mark.Source, mark.SetBy, mark.SetAt,
	)
	return err
}

func (s PostgresStore) SetLocalBootChoice(ctx context.Context, mark LocalBootMark) error {
	norm, ok := NormalizeMAC(mark.MAC)
	if !ok {
		return fmt.Errorf("invalid MAC %q", mark.MAC)
	}
	if mark.SetAt.IsZero() {
		mark.SetAt = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO machine_local_boot (mac, installation_id, source, set_by, set_at)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (mac) DO UPDATE
		 SET installation_id = EXCLUDED.installation_id,
		     source = EXCLUDED.source,
		     set_by = EXCLUDED.set_by,
		     set_at = EXCLUDED.set_at
		 WHERE machine_local_boot.source <> 'manual'`,
		norm, mark.InstallationID, LocalBootSourceChoice, mark.SetBy, mark.SetAt,
	)
	return err
}

func (s PostgresStore) DeleteLocalBootMark(ctx context.Context, mac string) error {
	norm, ok := NormalizeMAC(mac)
	if !ok {
		return fmt.Errorf("invalid MAC %q", mac)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.Pool.Exec(ctx, `DELETE FROM machine_local_boot WHERE mac = $1`, norm)
	return err
}

func (s PostgresStore) DeleteLocalBootChoice(ctx context.Context, mac string) error {
	norm, ok := NormalizeMAC(mac)
	if !ok {
		return fmt.Errorf("invalid MAC %q", mac)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := s.Pool.Exec(ctx, `DELETE FROM machine_local_boot WHERE mac = $1 AND source <> 'manual'`, norm)
	return err
}

func (s PostgresStore) DeleteLocalBootChoiceIfUnchanged(ctx context.Context, mark LocalBootMark) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	result, err := s.Pool.Exec(ctx, `DELETE FROM machine_local_boot
		WHERE mac = $1 AND source = $2 AND installation_id = $3 AND set_at = $4`,
		mark.MAC, LocalBootSourceChoice, mark.InstallationID, mark.SetAt)
	return result.RowsAffected() == 1, err
}
