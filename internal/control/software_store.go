package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"

	"github.com/jackc/pgx/v5"
)

const (
	SoftwareOSWindows = "windows"
	SoftwareOSUbuntu  = "ubuntu"
	SoftwareOSAny     = "any"
)

// SoftwarePackageFile is a cached file entry persisted in software_packages.files_json.
type SoftwarePackageFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// SoftwarePackage is one managed post-install package in omb_control.
type SoftwarePackage struct {
	ID             int64                 `json:"id"`
	Slug           string                `json:"slug"`
	Name           string                `json:"name"`
	Description    string                `json:"description"`
	TargetOS       string                `json:"target_os"`
	ActionMode     string                `json:"action_mode"`
	ExecContext    string                `json:"exec_context"`
	FirstUserOnly  bool                  `json:"first_user_only"`
	DestDirWindows string                `json:"dest_dir_windows"`
	DestDirUbuntu  string                `json:"dest_dir_ubuntu"`
	InstallCommand string                `json:"install_command"`
	SuccessCodes   string                `json:"success_codes"`
	TimeoutSeconds int                   `json:"timeout_seconds"`
	FileCount      int                   `json:"file_count"`
	TotalBytes     int64                 `json:"total_bytes"`
	Files          []SoftwarePackageFile `json:"files"`
	CreatedBy      string                `json:"created_by"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedBy      string                `json:"updated_by"`
	UpdatedAt      *time.Time            `json:"updated_at"`
}

// SoftwarePackageStore persists software packages and installation bindings.
type SoftwarePackageStore interface {
	ListSoftwarePackages(ctx context.Context) ([]SoftwarePackage, error)
	GetSoftwarePackage(ctx context.Context, id int64) (SoftwarePackage, bool, error)
	GetSoftwarePackageBySlug(ctx context.Context, slug string) (SoftwarePackage, bool, error)
	CreateSoftwarePackage(ctx context.Context, p SoftwarePackage) (SoftwarePackage, error)
	UpdateSoftwarePackage(ctx context.Context, p SoftwarePackage) (SoftwarePackage, error)
	UpdateSoftwarePackageFiles(ctx context.Context, id int64, files []SoftwarePackageFile, totalBytes int64, actor string) (SoftwarePackage, error)
	DeleteSoftwarePackage(ctx context.Context, id int64) error
	ListInstallationSoftwarePackages(ctx context.Context, installationID int64) ([]int64, error)
	ListAllInstallationSoftwareBindings(ctx context.Context) (map[int64][]int64, error)
	SetInstallationSoftwarePackages(ctx context.Context, installationID int64, packageIDs []int64) error
}

func parseSuccessCodes(raw string) []int {
	var out []int
	seen := make(map[int]bool)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if v, err := strconv.Atoi(part); err == nil && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return []int{0, 3010}
	}
	return out
}

func normalizeSoftwarePackage(p SoftwarePackage) (SoftwarePackage, error) {
	p.Slug = strings.ToLower(strings.TrimSpace(p.Slug))
	if !agent.ValidSoftwareSlug(p.Slug) {
		return SoftwarePackage{}, fmt.Errorf("некорректный slug пакета (только строчные латинские буквы, цифры, «-», «_», «.»)")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		p.Name = p.Slug
	}
	p.Description = strings.TrimSpace(p.Description)
	switch p.TargetOS {
	case SoftwareOSWindows, SoftwareOSUbuntu, SoftwareOSAny:
	default:
		p.TargetOS = SoftwareOSWindows
	}
	switch p.ActionMode {
	case boot.SoftwareActionCopy, boot.SoftwareActionInstall, boot.SoftwareActionCopyInstall:
	default:
		p.ActionMode = boot.SoftwareActionInstall
	}
	switch p.ExecContext {
	case boot.SoftwareContextSystem, boot.SoftwareContextUser:
	default:
		p.ExecContext = boot.SoftwareContextSystem
	}
	if p.ExecContext != boot.SoftwareContextUser {
		p.FirstUserOnly = false
	}
	p.DestDirWindows = strings.TrimSpace(p.DestDirWindows)
	p.DestDirUbuntu = strings.TrimSpace(p.DestDirUbuntu)
	p.InstallCommand = strings.TrimSpace(p.InstallCommand)
	p.SuccessCodes = strings.TrimSpace(p.SuccessCodes)
	if p.SuccessCodes == "" {
		p.SuccessCodes = "0,3010"
	}
	if p.TimeoutSeconds < 10 {
		p.TimeoutSeconds = 600
	}
	if p.TimeoutSeconds > 7200 {
		p.TimeoutSeconds = 7200
	}
	if p.ActionMode == boot.SoftwareActionCopy && p.DestDirWindows == "" && p.DestDirUbuntu == "" {
		if p.TargetOS == SoftwareOSWindows || p.TargetOS == SoftwareOSAny {
			p.DestDirWindows = `C:\Users\Public\Desktop\` + p.Slug
		}
		if p.TargetOS == SoftwareOSUbuntu || p.TargetOS == SoftwareOSAny {
			p.DestDirUbuntu = `/home/*/Desktop/` + p.Slug
		}
	}
	if (p.ActionMode == boot.SoftwareActionInstall || p.ActionMode == boot.SoftwareActionCopyInstall) && p.InstallCommand == "" {
		return SoftwarePackage{}, fmt.Errorf("укажите команду установки")
	}
	return p, nil
}

func scanSoftwarePackageRow(row pgx.Row) (SoftwarePackage, error) {
	var p SoftwarePackage
	var filesRaw []byte
	err := row.Scan(
		&p.ID, &p.Slug, &p.Name, &p.Description, &p.TargetOS, &p.ActionMode,
		&p.ExecContext, &p.FirstUserOnly, &p.DestDirWindows, &p.DestDirUbuntu,
		&p.InstallCommand, &p.SuccessCodes, &p.TimeoutSeconds, &p.FileCount,
		&p.TotalBytes, &filesRaw, &p.CreatedBy, &p.CreatedAt, &p.UpdatedBy, &p.UpdatedAt,
	)
	if err != nil {
		return SoftwarePackage{}, err
	}
	if len(filesRaw) > 0 {
		_ = json.Unmarshal(filesRaw, &p.Files)
	}
	if p.Files == nil {
		p.Files = []SoftwarePackageFile{}
	}
	return p, nil
}

const softwarePackageColumns = `id, slug, name, description, target_os, action_mode, exec_context, first_user_only, dest_dir_windows, dest_dir_ubuntu, install_command, success_codes, timeout_seconds, file_count, total_bytes, files_json, created_by, created_at, updated_by, updated_at`

func (s Store) ListSoftwarePackages(ctx context.Context) ([]SoftwarePackage, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+softwarePackageColumns+` FROM software_packages ORDER BY lower(name), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SoftwarePackage
	for rows.Next() {
		p, err := scanSoftwarePackageRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s Store) GetSoftwarePackage(ctx context.Context, id int64) (SoftwarePackage, bool, error) {
	p, err := scanSoftwarePackageRow(s.Pool.QueryRow(ctx, `SELECT `+softwarePackageColumns+` FROM software_packages WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return SoftwarePackage{}, false, nil
	}
	if err != nil {
		return SoftwarePackage{}, false, err
	}
	return p, true, nil
}

func (s Store) GetSoftwarePackageBySlug(ctx context.Context, slug string) (SoftwarePackage, bool, error) {
	p, err := scanSoftwarePackageRow(s.Pool.QueryRow(ctx, `SELECT `+softwarePackageColumns+` FROM software_packages WHERE slug=$1`, strings.ToLower(strings.TrimSpace(slug))))
	if errors.Is(err, pgx.ErrNoRows) {
		return SoftwarePackage{}, false, nil
	}
	if err != nil {
		return SoftwarePackage{}, false, err
	}
	return p, true, nil
}

func (s Store) CreateSoftwarePackage(ctx context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	clean, err := normalizeSoftwarePackage(p)
	if err != nil {
		return SoftwarePackage{}, err
	}
	filesJSON, _ := json.Marshal(clean.Files)
	if len(filesJSON) == 0 || string(filesJSON) == "null" {
		filesJSON = []byte("[]")
	}
	return scanSoftwarePackageRow(s.Pool.QueryRow(ctx,
		`INSERT INTO software_packages (
			slug, name, description, target_os, action_mode, exec_context, first_user_only,
			dest_dir_windows, dest_dir_ubuntu, install_command, success_codes, timeout_seconds,
			file_count, total_bytes, files_json, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING `+softwarePackageColumns,
		clean.Slug, clean.Name, clean.Description, clean.TargetOS, clean.ActionMode,
		clean.ExecContext, clean.FirstUserOnly, clean.DestDirWindows, clean.DestDirUbuntu,
		clean.InstallCommand, clean.SuccessCodes, clean.TimeoutSeconds,
		len(clean.Files), clean.TotalBytes, filesJSON, clean.CreatedBy,
	))
}

func (s Store) UpdateSoftwarePackage(ctx context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	clean, err := normalizeSoftwarePackage(p)
	if err != nil {
		return SoftwarePackage{}, err
	}
	return scanSoftwarePackageRow(s.Pool.QueryRow(ctx,
		`UPDATE software_packages
		 SET name=$2, description=$3, target_os=$4, action_mode=$5, exec_context=$6, first_user_only=$7,
		     dest_dir_windows=$8, dest_dir_ubuntu=$9, install_command=$10, success_codes=$11,
		     timeout_seconds=$12, updated_by=$13, updated_at=now()
		 WHERE id=$1
		 RETURNING `+softwarePackageColumns,
		p.ID, clean.Name, clean.Description, clean.TargetOS, clean.ActionMode,
		clean.ExecContext, clean.FirstUserOnly, clean.DestDirWindows, clean.DestDirUbuntu,
		clean.InstallCommand, clean.SuccessCodes, clean.TimeoutSeconds, clean.UpdatedBy,
	))
}

func (s Store) UpdateSoftwarePackageFiles(ctx context.Context, id int64, files []SoftwarePackageFile, totalBytes int64, actor string) (SoftwarePackage, error) {
	if files == nil {
		files = []SoftwarePackageFile{}
	}
	filesJSON, _ := json.Marshal(files)
	return scanSoftwarePackageRow(s.Pool.QueryRow(ctx,
		`UPDATE software_packages
		 SET file_count=$2, total_bytes=$3, files_json=$4, updated_by=CASE WHEN $5<>'' THEN $5 ELSE updated_by END, updated_at=now()
		 WHERE id=$1
		 RETURNING `+softwarePackageColumns,
		id, len(files), totalBytes, filesJSON, actor,
	))
}

func (s Store) DeleteSoftwarePackage(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM software_packages WHERE id=$1`, id)
	return err
}

func (s Store) ListInstallationSoftwarePackages(ctx context.Context, installationID int64) ([]int64, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT package_id FROM installation_software_packages WHERE installation_id=$1 ORDER BY sort_order, package_id`,
		installationID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var pid int64
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		ids = append(ids, pid)
	}
	return ids, rows.Err()
}

func (s Store) ListAllInstallationSoftwareBindings(ctx context.Context) (map[int64][]int64, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT installation_id, package_id FROM installation_software_packages ORDER BY installation_id, sort_order, package_id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]int64)
	for rows.Next() {
		var instID, pkgID int64
		if err := rows.Scan(&instID, &pkgID); err != nil {
			return nil, err
		}
		out[instID] = append(out[instID], pkgID)
	}
	return out, rows.Err()
}

func (s Store) SetInstallationSoftwarePackages(ctx context.Context, installationID int64, packageIDs []int64) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM installation_software_packages WHERE installation_id=$1`, installationID); err != nil {
		return err
	}
	seen := make(map[int64]bool, len(packageIDs))
	order := 0
	for _, pid := range packageIDs {
		if pid <= 0 || seen[pid] {
			continue
		}
		seen[pid] = true
		if _, err := tx.Exec(ctx,
			`INSERT INTO installation_software_packages (installation_id, package_id, sort_order) VALUES ($1, $2, $3)`,
			installationID, pid, order,
		); err != nil {
			return err
		}
		order++
	}
	return tx.Commit(ctx)
}

func convertAgentSoftwareFiles(in []agent.SoftwareFileEntry) []SoftwarePackageFile {
	out := make([]SoftwarePackageFile, 0, len(in))
	for _, f := range in {
		out = append(out, SoftwarePackageFile{
			Path:   f.Path,
			Size:   f.Size,
			SHA256: f.SHA256,
		})
	}
	return out
}
