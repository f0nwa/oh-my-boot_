package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"omb/internal/boot"
	"omb/internal/network"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type User struct {
	ID                  int64
	Username            string
	AuthSource          string
	ExternalID          string
	DisplayName         string
	Role                string
	Enabled             bool
	Language            string
	Theme               string
	PasswordChangedAt   time.Time
	MustChangePassword  bool
	PasswordPolicyMode  string
	PasswordMaxAgeDays  int
	FSAccessMode        string
	HasFSPassword       bool
	FSPasswordChangedAt *time.Time
	TOTPEnabled         bool
	TOTPEnabledAt       *time.Time
	TOTPLastStep        int64
}
type AuditEvent struct {
	ID     int64
	At     time.Time
	Actor  string
	Action string
	Result string
	Detail string
}
type MenuVersion struct {
	ID                    int64
	At                    time.Time
	Author                string
	Title                 string
	Label                 string
	Message               string
	Script                string
	SHA256                string
	Active                bool
	NoDiagnostics         bool
	LocalTimeout          int
	NoLocalTimer          bool
	DefaultInstallationID int64
	LegacyUbuntuSourceID  int64
	Look                  string
	// Items is non-nil for structural versions, including empty menus.
	Items []MenuVersionItem
	// reservedID, when set via NextMenuVersionID, tells SaveActiveMenu to
	// insert the version under that pre-allocated identity ID.
	reservedID int64
}

// MenuVersionItem is a saved menu placement, independent of the script.
type MenuVersionItem struct {
	VersionID      int64
	Components     *InstallationComponents
	InstallationID int64
	Position       int
	Title          string
	Folder         string
}
type Store struct{ Pool *pgxpool.Pool }

var userNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,32}$`)

func (s Store) CreateInitialAdmin(ctx context.Context, username, password string) error {
	if !userNamePattern.MatchString(username) {
		return fmt.Errorf("invalid username")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(724311)"); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE auth_source='local'").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("initial admin already exists")
	}
	if _, err := tx.Exec(ctx, "INSERT INTO users (username,auth_source,password_hash,role) VALUES ($1,'local',$2,'admin')", username, hash); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s Store) Login(ctx context.Context, username, password string) (User, string, error) {
	u, err := s.VerifyLocalCredentials(ctx, username, password)
	if err != nil {
		return User{}, "", err
	}
	token, err := s.CreateLocalSession(ctx, u.ID)
	return u, token, err
}

func (s Store) Session(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, fmt.Errorf("missing session")
	}
	var u User
	var expiry time.Time
	var fsHash string
	err := s.Pool.QueryRow(ctx, `SELECT u.id,u.username,u.auth_source,coalesce(u.external_id,''),u.display_name,u.role,u.enabled,u.language,u.theme,u.password_changed_at,u.must_change_password,u.password_policy_mode,coalesce(u.password_max_age_days,0),s.expires_at,u.fs_access_mode,u.fs_password_hash,u.fs_password_changed_at,u.totp_enabled,u.totp_enabled_at,u.totp_last_step FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1`, tokenHash(token)).
		Scan(&u.ID, &u.Username, &u.AuthSource, &u.ExternalID, &u.DisplayName, &u.Role, &u.Enabled, &u.Language, &u.Theme, &u.PasswordChangedAt, &u.MustChangePassword, &u.PasswordPolicyMode, &u.PasswordMaxAgeDays, &expiry, &u.FSAccessMode, &fsHash, &u.FSPasswordChangedAt, &u.TOTPEnabled, &u.TOTPEnabledAt, &u.TOTPLastStep)
	if err != nil {
		return User{}, err
	}
	if !SessionValid(expiry, u.Enabled) {
		return User{}, fmt.Errorf("session expired or disabled")
	}
	u.HasFSPassword = fsHash != ""
	return u, nil
}

func (s Store) Logout(ctx context.Context, token string) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash=$1", tokenHash(token))
	return err
}

func (s Store) Audit(ctx context.Context, actorID int64, action, result, detail string) error {
	_, err := s.Pool.Exec(ctx, "INSERT INTO audit_events (actor_id,actor_name,action,result,detail) VALUES ($1,coalesce((SELECT username FROM users WHERE id=$1),''),$2,$3,$4)", actorID, action, result, detail)
	return err
}

func (s Store) AuditList(ctx context.Context) ([]AuditEvent, error) {
	return s.AuditSearch(ctx, "", 100)
}

func (s Store) AuditSearch(ctx context.Context, query string, limit int) ([]AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var conds []string
	var args []any
	add := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}
	for _, tok := range strings.Fields(strings.TrimSpace(query)) {
		p := add("%" + tok + "%")
		conds = append(conds, "(coalesce(u.username,NULLIF(a.actor_name,''),'system') ILIKE "+p+" OR a.action ILIKE "+p+" OR a.result ILIKE "+p+" OR a.detail ILIKE "+p+")")
	}
	q := "SELECT a.id, a.occurred_at, coalesce(u.username,NULLIF(a.actor_name,''),'system'), a.action, a.result, a.detail FROM audit_events a LEFT JOIN users u ON u.id=a.actor_id"
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY a.id DESC LIMIT " + add(limit)
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var a AuditEvent
		if err := rows.Scan(&a.ID, &a.At, &a.Actor, &a.Action, &a.Result, &a.Detail); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s Store) AuditPaged(ctx context.Context, limit int, beforeID int64) ([]AuditEvent, bool, error) {
	if limit < 1 || limit > 1000 {
		limit = 50
	}
	fetchLimit := limit + 1
	var query string
	var args []any
	if beforeID > 0 {
		query = "SELECT a.id, a.occurred_at, coalesce(u.username,NULLIF(a.actor_name,''),'system'), a.action, a.result, a.detail FROM audit_events a LEFT JOIN users u ON u.id=a.actor_id WHERE a.id < $1 ORDER BY a.id DESC LIMIT $2"
		args = []any{beforeID, fetchLimit}
	} else {
		query = "SELECT a.id, a.occurred_at, coalesce(u.username,NULLIF(a.actor_name,''),'system'), a.action, a.result, a.detail FROM audit_events a LEFT JOIN users u ON u.id=a.actor_id ORDER BY a.id DESC LIMIT $1"
		args = []any{fetchLimit}
	}
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var a AuditEvent
		if err := rows.Scan(&a.ID, &a.At, &a.Actor, &a.Action, &a.Result, &a.Detail); err != nil {
			return nil, false, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

func (s Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.Pool.Query(ctx, "SELECT id,username,auth_source,coalesce(external_id,''),display_name,role,enabled,password_changed_at,must_change_password,password_policy_mode,coalesce(password_max_age_days,0),fs_access_mode,(fs_password_hash <> ''),fs_password_changed_at,totp_enabled,totp_enabled_at,totp_last_step FROM users ORDER BY username, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.AuthSource, &u.ExternalID, &u.DisplayName, &u.Role, &u.Enabled, &u.PasswordChangedAt, &u.MustChangePassword, &u.PasswordPolicyMode, &u.PasswordMaxAgeDays, &u.FSAccessMode, &u.HasFSPassword, &u.FSPasswordChangedAt, &u.TOTPEnabled, &u.TOTPEnabledAt, &u.TOTPLastStep); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s Store) CreateUser(ctx context.Context, username, password, role string) error {
	return s.CreateUserWithPolicy(ctx, username, password, role, PasswordModePolicy, 0, false)
}

func (s Store) CreateUserWithPolicy(ctx context.Context, username, password, role, policyMode string, customDays int, mustChange bool) error {
	if !userNamePattern.MatchString(username) || !Allowed(role, "view") {
		return fmt.Errorf("invalid username or role")
	}
	if err := ValidateUserPasswordRule(policyMode, customDays); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	var maxAge any
	if policyMode == PasswordModeCustom {
		maxAge = customDays
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO users (username,password_hash,role,password_changed_at,must_change_password,password_policy_mode,password_max_age_days) VALUES ($1,$2,$3,now(),$4,$5,$6)`,
		username, hash, role, mustChange, policyMode, maxAge)
	return err
}

func (s Store) PasswordPolicy(ctx context.Context) (PasswordPolicy, error) {
	var p PasswordPolicy
	err := s.Pool.QueryRow(ctx, "SELECT max_age_days, warn_days, totp_policy FROM password_policy WHERE id=1").Scan(&p.MaxAgeDays, &p.WarnDays, &p.TOTPPolicy)
	if errors.Is(err, pgx.ErrNoRows) {
		return PasswordPolicy{MaxAgeDays: 0, WarnDays: defaultWarnDays, TOTPPolicy: TOTPPolicyOff}, nil
	}
	p.TOTPPolicy = NormalizeTOTPPolicy(p.TOTPPolicy)
	return p, err
}

