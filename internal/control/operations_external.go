package control

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"omb/internal/images"
	"omb/internal/update"
)

const (
	operationsActivePoll = 2 * time.Second
	operationsIdlePoll   = 15 * time.Second
)

type operationExternalState struct {
	pollMu         sync.Mutex
	scanPollMu     sync.Mutex
	rebindMu       sync.Mutex
	retryAfter     map[string]time.Time
	rebindFailures map[string]int

	mu              sync.Mutex
	migrations      []Operation
	migrationStarts map[string]time.Time
	canceling       map[string]struct{}
	scans           map[int64]Operation
	hashIndex       Operation
	hashStatus      *images.HashIndexStatus
	update          Operation
	recent          []Operation
}

func (c *OperationCenter) Start(ctx context.Context) {
	c.startOnce.Do(func() {
		c.runner.setServiceContext(ctx)
		go c.pollExternal(ctx)
	})
}

func (c *OperationCenter) NotifyExternal() {
	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *OperationCenter) pollExternal(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.notify:
			timer.Reset(150 * time.Millisecond)
			continue
		case <-timer.C:
			c.syncExternal(ctx, true)
		}
		interval := operationsIdlePoll
		if c.external.hasActive() {
			interval = operationsActivePoll
		}
		timer.Reset(interval)
	}
}

// SyncExternalNow runs one bounded refresh. The HTTP status handlers never call it.
func (c *OperationCenter) SyncExternalNow(ctx context.Context) {
	c.syncExternal(ctx, false)
}

func (c *OperationCenter) syncExternal(ctx context.Context, background bool) {
	if !isNilProvider(c.server.Images) && c.external.scanPollMu.TryLock() {
		if background {
			go c.pollScans(ctx)
		} else {
			c.pollScans(ctx)
		}
	}
	ready := c.pollSources(ctx)
	if len(ready) == 0 || !c.external.rebindMu.TryLock() {
		return
	}

	finalize := func() {
		defer c.external.rebindMu.Unlock()
		c.finalizeMigrations(ctx, ready)
		if ctx.Err() != nil {
			return
		}
		c.external.pollMu.Lock()
		defer c.external.pollMu.Unlock()
		started := time.Now()
		if jobs, err := c.listMigrations(ctx); err == nil {
			c.external.setMigrations(jobs, started)
		}
	}
	if background {
		go finalize()
	} else {
		finalize()
	}
}

func (c *OperationCenter) pollSources(ctx context.Context) []string {
	if !c.external.pollMu.TryLock() {
		return nil
	}
	defer c.external.pollMu.Unlock()
	if ctx.Err() != nil {
		return nil
	}

	if status, code := c.server.currentUpdate(ctx); code == http.StatusOK {
		c.external.setUpdate(status, time.Now())
	}
	if isNilProvider(c.server.Images) {
		return nil
	}
	if provider, ok := c.server.Images.(hashIndexStatusClient); ok {
		queryCtx, cancel := context.WithTimeout(ctx, operationsActivePoll)
		status, err := provider.HashIndexStatus(queryCtx)
		cancel()
		if err == nil {
			c.external.setHashIndex(status, time.Now())
		}
	}

	started := time.Now()
	jobs, err := c.listMigrations(ctx)
	if err != nil {
		return nil
	}
	c.external.setMigrations(jobs, started)
	var ready []string
	for _, job := range jobs {
		if job != nil && job.State == "ready_to_rebind" {
			ready = append(ready, job.ID)
		}
	}
	return ready
}

func (c *OperationCenter) pollScans(ctx context.Context) {
	defer c.external.scanPollMu.Unlock()
	// Catalog allows slow mounts three seconds to report available space.
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	catalog, err := c.server.Images.Catalog(queryCtx)
	cancel()
	if err == nil {
		c.external.setScans(catalog.Storages, time.Now())
	}
}

func (c *OperationCenter) listMigrations(ctx context.Context) ([]*images.MigrationJob, error) {
	queryCtx, cancel := context.WithTimeout(ctx, operationsActivePoll)
	defer cancel()
	return c.server.Images.ListMigrations(queryCtx)
}

