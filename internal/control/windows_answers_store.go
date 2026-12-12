package control

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func (s Store) CreateWindowsAnswer(ctx context.Context, variant WindowsAnswerVariant) (WindowsAnswerVariant, error) {
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO windows_answer_variants (title,description,folder,sha256,size_bytes,state,wipes_disk,disk_summary,target_summary)
		 VALUES ($1,$2,$3,$4,$5,'pending',$6,$7,$8) RETURNING id,state,created_at`,
		variant.Title, variant.Description, variant.Folder, variant.SHA256, variant.Size, variant.WipesDisk, variant.Disk, variant.Target,
	).Scan(&variant.ID, &variant.State, &variant.CreatedAt)
	return variant, err
}

func (s Store) UpdateWindowsAnswer(ctx context.Context, variant WindowsAnswerVariant) (WindowsAnswerVariant, error) {
	err := s.Pool.QueryRow(ctx,
		`UPDATE windows_answer_variants
		 SET title=$2,description=$3,sha256=$4,size_bytes=$5,state='ready',last_error='',wipes_disk=$6,disk_summary=$7,target_summary=$8
		 WHERE id=$1
		 RETURNING id,title,description,folder,sha256,size_bytes,state,last_error,wipes_disk,created_at,disk_summary,target_summary`,
		variant.ID, variant.Title, variant.Description, variant.SHA256, variant.Size, variant.WipesDisk, variant.Disk, variant.Target,
	).Scan(&variant.ID, &variant.Title, &variant.Description, &variant.Folder, &variant.SHA256, &variant.Size, &variant.State, &variant.Error, &variant.WipesDisk, &variant.CreatedAt, &variant.Disk, &variant.Target)
	return variant, err
}

func (s Store) SetWindowsAnswerState(ctx context.Context, id int64, state, lastError string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE windows_answer_variants SET state=$2,last_error=$3 WHERE id=$1`, id, state, lastError)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s Store) WindowsAnswers(ctx context.Context) ([]WindowsAnswerVariant, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id,title,description,folder,sha256,size_bytes,state,last_error,wipes_disk,created_at,disk_summary,target_summary FROM windows_answer_variants ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	variants := []WindowsAnswerVariant{}
	for rows.Next() {
		var v WindowsAnswerVariant
		if err := rows.Scan(&v.ID, &v.Title, &v.Description, &v.Folder, &v.SHA256, &v.Size, &v.State, &v.Error, &v.WipesDisk, &v.CreatedAt, &v.Disk, &v.Target); err != nil {
			return nil, err
		}
		variants = append(variants, v)
	}
	return variants, rows.Err()
}

func (s Store) WindowsAnswer(ctx context.Context, id int64) (WindowsAnswerVariant, error) {
	var v WindowsAnswerVariant
	err := s.Pool.QueryRow(ctx,
		`SELECT id,title,description,folder,sha256,size_bytes,state,last_error,wipes_disk,created_at,disk_summary,target_summary FROM windows_answer_variants WHERE id=$1`, id,
	).Scan(&v.ID, &v.Title, &v.Description, &v.Folder, &v.SHA256, &v.Size, &v.State, &v.Error, &v.WipesDisk, &v.CreatedAt, &v.Disk, &v.Target)
	return v, err
}

func (s Store) DeleteWindowsAnswer(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM windows_answer_variants WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	_, _ = s.Pool.Exec(ctx, `DELETE FROM post_script_links WHERE answer_kind='windows' AND answer_id=$1`, id)
	_, _ = s.Pool.Exec(ctx, `DELETE FROM script_revisions WHERE entity_kind='windows_answer' AND entity_id=$1`, id)
	return nil
}

func (s Store) SetWindowsAnswerMetadata(ctx context.Context, id int64, title, description string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE windows_answer_variants SET title=$2,description=$3 WHERE id=$1`, id, title, description)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s Store) SetWindowsAnswerWipesDisk(ctx context.Context, id int64, wipes bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE windows_answer_variants SET wipes_disk=$2 WHERE id=$1`, id, wipes)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s Store) SetWindowsAnswerTarget(ctx context.Context, id int64, target WindowsAnswerTarget) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE windows_answer_variants SET target_summary=$2 WHERE id=$1`, id, target)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}
