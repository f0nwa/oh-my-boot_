package images

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"omb/internal/nfsstorage"
	"omb/internal/smbstorage"
)

var uploadIdleReadTimeout = 60 * time.Second

type idleDeadlineReader struct {
	r    io.Reader
	rc   *http.ResponseController
	idle time.Duration
}

func (r *idleDeadlineReader) Read(p []byte) (int, error) {
	if r.idle > 0 && r.rc != nil {
		_ = r.rc.SetReadDeadline(time.Now().Add(r.idle))
	}
	return r.r.Read(p)
}

func uploadErrorStatus(err error) int {
	switch {
	case errors.Is(err, ErrInvalidISO), errors.Is(err, ErrInvalidFolder):
		return http.StatusBadRequest
	case errors.Is(err, ErrChecksumMismatch):
		return http.StatusUnprocessableEntity
	case errors.Is(err, ErrISOExists), errors.Is(err, os.ErrExist):
		return http.StatusConflict
	case errors.Is(err, ErrInsufficientSpace):
		return http.StatusInsufficientStorage
	default:
		return http.StatusServiceUnavailable
	}
}

func safeUploadError(err error) string {
	switch {
	case errors.Is(err, ErrInvalidISO):
		return "invalid ISO file"
	case errors.Is(err, ErrInvalidFolder):
		return "folder unavailable"
	case errors.Is(err, ErrChecksumMismatch):
		return "checksum mismatch"
	case errors.Is(err, ErrISOExists), errors.Is(err, os.ErrExist):
		return "file already exists"
	case errors.Is(err, ErrInsufficientSpace):
		return "not enough free space"
	case errors.Is(err, ErrIncompleteUpload):
		return "transfer interrupted"
	default:
		return "storage is not writable or is unavailable"
	}
}

func (s *Server) storageUploadRoot(storage Storage) (string, int) {
	switch storage.Kind {
	case "smb":
		if smbstorage.Validate(storage.Key, storage.Server, storage.Share, storage.Subpath) != nil {
			return "", http.StatusNotFound
		}
		if storage.State != "ready" {
			return "", http.StatusConflict
		}
		if _, ok := s.mountIdentity(storage.Root); !ok {
			return "", http.StatusServiceUnavailable
		}
		return s.uploadRoot(storage.Key), 0
	case "nfs":
		if nfsstorage.Validate(storage.Key, storage.Server, storage.ExportPath, storage.NFSVersion) != nil {
			return "", http.StatusNotFound
		}
		if storage.State != "ready" {
			return "", http.StatusConflict
		}
		if !storage.UploadsEnabled {
			return "", http.StatusForbidden
		}
		if _, ok := s.mountIdentity(storage.Root); !ok {
			return "", http.StatusServiceUnavailable
		}
		return s.nfsUploadRoot(storage.Key), 0
	case "local":
		if storage.State != "ready" {
			return "", http.StatusConflict
		}
		if validateRootPath(storage.Root) != nil || !s.writable(storage.Root) {
			return "", http.StatusForbidden
		}
		return storage.Root, 0
	case "local_dir":
		if storage.State != "ready" {
			return "", http.StatusConflict
		}
		if !storage.UploadsEnabled {
			return "", http.StatusForbidden
		}
		if _, ok := s.mountIdentity(storage.Root); !ok {
			return "", http.StatusServiceUnavailable
		}
		if validateRootPath(storage.Root) != nil || !s.writable(storage.Root) {
			return "", http.StatusForbidden
		}
		return storage.Root, 0
	}
	return "", http.StatusNotFound
}

// uploadTarget finds a ready storage that accepts ISO uploads and the
// directory to write into: the separate read-write mount of an SMB storage,
// or the root of a local storage this service may write to.
func (s *Server) uploadTarget(r *http.Request) (Storage, string, int) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return Storage{}, "", http.StatusBadRequest
	}
	storage, err := s.repo.Storage(r.Context(), id)
	if err != nil || storage.ID != id {
		return Storage{}, "", http.StatusNotFound
	}
	root, status := s.storageUploadRoot(storage)
	if status != 0 {
		return Storage{}, "", status
	}
	return storage, root, 0
}

