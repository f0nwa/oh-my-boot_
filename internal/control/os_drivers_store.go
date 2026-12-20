package control

import (
	"context"
	"fmt"
	"strings"
	"time"

	"omb/internal/agent"

	"github.com/jackc/pgx/v5"
)

const (
	OSDriversModeOff    = "off"
	OSDriversModeAuto   = "auto"
	OSDriversModeManual = "manual"
)

// OSDriverPack represents one target-OS Windows driver folder stored in /var/lib/omb/os-drivers/<slug>.
type OSDriverPack struct {
	ID              int64
	Slug            string
	Title           string
	Description     string
	SourceKind      string
	IsCommon        bool
	Enabled         bool
	DisabledEntries []string
	ModelPatterns   []string
	INFCount        int
	FileCount       int
	SizeBytes       int64
	Author          string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// KnownMachineModel is a distinct hardware model seen in the Machines registry.
type KnownMachineModel struct {
	Manufacturer string
	Product      string
	Count        int
}

// OSDriverPackStore persists OS driver packs metadata and machine model suggestions.
type OSDriverPackStore interface {
	ListOSDriverPacks(ctx context.Context) ([]OSDriverPack, error)
	OSDriverPack(ctx context.Context, id int64) (OSDriverPack, error)
	UpsertScannedOSDriverPack(ctx context.Context, scan agent.OSDriverPackScan, sourceKind, author string) (OSDriverPack, error)
	UpdateOSDriverPackMetadata(ctx context.Context, id int64, title, description string, isCommon bool, modelPatterns []string) (OSDriverPack, error)
	UpdateOSDriverPackStats(ctx context.Context, id int64, scan agent.OSDriverPackScan) (OSDriverPack, error)
	SetOSDriverPackEnabled(ctx context.Context, id int64, enabled bool) (OSDriverPack, error)
	SetOSDriverPacksEnabled(ctx context.Context, ids []int64, enabled bool) (int, error)
	SetOSDriverPackDisabledEntries(ctx context.Context, id int64, entries []string) (OSDriverPack, error)
	DeleteOSDriverPack(ctx context.Context, id int64) error
	PruneMissingOSDriverPacks(ctx context.Context, presentSlugs []string) (int, error)
	KnownMachineModels(ctx context.Context) ([]KnownMachineModel, error)
}

func (s *Server) osDriverStore() OSDriverPackStore {
	if s == nil || s.Store == nil {
		return nil
	}
	st, _ := s.Store.(OSDriverPackStore)
	return st
}

func normalizeOSDriversMode(mode string) (string, error) {
	switch strings.TrimSpace(mode) {
	case "", OSDriversModeOff:
		return OSDriversModeOff, nil
	case OSDriversModeAuto:
		return OSDriversModeAuto, nil
	case OSDriversModeManual:
		return OSDriversModeManual, nil
	default:
		return "", fmt.Errorf("invalid OS drivers mode %q", mode)
	}
}

func sanitizeModelPatterns(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if len(p) > 160 {
			p = p[:160]
		}
		key := strings.ToLower(p)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, p)
		if len(out) >= 64 {
			break
		}
	}
	return out
}

func defaultTitleForOSDriverSlug(slug string) string {
	if strings.EqualFold(slug, "_common") {
		return "Общие драйверы (_common)"
	}
	r := strings.NewReplacer("_", " ", "-", " ")
	return strings.TrimSpace(r.Replace(slug))
}

func defaultPatternsForOSDriverSlug(slug string) []string {
	if strings.EqualFold(slug, "_common") {
		return []string{}
	}
	label := defaultTitleForOSDriverSlug(slug)
	if label == "" {
		return []string{}
	}
	return []string{"*" + label + "*"}
}

