package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type batchDeleteRequest struct {
	title    string
	category string
	target   string
	total    int
	describe func(int) string
	remove   func(context.Context, int) error
	finalize func(context.Context) error
}

func (s *Server) enqueueBatchDeleteTask(w http.ResponseWriter, r *http.Request, batch batchDeleteRequest) {
	if s.Store == nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось поставить операцию в очередь")
		return
	}
	submissionID := r.Header.Get("X-OMB-Submission-ID")
	if submissionID != "" {
		if _, err := hex.DecodeString(submissionID); len(submissionID) != 32 || err != nil {
			writeFormOperationError(w, r, http.StatusBadRequest, "Некорректный запрос")
			return
		}
	}
	target, err := url.Parse(batch.target)
	if err != nil {
		writeFormOperationError(w, r, http.StatusBadRequest, "Некорректный запрос")
		return
	}
	author := requestInfo(r).User
	dedup := submissionID
	if dedup == "" {
		payload := url.Values{"item": r.PostForm["item"], "delete_file": {r.PostFormValue("delete_file")}}
		dedup = fmt.Sprintf("%x", sha256.Sum256([]byte(payload.Encode())))
	}
	center := s.ops()
	route := r.URL.Path
	req := TaskRequest{
		Lane: "batch", DedupKey: fmt.Sprintf("batch:%d:%s:%s", author.ID, route, dedup),
		Kind: "batch_delete", Category: batch.category, Title: batch.title, Author: author.Username,
		EventLink: target.Path, Cancelable: true, Permission: "delete", ItemsTotal: batch.total,
		Run: func(ctx context.Context, progress *TaskProgress) (TaskResult, error) {
			defer center.NotifyExternal()
			return runBatchDeleteTask(ctx, progress, batch, func(i int, err error) {
				detail := fmt.Sprintf("route=%s item=%q reason=%s", route, batch.describe(i), err)
				_ = s.Store.Audit(ctx, author.ID, "batch.delete", "skipped", detail)
			})
		},
	}
	if submissionID != "" {
		req.RememberReceipt = true
		req.Meta = map[string]string{"submission_id": submissionID}
	}
	id, _, err := center.runner.Enqueue(req)
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось поставить операцию в очередь")
		return
	}
	query := target.Query()
	query.Set("operation", id)
	target.RawQuery = query.Encode()
	writeAsyncAccepted(w, r, target.String(), "Пакетное удаление запущено в фоне", id, center)
}

func runBatchDeleteTask(ctx context.Context, progress *TaskProgress, batch batchDeleteRequest, auditSkipped func(int, error)) (TaskResult, error) {
	progress.SetStage("delete", "Удаление выбранных объектов")
	var processErr, firstItemErr error
	var deleted, skipped int
	for i := range batch.total {
		if processErr = ctx.Err(); processErr != nil {
			break
		}
		if err := batch.remove(ctx, i); err != nil {
			if processErr = ctx.Err(); processErr != nil {
				break
			}
			skipped++
			auditSkipped(i, err)
			if firstItemErr == nil {
				firstItemErr = err
			}
		} else {
			deleted++
		}
		progress.SetItems(i+1, batch.total)
	}
	if deleted > 0 && batch.finalize != nil {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		finishErr := batch.finalize(finishCtx)
		cancel()
		if processErr == nil {
			processErr = finishErr
		}
	}
	detail := fmt.Sprintf("Удалено объектов: %d", deleted)
	if firstItemErr != nil {
		detail = fmt.Sprintf("Удалено объектов: %d (пропущено: %d — %s)", deleted, skipped, firstItemErr)
	}
	result := TaskResult{
		Detail: detail, Meta: map[string]string{"deleted": strconv.Itoa(deleted), "skipped": strconv.Itoa(skipped)},
	}
	if processErr != nil {
		return result, processErr
	}
	if deleted == 0 && skipped > 0 {
		return result, errors.New(detail)
	}
	return result, nil
}

func batchDeleteError(status int, message string) error {
	if status != 0 {
		return errors.New(message)
	}
	return nil
}
