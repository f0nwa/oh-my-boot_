package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"omb/internal/mailclient"
)

type fakeMailStore struct {
	*bookStore
	rec        MailConnectorRecord
	deliveries []MailDelivery
	sysEvents  []SystemEvent
	maxRepID   int64
	maxEvID    int64
}

func (f *fakeMailStore) GetMailConnector(_ context.Context) (MailConnectorRecord, error) {
	return f.rec, nil
}
func (f *fakeMailStore) SaveMailConnector(_ context.Context, mode string, cfgJSON, secEnc []byte) error {
	f.rec.Mode = mode
	f.rec.ConfigJSON = cfgJSON
	f.rec.SecretsEnc = secEnc
	return nil
}
func (f *fakeMailStore) SetMailConnectorEnabled(_ context.Context, enabled bool) error {
	f.rec.Enabled = enabled
	return nil
}
func (f *fakeMailStore) UpdateMailConnectorTest(_ context.Context, ok bool, detail string) error {
	now := time.Now().UTC()
	f.rec.LastTestAt = &now
	f.rec.LastTestOK = &ok
	f.rec.LastTestDetail = detail
	return nil
}
func (f *fakeMailStore) UpdateMailCursors(_ context.Context, reportID, eventID int64, digestAt *time.Time) error {
	if reportID > f.rec.LastNotifiedReportID {
		f.rec.LastNotifiedReportID = reportID
	}
	if eventID > f.rec.LastNotifiedEventID {
		f.rec.LastNotifiedEventID = eventID
	}
	if digestAt != nil {
		f.rec.LastDigestSentAt = digestAt
	}
	return nil
}
func (f *fakeMailStore) RecordMailDelivery(_ context.Context, d MailDelivery) error {
	d.ID = int64(len(f.deliveries) + 1)
	f.deliveries = append(f.deliveries, d)
	return nil
}
func (f *fakeMailStore) ListMailDeliveries(_ context.Context, limit int) ([]MailDelivery, error) {
	if limit > 0 && len(f.deliveries) > limit {
		return f.deliveries[len(f.deliveries)-limit:], nil
	}
	return f.deliveries, nil
}
func (f *fakeMailStore) CountRecentMailDeliveries(_ context.Context, _ time.Time) (MailDeliveryStats, error) {
	var st MailDeliveryStats
	for _, d := range f.deliveries {
		if d.Status == "ok" {
			st.Sent24h++
		} else {
			st.Errors24h++
		}
	}
	return st, nil
}
func (f *fakeMailStore) PruneMailDeliveries(_ context.Context, _ time.Time) error { return nil }
func (f *fakeMailStore) MaxMachineReportID(_ context.Context) (int64, error)      { return f.maxRepID, nil }
func (f *fakeMailStore) MaxSystemEventID(_ context.Context) (int64, error)        { return f.maxEvID, nil }
func (f *fakeMailStore) ListActiveSystemEventsAfter(_ context.Context, afterID int64, _ int) ([]SystemEvent, error) {
	var out []SystemEvent
	for _, ev := range f.sysEvents {
		if ev.ID > afterID && ev.ResolvedAt == nil && ev.Category != "mail" {
			out = append(out, ev)
		}
	}
	return out, nil
}

func TestMailNotifierCursorsReportsIncidentsAndDigest(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local)
	base := machinesFixture()
	base.machines = map[string]MachineInfo{
		"a4:bb:6d:18:42:9c": {
			ID:                     1,
			MAC:                    "a4:bb:6d:18:42:9c",
			Name:                   "ws-ok",
			LastReportID:           10,
			LastReportOS:           "windows",
			LastReportAt:           &t0,
			LastReportProblemCount: 0,
		},
		"a4:bb:6d:18:42:9d": {
			ID:                     2,
			MAC:                    "a4:bb:6d:18:42:9d",
			Name:                   "ws-attn",
			LastReportID:           11,
			LastReportOS:           "windows",
			LastReportAt:           &t0,
			LastReportProblemCount: 2,
			LastReportProblemPreview: "PCI Device (Error)",
		},
	}

	cfg := MailConfig{
		EWSURL:               "https://mail.example.invalid/EWS/Exchange.asmx",
		EWSAuth:              mailclient.EWSAuthNTLM,
		EWSUsername:          "EXAMPLE\\svc-omb",
		PublicBaseURL:        "https://omb.example.invalid",
		DefaultRecipients:    "ops@example.invalid",
		NotifyReports:        true,
		ReportsAttentionOnly: true,
		NotifyIncidents:      true,
		IncidentsMinSeverity: "error",
		NotifyDigest:         true,
		DigestSchedule:       "daily",
		DigestHour:           9,
	}
	cfgJSON, _ := json.Marshal(cfg)
	st := &fakeMailStore{
		bookStore: base,
		rec: MailConnectorRecord{
			Enabled:    true,
			Mode:       mailclient.ModeEWS,
			ConfigJSON: cfgJSON,
		},
		maxRepID: 10,
		maxEvID:  5,
		sysEvents: []SystemEvent{
			{ID: 6, OccurredAt: t0, Severity: "warning", Category: "storage", Title: "Warn skipped"},
			{ID: 7, OccurredAt: t0, Severity: "error", Category: "mail", Title: "Mail error skipped"},
			{ID: 8, OccurredAt: t0, Severity: "error", Category: "storage", Title: "NAS-01 offline", Detail: "mount failed"},
		},
	}

	var sent []mailclient.Message
	srv := &Server{
		Store: st,
		MailSendFunc: func(_ context.Context, _ mailclient.Config, msg mailclient.Message) (mailclient.SendResult, error) {
			sent = append(sent, msg)
			return mailclient.SendResult{Transport: mailclient.ModeEWS}, nil
		},
	}
	notifier := NewMailNotifier(srv)

	// Pass 1: cursors initialized from maxRepID=10, maxEvID=5 -> zero emails sent (no storm).
	notifier.CheckOnce(context.Background(), t0)
	if len(sent) != 0 {
		t.Fatalf("expected 0 emails on cursor init pass, got %d", len(sent))
	}
	if st.rec.LastNotifiedReportID != 10 || st.rec.LastNotifiedEventID != 5 {
		t.Fatalf("unexpected initialized cursors: rep=%d ev=%d", st.rec.LastNotifiedReportID, st.rec.LastNotifiedEventID)
	}

	// Pass 2: should send report for ws-attn (id=11), incident #8 (skip #6 warning and #7 mail), and daily digest.
	notifier.CheckOnce(context.Background(), t0)
	if len(sent) != 3 {
		t.Fatalf("expected 3 emails (report + incident + digest), got %d: %+v", len(sent), sent)
	}
	if !strings.Contains(sent[0].Subject, "ws-attn") {
		t.Fatalf("unexpected report subject: %q", sent[0].Subject)
	}
	if !strings.Contains(sent[1].Subject, "NAS-01 offline") {
		t.Fatalf("unexpected incident subject: %q", sent[1].Subject)
	}
	if !strings.Contains(sent[2].Subject, "Сводка") {
		t.Fatalf("unexpected digest subject: %q", sent[2].Subject)
	}

	// Pass 3 (same day): nothing new -> 0 more emails.
	notifier.CheckOnce(context.Background(), t0.Add(time.Minute))
	if len(sent) != 3 {
		t.Fatalf("expected no duplicate emails on pass 3, got total %d", len(sent))
	}
}