func (s Store) SetPasswordPolicy(ctx context.Context, p PasswordPolicy) error {
	p.TOTPPolicy = NormalizeTOTPPolicy(p.TOTPPolicy)
	if err := ValidatePasswordPolicy(p); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO password_policy (id, max_age_days, warn_days, totp_policy, updated_at) VALUES (1, $1, $2, $3, now())
		ON CONFLICT (id) DO UPDATE SET max_age_days=$1, warn_days=$2, totp_policy=$3, updated_at=now()`, p.MaxAgeDays, p.WarnDays, p.TOTPPolicy)
	return err
}

func (s Store) SetUserPasswordPolicy(ctx context.Context, id, actorID int64, mode string, customDays int, mustChange *bool) error {
	if id <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if err := ValidateUserPasswordRule(mode, customDays); err != nil {
		return err
	}
	var authSource string
	if err := s.Pool.QueryRow(ctx, "SELECT auth_source FROM users WHERE id=$1", id).Scan(&authSource); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errUserNotFound
		}
		return err
	}
	if authSource != AuthSourceLocal {
		return errExternalUserAction
	}
	var maxAge any
	if mode == PasswordModeCustom {
		maxAge = customDays
	}
	if mustChange != nil && id != actorID {
		res, err := s.Pool.Exec(ctx, "UPDATE users SET password_policy_mode=$2, password_max_age_days=$3, must_change_password=$4 WHERE id=$1 AND auth_source='local'",
			id, mode, maxAge, *mustChange)
		if err != nil {
			return err
		}
		if res.RowsAffected() == 0 {
			return errUserNotFound
		}
		return nil
	}
	res, err := s.Pool.Exec(ctx, "UPDATE users SET password_policy_mode=$2, password_max_age_days=$3 WHERE id=$1 AND auth_source='local'",
		id, mode, maxAge)
	if err != nil {
		return err
	}
	if res.RowsAffected() == 0 {
		return errUserNotFound
	}
	return nil
}

var (
	errSelfDemote         = errors.New("cannot remove your own administrator access")
	errSelfDelete         = errors.New("cannot delete your own account")
	errProtectedAdmin     = errors.New("cannot delete built-in admin account")
	errLastAdmin          = errors.New("cannot disable the last administrator")
	errUserNotFound       = errors.New("user not found")
	errExternalUserAction = errors.New("operation is only allowed for local users")
)

func (s Store) DeleteUser(ctx context.Context, id, actorID int64) (string, error) {
	if id <= 0 {
		return "", fmt.Errorf("invalid user id")
	}
	if id == actorID {
		return "", errSelfDelete
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(724312)"); err != nil {
		return "", err
	}
	var username, authSource, role string
	var enabled bool
	if err := tx.QueryRow(ctx, "SELECT username,auth_source,role,enabled FROM users WHERE id=$1 FOR UPDATE", id).Scan(&username, &authSource, &role, &enabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errUserNotFound
		}
		return "", err
	}
	if authSource != AuthSourceLocal {
		return "", errExternalUserAction
	}
	if strings.EqualFold(strings.TrimSpace(username), "admin") {
		return "", errProtectedAdmin
	}
	if role == "admin" && enabled {
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE auth_source='local' AND role='admin' AND enabled").Scan(&count); err != nil {
			return "", err
		}
		if count <= 1 {
			return "", errLastAdmin
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM users WHERE id=$1", id); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return username, nil
}

func (s Store) ChangeUser(ctx context.Context, id, actorID int64, role string, enabled bool) error {
	if !Allowed(role, "view") {
		return fmt.Errorf("invalid role")
	}
	if id == actorID && (!enabled || role != "admin") {
		return errSelfDemote
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(724312)"); err != nil {
		return err
	}
	var authSource, oldRole string
	var oldEnabled bool
	if err := tx.QueryRow(ctx, "SELECT auth_source,role,enabled FROM users WHERE id=$1 FOR UPDATE", id).Scan(&authSource, &oldRole, &oldEnabled); err != nil {
		return err
	}
	if authSource != AuthSourceLocal {
		if role != oldRole {
			return errExternalUserAction
		}
		if _, err := tx.Exec(ctx, "UPDATE users SET enabled=$2 WHERE id=$1", id, enabled); err != nil {
			return err
		}
		if !enabled {
			if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id); err != nil {
				return err
			}
		}
		return tx.Commit(ctx)
	}
	if oldRole == "admin" && oldEnabled && (role != "admin" || !enabled) {
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE auth_source='local' AND role='admin' AND enabled").Scan(&count); err != nil {
			return err
		}
		if count <= 1 {
			return errLastAdmin
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET role=$2,enabled=$3 WHERE id=$1", id, role, enabled); err != nil {
		return err
	}
	if !enabled {
		if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id); err != nil {
			return err
		}
	}
	if role != oldRole || !enabled {
		if _, err := tx.Exec(ctx, "DELETE FROM login_2fa_challenges WHERE user_id=$1", id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM user_trusted_browsers WHERE user_id=$1", id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s Store) ResetPassword(ctx context.Context, id int64, password string) error {
	return s.ResetPasswordWithOptions(ctx, id, password, false)
}

func (s Store) ResetPasswordWithOptions(ctx context.Context, id int64, password string, mustChange bool) error {
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var authSource string
	if err := tx.QueryRow(ctx, "SELECT auth_source FROM users WHERE id=$1 FOR UPDATE", id).Scan(&authSource); err != nil {
		return err
	}
	if authSource != AuthSourceLocal {
		return errExternalUserAction
	}
	var updated int64
	if err := tx.QueryRow(ctx, "UPDATE users SET password_hash=$2, password_changed_at=now(), must_change_password=$3 WHERE id=$1 AND auth_source='local' RETURNING id", id, hash, mustChange).Scan(&updated); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM login_2fa_challenges WHERE user_id=$1", id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM user_trusted_browsers WHERE user_id=$1", id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s Store) UserID(ctx context.Context, username string) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, "SELECT id FROM users WHERE auth_source='local' AND lower(username)=lower($1)", username).Scan(&id)
	return id, err
}

func (s Store) AuditSystem(ctx context.Context, action, result, detail string) error {
	_, err := s.Pool.Exec(ctx, "INSERT INTO audit_events (actor_id,action,result,detail) VALUES (NULL,$1,$2,$3)", action, result, detail)
	return err
}

// menuVersionSelect reads metadata and placements in a single snapshot.
const menuVersionSelect = `SELECT m.id,m.created_at,coalesce(u.username,NULLIF(m.author_name,''),'system'),m.title,m.diagnostic_label,m.diagnostic_message,m.script,m.sha256,m.active,
 NOT m.diagnostics_on,m.local_timeout,NOT m.local_timer,m.look,m.default_installation_id,COALESCE(m.legacy_ubuntu_source_id,0),
 i.installation_id,i.position,i.title,i.folder,i.components FROM `

func (s Store) MenuVersions(ctx context.Context) ([]MenuVersion, error) {
	rows, err := s.Pool.Query(ctx, menuVersionSelect+`(SELECT * FROM menu_versions ORDER BY id DESC LIMIT 50) m
 LEFT JOIN users u ON u.id=m.author_id LEFT JOIN menu_version_items i ON i.version_id=m.id ORDER BY m.id DESC,i.position`)
	if err != nil {
		return nil, err
	}
	return readMenuVersions(rows)
}

func (s Store) MenuByID(ctx context.Context, id int64) (MenuVersion, error) {
	rows, err := s.Pool.Query(ctx, menuVersionSelect+`menu_versions m LEFT JOIN users u ON u.id=m.author_id
 LEFT JOIN menu_version_items i ON i.version_id=m.id WHERE m.id=$1 ORDER BY i.position`, id)
	if err != nil {
		return MenuVersion{}, err
	}
	versions, err := readMenuVersions(rows)
	if err != nil {
		return MenuVersion{}, err
	}
	if len(versions) == 0 {
		return MenuVersion{}, pgx.ErrNoRows
	}
	return versions[0], nil
}

func readMenuVersions(rows pgx.Rows) ([]MenuVersion, error) {
	defer rows.Close()
	versions := []MenuVersion{}
	for rows.Next() {
		var m MenuVersion
		var installationID *int64
		var position *int
		var title, folder *string
		var components *InstallationComponents
		if err := rows.Scan(&m.ID, &m.At, &m.Author, &m.Title, &m.Label, &m.Message, &m.Script, &m.SHA256, &m.Active,
			&m.NoDiagnostics, &m.LocalTimeout, &m.NoLocalTimer, &m.Look, &m.DefaultInstallationID, &m.LegacyUbuntuSourceID, &installationID, &position, &title, &folder, &components); err != nil {
			return nil, err
		}
		if len(versions) == 0 || versions[len(versions)-1].ID != m.ID {
			m.Items = make([]MenuVersionItem, 0)
			versions = append(versions, m)
		}
		if installationID != nil {
			last := &versions[len(versions)-1]
			last.Items = append(last.Items, MenuVersionItem{VersionID: m.ID, InstallationID: *installationID, Position: *position, Title: *title, Folder: *folder, Components: components})
		}
	}
	return versions, rows.Err()
}

// NextMenuVersionID reserves the next menu_versions.id from PostgreSQL's
// identity sequence so the active version number can be stamped into menu.ipxe
// before publishing to omb-boot.
func (s Store) NextMenuVersionID(ctx context.Context) (int64, error) {
	var id int64
	if err := s.Pool.QueryRow(ctx, `SELECT nextval(pg_get_serial_sequence('menu_versions', 'id'))`).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// SaveActiveMenu commits the new version, its settings and all placements together.
func (s Store) SaveActiveMenu(ctx context.Context, authorID int64, m MenuVersion) error {
	return s.saveActiveMenu(ctx, authorID, m, nil)
}

// SaveMenuPublication commits the active version and its replacement draft together.
func (s Store) SaveMenuPublication(ctx context.Context, authorID int64, m MenuVersion, draft MenuDraft) error {
	return s.saveActiveMenu(ctx, authorID, m, &draft)
}

type menuCommitUncertain struct{ error }

func (e *menuCommitUncertain) Unwrap() error { return e.error }

func (s Store) saveActiveMenu(ctx context.Context, authorID int64, m MenuVersion, draft *MenuDraft) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "UPDATE menu_versions SET active=FALSE WHERE active"); err != nil {
		return err
	}
	timeout := m.LocalTimeout
	if timeout <= 0 {
		timeout = defaultLocalTimeout
	}
	var versionID int64
	if m.reservedID > 0 {
		if err := tx.QueryRow(ctx, `INSERT INTO menu_versions (id,author_id,author_name,title,diagnostic_label,diagnostic_message,script,sha256,active,diagnostics_on,local_timeout,local_timer,look,default_installation_id,legacy_ubuntu_source_id)
 OVERRIDING SYSTEM VALUE VALUES ($1,NULLIF($2,0),coalesce((SELECT username FROM users WHERE id=NULLIF($2,0)),''),$3,$4,$5,$6,$7,TRUE,$8,$9,$10,$11,$12,NULLIF($13,0)) RETURNING id`, m.reservedID, authorID, m.Title, m.Label, m.Message, m.Script, m.SHA256, !m.NoDiagnostics, timeout, !m.NoLocalTimer, m.Look, m.DefaultInstallationID, m.LegacyUbuntuSourceID).Scan(&versionID); err != nil {
			return err
		}
	} else {
		if err := tx.QueryRow(ctx, `INSERT INTO menu_versions (author_id,author_name,title,diagnostic_label,diagnostic_message,script,sha256,active,diagnostics_on,local_timeout,local_timer,look,default_installation_id,legacy_ubuntu_source_id)
 VALUES (NULLIF($1,0),coalesce((SELECT username FROM users WHERE id=NULLIF($1,0)),''),$2,$3,$4,$5,$6,TRUE,$7,$8,$9,$10,$11,NULLIF($12,0)) RETURNING id`, authorID, m.Title, m.Label, m.Message, m.Script, m.SHA256, !m.NoDiagnostics, timeout, !m.NoLocalTimer, m.Look, m.DefaultInstallationID, m.LegacyUbuntuSourceID).Scan(&versionID); err != nil {
			return err
		}
	}
	for _, item := range m.Items {
		// Historical references survive entry deletion. New publications still
		// require live entries and lock them against concurrent deletion.
		var id int64
		if err := tx.QueryRow(ctx, `SELECT id FROM installations WHERE id=$1 FOR KEY SHARE`, item.InstallationID).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO menu_version_items (version_id,installation_id,position,title,folder,components) VALUES ($1,$2,$3,$4,$5,$6)`, versionID, item.InstallationID, item.Position, item.Title, item.Folder, item.Components); err != nil {
			return err
		}
	}
	if draft != nil {
		if err := saveMenuDraft(ctx, tx, *draft); err != nil {
			return err
		}
	}
	err = tx.Commit(ctx)
	if err != nil && !errors.Is(err, pgx.ErrTxCommitRollback) {
		return &menuCommitUncertain{err}
	}
	return err
}

