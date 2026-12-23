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

// SoftwareBundle is a named ordered group of software packages that can be bound to installations.
type SoftwareBundle struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	TargetOS    string     `json:"target_os"`
	PackageIDs  []int64    `json:"package_ids"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedBy   string     `json:"updated_by"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

const (
	InstallationSoftwareKindPackage = "package"
	InstallationSoftwareKindBundle  = "bundle"
)

// InstallationSoftwareItem is one ordered entry in an installation's software queue (either a package or a bundle).
type InstallationSoftwareItem struct {
	Kind      string `json:"kind"`
	PackageID int64  `json:"package_id,omitempty"`
	BundleID  int64  `json:"bundle_id,omitempty"`
}

func (it InstallationSoftwareItem) Token() string {
	switch it.Kind {
	case InstallationSoftwareKindBundle:
		if it.BundleID > 0 {
			return "bundle:" + strconv.FormatInt(it.BundleID, 10)
		}
	case InstallationSoftwareKindPackage:
		if it.PackageID > 0 {
			return "package:" + strconv.FormatInt(it.PackageID, 10)
		}
	}
	return ""
}

// ParseInstallationSoftwareItemTokens parses form values ("bundle:<id>", "package:<id>", or bare "<id>" as package)
// preserving order and deduplicating identical entries.
func ParseInstallationSoftwareItemTokens(rawValues []string) []InstallationSoftwareItem {
	var out []InstallationSoftwareItem
	seenPkg := make(map[int64]bool)
	seenBundle := make(map[int64]bool)
	for _, raw := range rawValues {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "bundle:") {
			id, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(s, "bundle:")), 10, 64)
			if err == nil && id > 0 && !seenBundle[id] {
				seenBundle[id] = true
				out = append(out, InstallationSoftwareItem{Kind: InstallationSoftwareKindBundle, BundleID: id})
			}
			continue
		}
		if strings.HasPrefix(s, "package:") {
			s = strings.TrimSpace(strings.TrimPrefix(s, "package:"))
		}
		id, err := strconv.ParseInt(s, 10, 64)
		if err == nil && id > 0 && !seenPkg[id] {
			seenPkg[id] = true
			out = append(out, InstallationSoftwareItem{Kind: InstallationSoftwareKindPackage, PackageID: id})
		}
	}
	return out
}

// SoftwareBundleAllowsPackageOS reports whether a bundle targeting bundleOS may include a package targeting pkgOS.
func SoftwareBundleAllowsPackageOS(bundleOS, pkgOS string) bool {
	switch bundleOS {
	case SoftwareOSWindows:
		return pkgOS == SoftwareOSWindows || pkgOS == SoftwareOSAny
	case SoftwareOSUbuntu:
		return pkgOS == SoftwareOSUbuntu || pkgOS == SoftwareOSAny
	case SoftwareOSAny:
		return pkgOS == SoftwareOSAny
	default:
		return false
	}
}

// ResolveInstallationSoftwareItems expands an installation's ordered queue of bundles and individual packages
// into a flat deduplicated slice of package IDs, preserving the first appearance of each package.
func ResolveInstallationSoftwareItems(items []InstallationSoftwareItem, bundles map[int64]SoftwareBundle, pkgs map[int64]SoftwarePackage) []int64 {
	var out []int64
	seen := make(map[int64]bool)
	addPkg := func(pid int64) {
		if pid <= 0 || seen[pid] {
			return
		}
		if pkgs != nil {
			if _, ok := pkgs[pid]; !ok {
				return
			}
		}
		seen[pid] = true
		out = append(out, pid)
	}
	for _, it := range items {
		switch it.Kind {
		case InstallationSoftwareKindBundle:
			b, ok := bundles[it.BundleID]
			if !ok {
				continue
			}
			for _, pid := range b.PackageIDs {
				addPkg(pid)
			}
		case InstallationSoftwareKindPackage:
			addPkg(it.PackageID)
		}
	}
	return out
}

