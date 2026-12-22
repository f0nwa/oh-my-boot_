package control

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"omb/internal/apiconnector"
	"omb/internal/boot"
)

type fakeDeviceAPIStore struct {
	*bookStore
	rec       DeviceAPIRecord
	outbox    []DeviceAPIOutboxItem
	nextID    int64
	maxRepID  int64
	sysEvents []SystemEvent
	pruned    int
}

func (f *fakeDeviceAPIStore) GetDeviceAPIConfig(_ context.Context) (DeviceAPIRecord, error) {
	return f.rec, nil
}

func (f *fakeDeviceAPIStore) SaveDeviceAPIConfig(_ context.Context, configJSON, secretsEnc []byte) error {
	f.rec.ConfigJSON = configJSON
	f.rec.SecretsEnc = secretsEnc
	return nil
}

func (f *fakeDeviceAPIStore) SetDeviceAPIEnabled(_ context.Context, enabled bool) error {
	f.rec.Enabled = enabled
	return nil
}

func (f *fakeDeviceAPIStore) UpdateDeviceAPITest(_ context.Context, ok bool, detail string) error {
	now := time.Now().UTC()
	f.rec.LastTestAt = &now
	f.rec.LastTestOK = &ok
	f.rec.LastTestDetail = detail
	return nil
}

func (f *fakeDeviceAPIStore) UpdateDeviceAPICursors(_ context.Context, lastReportID int64, lastScheduledAt *time.Time) error {
	if lastReportID > f.rec.LastSyncedReportID {
		f.rec.LastSyncedReportID = lastReportID
	}
	if lastScheduledAt != nil {
		ts := lastScheduledAt.UTC()
		f.rec.LastScheduledSyncAt = &ts
	}
	return nil
}

func (f *fakeDeviceAPIStore) EnqueueDeviceAPIOutbox(_ context.Context, item DeviceAPIOutboxItem) (int64, bool, error) {
	for _, existing := range f.outbox {
		if existing.EventID == item.EventID {
			return 0, false, nil
		}
	}
	f.nextID++
	item.ID = f.nextID
	if item.Status == "" {
		item.Status = DeviceAPIOutboxPending
	}
	if item.NextRetryAt.IsZero() {
		item.NextRetryAt = time.Now().UTC()
	}
	f.outbox = append(f.outbox, item)
	return item.ID, true, nil
}

