package control

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
	"time"
)

const (
	operationHistoryTTL = 30 * time.Minute
	maxTaskHistory      = 24
)

var taskLaneTimeouts = map[string]time.Duration{
	"menu":             5 * time.Minute,
	"network":          5 * time.Minute,
	"storage_recovery": 5 * time.Minute,
	"storage":          3 * time.Minute,
	"usb":              20 * time.Minute,
	"drivers":          10 * time.Minute,
	"batch":            15 * time.Minute,
}

type TaskRequest struct {
	Lane            string
	DedupKey        string
	Kind            string
	Category        string
	Title           string
	Object          string
	Author          string
	EventLink       string
	EventKey        string
	Permission      string
	Cancelable      bool
	ItemsTotal      int
	RememberReceipt bool
	Meta            map[string]string
	Run             func(context.Context, *TaskProgress) (TaskResult, error)
	Cleanup         func() // releases input owned by an accepted task
}

type TaskResult struct {
	Detail  string
	Actions []OperationAction
	Meta    map[string]string
}

type taskEntry struct {
	request     TaskRequest
	operation   Operation
	eventLogged bool
}

type taskLane struct {
	done   chan struct{}
	active *taskEntry
	queue  []*taskEntry
}

type TaskRunner struct {
	mu      sync.Mutex
	lanes   map[string]*taskLane
	recent  []Operation
	pending int
	idle    chan struct{}
	service context.Context
	now     func() time.Time
	onError func(context.Context, Operation, TaskRequest, error)
}

func newTaskRunner(now func() time.Time, onError func(context.Context, Operation, TaskRequest, error)) *TaskRunner {
	idle := make(chan struct{})
	close(idle)
	return &TaskRunner{lanes: make(map[string]*taskLane), idle: idle, service: context.Background(), now: now, onError: onError}
}

func (r *TaskRunner) setServiceContext(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.service = ctx
}

