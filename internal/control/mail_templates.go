package control

import (
	"fmt"
	"html"
	"strings"
	"time"

	"omb/internal/boot"
	"omb/internal/mailclient"
)

func mailWrapHTML(title, badgeText, badgeColor, bodyHTML, linkURL, linkLabel string) string {
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><head><meta charset="utf-8"></head><body style="margin:0;padding:20px;background:#F7F8FA;color:#14171C;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;font-size:14px;line-height:1.5;">`)
	sb.WriteString(`<div style="max-width:680px;margin:0 auto;background:#FFFFFF;border:1px solid #E3E6EA;border-radius:8px;overflow:hidden;">`)
	sb.WriteString(`<div style="padding:16px 20px;border-bottom:1px solid #E3E6EA;background:#15181D;color:#E6E8EB;">`)
	sb.WriteString(`<span style="font-weight:600;letter-spacing:-0.01em;">oh my boot_</span>`)
	if badgeText != "" {
		bg := "#23272E"
		fg := "#E6E8EB"
		switch badgeColor {
		case "ok":
			bg, fg = "#12211A", "#4CC38A"
		case "warn":
			bg, fg = "#3A2E17", "#F2A93B"
		case "bad":
			bg, fg = "#4A2523", "#FFB4AB"
		}
		fmt.Fprintf(&sb, ` <span style="display:inline-block;margin-left:8px;padding:2px 8px;border-radius:4px;background:%s;color:%s;font-size:12px;font-weight:500;">%s</span>`, bg, fg, html.EscapeString(badgeText))
	}
	sb.WriteString(`</div>`)
	sb.WriteString(`<div style="padding:20px;">`)
	fmt.Fprintf(&sb, `<h2 style="margin:0 0 14px;font-size:18px;font-weight:600;color:#14171C;">%s</h2>`, html.EscapeString(title))
	sb.WriteString(bodyHTML)
	if linkURL != "" && linkLabel != "" {
		fmt.Fprintf(&sb, `<p style="margin:18px 0 0;"><a href="%s" style="display:inline-block;padding:8px 14px;border-radius:6px;background:#14171C;color:#FFFFFF;text-decoration:none;font-size:13px;font-weight:500;">%s</a></p>`, html.EscapeString(linkURL), html.EscapeString(linkLabel))
	}
	sb.WriteString(`</div></div></body></html>`)
	return sb.String()
}

func mailURL(baseURL, path string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	return base + path
}

func mailKVTable(rows [][2]string) string {
	var sb strings.Builder
	sb.WriteString(`<table style="width:100%;border-collapse:collapse;margin:10px 0 14px;font-size:13px;">`)
	for _, r := range rows {
		if strings.TrimSpace(r[1]) == "" {
			continue
		}
		fmt.Fprintf(&sb, `<tr><td style="padding:6px 10px 6px 0;color:#626B77;width:170px;vertical-align:top;border-bottom:1px solid #EEF1F4;">%s</td><td style="padding:6px 0;color:#14171C;border-bottom:1px solid #EEF1F4;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:12.5px;">%s</td></tr>`,
			html.EscapeString(r[0]), html.EscapeString(r[1]))
	}
	sb.WriteString(`</table>`)
	return sb.String()
}

// BuildTestEmail builds a verification email for /integrations/mail/test.
func BuildTestEmail(mode, baseURL string, now time.Time) mailclient.Message {
	subject := "oh my boot_ · Тестовое письмо"
	ts := now.Local().Format("02.01.2006 15:04:05")
	rows := [][2]string{
		{"Режим доставки", mode},
		{"Время отправки", ts},
	}
	if baseURL != "" {
		rows = append(rows, [2]string{"Сервер OMB", baseURL})
	}
	bodyHTML := `<p style="margin:0 0 12px;color:#4A525E;">` + "Почтовый коннектор oh my boot_ настроен и готов к отправке уведомлений." + `</p>` + mailKVTable(rows)
	text := "Почтовый коннектор oh my boot_ работает." + "\n" + "Режим" + ": " + mode + "\n" + "Время" + ": " + ts + "\n"
	if baseURL != "" {
		text += "Сервер OMB" + ": " + baseURL + "\n"
	}
	return mailclient.Message{
		Subject:  subject,
		TextBody: text,
		HTMLBody: mailWrapHTML("Проверка почтового коннектора", "OK", "ok", bodyHTML, mailURL(baseURL, "/integrations"), "Открыть «Интеграции»"),
	}
}

func machineDisplayTitle(m MachineInfo) string {
	for _, s := range []string{m.Name, m.OSHostname, m.MAC, m.MachineKey} {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return fmt.Sprintf("machine-%d", m.ID)
}

// BuildInstallReportEmail renders an OMBReport summary email (automatic or manual).
func BuildInstallReportEmail(m MachineInfo, rep *boot.InstallReportRecord, att MachineAttentionState, baseURL, note string) mailclient.Message {
	name := machineDisplayTitle(m)
	osKind := m.LastReportOS
	repTime := time.Now()
	var hw *boot.InstallReportHardware = m.Hardware
	if rep != nil {
		if rep.OSKind != "" {
			osKind = rep.OSKind
		}
		if !rep.CreatedAt.IsZero() {
			repTime = rep.CreatedAt
		}
		if rep.Detail.Hardware != nil && !rep.Detail.Hardware.IsEmpty() {
			hw = rep.Detail.Hardware
		}
	} else if m.LastReportAt != nil {
		repTime = *m.LastReportAt
	}

	osLabel := osKind
	switch osKind {
	case "windows":
		osLabel = "Windows"
	case "ubuntu":
		osLabel = "Ubuntu"
	}

	badgeText, badgeColor := "Установлено", "ok"
	subjectPrefix := "Отчёт установки"
	if att.Active {
		badgeText = "Требует внимания"
		subjectPrefix = "Требует внимания"
		if att.Severity == "error" {
			badgeColor = "bad"
		} else {
			badgeColor = "warn"
		}
	}
	subject := fmt.Sprintf("OMB · %s: %s", subjectPrefix, name)
	if osLabel != "" {
		subject += " (" + osLabel + ")"
	}

	var htmlBuf, txtBuf strings.Builder
	if strings.TrimSpace(note) != "" {
		fmt.Fprintf(&htmlBuf, `<div style="margin:0 0 14px;padding:10px 12px;border-radius:6px;background:#FFF6E5;border:1px solid #F0D9A8;color:#9A5B00;font-size:13px;"><strong>%s:</strong> %s</div>`, "Примечание", html.EscapeString(strings.TrimSpace(note)))
		fmt.Fprintf(&txtBuf, "%s: %s\n\n", "Примечание", strings.TrimSpace(note))
	}

	rows := [][2]string{
		{"Машина", name},
		{"MAC", m.MAC},
		{"Модель", strings.TrimSpace(m.Maker() + " " + m.Model())},
		{"Серийный номер", m.Serial},
		{"ОС", osLabel},
		{"Время отчёта", repTime.Local().Format("02.01.2006 15:04")},
	}
	if att.Active && att.Summary != "" {
		rows = append(rows, [2]string{"Статус", att.Summary})
	}
	htmlBuf.WriteString(mailKVTable(rows))
	for _, r := range rows {
		if strings.TrimSpace(r[1]) != "" {
			fmt.Fprintf(&txtBuf, "%s: %s\n", r[0], r[1])
		}
	}

	if hv := buildHardwareView(hw, langRU); hv != nil {
		hwRows := [][2]string{
			{"Процессор", strings.TrimSpace(hv.CPUModel + " " + hv.CPUCores)},
			{"Память (RAM)", strings.TrimSpace(hv.RAMTotal + " " + hv.RAMType)},
		}
		if len(hv.Disks) > 0 {
			var ds []string
			for _, d := range hv.Disks {
				ds = append(ds, strings.TrimSpace(d.Model+" "+d.Size+" "+d.Health))
			}
			hwRows = append(hwRows, [2]string{"Накопители", strings.Join(ds, "; ")})
		}
		if hv.BatteryPct != "" || hv.BatteryDetail != "" {
			hwRows = append(hwRows, [2]string{"Аккумулятор", strings.TrimSpace(hv.BatteryPct + " · " + hv.BatteryDetail)})
		}
		if hv.SecureBootLabel != "" || hv.TPMLabel != "" {
			hwRows = append(hwRows, [2]string{"Безопасность", strings.TrimSpace(hv.SecureBootLabel + " · " + hv.TPMLabel)})
		}
		htmlBuf.WriteString(`<h3 style="margin:16px 0 6px;font-size:14px;font-weight:600;">` + "Оборудование" + `</h3>`)
		htmlBuf.WriteString(mailKVTable(hwRows))
		txtBuf.WriteString("\n" + "Оборудование" + ":\n")
		for _, r := range hwRows {
			if strings.TrimSpace(r[1]) != "" {
				fmt.Fprintf(&txtBuf, "  %s: %s\n", r[0], r[1])
			}
		}
	}

	if rep != nil && len(rep.Detail.ProblemDevices) > 0 {
		fmt.Fprintf(&htmlBuf, `<h3 style="margin:16px 0 6px;font-size:14px;font-weight:600;color:#C8322A;">%s (%d)</h3><ul style="margin:0 0 12px;padding-left:18px;font-size:13px;">`, "Проблемные устройства PnP", len(rep.Detail.ProblemDevices))
		fmt.Fprintf(&txtBuf, "\n%s (%d):\n", "Проблемные устройства PnP", len(rep.Detail.ProblemDevices))
		for i, pd := range rep.Detail.ProblemDevices {
			if i >= 10 {
				break
			}
			line := strings.TrimSpace(pd.Name + " (" + pd.Status + ")")
			fmt.Fprintf(&htmlBuf, `<li>%s</li>`, html.EscapeString(line))
			fmt.Fprintf(&txtBuf, "  - %s\n", line)
		}
		htmlBuf.WriteString(`</ul>`)
	}

	if rep != nil && len(rep.Detail.Software) > 0 {
		fmt.Fprintf(&htmlBuf, `<h3 style="margin:16px 0 6px;font-size:14px;font-weight:600;">%s (%d)</h3><ul style="margin:0 0 12px;padding-left:18px;font-size:13px;">`, "ПО и файлы", len(rep.Detail.Software))
		fmt.Fprintf(&txtBuf, "\n%s (%d):\n", "ПО и файлы", len(rep.Detail.Software))
		for _, sw := range rep.Detail.Software {
			line := fmt.Sprintf("%s — %s", sw.Name, sw.Status)
			if sw.Message != "" {
				line += " (" + sw.Message + ")"
			}
			fmt.Fprintf(&htmlBuf, `<li>%s</li>`, html.EscapeString(line))
			fmt.Fprintf(&txtBuf, "  - %s\n", line)
		}
		htmlBuf.WriteString(`</ul>`)
	}

	link := ""
	if m.ID > 0 {
		link = mailURL(baseURL, fmt.Sprintf("/events/machines/%d?tab=reports", m.ID))
	}
	return mailclient.Message{
		Subject:  subject,
		TextBody: txtBuf.String(),
		HTMLBody: mailWrapHTML("Отчёт установки · "+name, badgeText, badgeColor, htmlBuf.String(), link, "Открыть карточку машины"),
	}
}

// BuildSystemIncidentEmail renders an alert for a new system_events entry.
func BuildSystemIncidentEmail(ev SystemEvent, baseURL string) mailclient.Message {
	sevLabel := systemEventSeverityLabel(ev.Severity)
	badgeColor := "warn"
	if ev.Severity == "error" {
		badgeColor = "bad"
	}
	subject := fmt.Sprintf("OMB · %s: %s", sevLabel, ev.Title)
	rows := [][2]string{
		{"Важность", sevLabel},
		{"Категория", ev.Category},
		{"Время", ev.OccurredAt.Local().Format("02.01.2006 15:04:05")},
		{"Подробности", ev.Detail},
	}
	bodyHTML := mailKVTable(rows)
	text := fmt.Sprintf("%s: %s\n%s: %s\n%s: %s\n%s: %s\n",
		sevLabel, ev.Title, "Категория", ev.Category, "Время", ev.OccurredAt.Local().Format("02.01.2006 15:04:05"), "Подробности", ev.Detail)
	path := ev.Link
	if path == "" {
		path = "/events?tab=system"
	}
	return mailclient.Message{
		Subject:  subject,
		TextBody: text,
		HTMLBody: mailWrapHTML(ev.Title, sevLabel, badgeColor, bodyHTML, mailURL(baseURL, path), "Открыть события OMB"),
	}
}

// BuildDigestEmail renders a periodic daily or weekly summary.
func BuildDigestEmail(periodLabel string, window time.Duration, machines []MachineInfo, incidents []SystemEvent, attPolicy MachineAttentionPolicy, baseURL string, now time.Time) mailclient.Message {
	cutoff := now.Add(-window)
	var winCount, linCount int
	var attnMachines []string
	for _, m := range machines {
		if m.LastReportAt != nil && !m.LastReportAt.Before(cutoff) {
			if m.LastReportOS == "windows" {
				winCount++
			} else {
				linCount++
			}
		}
		if st := EvaluateMachineAttention(m, attPolicy, langRU); st.Active {
			attnMachines = append(attnMachines, fmt.Sprintf("%s (%s)", machineDisplayTitle(m), st.Summary))
		}
	}

	subject := fmt.Sprintf("OMB · Сводка за %s (%d уст., %d вним., %d инц.)", periodLabel, winCount+linCount, len(attnMachines), len(incidents))
	rows := [][2]string{
		{"Период", periodLabel},
		{"Сформировано", now.Local().Format("02.01.2006 15:04")},
		{"Установок всего", fmt.Sprintf("%d (Windows: %d, Linux/другие: %d)", winCount+linCount, winCount, linCount)},
		{"Машин «Требует внимания»", fmt.Sprintf("%d", len(attnMachines))},
		{"Активных инцидентов", fmt.Sprintf("%d", len(incidents))},
	}

	var htmlBuf, txtBuf strings.Builder
	htmlBuf.WriteString(mailKVTable(rows))
	for _, r := range rows {
		fmt.Fprintf(&txtBuf, "%s: %s\n", r[0], r[1])
	}

	if len(attnMachines) > 0 {
		htmlBuf.WriteString(`<h3 style="margin:16px 0 6px;font-size:14px;font-weight:600;">` + "Машины, требующие внимания" + `</h3><ul style="margin:0 0 12px;padding-left:18px;font-size:13px;">`)
		txtBuf.WriteString("\n" + "Машины, требующие внимания" + ":\n")
		for i, line := range attnMachines {
			if i >= 20 {
				break
			}
			fmt.Fprintf(&htmlBuf, `<li>%s</li>`, html.EscapeString(line))
			fmt.Fprintf(&txtBuf, "  - %s\n", line)
		}
		htmlBuf.WriteString(`</ul>`)
	}

	if len(incidents) > 0 {
		htmlBuf.WriteString(`<h3 style="margin:16px 0 6px;font-size:14px;font-weight:600;color:#C8322A;">` + "Активные системные инциденты" + `</h3><ul style="margin:0 0 12px;padding-left:18px;font-size:13px;">`)
		txtBuf.WriteString("\n" + "Активные системные инциденты" + ":\n")
		for i, ev := range incidents {
			if i >= 20 {
				break
			}
			line := fmt.Sprintf("[%s] %s", systemEventSeverityLabel(ev.Severity), ev.Title)
			fmt.Fprintf(&htmlBuf, `<li>%s</li>`, html.EscapeString(line))
			fmt.Fprintf(&txtBuf, "  - %s\n", line)
		}
		htmlBuf.WriteString(`</ul>`)
	}

	badgeColor := "ok"
	badgeText := "Норма"
	if len(incidents) > 0 {
		badgeColor = "bad"
		badgeText = fmt.Sprintf("Инцидентов: %d", len(incidents))
	} else if len(attnMachines) > 0 {
		badgeColor = "warn"
		badgeText = fmt.Sprintf("Внимание: %d", len(attnMachines))
	}
	return mailclient.Message{
		Subject:  subject,
		TextBody: txtBuf.String(),
		HTMLBody: mailWrapHTML("Сводка oh my boot_ за "+periodLabel, badgeText, badgeColor, htmlBuf.String(), mailURL(baseURL, "/"), "Открыть панель OMB"),
	}
}
