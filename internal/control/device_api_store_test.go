package control

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"omb/internal/apiconnector"
)

func TestDeviceAPIConfigDefaultsAndNormalize(t *testing.T) {
	def := defaultDeviceAPIConfig()
	if def.SourceID == "" {
		t.Fatalf("expected non-empty default SourceID")
	}
	if def.AuthMode != apiconnector.AuthModeBearer {
		t.Fatalf("AuthMode = %q, want %q", def.AuthMode, apiconnector.AuthModeBearer)
	}
	if def.AuthHeaderName != apiconnector.DefaultAuthHeaderName {
		t.Fatalf("AuthHeaderName = %q, want %q", def.AuthHeaderName, apiconnector.DefaultAuthHeaderName)
	}
	if def.TimeoutSeconds != 15 {
		t.Fatalf("TimeoutSeconds = %d, want 15", def.TimeoutSeconds)
	}
	if !def.SendOnReport || def.ScheduledEnabled || def.ScheduledIntervalMinutes != 60 || !def.ScheduledOnlyChanged {
		t.Fatalf("unexpected default sync flags: %+v", def)
	}
	if def.IncludeDrivers || def.IncludeLogs {
		t.Fatalf("expected IncludeDrivers/IncludeLogs to default to false: %+v", def)
	}

	// Clamping and trimming in Normalize.
	cfg := DeviceAPIConfig{
		EndpointURL:              "  https://api.example.invalid/v1/devices  ",
		SourceID:                 "  OMB Lab #1 / MSK  ",
		SourceName:               "  OMB Lab  ",
		PublicBaseURL:            "  https://omb.example.invalid:8443/  ",
		AuthMode:                 "INVALID",
		AuthHeaderName:           "   ",
		CAPEM:                    "  -----BEGIN CERTIFICATE-----\n",
		TimeoutSeconds:           2,
		ScheduledIntervalMinutes: 5,
	}.Normalize()

	if cfg.EndpointURL != "https://api.example.invalid/v1/devices" {
		t.Fatalf("EndpointURL = %q", cfg.EndpointURL)
	}
	if cfg.SourceID != "omb-lab-1-msk" {
		t.Fatalf("SourceID = %q, want omb-lab-1-msk", cfg.SourceID)
	}
	if cfg.SourceName != "OMB Lab" {
		t.Fatalf("SourceName = %q", cfg.SourceName)
	}
	if cfg.PublicBaseURL != "https://omb.example.invalid:8443" {
		t.Fatalf("PublicBaseURL = %q", cfg.PublicBaseURL)
	}
	if cfg.AuthMode != apiconnector.AuthModeBearer {
		t.Fatalf("AuthMode = %q, want %q", cfg.AuthMode, apiconnector.AuthModeBearer)
	}
	if cfg.AuthHeaderName != apiconnector.DefaultAuthHeaderName {
		t.Fatalf("AuthHeaderName = %q", cfg.AuthHeaderName)
	}
	if cfg.TimeoutSeconds != 5 {
		t.Fatalf("TimeoutSeconds = %d, want 5", cfg.TimeoutSeconds)
	}
	if cfg.ScheduledIntervalMinutes != 15 {
		t.Fatalf("ScheduledIntervalMinutes = %d, want 15", cfg.ScheduledIntervalMinutes)
	}

	// Upper bounds clamping.
	upper := DeviceAPIConfig{
		AuthMode:                 "HEADER",
		AuthHeaderName:           " X-Custom-Key ",
		TimeoutSeconds:           999,
		ScheduledIntervalMinutes: 99999,
	}.Normalize()
	if upper.AuthMode != apiconnector.AuthModeHeader || upper.AuthHeaderName != "X-Custom-Key" {
		t.Fatalf("unexpected header auth normalization: %+v", upper)
	}
	if upper.TimeoutSeconds != 120 {
		t.Fatalf("TimeoutSeconds = %d, want 120", upper.TimeoutSeconds)
	}
	if upper.ScheduledIntervalMinutes != 10080 {
		t.Fatalf("ScheduledIntervalMinutes = %d, want 10080", upper.ScheduledIntervalMinutes)
	}
}

