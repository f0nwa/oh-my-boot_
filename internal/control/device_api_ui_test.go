package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"omb/internal/apiconnector"
	"omb/internal/boot"
)

func TestDeviceAPIIntegrationsHTTPCycleAndRender(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x44}, 32))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	base := machinesFixture()
	base.user = User{
		ID:       1,
		Username: "admin",
		Role:     "admin",
		Enabled:  true,
		Language: langRU,
	}
	t0 := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	base.machines = map[string]MachineInfo{
		"a4:bb:6d:18:42:9c": {
			ID:           42,
			MachineKey:   "mac:a4:bb:6d:18:42:9c",
			MAC:          "a4:bb:6d:18:42:9c",
			Name:         "ws-api-01",
			OSHostname:   "WS-API-01",
			LastReportID: 77,
			LastReportOS: "windows",
			LastReportAt: &t0,
			Hardware:     sampleTestHardware(),
		},
	}
	st := &fakeDeviceAPIStore{bookStore: base, maxRepID: 77}

	var sentEvents []string
	srv := &Server{
		Store:   st,
		Secrets: box,
		DeviceAPISendFunc: func(_ context.Context, cfg apiconnector.ClientConfig, eventID, eventType string, body []byte, _ time.Time) (apiconnector.SendResult, error) {
			sentEvents = append(sentEvents, eventType)
			return apiconnector.SendResult{
				HTTPStatus: http.StatusOK,
				Duration:   15 * time.Millisecond,
			}, nil
		},
	}

	csrf := CSRFToken("tok")

	// 1. Save + enable device API connector with admin password confirmation.
	form := url.Values{
		"csrf":                       {csrf},
		"endpoint_url":               {"https://inventory.example.invalid/api/v1/devices/ingest"},
		"source_id":                  {"omb-lab-01"},
		"source_name":                {"OMB Lab 01"},
		"public_base_url":            {"https://omb.example.invalid:8443"},
		"timeout_seconds":            {"15"},
		"auth_mode":                  {apiconnector.AuthModeBearer},
		"auth_token":                 {"secret-token-123"},
		"hmac_secret":                {"hmac-secret-456"},
		"send_on_report":             {"1"},
		"scheduled_enabled":          {"1"},
		"scheduled_interval_minutes": {"60"},
		"scheduled_only_changed":     {"1"},
		"include_drivers":            {"1"},
		"enable_now":                 {"1"},
		"admin_password":             {testAdminConfirmPassword},
	}
	reqSave := httptest.NewRequest(http.MethodPost, "/integrations/device-api/save", strings.NewReader(form.Encode()))
	reqSave.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSave.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resSave := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resSave, reqSave)
	if resSave.Code != http.StatusSeeOther || !strings.Contains(resSave.Header().Get("Location"), "message=") {
		t.Fatalf("POST /integrations/device-api/save status=%d loc=%q body=%s", resSave.Code, resSave.Header().Get("Location"), resSave.Body.String())
	}
	if !st.rec.Enabled {
		t.Fatal("expected device API connector enabled after enable_now=1")
	}

	// 2. Test endpoint.
	reqTest := httptest.NewRequest(http.MethodPost, "/integrations/device-api/test", strings.NewReader(form.Encode()))
	reqTest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqTest.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resTest := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resTest, reqTest)
	if resTest.Code != http.StatusOK || !strings.Contains(resTest.Body.String(), `"ok":true`) {
		t.Fatalf("POST /integrations/device-api/test status=%d body=%s", resTest.Code, resTest.Body.String())
	}

	// 3. Sync-all endpoint.
	reqSync := httptest.NewRequest(http.MethodPost, "/integrations/device-api/sync-all", nil)
	reqSync.Header.Set("X-CSRF-Token", csrf)
	reqSync.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resSync := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resSync, reqSync)
	if resSync.Code != http.StatusOK {
		t.Fatalf("POST /integrations/device-api/sync-all status=%d body=%s", resSync.Code, resSync.Body.String())
	}
	var syncPayload struct {
		OK      bool `json:"ok"`
		Queued  int  `json:"queued"`
		Skipped int  `json:"skipped"`
	}
	if err := json.Unmarshal(resSync.Body.Bytes(), &syncPayload); err != nil || !syncPayload.OK || syncPayload.Queued != 1 {
		t.Fatalf("unexpected sync-all response: %s err=%v", resSync.Body.String(), err)
	}

	// 4. Deliveries JSON endpoint.
	reqDel := httptest.NewRequest(http.MethodGet, "/integrations/device-api/deliveries", nil)
	reqDel.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resDel := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resDel, reqDel)
	if resDel.Code != http.StatusOK {
		t.Fatalf("GET /integrations/device-api/deliveries status=%d", resDel.Code)
	}
	var delPayload struct {
		Items []DeviceAPIOutboxItem `json:"items"`
	}
	if err := json.Unmarshal(resDel.Body.Bytes(), &delPayload); err != nil || len(delPayload.Items) != 1 {
		t.Fatalf("unexpected deliveries response: %s err=%v", resDel.Body.String(), err)
	}

	// 5. Mark outbox item failed and retry it via HTTP.
	failedID := delPayload.Items[0].ID
	if err := st.MarkDeviceAPIOutboxFailed(context.Background(), failedID, 5, http.StatusBadGateway, "HTTP 502"); err != nil {
		t.Fatalf("MarkDeviceAPIOutboxFailed: %v", err)
	}
	reqRetry := httptest.NewRequest(http.MethodPost, "/integrations/device-api/outbox/1/retry", nil)
	reqRetry.Header.Set("X-CSRF-Token", csrf)
	reqRetry.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resRetry := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resRetry, reqRetry)
	if resRetry.Code != http.StatusOK || !strings.Contains(resRetry.Body.String(), `"ok":true`) {
		t.Fatalf("POST /integrations/device-api/outbox/1/retry status=%d body=%s", resRetry.Code, resRetry.Body.String())
	}
	if st.outbox[0].Status != DeviceAPIOutboxPending {
		t.Fatalf("expected outbox status pending after retry, got %q", st.outbox[0].Status)
	}

	// 6. Manual send from machine card (admin succeeds).
	mForm := url.Values{"report_id": {"77"}}
	reqSend := httptest.NewRequest(http.MethodPost, "/events/machines/42/send-api", strings.NewReader(mForm.Encode()))
	reqSend.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSend.Header.Set("X-CSRF-Token", csrf)
	reqSend.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resSend := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resSend, reqSend)
	if resSend.Code != http.StatusOK || !strings.Contains(resSend.Body.String(), `"ok":true`) {
		t.Fatalf("POST /events/machines/42/send-api status=%d body=%s", resSend.Code, resSend.Body.String())
	}

	// 7. Manual send from machine card (observer gets 403).
	base.user.Role = "observer"
	reqObs := httptest.NewRequest(http.MethodPost, "/events/machines/42/send-api", strings.NewReader(mForm.Encode()))
	reqObs.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqObs.Header.Set("X-CSRF-Token", csrf)
	reqObs.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resObs := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resObs, reqObs)
	if resObs.Code != http.StatusForbidden {
		t.Fatalf("observer POST /events/machines/42/send-api status=%d, want 403", resObs.Code)
	}
	base.user.Role = "admin"

	// 8. Render /integrations in RU and EN.
	reqRU := httptest.NewRequest(http.MethodGet, "/integrations", nil)
	reqRU.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resRU := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resRU, reqRU)
	if resRU.Code != http.StatusOK {
		t.Fatalf("GET /integrations RU status=%d", resRU.Code)
	}
	bodyRU := resRU.Body.String()
	for _, want := range []string{
		"API-коннектор устройств",
		"device-api-config-dialog",
		`data-device-api-dtab="conn"`,
		`data-device-api-dtab="sync"`,
		`data-device-api-dtab="log"`,
		"device-api-card-sync-btn",
		"https://inventory.example.invalid/api/v1/devices/ingest",
	} {
		if !strings.Contains(bodyRU, want) {
			t.Errorf("GET /integrations RU missing %q", want)
		}
	}

	base.user.Language = langEN
	reqEN := httptest.NewRequest(http.MethodGet, "/integrations", nil)
	reqEN.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resEN := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resEN, reqEN)
	if resEN.Code != http.StatusOK {
		t.Fatalf("GET /integrations EN status=%d", resEN.Code)
	}
	if match := cyrillic.FindString(resEN.Body.String()); match != "" {
		t.Fatalf("unexpected Russian text %q in English /integrations page", match)
	}
}