func sanitizeDisabledEntries(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, name := range raw {
		name = strings.TrimSpace(name)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`+"\x00") {
			continue
		}
		if len(name) > 255 {
			continue
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, name)
	}
	return out
}

func isOSDriverEntryDisabled(disabled []string, name string) bool {
	target := strings.ToLower(strings.TrimSpace(name))
	if target == "" {
		return false
	}
	for _, item := range disabled {
		if strings.ToLower(strings.TrimSpace(item)) == target {
			return true
		}
	}
	return false
}

func toggleDisabledEntry(disabled []string, name string, enabled bool) []string {
	name = strings.TrimSpace(name)
	target := strings.ToLower(name)
	out := make([]string, 0, len(disabled)+1)
	for _, item := range sanitizeDisabledEntries(disabled) {
		if strings.ToLower(item) == target {
			continue
		}
		out = append(out, item)
	}
	if !enabled && name != "" {
		out = append(out, name)
	}
	return out
}

func renameDisabledEntry(disabled []string, oldName, newName string) ([]string, bool) {
	oldKey := strings.ToLower(strings.TrimSpace(oldName))
	newName = strings.TrimSpace(newName)
	if oldKey == "" || newName == "" || len(disabled) == 0 {
		return disabled, false
	}
	changed := false
	out := make([]string, 0, len(disabled))
	for _, item := range disabled {
		if strings.ToLower(strings.TrimSpace(item)) == oldKey {
			out = append(out, newName)
			changed = true
		} else {
			out = append(out, item)
		}
	}
	if !changed {
		return disabled, false
	}
	return sanitizeDisabledEntries(out), true
}

func pruneDisabledEntries(disabled, presentDirs []string) ([]string, bool) {
	if len(disabled) == 0 {
		return []string{}, false
	}
	present := make(map[string]string, len(presentDirs))
	for _, d := range presentDirs {
		d = strings.TrimSpace(d)
		if d != "" {
			present[strings.ToLower(d)] = d
		}
	}
	out := make([]string, 0, len(disabled))
	changed := false
	for _, item := range disabled {
		canonical, ok := present[strings.ToLower(strings.TrimSpace(item))]
		if !ok {
			changed = true
			continue
		}
		if canonical != item {
			changed = true
		}
		out = append(out, canonical)
	}
	sanitized := sanitizeDisabledEntries(out)
	if len(sanitized) != len(disabled) {
		changed = true
	}
	return sanitized, changed
}

func (s Store) ListOSDriverPacks(ctx context.Context) ([]OSDriverPack, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, slug, title, description, source_kind, is_common, enabled, disabled_entries, model_patterns,
		       inf_count, file_count, size_bytes, author, created_at, updated_at
		FROM windows_os_driver_packs
		ORDER BY is_common DESC, lower(COALESCE(NULLIF(title, ''), slug)), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OSDriverPack
	for rows.Next() {
		var p OSDriverPack
		if err := rows.Scan(
			&p.ID, &p.Slug, &p.Title, &p.Description, &p.SourceKind, &p.IsCommon, &p.Enabled, &p.DisabledEntries, &p.ModelPatterns,
			&p.INFCount, &p.FileCount, &p.SizeBytes, &p.Author, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if p.ModelPatterns == nil {
			p.ModelPatterns = []string{}
		}
		if p.DisabledEntries == nil {
			p.DisabledEntries = []string{}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s Store) OSDriverPack(ctx context.Context, id int64) (OSDriverPack, error) {
	var p OSDriverPack
	err := s.Pool.QueryRow(ctx, `
		SELECT id, slug, title, description, source_kind, is_common, enabled, disabled_entries, model_patterns,
		       inf_count, file_count, size_bytes, author, created_at, updated_at
		FROM windows_os_driver_packs
		WHERE id = $1`, id).Scan(
		&p.ID, &p.Slug, &p.Title, &p.Description, &p.SourceKind, &p.IsCommon, &p.Enabled, &p.DisabledEntries, &p.ModelPatterns,
		&p.INFCount, &p.FileCount, &p.SizeBytes, &p.Author, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return OSDriverPack{}, pgx.ErrNoRows
	}
	if err != nil {
		return OSDriverPack{}, err
	}
	if p.ModelPatterns == nil {
		p.ModelPatterns = []string{}
	}
	if p.DisabledEntries == nil {
		p.DisabledEntries = []string{}
	}
	return p, nil
}

func (s Store) UpsertScannedOSDriverPack(ctx context.Context, scan agent.OSDriverPackScan, sourceKind, author string) (OSDriverPack, error) {
	if sourceKind != "web" && sourceKind != "fs" {
		sourceKind = "fs"
	}
	isCommon := strings.EqualFold(scan.Slug, "_common")
	title := defaultTitleForOSDriverSlug(scan.Slug)
	patterns := defaultPatternsForOSDriverSlug(scan.Slug)
	var p OSDriverPack
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO windows_os_driver_packs (
			slug, title, description, source_kind, is_common, enabled, model_patterns,
			inf_count, file_count, size_bytes, author, updated_at
		) VALUES ($1, $2, '', $3, $4, ($6 > 0), $5, $6, $7, $8, $9, now())
		ON CONFLICT (slug) DO UPDATE SET
			inf_count = EXCLUDED.inf_count,
			file_count = EXCLUDED.file_count,
			size_bytes = EXCLUDED.size_bytes,
			enabled = CASE
				WHEN EXCLUDED.inf_count = 0 THEN FALSE
				WHEN windows_os_driver_packs.inf_count = 0 AND EXCLUDED.inf_count > 0 THEN TRUE
				ELSE windows_os_driver_packs.enabled
			END,
			updated_at = now()
		RETURNING id, slug, title, description, source_kind, is_common, enabled, disabled_entries, model_patterns,
		          inf_count, file_count, size_bytes, author, created_at, updated_at`,
		scan.Slug, title, sourceKind, isCommon, patterns,
		scan.INFCount, scan.FileCount, scan.SizeBytes, strings.TrimSpace(author),
	).Scan(
		&p.ID, &p.Slug, &p.Title, &p.Description, &p.SourceKind, &p.IsCommon, &p.Enabled, &p.DisabledEntries, &p.ModelPatterns,
		&p.INFCount, &p.FileCount, &p.SizeBytes, &p.Author, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return OSDriverPack{}, err
	}
	if p.ModelPatterns == nil {
		p.ModelPatterns = []string{}
	}
	if p.DisabledEntries == nil {
		p.DisabledEntries = []string{}
	}
	return p, nil
}

