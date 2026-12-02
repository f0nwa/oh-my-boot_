package boot

import (
	"context"
	"testing"
	"time"
)

func TestInstallReportTokenGenerationAndHashing(t *testing.T) {
	raw, hash, err := GenerateInstallReportToken()
	if err != nil {
		t.Fatalf("GenerateInstallReportToken: %v", err)
	}
	if len(raw) != 43 {
		t.Fatalf("raw token len = %d, want 43", len(raw))
	}
	if len(hash) != 64 {
		t.Fatalf("hash len = %d, want 64", len(hash))
	}
	gotHash, ok := HashInstallReportToken(raw)
	if !ok || gotHash != hash {
		t.Fatalf("HashInstallReportToken(%q) = (%q, %v), want (%q, true)", raw, gotHash, ok, hash)
	}
	if _, ok := HashInstallReportToken("short"); ok {
		t.Fatal("expected short token to be rejected")
	}
	if _, ok := HashInstallReportToken(raw + "!"); ok {
		t.Fatal("expected invalid character in token to be rejected")
	}
}

func TestMemoryInstallReportTokenStoreLifecycle(t *testing.T) {
	store := NewMemoryInstallReportTokenStore()
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)

	_, hash, err := GenerateInstallReportToken()
	if err != nil {
		t.Fatal(err)
	}
	err = store.CreateInstallReportToken(ctx, InstallReportToken{
		TokenHash:      hash,
		MAC:            "BC:24:11:0C:5A:D0",
		InstallationID: 42,
		OSKind:         InstallReportOSWindows,
		CreatedAt:      now,
		ExpiresAt:      now.Add(InstallReportTokenTTL),
	})
	if err != nil {
		t.Fatalf("CreateInstallReportToken: %v", err)
	}

	tok, res, err := store.ConsumeInstallReportToken(ctx, hash, now.Add(10*time.Minute))
	if err != nil || res != InstallReportConsumed {
		t.Fatalf("first consume = (%v, %v), want Consumed", res, err)
	}
	if tok.MAC != "bc:24:11:0c:5a:d0" || tok.InstallationID != 42 || tok.OSKind != InstallReportOSWindows {
		t.Fatalf("unexpected consumed token: %+v", tok)
	}

	_, res, err = store.ConsumeInstallReportToken(ctx, hash, now.Add(15*time.Minute))
	if err != nil || res != InstallReportAlreadyUsed {
		t.Fatalf("second consume = (%v, %v), want AlreadyUsed", res, err)
	}

	_, res, err = store.ConsumeInstallReportToken(ctx, hash, now.Add(InstallReportTokenTTL+time.Second))
	if err != nil || res != InstallReportNotFound {
		t.Fatalf("expired consume = (%v, %v), want NotFound", res, err)
	}

	_, res, err = store.ConsumeInstallReportToken(ctx, "0000000000000000000000000000000000000000000000000000000000000000", now)
	if err != nil || res != InstallReportNotFound {
		t.Fatalf("unknown consume = (%v, %v), want NotFound", res, err)
	}

	// Cleanup of stale tokens older than 24h on next Create.
	_, hash2, _ := GenerateInstallReportToken()
	if err := store.CreateInstallReportToken(ctx, InstallReportToken{
		TokenHash:      hash2,
		MAC:            "52:54:00:8a:11:04",
		InstallationID: 7,
		OSKind:         InstallReportOSUbuntu,
		CreatedAt:      now.Add(30 * time.Hour),
		ExpiresAt:      now.Add(34 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if _, exists := store.tokens[hash]; exists {
		t.Fatal("expected expired token older than 24h to be cleaned up")
	}
}