func (c *OperationCenter) finalizeMigrations(ctx context.Context, ready []string) {
	coord := c.server.migrationCoordinator()
	if coord == nil || coord.store.Pool == nil {
		return
	}

	retry := c.external.retryAfter
	failures := c.external.rebindFailures
	nextRetry := make(map[string]time.Time, len(retry))
	nextFailures := make(map[string]int, len(failures))
	for _, id := range ready {
		if ctx.Err() != nil {
			break
		}
		if until := retry[id]; time.Now().Before(until) {
			nextRetry[id] = until
			if n := failures[id]; n > 0 {
				nextFailures[id] = n
			}
			continue
		}

		jobCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		err := coord.ProcessCompletedMigration(jobCtx, id)
		cancel()
		if err != nil {
			n := failures[id] + 1
			if n >= 3 && !isNilProvider(c.server.Images) {
				failCtx, failCancel := context.WithTimeout(ctx, 10*time.Second)
				_ = c.server.Images.FailMigration(failCtx, id, err.Error())
				failCancel()
			} else {
				nextRetry[id] = time.Now().Add(operationsIdlePoll)
				nextFailures[id] = n
			}
			if ctx.Err() == nil {
				log.Printf("image migration %s completion failed: %v", id, err)
			}
		}
	}
	c.external.retryAfter = nextRetry
	c.external.rebindFailures = nextFailures
}

func (c *OperationCenter) cancelMigration(ctx context.Context, user User, id string) error {
	if !Allowed(user.Role, "delete") {
		return errOperationForbidden
	}
	coord := c.server.migrationCoordinator()
	if coord == nil || coord.store.Pool == nil {
		return errOperationUnavailable
	}
	jobs, err := c.listMigrations(ctx)
	if err != nil {
		return errOperationUnavailable
	}
	for _, job := range jobs {
		if job == nil || job.ID != id {
			continue
		}
		if (job.State != "copying" && job.State != "ready_to_rebind") || !c.external.beginCancelMigration(id) {
			return errOperationConflict
		}
		current := *job
		if err := coord.CancelMigration(ctx, user, id); err != nil {
			c.external.abortCancelMigration(id)
			return errOperationConflict
		}
		c.external.showCancelingMigration(&current)
		c.NotifyExternal()
		return nil
	}
	return errOperationNotFound
}

func (e *operationExternalState) beginCancelMigration(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, pending := e.canceling["mig:"+id]; pending {
		return false
	}
	if e.canceling == nil {
		e.canceling = make(map[string]struct{})
	}
	e.canceling["mig:"+id] = struct{}{}
	return true
}

func (e *operationExternalState) abortCancelMigration(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.canceling, "mig:"+id)
}

func (e *operationExternalState) showCancelingMigration(job *images.MigrationJob) {
	e.mu.Lock()
	defer e.mu.Unlock()
	op, _ := migrationOperation(job, time.Now())
	if _, pending := e.canceling[op.ID]; !pending {
		return
	}
	for _, current := range e.migrations {
		if current.ID == op.ID {
			return
		}
	}
	e.migrations = append(e.migrations, op)
}

func (e *operationExternalState) hasActive() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.scans) > 0 || e.hashIndex.State == "running" || e.update.State == "running" {
		return true
	}
	for _, op := range e.migrations {
		if op.State == "running" {
			return true
		}
	}
	return false
}

func (e *operationExternalState) operations(now time.Time) []Operation {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recent = pruneOperationHistory(e.recent, now)
	items := make([]Operation, 0, len(e.migrations)+len(e.scans)+len(e.recent)+2)
	for _, op := range e.migrations {
		if _, pending := e.canceling[op.ID]; pending && op.Stage == "copying" {
			op.Stage, op.StageLabel, op.Cancelable = "canceling", "Отмена перемещения", false
		}
		items = append(items, op.clone())
	}
	for _, op := range e.recent {
		items = append(items, op.clone())
	}
	for _, op := range e.scans {
		items = append(items, op.clone())
	}
	for _, op := range []Operation{e.hashIndex, e.update} {
		if op.ID != "" && (op.FinishedAt == nil || now.Sub(*op.FinishedAt) < operationHistoryTTL) {
			items = append(items, op.clone())
		}
	}
	return items
}