func (s Store) UpdateOSDriverPackMetadata(ctx context.Context, id int64, title, description string, isCommon bool, modelPatterns []string) (OSDriverPack, error) {
	title = strings.TrimSpace(title)
	if len(title) > 120 {
		title = title[:120]
	}
	description = strings.TrimSpace(description)
	if len(description) > 500 {
		description = description[:500]
	}
	patterns := sanitizeModelPatterns(modelPatterns)
	var p OSDriverPack
	err := s.Pool.QueryRow(ctx, `
		UPDATE windows_os_driver_packs
		SET title = $2,
		    description = $3,
		    is_common = $4,
		    model_patterns = $5,
		    updated_at = now()
		WHERE id = $1
		RETURNING id, slug, title, description, source_kind, is_common, enabled, disabled_entries, model_patterns,
		          inf_count, file_count, size_bytes, author, created_at, updated_at`,
		id, title, description, isCommon, patterns,
	).Scan(
		&p.ID, &p.Slug, &p.Title, &p.Description, &p.SourceKind, &p.IsCommon, &p.Enabled, &p.DisabledEntries, &p.ModelPatterns,
		&p.INFCount, &p.FileCount, &p.SizeBytes, &p.Author, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return OSDriverPack{}, pgx.ErrNoRows
	}
	if err != nil {
		return OSDriverPack{}, err
	}
	if p.ModelPatterns == nil {
		p.ModelPatterns = []string{}
	}
	if p.DisabledEntries == nil {
		p.DisabledEntries = []string{}
	}
	return p, nil
}

func (s Store) UpdateOSDriverPackStats(ctx context.Context, id int64, scan agent.OSDriverPackScan) (OSDriverPack, error) {
	var p OSDriverPack
	err := s.Pool.QueryRow(ctx, `
		UPDATE windows_os_driver_packs
		SET inf_count = $2,
		    file_count = $3,
		    size_bytes = $4,
		    enabled = CASE
		        WHEN $2 = 0 THEN FALSE
		        WHEN inf_count = 0 AND $2 > 0 THEN TRUE
		        ELSE enabled
		    END,
		    updated_at = now()
		WHERE id = $1
		RETURNING id, slug, title, description, source_kind, is_common, enabled, disabled_entries, model_patterns,
		          inf_count, file_count, size_bytes, author, created_at, updated_at`,
		id, scan.INFCount, scan.FileCount, scan.SizeBytes,
	).Scan(
		&p.ID, &p.Slug, &p.Title, &p.Description, &p.SourceKind, &p.IsCommon, &p.Enabled, &p.DisabledEntries, &p.ModelPatterns,
		&p.INFCount, &p.FileCount, &p.SizeBytes, &p.Author, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return OSDriverPack{}, pgx.ErrNoRows
	}
	if err != nil {
		return OSDriverPack{}, err
	}
	if p.ModelPatterns == nil {
		p.ModelPatterns = []string{}
	}
	if p.DisabledEntries == nil {
		p.DisabledEntries = []string{}
	}
	return p, nil
}

