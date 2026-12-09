package images

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type memoryMigrationRepo struct {
	APIRepository
	storages map[int64]Storage
	images   map[string]Image
	deleted  []string
}

func (m *memoryMigrationRepo) Storage(_ context.Context, id int64) (Storage, error) {
	if s, ok := m.storages[id]; ok {
		return s, nil
	}
	return Storage{}, os.ErrNotExist
}

func (m *memoryMigrationRepo) RecordUpload(_ context.Context, img Image) error {
	if m.images == nil {
		m.images = make(map[string]Image)
	}
	m.images[filepath.Join(string(rune(img.StorageID)), img.Path)] = img
	return nil
}

func (m *memoryMigrationRepo) DeleteImage(_ context.Context, id int64, path string) error {
	m.deleted = append(m.deleted, path)
	delete(m.images, filepath.Join(string(rune(id)), path))
	return nil
}

func TestMigrationEngineCopyAndCommit(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	subfolder := filepath.Join(srcDir, "Windows", "11")
	if err := os.MkdirAll(subfolder, 0755); err != nil {
		t.Fatal(err)
	}

	testData := strings.Repeat("OMB-ISO-CONTENT-BLOCK-", 1024) // ~23 KB
	relPath := "Windows/11/win11.iso"
	if err := os.WriteFile(filepath.Join(srcDir, relPath), []byte(testData), 0644); err != nil {
		t.Fatal(err)
	}

	repo := &memoryMigrationRepo{
		storages: map[int64]Storage{
			1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
			2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
		},
	}

	engine := NewMigrationEngine(repo)

	job, err := engine.StartMigration(context.Background(), 1, relPath, srcDir, 2, dstDir)
	if err != nil {
		t.Fatalf("StartMigration failed: %v", err)
	}

	// Wait for copy to complete
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, ok := engine.GetMigration(job.ID)
		if !ok {
			t.Fatal("job not found")
		}
		if current.State == "ready_to_rebind" {
			break
		}
		if current.State == "failed" {
			t.Fatalf("job failed: %s", current.Error)
		}
		time.Sleep(20 * time.Millisecond)
	}

	got, ok := engine.GetMigration(job.ID)
	if !ok || got.State != "ready_to_rebind" {
		t.Fatalf("expected state ready_to_rebind, got %+v", got)
	}
	if got.CopiedBytes != int64(len(testData)) || got.TotalBytes != int64(len(testData)) {
		t.Fatalf("byte count mismatch: copied=%d, total=%d", got.CopiedBytes, got.TotalBytes)
	}

	// Verify destination file exists and matches
	dstContent, err := os.ReadFile(filepath.Join(dstDir, relPath))
	if err != nil {
		t.Fatalf("destination file missing: %v", err)
	}
	if string(dstContent) != testData {
		t.Fatal("destination file content mismatch")
	}

	// Verify source file still exists before commit
	if _, err := os.Stat(filepath.Join(srcDir, relPath)); err != nil {
		t.Fatalf("source file should still exist before commit: %v", err)
	}

	// Commit migration (delete source)
	if err := engine.CommitDeleteSource(context.Background(), job.ID); err != nil {
		t.Fatalf("CommitDeleteSource failed: %v", err)
	}

	// Now source file must be gone
	if _, err := os.Stat(filepath.Join(srcDir, relPath)); !os.IsNotExist(err) {
		t.Fatalf("source file should be deleted after commit, got err=%v", err)
	}
	if _, err := os.Stat(subfolder); !os.IsNotExist(err) {
		t.Fatalf("source subfolder should be deleted after commit, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "Windows")); !os.IsNotExist(err) {
		t.Fatalf("source Windows folder should be deleted after commit, got err=%v", err)
	}

	gotAfter, _ := engine.GetMigration(job.ID)
	if gotAfter.State != "completed" {
		t.Fatalf("expected state completed, got %s", gotAfter.State)
	}
}