func (e *operationExternalState) recordMigrationStart(job *images.MigrationJob, now time.Time) {
	if job == nil {
		return
	}
	op, ok := migrationOperation(job, now)
	if !ok || op.FinishedAt != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, list := range [][]Operation{e.migrations, e.recent} {
		for _, current := range list {
			if current.ID == op.ID {
				return
			}
		}
	}
	if e.migrationStarts == nil {
		e.migrationStarts = make(map[string]time.Time)
	}
	e.migrationStarts[op.ID] = now
	e.migrations = append(e.migrations, op)
}

func (e *operationExternalState) setMigrations(jobs []*images.MigrationJob, pollStarted time.Time) {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recent = pruneOperationHistory(e.recent, now)
	seen := make(map[string]struct{}, len(e.recent))
	for _, op := range e.recent {
		seen[op.ID] = struct{}{}
	}
	ops := make([]Operation, 0, len(jobs))
	copying := make(map[string]struct{})
	for _, job := range jobs {
		if job == nil {
			continue
		}
		if op, ok := migrationOperation(job, now); ok {
			delete(e.migrationStarts, op.ID)
			if op.Stage == "copying" {
				copying[op.ID] = struct{}{}
			}
			if op.FinishedAt == nil {
				ops = append(ops, op)
			} else if now.Sub(*op.FinishedAt) < operationHistoryTTL {
				if _, alreadySeen := seen[op.ID]; !alreadySeen {
					e.recent = append(e.recent, op)
					seen[op.ID] = struct{}{}
				}
			}
		}
	}
	for id := range e.canceling {
		if _, ok := copying[id]; !ok {
			delete(e.canceling, id)
		}
	}
	// A list requested before registration cannot settle the new migration.
	for _, op := range e.migrations {
		if started, fresh := e.migrationStarts[op.ID]; fresh {
			if pollStarted.Before(started) {
				ops = append(ops, op)
				continue
			}
			delete(e.migrationStarts, op.ID)
		}
	}
	e.migrations = ops
}

func migrationOperation(job *images.MigrationJob, now time.Time) (Operation, bool) {
	op := Operation{
		ID: "mig:" + job.ID, Kind: "migration", Category: "images", Title: "Перемещение образа",
		Object: job.Path, Stage: job.State, Percent: job.Percent, StartedAt: operationTime(job.StartedAt),
		Error: job.Error, BytesDone: job.CopiedBytes, BytesTotal: job.TotalBytes, SpeedBPS: job.SpeedBytesPerSec,
		Meta: map[string]string{
			"storage_id": strconv.FormatInt(job.SourceStorageID, 10), "path": job.Path,
			"target_storage_id": strconv.FormatInt(job.TargetStorageID, 10),
		},
		Cancelable: job.State == "copying" || job.State == "ready_to_rebind", cancelPermission: "delete",
	}
	switch job.State {
	case "copying":
		op.State, op.StageLabel = "running", "Копирование образа"
	case "ready_to_rebind", "rebinding":
		op.State, op.StageLabel = "running", "Перепривязка образа"
	case "completed":
		op.State, op.Percent = "done", 100
	case "failed":
		op.State = "error"
	case "canceled":
		op.State = "canceled"
	default:
		return Operation{}, false
	}
	if operationRank(op) == 2 {
		op.FinishedAt = operationTime(job.UpdatedAt)
		if op.FinishedAt == nil {
			op.FinishedAt = operationTime(now)
			op.finishedAtEstimated = true
		}
	}
	return op, true
}

func (e *operationExternalState) setScans(storages []images.Storage, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	scans := make(map[int64]Operation)
	for _, storage := range storages {
		previous, tracked := e.scans[storage.ID]
		if storage.State != "scanning" {
			if tracked {
				e.finishScan(previous, storage, now)
			}
			continue
		}
		if !tracked {
			id := strconv.FormatInt(storage.ID, 10)
			previous = Operation{
				ID: fmt.Sprintf("scan:%s:%d", id, now.UnixNano()), Kind: "storage_scan", Category: "storages",
				Title: "Сканирование хранилища", Object: storage.Name, State: "running", Percent: -1,
				StartedAt: operationTime(now), Meta: map[string]string{"storage_id": id},
			}
		}
		scans[storage.ID] = previous
	}
	e.scans = scans
}

