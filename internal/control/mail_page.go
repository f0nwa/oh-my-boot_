package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"omb/internal/boot"
	"omb/internal/mailclient"
)

// MailIntegrationView is rendered on /integrations.
type MailIntegrationView struct {
	Enabled         bool
	Mode            string
	Config          MailConfig
	HasEWSPassword  bool
	HasSMTPPassword bool
	Configured      bool
	ActiveTriggers  int
	TriggersSummary string
	Sent24h         int
	Errors24h       int
	LastTestAt      *time.Time
	LastTestOK      *bool
	LastTestDetail  string
}

func (s *Server) buildMailIntegrationView(ctx context.Context, lang string) MailIntegrationView {
	rec, cfg, sec, err := s.loadMailConfigAndSecrets(ctx)
	if err != nil {
		return MailIntegrationView{Mode: mailclient.ModeEWS, Config: defaultMailConfig()}
	}
	v := MailIntegrationView{
		Enabled:         rec.Enabled,
		Mode:            rec.Mode,
		Config:          cfg,
		HasEWSPassword:  sec.EWSPassword != "",
		HasSMTPPassword: sec.SMTPPassword != "",
		Configured:      mailclient.ValidateConfig(cfg.ToClientConfig(rec.Mode, sec)) == nil,
		LastTestAt:      rec.LastTestAt,
		LastTestOK:      rec.LastTestOK,
		LastTestDetail:  rec.LastTestDetail,
	}
	var tr []string
	if cfg.NotifyReports {
		v.ActiveTriggers++
		if cfg.ReportsAttentionOnly {
			tr = append(tr, translate(lang, "OMBReport (внимание)"))
		} else {
			tr = append(tr, translate(lang, "OMBReport (все)"))
		}
	}
	if cfg.NotifyIncidents {
		v.ActiveTriggers++
		tr = append(tr, translate(lang, "Инциденты"))
	}
	if cfg.NotifyDigest {
		v.ActiveTriggers++
		tr = append(tr, fmt.Sprintf(translate(lang, "Дайджест %02d:00"), cfg.DigestHour))
	}
	v.TriggersSummary = strings.Join(tr, " · ")

	if ms := s.mailConnectorStore(); ms != nil {
		if st, serr := ms.CountRecentMailDeliveries(ctx, time.Now().UTC().Add(-24*time.Hour)); serr == nil {
			v.Sent24h = st.Sent24h
			v.Errors24h = st.Errors24h
		}
	}
	return v
}

func parseMailForm(r *http.Request, prevSec MailSecrets) (string, MailConfig, MailSecrets) {
	mode := strings.TrimSpace(r.FormValue("mode"))
	switch mode {
	case mailclient.ModeEWS, mailclient.ModeSMTP, mailclient.ModeEWSSMTP:
	default:
		mode = mailclient.ModeEWS
	}
	port, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("smtp_port")))
	hour, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("digest_hour")))
	weekday, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("digest_weekday")))
	cfg := normalizeMailConfig(MailConfig{
		EWSURL:               strings.TrimSpace(r.FormValue("ews_url")),
		EWSAuth:              strings.TrimSpace(r.FormValue("ews_auth")),
		EWSUsername:          strings.TrimSpace(r.FormValue("ews_username")),
		EWSFrom:              strings.TrimSpace(r.FormValue("ews_from")),
		EWSSaveCopy:          r.FormValue("ews_save_copy") == "1",
		SMTPHost:             strings.TrimSpace(r.FormValue("smtp_host")),
		SMTPPort:             port,
		SMTPTLS:              strings.TrimSpace(r.FormValue("smtp_tls")),
		SMTPFrom:             strings.TrimSpace(r.FormValue("smtp_from")),
		SMTPUsername:         strings.TrimSpace(r.FormValue("smtp_username")),
		CAPEM:                strings.TrimSpace(r.FormValue("ca_pem")),
		PublicBaseURL:        strings.TrimRight(strings.TrimSpace(r.FormValue("public_base_url")), "/"),
		DefaultRecipients:    strings.TrimSpace(r.FormValue("default_recipients")),
		NotifyReports:        r.FormValue("notify_reports") == "1",
		ReportsAttentionOnly: r.FormValue("reports_attention_only") != "0",
		ReportsRecipients:    strings.TrimSpace(r.FormValue("reports_recipients")),
		NotifyIncidents:      r.FormValue("notify_incidents") == "1",
		IncidentsMinSeverity: strings.TrimSpace(r.FormValue("incidents_min_severity")),
		IncidentsRecipients:  strings.TrimSpace(r.FormValue("incidents_recipients")),
		NotifyDigest:         r.FormValue("notify_digest") == "1",
		DigestSchedule:       strings.TrimSpace(r.FormValue("digest_schedule")),
		DigestHour:           hour,
		DigestWeekday:        weekday,
		DigestRecipients:     strings.TrimSpace(r.FormValue("digest_recipients")),
	})
	sec := prevSec
	if pw := r.FormValue("ews_password"); pw != "" {
		sec.EWSPassword = pw
	}
	if pw := r.FormValue("smtp_password"); pw != "" {
		sec.SMTPPassword = pw
	}
	return mode, cfg, sec
}

