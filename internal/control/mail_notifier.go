package control

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"omb/internal/boot"
	"omb/internal/mailclient"
)

const mailDeliveryRetention = 30 * 24 * time.Hour

func (s *Server) sendMail(ctx context.Context, cfg mailclient.Config, msg mailclient.Message) (mailclient.SendResult, error) {
	if s != nil && s.MailSendFunc != nil {
		return s.MailSendFunc(ctx, cfg, msg)
	}
	return mailclient.Send(ctx, cfg, msg)
}

// MailNotifier periodically polls for new OMBReports, system_events, and digest
// schedules, delivering emails through the configured EWS/SMTP connector.
type MailNotifier struct {
	server *Server

	mu            sync.Mutex
	lastPrune     time.Time
	lastErrEvent  time.Time
}

// NewMailNotifier constructs a background mail notification worker.
func NewMailNotifier(s *Server) *MailNotifier {
	return &MailNotifier{server: s}
}

// Start launches the 30-second notification loop until ctx is cancelled.
func (n *MailNotifier) Start(ctx context.Context) {
	go func() {
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				tickCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				n.CheckOnce(tickCtx, time.Now())
				cancel()
				timer.Reset(30 * time.Second)
			}
		}
	}()
}

func isoWeekday(t time.Time) int {
	w := int(t.Weekday())
	if w == 0 {
		return 7
	}
	return w
}

func shouldSendDigest(cfg MailConfig, lastSent *time.Time, now time.Time) bool {
	if !cfg.NotifyDigest {
		return false
	}
	localNow := now.Local()
	if localNow.Hour() < cfg.DigestHour {
		return false
	}
	if cfg.DigestSchedule == "weekly" && isoWeekday(localNow) != cfg.DigestWeekday {
		return false
	}
	if lastSent != nil && !lastSent.IsZero() {
		lastLocal := lastSent.Local()
		if lastLocal.Year() == localNow.Year() && lastLocal.YearDay() == localNow.YearDay() {
			return false
		}
	}
	return true
}

