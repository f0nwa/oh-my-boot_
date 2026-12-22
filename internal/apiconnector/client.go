package apiconnector

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxResponseReadBytes = 4096

// ValidateConfig checks endpoint URL, source ID, authentication mode, custom
// header name, timeout bounds, and optional CA PEM certificate.
func ValidateConfig(cfg ClientConfig) error {
	rawURL := strings.TrimSpace(cfg.EndpointURL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("endpoint URL must be a valid http:// or https:// address")
	}
	if strings.TrimSpace(cfg.SourceID) == "" {
		return errors.New("source_id is required")
	}
	switch cfg.AuthMode {
	case AuthModeBearer, AuthModeNone:
	case AuthModeHeader:
		hdr := strings.TrimSpace(cfg.AuthHeaderName)
		if hdr == "" || !isValidHTTPHeaderName(hdr) {
			return fmt.Errorf("invalid auth header name %q", cfg.AuthHeaderName)
		}
	default:
		return fmt.Errorf("unsupported auth_mode %q", cfg.AuthMode)
	}
	if cfg.Timeout != 0 && (cfg.Timeout < MinTimeout || cfg.Timeout > MaxTimeout) {
		return fmt.Errorf("timeout must be between %s and %s", MinTimeout, MaxTimeout)
	}
	if strings.TrimSpace(cfg.CAPEM) != "" {
		if _, err := buildTLSConfig(cfg.CAPEM); err != nil {
			return err
		}
	}
	return nil
}

// SignBody computes "sha256=<hex>" for HMAC-SHA256(secret, timestamp + "." + body).
func SignBody(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Send posts a JSON payload to the configured endpoint with universal sender
// headers, optional authentication, optional HMAC-SHA256 body signature, and
// response classification for outbox retry handling.
func Send(ctx context.Context, cfg ClientConfig, eventID, eventType string, body []byte, now time.Time) (SendResult, error) {
	if err := ValidateConfig(cfg); err != nil {
		return SendResult{Retryable: false}, err
	}
	if now.IsZero() {
		now = time.Now()
	}
	ts := now.UTC().Format(time.RFC3339)

	tlsCfg, err := buildTLSConfig(cfg.CAPEM)
	if err != nil {
		return SendResult{Retryable: false}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(cfg.EndpointURL), bytes.NewReader(body))
	if err != nil {
		return SendResult{Retryable: false}, fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("X-Source-Service", SourceServiceOMB)
	req.Header.Set("X-Source-Id", strings.TrimSpace(cfg.SourceID))
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Schema-Version", SchemaVersion)
	req.Header.Set("X-Event-Type", eventType)
	req.Header.Set("Idempotency-Key", eventID)

	ua := "OMB"
	if v := strings.TrimSpace(cfg.AppVersion); v != "" {
		ua = "OMB/" + v
	}
	req.Header.Set("User-Agent", ua)

	switch cfg.AuthMode {
	case AuthModeBearer:
		if cfg.AuthToken != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.AuthToken)
		}
	case AuthModeHeader:
		if cfg.AuthToken != "" {
			hdr := strings.TrimSpace(cfg.AuthHeaderName)
			if hdr == "" {
				hdr = DefaultAuthHeaderName
			}
			req.Header.Set(hdr, cfg.AuthToken)
		}
	case AuthModeNone:
	}

	if cfg.HMACSecret != "" {
		req.Header.Set("X-Signature-256", SignBody(cfg.HMACSecret, ts, body))
	}

	transport := &http.Transport{
		Proxy:           http.ProxyFromEnvironment,
		TLSClientConfig: tlsCfg,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   effectiveTimeout(cfg.Timeout),
		Transport: transport,
	}

	start := time.Now()
	resp, err := client.Do(req)
	dur := time.Since(start)
	if err != nil {
		return SendResult{
			Duration:  dur,
			Retryable: true,
		}, err
	}
	defer resp.Body.Close()

	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseReadBytes))
	snippet := sanitizeSnippet(rawResp, MaxResponseSnippetBytes)

	res := SendResult{
		HTTPStatus:      resp.StatusCode,
		Duration:        dur,
		ResponseSnippet: snippet,
	}

	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return res, nil
	}

	if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		res.Retryable = true
		res.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), now)
	} else {
		res.Retryable = false
	}

	if snippet != "" {
		return res, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	return res, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
}

func buildTLSConfig(caPEM string) (*tls.Config, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if trimmed := strings.TrimSpace(caPEM); trimmed != "" {
		if !pool.AppendCertsFromPEM([]byte(trimmed)) {
			return nil, errors.New("invalid CA PEM certificate")
		}
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    pool,
	}, nil
}

func effectiveTimeout(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return DefaultTimeout
}

// isValidHTTPHeaderName validates RFC 7230 token characters for HTTP header names.
func isValidHTTPHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isSpecial := strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
		if !isAlpha && !isDigit && !isSpecial {
			return false
		}
	}
	return true
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		d := time.Duration(secs) * time.Second
		if d > MaxRetryAfter {
			return MaxRetryAfter
		}
		return d
	}
	if t, err := http.ParseTime(raw); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return 0
		}
		if d > MaxRetryAfter {
			return MaxRetryAfter
		}
		return d
	}
	return 0
}

func sanitizeSnippet(raw []byte, maxBytes int) string {
	if len(raw) == 0 || maxBytes <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxBytes))
	prevSpace := false
	for _, r := range string(raw) {
		if r < 0x20 || r == 0x7f {
			if !prevSpace && b.Len() > 0 {
				if b.Len()+1 > maxBytes {
					break
				}
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if r == ' ' {
			if prevSpace || b.Len() == 0 {
				continue
			}
			prevSpace = true
		} else {
			prevSpace = false
		}
		rl := utf8.RuneLen(r)
		if rl < 0 {
			continue
		}
		if b.Len()+rl > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
