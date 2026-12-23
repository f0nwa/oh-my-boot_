package apiconnector

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateConfig(t *testing.T) {
	validBase := ClientConfig{
		EndpointURL:    "https://api.example.invalid/v1/devices",
		SourceID:       "omb-lab-01",
		AuthMode:       AuthModeBearer,
		AuthHeaderName: "X-API-Key",
		Timeout:        15 * time.Second,
	}

	if err := ValidateConfig(validBase); err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}

	httpCfg := validBase
	httpCfg.EndpointURL = "http://192.0.2.10:8080/ingest"
	if err := ValidateConfig(httpCfg); err != nil {
		t.Fatalf("expected http:// to be allowed, got error: %v", err)
	}

	zeroTimeout := validBase
	zeroTimeout.Timeout = 0
	if err := ValidateConfig(zeroTimeout); err != nil {
		t.Fatalf("expected zero timeout (default) to be allowed, got error: %v", err)
	}

	cases := []struct {
		name string
		mod  func(*ClientConfig)
	}{
		{"empty url", func(c *ClientConfig) { c.EndpointURL = "" }},
		{"ftp scheme", func(c *ClientConfig) { c.EndpointURL = "ftp://api.example.invalid/v1" }},
		{"missing host", func(c *ClientConfig) { c.EndpointURL = "https:///v1/devices" }},
		{"empty source id", func(c *ClientConfig) { c.SourceID = "   " }},
		{"invalid auth mode", func(c *ClientConfig) { c.AuthMode = "basic" }},
		{"empty auth mode", func(c *ClientConfig) { c.AuthMode = "" }},
		{"header mode empty name", func(c *ClientConfig) { c.AuthMode = AuthModeHeader; c.AuthHeaderName = "" }},
		{"header mode bad chars", func(c *ClientConfig) { c.AuthMode = AuthModeHeader; c.AuthHeaderName = "Bad Header:Name" }},
		{"timeout too small", func(c *ClientConfig) { c.Timeout = 4 * time.Second }},
		{"timeout too large", func(c *ClientConfig) { c.Timeout = 121 * time.Second }},
		{"invalid ca pem", func(c *ClientConfig) { c.CAPEM = "not a pem certificate" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validBase
			tc.mod(&cfg)
			if err := ValidateConfig(cfg); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}

func TestBuildTestEnvelope(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 10, 15, 123456789, time.FixedZone("MSK", 3*3600))
	env := BuildTestEnvelope(SourceMeta{
		ID:      "omb-lab-01",
		Name:    "OMB Lab",
		Version: "0.2.26-dev.82",
	}, now)

	if env.SchemaVersion != SchemaVersion {
		t.Fatalf("SchemaVersion = %q, want %q", env.SchemaVersion, SchemaVersion)
	}
	if env.EventType != EventTest {
		t.Fatalf("EventType = %q, want %q", env.EventType, EventTest)
	}
	if !strings.HasPrefix(env.EventID, "omb:omb-lab-01:test:") {
		t.Fatalf("EventID = %q, want prefix omb:omb-lab-01:test:", env.EventID)
	}
	if env.Source.Type != SourceServiceOMB {
		t.Fatalf("Source.Type = %q, want %q", env.Source.Type, SourceServiceOMB)
	}
	if env.SentAt.Location() != time.UTC {
		t.Fatalf("SentAt location = %v, want UTC", env.SentAt.Location())
	}

	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal test envelope: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal test envelope: %v", err)
	}
	for _, forbidden := range []string{"observed_at", "identity", "device", "hardware", "report", "comparison"} {
		if _, exists := m[forbidden]; exists {
			t.Fatalf("test envelope must omit %q, got JSON: %s", forbidden, string(raw))
		}
	}
}