func TestMigrationEngineCancelCleansUp(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	testData := strings.Repeat("A", 1024*1024)
	relPath := "test.iso"
	if err := os.WriteFile(filepath.Join(srcDir, relPath), []byte(testData), 0644); err != nil {
		t.Fatal(err)
	}

	repo := &memoryMigrationRepo{
		storages: map[int64]Storage{
			1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
			2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
		},
	}

	engine := NewMigrationEngine(repo)
	job, err := engine.StartMigration(context.Background(), 1, relPath, srcDir, 2, dstDir)
	if err != nil {
		t.Fatal(err)
	}

	if err := engine.CancelMigration(job.ID); err != nil {
		t.Fatal(err)
	}

	time.Sleep(50 * time.Millisecond)

	got, _ := engine.GetMigration(job.ID)
	if got.State != "canceled" {
		t.Fatalf("expected canceled, got %s", got.State)
	}

	// Verify no .part or final files in dstDir
	files, _ := os.ReadDir(dstDir)
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".part") || f.Name() == relPath {
			t.Fatalf("leftover file found: %s", f.Name())
		}
	}
}

type deleteNoRowsMigrationRepo struct {
	memoryMigrationRepo
}

func (r *deleteNoRowsMigrationRepo) DeleteImage(_ context.Context, _ int64, _ string) error {
	return pgx.ErrNoRows
}

