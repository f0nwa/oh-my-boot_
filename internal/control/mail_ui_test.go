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

	"omb/internal/mailclient"
)

func TestIntegrationsMailSaveTestDeliveriesAndMachineManualSend(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x33}, 32))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	base := machinesFixture()
	base.user = User{ID: 1, Username: "admin", Role: "admin", Enabled: true, Language: langRU}
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	base.machines = map[string]MachineInfo{
		"a4:bb:6d:18:42:9c": {
			ID:           42,
			MachineKey:   "mac:a4:bb:6d:18:42:9c",
			MAC:          "a4:bb:6d:18:42:9c",
			Name:         "ws-mail-01",
			LastReportID: 77,
			LastReportOS: "windows",
			LastReportAt: &t0,
			Hardware:     sampleTestHardware(),
		},
	}
	st := &fakeMailStore{bookStore: base}

	var sent []mailclient.Message
	srv := &Server{
		Store:   st,
		Secrets: box,
		MailSendFunc: func(_ context.Context, _ mailclient.Config, msg mailclient.Message) (mailclient.SendResult, error) {
			sent = append(sent, msg)
			return mailclient.SendResult{Transport: mailclient.ModeEWS, Duration: 12 * time.Millisecond}, nil
		},
	}

	csrf := CSRFToken("tok")
	// 1. Save + enable mail connector.
	form := url.Values{
		"csrf":                  {csrf},
		"mode":                  {mailclient.ModeEWS},
		"ews_url":               {"https://mail.example.invalid/EWS/Exchange.asmx"},
		"ews_auth":              {mailclient.EWSAuthNTLM},
		"ews_username":          {`EXAMPLE\svc-omb`},
		"ews_password":          {"secret123"},
		"default_recipients":    {"ops@example.invalid"},
		"notify_reports":        {"1"},
		"reports_attention_only": {"1"},
		"enable_now":            {"1"},
	}
	reqSave := httptest.NewRequest(http.MethodPost, "/integrations/mail/save", strings.NewReader(form.Encode()))
	reqSave.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSave.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resSave := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resSave, reqSave)
	if resSave.Code != http.StatusSeeOther || !strings.Contains(resSave.Header().Get("Location"), "message=") {
		t.Fatalf("POST /integrations/mail/save status=%d loc=%q", resSave.Code, resSave.Header().Get("Location"))
	}
	if !st.rec.Enabled {
		t.Fatal("expected mail connector enabled after enable_now=1")
	}

	// 2. Test email endpoint.
	form.Set("test_recipient", "admin@example.invalid")
	reqTest := httptest.NewRequest(http.MethodPost, "/integrations/mail/test", strings.NewReader(form.Encode()))
	reqTest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqTest.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resTest := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resTest, reqTest)
	if resTest.Code != http.StatusOK || !strings.Contains(resTest.Body.String(), `"ok":true`) {
		t.Fatalf("POST /integrations/mail/test status=%d body=%s", resTest.Code, resTest.Body.String())
	}

	// 3. Deliveries JSON endpoint.
	reqDel := httptest.NewRequest(http.MethodGet, "/integrations/mail/deliveries", nil)
	reqDel.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resDel := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resDel, reqDel)
	if resDel.Code != http.StatusOK {
		t.Fatalf("GET /integrations/mail/deliveries status=%d", resDel.Code)
	}
	var delPayload struct {
		Items []MailDelivery `json:"items"`
	}
	if err := json.Unmarshal(resDel.Body.Bytes(), &delPayload); err != nil || len(delPayload.Items) != 1 {
		t.Fatalf("unexpected deliveries: %s err=%v", resDel.Body.String(), err)
	}

	// 4. Manual report send from machine card.
	mForm := url.Values{
		"csrf":       {csrf},
		"report_id":  {"77"},
		"recipients": {"helpdesk@example.invalid"},
		"note":       {"Проверьте драйвер"},
	}
	reqSend := httptest.NewRequest(http.MethodPost, "/events/machines/42/mail-report", strings.NewReader(mForm.Encode()))
	reqSend.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSend.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resSend := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resSend, reqSend)
	if resSend.Code != http.StatusOK || !strings.Contains(resSend.Body.String(), `"ok":true`) {
		t.Fatalf("POST /events/machines/42/mail-report status=%d body=%s", resSend.Code, resSend.Body.String())
	}
	if len(sent) != 2 || !strings.Contains(sent[1].HTMLBody, "Проверьте драйвер") {
		t.Fatalf("expected manual report email with note, got %+v", sent)
	}

	// 5. Render /integrations in RU and EN.
	reqPage := httptest.NewRequest(http.MethodGet, "/integrations", nil)
	reqPage.AddCookie(&http.Cookie{Name: "omb_session", Value: "tok"})
	resPage := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resPage, reqPage)
	if resPage.Code != http.StatusOK || !strings.Contains(resPage.Body.String(), "mail-config-dialog") {
		t.Fatalf("GET /integrations status=%d", resPage.Code)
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
