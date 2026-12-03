package images

import (
	"sync"
	"syscall"
	"time"
)

// accessWrite is W_OK for access(2).
const accessWrite = 0x2

// spaceTimeout bounds statfs on a storage: a hung SMB mount must not hold up
// the catalog.
const spaceTimeout = 3 * time.Second

type spaceResult struct {
	total, free int64
	ok          bool
}

type spaceCall struct {
	done chan struct{}
	res  spaceResult
}

var (
	spaceInflightMu sync.Mutex
	spaceInflight   = map[string]*spaceCall{}
	statfsFunc      = defaultStatfs
)

func defaultStatfs(root string) (int64, int64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err != nil {
		return 0, 0, false
	}
	return int64(st.Blocks) * int64(st.Bsize), int64(st.Bavail) * int64(st.Bsize), true
}

// Space reports the size of the file system holding root and the space an
// unprivileged writer can still use. Concurrent calls for the same root are
// deduplicated so a hung mount does not spawn unbounded statfs goroutines.
func Space(root string) (total, free int64, ok bool) {
	spaceInflightMu.Lock()
	call, exists := spaceInflight[root]
	if !exists {
		call = &spaceCall{done: make(chan struct{})}
		spaceInflight[root] = call
		fn := statfsFunc
		go func() {
			t, f, good := fn(root)
			call.res = spaceResult{total: t, free: f, ok: good}
			close(call.done)
			spaceInflightMu.Lock()
			if spaceInflight[root] == call {
				delete(spaceInflight, root)
			}
			spaceInflightMu.Unlock()
		}()
	}
	spaceInflightMu.Unlock()

	timer := time.NewTimer(spaceTimeout)
	defer timer.Stop()
	select {
	case <-call.done:
		return call.res.total, call.res.free, call.res.ok
	case <-timer.C:
		return 0, 0, false
	}
}

// Writable reports whether this service may create files in dir: the
// directory permissions allow it and the file system is not read-only, also
// when systemd's ProtectSystem made it so.
func Writable(dir string) bool {
	return syscall.Access(dir, accessWrite) == nil
}

// describeSpace fills the space and upload fields of ready storages, all at
// once so that one slow storage costs one timeout.
func (s *Server) describeSpace(storages []Storage) {
	var wg sync.WaitGroup
	for i := range storages {
		storage := &storages[i]
		if storage.State != "ready" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.space != nil {
				storage.Total, storage.Free, _ = s.space(storage.Root)
			}
			switch storage.Kind {
			case "smb":
				storage.Uploads = true
			case "nfs":
				storage.Uploads = storage.UploadsEnabled
			case "local":
				storage.Uploads = s.writable != nil && validateRootPath(storage.Root) == nil && s.writable(storage.Root)
			case "local_dir":
				storage.Uploads = storage.UploadsEnabled && s.writable != nil && validateRootPath(storage.Root) == nil && s.writable(storage.Root)
			}
		}()
	}
	wg.Wait()
}