func TestDeviceAPIMachinePageButtonVisibility(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	makeData := func(role string, apiEnabled bool, lang string) pageData {
		return pageData{
			Lang: lang,
			Info: requestContext{
				User: User{ID: 1, Username: "u1", Role: role, Enabled: true, Language: lang},
				CSRF: "csrf-tok",
				Path: "/events/machines/42",
			},
			MACFilter:        "a4:bb:6d:18:42:9c",
			DeviceAPIEnabled: apiEnabled,
			Machine: &machineCard{
				ID:           42,
				Known:        true,
				MAC:          "a4:bb:6d:18:42:9c",
				Name:         "ws-api-01",
				LastReportOS: "windows",
				LastReportAt: &t0,
			},
			MachineInstallReport: &boot.InstallReportRecord{
				ID:        77,
				MAC:       "a4:bb:6d:18:42:9c",
				Hostname:  "WS-API-01",
				OSKind:    "windows",
				CreatedAt: t0,
			},
		}
	}

	// Admin with DeviceAPIEnabled=true sees the button.
	resAdmin := httptest.NewRecorder()
	render(resAdmin, "machine", makeData("admin", true, langRU))
	if resAdmin.Code != http.StatusOK || !strings.Contains(resAdmin.Body.String(), `id="machine-api-send-btn"`) {
		t.Fatalf("admin with DeviceAPIEnabled=true should see machine-api-send-btn (code=%d)", resAdmin.Code)
	}

	// Operator with DeviceAPIEnabled=true sees the button (and EN has no Russian text).
	resOpEN := httptest.NewRecorder()
	render(resOpEN, "machine", makeData("operator", true, langEN))
	if resOpEN.Code != http.StatusOK || !strings.Contains(resOpEN.Body.String(), `id="machine-api-send-btn"`) {
		t.Fatalf("operator with DeviceAPIEnabled=true should see machine-api-send-btn (code=%d)", resOpEN.Code)
	}
	if match := cyrillic.FindString(resOpEN.Body.String()); match != "" {
		t.Fatalf("unexpected Russian text %q in English machine page with DeviceAPIEnabled=true", match)
	}

	// Admin with DeviceAPIEnabled=false does NOT see the button.
	resOff := httptest.NewRecorder()
	render(resOff, "machine", makeData("admin", false, langRU))
	if resOff.Code != http.StatusOK || strings.Contains(resOff.Body.String(), `id="machine-api-send-btn"`) {
		t.Fatalf("DeviceAPIEnabled=false must hide machine-api-send-btn (code=%d)", resOff.Code)
	}

	// Observer with DeviceAPIEnabled=true does NOT see the button.
	resObs := httptest.NewRecorder()
	render(resObs, "machine", makeData("observer", true, langRU))
	if resObs.Code != http.StatusOK || strings.Contains(resObs.Body.String(), `id="machine-api-send-btn"`) {
		t.Fatalf("observer must not see machine-api-send-btn (code=%d)", resObs.Code)
	}
}