// CheckOnce runs one pass of mail notification checks.
func (n *MailNotifier) CheckOnce(ctx context.Context, now time.Time) {
	if n.server == nil {
		return
	}
	ms := n.server.mailConnectorStore()
	if ms == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.lastPrune.IsZero() || now.Sub(n.lastPrune) >= 12*time.Hour {
		_ = ms.PruneMailDeliveries(ctx, now.UTC().Add(-mailDeliveryRetention))
		n.lastPrune = now
	}

	rec, cfg, sec, err := n.server.loadMailConfigAndSecrets(ctx)
	if err != nil || !rec.Enabled {
		return
	}
	clientCfg := cfg.ToClientConfig(rec.Mode, sec)
	if err := mailclient.ValidateConfig(clientCfg); err != nil {
		return
	}

	curReportID := rec.LastNotifiedReportID
	curEventID := rec.LastNotifiedEventID

	// Initialize cursors on first enabled run to prevent a storm of historical emails.
	if curReportID == 0 && curEventID == 0 {
		maxRep, _ := ms.MaxMachineReportID(ctx)
		maxEv, _ := ms.MaxSystemEventID(ctx)
		if maxRep > 0 || maxEv > 0 {
			_ = ms.UpdateMailCursors(ctx, maxRep, maxEv, nil)
			return
		}
	}

	attPolicy := n.server.machineAttentionPolicy(ctx)
	var newReportCursor = curReportID
	var newEventCursor = curEventID
	var newDigestAt *time.Time

	type machineLister interface {
		Machines(context.Context) ([]MachineInfo, error)
	}
	ml, _ := n.server.Store.(machineLister)

	// 1. Automatic OMBReport notifications.
	if cfg.NotifyReports && ml != nil {
		if rcpts, rerr := cfg.EffectiveRecipients(cfg.ReportsRecipients); rerr == nil && len(rcpts) > 0 {
			if machines, merr := ml.Machines(ctx); merr == nil {
				var pending []MachineInfo
				for _, m := range machines {
					if m.LastReportID > curReportID {
						pending = append(pending, m)
					}
				}
				sort.Slice(pending, func(i, j int) bool { return pending[i].LastReportID < pending[j].LastReportID })
				for _, m := range pending {
					if m.LastReportID > newReportCursor {
						newReportCursor = m.LastReportID
					}
					att := EvaluateMachineAttention(m, attPolicy, langRU)
					if cfg.ReportsAttentionOnly && !att.Active {
						continue
					}
					var rep *boot.InstallReportRecord
					if n.server.Boot != nil {
						if fetched, ferr := n.server.Boot.InstallReportByID(ctx, m.EffectiveKey(), m.LastReportID); ferr == nil {
							rep = fetched
						}
					}
					msg := BuildInstallReportEmail(m, rep, att, cfg.PublicBaseURL, "")
					msg.To = rcpts
					n.deliverAndRecord(ctx, ms, clientCfg, msg, MailKindReport, m.ID, m.LastReportID, "auto", now)
				}
			}
		}
	}

	// 2. Automatic system incident notifications.
	if cfg.NotifyIncidents {
		if rcpts, rerr := cfg.EffectiveRecipients(cfg.IncidentsRecipients); rerr == nil && len(rcpts) > 0 {
			if events, eerr := ms.ListActiveSystemEventsAfter(ctx, curEventID, 50); eerr == nil {
				for _, ev := range events {
					if ev.ID > newEventCursor {
						newEventCursor = ev.ID
					}
					if ev.Category == "mail" {
						continue
					}
					if cfg.IncidentsMinSeverity == "error" && ev.Severity != "error" {
						continue
					}
					if ev.Severity != "error" && ev.Severity != "warning" {
						continue
					}
					msg := BuildSystemIncidentEmail(ev, cfg.PublicBaseURL)
					msg.To = rcpts
					n.deliverAndRecord(ctx, ms, clientCfg, msg, MailKindIncident, 0, 0, "auto", now)
				}
			}
		}
	}

	// 3. Periodic daily/weekly digest.
	if shouldSendDigest(cfg, rec.LastDigestSentAt, now) {
		if rcpts, rerr := cfg.EffectiveRecipients(cfg.DigestRecipients); rerr == nil && len(rcpts) > 0 {
			var machines []MachineInfo
			if ml != nil {
				machines, _ = ml.Machines(ctx)
			}
			var incidents []SystemEvent
			if evStore, ok := n.server.Store.(SystemEventStore); ok {
				allEv, _ := evStore.SystemEventsPaged(ctx, SystemEventFilter{}, 50)
				for _, ev := range allEv {
					if ev.ResolvedAt == nil && (ev.Severity == "error" || ev.Severity == "warning") {
						incidents = append(incidents, ev)
					}
				}
			}
			window := 24 * time.Hour
			periodLabel := "24 часа"
			if cfg.DigestSchedule == "weekly" {
				window = 7 * 24 * time.Hour
				periodLabel = "7 дней"
			}
			msg := BuildDigestEmail(periodLabel, window, machines, incidents, attPolicy, cfg.PublicBaseURL, now)
			msg.To = rcpts
			if n.deliverAndRecord(ctx, ms, clientCfg, msg, MailKindDigest, 0, 0, "auto", now) {
				ts := now.UTC()
				newDigestAt = &ts
			}
		}
	}

	if newReportCursor > curReportID || newEventCursor > curEventID || newDigestAt != nil {
		_ = ms.UpdateMailCursors(ctx, newReportCursor, newEventCursor, newDigestAt)
	}
}

func (n *MailNotifier) deliverAndRecord(ctx context.Context, ms MailConnectorStore, cfg mailclient.Config, msg mailclient.Message, kind string, machineID, reportID int64, actor string, now time.Time) bool {
	res, err := n.server.sendMail(ctx, cfg, msg)
	rec := MailDelivery{
		SentAt:       now.UTC(),
		Kind:         kind,
		Transport:    res.Transport,
		FallbackUsed: res.FallbackUsed,
		Recipients:   strings.Join(msg.To, ", "),
		Subject:      msg.Subject,
		Status:       "ok",
		MachineID:    machineID,
		ReportID:     reportID,
		TriggeredBy:  actor,
	}
	if err != nil {
		rec.Status = "error"
		rec.ErrorDetail = err.Error()
		_ = ms.RecordMailDelivery(ctx, rec)
		if n.lastErrEvent.IsZero() || now.Sub(n.lastErrEvent) >= systemEventCooldown {
			n.lastErrEvent = now
			n.server.recordSystemEvent(ctx, SystemEvent{
				OccurredAt: now.UTC(),
				Severity:   "warning",
				Category:   "mail",
				SourceKey:  "mail:delivery",
				Title:      "Ошибка отправки почтового уведомления",
				Detail:     fmt.Sprintf("%s: %v", kind, err),
				Link:       "/integrations",
			})
		}
		return false
	}
	if res.FallbackUsed && res.PossibleDuplicate {
		rec.ErrorDetail = "fallback (possible duplicate after EWS timeout): " + res.PrimaryError
	} else if res.FallbackUsed && res.PrimaryError != "" {
		rec.ErrorDetail = "fallback after EWS error: " + res.PrimaryError
	}
	_ = ms.RecordMailDelivery(ctx, rec)
	return true
}