func (e *operationExternalState) finishScan(op Operation, storage images.Storage, now time.Time) {
	op.State, op.Percent = "done", 100
	if storage.State != "ready" {
		op.State, op.Percent, op.Error = "error", -1, storage.Error
	} else if storage.LastScanAt != nil && !storage.LastScanAt.IsZero() {
		e.finish(op, *storage.LastScanAt)
		return
	}
	op.finishedAtEstimated = true
	e.finish(op, now)
}

func (e *operationExternalState) hashIndexSnapshot() *images.HashIndexStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hashStatus
}

func (e *operationExternalState) setHashIndex(status images.HashIndexStatus, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hashStatus = &status
	if status.State != "running" && status.State != "paused" {
		if e.hashIndex.ID != "" {
			e.hashIndex.State, e.hashIndex.Percent = "done", 100
			if status.State == "disabled" {
				e.hashIndex.State, e.hashIndex.Percent = "canceled", -1
			}
			e.hashIndex.finishedAtEstimated = true
			e.finish(e.hashIndex, now)
			e.hashIndex = Operation{}
		}
		return
	}
	op := e.hashIndex
	if op.ID == "" {
		op = Operation{
			ID: fmt.Sprintf("hash:%d", now.UnixNano()), Kind: "hash_index", Category: "images",
			Title: "Индексация SHA-256", StartedAt: operationTime(now),
		}
	}
	op.State, op.Percent, op.ItemsDone, op.ItemsTotal = status.State, -1, status.IndexedCount, status.TotalCount
	op.Object, op.BytesDone, op.BytesTotal, op.SpeedBPS, op.Meta = "", 0, 0, 0, nil
	if current := status.Current; current != nil {
		op.Object, op.Percent = current.Path, current.Percent
		op.BytesDone, op.BytesTotal, op.SpeedBPS = current.BytesDone, current.Size, current.SpeedBPS
		op.Meta = map[string]string{"storage_id": strconv.FormatInt(current.StorageID, 10), "path": current.Path}
	}
	e.hashIndex = op
}

func (e *operationExternalState) setUpdate(status update.Status, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	id := "update:" + status.ID
	if status.State == "recovery_required" && status.ID == "" {
		id = "update:recovery"
	}
	state := ""
	switch status.State {
	case "checking", "installing":
		state = "running"
	case "ready":
		state = "paused"
	case "installed":
		state = "done"
	case "failed", "rolled_back", "rejected", "recovery_required":
		state = "error"
	}
	if status.State == "idle" {
		if e.update.FinishedAt != nil && e.update.ID != "update:recovery" {
			e.finish(e.update, *e.update.FinishedAt)
		}
		e.update = Operation{}
	}
	if state == "" || id == "update:" {
		return
	}

	op := e.update
	if op.ID != id {
		if op.FinishedAt != nil {
			e.finish(op, *op.FinishedAt)
		}
		op = Operation{
			ID: id, Kind: "system_update", Category: "system", Title: "Обновление сервера OMB", Percent: -1,
			redactForNonAdmin: true,
			Actions:           []OperationAction{{Kind: "link", Label: "Система", Href: "/system"}},
		}
	}
	errText := status.Detail
	if errText == "" {
		errText = status.Reason
	}
	op.State, op.Stage, op.StageLabel, op.Error = state, status.State, status.Phase, errText
	op.Object, op.Detail = "", status.Release.Target
	if operationRank(op) == 2 {
		op.Object, op.Detail = op.Detail, ""
	}
	if state == "running" && op.StartedAt == nil {
		op.StartedAt = operationTime(now)
	}
	switch {
	case operationRank(op) < 2 || status.State == "recovery_required":
		op.FinishedAt, op.finishedAtEstimated = nil, false
	case status.FinishedAt != nil && !status.FinishedAt.IsZero():
		op.FinishedAt, op.finishedAtEstimated = operationTime(*status.FinishedAt), false
	case op.FinishedAt == nil || !op.finishedAtEstimated:
		op.FinishedAt, op.finishedAtEstimated = operationTime(now), true
	}
	e.update = op
}

func (e *operationExternalState) finish(op Operation, at time.Time) {
	op.FinishedAt = operationTime(at)
	e.recent = append(e.recent, op)
}