// ClearMenuHistory removes all non-active menu versions, renumbers the active
// version (if any) to ID 1 with the supplied re-stamped script/SHA-256, and
// resets the identity sequence so the next publication continues from 2 (or 1
// when no active version exists).
func (s Store) ClearMenuHistory(ctx context.Context, restampedScript, restampedSHA256 string) (MenuVersion, int64, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return MenuVersion{}, 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `LOCK TABLE menu_versions IN EXCLUSIVE MODE`); err != nil {
		return MenuVersion{}, 0, err
	}

	var totalCount int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM menu_versions`).Scan(&totalCount); err != nil {
		return MenuVersion{}, 0, err
	}

	var (
		activeID              int64
		createdAt             time.Time
		authorID              *int64
		authorName            string
		title                 string
		diagLabel             string
		diagMessage           string
		script                string
		sha256Hex             string
		diagnosticsOn         bool
		localTimeout          int
		localTimer            bool
		look                  string
		defaultInstallationID int64
		legacyUbuntuSourceID  *int64
	)
	err = tx.QueryRow(ctx, `SELECT id, created_at, author_id, author_name, title, diagnostic_label, diagnostic_message, script, sha256, diagnostics_on, local_timeout, local_timer, look, default_installation_id, legacy_ubuntu_source_id
 FROM menu_versions WHERE active LIMIT 1`).Scan(
		&activeID, &createdAt, &authorID, &authorName, &title, &diagLabel, &diagMessage,
		&script, &sha256Hex, &diagnosticsOn, &localTimeout, &localTimer, &look,
		&defaultInstallationID, &legacyUbuntuSourceID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := tx.Exec(ctx, `DELETE FROM menu_versions`); err != nil {
			return MenuVersion{}, 0, err
		}
		if _, err := tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence('menu_versions', 'id'), 1, false)`); err != nil {
			return MenuVersion{}, 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return MenuVersion{}, 0, err
		}
		return MenuVersion{}, totalCount, nil
	}
	if err != nil {
		return MenuVersion{}, 0, err
	}

	if restampedScript != "" && restampedSHA256 != "" {
		script = restampedScript
		sha256Hex = restampedSHA256
	}

	if activeID == 1 {
		if _, err := tx.Exec(ctx, `DELETE FROM menu_versions WHERE id <> 1`); err != nil {
			return MenuVersion{}, 0, err
		}
		if _, err := tx.Exec(ctx, `UPDATE menu_versions SET script=$1, sha256=$2 WHERE id=1`, script, sha256Hex); err != nil {
			return MenuVersion{}, 0, err
		}
	} else {
		itemRows, err := tx.Query(ctx, `SELECT installation_id, position, title, folder, components FROM menu_version_items WHERE version_id=$1 ORDER BY position`, activeID)
		if err != nil {
			return MenuVersion{}, 0, err
		}
		var items []MenuVersionItem
		for itemRows.Next() {
			var it MenuVersionItem
			if err := itemRows.Scan(&it.InstallationID, &it.Position, &it.Title, &it.Folder, &it.Components); err != nil {
				itemRows.Close()
				return MenuVersion{}, 0, err
			}
			items = append(items, it)
		}
		if err := itemRows.Err(); err != nil {
			itemRows.Close()
			return MenuVersion{}, 0, err
		}
		itemRows.Close()

		if _, err := tx.Exec(ctx, `DELETE FROM menu_versions`); err != nil {
			return MenuVersion{}, 0, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO menu_versions (id, created_at, author_id, author_name, title, diagnostic_label, diagnostic_message, script, sha256, active, diagnostics_on, local_timeout, local_timer, look, default_installation_id, legacy_ubuntu_source_id)
 OVERRIDING SYSTEM VALUE VALUES (1, $1, $2, $3, $4, $5, $6, $7, $8, TRUE, $9, $10, $11, $12, $13, $14)`,
			createdAt, authorID, authorName, title, diagLabel, diagMessage, script, sha256Hex,
			diagnosticsOn, localTimeout, localTimer, look, defaultInstallationID, legacyUbuntuSourceID,
		); err != nil {
			return MenuVersion{}, 0, err
		}
		for _, it := range items {
			if _, err := tx.Exec(ctx, `INSERT INTO menu_version_items (version_id, installation_id, position, title, folder, components) VALUES (1, $1, $2, $3, $4, $5)`,
				it.InstallationID, it.Position, it.Title, it.Folder, it.Components,
			); err != nil {
				return MenuVersion{}, 0, err
			}
		}
	}

	if _, err := tx.Exec(ctx, `SELECT setval(pg_get_serial_sequence('menu_versions', 'id'), 1, true)`); err != nil {
		return MenuVersion{}, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MenuVersion{}, 0, err
	}
	deleted := max(totalCount-1, 0)
	return MenuVersion{
		ID: 1, At: createdAt, Author: authorName, Title: title, Label: diagLabel, Message: diagMessage,
		Script: script, SHA256: sha256Hex, Active: true, NoDiagnostics: !diagnosticsOn,
		LocalTimeout: localTimeout, NoLocalTimer: !localTimer, Look: look,
		DefaultInstallationID: defaultInstallationID,
	}, deleted, nil
}

// SetUserLanguage stores the interface language chosen by a user.
func (s Store) SetUserLanguage(ctx context.Context, id int64, language string) error {
	if language != langRU && language != langEN {
		return fmt.Errorf("unsupported language")
	}
	command, err := s.Pool.Exec(ctx, "UPDATE users SET language=$2 WHERE id=$1", id, language)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// SetUserTheme stores the color theme chosen by a user.
func (s Store) SetUserTheme(ctx context.Context, id int64, theme string) error {
	if !validTheme(theme) {
		return fmt.Errorf("unsupported theme")
	}
	command, err := s.Pool.Exec(ctx, "UPDATE users SET theme=$2 WHERE id=$1", id, theme)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// ChangeOwnPassword replaces a user's password after checking the current one,
// revokes all existing sessions, 2FA challenges, and trusted browsers, and
// issues a fresh rotated session token for the current session.
func (s Store) ChangeOwnPassword(ctx context.Context, id int64, sessionToken, current, next string) (string, error) {
	if utf8.RuneCountInString(next) < 12 {
		return "", errShortPassword
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var authSource string
	var hash string
	if err := tx.QueryRow(ctx, "SELECT auth_source, coalesce(password_hash,'') FROM users WHERE id=$1 AND enabled FOR UPDATE", id).Scan(&authSource, &hash); err != nil {
		return "", err
	}
	if authSource != AuthSourceLocal {
		return "", errExternalUserAction
	}
	if !VerifyPassword(hash, current) {
		return "", errWrongPassword
	}
	if VerifyPassword(hash, next) {
		return "", errSamePassword
	}
	newHash, err := HashPassword(next)
	if err != nil {
		return "", err
	}
	newToken, err := randomToken()
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "UPDATE users SET password_hash=$2, password_changed_at=now(), must_change_password=false WHERE id=$1", id, newHash); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM login_2fa_challenges WHERE user_id=$1", id); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM user_trusted_browsers WHERE user_id=$1", id); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO sessions (token_hash,user_id,auth_source,expires_at) VALUES ($1,$2,'local',$3)", tokenHash(newToken), id, time.Now().Add(sessionLifetime)); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return newToken, nil
}

// Machines returns the book of machines, most recently seen first, enriched
// with all known MACs (machine_macs) and L2 dnsmasq overrides (mac_overrides).
func (s Store) Machines(ctx context.Context) ([]MachineInfo, error) {
	rows, err := s.Pool.Query(ctx, `SELECT m.id,m.machine_key,m.mac,m.first_seen,m.last_seen,m.last_ip,m.firmware,m.manufacturer,m.product,m.version,m.bios_version,m.serial,m.uuid,m.detected_at,m.os_hostname,m.os_hostname_os,m.os_hostname_at,m.hardware_json,m.hardware_os,m.hardware_at,m.hardware_prev_json,m.hardware_prev_at,m.hardware_diff_json,m.last_report_id,m.last_report_os,m.last_report_at,m.last_report_problem_count,m.last_report_problem_preview,m.last_report_setup_err_count,m.last_report_setup_err_preview,m.last_report_software_failed_count,m.last_report_software_failed_preview,m.attention_ack_report_id,m.attention_ack_at,m.attention_ack_by,m.history_cleared_at,m.name,m.manufacturer_override,m.product_override,m.note,m.manual,COALESCE(o.network_driver,''),COALESCE(o.dhcp_ignored,false)
		FROM machines m
		LEFT JOIN mac_overrides o ON o.mac = m.mac
		ORDER BY m.last_seen DESC, m.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MachineInfo
	idxByID := map[int64]int{}
	for rows.Next() {
		var m MachineInfo
		var rawHW, rawHWPrev, rawHWDiff []byte
		if err := rows.Scan(&m.ID, &m.MachineKey, &m.MAC, &m.FirstSeen, &m.LastSeen, &m.LastIP, &m.Firmware, &m.Manufacturer, &m.Product, &m.Version, &m.BIOSVersion, &m.Serial, &m.UUID, &m.DetectedAt, &m.OSHostname, &m.OSHostnameOS, &m.OSHostnameAt, &rawHW, &m.HardwareOS, &m.HardwareAt, &rawHWPrev, &m.HardwarePrevAt, &rawHWDiff, &m.LastReportID, &m.LastReportOS, &m.LastReportAt, &m.LastReportProblemCount, &m.LastReportProblemPreview, &m.LastReportSetupErrCount, &m.LastReportSetupErrPreview, &m.LastReportSoftwareFailedCount, &m.LastReportSoftwareFailedPreview, &m.AttentionAckReportID, &m.AttentionAckAt, &m.AttentionAckBy, &m.HistoryClearedAt, &m.Name, &m.ManufacturerOverride, &m.ProductOverride, &m.Note, &m.Manual, &m.NetworkDriver, &m.DHCPIgnored); err != nil {
			return nil, err
		}
		if len(rawHW) > 0 {
			var hw boot.InstallReportHardware
			if err := json.Unmarshal(rawHW, &hw); err == nil && !hw.IsEmpty() {
				m.Hardware = &hw
			}
		}
		if len(rawHWPrev) > 0 {
			var prev boot.InstallReportHardware
			if err := json.Unmarshal(rawHWPrev, &prev); err == nil && !prev.IsEmpty() {
				m.HardwarePrev = &prev
			}
		}
		if len(rawHWDiff) > 0 {
			var diff []MachineHardwareDiffItem
			if err := json.Unmarshal(rawHWDiff, &diff); err == nil && len(diff) > 0 {
				m.HardwareDiff = diff
			}
		}
		idxByID[m.ID] = len(out)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	macRows, err := s.Pool.Query(ctx, `SELECT machine_id, mac, first_seen, last_seen FROM machine_macs ORDER BY last_seen DESC, mac ASC`)
	if err != nil {
		return nil, err
	}
	defer macRows.Close()
	for macRows.Next() {
		var mid int64
		var mm MachineMAC
		if err := macRows.Scan(&mid, &mm.MAC, &mm.FirstSeen, &mm.LastSeen); err != nil {
			return nil, err
		}
		if idx, ok := idxByID[mid]; ok {
			out[idx].MACs = append(out[idx].MACs, mm)
		}
	}
	if err := macRows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// SyncMachineReports updates per-machine latest installation report summaries
// and computes hardware diffs whenever a newer report_id arrives.
func (s Store) SyncMachineReports(ctx context.Context, summaries []boot.InstallReportMachineSummary) error {
	if len(summaries) == 0 {
		return nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, sum := range summaries {
		if sum.ReportID <= 0 || !macAddress.MatchString(sum.MAC) {
			continue
		}
		mk := sum.MachineKey
		if mk == "" {
			mk = "mac:" + sum.MAC
		}
		var (
			machineID   int64
			curReportID int64
			curHWBytes  []byte
			curHWAt     *time.Time
			found       bool
		)
		err := tx.QueryRow(ctx, `SELECT id, last_report_id, hardware_json, hardware_at FROM machines WHERE machine_key=$1 FOR UPDATE`, mk).
			Scan(&machineID, &curReportID, &curHWBytes, &curHWAt)
		if err == nil {
			found = true
		} else if err != pgx.ErrNoRows {
			return err
		}
		if !found && !boot.IsHardwareMachineKey(mk) {
			// Legacy mac: report for a machine that was already promoted to a hardware key:
			// attach only if exactly one machine owns this MAC.
			rows, qErr := tx.Query(ctx, `SELECT m.id, m.last_report_id, m.hardware_json, m.hardware_at
				FROM machines m
				JOIN machine_macs mm ON mm.machine_id = m.id
				WHERE mm.mac = $1
				FOR UPDATE OF m`, sum.MAC)
			if qErr != nil {
				return qErr
			}
			var count int
			for rows.Next() {
				count++
				if count == 1 {
					if scanErr := rows.Scan(&machineID, &curReportID, &curHWBytes, &curHWAt); scanErr != nil {
						rows.Close()
						return scanErr
					}
				}
			}
			rows.Close()
			if count == 1 {
				found = true
			}
		}
		if found && sum.ReportID <= curReportID {
			continue
		}
		probPreview := strings.Join(sum.ProblemPreview, ", ")
		var newHWJSON, prevHWJSON, diffJSON, histDiffJSON []byte
		var prevHWAt *time.Time
		var biosVer string
		if !sum.Hardware.IsEmpty() {
			if sum.Hardware.BIOS != nil {
				biosVer = strings.TrimSpace(sum.Hardware.BIOS.Version)
			}
			if b, err := json.Marshal(sum.Hardware); err == nil {
				newHWJSON = b
			}
			if found && len(curHWBytes) > 0 {
				var curHW boot.InstallReportHardware
				if err := json.Unmarshal(curHWBytes, &curHW); err == nil && !curHW.IsEmpty() {
					diff := ComputeHardwareDiff(&curHW, sum.Hardware, langRU)
					if len(diff) > 0 {
						prevHWJSON = curHWBytes
						prevHWAt = curHWAt
						if b, err := json.Marshal(diff); err == nil {
							diffJSON = b
						}
					}
					if histDiff := ComputeHardwareHistoryDiff(&curHW, sum.Hardware, langRU); len(histDiff) > 0 {
						if b, err := json.Marshal(histDiff); err == nil {
							histDiffJSON = b
						}
					}
				}
			}
		}
		swFailPreview := strings.Join(sum.SoftwareFailedNames, "; ")
		if !found {
			var newID int64
			err = tx.QueryRow(ctx,
				`INSERT INTO machines (machine_key,mac,first_seen,last_seen,bios_version,hardware_json,hardware_os,hardware_at,last_report_id,last_report_os,last_report_at,last_report_problem_count,last_report_problem_preview,last_report_setup_err_count,last_report_setup_err_preview,last_report_software_failed_count,last_report_software_failed_preview)
				 VALUES ($1,$2,$3,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
				 RETURNING id`,
				mk, sum.MAC, sum.CreatedAt, biosVer, newHWJSON, sum.OSKind, sum.CreatedAt, sum.ReportID, sum.OSKind, sum.CreatedAt, sum.ProblemCount, probPreview, sum.SetupErrCount, sum.SetupErrPreview, sum.SoftwareFailedCount, swFailPreview,
			).Scan(&newID)
			if err != nil {
				return err
			}
			if sum.MAC != "" {
				if _, err := tx.Exec(ctx,
					`INSERT INTO machine_macs (machine_id, mac, first_seen, last_seen) VALUES ($1,$2,$3,$3)
					 ON CONFLICT (machine_id, mac) DO UPDATE SET first_seen=LEAST(machine_macs.first_seen,EXCLUDED.first_seen), last_seen=GREATEST(machine_macs.last_seen,EXCLUDED.last_seen)`,
					newID, sum.MAC, sum.CreatedAt,
				); err != nil {
					return err
				}
			}
			continue
		}
		_, err = tx.Exec(ctx,
			`UPDATE machines SET
			   last_report_id=$2,
			   last_report_os=$3,
			   last_report_at=$4,
			   last_report_problem_count=$5,
			   last_report_problem_preview=$6,
			   last_report_setup_err_count=$7,
			   last_report_setup_err_preview=$8,
			   hardware_prev_json=CASE WHEN $9::jsonb IS NOT NULL THEN $10::jsonb ELSE hardware_prev_json END,
			   hardware_prev_at=CASE WHEN $9::jsonb IS NOT NULL THEN $11 ELSE hardware_prev_at END,
			   hardware_diff_json=CASE WHEN $9::jsonb IS NOT NULL THEN $12::jsonb ELSE NULL END,
			   hardware_json=CASE WHEN $9::jsonb IS NOT NULL THEN $9::jsonb ELSE hardware_json END,
			   hardware_os=CASE WHEN $9::jsonb IS NOT NULL THEN $3 ELSE hardware_os END,
			   hardware_at=CASE WHEN $9::jsonb IS NOT NULL THEN $4 ELSE hardware_at END,
			   bios_version=CASE WHEN $13 <> '' THEN $13 ELSE bios_version END,
			   last_report_software_failed_count=$14,
			   last_report_software_failed_preview=$15
			 WHERE id=$1`,
			machineID, sum.ReportID, sum.OSKind, sum.CreatedAt, sum.ProblemCount, probPreview, sum.SetupErrCount, sum.SetupErrPreview, newHWJSON, prevHWJSON, prevHWAt, diffJSON, biosVer, sum.SoftwareFailedCount, swFailPreview,
		)
		if err != nil {
			return err
		}
		if len(histDiffJSON) > 0 && len(newHWJSON) > 0 {
			if _, err := tx.Exec(ctx,
				`INSERT INTO machine_hardware_changes (machine_id, report_id, observed_at, os_kind, diff_json, prev_hardware_json, new_hardware_json)
				 VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7::jsonb)
				 ON CONFLICT DO NOTHING`,
				machineID, sum.ReportID, sum.CreatedAt, sum.OSKind, histDiffJSON, curHWBytes, newHWJSON,
			); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

func (s Store) MachineAttentionPolicy(ctx context.Context) (MachineAttentionPolicy, error) {
	p := DefaultMachineAttentionPolicy()
	err := s.Pool.QueryRow(ctx, `SELECT enabled, check_hardware, check_problems, check_setup_err, check_disk_health, check_battery, battery_wear_threshold_pct, check_secure_boot, check_software_errors FROM machine_attention_policy WHERE id=1`).
		Scan(&p.Enabled, &p.CheckHardware, &p.CheckProblems, &p.CheckSetupErr, &p.CheckDiskHealth, &p.CheckBattery, &p.BatteryWearThresholdPct, &p.CheckSecureBoot, &p.CheckSoftwareErrors)
	if err == pgx.ErrNoRows {
		return DefaultMachineAttentionPolicy(), nil
	}
	p.BatteryWearThresholdPct = p.EffectiveBatteryWearThresholdPct()
	return p, err
}

func (s Store) SaveMachineAttentionPolicy(ctx context.Context, p MachineAttentionPolicy) error {
	threshold := p.EffectiveBatteryWearThresholdPct()
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO machine_attention_policy (id, enabled, check_hardware, check_problems, check_setup_err, check_disk_health, check_battery, battery_wear_threshold_pct, check_secure_boot, check_software_errors, updated_at)
		 VALUES (1, $1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		 ON CONFLICT (id) DO UPDATE SET enabled=$1, check_hardware=$2, check_problems=$3, check_setup_err=$4, check_disk_health=$5, check_battery=$6, battery_wear_threshold_pct=$7, check_secure_boot=$8, check_software_errors=$9, updated_at=now()`,
		p.Enabled, p.CheckHardware, p.CheckProblems, p.CheckSetupErr, p.CheckDiskHealth, p.CheckBattery, threshold, p.CheckSecureBoot, p.CheckSoftwareErrors,
	)
	return err
}

func (s Store) AckMachineAttention(ctx context.Context, id int64, reportID int64, actor string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE machines SET attention_ack_report_id=GREATEST(attention_ack_report_id, $2), attention_ack_at=now(), attention_ack_by=$3 WHERE id=$1`,
		id, reportID, actor,
	)
	return err
}

func (s Store) ListMachineHardwareChanges(ctx context.Context, machineID int64, limit int) ([]MachineHardwareChange, error) {
	if machineID <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > defaultHardwareHistoryLimit {
		limit = defaultHardwareHistoryLimit
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, machine_id, report_id, observed_at, os_kind, diff_json, prev_hardware_json, new_hardware_json
		   FROM machine_hardware_changes
		  WHERE machine_id=$1
		  ORDER BY observed_at DESC, id DESC
		  LIMIT $2`,
		machineID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MachineHardwareChange
	for rows.Next() {
		var (
			ch                             MachineHardwareChange
			diffBytes, prevBytes, newBytes []byte
		)
		if err := rows.Scan(&ch.ID, &ch.MachineID, &ch.ReportID, &ch.ObservedAt, &ch.OSKind, &diffBytes, &prevBytes, &newBytes); err != nil {
			return nil, err
		}
		if len(diffBytes) > 0 {
			_ = json.Unmarshal(diffBytes, &ch.Diff)
		}
		if len(prevBytes) > 0 {
			var prevHW boot.InstallReportHardware
			if err := json.Unmarshal(prevBytes, &prevHW); err == nil && !prevHW.IsEmpty() {
				ch.PrevHardware = &prevHW
			}
		}
		if len(newBytes) > 0 {
			var newHW boot.InstallReportHardware
			if err := json.Unmarshal(newBytes, &newHW); err == nil && !newHW.IsEmpty() {
				ch.NewHardware = &newHW
			}
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

func (s Store) ClearMachineHistory(ctx context.Context, id int64, clearBoots, clearReports, clearHardware bool) (time.Time, error) {
	if !clearBoots && !clearReports && !clearHardware {
		return time.Time{}, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if clearHardware {
		if _, err := tx.Exec(ctx, `DELETE FROM machine_hardware_changes WHERE machine_id=$1`, id); err != nil {
			return time.Time{}, err
		}
	}

	var clearedAt time.Time
	switch {
	case clearBoots && clearReports:
		err = tx.QueryRow(ctx,
			`UPDATE machines
			    SET history_cleared_at=now(),
			        hardware_prev_json=NULL,
			        hardware_prev_at=NULL,
			        hardware_diff_json=NULL
			  WHERE id=$1
			  RETURNING history_cleared_at`,
			id,
		).Scan(&clearedAt)
	case clearBoots:
		err = tx.QueryRow(ctx,
			`UPDATE machines SET history_cleared_at=now() WHERE id=$1 RETURNING history_cleared_at`,
			id,
		).Scan(&clearedAt)
	case clearReports:
		_, err = tx.Exec(ctx,
			`UPDATE machines
			    SET hardware_prev_json=NULL,
			        hardware_prev_at=NULL,
			        hardware_diff_json=NULL
			  WHERE id=$1`,
			id,
		)
	}
	if err != nil {
		return time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, err
	}
	return clearedAt, nil
}

// SeeMachines adds machines to the book and moves their last-seen data on.
// Hardware keys (uuid:/serial:) automatically promote an existing provisional
// mac:<mac> entry without creating duplicates, while DHCP-only events on a
// shared MAC never overwrite another physical machine.
func (s Store) SeeMachines(ctx context.Context, seen []MachineSeen) error {
	if len(seen) == 0 {
		return nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	const updateByIDSQL = `UPDATE machines SET
		machine_key=$2,
		mac=CASE WHEN $3<>'' AND $4>=machines.last_seen THEN $3 WHEN machines.mac='' THEN $3 ELSE machines.mac END,
		manual=false,
		first_seen=LEAST(machines.first_seen,$4),
		last_seen=GREATEST(machines.last_seen,$4),
		last_ip=CASE WHEN $4>=machines.last_seen AND $5<>'' THEN $5 ELSE machines.last_ip END,
		firmware=CASE WHEN $4>=machines.last_seen AND $6<>'' THEN $6 ELSE machines.firmware END,
		manufacturer=CASE WHEN $12>COALESCE(machines.detected_at,'-infinity') THEN $7 ELSE machines.manufacturer END,
		product=CASE WHEN $12>COALESCE(machines.detected_at,'-infinity') THEN $8 ELSE machines.product END,
		version=CASE WHEN $12>COALESCE(machines.detected_at,'-infinity') THEN $9 ELSE machines.version END,
		bios_version=CASE WHEN $10<>'' AND $12>=COALESCE(machines.detected_at,'-infinity') THEN $10 ELSE machines.bios_version END,
		serial=CASE WHEN $12>COALESCE(machines.detected_at,'-infinity') AND $11<>'' THEN $11 WHEN machines.serial='' AND $11<>'' THEN $11 ELSE machines.serial END,
		uuid=CASE WHEN $12>COALESCE(machines.detected_at,'-infinity') THEN $13 ELSE machines.uuid END,
		detected_at=GREATEST(machines.detected_at,$12),
		os_hostname=CASE WHEN $14<>'' AND $16>=COALESCE(machines.os_hostname_at,'-infinity') THEN $14 ELSE machines.os_hostname END,
		os_hostname_os=CASE WHEN $14<>'' AND $16>=COALESCE(machines.os_hostname_at,'-infinity') THEN $15 ELSE machines.os_hostname_os END,
		os_hostname_at=CASE WHEN $14<>'' THEN GREATEST(machines.os_hostname_at,$16) ELSE machines.os_hostname_at END,
		hardware_json=CASE WHEN $17::jsonb IS NOT NULL AND $19>=COALESCE(machines.hardware_at,'-infinity') THEN $17::jsonb ELSE machines.hardware_json END,
		hardware_os=CASE WHEN $17::jsonb IS NOT NULL AND $19>=COALESCE(machines.hardware_at,'-infinity') THEN $18 ELSE machines.hardware_os END,
		hardware_at=CASE WHEN $17::jsonb IS NOT NULL THEN GREATEST(machines.hardware_at,$19) ELSE machines.hardware_at END
	WHERE id=$1`

	for _, m := range seen {
		mk := m.effectiveKey()
		if mk == "" {
			continue
		}
		var detected *time.Time
		if !m.DetectedAt.IsZero() {
			at := m.DetectedAt
			detected = &at
		}
		var osHostAt *time.Time
		if !m.OSHostnameAt.IsZero() {
			at := m.OSHostnameAt
			osHostAt = &at
		}
		var hwJSON []byte
		var hwAt *time.Time
		if !m.Hardware.IsEmpty() {
			if raw, err := json.Marshal(m.Hardware); err == nil {
				hwJSON = raw
				if !m.HardwareAt.IsZero() {
					at := m.HardwareAt
					hwAt = &at
				}
			}
		}

		var targetID int64
		var targetKey string
		if boot.IsHardwareMachineKey(mk) {
			err := tx.QueryRow(ctx, `SELECT id, machine_key FROM machines WHERE machine_key=$1 FOR UPDATE`, mk).Scan(&targetID, &targetKey)
			if err == pgx.ErrNoRows && m.MAC != "" {
				// Promote a provisional mac:<mac> record (from DHCP/manual/CSV) into this hardware key.
				err = tx.QueryRow(ctx, `SELECT id, machine_key FROM machines WHERE machine_key=$1 FOR UPDATE`, "mac:"+m.MAC).Scan(&targetID, &targetKey)
			}
			if err != nil && err != pgx.ErrNoRows {
				return err
			}
			targetKey = mk
		} else {
			// DHCP/TFTP-only observation (mac:<mac>):
			// if 1 machine owns this MAC, update it; if 2+ share this MAC, skip to avoid collision;
			// if 0 own it, create a provisional mac:<mac> entry.
			rows, err := tx.Query(ctx, `SELECT m.id, m.machine_key
				FROM machines m
				JOIN machine_macs mm ON mm.machine_id = m.id
				WHERE mm.mac = $1
				FOR UPDATE OF m`, m.MAC)
			if err != nil {
				return err
			}
			var matches []struct {
				id  int64
				key string
			}
			for rows.Next() {
				var id int64
				var key string
				if err := rows.Scan(&id, &key); err != nil {
					rows.Close()
					return err
				}
				matches = append(matches, struct {
					id  int64
					key string
				}{id: id, key: key})
			}
			rows.Close()
			if len(matches) > 1 {
				continue
			}
			if len(matches) == 1 {
				targetID = matches[0].id
				targetKey = matches[0].key
			} else {
				err := tx.QueryRow(ctx, `SELECT id, machine_key FROM machines WHERE machine_key=$1 FOR UPDATE`, mk).Scan(&targetID, &targetKey)
				if err != nil && err != pgx.ErrNoRows {
					return err
				}
				if targetID == 0 {
					targetKey = mk
				}
			}
		}

		if targetID > 0 {
			if _, err := tx.Exec(ctx, updateByIDSQL,
				targetID, targetKey, m.MAC, m.At, m.IP, m.Firmware, m.Manufacturer, m.Product, m.Version, m.BIOSVersion, m.Serial, detected, m.UUID, m.OSHostname, m.OSHostnameOS, osHostAt, hwJSON, m.HardwareOS, hwAt,
			); err != nil {
				return err
			}
		} else {
			if err := tx.QueryRow(ctx,
				`INSERT INTO machines (machine_key,mac,first_seen,last_seen,last_ip,firmware,manufacturer,product,version,bios_version,serial,uuid,detected_at,os_hostname,os_hostname_os,os_hostname_at,hardware_json,hardware_os,hardware_at)
				 VALUES ($1,$2,$3,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
				 RETURNING id`,
				targetKey, m.MAC, m.At, m.IP, m.Firmware, m.Manufacturer, m.Product, m.Version, m.BIOSVersion, m.Serial, m.UUID, detected, m.OSHostname, m.OSHostnameOS, osHostAt, hwJSON, m.HardwareOS, hwAt,
			).Scan(&targetID); err != nil {
				return err
			}
		}
		if m.MAC != "" {
			if _, err := tx.Exec(ctx,
				`INSERT INTO machine_macs (machine_id, mac, first_seen, last_seen) VALUES ($1,$2,$3,$3)
				 ON CONFLICT (machine_id, mac) DO UPDATE SET
				   first_seen=LEAST(machine_macs.first_seen,EXCLUDED.first_seen),
				   last_seen=GREATEST(machine_macs.last_seen,EXCLUDED.last_seen)`,
				targetID, m.MAC, m.At,
			); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// EditMachine stores a machine's name, note and maker or model override by ID.
func (s Store) EditMachine(ctx context.Context, id int64, edit MachineEdit) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE machines SET name=$2,note=$3,manufacturer_override=$4,product_override=$5,updated_at=now() WHERE id=$1`,
		id, edit.Name, edit.Note, edit.Manufacturer, edit.Product)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// AddMachine adds a machine a person typed in by MAC. It is marked manual
// until it boots; returns false when the MAC already belongs to an existing machine.
func (s Store) AddMachine(ctx context.Context, mac string, edit MachineEdit) (bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM machine_macs WHERE mac=$1) OR EXISTS(SELECT 1 FROM machines WHERE machine_key=$2)`, mac, "mac:"+mac).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO machines (machine_key,mac,first_seen,last_seen,name,note,manufacturer_override,product_override,manual,updated_at)
VALUES ($1,$2,now(),now(),$3,$4,$5,$6,true,now()) RETURNING id`,
		"mac:"+mac, mac, edit.Name, edit.Note, edit.Manufacturer, edit.Product).Scan(&id); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO machine_macs (machine_id, mac, first_seen, last_seen) VALUES ($1,$2,now(),now()) ON CONFLICT DO NOTHING`, id, mac); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// ApplyMachineImport adds and changes machines from a loaded file in one
// transaction: all of it is written, or nothing.
func (s Store) ApplyMachineImport(ctx context.Context, items []machineImportChange) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, it := range items {
		e := it.Edit
		if it.Add {
			mk := boot.ComputeMachineKey(it.UUID, "", it.MAC)
			if mk == "" {
				mk = "mac:" + it.MAC
			}
			var id int64
			err = tx.QueryRow(ctx, `INSERT INTO machines (machine_key,mac,uuid,first_seen,last_seen,name,note,manufacturer_override,product_override,manual,updated_at)
VALUES ($1,$2,$3,now(),now(),$4,$5,$6,$7,true,now()) ON CONFLICT (machine_key) DO NOTHING RETURNING id`,
				mk, it.MAC, it.UUID, e.Name, e.Note, e.Manufacturer, e.Product).Scan(&id)
			if err == pgx.ErrNoRows {
				err = nil
				continue
			}
			if err != nil {
				return err
			}
			if it.MAC != "" {
				if _, err := tx.Exec(ctx, `INSERT INTO machine_macs (machine_id, mac, first_seen, last_seen) VALUES ($1,$2,now(),now()) ON CONFLICT DO NOTHING`, id, it.MAC); err != nil {
					return err
				}
			}
		} else {
			_, err = tx.Exec(ctx, `UPDATE machines SET name=$2,note=$3,manufacturer_override=$4,product_override=$5,updated_at=now() WHERE id=$1`, it.MachineID, e.Name, e.Note, e.Manufacturer, e.Product)
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// MacRules returns the MAC prefix rules with all of their prefixes.
func (s Store) MacRules(ctx context.Context) ([]MacRule, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id,title,manufacturer,note,network_driver,shared_adapter FROM mac_prefix_rules ORDER BY title,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MacRule
	indexByID := make(map[int64]int)
	for rows.Next() {
		var r MacRule
		if err := rows.Scan(&r.ID, &r.Title, &r.Manufacturer, &r.Note, &r.NetworkDriver, &r.SharedAdapter); err != nil {
			return nil, err
		}
		indexByID[r.ID] = len(out)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	prows, err := s.Pool.Query(ctx, `SELECT rule_id,prefix FROM mac_prefix_rule_prefixes ORDER BY prefix`)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var ruleID int64
		var prefix string
		if err := prows.Scan(&ruleID, &prefix); err != nil {
			return nil, err
		}
		if idx, ok := indexByID[ruleID]; ok {
			out[idx].Prefixes = append(out[idx].Prefixes, prefix)
			if out[idx].Prefix == "" {
				out[idx].Prefix = prefix
			}
		}
	}
	return out, prows.Err()
}

func checkMacRulePrefixConflict(ctx context.Context, tx pgx.Tx, prefixes []string, excludeRuleID int64) error {
	var conflictPrefix, conflictTitle string
	err := tx.QueryRow(ctx, `SELECT p.prefix, r.title
FROM mac_prefix_rule_prefixes p
JOIN mac_prefix_rules r ON r.id = p.rule_id
WHERE p.prefix = ANY($1) AND p.rule_id <> $2
ORDER BY p.prefix
LIMIT 1`, prefixes, excludeRuleID).Scan(&conflictPrefix, &conflictTitle)
	if err == nil {
		return &errMacRulePrefixConflict{Prefix: conflictPrefix, Title: conflictTitle}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

func mapPrefixUniqueViolation(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return &errMacRulePrefixConflict{}
	}
	return err
}

// AddMacRule adds a rule with one or more prefixes; returns errMacRulePrefixConflict
// if any prefix already belongs to another rule.
func (s Store) AddMacRule(ctx context.Context, r MacRule) (int64, error) {
	prefixes := r.NormalizedPrefixes()
	if len(prefixes) == 0 {
		return 0, fmt.Errorf("mac rule has no prefixes")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := checkMacRulePrefixConflict(ctx, tx, prefixes, 0); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO mac_prefix_rules (title,manufacturer,note,network_driver,shared_adapter) VALUES ($1,$2,$3,$4,$5) RETURNING id`, r.Title, r.Manufacturer, r.Note, r.NetworkDriver, r.SharedAdapter).Scan(&id); err != nil {
		return 0, err
	}
	for _, p := range prefixes {
		if _, err := tx.Exec(ctx, `INSERT INTO mac_prefix_rule_prefixes (prefix,rule_id) VALUES ($1,$2)`, p, id); err != nil {
			return 0, mapPrefixUniqueViolation(err)
		}
		if r.SharedAdapter && len(p) == 17 {
			if err := clearMacOverrideDriverTx(ctx, tx, p); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

// EditMacRule replaces a rule's fields and prefixes atomically.
func (s Store) EditMacRule(ctx context.Context, r MacRule) error {
	prefixes := r.NormalizedPrefixes()
	if len(prefixes) == 0 {
		return fmt.Errorf("mac rule has no prefixes")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := checkMacRulePrefixConflict(ctx, tx, prefixes, r.ID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE mac_prefix_rules SET title=$2,manufacturer=$3,note=$4,network_driver=$5,shared_adapter=$6,updated_at=now() WHERE id=$1`, r.ID, r.Title, r.Manufacturer, r.Note, r.NetworkDriver, r.SharedAdapter)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errMacRuleNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM mac_prefix_rule_prefixes WHERE rule_id=$1`, r.ID); err != nil {
		return err
	}
	for _, p := range prefixes {
		if _, err := tx.Exec(ctx, `INSERT INTO mac_prefix_rule_prefixes (prefix,rule_id) VALUES ($1,$2)`, p, r.ID); err != nil {
			return mapPrefixUniqueViolation(err)
		}
		if r.SharedAdapter && len(p) == 17 {
			if err := clearMacOverrideDriverTx(ctx, tx, p); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

func clearMacOverrideDriverTx(ctx context.Context, tx pgx.Tx, mac string) error {
	if _, err := tx.Exec(ctx, `UPDATE mac_overrides SET network_driver='', updated_at=now() WHERE mac=$1 AND network_driver<>''`, mac); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM mac_overrides WHERE mac=$1 AND network_driver='' AND NOT dhcp_ignored`, mac)
	return err
}

// DeleteMacRule removes a rule and its prefixes (via ON DELETE CASCADE).
func (s Store) DeleteMacRule(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM mac_prefix_rules WHERE id=$1`, id)
	return err
}

// DeleteMachine removes a machine from the book by ID; if it boots again it
// comes back without its name.
func (s Store) DeleteMachine(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM machines WHERE id=$1`, id)
	return err
}

func (s Store) SetMachineNetworkDriver(ctx context.Context, mac, driver string) error {
	if driver == "" {
		_, err := s.Pool.Exec(ctx, `UPDATE mac_overrides SET network_driver='', updated_at=now() WHERE mac=$1`, mac)
		if err != nil {
			return err
		}
		_, _ = s.Pool.Exec(ctx, `DELETE FROM mac_overrides WHERE mac=$1 AND network_driver='' AND NOT dhcp_ignored`, mac)
		return nil
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO mac_overrides (mac, network_driver, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (mac) DO UPDATE SET network_driver=$2, updated_at=now()`, mac, driver)
	return err
}

// SetMachineDHCPIgnored records whether dnsmasq should ignore DHCP requests from mac.
func (s Store) SetMachineDHCPIgnored(ctx context.Context, mac string, ignored bool) error {
	if !ignored {
		_, err := s.Pool.Exec(ctx, `UPDATE mac_overrides SET dhcp_ignored=false, updated_at=now() WHERE mac=$1`, mac)
		if err != nil {
			return err
		}
		_, _ = s.Pool.Exec(ctx, `DELETE FROM mac_overrides WHERE mac=$1 AND network_driver='' AND NOT dhcp_ignored`, mac)
		return nil
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO mac_overrides (mac, dhcp_ignored, updated_at)
VALUES ($1, true, now())
ON CONFLICT (mac) DO UPDATE SET dhcp_ignored=true, updated_at=now()`, mac)
	return err
}

// BootDriverRules reads one consistent snapshot of all explicit selections.
func (s Store) BootDriverRules(ctx context.Context) ([]network.BootDriverRule, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT mac, CASE WHEN dhcp_ignored THEN 'ignore' ELSE network_driver END
		FROM mac_overrides
		WHERE dhcp_ignored OR (
			network_driver <> '' AND NOT EXISTS (
				SELECT 1 FROM mac_prefix_rule_prefixes p
				JOIN mac_prefix_rules r ON r.id = p.rule_id
				WHERE p.prefix = mac_overrides.mac AND r.network_driver <> ''
			)
		)
		UNION ALL
		SELECT p.prefix, r.network_driver
		FROM mac_prefix_rule_prefixes p
		JOIN mac_prefix_rules r ON r.id = p.rule_id
		WHERE r.network_driver <> ''
		  AND NOT EXISTS (
			  SELECT 1 FROM mac_overrides o
			  WHERE o.mac = p.prefix AND o.dhcp_ignored
		  )`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := []network.BootDriverRule{}
	for rows.Next() {
		var rule network.BootDriverRule
		if err := rows.Scan(&rule.Match, &rule.Driver); err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, rows.Err()
}

// MaintenanceLocks returns all active maintenance mode locks.
func (s Store) MaintenanceLocks(ctx context.Context) ([]MaintenanceLock, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id,scope,storage_id,image_path,reason,COALESCE(created_by,0),created_at FROM maintenance_locks ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MaintenanceLock
	for rows.Next() {
		var l MaintenanceLock
		if err := rows.Scan(&l.ID, &l.Scope, &l.StorageID, &l.ImagePath, &l.Reason, &l.CreatedBy, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetMaintenanceLock enables or updates maintenance mode on a storage or ISO image.
func (s Store) SetMaintenanceLock(ctx context.Context, scope string, storageID int64, imagePath, reason string, userID int64) error {
	var createdBy any
	if userID > 0 {
		createdBy = userID
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO maintenance_locks (scope,storage_id,image_path,reason,created_by)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (scope,storage_id,image_path) DO UPDATE SET reason=$4,created_by=$5,created_at=now()`,
		scope, storageID, imagePath, reason, createdBy)
	return err
}

// DeleteMaintenanceLock disables maintenance mode on a storage or ISO image.
func (s Store) DeleteMaintenanceLock(ctx context.Context, scope string, storageID int64, imagePath string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM maintenance_locks WHERE scope=$1 AND storage_id=$2 AND image_path=$3`, scope, storageID, imagePath)
	return err
}

// RecordSystemEvent appends a system incident or recovery event.
func (s Store) RecordSystemEvent(ctx context.Context, ev SystemEvent) error {
	at := ev.OccurredAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO system_events (occurred_at,severity,category,source_key,title,detail,link,resolved_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		at, ev.Severity, ev.Category, ev.SourceKey, ev.Title, ev.Detail, ev.Link, ev.ResolvedAt)
	return err
}

// SystemEventsPaged returns a page of system events newest-first using cursor pagination.
func (s Store) SystemEventsPaged(ctx context.Context, filter SystemEventFilter, limit int) ([]SystemEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var conds []string
	var args []any
	add := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}
	if filter.Severity == "active" {
		conds = append(conds, "resolved_at IS NULL AND severity = 'error'")
	} else if filter.Severity != "" && filter.Severity != "all" {
		conds = append(conds, "severity = "+add(filter.Severity))
	}
	if filter.Category != "" && filter.Category != "all" {
		conds = append(conds, "category = "+add(filter.Category))
	}
	for _, tok := range strings.Fields(strings.TrimSpace(filter.Query)) {
		p := add("%" + tok + "%")
		conds = append(conds, "(title ILIKE "+p+" OR detail ILIKE "+p+" OR source_key ILIKE "+p+")")
	}
	if filter.BeforeTime != nil {
		pTime := add(*filter.BeforeTime)
		if filter.BeforeID > 0 {
			pID := add(filter.BeforeID)
			conds = append(conds, "(occurred_at, id) < ("+pTime+", "+pID+")")
		} else {
			conds = append(conds, "occurred_at < "+pTime)
		}
	}
	query := `SELECT id,occurred_at,severity,category,source_key,title,detail,link,resolved_at FROM system_events`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY occurred_at DESC, id DESC LIMIT " + add(limit)
	rows, err := s.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SystemEvent
	for rows.Next() {
		var ev SystemEvent
		if err := rows.Scan(&ev.ID, &ev.OccurredAt, &ev.Severity, &ev.Category, &ev.SourceKey, &ev.Title, &ev.Detail, &ev.Link, &ev.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// CountRecentSystemErrors returns how many error-level system events occurred since the given time.
func (s Store) CountRecentSystemErrors(ctx context.Context, since time.Time) (int, error) {
	var count int
	err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM system_events WHERE severity='error' AND occurred_at >= $1`, since).Scan(&count)
	return count, err
}

// CountActiveSystemErrors returns how many unresolved error-level system events exist.
func (s Store) CountActiveSystemErrors(ctx context.Context) (int, error) {
	var count int
	err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM system_events WHERE severity='error' AND resolved_at IS NULL`).Scan(&count)
	return count, err
}

// CountResolvableSystemEvents returns how many unresolved error or warning system events exist.
func (s Store) CountResolvableSystemEvents(ctx context.Context) (int, error) {
	var count int
	err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM system_events WHERE resolved_at IS NULL AND severity IN ('error', 'warning')`).Scan(&count)
	return count, err
}

// ResolveSystemEvents marks active error and warning events matching the source key as resolved.
func (s Store) ResolveSystemEvents(ctx context.Context, sourceKey string, resolvedAt time.Time) error {
	if strings.TrimSpace(sourceKey) == "" {
		return nil
	}
	if resolvedAt.IsZero() {
		resolvedAt = time.Now().UTC()
	}
	_, err := s.Pool.Exec(ctx, `UPDATE system_events SET resolved_at = $1 WHERE source_key = $2 AND resolved_at IS NULL AND severity IN ('error', 'warning')`, resolvedAt, sourceKey)
	return err
}

// ResolveSystemEventByID marks a single unresolved error or warning event as resolved.
func (s Store) ResolveSystemEventByID(ctx context.Context, id int64, resolvedAt time.Time) (int64, error) {
	if id <= 0 {
		return 0, nil
	}
	if resolvedAt.IsZero() {
		resolvedAt = time.Now().UTC()
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE system_events SET resolved_at = $1 WHERE id = $2 AND resolved_at IS NULL AND severity IN ('error', 'warning')`, resolvedAt, id)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ResolveAllActiveSystemEvents marks all unresolved error and warning events as resolved.
func (s Store) ResolveAllActiveSystemEvents(ctx context.Context, resolvedAt time.Time) (int64, error) {
	if resolvedAt.IsZero() {
		resolvedAt = time.Now().UTC()
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE system_events SET resolved_at = $1 WHERE resolved_at IS NULL AND severity IN ('error', 'warning')`, resolvedAt)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ResolveOrphanStorageEvents marks active error and warning events for deleted
// storages (source_key like 'storage:%' not present in activeSourceKeys) as resolved.
func (s Store) ResolveOrphanStorageEvents(ctx context.Context, activeSourceKeys []string, resolvedAt time.Time) error {
	if resolvedAt.IsZero() {
		resolvedAt = time.Now().UTC()
	}
	if activeSourceKeys == nil {
		activeSourceKeys = []string{}
	}
	_, err := s.Pool.Exec(ctx, `UPDATE system_events SET resolved_at = $1 WHERE category = 'storage' AND source_key LIKE 'storage:%' AND resolved_at IS NULL AND severity IN ('error', 'warning') AND NOT (source_key = ANY($2::text[]))`, resolvedAt, activeSourceKeys)
	return err
}

// PruneSystemEvents removes system events older than the given cutoff.
func (s Store) PruneSystemEvents(ctx context.Context, olderThan time.Time) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM system_events WHERE occurred_at < $1`, olderThan)
	return err
}

// PruneResolvedSystemEvents deletes all events that have been marked resolved.
func (s Store) PruneResolvedSystemEvents(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM system_events WHERE resolved_at IS NOT NULL`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ClearAllSystemEvents deletes all system events.
func (s Store) ClearAllSystemEvents(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM system_events`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
