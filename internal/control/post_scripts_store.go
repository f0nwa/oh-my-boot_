package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const (
	maxWindowsPostScriptBytes = 256 * 1024
	maxUbuntuPostScriptBytes  = 16 * 1024
)

// PostScript is a reusable Windows or Ubuntu script stored in Library -> Post-scripts.
type PostScript struct {
	ID          int64
	OSKind      string // "windows" | "ubuntu"
	Name        string
	Description string
	ScriptType  string // "Ps1" | "Cmd" | "Reg" | "Vbs" | "Sh"
	Phase       string // Windows: "System" | "FirstLogon" | "UserOnce" | "DefaultUser"; Ubuntu: "PostInstall"
	Content     string
	SHA256      string
	CreatedBy   int64
	UpdatedBy   int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// PostScriptLink indexes a snapshot of a PostScript embedded into an answer file.
type PostScriptLink struct {
	PostScriptID  int64
	AnswerKind    string // "windows" | "ubuntu"
	AnswerID      int64
	SlotIndex     int
	SyncedSHA256  string
	ContentSHA256 string
	UpdatedAt     time.Time
}

// PostScriptStore is an optional interface implemented by Store for /scripts.
type PostScriptStore interface {
	ListPostScripts(ctx context.Context, osKind string) ([]PostScript, error)
	PostScript(ctx context.Context, id int64) (PostScript, error)
	CreatePostScript(ctx context.Context, s PostScript) (PostScript, error)
	UpdatePostScript(ctx context.Context, s PostScript) (PostScript, error)
	DeletePostScript(ctx context.Context, id int64) error
	ListPostScriptLinks(ctx context.Context, scriptID int64) ([]PostScriptLink, error)
	ListAnswerPostScriptLinks(ctx context.Context, answerKind string, answerID int64) ([]PostScriptLink, error)
	ReplaceAnswerPostScriptLinks(ctx context.Context, answerKind string, answerID int64, links []PostScriptLink) error
	DeleteAnswerPostScriptLinks(ctx context.Context, answerKind string, answerID int64) error
}

func (s *Server) postScriptStore() (PostScriptStore, bool) {
	if s == nil || s.Store == nil {
		return nil, false
	}
	ps, ok := s.Store.(PostScriptStore)
	return ps, ok
}

func normalizePostScriptContent(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	return content
}

func postScriptContentSHA(content string) string {
	norm := normalizePostScriptContent(content)
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

func normalizePostScript(in PostScript) (PostScript, string) {
	out := in
	out.OSKind = strings.ToLower(strings.TrimSpace(out.OSKind))
	if out.OSKind != "windows" && out.OSKind != "ubuntu" {
		return out, "Выберите ОС скрипта (Windows или Ubuntu)"
	}
	out.Name = strings.TrimSpace(out.Name)
	if out.Name == "" || len([]rune(out.Name)) > 120 {
		return out, "Укажите название пост-скрипта (до 120 символов)"
	}
	desc, ok := normalizeAnswerDescription(out.Description)
	if !ok {
		return out, "Описание скрипта: до 400 символов без управляющих знаков"
	}
	out.Description = desc
	out.Content = normalizePostScriptContent(out.Content)
	if strings.TrimSpace(out.Content) == "" {
		return out, "Текст пост-скрипта не может быть пустым"
	}
	if out.OSKind == "ubuntu" {
		if len(out.Content) > maxUbuntuPostScriptBytes {
			return out, "Скрипт Ubuntu превышает лимит 16 КиБ"
		}
		out.ScriptType = "Sh"
		out.Phase = "PostInstall"
	} else {
		if len(out.Content) > maxWindowsPostScriptBytes {
			return out, "Скрипт Windows превышает лимит 256 КиБ"
		}
		switch out.ScriptType {
		case "Ps1", "Cmd", "Reg", "Vbs":
		default:
			return out, "Неизвестный тип скрипта Windows"
		}
		switch out.Phase {
		case "System", "FirstLogon", "UserOnce", "DefaultUser":
		default:
			out.Phase = "System"
		}
	}
	out.SHA256 = postScriptContentSHA(out.Content)
	return out, ""
}

func (s Store) ListPostScripts(ctx context.Context, osKind string) ([]PostScript, error) {
	var (
		q    string
		args []any
	)
	if osKind == "windows" || osKind == "ubuntu" {
		q = `SELECT id, os_kind, name, description, script_type, phase, content, sha256,
		            COALESCE(created_by, 0), COALESCE(updated_by, 0), created_at, updated_at
		       FROM post_scripts
		      WHERE os_kind = $1
		      ORDER BY updated_at DESC, id DESC`
		args = []any{osKind}
	} else {
		q = `SELECT id, os_kind, name, description, script_type, phase, content, sha256,
		            COALESCE(created_by, 0), COALESCE(updated_by, 0), created_at, updated_at
		       FROM post_scripts
		      ORDER BY updated_at DESC, id DESC`
	}
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PostScript
	for rows.Next() {
		var p PostScript
		if err := rows.Scan(&p.ID, &p.OSKind, &p.Name, &p.Description, &p.ScriptType, &p.Phase,
			&p.Content, &p.SHA256, &p.CreatedBy, &p.UpdatedBy, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s Store) PostScript(ctx context.Context, id int64) (PostScript, error) {
	var p PostScript
	err := s.Pool.QueryRow(ctx, `
		SELECT id, os_kind, name, description, script_type, phase, content, sha256,
		       COALESCE(created_by, 0), COALESCE(updated_by, 0), created_at, updated_at
		  FROM post_scripts WHERE id = $1`, id).
		Scan(&p.ID, &p.OSKind, &p.Name, &p.Description, &p.ScriptType, &p.Phase,
			&p.Content, &p.SHA256, &p.CreatedBy, &p.UpdatedBy, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func (s Store) CreatePostScript(ctx context.Context, in PostScript) (PostScript, error) {
	var createdBy, updatedBy any
	if in.CreatedBy > 0 {
		createdBy = in.CreatedBy
	}
	if in.UpdatedBy > 0 {
		updatedBy = in.UpdatedBy
	} else if in.CreatedBy > 0 {
		updatedBy = in.CreatedBy
	}
	var out PostScript
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO post_scripts (os_kind, name, description, script_type, phase, content, sha256, created_by, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, os_kind, name, description, script_type, phase, content, sha256,
		          COALESCE(created_by, 0), COALESCE(updated_by, 0), created_at, updated_at`,
		in.OSKind, in.Name, in.Description, in.ScriptType, in.Phase, in.Content, in.SHA256, createdBy, updatedBy).
		Scan(&out.ID, &out.OSKind, &out.Name, &out.Description, &out.ScriptType, &out.Phase,
			&out.Content, &out.SHA256, &out.CreatedBy, &out.UpdatedBy, &out.CreatedAt, &out.UpdatedAt)
	return out, err
}

func (s Store) UpdatePostScript(ctx context.Context, in PostScript) (PostScript, error) {
	var updatedBy any
	if in.UpdatedBy > 0 {
		updatedBy = in.UpdatedBy
	}
	var out PostScript
	err := s.Pool.QueryRow(ctx, `
		UPDATE post_scripts
		   SET os_kind = $2, name = $3, description = $4, script_type = $5,
		       phase = $6, content = $7, sha256 = $8, updated_by = $9, updated_at = now()
		 WHERE id = $1
		RETURNING id, os_kind, name, description, script_type, phase, content, sha256,
		          COALESCE(created_by, 0), COALESCE(updated_by, 0), created_at, updated_at`,
		in.ID, in.OSKind, in.Name, in.Description, in.ScriptType, in.Phase, in.Content, in.SHA256, updatedBy).
		Scan(&out.ID, &out.OSKind, &out.Name, &out.Description, &out.ScriptType, &out.Phase,
			&out.Content, &out.SHA256, &out.CreatedBy, &out.UpdatedBy, &out.CreatedAt, &out.UpdatedAt)
	return out, err
}

func (s Store) DeletePostScript(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM post_scripts WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("post script not found")
	}
	_, _ = s.Pool.Exec(ctx, `DELETE FROM script_revisions WHERE entity_kind='post_script' AND entity_id=$1`, id)
	return nil
}

func (s Store) ListPostScriptLinks(ctx context.Context, scriptID int64) ([]PostScriptLink, error) {
	var (
		q    string
		args []any
	)
	if scriptID > 0 {
		q = `SELECT post_script_id, answer_kind, answer_id, slot_index, synced_sha256, content_sha256, updated_at
		       FROM post_script_links WHERE post_script_id = $1
		      ORDER BY answer_kind, answer_id, slot_index`
		args = []any{scriptID}
	} else {
		q = `SELECT post_script_id, answer_kind, answer_id, slot_index, synced_sha256, content_sha256, updated_at
		       FROM post_script_links
		      ORDER BY post_script_id, answer_kind, answer_id, slot_index`
	}
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PostScriptLink
	for rows.Next() {
		var l PostScriptLink
		if err := rows.Scan(&l.PostScriptID, &l.AnswerKind, &l.AnswerID, &l.SlotIndex,
			&l.SyncedSHA256, &l.ContentSHA256, &l.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s Store) ListAnswerPostScriptLinks(ctx context.Context, answerKind string, answerID int64) ([]PostScriptLink, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT post_script_id, answer_kind, answer_id, slot_index, synced_sha256, content_sha256, updated_at
		  FROM post_script_links
		 WHERE answer_kind = $1 AND answer_id = $2
		 ORDER BY slot_index`, answerKind, answerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PostScriptLink
	for rows.Next() {
		var l PostScriptLink
		if err := rows.Scan(&l.PostScriptID, &l.AnswerKind, &l.AnswerID, &l.SlotIndex,
			&l.SyncedSHA256, &l.ContentSHA256, &l.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s Store) ReplaceAnswerPostScriptLinks(ctx context.Context, answerKind string, answerID int64, links []PostScriptLink) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM post_script_links WHERE answer_kind = $1 AND answer_id = $2`, answerKind, answerID); err != nil {
		return err
	}
	for _, l := range links {
		if l.PostScriptID <= 0 {
			continue
		}
		// Only link if post_script still exists (deleted scripts must not block answer saves).
		if _, err := tx.Exec(ctx, `
			INSERT INTO post_script_links (post_script_id, answer_kind, answer_id, slot_index, synced_sha256, content_sha256)
			SELECT id, $2, $3, $4, $5, $6 FROM post_scripts WHERE id = $1
			ON CONFLICT (answer_kind, answer_id, slot_index) DO UPDATE
			   SET post_script_id = EXCLUDED.post_script_id,
			       synced_sha256  = EXCLUDED.synced_sha256,
			       content_sha256 = EXCLUDED.content_sha256,
			       updated_at     = now()`,
			l.PostScriptID, answerKind, answerID, l.SlotIndex, l.SyncedSHA256, l.ContentSHA256); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s Store) DeleteAnswerPostScriptLinks(ctx context.Context, answerKind string, answerID int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM post_script_links WHERE answer_kind = $1 AND answer_id = $2`, answerKind, answerID)
	return err
}
