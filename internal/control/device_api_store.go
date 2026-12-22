package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"omb/internal/apiconnector"
)

const (
	deviceAPISecretsAAD = "device_api"

	DeviceAPIOutboxPending   = "pending"
	DeviceAPIOutboxDelivered = "delivered"
	DeviceAPIOutboxFailed    = "failed"

	defaultDeviceAPISourceID  = "omb-server"
	defaultDeviceAPITimeoutS  = 15
	minDeviceAPITimeoutS      = 5
	maxDeviceAPITimeoutS      = 120
	defaultDeviceAPIIntervalM = 60
	minDeviceAPIIntervalM     = 15
	maxDeviceAPIIntervalM     = 10080
)

// DeviceAPIConfig stores non-secret outgoing device API connector settings in config_json.
type DeviceAPIConfig struct {
	EndpointURL              string `json:"endpoint_url,omitempty"`
	SourceID                 string `json:"source_id,omitempty"`
	SourceName               string `json:"source_name,omitempty"`
	PublicBaseURL            string `json:"public_base_url,omitempty"`
	AuthMode                 string `json:"auth_mode,omitempty"` // "bearer" | "header" | "none"
	AuthHeaderName           string `json:"auth_header_name,omitempty"`
	CAPEM                    string `json:"ca_pem,omitempty"`
	TimeoutSeconds           int    `json:"timeout_seconds,omitempty"` // 5..120, default 15
	SendOnReport             bool   `json:"send_on_report"`
	ScheduledEnabled         bool   `json:"scheduled_enabled"`
	ScheduledIntervalMinutes int    `json:"scheduled_interval_minutes,omitempty"` // 15..10080, default 60
	ScheduledOnlyChanged     bool   `json:"scheduled_only_changed"`
	IncludeDrivers           bool   `json:"include_drivers"`
	IncludeLogs              bool   `json:"include_logs"`
}

// DeviceAPISecrets holds encrypted credentials for the outgoing device API connector.
type DeviceAPISecrets struct {
	AuthToken  string `json:"auth_token,omitempty"`
	HMACSecret string `json:"hmac_secret,omitempty"`
}

// DeviceAPIRecord represents the singleton row in device_api_config.
type DeviceAPIRecord struct {
	Enabled             bool
	ConfigJSON          []byte
	SecretsEnc          []byte
	LastSyncedReportID  int64
	LastScheduledSyncAt *time.Time
	LastTestAt          *time.Time
	LastTestOK          *bool
	LastTestDetail      string
	UpdatedAt           time.Time
}

// DeviceAPIOutboxItem represents one queued or completed delivery in device_api_outbox.
type DeviceAPIOutboxItem struct {
	ID           int64      `json:"id"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	EventID      string     `json:"event_id"`
	EventType    string     `json:"event_type"`
	MachineID    int64      `json:"machine_id,omitempty"`
	MachineLabel string     `json:"machine_label,omitempty"`
	ReportID     int64      `json:"report_id,omitempty"`
	PayloadHash  string     `json:"payload_hash,omitempty"`
	PayloadJSON  []byte     `json:"-"`
	Status       string     `json:"status"`
	Attempts     int        `json:"attempts"`
	NextRetryAt  time.Time  `json:"next_retry_at"`
	DeliveredAt  *time.Time `json:"delivered_at,omitempty"`
	HTTPStatus   int        `json:"http_status,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
	TriggeredBy  string     `json:"triggered_by,omitempty"`
}

// DeviceAPIStats summarizes recent 24h and queue delivery counts for the device API connector.
type DeviceAPIStats struct {
	Sent24h     int
	Pending     int
	Errors24h   int
	FailedTotal int
}

