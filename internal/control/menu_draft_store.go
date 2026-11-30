package control

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// MenuDraft returns the stored draft; ok is false when none was saved yet.
func (s Store) MenuDraft(ctx context.Context) (MenuDraft, bool, error) {
	var d MenuDraft
	err := s.Pool.QueryRow(ctx, `SELECT title,label,message,local_timeout,NOT local_timer,NOT diagnostics_on,default_installation_id FROM menu_draft WHERE id=1`).Scan(&d.Title, &d.Label, &d.Message, &d.LocalTimeout, &d.NoLocalTimer, &d.NoDiagnostics, &d.DefaultInstallationID)
	if err == pgx.ErrNoRows {
		return MenuDraft{}, false, nil
	}
	if err != nil {
		return MenuDraft{}, false, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT d.installation_id,d.folder,COALESCE(d.title_override,i.title),d.components,d.title_override IS NULL FROM menu_draft_items d JOIN installations i ON i.id=d.installation_id ORDER BY d.position`)
	if err != nil {
		return MenuDraft{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var item MenuDraftItem
		if err := rows.Scan(&item.InstallationID, &item.Folder, &item.Title, &item.Components, &item.InheritsTitle); err != nil {
			return MenuDraft{}, false, err
		}
		d.Items = append(d.Items, item)
	}
	return d, true, rows.Err()
}

// SaveMenuDraft replaces the stored draft in one transaction.
func (s Store) SaveMenuDraft(ctx context.Context, d MenuDraft) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := saveMenuDraft(ctx, tx, d); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func saveMenuDraft(ctx context.Context, tx pgx.Tx, d MenuDraft) error {
	if _, err := tx.Exec(ctx, `INSERT INTO menu_draft (id,title,label,message,local_timeout,local_timer,diagnostics_on,default_installation_id,updated_at) VALUES (1,$1,$2,$3,$4,$5,$6,$7,now())
		ON CONFLICT (id) DO UPDATE SET title=EXCLUDED.title,label=EXCLUDED.label,message=EXCLUDED.message,local_timeout=EXCLUDED.local_timeout,local_timer=EXCLUDED.local_timer,diagnostics_on=EXCLUDED.diagnostics_on,default_installation_id=EXCLUDED.default_installation_id,updated_at=now()`,
		d.Title, d.Label, d.Message, d.LocalTimeoutSeconds(), d.LocalTimerOn(), d.DiagnosticsOn(), d.DefaultInstallationID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM menu_draft_items`); err != nil {
		return err
	}
	for i, item := range d.Items {
		var override *string
		if !item.InheritsTitle && item.Title != "" {
			override = &item.Title
		}
		if _, err := tx.Exec(ctx, `INSERT INTO menu_draft_items (position,installation_id,folder,title,components,title_override) VALUES ($1,$2,$3,$4,$5,$6)`, i, item.InstallationID, item.Folder, item.Title, item.Components, override); err != nil {
			return err
		}
	}
	return nil
}