func (r *TaskRunner) Enqueue(req TaskRequest) (id string, duplicate bool, err error) {
	if _, found := taskLaneTimeouts[req.Lane]; !found || req.Run == nil {
		return "", false, fmt.Errorf("invalid operation task for lane %q", req.Lane)
	}
	if req.Cancelable && !Allowed("admin", req.Permission) {
		return "", false, errors.New("cancelable operation requires a permission")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.service.Err(); err != nil {
		return "", false, err
	}
	receiptKey := ""
	if req.RememberReceipt && req.DedupKey != "" {
		receiptKey = req.DedupKey
		r.recent = pruneOperationHistory(r.recent, r.now())
		for _, op := range r.recent {
			if op.receiptKey == receiptKey {
				return op.ID, true, nil
			}
		}
	}
	lane := r.lanes[req.Lane]
	if lane == nil {
		lane = &taskLane{done: make(chan struct{})}
		r.lanes[req.Lane] = lane
		go r.work(req.Lane, lane)
	}
	if req.DedupKey != "" {
		if lane.active != nil && lane.active.request.DedupKey == req.DedupKey {
			return lane.active.operation.ID, true, nil
		}
		for _, task := range lane.queue {
			if task.request.DedupKey == req.DedupKey {
				return task.operation.ID, true, nil
			}
		}
	}
	id = "task:" + rand.Text()
	lane.queue = append(lane.queue, &taskEntry{request: req, operation: Operation{
		ID: id, Kind: req.Kind, Category: req.Category, Title: req.Title, Object: req.Object,
		State: "queued", Author: req.Author, Percent: -1, QueuedAt: operationTime(r.now()),
		Cancelable: req.Cancelable, cancelPermission: req.Permission, ItemsTotal: req.ItemsTotal, Meta: maps.Clone(req.Meta), receiptKey: receiptKey,
	}})
	if r.pending == 0 {
		r.idle = make(chan struct{})
	}
	r.pending++
	return id, false, nil
}

func (r *TaskRunner) work(name string, lane *taskLane) {
	for {
		r.mu.Lock()
		if len(lane.queue) == 0 {
			close(lane.done)
			delete(r.lanes, name)
			r.mu.Unlock()
			return
		}
		task := lane.queue[0]
		lane.queue[0] = nil
		lane.queue = lane.queue[1:]
		lane.active = task
		task.operation.State = "running"
		task.operation.Cancelable = false
		task.operation.StartedAt = operationTime(r.now())
		service := r.service
		r.mu.Unlock()

		result, err := runOperationTask(service, taskLaneTimeouts[name], task.request.Run, &TaskProgress{runner: r, task: task})
		if task.request.Cleanup != nil {
			task.request.Cleanup()
		}
		state := "done"
		if err != nil {
			state = "error"
			if errors.Is(err, context.Canceled) && service.Err() != nil {
				state = "canceled"
			}
			r.mu.Lock()
			op, logged := task.operation, task.eventLogged
			r.mu.Unlock()
			if state == "error" && !logged && r.onError != nil {
				eventCtx, cancel := context.WithTimeout(context.WithoutCancel(service), 2*time.Second)
				r.onError(eventCtx, op, task.request, err)
				cancel()
			}
		}

		r.mu.Lock()
		task.operation.State = state
		if result.Detail != "" {
			task.operation.Detail = result.Detail
		}
		task.operation.Actions = slices.Clone(result.Actions)
		if task.operation.Meta == nil {
			task.operation.Meta = result.Meta
		} else {
			maps.Copy(task.operation.Meta, result.Meta)
		}
		if state == "error" {
			task.operation.Error = err.Error()
		}
		lane.active = nil
		r.finishLocked(task.operation)
		r.mu.Unlock()
	}
}

func runOperationTask(service context.Context, timeout time.Duration, run func(context.Context, *TaskProgress) (TaskResult, error), progress *TaskProgress) (result TaskResult, err error) {
	defer func() {
		if panicValue := recover(); panicValue != nil {
			log.Printf("background operation %s panicked", progress.task.operation.ID)
			err = errors.New("Сбой фоновой операции")
		}
	}()
	ctx, cancel := context.WithTimeout(service, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return TaskResult{}, err
	}
	return run(ctx, progress)
}

func (r *TaskRunner) finishLocked(op Operation) {
	op.FinishedAt = operationTime(r.now())
	r.recent = pruneOperationHistory(r.recent, *op.FinishedAt)
	r.recent = append(r.recent, op.clone())
	if len(r.recent) > maxTaskHistory {
		r.recent = slices.Delete(r.recent, 0, len(r.recent)-maxTaskHistory)
	}
	r.pending--
	if r.pending == 0 {
		close(r.idle)
	}
}

func (r *TaskRunner) LaneBusy(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	lane := r.lanes[name]
	return lane != nil && (lane.active != nil || len(lane.queue) > 0)
}

func (r *TaskRunner) waitLaneIdle(ctx context.Context, name string) error {
	r.mu.Lock()
	lane := r.lanes[name]
	r.mu.Unlock()
	if lane == nil {
		return ctx.Err()
	}
	select {
	case <-lane.done:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *TaskRunner) WaitIdle(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		r.mu.Lock()
		if r.pending == 0 {
			r.mu.Unlock()
			return true
		}
		idle := r.idle
		r.mu.Unlock()
		select {
		case <-idle:
		case <-timer.C:
			return false
		}
	}
}

func (r *TaskRunner) Cancel(id string) (found bool, canceled bool) {
	err := r.cancel(id, "admin")
	return !errors.Is(err, errOperationNotFound), err == nil
}

func (r *TaskRunner) cancel(id, role string) error {
	r.mu.Lock()
	var cleanup func()
	defer func() {
		r.mu.Unlock()
		if cleanup != nil {
			cleanup()
		}
	}()
	for _, lane := range r.lanes {
		if lane.active != nil && lane.active.operation.ID == id {
			return lane.active.operation.checkCancel(role)
		}
		for index, task := range lane.queue {
			if task.operation.ID != id {
				continue
			}
			if err := task.operation.checkCancel(role); err != nil {
				return err
			}
			lane.queue = slices.Delete(lane.queue, index, index+1)
			cleanup = task.request.Cleanup
			task.operation.State = "canceled"
			task.operation.Cancelable = false
			r.finishLocked(task.operation)
			return nil
		}
	}
	r.recent = pruneOperationHistory(r.recent, r.now())
	for _, task := range r.recent {
		if task.ID == id {
			return task.checkCancel(role)
		}
	}
	return errOperationNotFound
}

func (r *TaskRunner) discardQueued() {
	var queued []*taskEntry
	r.mu.Lock()
	for _, lane := range r.lanes {
		queued = append(queued, lane.queue...)
		lane.queue = nil
	}
	r.mu.Unlock()
	for _, task := range queued {
		if task.request.Cleanup != nil {
			task.request.Cleanup()
		}
		task.operation.State = "canceled"
		task.operation.Cancelable = false
		r.mu.Lock()
		r.finishLocked(task.operation)
		r.mu.Unlock()
	}
}

func (r *TaskRunner) operations() []Operation {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recent = pruneOperationHistory(r.recent, r.now())
	items := make([]Operation, 0, r.pending+len(r.recent))
	for _, lane := range r.lanes {
		if lane.active != nil {
			items = append(items, lane.active.operation.clone())
		}
		for _, task := range lane.queue {
			items = append(items, task.operation.clone())
		}
	}
	for _, op := range r.recent {
		items = append(items, op.clone())
	}
	return items
}

type TaskProgress struct {
	runner *TaskRunner
	task   *taskEntry
}

func (p *TaskProgress) SetStage(stage, label string) {
	p.runner.mu.Lock()
	defer p.runner.mu.Unlock()
	p.task.operation.Stage = stage
	p.task.operation.StageLabel = label
}

func (p *TaskProgress) SetDetail(detail string) {
	p.runner.mu.Lock()
	defer p.runner.mu.Unlock()
	p.task.operation.Detail = detail
}

func (p *TaskProgress) SetItems(done, total int) {
	p.runner.mu.Lock()
	defer p.runner.mu.Unlock()
	p.task.operation.ItemsDone = done
	p.task.operation.ItemsTotal = total
	if total > 0 {
		p.task.operation.Percent = max(0, min(100, int(float64(done)*100/float64(total))))
	}
}

func (p *TaskProgress) MarkEventLogged() {
	p.runner.mu.Lock()
	defer p.runner.mu.Unlock()
	p.task.eventLogged = true
}
