package control

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"omb/internal/mailclient"
)

const (
	MailKindTest         = "test"
	MailKindReport       = "report"
	MailKindIncident     = "incident"
	MailKindDigest       = "digest"
	MailKindManualReport = "manual_report"
)

// MailConfig stores non-secret mail connector settings in config_json.
type MailConfig struct {
	EWSURL      string `json:"ews_url,omitempty"`
	EWSAuth     string `json:"ews_auth,omitempty"` // "ntlm" | "basic"
	EWSUsername string `json:"ews_username,omitempty"`
	EWSFrom     string `json:"ews_from,omitempty"`
	EWSSaveCopy bool   `json:"ews_save_copy,omitempty"`

	SMTPHost     string `json:"smtp_host,omitempty"`
	SMTPPort     int    `json:"smtp_port,omitempty"`
	SMTPTLS      string `json:"smtp_tls,omitempty"` // "starttls" | "tls" | "plain"
	SMTPFrom     string `json:"smtp_from,omitempty"`
	SMTPUsername string `json:"smtp_username,omitempty"`

	CAPEM         string `json:"ca_pem,omitempty"`
	PublicBaseURL string `json:"public_base_url,omitempty"`

	DefaultRecipients string `json:"default_recipients,omitempty"`

	NotifyReports        bool   `json:"notify_reports,omitempty"`
	ReportsAttentionOnly bool   `json:"reports_attention_only,omitempty"`
	ReportsRecipients    string `json:"reports_recipients,omitempty"`

	NotifyIncidents      bool   `json:"notify_incidents,omitempty"`
	IncidentsMinSeverity string `json:"incidents_min_severity,omitempty"` // "error" | "warning"
	IncidentsRecipients  string `json:"incidents_recipients,omitempty"`

	NotifyDigest     bool   `json:"notify_digest,omitempty"`
	DigestSchedule   string `json:"digest_schedule,omitempty"` // "daily" | "weekly"
	DigestHour       int    `json:"digest_hour,omitempty"`     // 0..23
	DigestWeekday    int    `json:"digest_weekday,omitempty"`  // 1=Mon..7=Sun
	DigestRecipients string `json:"digest_recipients,omitempty"`
}

// MailSecrets holds encrypted credentials for EWS and SMTP.
type MailSecrets struct {
	EWSPassword  string `json:"ews_password,omitempty"`
	SMTPPassword string `json:"smtp_password,omitempty"`
}

// MailConnectorRecord represents the singleton row in mail_connector_config.
type MailConnectorRecord struct {
	Enabled              bool
	Mode                 string
	ConfigJSON           []byte
	SecretsEnc           []byte
	LastNotifiedReportID int64
	LastNotifiedEventID  int64
	LastDigestSentAt     *time.Time
	LastTestAt           *time.Time
	LastTestOK           *bool
	LastTestDetail       string
	UpdatedAt            time.Time
}

// MailDelivery describes one recorded email delivery attempt.
type MailDelivery struct {
	ID           int64     `json:"id"`
	SentAt       time.Time `json:"sent_at"`
	Kind         string    `json:"kind"`
	Transport    string    `json:"transport"`
	FallbackUsed bool      `json:"fallback_used"`
	Recipients   string    `json:"recipients"`
	Subject      string    `json:"subject"`
	Status       string    `json:"status"` // "ok" | "error"
	ErrorDetail  string    `json:"error_detail,omitempty"`
	MachineID    int64     `json:"machine_id,omitempty"`
	ReportID     int64     `json:"report_id,omitempty"`
	TriggeredBy  string    `json:"triggered_by,omitempty"`
}

// MailDeliveryStats summarizes recent 24h mail delivery counts.
type MailDeliveryStats struct {
	Sent24h   int
	Errors24h int
}

// MailConnectorStore persists mail connector configuration, cursors, and delivery log.
type MailConnectorStore interface {
	GetMailConnector(ctx context.Context) (MailConnectorRecord, error)
	SaveMailConnector(ctx context.Context, mode string, configJSON, secretsEnc []byte) error
	SetMailConnectorEnabled(ctx context.Context, enabled bool) error
	UpdateMailConnectorTest(ctx context.Context, ok bool, detail string) error
	UpdateMailCursors(ctx context.Context, reportID, eventID int64, digestAt *time.Time) error
	RecordMailDelivery(ctx context.Context, d MailDelivery) error
	ListMailDeliveries(ctx context.Context, limit int) ([]MailDelivery, error)
	CountRecentMailDeliveries(ctx context.Context, since time.Time) (MailDeliveryStats, error)
	PruneMailDeliveries(ctx context.Context, olderThan time.Time) error
	MaxMachineReportID(ctx context.Context) (int64, error)
	MaxSystemEventID(ctx context.Context) (int64, error)
	ListActiveSystemEventsAfter(ctx context.Context, afterID int64, limit int) ([]SystemEvent, error)
}