// DeviceAPIStore persists device API connector settings, cursors, and outbox items.
type DeviceAPIStore interface {
	GetDeviceAPIConfig(ctx context.Context) (DeviceAPIRecord, error)
	SaveDeviceAPIConfig(ctx context.Context, configJSON, secretsEnc []byte) error
	SetDeviceAPIEnabled(ctx context.Context, enabled bool) error
	UpdateDeviceAPITest(ctx context.Context, ok bool, detail string) error
	UpdateDeviceAPICursors(ctx context.Context, lastReportID int64, lastScheduledAt *time.Time) error
	EnqueueDeviceAPIOutbox(ctx context.Context, item DeviceAPIOutboxItem) (int64, bool, error)
	ListPendingDeviceAPIOutbox(ctx context.Context, now time.Time, limit int) ([]DeviceAPIOutboxItem, error)
	MarkDeviceAPIOutboxDelivered(ctx context.Context, id int64, httpStatus int, deliveredAt time.Time) error
	MarkDeviceAPIOutboxRetry(ctx context.Context, id int64, attempts int, nextRetryAt time.Time, httpStatus int, lastErr string) error
	MarkDeviceAPIOutboxFailed(ctx context.Context, id int64, attempts int, httpStatus int, lastErr string) error
	RetryFailedDeviceAPIOutbox(ctx context.Context, id int64, now time.Time) (bool, error)
	ListRecentDeviceAPIOutbox(ctx context.Context, limit int) ([]DeviceAPIOutboxItem, error)
	CountDeviceAPIStats(ctx context.Context, since time.Time) (DeviceAPIStats, error)
	LastDeliveredDeviceAPIHash(ctx context.Context, machineID int64) (string, error)
	PruneDeviceAPIOutbox(ctx context.Context, olderThan time.Time) error
	MaxMachineReportID(ctx context.Context) (int64, error)
}

var (
	_ DeviceAPIStore = Store{}
	_ DeviceAPIStore = (*Store)(nil)
)

func sanitizeSourceID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return defaultDeviceAPISourceID
	}
	var b strings.Builder
	b.Grow(len(s))
	prevDash := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		isValid := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if isValid {
			if c == '-' {
				if prevDash {
					continue
				}
				prevDash = true
			} else {
				prevDash = false
			}
			b.WriteByte(c)
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if len(out) > 64 {
		out = strings.Trim(out[:64], "-_.")
	}
	if out == "" {
		return defaultDeviceAPISourceID
	}
	return out
}

func defaultDeviceAPIConfig() DeviceAPIConfig {
	host, _ := os.Hostname()
	return DeviceAPIConfig{
		SourceID:                 sanitizeSourceID(host),
		AuthMode:                 apiconnector.AuthModeBearer,
		AuthHeaderName:           apiconnector.DefaultAuthHeaderName,
		TimeoutSeconds:           defaultDeviceAPITimeoutS,
		SendOnReport:             true,
		ScheduledEnabled:         false,
		ScheduledIntervalMinutes: defaultDeviceAPIIntervalM,
		ScheduledOnlyChanged:     true,
		IncludeDrivers:           false,
		IncludeLogs:              false,
	}
}

// Normalize clamps and fills default values on DeviceAPIConfig.
func (c DeviceAPIConfig) Normalize() DeviceAPIConfig {
	c.EndpointURL = strings.TrimSpace(c.EndpointURL)
	if strings.TrimSpace(c.SourceID) == "" {
		host, _ := os.Hostname()
		c.SourceID = sanitizeSourceID(host)
	} else {
		c.SourceID = sanitizeSourceID(c.SourceID)
	}
	c.SourceName = strings.TrimSpace(c.SourceName)
	c.PublicBaseURL = strings.TrimRight(strings.TrimSpace(c.PublicBaseURL), "/")
	c.CAPEM = strings.TrimSpace(c.CAPEM)

	c.AuthMode = strings.ToLower(strings.TrimSpace(c.AuthMode))
	switch c.AuthMode {
	case apiconnector.AuthModeBearer, apiconnector.AuthModeHeader, apiconnector.AuthModeNone:
	default:
		c.AuthMode = apiconnector.AuthModeBearer
	}

	c.AuthHeaderName = strings.TrimSpace(c.AuthHeaderName)
	if c.AuthHeaderName == "" {
		c.AuthHeaderName = apiconnector.DefaultAuthHeaderName
	}

	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = defaultDeviceAPITimeoutS
	} else if c.TimeoutSeconds < minDeviceAPITimeoutS {
		c.TimeoutSeconds = minDeviceAPITimeoutS
	} else if c.TimeoutSeconds > maxDeviceAPITimeoutS {
		c.TimeoutSeconds = maxDeviceAPITimeoutS
	}

	if c.ScheduledIntervalMinutes <= 0 {
		c.ScheduledIntervalMinutes = defaultDeviceAPIIntervalM
	} else if c.ScheduledIntervalMinutes < minDeviceAPIIntervalM {
		c.ScheduledIntervalMinutes = minDeviceAPIIntervalM
	} else if c.ScheduledIntervalMinutes > maxDeviceAPIIntervalM {
		c.ScheduledIntervalMinutes = maxDeviceAPIIntervalM
	}

	return c
}

