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

	"omb/internal/apiconnector"
	"omb/internal/boot"
)

// DeviceAPIIntegrationView is rendered on /integrations.
type DeviceAPIIntegrationView struct {
	Enabled             bool
	Config              DeviceAPIConfig
	HasAuthToken        bool
	HasHMACSecret       bool
	ActiveTriggers      int
	ModesSummary        string
	Sent24h             int
	Pending             int
	Errors24h           int
	FailedTotal         int
	LastTestAt          *time.Time
	LastTestOK          *bool
	LastTestDetail      string
	LastScheduledSyncAt *time.Time
}

func (s *Server) buildDeviceAPIIntegrationView(ctx context.Context, lang string) DeviceAPIIntegrationView {
	rec, cfg, sec, err := s.loadDeviceAPIConfigAndSecrets(ctx)
	if err != nil {
		return DeviceAPIIntegrationView{
			Config:       defaultDeviceAPIConfig(),
			ModesSummary: translate(lang, "Выключены"),
		}
	}
	v := DeviceAPIIntegrationView{
		Enabled:             rec.Enabled,
		Config:              cfg,
		HasAuthToken:        sec.AuthToken != "",
		HasHMACSecret:       sec.HMACSecret != "",
		LastTestAt:          rec.LastTestAt,
		LastTestOK:          rec.LastTestOK,
		LastTestDetail:      rec.LastTestDetail,
		LastScheduledSyncAt: rec.LastScheduledSyncAt,
	}

	var modes []string
	if cfg.SendOnReport {
		v.ActiveTriggers++
		modes = append(modes, translate(lang, "По OMBReport"))
	}
	if cfg.ScheduledEnabled {
		v.ActiveTriggers++
		modes = append(modes, fmt.Sprintf(translate(lang, "Расписание (раз в %d мин)"), cfg.ScheduledIntervalMinutes))
	}
	if len(modes) == 0 {
		v.ModesSummary = translate(lang, "Выключены")
	} else {
		v.ModesSummary = strings.Join(modes, " · ")
	}

	if ds := s.deviceAPIStore(); ds != nil {
		if st, serr := ds.CountDeviceAPIStats(ctx, time.Now().UTC().Add(-24*time.Hour)); serr == nil {
			v.Sent24h = st.Sent24h
			v.Pending = st.Pending
			v.Errors24h = st.Errors24h
			v.FailedTotal = st.FailedTotal
		}
	}
	return v
}

func (s *Server) deviceAPIEnabled(ctx context.Context) bool {
	rec, _, _, err := s.loadDeviceAPIConfigAndSecrets(ctx)
	return err == nil && rec.Enabled
}

func parseDeviceAPIFormBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "on", "true":
		return true
	default:
		return false
	}
}

func parseDeviceAPIForm(r *http.Request, prevCfg DeviceAPIConfig, prevSec DeviceAPISecrets) (DeviceAPIConfig, DeviceAPISecrets) {
	timeoutSec, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("timeout_seconds")))
	intervalMin, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("scheduled_interval_minutes")))

	sourceID := strings.TrimSpace(r.FormValue("source_id"))
	if sourceID == "" {
		sourceID = prevCfg.SourceID
	}

	cfg := DeviceAPIConfig{
		EndpointURL:              strings.TrimSpace(r.FormValue("endpoint_url")),
		SourceID:                 sourceID,
		SourceName:               strings.TrimSpace(r.FormValue("source_name")),
		PublicBaseURL:            strings.TrimRight(strings.TrimSpace(r.FormValue("public_base_url")), "/"),
		AuthMode:                 strings.TrimSpace(r.FormValue("auth_mode")),
		AuthHeaderName:           strings.TrimSpace(r.FormValue("auth_header_name")),
		CAPEM:                    strings.TrimSpace(r.FormValue("ca_pem")),
		TimeoutSeconds:           timeoutSec,
		SendOnReport:             parseDeviceAPIFormBool(r.FormValue("send_on_report")),
		ScheduledEnabled:         parseDeviceAPIFormBool(r.FormValue("scheduled_enabled")),
		ScheduledIntervalMinutes: intervalMin,
		ScheduledOnlyChanged:     parseDeviceAPIFormBool(r.FormValue("scheduled_only_changed")),
		IncludeDrivers:           parseDeviceAPIFormBool(r.FormValue("include_drivers")),
		IncludeLogs:              parseDeviceAPIFormBool(r.FormValue("include_logs")),
	}.Normalize()

	sec := prevSec
	if tok := r.FormValue("auth_token"); tok != "" {
		sec.AuthToken = tok
	}
	if hmacSec := r.FormValue("hmac_secret"); hmacSec != "" {
		sec.HMACSecret = hmacSec
	}
	return cfg, sec
}

