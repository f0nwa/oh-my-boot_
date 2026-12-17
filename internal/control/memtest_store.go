package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strconv"
	"strings"

	"omb/internal/boot"

	"github.com/jackc/pgx/v5"
)

// CreateMemtestSource creates or reuses a Memtest86+ boot profile for an ISO
// whose hybrid binary was extracted and validated by omb-agent.
func (s Store) CreateMemtestSource(ctx context.Context, storageID int64, isoPath, binSHA256, version, title string, binaryData []byte) (BootProfile, error) {
	if storageID <= 0 || isoPath == "" || strings.HasPrefix(isoPath, "/") || strings.ContainsAny(isoPath, "\\\x00") || path.Clean(isoPath) != isoPath || isoPath == ".." || strings.HasPrefix(isoPath, "../") || !strings.EqualFold(path.Ext(isoPath), ".iso") || !ubuntuSourceDigest.MatchString(binSHA256) || strings.TrimSpace(title) == "" {
		return BootProfile{}, fmt.Errorf("invalid Memtest86+ source identity")
	}
	if len(binaryData) < boot.MinMemtestAssetBytes || len(binaryData) > 2<<20 {
		return BootProfile{}, fmt.Errorf("invalid Memtest86+ binary size")
	}
	sum := sha256.Sum256(binaryData)
	if hex.EncodeToString(sum[:]) != binSHA256 {
		return BootProfile{}, fmt.Errorf("Memtest86+ binary SHA-256 mismatch")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return BootProfile{}, err
	}
	defer tx.Rollback(ctx)
	key := "memtest:" + strconv.FormatInt(storageID, 10) + ":" + isoPath + ":" + binSHA256
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, key); err != nil {
		return BootProfile{}, err
	}
	var profile BootProfile
	err = tx.QueryRow(ctx,
		`SELECT b.id,b.kind,b.title,m.id,m.storage_id,m.path,m.bin_sha256,m.version,m.state
		 FROM memtest_sources m JOIN boot_profiles b ON b.id=m.boot_profile_id
		 WHERE m.storage_id=$1 AND m.path=$2 AND m.bin_sha256=$3`,
		storageID, isoPath, binSHA256,
	).Scan(&profile.ID, &profile.Kind, &profile.Title, &profile.MemtestSourceID, &profile.MemtestStorageID, &profile.MemtestPath, &profile.MemtestSHA256, &profile.MemtestVersion, &profile.MemtestState)
	if err == pgx.ErrNoRows {
		profile = BootProfile{
			Kind:             BootProfileMemtestISO,
			Title:            strings.TrimSpace(title),
			MemtestStorageID: storageID,
			MemtestPath:      isoPath,
			MemtestSHA256:    binSHA256,
			MemtestVersion:   strings.TrimSpace(version),
			MemtestState:     "ready",
		}
		if err = tx.QueryRow(ctx, `INSERT INTO boot_profiles(kind,title) VALUES($1,$2) RETURNING id`, profile.Kind, profile.Title).Scan(&profile.ID); err != nil {
			return BootProfile{}, err
		}
		if err = tx.QueryRow(ctx,
			`INSERT INTO memtest_sources(boot_profile_id,storage_id,path,bin_sha256,version,binary_data,state)
			 VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
			profile.ID, storageID, isoPath, binSHA256, profile.MemtestVersion, binaryData, profile.MemtestState,
		).Scan(&profile.MemtestSourceID); err != nil {
			return BootProfile{}, err
		}
	} else if err != nil {
		return BootProfile{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return BootProfile{}, err
	}
	return profile, nil
}

// MemtestSourceByBootProfile returns the stored Memtest86+ source including its binary payload.
func (s Store) MemtestSourceByBootProfile(ctx context.Context, bootProfileID int64) (MemtestSourceRecord, error) {
	var rec MemtestSourceRecord
	err := s.Pool.QueryRow(ctx,
		`SELECT id,boot_profile_id,storage_id,path,bin_sha256,version,binary_data,state,error
		 FROM memtest_sources WHERE boot_profile_id=$1`,
		bootProfileID,
	).Scan(&rec.ID, &rec.BootProfileID, &rec.StorageID, &rec.Path, &rec.BinSHA256, &rec.Version, &rec.BinaryData, &rec.State, &rec.Error)
	return rec, err
}