func (s Store) SetOSDriverPackEnabled(ctx context.Context, id int64, enabled bool) (OSDriverPack, error) {
	var p OSDriverPack
	err := s.Pool.QueryRow(ctx, `
		UPDATE windows_os_driver_packs
		SET enabled = $2,
		    updated_at = now()
		WHERE id = $1
		RETURNING id, slug, title, description, source_kind, is_common, enabled, disabled_entries, model_patterns,
		          inf_count, file_count, size_bytes, author, created_at, updated_at`,
		id, enabled,
	).Scan(
		&p.ID, &p.Slug, &p.Title, &p.Description, &p.SourceKind, &p.IsCommon, &p.Enabled, &p.DisabledEntries, &p.ModelPatterns,
		&p.INFCount, &p.FileCount, &p.SizeBytes, &p.Author, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return OSDriverPack{}, pgx.ErrNoRows
	}
	if err != nil {
		return OSDriverPack{}, err
	}
	if p.ModelPatterns == nil {
		p.ModelPatterns = []string{}
	}
	if p.DisabledEntries == nil {
		p.DisabledEntries = []string{}
	}
	return p, nil
}

func (s Store) SetOSDriverPacksEnabled(ctx context.Context, ids []int64, enabled bool) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE windows_os_driver_packs
		SET enabled = $2,
		    updated_at = now()
		WHERE id = ANY($1)`, ids, enabled)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s Store) SetOSDriverPackDisabledEntries(ctx context.Context, id int64, entries []string) (OSDriverPack, error) {
	clean := sanitizeDisabledEntries(entries)
	var p OSDriverPack
	err := s.Pool.QueryRow(ctx, `
		UPDATE windows_os_driver_packs
		SET disabled_entries = $2,
		    updated_at = now()
		WHERE id = $1
		RETURNING id, slug, title, description, source_kind, is_common, enabled, disabled_entries, model_patterns,
		          inf_count, file_count, size_bytes, author, created_at, updated_at`,
		id, clean,
	).Scan(
		&p.ID, &p.Slug, &p.Title, &p.Description, &p.SourceKind, &p.IsCommon, &p.Enabled, &p.DisabledEntries, &p.ModelPatterns,
		&p.INFCount, &p.FileCount, &p.SizeBytes, &p.Author, &p.CreatedAt, &p.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		return OSDriverPack{}, pgx.ErrNoRows
	}
	if err != nil {
		return OSDriverPack{}, err
	}
	if p.ModelPatterns == nil {
		p.ModelPatterns = []string{}
	}
	if p.DisabledEntries == nil {
		p.DisabledEntries = []string{}
	}
	return p, nil
}

func (s Store) DeleteOSDriverPack(ctx context.Context, id int64) error {
	// Also remove the pack ID from any manual installation bindings so no dangling IDs remain.
	_, _ = s.Pool.Exec(ctx, `
		UPDATE windows_installation_options
		SET os_driver_pack_ids = array_remove(os_driver_pack_ids, $1)
		WHERE $1 = ANY(os_driver_pack_ids)`, id)
	tag, err := s.Pool.Exec(ctx, `DELETE FROM windows_os_driver_packs WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s Store) PruneMissingOSDriverPacks(ctx context.Context, presentSlugs []string) (int, error) {
	if len(presentSlugs) == 0 {
		tag, err := s.Pool.Exec(ctx, `DELETE FROM windows_os_driver_packs`)
		if err != nil {
			return 0, err
		}
		return int(tag.RowsAffected()), nil
	}
	tag, err := s.Pool.Exec(ctx, `DELETE FROM windows_os_driver_packs WHERE NOT (slug = ANY($1))`, presentSlugs)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s Store) KnownMachineModels(ctx context.Context) ([]KnownMachineModel, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH candidates AS (
			SELECT
				COALESCE(NULLIF(btrim(manufacturer_override), ''), btrim(manufacturer)) AS mfg,
				COALESCE(NULLIF(btrim(product_override), ''), btrim(product)) AS prod,
				last_seen
			FROM machines
			WHERE COALESCE(NULLIF(btrim(product_override), ''), btrim(product)) <> ''
			UNION ALL
			SELECT
				COALESCE(NULLIF(btrim(manufacturer_override), ''), btrim(manufacturer)) AS mfg,
				btrim(version) AS prod,
				last_seen
			FROM machines
			WHERE btrim(version) <> ''
			  AND lower(btrim(version)) <> lower(COALESCE(NULLIF(btrim(product_override), ''), btrim(product)))
		)
		SELECT mfg, prod, COUNT(*)::int AS cnt
		FROM candidates
		GROUP BY 1, 2
		ORDER BY MAX(last_seen) DESC, cnt DESC
		LIMIT 60`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KnownMachineModel
	for rows.Next() {
		var m KnownMachineModel
		if err := rows.Scan(&m.Manufacturer, &m.Product, &m.Count); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