func (s *Server) sendDeviceAPITest(ctx context.Context, cfg DeviceAPIConfig, sec DeviceAPISecrets) (apiconnector.SendResult, error) {
	appVersion := s.releaseInfo().Version
	clientCfg := cfg.ToClientConfig(sec, appVersion)
	if err := apiconnector.ValidateConfig(clientCfg); err != nil {
		return apiconnector.SendResult{}, err
	}
	now := time.Now()
	env := apiconnector.BuildTestEnvelope(apiconnector.SourceMeta{
		Type:    apiconnector.SourceServiceOMB,
		ID:      clientCfg.SourceID,
		Name:    clientCfg.SourceName,
		Version: appVersion,
	}, now)
	body, err := json.Marshal(env)
	if err != nil {
		return apiconnector.SendResult{}, err
	}
	return s.sendDeviceAPI(ctx, clientCfg, env.EventID, env.EventType, body, now)
}

func formatDeviceAPITestOK(res apiconnector.SendResult) string {
	statusText := strings.TrimSpace(http.StatusText(res.HTTPStatus))
	if statusText != "" {
		return fmt.Sprintf("HTTP %d %s · %d ms", res.HTTPStatus, statusText, res.Duration.Milliseconds())
	}
	return fmt.Sprintf("HTTP %d · %d ms", res.HTTPStatus, res.Duration.Milliseconds())
}

func (s *Server) integrationDeviceAPISave(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ds := s.deviceAPIStore()
	if ds == nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Хранилище API-коннектора недоступно")
		return
	}
	if status, msg := s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:        "integrations.device_api.save",
		KeycloakToken: "API",
	}); status != 0 {
		writeIntegrationError(w, r, status, msg)
		return
	}
	_, prevCfg, prevSec, _ := s.loadDeviceAPIConfigAndSecrets(r.Context())
	cfg, sec := parseDeviceAPIForm(r, prevCfg, prevSec)
	clientCfg := cfg.ToClientConfig(sec, s.releaseInfo().Version)
	if err := apiconnector.ValidateConfig(clientCfg); err != nil {
		writeIntegrationError(w, r, http.StatusBadRequest, "Ошибка в настройках API-коннектора: "+err.Error())
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось инициализировать ключ шифрования секретов")
		return
	}
	cfgRaw, err := json.Marshal(cfg)
	if err != nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось сериализовать настройки API-коннектора")
		return
	}
	secRaw, err := json.Marshal(sec)
	if err != nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось сериализовать секреты API-коннектора")
		return
	}
	secEnc, err := box.Encrypt(deviceAPISecretsAAD, secRaw)
	if err != nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось зашифровать секреты API-коннектора")
		return
	}
	if err := ds.SaveDeviceAPIConfig(r.Context(), cfgRaw, secEnc); err != nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось сохранить настройки API-коннектора")
		return
	}

	enableNow := r.FormValue("enable_now") == "1"
	if enableNow {
		res, testErr := s.sendDeviceAPITest(r.Context(), cfg, sec)
		if testErr != nil {
			_ = ds.UpdateDeviceAPITest(r.Context(), false, testErr.Error())
			_ = ds.SetDeviceAPIEnabled(r.Context(), false)
			_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.device_api.save", "error", "enable test failed")
			writeIntegrationError(w, r, http.StatusBadGateway, "Настройки сохранены, но включение отклонено: "+testErr.Error())
			return
		}
		_ = ds.UpdateDeviceAPITest(r.Context(), true, formatDeviceAPITestOK(res))
		if err := ds.SetDeviceAPIEnabled(r.Context(), true); err != nil {
			writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось включить API-коннектор")
			return
		}
		s.WakeDeviceAPIWorker()
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.device_api.save", "ok", fmt.Sprintf("endpoint=%s enable_now=%v", cfg.EndpointURL, enableNow))
	msg := "Настройки API-коннектора сохранены"
	if enableNow {
		msg = "API-коннектор настроен и включён"
	}
	http.Redirect(w, r, "/integrations?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) integrationDeviceAPITest(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ds := s.deviceAPIStore()
	if ds == nil {
		writeJSONError(w, http.StatusInternalServerError, "Хранилище API-коннектора недоступно")
		return
	}
	_, prevCfg, prevSec, _ := s.loadDeviceAPIConfigAndSecrets(r.Context())
	cfg, sec := parseDeviceAPIForm(r, prevCfg, prevSec)
	clientCfg := cfg.ToClientConfig(sec, s.releaseInfo().Version)
	if err := apiconnector.ValidateConfig(clientCfg); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"http_status": 0,
			"latency_ms":  int64(0),
			"detail":      err.Error(),
		})
		return
	}

	res, sendErr := s.sendDeviceAPITest(r.Context(), cfg, sec)
	latencyMS := res.Duration.Milliseconds()
	if sendErr != nil {
		_ = ds.UpdateDeviceAPITest(r.Context(), false, sendErr.Error())
		_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.device_api.test", "error", cfg.EndpointURL)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"http_status": res.HTTPStatus,
			"latency_ms":  latencyMS,
			"detail":      sendErr.Error(),
		})
		return
	}
	detail := formatDeviceAPITestOK(res)
	_ = ds.UpdateDeviceAPITest(r.Context(), true, detail)
	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.device_api.test", "ok", detail)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"http_status": res.HTTPStatus,
		"latency_ms":  latencyMS,
		"detail":      detail,
	})
}