func validateMailForm(mode string, cfg MailConfig, sec MailSecrets) error {
	if err := mailclient.ValidateConfig(cfg.ToClientConfig(mode, sec)); err != nil {
		return err
	}
	for _, pair := range []struct {
		name string
		val  string
	}{
		{"получатели по умолчанию", cfg.DefaultRecipients},
		{"получатели отчётов", cfg.ReportsRecipients},
		{"получатели инцидентов", cfg.IncidentsRecipients},
		{"получатели дайджеста", cfg.DigestRecipients},
	} {
		if strings.TrimSpace(pair.val) == "" {
			continue
		}
		if _, err := mailclient.ParseRecipients(pair.val); err != nil {
			return fmt.Errorf("%s: %w", pair.name, err)
		}
	}
	return nil
}

func (s *Server) integrationMailSave(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ms := s.mailConnectorStore()
	if ms == nil {
		http.Redirect(w, r, "/integrations?error="+url.QueryEscape("Хранилище почтового коннектора недоступно"), http.StatusSeeOther)
		return
	}
	_, _, prevSec, _ := s.loadMailConfigAndSecrets(r.Context())
	mode, cfg, sec := parseMailForm(r, prevSec)
	if err := validateMailForm(mode, cfg, sec); err != nil {
		http.Redirect(w, r, "/integrations?error="+url.QueryEscape("Ошибка в настройках почты: "+err.Error()), http.StatusSeeOther)
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		http.Redirect(w, r, "/integrations?error="+url.QueryEscape("Не удалось инициализировать ключ шифрования секретов"), http.StatusSeeOther)
		return
	}
	cfgRaw, err := json.Marshal(cfg)
	if err != nil {
		http.Redirect(w, r, "/integrations?error="+url.QueryEscape("Не удалось сериализовать настройки почты"), http.StatusSeeOther)
		return
	}
	secRaw, _ := json.Marshal(sec)
	secEnc, err := box.Encrypt(mailSecretsAAD, secRaw)
	if err != nil {
		http.Redirect(w, r, "/integrations?error="+url.QueryEscape("Не удалось зашифровать пароли почты"), http.StatusSeeOther)
		return
	}
	if err := ms.SaveMailConnector(r.Context(), mode, cfgRaw, secEnc); err != nil {
		http.Redirect(w, r, "/integrations?error="+url.QueryEscape("Не удалось сохранить настройки почты"), http.StatusSeeOther)
		return
	}
	enableNow := r.FormValue("enable_now") == "1"
	if enableNow {
		_ = ms.SetMailConnectorEnabled(r.Context(), true)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.mail.save", "ok", fmt.Sprintf("mode=%s enable_now=%v", mode, enableNow))
	msg := "Настройки почтового коннектора сохранены"
	if enableNow {
		msg = "Почтовый коннектор настроен и включён"
	}
	http.Redirect(w, r, "/integrations?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) integrationMailTest(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ms := s.mailConnectorStore()
	if ms == nil {
		writeJSONError(w, http.StatusInternalServerError, "Хранилище почтового коннектора недоступно")
		return
	}
	_, _, prevSec, _ := s.loadMailConfigAndSecrets(r.Context())
	mode, cfg, sec := parseMailForm(r, prevSec)
	if err := validateMailForm(mode, cfg, sec); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": err.Error()})
		return
	}
	testToRaw := strings.TrimSpace(r.FormValue("test_recipient"))
	if testToRaw == "" {
		testToRaw = cfg.DefaultRecipients
	}
	rcpts, err := mailclient.ParseRecipients(testToRaw)
	if err != nil || len(rcpts) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "Укажите корректный email для тестового письма"})
		return
	}
	now := time.Now()
	msg := BuildTestEmail(mode, cfg.PublicBaseURL, now)
	msg.To = rcpts

	res, sendErr := s.sendMail(r.Context(), cfg.ToClientConfig(mode, sec), msg)
	rec := MailDelivery{
		SentAt:       now.UTC(),
		Kind:         MailKindTest,
		Transport:    res.Transport,
		FallbackUsed: res.FallbackUsed,
		Recipients:   strings.Join(rcpts, ", "),
		Subject:      msg.Subject,
		Status:       "ok",
		TriggeredBy:  info.User.Username,
	}
	if sendErr != nil {
		rec.Status = "error"
		rec.ErrorDetail = sendErr.Error()
		_ = ms.RecordMailDelivery(r.Context(), rec)
		_ = ms.UpdateMailConnectorTest(r.Context(), false, sendErr.Error())
		_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.mail.test", "error", strings.Join(rcpts, ", "))
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": sendErr.Error()})
		return
	}
	detail := fmt.Sprintf("OK · %s · %d ms (%s)", strings.ToUpper(res.Transport), res.Duration.Milliseconds(), strings.Join(rcpts, ", "))
	if res.FallbackUsed {
		detail += " · fallback"
		rec.ErrorDetail = "fallback after EWS error: " + res.PrimaryError
	}
	_ = ms.RecordMailDelivery(r.Context(), rec)
	_ = ms.UpdateMailConnectorTest(r.Context(), true, detail)
	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.mail.test", "ok", detail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": detail})
}

