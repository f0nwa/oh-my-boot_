package control

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"omb/internal/apiconnector"
	"omb/internal/boot"
)

const (
	deviceAPIOutboxRetention = 30 * 24 * time.Hour
	deviceAPIMaxAttempts     = 6 // 1 initial attempt + 5 automatic retries (1m -> 5m -> 15m -> 1h -> 4h)
	deviceAPIOutboxBatchSize = 20
	deviceAPIErrorCooldown   = 15 * time.Minute
)

var deviceAPIBackoff = []time.Duration{
	1 * time.Minute,
	5 * time.Minute,
	15 * time.Minute,
	1 * time.Hour,
	4 * time.Hour,
}

func (s *Server) sendDeviceAPI(ctx context.Context, cfg apiconnector.ClientConfig, eventID, eventType string, body []byte, now time.Time) (apiconnector.SendResult, error) {
	if s != nil && s.DeviceAPISendFunc != nil {
		return s.DeviceAPISendFunc(ctx, cfg, eventID, eventType, body, now)
	}
	return apiconnector.Send(ctx, cfg, eventID, eventType, body, now)
}

// DeviceSyncWorker polls for new OMBReports and scheduled sync windows,
// enqueues device envelopes into device_api_outbox, and delivers pending items
// with exponential backoff and retry-after handling.
type DeviceSyncWorker struct {
	server *Server
	wakeCh chan struct{}

	mu           sync.Mutex
	lastPrune    time.Time
	lastErrEvent time.Time
}

// NewDeviceSyncWorker constructs a background device API sync worker.
func NewDeviceSyncWorker(s *Server) *DeviceSyncWorker {
	return &DeviceSyncWorker{
		server: s,
		wakeCh: make(chan struct{}, 1),
	}
}

// Wake triggers an immediate check pass without blocking the caller.
func (w *DeviceSyncWorker) Wake() {
	if w == nil || w.wakeCh == nil {
		return
	}
	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
}

// Start launches the background 15-second sync loop until ctx is cancelled.
func (w *DeviceSyncWorker) Start(ctx context.Context) {
	go func() {
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				tickCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				w.CheckOnce(tickCtx, time.Now())
				cancel()
				timer.Reset(15 * time.Second)
			case <-w.wakeCh:
				tickCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				w.CheckOnce(tickCtx, time.Now())
				cancel()
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(15 * time.Second)
			}
		}
	}()
}