// ToClientConfig builds a transport apiconnector.ClientConfig from DeviceAPIConfig and DeviceAPISecrets.
func (c DeviceAPIConfig) ToClientConfig(sec DeviceAPISecrets, appVersion string) apiconnector.ClientConfig {
	n := c.Normalize()
	return apiconnector.ClientConfig{
		EndpointURL:    n.EndpointURL,
		SourceID:       n.SourceID,
		SourceName:     n.SourceName,
		AppVersion:     strings.TrimSpace(appVersion),
		AuthMode:       n.AuthMode,
		AuthHeaderName: n.AuthHeaderName,
		AuthToken:      sec.AuthToken,
		HMACSecret:     sec.HMACSecret,
		CAPEM:          n.CAPEM,
		Timeout:        time.Duration(n.TimeoutSeconds) * time.Second,
	}
}

func (s *Server) deviceAPIStore() DeviceAPIStore {
	ds, _ := s.Store.(DeviceAPIStore)
	return ds
}

func (s *Server) loadDeviceAPIConfigAndSecrets(ctx context.Context) (DeviceAPIRecord, DeviceAPIConfig, DeviceAPISecrets, error) {
	cfg := defaultDeviceAPIConfig()
	var sec DeviceAPISecrets
	ds := s.deviceAPIStore()
	if ds == nil {
		return DeviceAPIRecord{}, cfg, sec, nil
	}
	rec, err := ds.GetDeviceAPIConfig(ctx)
	if err != nil {
		return DeviceAPIRecord{}, cfg, sec, err
	}
	if len(rec.ConfigJSON) > 0 {
		_ = json.Unmarshal(rec.ConfigJSON, &cfg)
	}
	cfg = cfg.Normalize()
	if len(rec.SecretsEnc) > 0 {
		if box, berr := s.ensureSecretBox(); berr == nil && box != nil {
			plain, derr := box.Decrypt(deviceAPISecretsAAD, rec.SecretsEnc)
			if derr == nil && len(plain) > 0 {
				_ = json.Unmarshal(plain, &sec)
			}
		}
	}
	return rec, cfg, sec, nil
}

// --- PostgreSQL Store implementation ---

func (s Store) GetDeviceAPIConfig(ctx context.Context) (DeviceAPIRecord, error) {
	var rec DeviceAPIRecord
	err := s.Pool.QueryRow(ctx,
		`SELECT enabled, config_json, secrets_enc, last_synced_report_id, last_scheduled_sync_at,
		        last_test_at, last_test_ok, last_test_detail, updated_at
		 FROM device_api_config WHERE id = 1`,
	).Scan(
		&rec.Enabled, &rec.ConfigJSON, &rec.SecretsEnc,
		&rec.LastSyncedReportID, &rec.LastScheduledSyncAt,
		&rec.LastTestAt, &rec.LastTestOK, &rec.LastTestDetail, &rec.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeviceAPIRecord{}, nil
	}
	return rec, err
}