func TestSendHeadersAuthAndHMAC(t *testing.T) {
	fixedNow := time.Date(2026, 12, 22, 18, 10, 15, 0, time.UTC)
	expectedTS := "2026-12-22T18:10:15Z"
	body := []byte(`{"schema_version":"omb.device.v1","event_type":"test"}`)
	secret := "super-secret-hmac-key"

	modes := []struct {
		name       string
		authMode   string
		headerName string
		token      string
		checkAuth  func(*testing.T, http.Header)
	}{
		{
			name:     "bearer",
			authMode: AuthModeBearer,
			token:    "tok-bearer-123",
			checkAuth: func(t *testing.T, h http.Header) {
				if got := h.Get("Authorization"); got != "Bearer tok-bearer-123" {
					t.Fatalf("Authorization = %q, want %q", got, "Bearer tok-bearer-123")
				}
			},
		},
		{
			name:       "header",
			authMode:   AuthModeHeader,
			headerName: "X-API-Key",
			token:      "tok-header-456",
			checkAuth: func(t *testing.T, h http.Header) {
				if got := h.Get("X-API-Key"); got != "tok-header-456" {
					t.Fatalf("X-API-Key = %q, want %q", got, "tok-header-456")
				}
				if got := h.Get("Authorization"); got != "" {
					t.Fatalf("Authorization should be empty in header mode, got %q", got)
				}
			},
		},
		{
			name:     "none",
			authMode: AuthModeNone,
			token:    "ignored-token",
			checkAuth: func(t *testing.T, h http.Header) {
				if got := h.Get("Authorization"); got != "" {
					t.Fatalf("Authorization should be empty in none mode, got %q", got)
				}
				if got := h.Get("X-API-Key"); got != "" {
					t.Fatalf("X-API-Key should be empty in none mode, got %q", got)
				}
			},
		},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			var gotHeaders http.Header
			var gotBody []byte
			var gotMethod string

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotHeaders = r.Header.Clone()
				gotBody, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			}))
			defer srv.Close()

			cfg := ClientConfig{
				EndpointURL:    srv.URL,
				SourceID:       "omb-lab-01",
				AppVersion:     "0.2.26-dev.82",
				AuthMode:       tc.authMode,
				AuthHeaderName: tc.headerName,
				AuthToken:      tc.token,
				HMACSecret:     secret,
				Timeout:        10 * time.Second,
			}

			res, err := Send(context.Background(), cfg, "omb:omb-lab-01:test:1", EventTest, body, fixedNow)
			if err != nil {
				t.Fatalf("Send() error: %v", err)
			}
			if res.HTTPStatus != http.StatusOK {
				t.Fatalf("HTTPStatus = %d, want 200", res.HTTPStatus)
			}
			if gotMethod != http.MethodPost {
				t.Fatalf("Method = %q, want POST", gotMethod)
			}
			if string(gotBody) != string(body) {
				t.Fatalf("Body = %q, want %q", string(gotBody), string(body))
			}

			wantHeaders := map[string]string{
				"Content-Type":     "application/json; charset=utf-8",
				"X-Source-Service": SourceServiceOMB,
				"X-Source-Id":      "omb-lab-01",
				"X-Timestamp":      expectedTS,
				"X-Schema-Version": SchemaVersion,
				"X-Event-Type":     EventTest,
				"Idempotency-Key":  "omb:omb-lab-01:test:1",
				"User-Agent":       "OMB/0.2.26-dev.82",
			}
			for k, want := range wantHeaders {
				if got := gotHeaders.Get(k); got != want {
					t.Errorf("header %s = %q, want %q", k, got, want)
				}
			}

			tc.checkAuth(t, gotHeaders)

			// Verify HMAC-SHA256 independently.
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write([]byte(expectedTS + "."))
			mac.Write(body)
			wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
			if gotSig := gotHeaders.Get("X-Signature-256"); gotSig != wantSig {
				t.Fatalf("X-Signature-256 = %q, want %q", gotSig, wantSig)
			}
		})
	}
}

func TestSendCustomCAPEM(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	certPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: srv.Certificate().Raw,
	}))

	baseCfg := ClientConfig{
		EndpointURL: srv.URL,
		SourceID:    "omb-tls-test",
		AuthMode:    AuthModeNone,
		Timeout:     10 * time.Second,
	}

	// Without custom CA PEM, TLS verification must fail and be retryable.
	resNoCA, err := Send(context.Background(), baseCfg, "evt-1", EventTest, []byte(`{}`), time.Now())
	if err == nil {
		t.Fatalf("expected TLS verification error without CA PEM, got nil")
	}
	if !resNoCA.Retryable {
		t.Fatalf("expected TLS/transport error to be retryable")
	}

	// With custom CA PEM, request must succeed.
	withCA := baseCfg
	withCA.CAPEM = certPEM
	resCA, err := Send(context.Background(), withCA, "evt-2", EventTest, []byte(`{}`), time.Now())
	if err != nil {
		t.Fatalf("expected success with custom CA PEM, got error: %v", err)
	}
	if resCA.HTTPStatus != http.StatusAccepted {
		t.Fatalf("HTTPStatus = %d, want 202", resCA.HTTPStatus)
	}
}