func (s *Server) integrationDeviceAPIToggle(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ds := s.deviceAPIStore()
	if ds == nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Хранилище API-коннектора недоступно")
		return
	}
	if status, msg := s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:        "integrations.device_api.toggle",
		KeycloakToken: "API",
	}); status != 0 {
		writeIntegrationError(w, r, status, msg)
		return
	}
	enable := r.FormValue("enabled") == "1"
	if enable {
		_, cfg, sec, err := s.loadDeviceAPIConfigAndSecrets(r.Context())
		if err != nil {
			writeIntegrationError(w, r, http.StatusBadRequest, "Сначала настройте API-коннектор")
			return
		}
		if err := apiconnector.ValidateConfig(cfg.ToClientConfig(sec, s.releaseInfo().Version)); err != nil {
			writeIntegrationError(w, r, http.StatusBadRequest, "Сначала сохраните корректные настройки API-коннектора")
			return
		}
		res, testErr := s.sendDeviceAPITest(r.Context(), cfg, sec)
		if testErr != nil {
			_ = ds.UpdateDeviceAPITest(r.Context(), false, testErr.Error())
			writeIntegrationError(w, r, http.StatusBadGateway, "Проверка API-коннектора не пройдена: "+testErr.Error())
			return
		}
		_ = ds.UpdateDeviceAPITest(r.Context(), true, formatDeviceAPITestOK(res))
	}
	if err := ds.SetDeviceAPIEnabled(r.Context(), enable); err != nil {
		writeIntegrationError(w, r, http.StatusInternalServerError, "Не удалось изменить состояние API-коннектора")
		return
	}
	if enable {
		s.WakeDeviceAPIWorker()
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.device_api.toggle", "ok", fmt.Sprintf("enabled=%v", enable))
	msg := "API-коннектор отключён"
	if enable {
		msg = "API-коннектор включён"
	}
	http.Redirect(w, r, "/integrations?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) integrationDeviceAPISyncAll(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ds := s.deviceAPIStore()
	if ds == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Хранилище API-коннектора недоступно")
		return
	}
	rec, cfg, sec, err := s.loadDeviceAPIConfigAndSecrets(r.Context())
	if err != nil || !rec.Enabled {
		writeJSONError(w, http.StatusConflict, "API-коннектор не включён")
		return
	}
	appVersion := s.releaseInfo().Version
	if err := apiconnector.ValidateConfig(cfg.ToClientConfig(sec, appVersion)); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	type machineLister interface {
		Machines(context.Context) ([]MachineInfo, error)
	}
	ml, ok := s.Store.(machineLister)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Список машин недоступен")
		return
	}
	machines, err := ml.Machines(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Не удалось загрузить список машин")
		return
	}

	now := time.Now()
	attPolicy := s.machineAttentionPolicy(r.Context())
	queued := 0
	skipped := 0
	for _, m := range machines {
		if m.LastReportID <= 0 {
			skipped++
			continue
		}
		var rep *boot.InstallReportRecord
		if s.Boot != nil {
			if fetched, ferr := s.Boot.InstallReportByID(r.Context(), m.EffectiveKey(), m.LastReportID); ferr == nil {
				rep = fetched
			}
		}
		att := EvaluateMachineAttention(m, attPolicy, langRU)
		env := BuildDeviceEnvelope(cfg, appVersion, m, rep, att, apiconnector.EventManualSync, now)
		payload, jerr := json.Marshal(env)
		if jerr != nil {
			skipped++
			continue
		}
		_, inserted, qerr := ds.EnqueueDeviceAPIOutbox(r.Context(), DeviceAPIOutboxItem{
			EventID:      env.EventID,
			EventType:    env.EventType,
			MachineID:    m.ID,
			MachineLabel: machineOutboxLabel(m),
			ReportID:     m.LastReportID,
			PayloadHash:  apiconnector.ComputePayloadHash(env),
			PayloadJSON:  payload,
			Status:       DeviceAPIOutboxPending,
			NextRetryAt:  now.UTC(),
			TriggeredBy:  info.User.Username,
		})
		if qerr != nil || !inserted {
			skipped++
			continue
		}
		queued++
	}
	s.WakeDeviceAPIWorker()
	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.device_api.sync_all", "ok", fmt.Sprintf("queued=%d skipped=%d", queued, skipped))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"queued":  queued,
		"skipped": skipped,
	})
}

