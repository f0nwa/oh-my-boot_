package boot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	InstallReportOSWindows = "windows"
	InstallReportOSUbuntu  = "ubuntu"

	InstallReportTokenTTL       = 4 * time.Hour
	installReportCleanupAfter   = 24 * time.Hour
	installReportCleanupSpacing = 10 * time.Minute
	installReportRawTokenBytes  = 32
)

// InstallReportToken tracks a single-use installation completion token issued
// when serving a Windows answer XML or Ubuntu autoinstall user-data.
type InstallReportToken struct {
	TokenHash      string
	MAC            string
	InstallationID int64
	OSKind         string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	UsedAt         *time.Time
}

// InstallReportConsumeResult describes the outcome of consuming a token.
type InstallReportConsumeResult int

const (
	InstallReportNotFound InstallReportConsumeResult = iota
	InstallReportConsumed
	InstallReportAlreadyUsed
)

// InstallReportTokenStore persists single-use installation completion tokens
// and optionally resolves recent client MACs by IP for legacy published menus.
type InstallReportTokenStore interface {
	CreateInstallReportToken(ctx context.Context, tok InstallReportToken) error
	ConsumeInstallReportToken(ctx context.Context, tokenHash string, now time.Time) (InstallReportToken, InstallReportConsumeResult, error)
	LookupRecentChoiceMAC(ctx context.Context, ip string, since time.Time) (string, bool, error)
}

// GenerateInstallReportToken returns a random base64url token and its lowercase
// hex SHA-256 hash.
func GenerateInstallReportToken() (raw string, hash string, err error) {
	var buf [installReportRawTokenBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", "", fmt.Errorf("generate install report token: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(buf[:])
	sum := sha256.Sum256([]byte(raw))
	return raw, hex.EncodeToString(sum[:]), nil
}

// HashInstallReportToken validates the raw token format and returns its
// lowercase hex SHA-256 hash.
func HashInstallReportToken(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 32 || len(raw) > 128 {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return "", false
		}
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:]), true
}

func validateInstallReportToken(tok InstallReportToken) (InstallReportToken, error) {
	if len(tok.TokenHash) != 64 {
		return InstallReportToken{}, fmt.Errorf("invalid token hash length")
	}
	if _, err := hex.DecodeString(tok.TokenHash); err != nil {
		return InstallReportToken{}, fmt.Errorf("invalid token hash")
	}
	tok.TokenHash = strings.ToLower(tok.TokenHash)
	mac, ok := NormalizeMAC(tok.MAC)
	if !ok {
		return InstallReportToken{}, fmt.Errorf("invalid MAC %q", tok.MAC)
	}
	tok.MAC = mac
	if tok.OSKind != InstallReportOSWindows && tok.OSKind != InstallReportOSUbuntu {
		return InstallReportToken{}, fmt.Errorf("invalid OS kind %q", tok.OSKind)
	}
	if tok.CreatedAt.IsZero() {
		tok.CreatedAt = time.Now().UTC()
	}
	if tok.ExpiresAt.IsZero() {
		tok.ExpiresAt = tok.CreatedAt.Add(InstallReportTokenTTL)
	}
	return tok, nil
}

// MemoryInstallReportTokenStore is an in-memory InstallReportTokenStore for tests
// and standalone runs without PostgreSQL.
type MemoryInstallReportTokenStore struct {
	mu            sync.Mutex
	tokens        map[string]InstallReportToken
	recentChoices map[string]struct {
		mac string
		at  time.Time
	}
}

func NewMemoryInstallReportTokenStore() *MemoryInstallReportTokenStore {
	return &MemoryInstallReportTokenStore{
		tokens: make(map[string]InstallReportToken),
		recentChoices: make(map[string]struct {
			mac string
			at  time.Time
		}),
	}
}

// RecordChoiceForTest records a recent choice event for IP-based MAC fallback in tests.
func (m *MemoryInstallReportTokenStore) RecordChoiceForTest(ip, mac string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if norm, ok := NormalizeMAC(mac); ok {
		m.recentChoices[strings.TrimSpace(ip)] = struct {
			mac string
			at  time.Time
		}{mac: norm, at: at}
	}
}

func (m *MemoryInstallReportTokenStore) CreateInstallReportToken(_ context.Context, tok InstallReportToken) error {
	clean, err := validateInstallReportToken(tok)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := clean.CreatedAt.Add(-installReportCleanupAfter)
	for k, existing := range m.tokens {
		if existing.ExpiresAt.Before(cutoff) {
			delete(m.tokens, k)
		}
	}
	m.tokens[clean.TokenHash] = clean
	return nil
}