func TestCommitDeleteSourceIsIdempotentWhenCatalogRowAlreadyDeleted(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	relPath := "retry.iso"
	if err := os.WriteFile(filepath.Join(srcDir, relPath), []byte("ISO-DATA"), 0644); err != nil {
		t.Fatal(err)
	}

	repo := &deleteNoRowsMigrationRepo{
		memoryMigrationRepo: memoryMigrationRepo{
			storages: map[int64]Storage{
				1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
				2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
			},
		},
	}
	engine := NewMigrationEngine(repo)
	job, err := engine.StartMigration(context.Background(), 1, relPath, srcDir, 2, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := engine.GetMigration(job.ID)
		if got.State == "ready_to_rebind" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := engine.CommitDeleteSource(context.Background(), job.ID); err != nil {
		t.Fatalf("CommitDeleteSource should succeed when catalog row already deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, relPath)); !os.IsNotExist(err) {
		t.Fatalf("source file should be deleted, stat err=%v", err)
	}
	got, _ := engine.GetMigration(job.ID)
	if got.State != "completed" {
		t.Fatalf("expected completed state, got %s", got.State)
	}
}

func TestListMigrationsSortedByStartedAt(t *testing.T) {
	engine := NewMigrationEngine(&memoryMigrationRepo{})
	t0 := time.Date(2026, 11, 18, 1, 0, 0, 0, time.UTC)
	engine.jobs["m3"] = &MigrationJob{ID: "m3", StartedAt: t0.Add(3 * time.Minute)}
	engine.jobs["m1"] = &MigrationJob{ID: "m1", StartedAt: t0.Add(1 * time.Minute)}
	engine.jobs["m2"] = &MigrationJob{ID: "m2", StartedAt: t0.Add(2 * time.Minute)}

	for iter := 0; iter < 10; iter++ {
		list := engine.ListMigrations()
		if len(list) != 3 || list[0].ID != "m1" || list[1].ID != "m2" || list[2].ID != "m3" {
			t.Fatalf("expected deterministic StartedAt order [m1 m2 m3], got %v %v %v", list[0].ID, list[1].ID, list[2].ID)
		}
	}
}

func TestCommitDeleteSourceFailsJobOnUnlinkPermissionAndUnlocksActive(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	subDir := filepath.Join(srcDir, "Win8")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	relPath := "Win8/win8.iso"
	if err := os.WriteFile(filepath.Join(srcDir, relPath), []byte("ISO-DATA"), 0644); err != nil {
		t.Fatal(err)
	}

	repo := &memoryMigrationRepo{
		storages: map[int64]Storage{
			1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
			2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
		},
	}
	engine := NewMigrationEngine(repo)
	job, err := engine.StartMigration(context.Background(), 1, relPath, srcDir, 2, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := engine.GetMigration(job.ID)
		if got.State == "ready_to_rebind" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Make source directory read-only so os.Remove fails with permission denied.
	if err := os.Chmod(subDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(subDir, 0755) })

	if err := engine.CommitDeleteSource(context.Background(), job.ID); err == nil {
		t.Fatal("expected CommitDeleteSource to fail on read-only source directory")
	}

	got, _ := engine.GetMigration(job.ID)
	if got.State != "failed" {
		t.Fatalf("expected job state 'failed' instead of sticking on %q", got.State)
	}
	if got.Error == "" {
		t.Fatal("expected descriptive error on failed job")
	}
	if len(repo.deleted) != 0 {
		t.Fatalf("source catalog entry must not be deleted when file removal failed, got %v", repo.deleted)
	}
	if len(engine.active) != 0 {
		t.Fatalf("active migration locks must be released on failure, got %v", engine.active)
	}
}

func TestStartMigrationRejectsReadOnlySourceDirectoryBeforeCopy(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	subDir := filepath.Join(srcDir, "Win8")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	relPath := "Win8/win8.iso"
	if err := os.WriteFile(filepath.Join(srcDir, relPath), []byte("ISO-DATA"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(subDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(subDir, 0755) })

	repo := &memoryMigrationRepo{
		storages: map[int64]Storage{
			1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
			2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
		},
	}
	engine := NewMigrationEngine(repo)
	if _, err := engine.StartMigration(context.Background(), 1, relPath, srcDir, 2, dstDir); err == nil {
		t.Fatal("expected StartMigration to reject read-only source directory before copying")
	}
	if entries, err := os.ReadDir(dstDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected no destination files created on preflight write probe failure, got entries=%v err=%v", entries, err)
	}
}

func TestStartMigrationRejectsSymlinksAndBadPaths(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	outside := t.TempDir()

	outsideFile := filepath.Join(outside, "secret.iso")
	if err := os.WriteFile(outsideFile, []byte("SECRET"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(srcDir, "link.iso")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "ok.iso"), []byte("ISO"), 0644); err != nil {
		t.Fatal(err)
	}
	// Destination symlink escaping target root.
	if err := os.Symlink(outside, filepath.Join(dstDir, "sub")); err != nil {
		t.Fatal(err)
	}

	repo := &memoryMigrationRepo{
		storages: map[int64]Storage{
			1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
			2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
		},
	}
	engine := NewMigrationEngine(repo)

	if _, err := engine.StartMigration(context.Background(), 1, "link.iso", srcDir, 2, dstDir); err == nil {
		t.Fatal("expected StartMigration to reject symlink source file")
	}
	if _, err := engine.StartMigration(context.Background(), 1, "sub/ok.iso", srcDir, 2, dstDir); err == nil {
		t.Fatal("expected StartMigration to reject symlink in destination path")
	}
	if _, err := engine.StartMigration(context.Background(), 1, `sub\ok.iso`, srcDir, 2, dstDir); err == nil {
		t.Fatal("expected StartMigration to reject backslash in path")
	}
	if _, err := engine.StartMigration(context.Background(), 1, "not-an-image.txt", srcDir, 2, dstDir); err == nil {
		t.Fatal("expected StartMigration to reject invalid image filename")
	}
}

type failingRecordUploadRepo struct {
	memoryMigrationRepo
}

func (r *failingRecordUploadRepo) RecordUpload(context.Context, Image) error {
	return errors.New("db write failed")
}

func TestMigrationRemovesFinalFileOnRecordUploadError(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	relPath := "win.iso"
	if err := os.WriteFile(filepath.Join(srcDir, relPath), []byte("ISO-DATA"), 0644); err != nil {
		t.Fatal(err)
	}
	repo := &failingRecordUploadRepo{
		memoryMigrationRepo: memoryMigrationRepo{
			storages: map[int64]Storage{
				1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
				2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
			},
		},
	}
	engine := NewMigrationEngine(repo)
	job, err := engine.StartMigration(context.Background(), 1, relPath, srcDir, 2, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := engine.GetMigration(job.ID)
		if got.State == "failed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, _ := engine.GetMigration(job.ID)
	if got.State != "failed" {
		t.Fatalf("expected failed state, got %s", got.State)
	}
	if _, err := os.Stat(filepath.Join(dstDir, relPath)); !os.IsNotExist(err) {
		t.Fatalf("expected dstFinalPath to be cleaned up on RecordUpload error, stat err=%v", err)
	}
}

func TestMigrationCommitDeleteRejectsSymlinkAndDevMismatch(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "precious.iso")
	if err := os.WriteFile(outsideFile, []byte("DO-NOT-DELETE"), 0644); err != nil {
		t.Fatal(err)
	}
	relPath := "win11.iso"
	srcPath := filepath.Join(srcDir, relPath)
	if err := os.WriteFile(srcPath, []byte("ISO-DATA"), 0644); err != nil {
		t.Fatal(err)
	}

	repo := &memoryMigrationRepo{
		storages: map[int64]Storage{
			1: {ID: 1, Kind: "local", Root: srcDir, State: "ready"},
			2: {ID: 2, Kind: "local", Root: dstDir, State: "ready", UploadsEnabled: true},
		},
	}
	engine := NewMigrationEngine(repo)
	job, err := engine.StartMigration(context.Background(), 1, relPath, srcDir, 2, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := engine.GetMigration(job.ID)
		if got.State == "ready_to_rebind" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Replace source file with a symlink pointing outside srcDir before CommitDeleteSource.
	if err := os.Remove(srcPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, srcPath); err != nil {
		t.Fatal(err)
	}

	if err := engine.CommitDeleteSource(context.Background(), job.ID); err == nil {
		t.Fatal("expected CommitDeleteSource to reject symlink replacement")
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file must remain untouched: %v", err)
	}

	// Simulate mount device ID change before CommitDeleteSource.
	engine.mu.Lock()
	engine.jobs[job.ID].srcDeleteRootDev ^= 1
	engine.jobs[job.ID].hasDeleteDev = true
	engine.mu.Unlock()
	if err := engine.CommitDeleteSource(context.Background(), job.ID); err == nil || !strings.Contains(err.Error(), "mount changed") {
		t.Fatalf("expected mount changed error, got %v", err)
	}
}

func TestMigrationFailAndCancelInReadyToRebindKeepFiles(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	srcPath := filepath.Join(srcDir, "win.iso")
	dstPath := filepath.Join(dstDir, "win.iso")
	if err := os.WriteFile(srcPath, []byte("ISO-DATA"), 0644); err != nil {
		t.Fatal(err)
	}

	repo := &memoryMigrationRepo{
		storages: map[int64]Storage{
			1: {ID: 1, Name: "SMB", Kind: "smb", Root: srcDir, State: "ready", Uploads: true},
			2: {ID: 2, Name: "Local", Kind: "local", Root: dstDir, State: "ready", Uploads: true},
		},
	}
	engine := NewMigrationEngine(repo)

	job, err := engine.StartMigration(context.Background(), 1, "win.iso", srcDir, 2, dstDir)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, _ := engine.GetMigration(job.ID)
		if got.State == "ready_to_rebind" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := engine.FailMigration(job.ID, "rebind error: 400"); err != nil {
		t.Fatalf("FailMigration failed: %v", err)
	}
	got, _ := engine.GetMigration(job.ID)
	if got.State != "failed" || got.Error != "rebind error: 400" {
		t.Fatalf("unexpected failed job: %+v", got)
	}
	if engine.HasActiveOnStorage(1) || engine.HasActiveOnStorage(2) {
		t.Fatal("expected active locks to be cleared after FailMigration")
	}
	if _, err := os.Stat(srcPath); err != nil {
		t.Fatalf("source file must remain untouched: %v", err)
	}
	if _, err := os.Stat(dstPath); err != nil {
		t.Fatalf("target file must remain untouched: %v", err)
	}

	// Test CancelMigration in ready_to_rebind
	dstDir2 := t.TempDir()
	repo.storages[3] = Storage{ID: 3, Name: "Local2", Kind: "local", Root: dstDir2, State: "ready", Uploads: true}
	job2, err := engine.StartMigration(context.Background(), 1, "win.iso", srcDir, 3, dstDir2)
	if err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got2, _ := engine.GetMigration(job2.ID)
		if got2.State == "ready_to_rebind" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := engine.CancelMigration(job2.ID); err != nil {
		t.Fatalf("CancelMigration in ready_to_rebind failed: %v", err)
	}
	got2, _ := engine.GetMigration(job2.ID)
	if got2.State != "canceled" {
		t.Fatalf("expected canceled state, got %+v", got2)
	}
	if engine.HasActiveOnStorage(1) || engine.HasActiveOnStorage(3) {
		t.Fatal("expected active locks to be cleared after CancelMigration")
	}
	if _, err := os.Stat(srcPath); err != nil {
		t.Fatalf("source file must remain untouched after cancel: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dstDir2, "win.iso")); err != nil {
		t.Fatalf("target file must remain untouched after cancel: %v", err)
	}
}
