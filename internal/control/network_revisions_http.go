package control

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"omb/internal/network"
)

type networkCompareRowJSON struct {
	Label   string `json:"label"`
	Current string `json:"current"`
	Target  string `json:"target"`
	Changed bool   `json:"changed"`
	Mono    bool   `json:"mono,omitempty"`
}

type networkRevisionItemJSON struct {
	Version             int64                   `json:"version"`
	Current             bool                    `json:"current"`
	Virtual             bool                    `json:"virtual,omitempty"`
	Kind                string                  `json:"kind"`
	RestoredFromVersion int64                   `json:"restored_from_version,omitempty"`
	AppliedAtDisplay    string                  `json:"applied_at_display"`
	ActorName           string                  `json:"actor_name"`
	Summary             string                  `json:"summary"`
	DiffCount           int                     `json:"diff_count"`
	Rows                []networkCompareRowJSON `json:"rows"`
}

func formatNetAccess(lang string, c network.Config) string {
	switch c.EffectiveClientAccess() {
	case "any":
		return translate(lang, "Любые подсети (без ограничения по IP)")
	case "subnets":
		if len(c.AllowedClientSubnets) > 0 {
			return translate(lang, "Подсеть PXE + доп.: ") + strings.Join(c.AllowedClientSubnets, ", ")
		}
		return translate(lang, "Подсеть PXE + дополнительные подсети (CIDR)")
	default:
		return translate(lang, "Только подсеть PXE")
	}
}

func formatNetDriver(lang string, c network.Config) string {
	if c.DefaultDriver == "snp" {
		return translate(lang, "прошивки (snponly)")
	}
	return "iPXE"
}

func formatNetNAT(lang string, c network.Config) string {
	if c.NATEnabled {
		return c.Interface + " → " + c.NATInterface
	}
	return translate(lang, "Выключен")
}

func formatNetAfterServer(lang string, c network.Config) string {
	mode := c.EffectiveAfterInstallServerMode()
	var base string
	switch mode {
	case "menu":
		base = translate(lang, "Показывать меню")
	case "disk":
		base = translate(lang, "Сразу диск")
	default:
		base = fmt.Sprintf("%s (%d %s)", translate(lang, "Пауза, затем диск"), c.EffectiveAfterInstallPause(), translate(lang, "с"))
	}
	return fmt.Sprintf("%s, %s %d %s", base, translate(lang, "окно"), c.EffectiveAfterInstallLocalBootWindow(), translate(lang, "мин"))
}

func formatNetBool(lang string, b bool) string {
	if b {
		return translate(lang, "Включено")
	}
	return translate(lang, "Выключено")
}

