package images

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSpaceDeduplicatesConcurrentCallsPerRoot(t *testing.T) {
	var calls atomic.Int32
	gate := make(chan struct{})
	orig := statfsFunc
	statfsFunc = func(root string) (int64, int64, bool) {
		calls.Add(1)
		<-gate
		return 1000, 500, true
	}
	t.Cleanup(func() { statfsFunc = orig })

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			total, free, ok := Space("/fake-dedup-root")
			if !ok || total != 1000 || free != 500 {
				t.Errorf("unexpected Space result: %d %d %v", total, free, ok)
			}
		}()
	}
	time.Sleep(30 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("statfs calls = %d, want 1 deduplicated call", got)
	}
}

func TestScanIgnoresMigrationPartFilesInOtherBytes(t *testing.T) {
	root := realTempDir(t)
	if err := os.WriteFile(filepath.Join(root, ".omb-migrate-12345.part"), make([]byte, 1024), 0644); err != nil {
		t.Fatal(err)
	}
	res, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if res.OtherBytes != 0 {
		t.Fatalf("OtherBytes = %d, want 0 (migration part file must be ignored)", res.OtherBytes)
	}
}