// SoftwarePackageStore persists software packages, bundles, and installation bindings.
type SoftwarePackageStore interface {
	ListSoftwarePackages(ctx context.Context) ([]SoftwarePackage, error)
	GetSoftwarePackage(ctx context.Context, id int64) (SoftwarePackage, bool, error)
	GetSoftwarePackageBySlug(ctx context.Context, slug string) (SoftwarePackage, bool, error)
	CreateSoftwarePackage(ctx context.Context, p SoftwarePackage) (SoftwarePackage, error)
	UpdateSoftwarePackage(ctx context.Context, p SoftwarePackage) (SoftwarePackage, error)
	UpdateSoftwarePackageFiles(ctx context.Context, id int64, files []SoftwarePackageFile, totalBytes int64, actor string) (SoftwarePackage, error)
	DeleteSoftwarePackage(ctx context.Context, id int64) error

	ListSoftwareBundles(ctx context.Context) ([]SoftwareBundle, error)
	GetSoftwareBundle(ctx context.Context, id int64) (SoftwareBundle, bool, error)
	CreateSoftwareBundle(ctx context.Context, b SoftwareBundle) (SoftwareBundle, error)
	UpdateSoftwareBundle(ctx context.Context, b SoftwareBundle) (SoftwareBundle, error)
	DeleteSoftwareBundle(ctx context.Context, id int64) error

	ListInstallationSoftwareItems(ctx context.Context, installationID int64) ([]InstallationSoftwareItem, error)
	ListAllInstallationSoftwareItems(ctx context.Context) (map[int64][]InstallationSoftwareItem, error)
	SetInstallationSoftwareItems(ctx context.Context, installationID int64, items []InstallationSoftwareItem) error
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

func normalizeSoftwareBundle(b SoftwareBundle) (SoftwareBundle, error) {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" {
		return SoftwareBundle{}, fmt.Errorf("укажите название набора ПО")
	}
	b.Description = strings.TrimSpace(b.Description)
	switch b.TargetOS {
	case SoftwareOSWindows, SoftwareOSUbuntu, SoftwareOSAny:
	default:
		b.TargetOS = SoftwareOSWindows
	}
	seen := make(map[int64]bool, len(b.PackageIDs))
	dedup := make([]int64, 0, len(b.PackageIDs))
	for _, pid := range b.PackageIDs {
		if pid <= 0 || seen[pid] {
			continue
		}
		seen[pid] = true
		dedup = append(dedup, pid)
	}
	b.PackageIDs = dedup
	return b, nil
}

const softwareBundleColumns = `id, name, description, target_os, created_by, created_at, updated_by, updated_at`

func scanSoftwareBundleRow(row pgx.Row) (SoftwareBundle, error) {
	var b SoftwareBundle
	err := row.Scan(
		&b.ID, &b.Name, &b.Description, &b.TargetOS,
		&b.CreatedBy, &b.CreatedAt, &b.UpdatedBy, &b.UpdatedAt,
	)
	if err != nil {
		return SoftwareBundle{}, err
	}
	return b, nil
}

func (s Store) ListSoftwareBundles(ctx context.Context) ([]SoftwareBundle, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+softwareBundleColumns+` FROM software_bundles ORDER BY lower(name), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SoftwareBundle
	byIdx := make(map[int64]int)
	for rows.Next() {
		b, err := scanSoftwareBundleRow(rows)
		if err != nil {
			return nil, err
		}
		byIdx[b.ID] = len(out)
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	pkgRows, err := s.Pool.Query(ctx,
		`SELECT bundle_id, package_id FROM software_bundle_packages ORDER BY bundle_id, sort_order, package_id`,
	)
	if err != nil {
		return nil, err
	}
	defer pkgRows.Close()
	for pkgRows.Next() {
		var bid, pid int64
		if err := pkgRows.Scan(&bid, &pid); err != nil {
			return nil, err
		}
		if idx, ok := byIdx[bid]; ok {
			out[idx].PackageIDs = append(out[idx].PackageIDs, pid)
		}
	}
	return out, pkgRows.Err()
}

func (s Store) GetSoftwareBundle(ctx context.Context, id int64) (SoftwareBundle, bool, error) {
	b, err := scanSoftwareBundleRow(s.Pool.QueryRow(ctx, `SELECT `+softwareBundleColumns+` FROM software_bundles WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return SoftwareBundle{}, false, nil
	}
	if err != nil {
		return SoftwareBundle{}, false, err
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT package_id FROM software_bundle_packages WHERE bundle_id=$1 ORDER BY sort_order, package_id`,
		id,
	)
	if err != nil {
		return SoftwareBundle{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid int64
		if err := rows.Scan(&pid); err != nil {
			return SoftwareBundle{}, false, err
		}
		b.PackageIDs = append(b.PackageIDs, pid)
	}
	if err := rows.Err(); err != nil {
		return SoftwareBundle{}, false, err
	}
	return b, true, nil
}

func (s Store) CreateSoftwareBundle(ctx context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	clean, err := normalizeSoftwareBundle(b)
	if err != nil {
		return SoftwareBundle{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return SoftwareBundle{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	created, err := scanSoftwareBundleRow(tx.QueryRow(ctx,
		`INSERT INTO software_bundles (name, description, target_os, created_by)
		 VALUES ($1, $2, $3, $4)
		 RETURNING `+softwareBundleColumns,
		clean.Name, clean.Description, clean.TargetOS, clean.CreatedBy,
	))
	if err != nil {
		return SoftwareBundle{}, err
	}
	for i, pid := range clean.PackageIDs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO software_bundle_packages (bundle_id, package_id, sort_order) VALUES ($1, $2, $3)`,
			created.ID, pid, i,
		); err != nil {
			return SoftwareBundle{}, err
		}
	}
	created.PackageIDs = append([]int64(nil), clean.PackageIDs...)
	if err := tx.Commit(ctx); err != nil {
		return SoftwareBundle{}, err
	}
	return created, nil
}

