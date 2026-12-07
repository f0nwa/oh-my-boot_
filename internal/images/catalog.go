package images

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

type Storage struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Root       string     `json:"root"`
	Key        string     `json:"key,omitempty"`
	Server     string     `json:"server,omitempty"`
	Share      string     `json:"share,omitempty"`
	Subpath        string     `json:"subpath,omitempty"`
	ExportPath     string     `json:"export_path,omitempty"`
	NFSVersion     string     `json:"nfs_version,omitempty"`
	HostPath       string     `json:"host_path,omitempty"`
	MountPoint     string     `json:"mount_point,omitempty"`
	FSType         string     `json:"fs_type,omitempty"`
	UploadsEnabled bool       `json:"uploads_enabled,omitempty"`
	State          string     `json:"state"`
	Error      string     `json:"error,omitempty"`
	LastScanAt *time.Time `json:"last_scan_at,omitempty"`
	// Filled when the catalog is served, not stored: the size of the file
	// system under Root and what is free on it, and whether ISO files can be
	// uploaded into it.
	Total   int64 `json:"total,omitempty"`
	Free    int64 `json:"free,omitempty"`
	Uploads bool  `json:"uploads,omitempty"`
	// ISOBytes sums present image files (ISO, WIM, ESD) in the catalog;
	// OtherBytes is the size of other regular files recorded during the latest scan.
	ISOBytes   int64 `json:"iso_bytes,omitempty"`
	OtherBytes int64 `json:"other_bytes,omitempty"`
}

type Image struct {
	FirstSeenAt      *time.Time `json:"first_seen_at,omitempty"`
	StorageID        int64      `json:"storage_id"`
	Path             string     `json:"path"`
	Kind             string     `json:"kind"`
	Size             int64      `json:"size"`
	Modified         time.Time  `json:"modified"`
	Present          bool       `json:"present"`
	SHA256           string     `json:"sha256,omitempty"`
	SHA256ComputedAt *time.Time `json:"sha256_computed_at,omitempty"`
}

// CatalogSettings configures background catalog scanning and SHA-256 indexing in omb-images.
type CatalogSettings struct {
	RescanEnabled         bool      `json:"rescan_enabled"`
	RescanIntervalMinutes int       `json:"rescan_interval_minutes"`
	HashIndexEnabled      bool      `json:"hash_index_enabled"`
	HashIndexRateMBps     int       `json:"hash_index_rate_mbps"`
	UpdatedAt             time.Time `json:"updated_at,omitempty"`
}

func DefaultCatalogSettings() CatalogSettings {
	return CatalogSettings{
		RescanEnabled:         true,
		RescanIntervalMinutes: 30,
		HashIndexEnabled:      true,
		HashIndexRateMBps:     50,
	}
}

// HashIndexCurrent describes the image currently being hashed by HashIndexer.
type HashIndexCurrent struct {
	StorageID   int64  `json:"storage_id"`
	StorageName string `json:"storage_name"`
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	BytesDone   int64  `json:"bytes_done"`
	Percent     int    `json:"percent"`
	SpeedBPS    int64  `json:"speed_bps"`
}

// HashIndexStatus reports live background SHA-256 queue progress and settings.
type HashIndexStatus struct {
	Enabled      bool              `json:"enabled"`
	RateMBps     int               `json:"rate_mbps"`
	State        string            `json:"state"` // "idle", "running", "paused", "disabled"
	TotalCount   int               `json:"total_count"`
	IndexedCount int               `json:"indexed_count"`
	PendingCount int               `json:"pending_count"`
	Current      *HashIndexCurrent `json:"current,omitempty"`
}

// HashIndexCandidate is an image awaiting SHA-256 calculation.
type HashIndexCandidate struct {
	StorageID   int64
	StorageName string
	StorageKind string
	StorageRoot string
	Path        string
	Size        int64
	Modified    time.Time
}

// HashIndexCounts summarizes indexing coverage across ready storages.
type HashIndexCounts struct {
	Total   int
	Indexed int
	Pending int
}

// ScanResult holds the ISO inventory and total size of non-ISO regular files
// discovered in a storage root.
type ScanResult struct {
	Images     []Image
	OtherBytes int64
}

// isSkippableWalkError reports errors confined to a single nested entry
// (disappeared file, broken filename charset, restricted ACL on a shared NAS)
// that should not mark the entire storage unavailable. Root errors and mount or
// transport failures (EIO, ESTALE, ENOTCONN, EHOSTDOWN, ETIMEDOUT) remain fatal.
func isSkippableWalkError(err error) bool {
	return errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, os.ErrPermission) ||
		errors.Is(err, syscall.EILSEQ) ||
		errors.Is(err, syscall.ENAMETOOLONG)
}

// Scan inventories regular ISO files and totals other regular files without
// following symlinks or changing files.
func Scan(root string) (ScanResult, error) {
	if err := validateRootPath(root); err != nil {
		return ScanResult{}, err
	}
	images := []Image{}
	var otherBytes int64
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path != root && isSkippableWalkError(walkErr) {
				log.Printf("omb-images: scan skipping unreadable path %s: %v", path, walkErr)
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			if path != root {
				name := entry.Name()
				if strings.EqualFold(name, "#recycle") || strings.EqualFold(name, ".trash") || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		name := entry.Name()
		if strings.HasPrefix(name, "._") || strings.EqualFold(name, ".ds_store") {
			return nil
		}
		fileInfo, err := entry.Info()
		if err != nil {
			if isSkippableWalkError(err) {
				log.Printf("omb-images: scan skipping unreadable file %s: %v", path, err)
				return nil
			}
			return err
		}
		if !fileInfo.Mode().IsRegular() {
			return nil
		}
		kind, ok := ImageKindFromPath(name)
		if !ok {
			if (strings.HasPrefix(name, ".omb-upload-") || strings.HasPrefix(name, ".omb-migrate-")) && strings.HasSuffix(name, ".part") {
				return nil
			}
			otherBytes += fileInfo.Size()
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		images = append(images, Image{Path: filepath.ToSlash(rel), Kind: kind, Size: fileInfo.Size(), Modified: fileInfo.ModTime(), Present: true})
		return nil
	})
	if err != nil {
		return ScanResult{}, err
	}
	sort.Slice(images, func(i, j int) bool { return images[i].Path < images[j].Path })
	return ScanResult{Images: images, OtherBytes: otherBytes}, nil
}