func (s *Server) folders(w http.ResponseWriter, r *http.Request) {
	storage, _, status := s.uploadTarget(r)
	if status != 0 {
		http.Error(w, "storage unavailable", status)
		return
	}
	folders, err := ListFolders(storage.Root)
	if err != nil {
		http.Error(w, "cannot list folders", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(folders)
}

func (s *Server) uploadISO(w http.ResponseWriter, r *http.Request) {
	storage, uploadRoot, status := s.uploadTarget(r)
	if status != 0 {
		http.Error(w, "storage unavailable", status)
		return
	}
	name := r.URL.Query().Get("name")
	folder := r.URL.Query().Get("folder")
	expectedKind := r.URL.Query().Get("expected_kind")
	streamMode := r.URL.Query().Get("stream") == "1"
	checksumAlgo := r.URL.Query().Get("checksum_algo")
	checksumValue := r.URL.Query().Get("checksum_value")
	if _, _, err := ValidateChecksum(checksumAlgo, checksumValue); err != nil {
		http.Error(w, "invalid checksum parameters", http.StatusBadRequest)
		return
	}
	size := r.ContentLength
	if streamMode && size < 0 {
		size = -1
	} else if size <= 0 || size > MaxISOBytes {
		http.Error(w, "invalid image name, kind or size", http.StatusBadRequest)
		return
	}
	if !ValidExpectedKind(expectedKind) || !ValidImageName(name, expectedKind) {
		http.Error(w, "invalid image name, kind or size", http.StatusBadRequest)
		return
	}
	// An SMB or NFS upload goes through its own mount; it must not change under
	// the transfer.
	separateMount := storage.Kind == "smb" || storage.Kind == "nfs"
	mountBefore, ok := "", true
	if separateMount {
		mountBefore, ok = s.mountIdentity(uploadRoot)
	}
	if !ok {
		http.Error(w, "upload mount unavailable", http.StatusServiceUnavailable)
		return
	}
	targetRel := name
	if cleanFolder := strings.Trim(path.Clean("/"+strings.ReplaceAll(folder, "\\", "/")), "/"); cleanFolder != "" && cleanFolder != "." {
		targetRel = cleanFolder + "/" + name
	}
	uploadKey := fmt.Sprintf("%d:%s", storage.ID, targetRel)
	s.mu.Lock()
	if s.uploadPaths == nil {
		s.uploadPaths = map[string]bool{}
	}
	if s.uploadCounts == nil {
		s.uploadCounts = map[int64]int{}
	}
	if s.uploadPaths[uploadKey] {
		s.mu.Unlock()
		http.Error(w, "upload already running", http.StatusConflict)
		return
	}
	s.uploadPaths[uploadKey] = true
	s.uploadCounts[storage.ID]++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.uploadPaths, uploadKey)
		if s.uploadCounts[storage.ID] <= 1 {
			delete(s.uploadCounts, storage.ID)
		} else {
			s.uploadCounts[storage.ID]--
		}
		s.mu.Unlock()
	}()
	body := &idleDeadlineReader{r: r.Body, rc: http.NewResponseController(w), idle: uploadIdleReadTimeout}
	result, err := ReceiveImageWithOptions(r.Context(), uploadRoot, folder, name, expectedKind, body, size, ReceiveOptions{
		ChecksumAlgo:  checksumAlgo,
		ChecksumValue: checksumValue,
	})
	if err != nil {
		http.Error(w, "image upload failed: "+safeUploadError(err), uploadErrorStatus(err))
		return
	}
	if mountAfter, ok := s.mountIdentity(uploadRoot); separateMount && (!ok || mountAfter != mountBefore) {
		http.Error(w, "upload mount changed", http.StatusServiceUnavailable)
		return
	}
	file, err := os.Stat(filepath.Join(uploadRoot, filepath.FromSlash(result.Path)))
	if err != nil {
		http.Error(w, "uploaded image unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := s.repo.RecordUpload(r.Context(), Image{StorageID: storage.ID, Path: result.Path, Kind: result.Kind, Size: file.Size(), Modified: file.ModTime(), Present: true, SHA256: result.SHA256}); err != nil {
		http.Error(w, "image saved; refresh storage catalog", http.StatusServiceUnavailable)
		return
	}
	s.notifyHashIndexer()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(result)
}