func TestDeviceAPISanitizeSourceID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "omb-server"},
		{"   ", "omb-server"},
		{"///---...", "omb-server"},
		{"OMB-Server.example.invalid", "omb-server.example.invalid"},
		{"  Lab_01 / Rack #2  ", "lab_01-rack-2"},
		{"---abc---def---", "abc-def"},
		{"кириллица", "omb-server"},
		{strings.Repeat("a", 80), strings.Repeat("a", 64)},
	}
	for _, tc := range cases {
		if got := sanitizeSourceID(tc.in); got != tc.want {
			t.Errorf("sanitizeSourceID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDeviceAPIConfigToClientConfig(t *testing.T) {
	cfg := DeviceAPIConfig{
		EndpointURL:    " https://192.0.2.10/ingest ",
		SourceID:       "OMB-Edge-01",
		SourceName:     "Edge 01",
		AuthMode:       apiconnector.AuthModeHeader,
		AuthHeaderName: "X-Device-Token",
		CAPEM:          "-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----",
		TimeoutSeconds: 30,
	}
	sec := DeviceAPISecrets{
		AuthToken:  "tok-secret-123",
		HMACSecret: "hmac-secret-456",
	}
	cc := cfg.ToClientConfig(sec, "0.2.26-dev.83")
	if cc.EndpointURL != "https://192.0.2.10/ingest" {
		t.Fatalf("EndpointURL = %q", cc.EndpointURL)
	}
	if cc.SourceID != "omb-edge-01" {
		t.Fatalf("SourceID = %q", cc.SourceID)
	}
	if cc.SourceName != "Edge 01" {
		t.Fatalf("SourceName = %q", cc.SourceName)
	}
	if cc.AppVersion != "0.2.26-dev.83" {
		t.Fatalf("AppVersion = %q", cc.AppVersion)
	}
	if cc.AuthMode != apiconnector.AuthModeHeader || cc.AuthHeaderName != "X-Device-Token" {
		t.Fatalf("unexpected auth config: %+v", cc)
	}
	if cc.AuthToken != "tok-secret-123" || cc.HMACSecret != "hmac-secret-456" {
		t.Fatalf("secrets not copied into ClientConfig")
	}
	if cc.Timeout != 30*time.Second {
		t.Fatalf("Timeout = %v, want 30s", cc.Timeout)
	}
}

func TestDeviceAPIStoreSecretsAndOutboxJSON(t *testing.T) {
	// SecretBox round-trip for DeviceAPISecrets with AAD "device_api".
	box, err := NewSecretBox(bytes.Repeat([]byte{0x3c}, 32))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	orig := DeviceAPISecrets{
		AuthToken:  "bearer-token-example",
		HMACSecret: "hmac-signing-key-example",
	}
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("Marshal secrets: %v", err)
	}
	enc, err := box.Encrypt(deviceAPISecretsAAD, raw)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if _, err := box.Decrypt("wrong-aad", enc); err == nil {
		t.Fatalf("expected decrypt with wrong AAD to fail")
	}
	plain, err := box.Decrypt(deviceAPISecretsAAD, enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	var decoded DeviceAPISecrets
	if err := json.Unmarshal(plain, &decoded); err != nil || decoded != orig {
		t.Fatalf("decoded secrets mismatch: %+v err=%v", decoded, err)
	}

	// Ensure DeviceAPIConfig unmarshaling onto defaults preserves explicit false booleans.
	savedCfg := DeviceAPIConfig{
		EndpointURL:          "https://api.example.invalid/ingest",
		SourceID:             "omb-lab",
		SendOnReport:         false,
		ScheduledOnlyChanged: false,
	}
	cfgBytes, err := json.Marshal(savedCfg)
	if err != nil {
		t.Fatalf("Marshal DeviceAPIConfig: %v", err)
	}
	loaded := defaultDeviceAPIConfig()
	if err := json.Unmarshal(cfgBytes, &loaded); err != nil {
		t.Fatalf("Unmarshal DeviceAPIConfig: %v", err)
	}
	if loaded.SendOnReport || loaded.ScheduledOnlyChanged {
		t.Fatalf("explicit false booleans were overwritten by defaults: %+v", loaded)
	}

	// Ensure PayloadJSON is omitted from JSON serialization of DeviceAPIOutboxItem.
	item := DeviceAPIOutboxItem{
		ID:           42,
		CreatedAt:    time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC),
		UpdatedAt:    time.Date(2026, 12, 22, 18, 1, 0, 0, time.UTC),
		EventID:      "omb:omb-lab:report:148",
		EventType:    apiconnector.EventInstallReport,
		MachineID:    7,
		MachineLabel: "WS-007",
		ReportID:     148,
		PayloadHash:  "sha256:abc",
		PayloadJSON:  []byte(`{"secret_payload_marker":"must-not-appear"}`),
		Status:       DeviceAPIOutboxPending,
		Attempts:     1,
		NextRetryAt:  time.Date(2026, 12, 22, 18, 2, 0, 0, time.UTC),
		HTTPStatus:   503,
		LastError:    "HTTP 503 Service Unavailable",
		TriggeredBy:  "worker",
	}
	outJSON, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("Marshal DeviceAPIOutboxItem: %v", err)
	}
	s := string(outJSON)
	if strings.Contains(s, "payload_json") || strings.Contains(s, "secret_payload_marker") {
		t.Fatalf("PayloadJSON leaked into outbox JSON: %s", s)
	}
	if !strings.Contains(s, `"event_id":"omb:omb-lab:report:148"`) {
		t.Fatalf("expected event_id in JSON: %s", s)
	}
}