func TestSendStatusClassification(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		status         int
		retryAfterHdr  string
		respBody       string
		wantErr        bool
		wantRetryable  bool
		wantRetryAfter time.Duration
	}{
		{
			name:          "200 ok",
			status:        http.StatusOK,
			respBody:      `{"ok":true}`,
			wantErr:       false,
			wantRetryable: false,
		},
		{
			name:          "202 accepted",
			status:        http.StatusAccepted,
			wantErr:       false,
			wantRetryable: false,
		},
		{
			name:          "400 bad request non-retryable",
			status:        http.StatusBadRequest,
			respBody:      "invalid\x00payload\r\nline2",
			wantErr:       true,
			wantRetryable: false,
		},
		{
			name:          "401 unauthorized non-retryable",
			status:        http.StatusUnauthorized,
			respBody:      "bad token",
			wantErr:       true,
			wantRetryable: false,
		},
		{
			name:          "403 forbidden non-retryable",
			status:        http.StatusForbidden,
			respBody:      "forbidden",
			wantErr:       true,
			wantRetryable: false,
		},
		{
			name:          "422 unprocessable non-retryable",
			status:        http.StatusUnprocessableEntity,
			respBody:      "schema mismatch",
			wantErr:       true,
			wantRetryable: false,
		},
		{
			name:          "408 timeout retryable",
			status:        http.StatusRequestTimeout,
			wantErr:       true,
			wantRetryable: true,
		},
		{
			name:           "429 with numeric retry-after",
			status:         http.StatusTooManyRequests,
			retryAfterHdr:  "120",
			respBody:       "rate limited",
			wantErr:        true,
			wantRetryable:  true,
			wantRetryAfter: 120 * time.Second,
		},
		{
			name:           "503 with HTTP-date retry-after",
			status:         http.StatusServiceUnavailable,
			retryAfterHdr:  now.Add(5 * time.Minute).UTC().Format(http.TimeFormat),
			respBody:       "maintenance",
			wantErr:        true,
			wantRetryable:  true,
			wantRetryAfter: 5 * time.Minute,
		},
		{
			name:           "429 retry-after capped at 4h",
			status:         http.StatusTooManyRequests,
			retryAfterHdr:  "86400",
			wantErr:        true,
			wantRetryable:  true,
			wantRetryAfter: 4 * time.Hour,
		},
		{
			name:          "502 bad gateway retryable",
			status:        http.StatusBadGateway,
			respBody:      strings.Repeat("x", 700),
			wantErr:       true,
			wantRetryable: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.retryAfterHdr != "" {
					w.Header().Set("Retry-After", tc.retryAfterHdr)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			defer srv.Close()

			cfg := ClientConfig{
				EndpointURL: srv.URL,
				SourceID:    "omb-status-test",
				AuthMode:    AuthModeNone,
				Timeout:     10 * time.Second,
			}

			res, err := Send(context.Background(), cfg, "evt-status", EventInstallReport, []byte(`{}`), now)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tc.wantErr)
			}
			if res.HTTPStatus != tc.status {
				t.Fatalf("HTTPStatus = %d, want %d", res.HTTPStatus, tc.status)
			}
			if res.Retryable != tc.wantRetryable {
				t.Fatalf("Retryable = %v, want %v", res.Retryable, tc.wantRetryable)
			}
			if res.RetryAfter != tc.wantRetryAfter {
				t.Fatalf("RetryAfter = %v, want %v", res.RetryAfter, tc.wantRetryAfter)
			}
			if len(res.ResponseSnippet) > MaxResponseSnippetBytes {
				t.Fatalf("ResponseSnippet length = %d, exceeds %d", len(res.ResponseSnippet), MaxResponseSnippetBytes)
			}
			if strings.ContainsAny(res.ResponseSnippet, "\x00\r\n") {
				t.Fatalf("ResponseSnippet contains control chars: %q", res.ResponseSnippet)
			}
		})
	}
}