func (s *Server) integrationMailToggle(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ms := s.mailConnectorStore()
	if ms == nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Хранилище почтового коннектора недоступно")
		return
	}
	if status, msg := s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:        "integrations.mail.toggle",
		KeycloakToken: "MAIL",
	}); status != 0 {
		writeIntegrationError(w, r, status, msg)
		return
	}
	enable := r.FormValue("enabled") == "1"
	if enable {
		rec, cfg, sec, err := s.loadMailConfigAndSecrets(r.Context())
		if err != nil || mailclient.ValidateConfig(cfg.ToClientConfig(rec.Mode, sec)) != nil {
			writeIntegrationError(w, r, http.StatusBadRequest, "Сначала сохраните корректные настройки EWS или SMTP")
			return
		}
	}
	if err := ms.SetMailConnectorEnabled(r.Context(), enable); err != nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось изменить состояние почтового коннектора")
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.mail.toggle", "ok", fmt.Sprintf("enabled=%v", enable))
	msg := "Почтовый коннектор отключён"
	if enable {
		msg = "Почтовый коннектор включён"
	}
	http.Redirect(w, r, "/integrations?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) integrationMailDeliveries(w http.ResponseWriter, r *http.Request) {
	ms := s.mailConnectorStore()
	if ms == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []MailDelivery{}})
		return
	}
	items, err := ms.ListMailDeliveries(r.Context(), 50)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Не удалось загрузить журнал доставки")
		return
	}
	if items == nil {
		items = []MailDelivery{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) machineMailReport(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ms := s.mailConnectorStore()
	if ms == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Почтовый коннектор недоступен")
		return
	}
	rec, cfg, sec, err := s.loadMailConfigAndSecrets(r.Context())
	if err != nil || !rec.Enabled {
		writeJSONError(w, http.StatusConflict, "Почтовый коннектор не включён")
		return
	}
	rawRef := strings.TrimSpace(r.PathValue("id"))
	var machine MachineInfo
	var found bool
	parsedID, _ := strconv.ParseInt(rawRef, 10, 64)
	normMAC, hasMAC := boot.NormalizeMAC(rawRef)
	type machineLister interface {
		Machines(context.Context) ([]MachineInfo, error)
	}
	if ml, ok := s.Store.(machineLister); ok {
		if list, lerr := ml.Machines(r.Context()); lerr == nil {
			for _, m := range list {
				if (parsedID > 0 && m.ID == parsedID) || (hasMAC && strings.EqualFold(m.MAC, normMAC)) {
					machine = m
					found = true
					break
				}
			}
		}
	}
	if !found {
		writeJSONError(w, http.StatusNotFound, "Машина не найдена")
		return
	}

	rcptsRaw := strings.TrimSpace(r.FormValue("recipients"))
	if rcptsRaw == "" {
		rcptsRaw = cfg.ReportsRecipients
		if rcptsRaw == "" {
			rcptsRaw = cfg.DefaultRecipients
		}
	}
	rcpts, rerr := mailclient.ParseRecipients(rcptsRaw)
	if rerr != nil || len(rcpts) == 0 {
		writeJSONError(w, http.StatusBadRequest, "Укажите корректный email получателя")
		return
	}

	reportID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("report_id")), 10, 64)
	if reportID <= 0 {
		reportID = machine.LastReportID
	}
	var rep *boot.InstallReportRecord
	if s.Boot != nil {
		if reportID > 0 {
			if fetched, ferr := s.Boot.InstallReportByID(r.Context(), machine.EffectiveKey(), reportID); ferr == nil {
				rep = fetched
			}
		}
		if rep == nil {
			if fetched, ferr := s.Boot.LatestInstallReport(r.Context(), machine.EffectiveKey()); ferr == nil {
				rep = fetched
				if rep != nil {
					reportID = rep.ID
				}
			}
		}
	}

	note := strings.TrimSpace(r.FormValue("note"))
	att := EvaluateMachineAttention(machine, s.machineAttentionPolicy(r.Context()), langRU)
	msg := BuildInstallReportEmail(machine, rep, att, cfg.PublicBaseURL, note)
	msg.To = rcpts

	now := time.Now()
	res, sendErr := s.sendMail(r.Context(), cfg.ToClientConfig(rec.Mode, sec), msg)
	d := MailDelivery{
		SentAt:       now.UTC(),
		Kind:         MailKindManualReport,
		Transport:    res.Transport,
		FallbackUsed: res.FallbackUsed,
		Recipients:   strings.Join(rcpts, ", "),
		Subject:      msg.Subject,
		Status:       "ok",
		MachineID:    machine.ID,
		ReportID:     reportID,
		TriggeredBy:  info.User.Username,
	}
	if sendErr != nil {
		d.Status = "error"
		d.ErrorDetail = sendErr.Error()
		_ = ms.RecordMailDelivery(r.Context(), d)
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.report.mail", "error", fmt.Sprintf("machine=%d to=%s", machine.ID, d.Recipients))
		writeJSONError(w, http.StatusBadGateway, "Не удалось отправить письмо: "+sendErr.Error())
		return
	}
	if res.FallbackUsed && res.PrimaryError != "" {
		d.ErrorDetail = "fallback after EWS error: " + res.PrimaryError
	}
	_ = ms.RecordMailDelivery(r.Context(), d)
	_ = s.Store.Audit(r.Context(), info.User.ID, "machine.report.mail", "ok", fmt.Sprintf("machine=%d report=%d to=%s via=%s", machine.ID, reportID, d.Recipients, res.Transport))
	detail := fmt.Sprintf("Отчёт отправлен (%s) через %s", d.Recipients, strings.ToUpper(res.Transport))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": detail})
}
