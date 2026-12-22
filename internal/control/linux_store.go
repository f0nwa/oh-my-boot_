package control

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"

	"omb/internal/agent"

	"github.com/jackc/pgx/v5"
)

// CreateLinuxSource creates or reuses a linux_sources + boot_profiles row for an
// inspected Linux ISO.
func (s Store) CreateLinuxSource(ctx context.Context, storageID int64, isoPath, isoSHA256, family, distro, version, codename, arch, edition, title string, meta agent.LinuxSourceMeta) (BootProfile, error) {
	if storageID <= 0 || isoPath == "" || strings.HasPrefix(isoPath, "/") || strings.ContainsAny(isoPath, "\\\x00") || path.Clean(isoPath) != isoPath || isoPath == ".." || strings.HasPrefix(isoPath, "../") || !strings.EqualFold(path.Ext(isoPath), ".iso") || !ubuntuSourceDigest.MatchString(isoSHA256) || strings.TrimSpace(title) == "" {
		return BootProfile{}, fmt.Errorf("invalid Linux ISO source identity")
	}
	if !IsSupportedLinuxFamily(family) {
		return BootProfile{}, fmt.Errorf("unsupported Linux source family %q", family)
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return BootProfile{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return BootProfile{}, err
	}
	defer tx.Rollback(ctx)

	key := "linux:" + strconv.FormatInt(storageID, 10) + ":" + isoPath + ":" + isoSHA256
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
		return BootProfile{}, err
	}

	var profile BootProfile
	var rawMeta []byte
	err = tx.QueryRow(ctx,
		`SELECT b.id,b.kind,b.title,l.id,l.storage_id,l.path,l.iso_sha256,l.family,l.distro,l.version,l.codename,l.arch,l.edition,l.state,l.error,l.meta
		 FROM linux_sources l JOIN boot_profiles b ON b.id=l.boot_profile_id
		 WHERE l.storage_id=$1 AND l.path=$2 AND l.iso_sha256=$3`,
		storageID, isoPath, isoSHA256,
	).Scan(
		&profile.ID, &profile.Kind, &profile.Title,
		&profile.LinuxSourceID, &profile.LinuxStorageID, &profile.LinuxPath, &profile.LinuxSHA256,
		&profile.LinuxFamily, &profile.LinuxDistro, &profile.LinuxVersion, &profile.LinuxCodename,
		&profile.LinuxArch, &profile.LinuxEdition, &profile.LinuxState, &profile.LinuxError, &rawMeta,
	)
	if err == pgx.ErrNoRows {
		profile = BootProfile{
			Kind:           BootProfileLinuxISO,
			Title:          strings.TrimSpace(title),
			LinuxStorageID: storageID,
			LinuxPath:      isoPath,
			LinuxSHA256:    isoSHA256,
			LinuxFamily:    family,
			LinuxDistro:    strings.TrimSpace(distro),
			LinuxVersion:   strings.TrimSpace(version),
			LinuxCodename:  strings.TrimSpace(codename),
			LinuxArch:      strings.TrimSpace(arch),
			LinuxEdition:   strings.TrimSpace(edition),
			LinuxState:     "verified",
			LinuxMeta:      meta,
		}
		if profile.LinuxArch == "" {
			profile.LinuxArch = "amd64"
		}
		if err = tx.QueryRow(ctx, `INSERT INTO boot_profiles(kind,title) VALUES($1,$2) RETURNING id`, profile.Kind, profile.Title).Scan(&profile.ID); err != nil {
			return BootProfile{}, err
		}
		if err = tx.QueryRow(ctx,
			`INSERT INTO linux_sources(boot_profile_id,storage_id,path,iso_sha256,family,distro,version,codename,arch,edition,state,meta)
			 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb) RETURNING id`,
			profile.ID, storageID, isoPath, isoSHA256, profile.LinuxFamily, profile.LinuxDistro,
			profile.LinuxVersion, profile.LinuxCodename, profile.LinuxArch, profile.LinuxEdition,
			profile.LinuxState, string(metaJSON),
		).Scan(&profile.LinuxSourceID); err != nil {
			return BootProfile{}, err
		}
	} else if err != nil {
		return BootProfile{}, err
	} else if len(rawMeta) > 0 {
		_ = json.Unmarshal(rawMeta, &profile.LinuxMeta)
	}
	if err := tx.Commit(ctx); err != nil {
		return BootProfile{}, err
	}
	return profile, nil
}