func (s *Server) integrationDeviceAPIRetry(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ds := s.deviceAPIStore()
	if ds == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Хранилище API-коннектора недоступно")
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Некорректный идентификатор записи")
		return
	}
	updated, err := ds.RetryFailedDeviceAPIOutbox(r.Context(), id, time.Now())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Не удалось поставить запись в повторную отправку")
		return
	}
	if !updated {
		writeJSONError(w, http.StatusNotFound, "Запись со статусом ошибки не найдена")
		return
	}
	s.WakeDeviceAPIWorker()
	_ = s.Store.Audit(r.Context(), info.User.ID, "integrations.device_api.retry", "ok", fmt.Sprintf("outbox_id=%d", id))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) integrationDeviceAPIDeliveries(w http.ResponseWriter, r *http.Request) {
	ds := s.deviceAPIStore()
	if ds == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []DeviceAPIOutboxItem{}})
		return
	}
	items, err := ds.ListRecentDeviceAPIOutbox(r.Context(), 50)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Не удалось загрузить журнал доставки")
		return
	}
	if items == nil {
		items = []DeviceAPIOutboxItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) machineSendDeviceAPI(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	ds := s.deviceAPIStore()
	if ds == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "API-коннектор недоступен")
		return
	}
	rec, cfg, sec, err := s.loadDeviceAPIConfigAndSecrets(r.Context())
	if err != nil || !rec.Enabled {
		writeJSONError(w, http.StatusConflict, "API-коннектор не включён")
		return
	}
	appVersion := s.releaseInfo().Version
	clientCfg := cfg.ToClientConfig(sec, appVersion)
	if err := apiconnector.ValidateConfig(clientCfg); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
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

	reportID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("report_id")), 10, 64)
	if reportID <= 0 {
		reportID = machine.LastReportID
	}
	if reportID <= 0 {
		writeJSONError(w, http.StatusConflict, "У машины нет отчёта OMBReport")
		return
	}

	var rep *boot.InstallReportRecord
	if s.Boot != nil {
		if fetched, ferr := s.Boot.InstallReportByID(r.Context(), machine.EffectiveKey(), reportID); ferr == nil {
			rep = fetched
		}
		if rep == nil {
			if fetched, ferr := s.Boot.LatestInstallReport(r.Context(), machine.EffectiveKey()); ferr == nil && fetched != nil {
				rep = fetched
				reportID = rep.ID
			}
		}
	}

	now := time.Now()
	att := EvaluateMachineAttention(machine, s.machineAttentionPolicy(r.Context()), langRU)
	env := BuildDeviceEnvelope(cfg, appVersion, machine, rep, att, apiconnector.EventManualSync, now)
	payload, err := json.Marshal(env)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Не удалось сериализовать снимок устройства")
		return
	}

	item := DeviceAPIOutboxItem{
		EventID:      env.EventID,
		EventType:    env.EventType,
		MachineID:    machine.ID,
		MachineLabel: machineOutboxLabel(machine),
		ReportID:     reportID,
		PayloadHash:  apiconnector.ComputePayloadHash(env),
		PayloadJSON:  payload,
		Status:       DeviceAPIOutboxPending,
		NextRetryAt:  now.UTC(),
		TriggeredBy:  info.User.Username,
	}
	outboxID, _, err := ds.EnqueueDeviceAPIOutbox(r.Context(), item)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Не удалось поставить отправку в очередь")
		return
	}
	item.ID = outboxID

	worker := s.deviceAPIWorker
	if worker == nil {
		worker = NewDeviceSyncWorker(s)
	}
	res, sendErr := worker.DeliverItem(r.Context(), ds, clientCfg, item, now)
	if sendErr != nil {
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.api.send", "error", fmt.Sprintf("machine=%d report=%d err=%s", machine.ID, reportID, sendErr.Error()))
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          false,
			"http_status": res.HTTPStatus,
			"detail":      sendErr.Error(),
			"queued":      res.Retryable,
		})
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "machine.api.send", "ok", fmt.Sprintf("machine=%d report=%d http=%d", machine.ID, reportID, res.HTTPStatus))
	detail := strings.TrimSpace(fmt.Sprintf("HTTP %d %s", res.HTTPStatus, http.StatusText(res.HTTPStatus)))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"http_status": res.HTTPStatus,
		"detail":      detail,
		"queued":      false,
	})
}
