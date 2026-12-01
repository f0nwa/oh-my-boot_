package control

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"omb/internal/images"
)

type OperationAction struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Href   string `json:"href,omitempty"`
	Method string `json:"method,omitempty"`
}

type Operation struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Category   string            `json:"category"`
	Title      string            `json:"title"`
	Object     string            `json:"object,omitempty"`
	State      string            `json:"state"`
	Stage      string            `json:"stage,omitempty"`
	StageLabel string            `json:"stage_label,omitempty"`
	Detail     string            `json:"detail,omitempty"`
	Error      string            `json:"error,omitempty"`
	Author     string            `json:"author,omitempty"`
	Percent    int               `json:"percent"`
	BytesDone  int64             `json:"bytes_done,omitempty"`
	BytesTotal int64             `json:"bytes_total,omitempty"`
	SpeedBPS   int64             `json:"speed_bps,omitempty"`
	ItemsDone  int               `json:"items_done,omitempty"`
	ItemsTotal int               `json:"items_total,omitempty"`
	ElapsedSec int64             `json:"elapsed_sec"`
	QueuedAt   *time.Time        `json:"queued_at,omitempty"`
	StartedAt  *time.Time        `json:"started_at,omitempty"`
	FinishedAt *time.Time        `json:"finished_at,omitempty"`
	Cancelable bool              `json:"cancelable,omitempty"`
	CancelURL  string            `json:"cancel_url,omitempty"`
	Actions    []OperationAction `json:"actions,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`

	FinishedAtDisplay string `json:"finished_at_display,omitempty"`

	cancelPermission    string
	receiptKey          string
	redactForNonAdmin   bool
	finishedAtEstimated bool // Used for ordering and retention when the source has no completion time.
}

type OperationsHeaderSummary struct {
	Signature         string `json:"signature"`
	ActiveCount       int    `json:"active_count"`
	QueuedCount       int    `json:"queued_count"`
	ErrorCount        int    `json:"error_count"`
	DoneCount         int    `json:"done_count"`
	MenuPublishing    bool   `json:"menu_publishing"`
	MenuPublishAuthor string `json:"menu_publish_author,omitempty"`
}

func (s OperationsHeaderSummary) BusyCount() int {
	return s.ActiveCount + s.QueuedCount
}

func (s OperationsHeaderSummary) BadgeCount() int {
	if busy := s.BusyCount(); busy > 0 {
		return busy
	}
	return s.ErrorCount
}

type OperationsSnapshot struct {
	OperationsHeaderSummary
	Items     []Operation             `json:"items"`
	HashIndex *images.HashIndexStatus `json:"hash_index,omitempty"`
}

var (
	errOperationForbidden   = errors.New("operation forbidden")
	errOperationNotFound    = errors.New("operation not found")
	errOperationConflict    = errors.New("operation cannot be canceled")
	errOperationUnavailable = errors.New("operation service unavailable")
)

func operationTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	value = value.UTC()
	return &value
}

func (op Operation) clone() Operation {
	op.Actions = slices.Clone(op.Actions)
	op.Meta = maps.Clone(op.Meta)
	return op
}

func (op Operation) checkCancel(role string) error {
	if !Allowed(role, "images") || (op.cancelPermission != "" && !Allowed(role, op.cancelPermission)) {
		return errOperationForbidden
	}
	if !op.Cancelable || op.cancelPermission == "" {
		return errOperationConflict
	}
	return nil
}

func (op Operation) forViewer(role, lang string, now time.Time) Operation {
	if op.StartedAt != nil {
		end := now
		if op.FinishedAt != nil {
			end = *op.FinishedAt
		}
		op.ElapsedSec = max(0, int64(end.Sub(*op.StartedAt).Seconds()))
	}
	if op.FinishedAt != nil && !op.finishedAtEstimated {
		op.FinishedAtDisplay = op.FinishedAt.In(serverLocation()).Format("2006-01-02 15:04")
	}
	op.Cancelable = op.checkCancel(role) == nil
	if op.Cancelable {
		op.CancelURL = "/api/operations/" + url.PathEscape(op.ID) + "/cancel"
		op.Actions = append(op.Actions, OperationAction{Kind: "cancel", Label: "Отменить", Method: "POST", Href: op.CancelURL})
	}
	if (op.Kind == "image_inspect" || op.Kind == "install_prepare") && !Allowed(role, "images") {
		op.Actions = nil
	}
	if op.redactForNonAdmin && role != "admin" {
		op.Object, op.Author, op.Stage, op.StageLabel, op.Error, op.Detail = "", "", "", "", "", ""
		op.Meta, op.Actions = nil, nil
		op.Title = "Обновление сервера OMB"
		if op.State == "running" && op.Kind == "system_update" {
			op.Detail = "Обновляется сервер OMB"
		}
	}
	op.Title = translate(lang, op.Title)
	op.StageLabel = translate(lang, op.StageLabel)
	op.Detail = translate(lang, op.Detail)
	op.Error = translate(lang, op.Error)
	for i := range op.Actions {
		op.Actions[i].Label = translate(lang, op.Actions[i].Label)
	}
	return op
}