// SetLinuxSourceState updates state and error message for a linux_sources row.
func (s Store) SetLinuxSourceState(ctx context.Context, sourceID int64, state, errMsg string) error {
	if sourceID <= 0 {
		return fmt.Errorf("invalid linux source id")
	}
	_, err := s.Pool.Exec(ctx, `UPDATE linux_sources SET state=$2, error=$3 WHERE id=$1`, sourceID, state, errMsg)
	return err
}

// LinuxSources returns all registered Linux ISO sources ordered by ID.
func (s Store) LinuxSources(ctx context.Context) ([]LinuxSourceRecord, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id,boot_profile_id,storage_id,path,iso_sha256,family,distro,version,codename,arch,edition,state,error,meta
		 FROM linux_sources ORDER BY id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LinuxSourceRecord
	for rows.Next() {
		var rec LinuxSourceRecord
		var rawMeta []byte
		if err := rows.Scan(
			&rec.ID, &rec.BootProfileID, &rec.StorageID, &rec.Path, &rec.ISOSha256,
			&rec.Family, &rec.Distro, &rec.Version, &rec.Codename, &rec.Arch, &rec.Edition,
			&rec.State, &rec.Error, &rawMeta,
		); err != nil {
			return nil, err
		}
		if len(rawMeta) > 0 {
			_ = json.Unmarshal(rawMeta, &rec.Meta)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// LinuxSourceByID fetches one linux_sources row by ID.
func (s Store) LinuxSourceByID(ctx context.Context, id int64) (LinuxSourceRecord, error) {
	var rec LinuxSourceRecord
	var rawMeta []byte
	err := s.Pool.QueryRow(ctx,
		`SELECT id,boot_profile_id,storage_id,path,iso_sha256,family,distro,version,codename,arch,edition,state,error,meta
		 FROM linux_sources WHERE id=$1`,
		id,
	).Scan(
		&rec.ID, &rec.BootProfileID, &rec.StorageID, &rec.Path, &rec.ISOSha256,
		&rec.Family, &rec.Distro, &rec.Version, &rec.Codename, &rec.Arch, &rec.Edition,
		&rec.State, &rec.Error, &rawMeta,
	)
	if err == nil && len(rawMeta) > 0 {
		_ = json.Unmarshal(rawMeta, &rec.Meta)
	}
	return rec, err
}

// LinuxSourceByBootProfile fetches one linux_sources row by boot_profile_id.
func (s Store) LinuxSourceByBootProfile(ctx context.Context, bootProfileID int64) (LinuxSourceRecord, error) {
	var rec LinuxSourceRecord
	var rawMeta []byte
	err := s.Pool.QueryRow(ctx,
		`SELECT id,boot_profile_id,storage_id,path,iso_sha256,family,distro,version,codename,arch,edition,state,error,meta
		 FROM linux_sources WHERE boot_profile_id=$1`,
		bootProfileID,
	).Scan(
		&rec.ID, &rec.BootProfileID, &rec.StorageID, &rec.Path, &rec.ISOSha256,
		&rec.Family, &rec.Distro, &rec.Version, &rec.Codename, &rec.Arch, &rec.Edition,
		&rec.State, &rec.Error, &rawMeta,
	)
	if err == nil && len(rawMeta) > 0 {
		_ = json.Unmarshal(rawMeta, &rec.Meta)
	}
	return rec, err
}

// ListLinuxAnswers returns all stored Linux answer files (Preseed, etc.).
func (s Store) ListLinuxAnswers(ctx context.Context) ([]LinuxAnswerRecord, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT la.id,la.format,la.title,la.description,la.content,la.sha256,la.wipes_disk,
		        la.created_by,la.updated_by,COALESCE(cu.username,''),COALESCE(uu.username,''),la.created_at,la.updated_at
		 FROM linux_answers la
		 LEFT JOIN users cu ON cu.id = la.created_by
		 LEFT JOIN users uu ON uu.id = la.updated_by
		 ORDER BY la.id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LinuxAnswerRecord
	for rows.Next() {
		var r LinuxAnswerRecord
		if err := rows.Scan(
			&r.ID, &r.Format, &r.Title, &r.Description, &r.Content,
			&r.SHA256, &r.WipesDisk, &r.CreatedBy, &r.UpdatedBy, &r.Author, &r.UpdatedByName, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LinuxAnswerByID fetches one linux_answers row by ID.
func (s Store) LinuxAnswerByID(ctx context.Context, id int64) (LinuxAnswerRecord, error) {
	var r LinuxAnswerRecord
	err := s.Pool.QueryRow(ctx,
		`SELECT id,format,title,description,content,sha256,wipes_disk,created_by,updated_by,created_at,updated_at
		 FROM linux_answers WHERE id=$1`,
		id,
	).Scan(
		&r.ID, &r.Format, &r.Title, &r.Description, &r.Content,
		&r.SHA256, &r.WipesDisk, &r.CreatedBy, &r.UpdatedBy, &r.CreatedAt, &r.UpdatedAt,
	)
	return r, err
}

// CreateLinuxAnswer inserts a new Linux answer file.
func (s Store) CreateLinuxAnswer(ctx context.Context, rec LinuxAnswerRecord) (LinuxAnswerRecord, error) {
	rec.Title = strings.TrimSpace(rec.Title)
	rec.Description = strings.TrimSpace(rec.Description)
	if rec.Format == "" {
		rec.Format = "preseed"
	}
	if rec.Format != "preseed" && rec.Format != "kickstart" && rec.Format != "alterator" {
		return LinuxAnswerRecord{}, fmt.Errorf("unsupported linux answer format %q", rec.Format)
	}
	if rec.Title == "" {
		return LinuxAnswerRecord{}, fmt.Errorf("linux answer title is required")
	}
	if len(rec.Content) == 0 || len(rec.Content) > maxLinuxAnswerBytes {
		return LinuxAnswerRecord{}, fmt.Errorf("linux answer content size is invalid")
	}
	rec.Content = strings.ReplaceAll(rec.Content, "\r\n", "\n")
	rec.SHA256 = sha256HexString(rec.Content)
	switch rec.Format {
	case "kickstart":
		rec.WipesDisk = DetectKickstartWipesDisk(rec.Content)
	case "alterator":
		rec.WipesDisk = DetectAlteratorWipesDisk(rec.Content)
	default:
		rec.WipesDisk = DetectPreseedWipesDisk(rec.Content)
	}

	err := s.Pool.QueryRow(ctx,
		`INSERT INTO linux_answers(format,title,description,content,sha256,wipes_disk,created_by,updated_by)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		 RETURNING id,created_at,updated_at`,
		rec.Format, rec.Title, rec.Description, rec.Content, rec.SHA256, rec.WipesDisk, rec.CreatedBy, rec.UpdatedBy,
	).Scan(&rec.ID, &rec.CreatedAt, &rec.UpdatedAt)
	return rec, err
}

// UpdateLinuxAnswer updates an existing Linux answer file.
func (s Store) UpdateLinuxAnswer(ctx context.Context, rec LinuxAnswerRecord) (LinuxAnswerRecord, error) {
	rec.Title = strings.TrimSpace(rec.Title)
	rec.Description = strings.TrimSpace(rec.Description)
	if rec.ID <= 0 || rec.Title == "" {
		return LinuxAnswerRecord{}, fmt.Errorf("invalid linux answer update")
	}
	if len(rec.Content) == 0 || len(rec.Content) > maxLinuxAnswerBytes {
		return LinuxAnswerRecord{}, fmt.Errorf("linux answer content size is invalid")
	}
	rec.Content = strings.ReplaceAll(rec.Content, "\r\n", "\n")
	rec.SHA256 = sha256HexString(rec.Content)
	var existingFormat string
	if err := s.Pool.QueryRow(ctx, `SELECT format FROM linux_answers WHERE id=$1`, rec.ID).Scan(&existingFormat); err != nil {
		return LinuxAnswerRecord{}, err
	}
	switch existingFormat {
	case "kickstart":
		rec.WipesDisk = DetectKickstartWipesDisk(rec.Content)
	case "alterator":
		rec.WipesDisk = DetectAlteratorWipesDisk(rec.Content)
	default:
		rec.WipesDisk = DetectPreseedWipesDisk(rec.Content)
	}

	err := s.Pool.QueryRow(ctx,
		`UPDATE linux_answers
		 SET title=$2, description=$3, content=$4, sha256=$5, wipes_disk=$6, updated_by=$7, updated_at=now()
		 WHERE id=$1
		 RETURNING format,created_by,created_at,updated_at`,
		rec.ID, rec.Title, rec.Description, rec.Content, rec.SHA256, rec.WipesDisk, rec.UpdatedBy,
	).Scan(&rec.Format, &rec.CreatedBy, &rec.CreatedAt, &rec.UpdatedAt)
	return rec, err
}

// DeleteLinuxAnswer removes a Linux answer file and its script_revisions.
func (s Store) DeleteLinuxAnswer(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("invalid linux answer id")
	}
	if _, err := s.Pool.Exec(ctx, `DELETE FROM linux_answers WHERE id=$1`, id); err != nil {
		return err
	}
	_, _ = s.Pool.Exec(ctx, `DELETE FROM script_revisions WHERE entity_kind='linux_answer' AND entity_id=$1`, id)
	return nil
}
