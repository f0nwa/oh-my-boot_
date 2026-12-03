package images

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalDirStorageCreateUploadDeleteAndRO(t *testing.T) {
	rootRW := t.TempDir()
	rootRO := t.TempDir()
	if real, err := filepath.EvalSymlinks(rootRW); err == nil {
		rootRW = real
	}
	if real, err := filepath.EvalSymlinks(rootRO); err == nil {
		rootRO = real
	}

	repo := &managedHTTPRepository{}
	repo.storages = map[int64]Storage{
		1: {ID: 1, Name: "Local", Kind: "local", Root: t.TempDir(), State: "ready"},
		2: {ID: 2, Name: "RO Dir", Kind: "local_dir", Root: rootRO, Key: "ro_dir", HostPath: "/data/ro", MountPoint: "/data", FSType: "ext4", UploadsEnabled: false, State: "ready"},
	}
	srv := NewServer(repo)
	srv.mountIdentity = func(p string) (string, bool) { return "mnt:" + p, true }
	srv.writable = func(string) bool { return true }
	h := srv.Handler()

	// Create RW local_dir storage
	payload := `{"name":"Archive","key":"archive","root":` + `"` + rootRW + `"` + `,"host_path":"/data/archive","mount_point":"/data","fs_type":"ext4","uploads_enabled":true}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/local-dir-storages", bytes.NewBufferString(payload)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /local-dir-storages = %d: %s", rec.Code, rec.Body.String())
	}
	var created Storage
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Kind != "local_dir" || created.HostPath != "/data/archive" || !created.UploadsEnabled {
		t.Fatalf("unexpected created storage: %+v", created)
	}

	// Verify upload root allowed for RW local_dir and forbidden for RO local_dir
	if gotRoot, status := srv.storageUploadRoot(created); status != 0 || gotRoot != rootRW {
		t.Fatalf("RW local_dir storageUploadRoot = (%q, %d), want (%q, 0)", gotRoot, status, rootRW)
	}
	if _, status := srv.storageUploadRoot(repo.storages[2]); status != http.StatusForbidden {
		t.Fatalf("RO local_dir storageUploadRoot status = %d, want 403", status)
	}

	// Verify delete endpoint refuses non-local_dir and succeeds on local_dir
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/local-dir-storages/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DELETE /local-dir-storages/1 (local) = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/local-dir-storages/10", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /local-dir-storages/10 = %d, want 204", rec.Code)
	}
	if _, err := os.Stat(rootRW); err != nil {
		t.Fatalf("host dir should remain intact after DeleteLocalDir: %v", err)
	}
}