func defaultMailConfig() MailConfig {
	return MailConfig{
		EWSAuth:              mailclient.EWSAuthNTLM,
		SMTPPort:             587,
		SMTPTLS:              mailclient.SMTPTLSStartTLS,
		ReportsAttentionOnly: true,
		IncidentsMinSeverity: "warning",
		DigestSchedule:       "daily",
		DigestHour:           9,
		DigestWeekday:        1,
	}
}

func normalizeMailConfig(cfg MailConfig) MailConfig {
	if cfg.EWSAuth == "" {
		cfg.EWSAuth = mailclient.EWSAuthNTLM
	}
	if cfg.SMTPPort <= 0 {
		switch cfg.SMTPTLS {
		case mailclient.SMTPTLSImplicit:
			cfg.SMTPPort = 465
		case mailclient.SMTPTLSPlain:
			cfg.SMTPPort = 25
		default:
			cfg.SMTPPort = 587
		}
	}
	if cfg.SMTPTLS == "" {
		cfg.SMTPTLS = mailclient.SMTPTLSStartTLS
	}
	if cfg.IncidentsMinSeverity != "error" && cfg.IncidentsMinSeverity != "warning" {
		cfg.IncidentsMinSeverity = "warning"
	}
	if cfg.DigestSchedule != "daily" && cfg.DigestSchedule != "weekly" {
		cfg.DigestSchedule = "daily"
	}
	if cfg.DigestHour < 0 || cfg.DigestHour > 23 {
		cfg.DigestHour = 9
	}
	if cfg.DigestWeekday < 1 || cfg.DigestWeekday > 7 {
		cfg.DigestWeekday = 1
	}
	return cfg
}

// EffectiveRecipients returns the trigger-specific recipients if set,
// otherwise falling back to DefaultRecipients.
func (c MailConfig) EffectiveRecipients(override string) ([]string, error) {
	raw := strings.TrimSpace(override)
	if raw == "" {
		raw = strings.TrimSpace(c.DefaultRecipients)
	}
	if raw == "" {
		return nil, nil
	}
	return mailclient.ParseRecipients(raw)
}

// ToClientConfig builds a transport mailclient.Config from MailConfig + MailSecrets.
func (c MailConfig) ToClientConfig(mode string, sec MailSecrets) mailclient.Config {
	if mode == "" {
		mode = mailclient.ModeEWS
	}
	return mailclient.Config{
		Mode:         mode,
		EWSURL:       strings.TrimSpace(c.EWSURL),
		EWSAuth:      c.EWSAuth,
		EWSUsername:  strings.TrimSpace(c.EWSUsername),
		EWSPassword:  sec.EWSPassword,
		EWSFrom:      strings.TrimSpace(c.EWSFrom),
		EWSSaveCopy:  c.EWSSaveCopy,
		SMTPHost:     strings.TrimSpace(c.SMTPHost),
		SMTPPort:     c.SMTPPort,
		SMTPTLS:      c.SMTPTLS,
		SMTPFrom:     strings.TrimSpace(c.SMTPFrom),
		SMTPUsername: strings.TrimSpace(c.SMTPUsername),
		SMTPPassword: sec.SMTPPassword,
		CAPEM:        strings.TrimSpace(c.CAPEM),
	}
}

func (s *Server) mailConnectorStore() MailConnectorStore {
	ms, _ := s.Store.(MailConnectorStore)
	return ms
}

const mailSecretsAAD = "mail-connector"

func (s *Server) loadMailConfigAndSecrets(ctx context.Context) (MailConnectorRecord, MailConfig, MailSecrets, error) {
	cfg := defaultMailConfig()
	var sec MailSecrets
	ms := s.mailConnectorStore()
	if ms == nil {
		return MailConnectorRecord{Mode: mailclient.ModeEWS}, cfg, sec, nil
	}
	rec, err := ms.GetMailConnector(ctx)
	if err != nil {
		return MailConnectorRecord{Mode: mailclient.ModeEWS}, cfg, sec, err
	}
	if rec.Mode == "" {
		rec.Mode = mailclient.ModeEWS
	}
	if len(rec.ConfigJSON) > 0 {
		_ = json.Unmarshal(rec.ConfigJSON, &cfg)
	}
	cfg = normalizeMailConfig(cfg)
	if len(rec.SecretsEnc) > 0 {
		if box, berr := s.ensureSecretBox(); berr == nil && box != nil {
			plain, derr := box.Decrypt(mailSecretsAAD, rec.SecretsEnc)
			if derr == nil && len(plain) > 0 {
				_ = json.Unmarshal(plain, &sec)
			}
		}
	}
	return rec, cfg, sec, nil
}

// --- PostgreSQL Store implementation ---

func (s Store) GetMailConnector(ctx context.Context) (MailConnectorRecord, error) {
	var rec MailConnectorRecord
	err := s.Pool.QueryRow(ctx,
		`SELECT enabled, mode, config_json, secrets_enc, last_notified_report_id, last_notified_event_id,
		        last_digest_sent_at, last_test_at, last_test_ok, last_test_detail, updated_at
		 FROM mail_connector_config WHERE id = 1`,
	).Scan(
		&rec.Enabled, &rec.Mode, &rec.ConfigJSON, &rec.SecretsEnc,
		&rec.LastNotifiedReportID, &rec.LastNotifiedEventID, &rec.LastDigestSentAt,
		&rec.LastTestAt, &rec.LastTestOK, &rec.LastTestDetail, &rec.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return MailConnectorRecord{Mode: mailclient.ModeEWS}, nil
	}
	return rec, err
}