func buildNetworkCompareRows(lang string, cur, tgt network.Config) ([]networkCompareRowJSON, int) {
	curPool := "—"
	if cur.Mode == "full" {
		curPool = cur.DHCPStart + "–" + cur.DHCPEnd
	}
	tgtPool := "—"
	if tgt.Mode == "full" {
		tgtPool = tgt.DHCPStart + "–" + tgt.DHCPEnd
	}
	curGW := cur.EffectiveDHCPGateway()
	if curGW == "" {
		curGW = translate(lang, "Не выдаётся")
	}
	tgtGW := tgt.EffectiveDHCPGateway()
	if tgtGW == "" {
		tgtGW = translate(lang, "Не выдаётся")
	}
	curDNS := strings.Join(cur.DHCPDNS, ", ")
	if curDNS == "" {
		curDNS = translate(lang, "Не выдаётся")
	}
	tgtDNS := strings.Join(tgt.DHCPDNS, ", ")
	if tgtDNS == "" {
		tgtDNS = translate(lang, "Не выдаётся")
	}

	rows := []networkCompareRowJSON{
		{Label: translate(lang, "Режим"), Current: cur.Mode, Target: tgt.Mode, Changed: cur.Mode != tgt.Mode, Mono: true},
		{Label: translate(lang, "Интерфейс PXE"), Current: cur.Interface, Target: tgt.Interface, Changed: cur.Interface != tgt.Interface, Mono: true},
		{Label: translate(lang, "IP сервера"), Current: cur.ServerIP, Target: tgt.ServerIP, Changed: cur.ServerIP != tgt.ServerIP, Mono: true},
		{Label: translate(lang, "Подсеть CIDR"), Current: cur.Subnet, Target: tgt.Subnet, Changed: cur.Subnet != tgt.Subnet, Mono: true},
		{Label: translate(lang, "Пул"), Current: curPool, Target: tgtPool, Changed: curPool != tgtPool, Mono: true},
		{Label: translate(lang, "Шлюз для клиентов (DHCP option 3)"), Current: curGW, Target: tgtGW, Changed: curGW != tgtGW, Mono: true},
		{Label: translate(lang, "DNS-серверы (DHCP option 6)"), Current: curDNS, Target: tgtDNS, Changed: curDNS != tgtDNS, Mono: true},
		{Label: translate(lang, "Выход через NAT"), Current: formatNetNAT(lang, cur), Target: formatNetNAT(lang, tgt), Changed: cur.NATEnabled != tgt.NATEnabled || cur.NATInterface != tgt.NATInterface, Mono: true},
		{Label: translate(lang, "Доступ PXE-клиентов"), Current: formatNetAccess(lang, cur), Target: formatNetAccess(lang, tgt), Changed: formatNetAccess("ru", cur) != formatNetAccess("ru", tgt)},
		{Label: translate(lang, "Драйвер UEFI по умолчанию"), Current: formatNetDriver(lang, cur), Target: formatNetDriver(lang, tgt), Changed: cur.DefaultDriver != tgt.DefaultDriver},
		{Label: translate(lang, "Лимит ожидания сети WinPE"), Current: fmt.Sprintf("%d / %d %s", cur.EffectiveWinPETimeout(), cur.EffectiveWinPERetry(), translate(lang, "с")), Target: fmt.Sprintf("%d / %d %s", tgt.EffectiveWinPETimeout(), tgt.EffectiveWinPERetry(), translate(lang, "с")), Changed: cur.EffectiveWinPETimeout() != tgt.EffectiveWinPETimeout() || cur.EffectiveWinPERetry() != tgt.EffectiveWinPERetry(), Mono: true},
		{Label: translate(lang, "После установки (сервер)"), Current: formatNetAfterServer(lang, cur), Target: formatNetAfterServer(lang, tgt), Changed: formatNetAfterServer("ru", cur) != formatNetAfterServer("ru", tgt)},
		{Label: translate(lang, "Клиент: ставить диск первым в порядке загрузки UEFI"), Current: formatNetBool(lang, cur.AfterInstallClientUEFIFirst), Target: formatNetBool(lang, tgt.AfterInstallClientUEFIFirst), Changed: cur.AfterInstallClientUEFIFirst != tgt.AfterInstallClientUEFIFirst},
		{Label: translate(lang, "Отправлять автоматический отчёт при первом запуске ОС"), Current: formatNetBool(lang, cur.EffectiveAfterInstallReportEnabled()), Target: formatNetBool(lang, tgt.EffectiveAfterInstallReportEnabled()), Changed: cur.EffectiveAfterInstallReportEnabled() != tgt.EffectiveAfterInstallReportEnabled()},
	}
	diffCount := 0
	for _, row := range rows {
		if row.Changed {
			diffCount++
		}
	}
	return rows, diffCount
}

func summarizeNetworkConfigDiff(prev, next network.Config) string {
	rows, _ := buildNetworkCompareRows("ru", prev, next)
	var changed []string
	for _, r := range rows {
		if r.Changed {
			changed = append(changed, r.Label)
		}
	}
	if len(changed) == 0 {
		return fmt.Sprintf("%s · %s · %s", next.Mode, next.Interface, next.Subnet)
	}
	if len(changed) > 3 {
		return fmt.Sprintf("%s (+%d)", strings.Join(changed[:3], ", "), len(changed)-3)
	}
	return strings.Join(changed, ", ")
}

func (s *Server) recordNetworkRevisionAfterApply(ctx context.Context, actorID int64, prevCfg *network.Config, newCfg network.Config, restoredFrom int64) {
	ns, ok := s.networkRevisionStore()
	if !ok {
		return
	}
	existing, err := ns.ListNetworkRevisions(ctx, 1)
	if err == nil && len(existing) == 0 && prevCfg != nil && prevCfg.Interface != "" {
		_, _ = ns.RecordNetworkRevision(ctx, NetworkConfigRevision{
			Kind:    NetworkRevApplied,
			Summary: fmt.Sprintf("%s · %s · %s", prevCfg.Mode, prevCfg.Interface, prevCfg.Subnet),
			Config:  *prevCfg,
		})
	}
	kind := NetworkRevApplied
	summary := fmt.Sprintf("%s · %s · %s", newCfg.Mode, newCfg.Interface, newCfg.Subnet)
	if prevCfg != nil && prevCfg.Interface != "" {
		summary = summarizeNetworkConfigDiff(*prevCfg, newCfg)
	}
	if restoredFrom > 0 {
		kind = NetworkRevRestored
	}
	_, _ = ns.RecordNetworkRevision(ctx, NetworkConfigRevision{
		ActorID:             actorID,
		Kind:                kind,
		RestoredFromVersion: restoredFrom,
		Summary:             summary,
		Config:              newCfg,
	})
}