func (s Store) UpdateSoftwareBundle(ctx context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	clean, err := normalizeSoftwareBundle(b)
	if err != nil {
		return SoftwareBundle{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return SoftwareBundle{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	updated, err := scanSoftwareBundleRow(tx.QueryRow(ctx,
		`UPDATE software_bundles
		 SET name=$2, description=$3, target_os=$4, updated_by=$5, updated_at=now()
		 WHERE id=$1
		 RETURNING `+softwareBundleColumns,
		b.ID, clean.Name, clean.Description, clean.TargetOS, clean.UpdatedBy,
	))
	if err != nil {
		return SoftwareBundle{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM software_bundle_packages WHERE bundle_id=$1`, b.ID); err != nil {
		return SoftwareBundle{}, err
	}
	for i, pid := range clean.PackageIDs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO software_bundle_packages (bundle_id, package_id, sort_order) VALUES ($1, $2, $3)`,
			b.ID, pid, i,
		); err != nil {
			return SoftwareBundle{}, err
		}
	}
	updated.PackageIDs = append([]int64(nil), clean.PackageIDs...)
	if err := tx.Commit(ctx); err != nil {
		return SoftwareBundle{}, err
	}
	return updated, nil
}

func (s Store) DeleteSoftwareBundle(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM software_bundles WHERE id=$1`, id)
	return err
}

func (s Store) ListInstallationSoftwareItems(ctx context.Context, installationID int64) ([]InstallationSoftwareItem, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT item_kind, COALESCE(package_id, 0), COALESCE(bundle_id, 0)
		 FROM installation_software_items
		 WHERE installation_id=$1
		 ORDER BY sort_order, id`,
		installationID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []InstallationSoftwareItem
	for rows.Next() {
		var it InstallationSoftwareItem
		if err := rows.Scan(&it.Kind, &it.PackageID, &it.BundleID); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (s Store) ListAllInstallationSoftwareItems(ctx context.Context) (map[int64][]InstallationSoftwareItem, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT installation_id, item_kind, COALESCE(package_id, 0), COALESCE(bundle_id, 0)
		 FROM installation_software_items
		 ORDER BY installation_id, sort_order, id`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]InstallationSoftwareItem)
	for rows.Next() {
		var instID int64
		var it InstallationSoftwareItem
		if err := rows.Scan(&instID, &it.Kind, &it.PackageID, &it.BundleID); err != nil {
			return nil, err
		}
		out[instID] = append(out[instID], it)
	}
	return out, rows.Err()
}

func (s Store) SetInstallationSoftwareItems(ctx context.Context, installationID int64, items []InstallationSoftwareItem) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := saveInstallationSoftwareItemsTx(ctx, tx, installationID, items); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func saveInstallationSoftwareItemsTx(ctx context.Context, tx pgx.Tx, installationID int64, items []InstallationSoftwareItem) error {
	if _, err := tx.Exec(ctx, `DELETE FROM installation_software_items WHERE installation_id=$1`, installationID); err != nil {
		return err
	}
	seenPkg := make(map[int64]bool)
	seenBundle := make(map[int64]bool)
	order := 0
	for _, it := range items {
		switch it.Kind {
		case InstallationSoftwareKindBundle:
			if it.BundleID <= 0 || seenBundle[it.BundleID] {
				continue
			}
			seenBundle[it.BundleID] = true
			if _, err := tx.Exec(ctx,
				`INSERT INTO installation_software_items (installation_id, item_kind, bundle_id, sort_order) VALUES ($1, 'bundle', $2, $3)`,
				installationID, it.BundleID, order,
			); err != nil {
				return err
			}
			order++
		case InstallationSoftwareKindPackage:
			if it.PackageID <= 0 || seenPkg[it.PackageID] {
				continue
			}
			seenPkg[it.PackageID] = true
			if _, err := tx.Exec(ctx,
				`INSERT INTO installation_software_items (installation_id, item_kind, package_id, sort_order) VALUES ($1, 'package', $2, $3)`,
				installationID, it.PackageID, order,
			); err != nil {
				return err
			}
			order++
		}
	}
	return nil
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