// CheckOnce runs one pass of outbox pruning, cursor initialization, report/scheduled
// enqueueing, and pending outbox delivery.
func (w *DeviceSyncWorker) CheckOnce(ctx context.Context, now time.Time) {
	if w == nil || w.server == nil {
		return
	}
	ds := w.server.deviceAPIStore()
	if ds == nil {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	// 1. Periodic outbox cleanup every 12 hours.
	if w.lastPrune.IsZero() || now.Sub(w.lastPrune) >= 12*time.Hour {
		_ = ds.PruneDeviceAPIOutbox(ctx, now.UTC().Add(-deviceAPIOutboxRetention))
		w.lastPrune = now
	}

	// 2. Load config and secrets; exit if disabled or invalid.
	rec, cfg, sec, err := w.server.loadDeviceAPIConfigAndSecrets(ctx)
	if err != nil || !rec.Enabled {
		return
	}
	appVersion := w.server.releaseInfo().Version
	clientCfg := cfg.ToClientConfig(sec, appVersion)
	if err := apiconnector.ValidateConfig(clientCfg); err != nil {
		return
	}

	// 3. Safe startup: initialize report cursor to current max without storming historical reports,
	//    still draining any manually enqueued pending outbox items.
	curReportID := rec.LastSyncedReportID
	if curReportID == 0 {
		maxRep, maxErr := ds.MaxMachineReportID(ctx)
		if maxErr != nil {
			w.processOutbox(ctx, ds, clientCfg, now)
			return
		}
		if maxRep > 0 {
			_ = ds.UpdateDeviceAPICursors(ctx, maxRep, nil)
			w.processOutbox(ctx, ds, clientCfg, now)
			return
		}
	}

	type machineLister interface {
		Machines(context.Context) ([]MachineInfo, error)
	}
	ml, _ := w.server.Store.(machineLister)

	newReportCursor := curReportID
	var newScheduledAt *time.Time

	if ml != nil && (cfg.SendOnReport || cfg.ScheduledEnabled) {
		if machines, merr := ml.Machines(ctx); merr == nil {
			attPolicy := w.server.machineAttentionPolicy(ctx)

			// 4. Automatic send on new OMBReport.
			if cfg.SendOnReport {
				var pending []MachineInfo
				for _, m := range machines {
					if m.LastReportID > curReportID {
						pending = append(pending, m)
					}
				}
				sort.Slice(pending, func(i, j int) bool { return pending[i].LastReportID < pending[j].LastReportID })
				for _, m := range pending {
					rep := w.fetchInstallReport(ctx, m)
					att := EvaluateMachineAttention(m, attPolicy, langRU)
					env := BuildDeviceEnvelope(cfg, appVersion, m, rep, att, apiconnector.EventInstallReport, now)
					payload, jerr := json.Marshal(env)
					if jerr != nil {
						continue
					}
					if _, _, qerr := ds.EnqueueDeviceAPIOutbox(ctx, DeviceAPIOutboxItem{
						EventID:      env.EventID,
						EventType:    env.EventType,
						MachineID:    m.ID,
						MachineLabel: machineOutboxLabel(m),
						ReportID:     m.LastReportID,
						PayloadHash:  apiconnector.ComputePayloadHash(env),
						PayloadJSON:  payload,
						Status:       DeviceAPIOutboxPending,
						NextRetryAt:  now.UTC(),
						TriggeredBy:  "auto",
					}); qerr != nil {
						break
					}
					if m.LastReportID > newReportCursor {
						newReportCursor = m.LastReportID
					}
				}
			}

			// 5. Periodic scheduled sync.
			if cfg.ScheduledEnabled {
				interval := time.Duration(cfg.ScheduledIntervalMinutes) * time.Minute
				due := rec.LastScheduledSyncAt == nil || rec.LastScheduledSyncAt.IsZero() || now.Sub(*rec.LastScheduledSyncAt) >= interval
				if due {
					var withReport []MachineInfo
					for _, m := range machines {
						if m.LastReportID > 0 {
							withReport = append(withReport, m)
						}
					}
					sort.Slice(withReport, func(i, j int) bool { return withReport[i].ID < withReport[j].ID })
					for _, m := range withReport {
						rep := w.fetchInstallReport(ctx, m)
						att := EvaluateMachineAttention(m, attPolicy, langRU)
						env := BuildDeviceEnvelope(cfg, appVersion, m, rep, att, apiconnector.EventScheduledSync, now)
						payloadHash := apiconnector.ComputePayloadHash(env)
						if cfg.ScheduledOnlyChanged {
							lastHash, herr := ds.LastDeliveredDeviceAPIHash(ctx, m.ID)
							if herr == nil && lastHash != "" && lastHash == payloadHash {
								continue
							}
						}
						payload, jerr := json.Marshal(env)
						if jerr != nil {
							continue
						}
						_, _, _ = ds.EnqueueDeviceAPIOutbox(ctx, DeviceAPIOutboxItem{
							EventID:      env.EventID,
							EventType:    env.EventType,
							MachineID:    m.ID,
							MachineLabel: machineOutboxLabel(m),
							ReportID:     m.LastReportID,
							PayloadHash:  payloadHash,
							PayloadJSON:  payload,
							Status:       DeviceAPIOutboxPending,
							NextRetryAt:  now.UTC(),
							TriggeredBy:  "schedule",
						})
					}
					ts := now.UTC()
					newScheduledAt = &ts
				}
			}
		}
	}

	if newReportCursor > curReportID || newScheduledAt != nil {
		_ = ds.UpdateDeviceAPICursors(ctx, newReportCursor, newScheduledAt)
	}

	// 6. Deliver pending outbox batch.
	w.processOutbox(ctx, ds, clientCfg, now)
}

func (w *DeviceSyncWorker) fetchInstallReport(ctx context.Context, m MachineInfo) *boot.InstallReportRecord {
	if w.server.Boot == nil || m.LastReportID <= 0 {
		return nil
	}
	rep, err := w.server.Boot.InstallReportByID(ctx, m.EffectiveKey(), m.LastReportID)
	if err != nil {
		return nil
	}
	return rep
}

func (w *DeviceSyncWorker) processOutbox(ctx context.Context, ds DeviceAPIStore, clientCfg apiconnector.ClientConfig, now time.Time) {
	items, err := ds.ListPendingDeviceAPIOutbox(ctx, now.UTC(), deviceAPIOutboxBatchSize)
	if err != nil {
		return
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		_, _ = w.deliverItemLocked(ctx, ds, clientCfg, item, now)
	}
}

// DeliverItem attempts a single HTTP delivery of a queued outbox item under
// the worker mutex so concurrent HTTP callers cannot race with CheckOnce.
func (w *DeviceSyncWorker) DeliverItem(
	ctx context.Context,
	ds DeviceAPIStore,
	clientCfg apiconnector.ClientConfig,
	item DeviceAPIOutboxItem,
	now time.Time,
) (apiconnector.SendResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.deliverItemLocked(ctx, ds, clientCfg, item, now)
}

func (w *DeviceSyncWorker) deliverItemLocked(
	ctx context.Context,
	ds DeviceAPIStore,
	clientCfg apiconnector.ClientConfig,
	item DeviceAPIOutboxItem,
	now time.Time,
) (apiconnector.SendResult, error) {
	if now.IsZero() {
		now = time.Now()
	}
	body := refreshEnvelopeSentAt(item.PayloadJSON, now)
	res, err := w.server.sendDeviceAPI(ctx, clientCfg, item.EventID, item.EventType, body, now)
	if err == nil {
		_ = ds.MarkDeviceAPIOutboxDelivered(ctx, item.ID, res.HTTPStatus, now.UTC())
		return res, nil
	}

	nextAttempt := item.Attempts + 1
	errMsg := err.Error()
	if res.Retryable && nextAttempt < deviceAPIMaxAttempts {
		delay := deviceAPIBackoffDelay(nextAttempt, res.RetryAfter)
		nextRetryAt := now.UTC().Add(delay)
		_ = ds.MarkDeviceAPIOutboxRetry(ctx, item.ID, nextAttempt, nextRetryAt, res.HTTPStatus, errMsg)
		return res, err
	}

	_ = ds.MarkDeviceAPIOutboxFailed(ctx, item.ID, nextAttempt, res.HTTPStatus, errMsg)
	w.recordDeliveryFailureEventLocked(ctx, item, errMsg, now)
	return res, err
}

func (w *DeviceSyncWorker) recordDeliveryFailureEventLocked(ctx context.Context, item DeviceAPIOutboxItem, errMsg string, now time.Time) {
	if !w.lastErrEvent.IsZero() && now.Sub(w.lastErrEvent) < deviceAPIErrorCooldown {
		return
	}
	w.lastErrEvent = now
	label := strings.TrimSpace(item.MachineLabel)
	if label == "" {
		label = item.EventID
	}
	w.server.recordSystemEvent(ctx, SystemEvent{
		OccurredAt: now.UTC(),
		Severity:   "warning",
		Category:   "api",
		SourceKey:  "device_api:delivery",
		Title:      "Ошибка отправки снимка устройства во внешний API",
		Detail:     fmt.Sprintf("%s (%s): %s", label, item.EventType, errMsg),
		Link:       "/integrations",
	})
}

func refreshEnvelopeSentAt(raw []byte, now time.Time) []byte {
	if len(raw) == 0 {
		return raw
	}
	var env apiconnector.DeviceEnvelope
	if err := json.Unmarshal(raw, &env); err != nil || env.SchemaVersion == "" {
		return raw
	}
	env.SentAt = now.UTC()
	updated, err := json.Marshal(env)
	if err != nil {
		return raw
	}
	return updated
}

func deviceAPIBackoffDelay(attempt int, retryAfter time.Duration) time.Duration {
	idx := attempt - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(deviceAPIBackoff) {
		idx = len(deviceAPIBackoff) - 1
	}
	delay := deviceAPIBackoff[idx]
	if retryAfter > delay {
		delay = retryAfter
	}
	if delay > apiconnector.MaxRetryAfter {
		delay = apiconnector.MaxRetryAfter
	}
	return delay
}