func (s *Server) networkRevisionsList(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	if s.Agent == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Network Agent недоступен")})
		return
	}
	curCfg, err := s.Agent.Config(r.Context())
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Активная конфигурация недоступна.")})
		return
	}
	var revs []NetworkConfigRevision
	if ns, ok := s.networkRevisionStore(); ok {
		revs, err = ns.ListNetworkRevisions(r.Context(), NetworkRevisionMaxKeep)
		if err != nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Не удалось загрузить историю настроек сети")})
			return
		}
	}

	items := make([]networkRevisionItemJSON, 0, len(revs)+1)
	if len(revs) == 0 {
		rows, dc := buildNetworkCompareRows(lang, curCfg, curCfg)
		items = append(items, networkRevisionItemJSON{
			Version:   1,
			Current:   true,
			Virtual:   true,
			Kind:      NetworkRevApplied,
			Summary:   fmt.Sprintf("%s · %s · %s", curCfg.Mode, curCfg.Interface, curCfg.Subnet),
			DiffCount: dc,
			Rows:      rows,
		})
	} else {
		for i, rev := range revs {
			_, disp := formatScriptRevTime(rev.AppliedAt)
			rows, dc := buildNetworkCompareRows(lang, curCfg, rev.Config)
			items = append(items, networkRevisionItemJSON{
				Version:             rev.Version,
				Current:             i == 0,
				Kind:                rev.Kind,
				RestoredFromVersion: rev.RestoredFromVersion,
				AppliedAtDisplay:    disp,
				ActorName:           rev.ActorName,
				Summary:             rev.Summary,
				DiffCount:           dc,
				Rows:                rows,
			})
		}
	}

	writeJSONStatus(w, http.StatusOK, map[string]any{
		"ok":          true,
		"max_keep":    NetworkRevisionMaxKeep,
		"auth_source": info.User.AuthSource,
		"revisions":   items,
	})
}

func (s *Server) networkRevisionRestore(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	ver, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || ver <= 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Версия не найдена")})
		return
	}
	if status, msg := s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:        "network.restore",
		KeycloakToken: "RESTORE",
	}); status != 0 {
		writeJSONStatus(w, status, map[string]any{"ok": false, "detail": translate(lang, msg)})
		return
	}
	ns, ok := s.networkRevisionStore()
	if !ok {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "История настроек сети недоступна")})
		return
	}
	rev, err := ns.GetNetworkRevision(r.Context(), ver)
	if err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Версия не найдена")})
		return
	}
	if err := s.checkedNetwork(rev.Config); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"ok": false, "detail": translate(lang, "Недопустимая конфигурация") + ": " + err.Error()})
		return
	}
	if s.Agent == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Network Agent недоступен")})
		return
	}
	runner := s.ops().runner
	if runner.LaneBusy("network") {
		writeJSONStatus(w, http.StatusConflict, map[string]any{"ok": false, "detail": translate(lang, "Настройки PXE-сети уже применяются")})
		return
	}
	if status, rerr := s.checkNetworkApplyReadiness(r.Context(), info.User.ID); rerr != nil {
		writeJSONStatus(w, status, map[string]any{"ok": false, "detail": translate(lang, rerr.Error())})
		return
	}

	targetCfg := rev.Config
	targetVer := rev.Version
	actorID := info.User.ID
	actorName := info.User.Username
	id, duplicate, err := runner.Enqueue(TaskRequest{
		Lane: "network", DedupKey: "network:apply", Kind: "network_apply", Category: "network",
		Title: fmt.Sprintf("Откат настроек PXE-сети к v%d", targetVer), Author: actorName, Permission: "network",
		EventKey: networkApplyEventKey, EventLink: "/network",
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			return s.applyNetworkOperationWithSource(ctx, targetCfg, actorID, targetVer, progress)
		},
	})
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Не удалось поставить операцию в очередь")})
		return
	}
	if duplicate {
		writeJSONStatus(w, http.StatusConflict, map[string]any{"ok": false, "detail": translate(lang, "Настройки PXE-сети уже применяются")})
		return
	}
	_ = s.Store.Audit(r.Context(), actorID, "network.restore", "ok", fmt.Sprintf("from=v%d task=%s", targetVer, id))
	writeJSONStatus(w, http.StatusAccepted, map[string]any{
		"ok":      true,
		"task_id": id,
		"message": fmt.Sprintf(translate(lang, "Откат настроек PXE-сети к v%d запущен в фоне"), targetVer),
	})
}