func (s Store) SaveDeviceAPIConfig(ctx context.Context, configJSON, secretsEnc []byte) error {
	if len(configJSON) == 0 {
		configJSON = []byte("{}")
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO device_api_config (id, config_json, secrets_enc, updated_at)
		 VALUES (1, $1, $2, now())
		 ON CONFLICT (id) DO UPDATE SET
		   config_json = EXCLUDED.config_json,
		   secrets_enc = EXCLUDED.secrets_enc,
		   updated_at = now()`,
		configJSON, secretsEnc,
	)
	return err
}

func (s Store) SetDeviceAPIEnabled(ctx context.Context, enabled bool) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO device_api_config (id, enabled, updated_at)
		 VALUES (1, $1, now())
		 ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`,
		enabled,
	)
	return err
}

func (s Store) UpdateDeviceAPITest(ctx context.Context, ok bool, detail string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO device_api_config (id, last_test_at, last_test_ok, last_test_detail, updated_at)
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

func (s Store) UpdateDeviceAPICursors(ctx context.Context, lastReportID int64, lastScheduledAt *time.Time) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE device_api_config
		 SET last_synced_report_id = GREATEST(last_synced_report_id, $1),
		     last_scheduled_sync_at = COALESCE($2, last_scheduled_sync_at),
		     updated_at = now()
		 WHERE id = 1`,
		lastReportID, lastScheduledAt,
	)
	return err
}

func (s Store) EnqueueDeviceAPIOutbox(ctx context.Context, item DeviceAPIOutboxItem) (int64, bool, error) {
	if item.Status == "" {
		item.Status = DeviceAPIOutboxPending
	}
	if item.NextRetryAt.IsZero() {
		item.NextRetryAt = time.Now().UTC()
	}
	if item.PayloadJSON == nil {
		item.PayloadJSON = []byte("{}")
	}
	var mID, rID any
	if item.MachineID > 0 {
		mID = item.MachineID
	}
	if item.ReportID > 0 {
		rID = item.ReportID
	}
	var id int64
	err := s.Pool.QueryRow(ctx,
		`INSERT INTO device_api_outbox (
		    event_id, event_type, machine_id, machine_label, report_id,
		    payload_hash, payload_json, status, attempts, next_retry_at, triggered_by
		 )
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		 ON CONFLICT (event_id) DO NOTHING
		 RETURNING id`,
		item.EventID, item.EventType, mID, item.MachineLabel, rID,
		item.PayloadHash, item.PayloadJSON, item.Status, item.Attempts, item.NextRetryAt, item.TriggeredBy,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func (s Store) ListPendingDeviceAPIOutbox(ctx context.Context, now time.Time, limit int) ([]DeviceAPIOutboxItem, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, created_at, updated_at, event_id, event_type,
		        COALESCE(machine_id, 0), machine_label, COALESCE(report_id, 0),
		        payload_hash, payload_json, status, attempts, next_retry_at,
		        delivered_at, http_status, last_error, triggered_by
		 FROM device_api_outbox
		 WHERE status = 'pending' AND next_retry_at <= $1
		 ORDER BY next_retry_at ASC, id ASC
		 LIMIT $2`,
		now, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceAPIOutboxItem
	for rows.Next() {
		var item DeviceAPIOutboxItem
		if err := rows.Scan(
			&item.ID, &item.CreatedAt, &item.UpdatedAt, &item.EventID, &item.EventType,
			&item.MachineID, &item.MachineLabel, &item.ReportID,
			&item.PayloadHash, &item.PayloadJSON, &item.Status, &item.Attempts, &item.NextRetryAt,
			&item.DeliveredAt, &item.HTTPStatus, &item.LastError, &item.TriggeredBy,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s Store) MarkDeviceAPIOutboxDelivered(ctx context.Context, id int64, httpStatus int, deliveredAt time.Time) error {
	if deliveredAt.IsZero() {
		deliveredAt = time.Now().UTC()
	}
	_, err := s.Pool.Exec(ctx,
		`UPDATE device_api_outbox
		 SET status = 'delivered',
		     http_status = $2,
		     delivered_at = $3,
		     last_error = '',
		     updated_at = now()
		 WHERE id = $1`,
		id, httpStatus, deliveredAt,
	)
	return err
}

func (s Store) MarkDeviceAPIOutboxRetry(ctx context.Context, id int64, attempts int, nextRetryAt time.Time, httpStatus int, lastErr string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE device_api_outbox
		 SET status = 'pending',
		     attempts = $2,
		     next_retry_at = $3,
		     http_status = $4,
		     last_error = $5,
		     updated_at = now()
		 WHERE id = $1`,
		id, attempts, nextRetryAt, httpStatus, lastErr,
	)
	return err
}

func (s Store) MarkDeviceAPIOutboxFailed(ctx context.Context, id int64, attempts int, httpStatus int, lastErr string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE device_api_outbox
		 SET status = 'failed',
		     attempts = $2,
		     http_status = $3,
		     last_error = $4,
		     updated_at = now()
		 WHERE id = $1`,
		id, attempts, httpStatus, lastErr,
	)
	return err
}

func (s Store) RetryFailedDeviceAPIOutbox(ctx context.Context, id int64, now time.Time) (bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tag, err := s.Pool.Exec(ctx,
		`UPDATE device_api_outbox
		 SET status = 'pending',
		     attempts = 0,
		     next_retry_at = $2,
		     last_error = '',
		     updated_at = now()
		 WHERE id = $1 AND status = 'failed'`,
		id, now,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

func (s Store) ListRecentDeviceAPIOutbox(ctx context.Context, limit int) ([]DeviceAPIOutboxItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, created_at, updated_at, event_id, event_type,
		        COALESCE(machine_id, 0), machine_label, COALESCE(report_id, 0),
		        payload_hash, status, attempts, next_retry_at,
		        delivered_at, http_status, last_error, triggered_by
		 FROM device_api_outbox
		 ORDER BY created_at DESC, id DESC
		 LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceAPIOutboxItem
	for rows.Next() {
		var item DeviceAPIOutboxItem
		if err := rows.Scan(
			&item.ID, &item.CreatedAt, &item.UpdatedAt, &item.EventID, &item.EventType,
			&item.MachineID, &item.MachineLabel, &item.ReportID,
			&item.PayloadHash, &item.Status, &item.Attempts, &item.NextRetryAt,
			&item.DeliveredAt, &item.HTTPStatus, &item.LastError, &item.TriggeredBy,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s Store) CountDeviceAPIStats(ctx context.Context, since time.Time) (DeviceAPIStats, error) {
	var st DeviceAPIStats
	err := s.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FILTER (WHERE status = 'delivered' AND delivered_at >= $1),
		        COUNT(*) FILTER (WHERE status = 'pending'),
		        COUNT(*) FILTER (WHERE status = 'failed' AND updated_at >= $1),
		        COUNT(*) FILTER (WHERE status = 'failed')
		 FROM device_api_outbox`,
		since,
	).Scan(&st.Sent24h, &st.Pending, &st.Errors24h, &st.FailedTotal)
	return st, err
}

func (s Store) LastDeliveredDeviceAPIHash(ctx context.Context, machineID int64) (string, error) {
	if machineID <= 0 {
		return "", nil
	}
	var hash string
	err := s.Pool.QueryRow(ctx,
		`SELECT payload_hash
		 FROM device_api_outbox
		 WHERE machine_id = $1 AND status = 'delivered'
		 ORDER BY delivered_at DESC, id DESC
		 LIMIT 1`,
		machineID,
	).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

func (s Store) PruneDeviceAPIOutbox(ctx context.Context, olderThan time.Time) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM device_api_outbox
		 WHERE status IN ('delivered', 'failed') AND created_at < $1`,
		olderThan,
	)
	return err
}
