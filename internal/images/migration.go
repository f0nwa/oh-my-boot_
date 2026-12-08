package images

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrMigrationNotFound   = errors.New("migration not found")
	ErrMigrationInProgress = errors.New("migration already in progress for this image")
	ErrSameStorage         = errors.New("source and target storage cannot be the same")
	ErrSourceNotFound      = errors.New("source image file not found")
	ErrSourceNotWritable   = errors.New("source storage is not writable")
	ErrTargetExists        = errors.New("target image file already exists")
)

type MigrationJob struct {
	ID               string    `json:"id"`
	SourceStorageID  int64     `json:"source_storage_id"`
	Path             string    `json:"path"`
	TargetStorageID  int64     `json:"target_storage_id"`
	State            string    `json:"state"` // "copying", "ready_to_rebind", "rebinding", "completed", "failed", "canceled"
	TotalBytes       int64     `json:"total_bytes"`
	CopiedBytes      int64     `json:"copied_bytes"`
	Percent          int       `json:"percent"`
	SpeedBytesPerSec int64     `json:"speed_bytes_per_sec"`
	Error            string    `json:"error,omitempty"`
	StartedAt        time.Time `json:"started_at"`
	UpdatedAt        time.Time `json:"updated_at"`

	cancel           context.CancelFunc
	tempFilePath     string
	tempRelPath      string
	dstFinalPath     string
	dstRoot          string
	srcFullPath      string
	srcRoot          string
	srcDeleteRoot    string
	srcRootDev       uint64
	hasSrcDev        bool
	dstRootDev       uint64
	hasDstDev        bool
	srcDeleteRootDev uint64
	hasDeleteDev     bool
	deleteFailures   int
}

func pathDev(path string) (uint64, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, false
	}
	return uint64(st.Dev), true
}

func promoteNoReplaceInRoot(root *os.Root, tempRel, finalRel string) error {
	if _, err := root.Lstat(finalRel); err == nil {
		return ErrTargetExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := root.Link(tempRel, finalRel); err == nil {
		_ = root.Remove(tempRel)
		return nil
	} else if errors.Is(err, os.ErrExist) {
		return ErrTargetExists
	} else if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.EOPNOTSUPP) && !errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.EXDEV) && !errors.Is(err, syscall.EACCES) {
		return err
	}
	// Fallback for filesystems without hardlink support (e.g. SMB/CIFS):
	// re-check target absence and rename confined within os.Root.
	if _, err := root.Lstat(finalRel); err == nil {
		return ErrTargetExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return root.Rename(tempRel, finalRel)
}

type MigrationEngine struct {
	repo   APIRepository
	mu     sync.Mutex
	jobs   map[string]*MigrationJob
	active map[string]string // key: "storage_id:path" -> job.ID
}

func NewMigrationEngine(repo APIRepository) *MigrationEngine {
	return &MigrationEngine{
		repo:   repo,
		jobs:   make(map[string]*MigrationJob),
		active: make(map[string]string),
	}
}

func validateNoSymlinks(root, relPath string) error {
	curr := filepath.Clean(root)
	for _, seg := range strings.Split(filepath.ToSlash(relPath), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("invalid migration path segment")
		}
		curr = filepath.Join(curr, seg)
		info, err := os.Lstat(curr)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("symlinks are not allowed in migration path")
		}
	}
	return nil
}

const maxRetainedFinishedMigrations = 200

func (e *MigrationEngine) pruneFinishedJobsLocked() {
	if len(e.jobs) <= maxRetainedFinishedMigrations {
		return
	}
	type candidate struct {
		id      string
		updated time.Time
	}
	var finished []candidate
	for id, j := range e.jobs {
		if j.State == "completed" || j.State == "failed" || j.State == "canceled" {
			finished = append(finished, candidate{id: id, updated: j.UpdatedAt})
		}
	}
	sort.Slice(finished, func(i, j int) bool {
		return finished[i].updated.Before(finished[j].updated)
	})
	for i := 0; i < len(finished) && len(e.jobs) > maxRetainedFinishedMigrations; i++ {
		delete(e.jobs, finished[i].id)
	}
}