func (m *MemoryInstallReportTokenStore) ConsumeInstallReportToken(_ context.Context, tokenHash string, now time.Time) (InstallReportToken, InstallReportConsumeResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	tok, ok := m.tokens[strings.ToLower(strings.TrimSpace(tokenHash))]
	if !ok || !tok.ExpiresAt.After(now) {
		return InstallReportToken{}, InstallReportNotFound, nil
	}
	if tok.UsedAt != nil {
		return tok, InstallReportAlreadyUsed, nil
	}
	used := now.UTC()
	tok.UsedAt = &used
	m.tokens[tok.TokenHash] = tok
	return tok, InstallReportConsumed, nil
}

func (m *MemoryInstallReportTokenStore) LookupRecentChoiceMAC(_ context.Context, ip string, since time.Time) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.recentChoices[strings.TrimSpace(ip)]
	if !ok || entry.at.Before(since) {
		return "", false, nil
	}
	return entry.mac, true, nil
}

var lastInstallReportCleanup atomic.Int64

func (s PostgresStore) CreateInstallReportToken(ctx context.Context, tok InstallReportToken) error {
	clean, err := validateInstallReportToken(tok)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err = s.Pool.Exec(ctx,
		`INSERT INTO install_report_tokens (token_hash, mac, installation_id, os_kind, created_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		clean.TokenHash, clean.MAC, clean.InstallationID, clean.OSKind, clean.CreatedAt, clean.ExpiresAt,
	)
	if err != nil {
		return err
	}
	nowUnix := time.Now().UTC().Unix()
	prev := lastInstallReportCleanup.Load()
	if nowUnix-prev >= int64(installReportCleanupSpacing.Seconds()) && lastInstallReportCleanup.CompareAndSwap(prev, nowUnix) {
		cutoff := time.Now().UTC().Add(-installReportCleanupAfter)
		_, _ = s.Pool.Exec(ctx, `DELETE FROM install_report_tokens WHERE expires_at < $1`, cutoff)
	}
	return nil
}

func (s PostgresStore) ConsumeInstallReportToken(ctx context.Context, tokenHash string, now time.Time) (InstallReportToken, InstallReportConsumeResult, error) {
	hash := strings.ToLower(strings.TrimSpace(tokenHash))
	if len(hash) != 64 {
		return InstallReportToken{}, InstallReportNotFound, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var tok InstallReportToken
	var usedAt time.Time
	err := s.Pool.QueryRow(ctx,
		`UPDATE install_report_tokens
		 SET used_at = $2
		 WHERE token_hash = $1 AND expires_at > $2 AND used_at IS NULL
		 RETURNING token_hash, mac, installation_id, os_kind, created_at, expires_at, used_at`,
		hash, now.UTC(),
	).Scan(&tok.TokenHash, &tok.MAC, &tok.InstallationID, &tok.OSKind, &tok.CreatedAt, &tok.ExpiresAt, &usedAt)
	if err == nil {
		tok.UsedAt = &usedAt
		return tok, InstallReportConsumed, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return InstallReportToken{}, InstallReportNotFound, err
	}
	var existingUsed *time.Time
	err = s.Pool.QueryRow(ctx,
		`SELECT token_hash, mac, installation_id, os_kind, created_at, expires_at, used_at
		 FROM install_report_tokens
		 WHERE token_hash = $1 AND expires_at > $2`,
		hash, now.UTC(),
	).Scan(&tok.TokenHash, &tok.MAC, &tok.InstallationID, &tok.OSKind, &tok.CreatedAt, &tok.ExpiresAt, &existingUsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return InstallReportToken{}, InstallReportNotFound, nil
	}
	if err != nil {
		return InstallReportToken{}, InstallReportNotFound, err
	}
	if existingUsed != nil {
		tok.UsedAt = existingUsed
		return tok, InstallReportAlreadyUsed, nil
	}
	return InstallReportToken{}, InstallReportNotFound, nil
}

func (s PostgresStore) LookupRecentChoiceMAC(ctx context.Context, ip string, since time.Time) (string, bool, error) {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return "", false, nil
	}
	cleanIP := parsed.String()
	prefix := cleanIP + ":%"
	if strings.Contains(cleanIP, ":") {
		prefix = "[" + cleanIP + "]:%"
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var mac string
	err := s.Pool.QueryRow(ctx,
		`SELECT mac FROM boot_events
		 WHERE kind = 'choice' AND mac <> '' AND occurred_at >= $1
		   AND (remote_addr = $2 OR remote_addr LIKE $3)
		 ORDER BY occurred_at DESC
		 LIMIT 1`,
		since.UTC(), cleanIP, prefix,
	).Scan(&mac)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	norm, ok := NormalizeMAC(mac)
	if !ok {
		return "", false, nil
	}
	return norm, true, nil
}