func pruneOperationHistory(history []Operation, now time.Time) []Operation {
	return slices.DeleteFunc(history, func(op Operation) bool {
		return op.FinishedAt != nil && now.Sub(*op.FinishedAt) >= operationHistoryTTL
	})
}

func operationRank(op Operation) int {
	switch op.State {
	case "running", "paused":
		return 0
	case "queued":
		return 1
	default:
		return 2
	}
}

func operationSortTime(op Operation) time.Time {
	for _, ts := range []*time.Time{op.FinishedAt, op.StartedAt, op.QueuedAt} {
		if ts != nil {
			return *ts
		}
	}
	return time.Time{}
}

type OperationCenter struct {
	server  *Server
	runner  *TaskRunner
	uploads *ActiveUploadTracker

	startOnce sync.Once
	notify    chan struct{}
	external  operationExternalState
}

func (s *Server) ops() *OperationCenter {
	s.opsOnce.Do(func() {
		s.opsCenter = &OperationCenter{
			server: s, uploads: newActiveUploadTracker(time.Now), notify: make(chan struct{}, 1),
			runner: newTaskRunner(time.Now, func(ctx context.Context, op Operation, req TaskRequest, err error) {
				sourceKey := req.EventKey
				if sourceKey == "" {
					sourceKey = op.ID
				}
				s.recordSystemEvent(ctx, SystemEvent{
					Severity: "error", Category: "task", SourceKey: sourceKey,
					Title: op.Title, Detail: err.Error(), Link: req.EventLink,
				})
			}),
		}
	})
	return s.opsCenter
}

func (s *Server) StartOperations(ctx context.Context) {
	s.ops().Start(ctx)
}

// ShutdownOperations releases queued inputs and waits for active tasks after
// the service context passed to StartOperations has been canceled.
func (s *Server) ShutdownOperations(timeout time.Duration) bool {
	runner := s.ops().runner
	runner.discardQueued()
	return runner.WaitIdle(timeout)
}

func (s *Server) WaitOperationsIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	return s.ops().runner.WaitIdle(time.Until(deadline)) &&
		s.installPrepareManager().WaitIdle(time.Until(deadline)) &&
		s.imageInspectManager().WaitIdle(time.Until(deadline))
}

func (c *OperationCenter) Snapshot(role, lang string) OperationsSnapshot {
	now := time.Now()
	items := c.collect(lang, now)
	summary := summarizeOperations(items, role)
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		rank := operationRank(a)
		if rank != operationRank(b) {
			return rank < operationRank(b)
		}
		at, bt := operationSortTime(a), operationSortTime(b)
		if !at.Equal(bt) {
			if rank == 1 {
				return at.Before(bt)
			}
			return at.After(bt)
		}
		return a.ID < b.ID
	})

	for i, item := range items {
		items[i] = item.forViewer(role, lang, now)
	}
	return OperationsSnapshot{OperationsHeaderSummary: summary, Items: items, HashIndex: c.external.hashIndexSnapshot()}
}

func (c *OperationCenter) HeaderSummary(role string) OperationsHeaderSummary {
	return summarizeOperations(c.collect(langRU, time.Now()), role)
}

func (c *OperationCenter) collect(lang string, now time.Time) []Operation {
	items := c.runner.operations()
	items = append(items, c.uploads.operations()...)
	items = c.appendExisting(items, lang)
	return append(items, c.external.operations(now)...)
}

func summarizeOperations(items []Operation, role string) OperationsHeaderSummary {
	var summary OperationsHeaderSummary
	var signature uint64
	itemHash := fnv.New64a()
	var menuOperation Operation
	for _, op := range items {
		switch op.State {
		case "running", "paused":
			summary.ActiveCount++
		case "queued":
			summary.QueuedCount++
		case "error":
			summary.ErrorCount++
		case "done", "canceled":
			summary.DoneCount++
		}
		if operationRank(op) < 2 && (op.Kind == "menu_publish" || op.Kind == "menu_rollback") {
			if menuOperation.ID == "" || operationRank(op) < operationRank(menuOperation) ||
				(operationRank(op) == operationRank(menuOperation) && op.ID < menuOperation.ID) {
				menuOperation = op
			}
		}
		stage := op.Stage
		if op.redactForNonAdmin && role != "admin" {
			stage = ""
		}
		itemHash.Reset()
		fmt.Fprintf(itemHash, "%q/%q/%q/%t", op.ID, op.State, stage, op.checkCancel(role) == nil)
		if op.Kind == "hash_index" {
			fmt.Fprintf(itemHash, "/%d", op.ItemsDone)
		}
		signature ^= itemHash.Sum64()
	}
	summary.MenuPublishing = menuOperation.ID != ""
	summary.MenuPublishAuthor = menuOperation.Author
	summary.Signature = strconv.FormatUint(signature, 16)
	return summary
}