func (s Store) SaveMailConnector(ctx context.Context, mode string, configJSON, secretsEnc []byte) error {
	if mode == "" {
		mode = mailclient.ModeEWS
	}
	if len(configJSON) == 0 {
		configJSON = []byte("{}")
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO mail_connector_config (id, mode, config_json, secrets_enc, updated_at)
		 VALUES (1, $1, $2, $3, now())
		 ON CONFLICT (id) DO UPDATE SET
		   mode = EXCLUDED.mode,
		   config_json = EXCLUDED.config_json,
		   secrets_enc = EXCLUDED.secrets_enc,
		   updated_at = now()`,
		mode, configJSON, secretsEnc,
	)
	return err
}

func (s Store) SetMailConnectorEnabled(ctx context.Context, enabled bool) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO mail_connector_config (id, enabled, updated_at)
		 VALUES (1, $1, now())
		 ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`,
		enabled,
	)
	return err
}

func (s Store) UpdateMailConnectorTest(ctx context.Context, ok bool, detail string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO mail_connector_config (id, last_test_at, last_test_ok, last_test_detail, updated_at)
		 VALUES (1, now(), $1, $2, now())
		 ON CONFLICT (id) DO UPDATE SET
		   last_test_at = now(),
		   last_test_ok = EXCLUDED.last_test_ok,
		   last_test_detail = EXCLUDED.last_test_detail,
		   updated_at = now()`,
		ok, detail,
	)
	return err
}

func (s Store) UpdateMailCursors(ctx context.Context, reportID, eventID int64, digestAt *time.Time) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE mail_connector_config
		 SET last_notified_report_id = GREATEST(last_notified_report_id, $1),
		     last_notified_event_id = GREATEST(last_notified_event_id, $2),
		     last_digest_sent_at = COALESCE($3, last_digest_sent_at),
		     updated_at = now()
		 WHERE id = 1`,
		reportID, eventID, digestAt,
	)
	return err
}

func (s Store) RecordMailDelivery(ctx context.Context, d MailDelivery) error {
	if d.SentAt.IsZero() {
		d.SentAt = time.Now().UTC()
	}
	var mID, rID any
	if d.MachineID > 0 {
		mID = d.MachineID
	}
	if d.ReportID > 0 {
		rID = d.ReportID
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO mail_deliveries (sent_at, kind, transport, fallback_used, recipients, subject, status, error_detail, machine_id, report_id, triggered_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		d.SentAt, d.Kind, d.Transport, d.FallbackUsed, d.Recipients, d.Subject, d.Status, d.ErrorDetail, mID, rID, d.TriggeredBy,
	)
	return err
}

func (s Store) ListMailDeliveries(ctx context.Context, limit int) ([]MailDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, sent_at, kind, transport, fallback_used, recipients, subject, status, error_detail,
		        COALESCE(machine_id, 0), COALESCE(report_id, 0), triggered_by
		 FROM mail_deliveries
		 ORDER BY sent_at DESC, id DESC
		 LIMIT $1`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MailDelivery
	for rows.Next() {
		var d MailDelivery
		if err := rows.Scan(&d.ID, &d.SentAt, &d.Kind, &d.Transport, &d.FallbackUsed, &d.Recipients, &d.Subject, &d.Status, &d.ErrorDetail, &d.MachineID, &d.ReportID, &d.TriggeredBy); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s Store) CountRecentMailDeliveries(ctx context.Context, since time.Time) (MailDeliveryStats, error) {
	var st MailDeliveryStats
	err := s.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FILTER (WHERE status = 'ok'),
		        COUNT(*) FILTER (WHERE status <> 'ok')
		 FROM mail_deliveries WHERE sent_at >= $1`, since,
	).Scan(&st.Sent24h, &st.Errors24h)
	return st, err
}

func (s Store) PruneMailDeliveries(ctx context.Context, olderThan time.Time) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM mail_deliveries WHERE sent_at < $1`, olderThan)
	return err
}

func (s Store) MaxMachineReportID(ctx context.Context) (int64, error) {
	var maxID int64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(last_report_id), 0) FROM machines`).Scan(&maxID)
	return maxID, err
}

func (s Store) MaxSystemEventID(ctx context.Context) (int64, error) {
	var maxID int64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) FROM system_events`).Scan(&maxID)
	return maxID, err
}

func (s Store) ListActiveSystemEventsAfter(ctx context.Context, afterID int64, limit int) ([]SystemEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, occurred_at, severity, category, source_key, title, detail, link, resolved_at
		 FROM system_events
		 WHERE id > $1 AND resolved_at IS NULL AND category <> 'mail'
		 ORDER BY id ASC
		 LIMIT $2`, afterID, limit,
	)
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