func (f *fakeDeviceAPIStore) ListPendingDeviceAPIOutbox(_ context.Context, now time.Time, limit int) ([]DeviceAPIOutboxItem, error) {
	var out []DeviceAPIOutboxItem
	for _, item := range f.outbox {
		if item.Status == DeviceAPIOutboxPending && !item.NextRetryAt.After(now) {
			out = append(out, item)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (f *fakeDeviceAPIStore) MarkDeviceAPIOutboxDelivered(_ context.Context, id int64, httpStatus int, deliveredAt time.Time) error {
	for i := range f.outbox {
		if f.outbox[i].ID == id {
			ts := deliveredAt.UTC()
			f.outbox[i].Status = DeviceAPIOutboxDelivered
			f.outbox[i].HTTPStatus = httpStatus
			f.outbox[i].DeliveredAt = &ts
			f.outbox[i].LastError = ""
			return nil
		}
	}
	return nil
}

func (f *fakeDeviceAPIStore) MarkDeviceAPIOutboxRetry(_ context.Context, id int64, attempts int, nextRetryAt time.Time, httpStatus int, lastErr string) error {
	for i := range f.outbox {
		if f.outbox[i].ID == id {
			f.outbox[i].Status = DeviceAPIOutboxPending
			f.outbox[i].Attempts = attempts
			f.outbox[i].NextRetryAt = nextRetryAt.UTC()
			f.outbox[i].HTTPStatus = httpStatus
			f.outbox[i].LastError = lastErr
			return nil
		}
	}
	return nil
}

func (f *fakeDeviceAPIStore) MarkDeviceAPIOutboxFailed(_ context.Context, id int64, attempts int, httpStatus int, lastErr string) error {
	for i := range f.outbox {
		if f.outbox[i].ID == id {
			f.outbox[i].Status = DeviceAPIOutboxFailed
			f.outbox[i].Attempts = attempts
			f.outbox[i].HTTPStatus = httpStatus
			f.outbox[i].LastError = lastErr
			return nil
		}
	}
	return nil
}

func (f *fakeDeviceAPIStore) RetryFailedDeviceAPIOutbox(_ context.Context, id int64, now time.Time) (bool, error) {
	for i := range f.outbox {
		if f.outbox[i].ID == id && f.outbox[i].Status == DeviceAPIOutboxFailed {
			f.outbox[i].Status = DeviceAPIOutboxPending
			f.outbox[i].Attempts = 0
			f.outbox[i].NextRetryAt = now.UTC()
			f.outbox[i].LastError = ""
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeDeviceAPIStore) ListRecentDeviceAPIOutbox(_ context.Context, limit int) ([]DeviceAPIOutboxItem, error) {
	if limit > 0 && len(f.outbox) > limit {
		return f.outbox[len(f.outbox)-limit:], nil
	}
	return f.outbox, nil
}

func (f *fakeDeviceAPIStore) CountDeviceAPIStats(_ context.Context, _ time.Time) (DeviceAPIStats, error) {
	var st DeviceAPIStats
	for _, item := range f.outbox {
		switch item.Status {
		case DeviceAPIOutboxDelivered:
			st.Sent24h++
		case DeviceAPIOutboxPending:
			st.Pending++
		case DeviceAPIOutboxFailed:
			st.Errors24h++
			st.FailedTotal++
		}
	}
	return st, nil
}

func (f *fakeDeviceAPIStore) LastDeliveredDeviceAPIHash(_ context.Context, machineID int64) (string, error) {
	for i := len(f.outbox) - 1; i >= 0; i-- {
		if f.outbox[i].MachineID == machineID && f.outbox[i].Status == DeviceAPIOutboxDelivered {
			return f.outbox[i].PayloadHash, nil
		}
	}
	return "", nil
}

func (f *fakeDeviceAPIStore) PruneDeviceAPIOutbox(_ context.Context, _ time.Time) error {
	f.pruned++
	return nil
}

func (f *fakeDeviceAPIStore) MaxMachineReportID(_ context.Context) (int64, error) {
	return f.maxRepID, nil
}

// SystemEventStore implementation for verifying API failure system events.
func (f *fakeDeviceAPIStore) RecordSystemEvent(_ context.Context, ev SystemEvent) error {
	ev.ID = int64(len(f.sysEvents) + 1)
	f.sysEvents = append(f.sysEvents, ev)
	return nil
}
func (f *fakeDeviceAPIStore) SystemEventsPaged(_ context.Context, _ SystemEventFilter, _ int) ([]SystemEvent, error) {
	return f.sysEvents, nil
}
func (f *fakeDeviceAPIStore) CountRecentSystemErrors(_ context.Context, _ time.Time) (int, error) {
	return 0, nil
}
func (f *fakeDeviceAPIStore) CountActiveSystemErrors(_ context.Context) (int, error)     { return 0, nil }
func (f *fakeDeviceAPIStore) CountResolvableSystemEvents(_ context.Context) (int, error) { return 0, nil }
func (f *fakeDeviceAPIStore) ResolveSystemEvents(_ context.Context, _ string, _ time.Time) error {
	return nil
}
func (f *fakeDeviceAPIStore) ResolveSystemEventByID(_ context.Context, _ int64, _ time.Time) (int64, error) {
	return 0, nil
}
func (f *fakeDeviceAPIStore) ResolveAllActiveSystemEvents(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}
func (f *fakeDeviceAPIStore) ResolveOrphanStorageEvents(_ context.Context, _ []string, _ time.Time) error {
	return nil
}
func (f *fakeDeviceAPIStore) PruneSystemEvents(_ context.Context, _ time.Time) error { return nil }
func (f *fakeDeviceAPIStore) PruneResolvedSystemEvents(_ context.Context) (int64, error) {
	return 0, nil
}
func (f *fakeDeviceAPIStore) ClearAllSystemEvents(_ context.Context) (int64, error) { return 0, nil }

var (
	_ DeviceAPIStore   = (*fakeDeviceAPIStore)(nil)
	_ SystemEventStore = (*fakeDeviceAPIStore)(nil)
)

func TestBuildDeviceEnvelopeRespectsOptionalFlags(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 10, 15, 123000000, time.UTC)
	repTime := time.Date(2026, 12, 22, 18, 10, 0, 0, time.UTC)
	firstSeen := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)

	hw := &boot.InstallReportHardware{
		CPU: &boot.InstallReportCPU{Model: "Intel Core i7-1365U", Cores: 10, Threads: 12, Sockets: 1},
		RAM: &boot.InstallReportRAM{TotalBytes: 32 << 30, Type: "DDR5", SpeedMHz: 4800},
		NICs: []boot.InstallReportNIC{
			{Name: "Wi-Fi", MAC: "11:22:33:44:55:66"},
			{Name: "Ethernet", MAC: "AA:BB:CC:DD:EE:FF"},
		},
	}
	m := MachineInfo{
		ID:                   42,
		UUID:                 "4C4C4544-0052-3210-8038-B5C04F583233",
		Serial:               "ABC123456",
		MAC:                  "AA:BB:CC:DD:EE:FF",
		MACs:                 []MachineMAC{{MAC: "aa:bb:cc:dd:ee:ff"}, {MAC: "22:33:44:55:66:77"}},
		OSHostname:           "WS-042",
		Name:                 "Стенд-01",
		Note:                 "Кабинет 204",
		Manufacturer:         "LENOVO",
		ManufacturerOverride: "Lenovo",
		Product:              "21HD001CRT",
		Version:              "ThinkPad T14 Gen 4",
		Firmware:             "efi",
		LastIP:               "192.0.2.42",
		FirstSeen:            firstSeen,
		LastSeen:             repTime,
		LastReportID:         148,
		LastReportOS:         "windows",
		LastReportAt:         &repTime,
		HardwareDiff: []MachineHardwareDiffItem{
			{Field: "ram", Before: "16 ГБ", After: "32 ГБ"},
		},
	}
	rep := &boot.InstallReportRecord{
		ID:        148,
		OSKind:    "windows",
		CreatedAt: repTime,
		Detail: boot.InstallReportDetail{
			Hardware: hw,
			ProblemDevices: []boot.InstallReportProblemDevice{
				{Name: "PCI Device", Status: "Error"},
			},
			Software: []boot.InstallReportSoftwareResult{
				{Slug: "7zip", Status: "installed"},
			},
			OSDriverRuns: []boot.InstallReportOSDriverRun{
				{Pack: "lenovo-t14", Status: "ok"},
			},
			Drivers: []boot.InstallReportDriver{
				{InfName: "oem1.inf", Provider: "Intel"},
			},
			SetupErrLog:  "2026-12-22 Error sample",
			OSDriversLog: "DISM ok",
		},
	}
	att := MachineAttentionState{
		Active:            true,
		HasHardwareChange: true,
		HasProblems:       true,
	}

	cfg := DeviceAPIConfig{
		EndpointURL:    "https://api.example.invalid/v1/devices",
		SourceID:       "omb-lab-1",
		SourceName:     "OMB Lab 1",
		PublicBaseURL:  "https://omb.example.invalid:8443/",
		IncludeDrivers: false,
		IncludeLogs:    false,
	}

	env := BuildDeviceEnvelope(cfg, "0.2.26-dev.82", m, rep, att, apiconnector.EventInstallReport, now)
	if env.SchemaVersion != apiconnector.SchemaVersion {
		t.Fatalf("unexpected schema_version: %q", env.SchemaVersion)
	}
	if env.EventID != "omb:omb-lab-1:report:148" {
		t.Fatalf("unexpected event_id: %q", env.EventID)
	}
	if env.Source.MachineURL != "https://omb.example.invalid:8443/events/machines/42" {
		t.Fatalf("unexpected machine_url: %q", env.Source.MachineURL)
	}
	if env.Identity == nil || env.Identity.Fingerprint != "uuid:4c4c4544-0052-3210-8038-b5c04f583233" {
		t.Fatalf("unexpected identity fingerprint: %+v", env.Identity)
	}
	wantMACs := []string{"11:22:33:44:55:66", "22:33:44:55:66:77", "aa:bb:cc:dd:ee:ff"}
	if !slices.Equal(env.Identity.MACs, wantMACs) {
		t.Fatalf("unexpected macs: got %v want %v", env.Identity.MACs, wantMACs)
	}
	if env.Device == nil || env.Device.Manufacturer != "Lenovo" || env.Device.Model != "ThinkPad T14 Gen 4" {
		t.Fatalf("unexpected device info: %+v", env.Device)
	}
	if env.Report == nil || len(env.Report.ProblemDevices) != 1 || len(env.Report.Software) != 1 || len(env.Report.OSDriverRuns) != 1 {
		t.Fatalf("unexpected base report fields: %+v", env.Report)
	}
	if len(env.Report.Drivers) != 0 || env.Report.SetupErrLog != "" || env.Report.OSDriversLog != "" {
		t.Fatalf("expected optional drivers/logs to be omitted when flags are false, got %+v", env.Report)
	}
	if env.Comparison == nil || !strings.HasPrefix(env.Comparison.HardwareHash, "sha256:") {
		t.Fatalf("expected sha256 hardware_hash, got %+v", env.Comparison)
	}
	if len(env.Comparison.HardwareDiff) != 1 || env.Comparison.HardwareDiff[0].Category != "ram" {
		t.Fatalf("unexpected hardware_diff: %+v", env.Comparison.HardwareDiff)
	}
	if env.Comparison.Attention == nil || !env.Comparison.Attention.Active || !slices.Equal(env.Comparison.Attention.Reasons, []string{"hardware_change", "problem_devices"}) {
		t.Fatalf("unexpected attention state: %+v", env.Comparison.Attention)
	}

	// Now enable IncludeDrivers and IncludeLogs.
	cfg.IncludeDrivers = true
	cfg.IncludeLogs = true
	envFull := BuildDeviceEnvelope(cfg, "0.2.26-dev.82", m, rep, att, apiconnector.EventScheduledSync, now)
	if !strings.HasPrefix(envFull.EventID, "omb:omb-lab-1:sched:42:148:") {
		t.Fatalf("unexpected scheduled event_id: %q", envFull.EventID)
	}
	if len(envFull.Report.Drivers) != 1 || envFull.Report.SetupErrLog == "" || envFull.Report.OSDriversLog == "" {
		t.Fatalf("expected drivers and logs when flags are true, got %+v", envFull.Report)
	}

	envManual := BuildDeviceEnvelope(cfg, "0.2.26-dev.82", m, rep, att, apiconnector.EventManualSync, now)
	if !strings.HasPrefix(envManual.EventID, "omb:omb-lab-1:manual:42:") {
		t.Fatalf("unexpected manual event_id: %q", envManual.EventID)
	}

	if lbl := machineOutboxLabel(m); lbl != "Стенд-01 (aa:bb:cc:dd:ee:ff)" {
		t.Fatalf("unexpected outbox label: %q", lbl)
	}
}

func TestDeviceSyncWorkerInitCursorNoStorm(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	base := machinesFixture()
	base.machines = map[string]MachineInfo{
		"aa:bb:cc:dd:ee:01": {
			ID:           1,
			MAC:          "aa:bb:cc:dd:ee:01",
			Name:         "ws-old-1",
			LastReportID: 10,
			LastReportOS: "windows",
			LastReportAt: &t0,
		},
		"aa:bb:cc:dd:ee:02": {
			ID:           2,
			MAC:          "aa:bb:cc:dd:ee:02",
			Name:         "ws-old-2",
			LastReportID: 15,
			LastReportOS: "windows",
			LastReportAt: &t0,
		},
	}

	cfg := DeviceAPIConfig{
		EndpointURL:  "https://api.example.invalid/v1/devices",
		SourceID:     "omb-lab",
		AuthMode:     apiconnector.AuthModeNone,
		SendOnReport: true,
	}
	cfgJSON, _ := json.Marshal(cfg)

	manualEnv := BuildDeviceEnvelope(cfg, "0.2.26-dev.82", base.machines["aa:bb:cc:dd:ee:01"], nil, MachineAttentionState{}, apiconnector.EventManualSync, t0)
	manualPayload, _ := json.Marshal(manualEnv)

	st := &fakeDeviceAPIStore{
		bookStore: base,
		rec: DeviceAPIRecord{
			Enabled:            true,
			ConfigJSON:         cfgJSON,
			LastSyncedReportID: 0,
		},
		maxRepID: 15,
	}
	_, _, _ = st.EnqueueDeviceAPIOutbox(context.Background(), DeviceAPIOutboxItem{
		EventID:      manualEnv.EventID,
		EventType:    apiconnector.EventManualSync,
		MachineID:    1,
		MachineLabel: "ws-old-1 (aa:bb:cc:dd:ee:01)",
		ReportID:     10,
		PayloadHash:  apiconnector.ComputePayloadHash(manualEnv),
		PayloadJSON:  manualPayload,
		Status:       DeviceAPIOutboxPending,
		NextRetryAt:  t0,
		TriggeredBy:  "admin",
	})

	var sentEventIDs []string
	srv := &Server{
		Store: st,
		DeviceAPISendFunc: func(_ context.Context, _ apiconnector.ClientConfig, eventID, _ string, _ []byte, _ time.Time) (apiconnector.SendResult, error) {
			sentEventIDs = append(sentEventIDs, eventID)
			return apiconnector.SendResult{HTTPStatus: 200}, nil
		},
	}
	worker := NewDeviceSyncWorker(srv)
	worker.CheckOnce(context.Background(), t0)

	if st.rec.LastSyncedReportID != 15 {
		t.Fatalf("expected cursor initialized to 15, got %d", st.rec.LastSyncedReportID)
	}
	// Only the pre-existing manual_sync item should have been delivered; historical reports 10 & 15 must NOT be enqueued.
	if len(sentEventIDs) != 1 || sentEventIDs[0] != manualEnv.EventID {
		t.Fatalf("expected only manual_sync item delivered on init pass, got %v", sentEventIDs)
	}
	if len(st.outbox) != 1 || st.outbox[0].Status != DeviceAPIOutboxDelivered {
		t.Fatalf("unexpected outbox state after init pass: %+v", st.outbox)
	}
}

func TestDeviceSyncWorkerOnReportAndScheduledOnlyChanged(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	base := machinesFixture()
	base.machines = map[string]MachineInfo{
		"aa:bb:cc:dd:ee:11": {
			ID:           1,
			MAC:          "aa:bb:cc:dd:ee:11",
			Name:         "ws-1",
			LastReportID: 10,
			LastReportOS: "windows",
			LastReportAt: &t0,
			Hardware:     &boot.InstallReportHardware{RAM: &boot.InstallReportRAM{TotalBytes: 16 << 30}},
		},
		"aa:bb:cc:dd:ee:12": {
			ID:           2,
			MAC:          "aa:bb:cc:dd:ee:12",
			Name:         "ws-2",
			LastReportID: 11,
			LastReportOS: "windows",
			LastReportAt: &t0,
			Hardware:     &boot.InstallReportHardware{RAM: &boot.InstallReportRAM{TotalBytes: 16 << 30}},
		},
	}

	cfg := DeviceAPIConfig{
		EndpointURL:              "https://api.example.invalid/v1/devices",
		SourceID:                 "omb-lab",
		AuthMode:                 apiconnector.AuthModeNone,
		SendOnReport:             true,
		ScheduledEnabled:         false,
		ScheduledIntervalMinutes: 60,
		ScheduledOnlyChanged:     true,
	}
	cfgJSON, _ := json.Marshal(cfg)
	st := &fakeDeviceAPIStore{
		bookStore: base,
		rec: DeviceAPIRecord{
			Enabled:            true,
			ConfigJSON:         cfgJSON,
			LastSyncedReportID: 10,
		},
		maxRepID: 11,
	}

	type sentCall struct {
		eventID   string
		eventType string
	}
	var sent []sentCall
	srv := &Server{
		Store: st,
		DeviceAPISendFunc: func(_ context.Context, _ apiconnector.ClientConfig, eventID, eventType string, _ []byte, _ time.Time) (apiconnector.SendResult, error) {
			sent = append(sent, sentCall{eventID: eventID, eventType: eventType})
			return apiconnector.SendResult{HTTPStatus: 202}, nil
		},
	}
	worker := NewDeviceSyncWorker(srv)

	// Pass 1: SendOnReport picks up only report 11 (ws-2).
	worker.CheckOnce(context.Background(), t0)
	if st.rec.LastSyncedReportID != 11 {
		t.Fatalf("expected cursor 11, got %d", st.rec.LastSyncedReportID)
	}
	if len(sent) != 1 || sent[0].eventType != apiconnector.EventInstallReport || sent[0].eventID != "omb:omb-lab:report:11" {
		t.Fatalf("expected 1 install_report for #11, got %+v", sent)
	}

	// Pass 2: enable scheduled sync with ScheduledOnlyChanged=true.
	// ws-2 already has a matching delivered payload_hash, so only ws-1 should be sent.
	cfg.ScheduledEnabled = true
	st.rec.ConfigJSON, _ = json.Marshal(cfg)
	worker.CheckOnce(context.Background(), t0.Add(time.Minute))
	if len(sent) != 2 || sent[1].eventType != apiconnector.EventScheduledSync || !strings.HasPrefix(sent[1].eventID, "omb:omb-lab:sched:1:10:") {
		t.Fatalf("expected scheduled_sync only for ws-1, got %+v", sent)
	}

	// Pass 3 (+30m): interval not elapsed -> 0 new sends.
	worker.CheckOnce(context.Background(), t0.Add(30*time.Minute))
	if len(sent) != 2 {
		t.Fatalf("expected no sends before scheduled interval, got %+v", sent)
	}

	// Pass 4 (+62m): mutate ws-2 RAM to 32 GiB; ws-1 unchanged -> skipped, ws-2 changed -> sent.
	m2 := base.machines["aa:bb:cc:dd:ee:12"]
	m2.Hardware = &boot.InstallReportHardware{RAM: &boot.InstallReportRAM{TotalBytes: 32 << 30}}
	base.machines["aa:bb:cc:dd:ee:12"] = m2

	worker.CheckOnce(context.Background(), t0.Add(62*time.Minute))
	if len(sent) != 3 || sent[2].eventType != apiconnector.EventScheduledSync || !strings.HasPrefix(sent[2].eventID, "omb:omb-lab:sched:2:11:") {
		t.Fatalf("expected scheduled_sync only for changed ws-2, got %+v", sent)
	}
}

func TestDeviceSyncWorkerBackoffRetryAfterAndFailedEvent(t *testing.T) {
	t0 := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	base := machinesFixture()
	cfg := DeviceAPIConfig{
		EndpointURL:  "https://api.example.invalid/v1/devices",
		SourceID:     "omb-lab",
		AuthMode:     apiconnector.AuthModeNone,
		SendOnReport: false,
	}
	cfgJSON, _ := json.Marshal(cfg)
	st := &fakeDeviceAPIStore{
		bookStore: base,
		rec: DeviceAPIRecord{
			Enabled:            true,
			ConfigJSON:         cfgJSON,
			LastSyncedReportID: 1,
		},
	}

	env := BuildDeviceEnvelope(cfg, "0.2.26-dev.82", MachineInfo{
		ID:           7,
		MAC:          "aa:bb:cc:dd:ee:77",
		Name:         "ws-retry",
		LastReportID: 20,
	}, nil, MachineAttentionState{}, apiconnector.EventManualSync, t0)
	raw, _ := json.Marshal(env)
	id, _, _ := st.EnqueueDeviceAPIOutbox(context.Background(), DeviceAPIOutboxItem{
		EventID:      env.EventID,
		EventType:    apiconnector.EventManualSync,
		MachineID:    7,
		MachineLabel: "ws-retry (aa:bb:cc:dd:ee:77)",
		ReportID:     20,
		PayloadJSON:  raw,
		Status:       DeviceAPIOutboxPending,
		NextRetryAt:  t0,
		TriggeredBy:  "admin",
	})

	var sentAtValues []time.Time
	attemptNum := 0
	srv := &Server{
		Store: st,
		DeviceAPISendFunc: func(_ context.Context, _ apiconnector.ClientConfig, _, _ string, body []byte, _ time.Time) (apiconnector.SendResult, error) {
			attemptNum++
			var decoded apiconnector.DeviceEnvelope
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatalf("unmarshal body: %v", err)
			}
			sentAtValues = append(sentAtValues, decoded.SentAt)
			if attemptNum == 1 {
				// Retry-After 180s > 1m backoff -> must use 180s.
				return apiconnector.SendResult{
					HTTPStatus: 503,
					Retryable:  true,
					RetryAfter: 180 * time.Second,
				}, errors.New("HTTP 503: busy")
			}
			return apiconnector.SendResult{
				HTTPStatus: 503,
				Retryable:  true,
			}, errors.New("HTTP 503: unavailable")
		},
	}
	worker := NewDeviceSyncWorker(srv)

	// Attempt 1 at t0 -> Retry-After 3m.
	worker.CheckOnce(context.Background(), t0)
	if st.outbox[0].Status != DeviceAPIOutboxPending || st.outbox[0].Attempts != 1 {
		t.Fatalf("attempt 1 unexpected state: %+v", st.outbox[0])
	}
	if !st.outbox[0].NextRetryAt.Equal(t0.Add(3 * time.Minute)) {
		t.Fatalf("expected Retry-After 3m (%v), got %v", t0.Add(3*time.Minute), st.outbox[0].NextRetryAt)
	}

	// Attempt 2 at t0+3m -> backoff[1] = 5m.
	t1 := t0.Add(3 * time.Minute)
	worker.CheckOnce(context.Background(), t1)
	if st.outbox[0].Attempts != 2 || !st.outbox[0].NextRetryAt.Equal(t1.Add(5*time.Minute)) {
		t.Fatalf("attempt 2 unexpected state: %+v", st.outbox[0])
	}
	// Verify sent_at inside JSON body was refreshed on retry.
	if len(sentAtValues) != 2 || !sentAtValues[1].Equal(t1) {
		t.Fatalf("expected refreshed sent_at=%v on retry, got %v", t1, sentAtValues)
	}

	// Attempt 3 -> backoff[2] = 15m.
	t2 := t1.Add(5 * time.Minute)
	worker.CheckOnce(context.Background(), t2)
	if st.outbox[0].Attempts != 3 || !st.outbox[0].NextRetryAt.Equal(t2.Add(15*time.Minute)) {
		t.Fatalf("attempt 3 unexpected state: %+v", st.outbox[0])
	}

	// Attempt 4 -> backoff[3] = 1h.
	t3 := t2.Add(15 * time.Minute)
	worker.CheckOnce(context.Background(), t3)
	if st.outbox[0].Attempts != 4 || !st.outbox[0].NextRetryAt.Equal(t3.Add(1*time.Hour)) {
		t.Fatalf("attempt 4 unexpected state: %+v", st.outbox[0])
	}

	// Attempt 5 -> backoff[4] = 4h (5th retry scheduled).
	t4 := t3.Add(1 * time.Hour)
	worker.CheckOnce(context.Background(), t4)
	if st.outbox[0].Status != DeviceAPIOutboxPending || st.outbox[0].Attempts != 5 || !st.outbox[0].NextRetryAt.Equal(t4.Add(4*time.Hour)) {
		t.Fatalf("attempt 5 expected pending with 4h backoff, got %+v", st.outbox[0])
	}

	// Attempt 6 -> max attempts reached (1 initial + 5 retries) -> failed + system_event (category="api").
	t5 := t4.Add(4 * time.Hour)
	worker.CheckOnce(context.Background(), t5)
	if st.outbox[0].ID != id || st.outbox[0].Status != DeviceAPIOutboxFailed || st.outbox[0].Attempts != 6 {
		t.Fatalf("attempt 6 expected failed, got %+v", st.outbox[0])
	}
	if len(st.sysEvents) != 1 || st.sysEvents[0].Category != "api" || st.sysEvents[0].Severity != "warning" {
		t.Fatalf("expected 1 warning api system_event, got %+v", st.sysEvents)
	}

	// Verify Retry-After cap at 4h (e.g. Retry-After: 86400s -> capped to 4h).
	srv.DeviceAPISendFunc = func(_ context.Context, _ apiconnector.ClientConfig, _, _ string, _ []byte, _ time.Time) (apiconnector.SendResult, error) {
		return apiconnector.SendResult{
			HTTPStatus: 429,
			Retryable:  true,
			RetryAfter: 86400 * time.Second,
		}, errors.New("HTTP 429: rate limited")
	}
	_, _, _ = st.EnqueueDeviceAPIOutbox(context.Background(), DeviceAPIOutboxItem{
		EventID:      "omb:omb-lab:manual:9:cap",
		EventType:    apiconnector.EventManualSync,
		MachineID:    9,
		MachineLabel: "ws-cap (aa:bb:cc:dd:ee:99)",
		PayloadJSON:  raw,
		Status:       DeviceAPIOutboxPending,
		NextRetryAt:  t5,
		TriggeredBy:  "admin",
	})
	worker.CheckOnce(context.Background(), t5)
	if st.outbox[1].Status != DeviceAPIOutboxPending || !st.outbox[1].NextRetryAt.Equal(t5.Add(4*time.Hour)) {
		t.Fatalf("expected Retry-After capped to 4h (%v), got %+v", t5.Add(4*time.Hour), st.outbox[1])
	}

	// Non-retryable 400 error -> immediate failed with attempts=1, suppressed within 15m cooldown.
	srv.DeviceAPISendFunc = func(_ context.Context, _ apiconnector.ClientConfig, _, _ string, _ []byte, _ time.Time) (apiconnector.SendResult, error) {
		return apiconnector.SendResult{
			HTTPStatus: 400,
			Retryable:  false,
		}, errors.New("HTTP 400: bad payload")
	}
	_, _, _ = st.EnqueueDeviceAPIOutbox(context.Background(), DeviceAPIOutboxItem{
		EventID:      "omb:omb-lab:manual:8:1",
		EventType:    apiconnector.EventManualSync,
		MachineID:    8,
		MachineLabel: "ws-bad (aa:bb:cc:dd:ee:88)",
		PayloadJSON:  raw,
		Status:       DeviceAPIOutboxPending,
		NextRetryAt:  t5,
		TriggeredBy:  "admin",
	})
	worker.CheckOnce(context.Background(), t5.Add(10*time.Minute))
	if st.outbox[2].Status != DeviceAPIOutboxFailed || st.outbox[2].Attempts != 1 || st.outbox[2].HTTPStatus != 400 {
		t.Fatalf("expected immediate failed on 400, got %+v", st.outbox[2])
	}
	if len(st.sysEvents) != 1 {
		t.Fatalf("expected 15m cooldown to suppress duplicate event at +10m, got %d", len(st.sysEvents))
	}

	// After 15m cooldown (+16m from t5), a new failure records a second system_event.
	_, _, _ = st.EnqueueDeviceAPIOutbox(context.Background(), DeviceAPIOutboxItem{
		EventID:      "omb:omb-lab:manual:8:2",
		EventType:    apiconnector.EventManualSync,
		MachineID:    8,
		MachineLabel: "ws-bad (aa:bb:cc:dd:ee:88)",
		PayloadJSON:  raw,
		Status:       DeviceAPIOutboxPending,
		NextRetryAt:  t5.Add(16 * time.Minute),
		TriggeredBy:  "admin",
	})
	worker.CheckOnce(context.Background(), t5.Add(16*time.Minute))
	if len(st.sysEvents) != 2 {
		t.Fatalf("expected second api system_event after 15m cooldown, got %d", len(st.sysEvents))
	}
}