func (c *OperationCenter) appendExisting(items []Operation, lang string) []Operation {
	prepare := c.server.installPrepareManager().Snapshot(lang)
	appendPrepare := func(job InstallPrepareJob) {
		op := Operation{
			ID: "prep:" + job.ID, Kind: "install_prepare", Category: "installations", Title: job.Title,
			State: job.State, Stage: job.Stage, StageLabel: job.StageLabel, Error: job.Error, Author: job.Author,
			QueuedAt: operationTime(job.QueuedAt), StartedAt: job.StartedAt, FinishedAt: job.FinishedAt, Percent: -1,
			Cancelable: job.State == "queued", cancelPermission: "images",
			Meta: map[string]string{"installation_id": strconv.FormatInt(job.InstallationID, 10)},
		}
		if job.State == "error" {
			op.Actions = []OperationAction{{
				Kind: "retry", Label: "Повторить подготовку", Method: "POST",
				Href: "/installations/" + strconv.FormatInt(job.InstallationID, 10) + "/prepare",
			}}
		}
		items = append(items, op)
	}
	if prepare.Active != nil {
		appendPrepare(*prepare.Active)
	}
	for _, list := range [][]InstallPrepareJob{prepare.Queue, prepare.Recent} {
		for _, job := range list {
			appendPrepare(job)
		}
	}

	inspect := c.server.imageInspectManager().Snapshot(lang)
	appendInspect := func(job ImageInspectJob) {
		op := Operation{
			ID: "inspect:" + job.ID, Kind: "image_inspect", Category: "images", Title: job.Title, Object: job.Path,
			State: job.State, Stage: job.Kind, StageLabel: job.KindLabel, Detail: job.Summary, Error: job.Error, Author: job.Author,
			QueuedAt: operationTime(job.QueuedAt), StartedAt: job.StartedAt, FinishedAt: job.FinishedAt, Percent: -1,
			Cancelable: job.State == "queued", cancelPermission: "images",
			Meta: map[string]string{"storage_id": strconv.FormatInt(job.StorageID, 10), "path": job.Path, "result_url": job.ResultURL},
		}
		if job.Kind == "iso" && job.State == "done" && job.ResultURL != "" {
			op.Actions = []OperationAction{{Kind: "link", Label: "Создать загрузку", Href: job.ResultURL}}
		}
		items = append(items, op)
	}
	if inspect.Active != nil {
		appendInspect(*inspect.Active)
	}
	for _, list := range [][]ImageInspectJob{inspect.Queue, inspect.Recent} {
		for _, job := range list {
			appendInspect(job)
		}
	}

	for _, job := range c.server.urlDownloadsManager().List() {
		detail := job.StorageName
		if job.ChecksumVerified {
			if detail != "" {
				detail += " · "
			}
			detail += strings.ToUpper(job.ChecksumAlgo) + " " + translate(lang, "подтверждён")
		}
		items = append(items, Operation{
			ID: "url:" + job.ID, Kind: "url_download", Category: "images", Title: "Загрузка по URL", Object: job.Filename,
			State: job.State, Detail: detail, Error: job.Error, Author: job.Author,
			StartedAt: operationTime(job.StartedAt), FinishedAt: job.FinishedAt, Percent: job.Percent,
			BytesDone: job.BytesDone, BytesTotal: job.BytesTotal, SpeedBPS: job.SpeedBPS,
			Cancelable: job.State == "running" && !job.cancelRequested, cancelPermission: "images",
			Meta: map[string]string{"storage_id": strconv.FormatInt(job.StorageID, 10), "path": job.Path},
		})
	}
	return items
}

func (c *OperationCenter) cancel(ctx context.Context, user User, id string) error {
	if !Allowed(user.Role, "images") {
		return errOperationForbidden
	}
	source, sourceID, ok := strings.Cut(id, ":")
	if !ok || sourceID == "" {
		return errOperationNotFound
	}
	switch source {
	case "task":
		return c.runner.cancel(id, user.Role)
	case "prep":
		if found, canceled := c.server.installPrepareManager().Cancel(sourceID); found {
			return operationCancelResult(found, canceled)
		}
	case "inspect":
		if found, canceled := c.server.imageInspectManager().Cancel(sourceID); found {
			return operationCancelResult(found, canceled)
		}
	case "url":
		manager := c.server.urlDownloadsManager()
		for _, job := range manager.List() {
			if job.ID == sourceID {
				return operationCancelResult(true, !job.cancelRequested && manager.Cancel(sourceID))
			}
		}
		return errOperationNotFound
	case "mig":
		return c.cancelMigration(ctx, user, sourceID)
	}
	for _, op := range c.collect(langRU, time.Now()) {
		if op.ID == id {
			if err := op.checkCancel(user.Role); err != nil {
				return err
			}
			break
		}
	}
	return errOperationNotFound
}

func operationCancelResult(found, canceled bool) error {
	if canceled {
		return nil
	}
	if !found {
		return errOperationNotFound
	}
	return errOperationConflict
}