func (e *MigrationEngine) StartMigration(ctx context.Context, sourceStorageID int64, relPath string, srcDeleteRoot string, targetStorageID int64, targetWriteRoot string) (*MigrationJob, error) {
	trimmed := strings.TrimSpace(relPath)
	if trimmed == "" || filepath.IsAbs(trimmed) || strings.HasPrefix(filepath.ToSlash(trimmed), "/") || strings.Contains(trimmed, `\`) {
		return nil, errors.New("invalid migration parameters")
	}
	relPath = filepath.ToSlash(filepath.Clean(trimmed))
	if sourceStorageID <= 0 || targetStorageID <= 0 || relPath == "" || relPath == "." || strings.HasPrefix(relPath, "..") || strings.HasPrefix(relPath, "/") {
		return nil, errors.New("invalid migration parameters")
	}
	if !ValidImageName(filepath.Base(relPath), "any") {
		return nil, errors.New("invalid migration parameters")
	}
	if sourceStorageID == targetStorageID {
		return nil, ErrSameStorage
	}

	srcStorage, err := e.repo.Storage(ctx, sourceStorageID)
	if err != nil {
		return nil, fmt.Errorf("source storage error: %w", err)
	}
	targetStorage, err := e.repo.Storage(ctx, targetStorageID)
	if err != nil {
		return nil, fmt.Errorf("target storage error: %w", err)
	}

	if err := validateNoSymlinks(srcStorage.Root, relPath); err != nil {
		return nil, err
	}
	srcRootFS, err := os.OpenRoot(srcStorage.Root)
	if err != nil {
		return nil, ErrSourceNotFound
	}
	srcInfo, err := srcRootFS.Lstat(relPath)
	_ = srcRootFS.Close()
	if err != nil {
		return nil, ErrSourceNotFound
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.Mode().IsRegular() {
		return nil, errors.New("source is not a regular file")
	}
	srcFullPath := filepath.Join(srcStorage.Root, filepath.FromSlash(relPath))
	totalBytes := srcInfo.Size()
	srcRootDev, hasSrcDev := pathDev(srcStorage.Root)

	srcCheckRoot := srcDeleteRoot
	if srcCheckRoot == "" {
		srcCheckRoot = srcStorage.Root
	}
	srcDeleteRootDev, hasDeleteDev := pathDev(srcCheckRoot)
	if err := validateNoSymlinks(srcCheckRoot, relPath); err != nil {
		return nil, err
	}
	if err := probeDirWritable(filepath.Dir(filepath.Join(srcCheckRoot, filepath.FromSlash(relPath)))); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSourceNotWritable, err)
	}

	dstRootDev, hasDstDev := pathDev(targetWriteRoot)
	if err := validateNoSymlinks(targetWriteRoot, relPath); err != nil {
		return nil, err
	}
	dstFinalPath := filepath.Join(targetWriteRoot, filepath.FromSlash(relPath))
	if _, err := os.Lstat(dstFinalPath); err == nil {
		return nil, ErrTargetExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if _, free, ok := Space(targetWriteRoot); ok && free < totalBytes {
		return nil, errors.New("insufficient free space on target storage")
	}

	// Prepare destination directory
	dstDir := filepath.Dir(dstFinalPath)
	if err := ensureDirMode(dstDir, targetWriteRoot, 0770|os.ModeSetgid); err != nil {
		return nil, fmt.Errorf("cannot create target directory: %w", err)
	}

	tempFile, err := os.CreateTemp(dstDir, ".omb-migrate-*.part")
	if err != nil {
		return nil, fmt.Errorf("cannot create target temp file: %w", err)
	}
	tempPath := tempFile.Name()
	tempRelPath, relErr := filepath.Rel(targetWriteRoot, tempPath)
	if relErr != nil {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("resolve temp file path: %w", relErr)
	}
	tempRelPath = filepath.ToSlash(tempRelPath)

	e.mu.Lock()
	srcKey := fmt.Sprintf("%d:%s", sourceStorageID, relPath)
	dstKey := fmt.Sprintf("%d:%s", targetStorageID, relPath)
	if _, exists := e.active[srcKey]; exists {
		e.mu.Unlock()
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return nil, ErrMigrationInProgress
	}
	if _, exists := e.active[dstKey]; exists {
		e.mu.Unlock()
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return nil, ErrMigrationInProgress
	}

	jobID := fmt.Sprintf("mig_%d_%d_%d", time.Now().UnixNano(), sourceStorageID, targetStorageID)
	jobCtx, cancel := context.WithCancel(context.Background())

	job := &MigrationJob{
		ID:               jobID,
		SourceStorageID:  sourceStorageID,
		Path:             relPath,
		TargetStorageID:  targetStorageID,
		State:            "copying",
		TotalBytes:       totalBytes,
		CopiedBytes:      0,
		Percent:          0,
		StartedAt:        time.Now(),
		UpdatedAt:        time.Now(),
		cancel:           cancel,
		tempFilePath:     tempPath,
		tempRelPath:      tempRelPath,
		dstFinalPath:     dstFinalPath,
		dstRoot:          targetWriteRoot,
		srcFullPath:      srcFullPath,
		srcRoot:          srcStorage.Root,
		srcDeleteRoot:    srcDeleteRoot,
		srcRootDev:       srcRootDev,
		hasSrcDev:        hasSrcDev,
		dstRootDev:       dstRootDev,
		hasDstDev:        hasDstDev,
		srcDeleteRootDev: srcDeleteRootDev,
		hasDeleteDev:     hasDeleteDev,
	}

	e.pruneFinishedJobsLocked()
	e.jobs[jobID] = job
	e.active[srcKey] = jobID
	e.active[dstKey] = jobID
	snapshot := *job
	e.mu.Unlock()

	go e.runCopy(jobCtx, job, tempFile, targetStorage)

	return &snapshot, nil
}

func (e *MigrationEngine) runCopy(ctx context.Context, job *MigrationJob, tempFile *os.File, targetStorage Storage) {
	tempClosed := false
	closeTemp := func() {
		if !tempClosed {
			tempClosed = true
			_ = tempFile.Close()
		}
	}
	defer closeTemp()

	if job.hasSrcDev {
		if dev, ok := pathDev(job.srcRoot); !ok || dev != job.srcRootDev {
			closeTemp()
			e.failJob(job, "source storage mount changed during migration")
			return
		}
	}
	srcRootFS, err := os.OpenRoot(job.srcRoot)
	if err != nil {
		closeTemp()
		e.failJob(job, fmt.Sprintf("cannot open source storage root: %v", err))
		return
	}
	srcFile, err := srcRootFS.Open(job.Path)
	_ = srcRootFS.Close()
	if err != nil {
		closeTemp()
		e.failJob(job, fmt.Sprintf("cannot open source file: %v", err))
		return
	}
	defer srcFile.Close()
	if fi, serr := srcFile.Stat(); serr != nil || !fi.Mode().IsRegular() {
		closeTemp()
		e.failJob(job, "source is not a regular file")
		return
	}

	buf := make([]byte, 1024*1024) // 1MB buffer
	hasher := sha256.New()
	var lastTime = time.Now()
	var lastBytes int64 = 0

	for {
		select {
		case <-ctx.Done():
			closeTemp()
			e.cancelJob(job)
			return
		default:
		}

		nr, readErr := srcFile.Read(buf)
		if nr > 0 {
			nw, writeErr := tempFile.Write(buf[:nr])
			if writeErr != nil {
				closeTemp()
				e.failJob(job, fmt.Sprintf("write error: %v", writeErr))
				return
			}
			if nr != nw {
				closeTemp()
				e.failJob(job, "short write")
				return
			}
			_, _ = hasher.Write(buf[:nr])

			e.mu.Lock()
			job.CopiedBytes += int64(nw)
			if job.TotalBytes > 0 {
				job.Percent = int((job.CopiedBytes * 100) / job.TotalBytes)
			}
			now := time.Now()
			elapsed := now.Sub(lastTime).Seconds()
			if elapsed >= 0.5 {
				bytesDelta := job.CopiedBytes - lastBytes
				job.SpeedBytesPerSec = int64(float64(bytesDelta) / elapsed)
				job.UpdatedAt = now
				lastTime = now
				lastBytes = job.CopiedBytes
			}
			e.mu.Unlock()
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			closeTemp()
			e.failJob(job, fmt.Sprintf("read error: %v", readErr))
			return
		}
	}

	if ctx.Err() != nil {
		closeTemp()
		e.cancelJob(job)
		return
	}

	// Flush and close temp file before renaming
	if err := tempFile.Sync(); err != nil {
		closeTemp()
		e.failJob(job, fmt.Sprintf("sync error: %v", err))
		return
	}
	closeTemp()

	if ctx.Err() != nil {
		e.cancelJob(job)
		return
	}

	if job.hasDstDev {
		if dev, ok := pathDev(job.dstRoot); !ok || dev != job.dstRootDev {
			e.failJob(job, "target storage mount changed during migration")
			return
		}
	}
	// Atomic rename to final path confined within target root
	dstRootFS, err := os.OpenRoot(job.dstRoot)
	if err != nil {
		e.failJob(job, fmt.Sprintf("cannot open target storage root: %v", err))
		return
	}
	promoteErr := promoteNoReplaceInRoot(dstRootFS, job.tempRelPath, job.Path)
	_ = dstRootFS.Close()
	if promoteErr != nil {
		e.failJob(job, fmt.Sprintf("promote error: %v", promoteErr))
		return
	}

	if ctx.Err() != nil {
		_ = os.Remove(job.dstFinalPath)
		e.cancelJob(job)
		return
	}

	// Record upload in catalog with actual stat mtime and on-the-fly SHA-256
	kind, ok := ImageKindFromPath(job.Path)
	if !ok {
		kind = ImageKindISO
	}
	modTime := time.Now()
	finalSize := job.TotalBytes
	if st, statErr := os.Stat(job.dstFinalPath); statErr == nil {
		modTime = st.ModTime()
		finalSize = st.Size()
	}
	img := Image{
		StorageID: job.TargetStorageID,
		Path:      job.Path,
		Kind:      kind,
		Size:      finalSize,
		Modified:  modTime,
		Present:   true,
		SHA256:    hex.EncodeToString(hasher.Sum(nil)),
	}
	if err := e.repo.RecordUpload(context.Background(), img); err != nil {
		_ = os.Remove(job.dstFinalPath)
		e.failJob(job, fmt.Sprintf("catalog record error: %v", err))
		return
	}

	if ctx.Err() != nil {
		_ = os.Remove(job.dstFinalPath)
		_ = e.repo.DeleteImage(context.Background(), job.TargetStorageID, job.Path)
		e.cancelJob(job)
		return
	}

	e.mu.Lock()
	job.State = "ready_to_rebind"
	job.Percent = 100
	job.CopiedBytes = job.TotalBytes
	job.UpdatedAt = time.Now()
	e.mu.Unlock()
}

func (e *MigrationEngine) clearActiveLocked(job *MigrationJob) {
	delete(e.active, fmt.Sprintf("%d:%s", job.SourceStorageID, job.Path))
	delete(e.active, fmt.Sprintf("%d:%s", job.TargetStorageID, job.Path))
}

// HasActiveOnStorage reports whether any in-progress migration reads from or writes to storageID.
func (e *MigrationEngine) HasActiveOnStorage(storageID int64) bool {
	if e == nil || storageID <= 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, job := range e.jobs {
		if job.State != "copying" && job.State != "ready_to_rebind" && job.State != "rebinding" {
			continue
		}
		if job.SourceStorageID == storageID || job.TargetStorageID == storageID {
			return true
		}
	}
	return false
}

func (e *MigrationEngine) failJob(job *MigrationJob, errMsg string) {
	_ = os.Remove(job.tempFilePath)
	e.mu.Lock()
	defer e.mu.Unlock()
	job.State = "failed"
	job.Error = errMsg
	job.UpdatedAt = time.Now()
	e.clearActiveLocked(job)
}

func (e *MigrationEngine) cancelJob(job *MigrationJob) {
	_ = os.Remove(job.tempFilePath)
	e.mu.Lock()
	defer e.mu.Unlock()
	job.State = "canceled"
	job.UpdatedAt = time.Now()
	e.clearActiveLocked(job)
}

func (e *MigrationEngine) GetMigration(id string) (*MigrationJob, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	job, ok := e.jobs[id]
	if !ok {
		return nil, false
	}
	clone := *job
	return &clone, true
}

func (e *MigrationEngine) ListMigrations() []*MigrationJob {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := make([]*MigrationJob, 0, len(e.jobs))
	for _, j := range e.jobs {
		clone := *j
		list = append(list, &clone)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].StartedAt.Equal(list[j].StartedAt) {
			return list[i].StartedAt.Before(list[j].StartedAt)
		}
		return list[i].ID < list[j].ID
	})
	return list
}

func (e *MigrationEngine) CancelMigration(id string) error {
	e.mu.Lock()
	job, ok := e.jobs[id]
	if !ok {
		e.mu.Unlock()
		return ErrMigrationNotFound
	}
	if job.State == "ready_to_rebind" {
		job.State = "canceled"
		job.UpdatedAt = time.Now()
		e.clearActiveLocked(job)
		e.mu.Unlock()
		return nil
	}
	if job.State != "copying" {
		e.mu.Unlock()
		return fmt.Errorf("cannot cancel migration in state %s", job.State)
	}
	cancel := job.cancel
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return nil
}

// FailMigration transitions a migration awaiting rebind into a terminal failed state
// with the given error message and releases its active lock without deleting any files.
func (e *MigrationEngine) FailMigration(id, errMsg string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	job, ok := e.jobs[id]
	if !ok {
		return ErrMigrationNotFound
	}
	if job.State != "ready_to_rebind" && job.State != "rebinding" {
		return fmt.Errorf("cannot fail migration in state %s", job.State)
	}
	msg := strings.TrimSpace(errMsg)
	if msg == "" {
		msg = "rebind failed"
	}
	job.State = "failed"
	job.Error = msg
	job.UpdatedAt = time.Now()
	e.clearActiveLocked(job)
	return nil
}

func (e *MigrationEngine) CommitDeleteSource(ctx context.Context, id string) error {
	e.mu.Lock()
	job, ok := e.jobs[id]
	if !ok {
		e.mu.Unlock()
		return ErrMigrationNotFound
	}
	if job.State != "ready_to_rebind" && job.State != "rebinding" {
		e.mu.Unlock()
		return fmt.Errorf("cannot commit migration in state %s", job.State)
	}
	deletePath := job.srcFullPath
	deleteRoot := job.srcDeleteRoot
	if deleteRoot != "" {
		deletePath = filepath.Join(deleteRoot, job.Path)
	}
	srcStorageID, path := job.SourceStorageID, job.Path
	hasDeleteDev, expectedDeleteDev := job.hasDeleteDev, job.srcDeleteRootDev
	e.mu.Unlock()

	if deleteRoot == "" {
		if st, err := e.repo.Storage(ctx, srcStorageID); err == nil {
			deleteRoot = st.Root
		}
	}

	if hasDeleteDev && deleteRoot != "" {
		if dev, ok := pathDev(deleteRoot); !ok || dev != expectedDeleteDev {
			return fmt.Errorf("source storage mount changed before deleting source file")
		}
	}

	// 1. Delete source file from disk first (confined to deleteRoot via os.Root)
	// so symlinks cannot be traversed and catalog stays consistent if unlink fails.
	var removeErr error
	if deleteRoot != "" {
		delRootFS, openErr := os.OpenRoot(deleteRoot)
		if openErr != nil {
			removeErr = openErr
		} else {
			if fi, lerr := delRootFS.Lstat(path); lerr == nil {
				if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
					removeErr = errors.New("source path is not a regular file")
				} else {
					removeErr = delRootFS.Remove(path)
				}
			} else if !errors.Is(lerr, os.ErrNotExist) {
				removeErr = lerr
			}
			_ = delRootFS.Close()
		}
	} else {
		removeErr = os.Remove(deletePath)
	}
	if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		e.mu.Lock()
		job.deleteFailures++
		permanent := errors.Is(removeErr, syscall.EROFS) || errors.Is(removeErr, os.ErrPermission) || job.deleteFailures >= 3
		if permanent {
			job.State = "failed"
			job.Error = fmt.Sprintf("failed to remove source file from disk: %v", removeErr)
			job.UpdatedAt = time.Now()
			e.clearActiveLocked(job)
		}
		e.mu.Unlock()
		return fmt.Errorf("failed to remove source file from disk: %w", removeErr)
	}

	if deleteRoot != "" {
		_ = cleanEmptyParentDirs(deletePath, deleteRoot)
	}

	// 2. Delete record from catalog (ignore if a previous commit attempt already removed it)
	if err := e.repo.DeleteImage(ctx, srcStorageID, path); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("failed to delete source image from catalog: %w", err)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	job.State = "completed"
	job.UpdatedAt = time.Now()
	e.clearActiveLocked(job)
	return nil
}

// probeDirWritable verifies that files can be created and removed in dir before copying starts.
func probeDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".omb-write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	closeErr := f.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	return removeErr
}
