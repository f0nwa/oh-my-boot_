package control

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecureBootStoreKeyEncryption(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	box, err := NewSecretBox(key)
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	otherBox, err := NewSecretBox(bytes.Repeat([]byte{0x24}, 32))
	if err != nil {
		t.Fatalf("NewSecretBox(other): %v", err)
	}

	plain := []byte("fake-pkcs8-private-key-material-for-secure-boot")
	enc, err := EncryptSecureBootKey(box, plain)
	if err != nil {
		t.Fatalf("EncryptSecureBootKey: %v", err)
	}
	if bytes.Contains(enc, plain) {
		t.Fatal("ciphertext contains plaintext key")
	}

	got, err := DecryptSecureBootKey(box, enc)
	if err != nil {
		t.Fatalf("DecryptSecureBootKey: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("DecryptSecureBootKey = %q, want %q", got, plain)
	}

	// Verify AAD binding to provider "secure_boot".
	direct, err := box.Decrypt("secure_boot", enc)
	if err != nil || !bytes.Equal(direct, plain) {
		t.Fatalf("box.Decrypt(secure_boot) = %q, err=%v; want %q", direct, err, plain)
	}
	if _, err := box.Decrypt("ldap", enc); !errors.Is(err, ErrSecretsDecrypt) {
		t.Fatalf("box.Decrypt(ldap) error = %v, want ErrSecretsDecrypt", err)
	}
	if _, err := DecryptSecureBootKey(otherBox, enc); !errors.Is(err, ErrSecretsDecrypt) {
		t.Fatalf("wrong key error = %v, want ErrSecretsDecrypt", err)
	}

	tampered := append([]byte(nil), enc...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := DecryptSecureBootKey(box, tampered); !errors.Is(err, ErrSecretsDecrypt) {
		t.Fatalf("tampered ciphertext error = %v, want ErrSecretsDecrypt", err)
	}

	if _, err := EncryptSecureBootKey(nil, plain); !errors.Is(err, ErrSecretsKeyMissing) {
		t.Fatalf("nil box encrypt error = %v, want ErrSecretsKeyMissing", err)
	}
	if _, err := DecryptSecureBootKey(nil, enc); !errors.Is(err, ErrSecretsKeyMissing) {
		t.Fatalf("nil box decrypt error = %v, want ErrSecretsKeyMissing", err)
	}
	if _, err := EncryptSecureBootKey(box, nil); err == nil {
		t.Fatal("expected error when encrypting empty key")
	}
}

func TestSecureBootStoreLifecycle(t *testing.T) {
	ctx := context.Background()
	store := installationTestStore(t)

	// Compile-time interface check for both Store and *Store.
	var _ SecureBootStore = store
	var _ SecureBootStore = &store

	// Empty state.
	if _, ok, err := store.ActiveSecureBootCert(ctx); err != nil || ok {
		t.Fatalf("initial ActiveSecureBootCert: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.PendingSecureBootCSR(ctx); err != nil || ok {
		t.Fatalf("initial PendingSecureBootCSR: ok=%v err=%v", ok, err)
	}

	box, err := NewSecretBox(bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		t.Fatal(err)
	}
	encKey1, err := EncryptSecureBootKey(box, []byte("pkcs8-key-1"))
	if err != nil {
		t.Fatal(err)
	}
	encKey2, err := EncryptSecureBootKey(box, []byte("pkcs8-key-2"))
	if err != nil {
		t.Fatal(err)
	}
	encKeyCSR1, err := EncryptSecureBootKey(box, []byte("pkcs8-key-csr-1"))
	if err != nil {
		t.Fatal(err)
	}
	encKeyCSR2, err := EncryptSecureBootKey(box, []byte("pkcs8-key-csr-2"))
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(365 * 24 * time.Hour)

	// 1. SaveActiveSecureBootCert -> ActiveSecureBootCert returns it.
	first, err := store.SaveActiveSecureBootCert(ctx, SecureBootCert{
		Source:     SecureBootCertSourceGenerated,
		OwnerGUID:  "11111111-2222-3333-4444-555555555555",
		Subject:    "CN=OMB Boot 1,O=Lab",
		Issuer:     "CN=OMB Boot 1,O=Lab",
		CertSHA256: strings.Repeat("a", 64),
		CertDER:    []byte("cert-der-1"),
		KeyEnc:     encKey1,
		NotBefore:  t0,
		NotAfter:   t1,
		CreatedBy:  "admin",
	})
	if err != nil {
		t.Fatalf("SaveActiveSecureBootCert(first): %v", err)
	}
	if first.ID == 0 || first.State != SecureBootCertStateActive || first.ActivatedAt == nil || first.CreatedAt.IsZero() {
		t.Fatalf("unexpected first cert: %+v", first)
	}

	gotActive, ok, err := store.ActiveSecureBootCert(ctx)
	if err != nil || !ok {
		t.Fatalf("ActiveSecureBootCert: ok=%v err=%v", ok, err)
	}
	if gotActive.ID != first.ID || gotActive.OwnerGUID != first.OwnerGUID || !bytes.Equal(gotActive.CertDER, []byte("cert-der-1")) || !bytes.Equal(gotActive.KeyEnc, encKey1) {
		t.Fatalf("ActiveSecureBootCert mismatch: got=%+v want=%+v", gotActive, first)
	}
	if !gotActive.NotBefore.Equal(t0) || !gotActive.NotAfter.Equal(t1) {
		t.Fatalf("validity mismatch: %v..%v, want %v..%v", gotActive.NotBefore, gotActive.NotAfter, t0, t1)
	}

	// 2. Second SaveActiveSecureBootCert archives the first and activates the new one.
	second, err := store.SaveActiveSecureBootCert(ctx, SecureBootCert{
		Source:     SecureBootCertSourceImported,
		OwnerGUID:  "66666666-7777-8888-9999-aaaaaaaaaaaa",
		Subject:    "CN=Corp SB,O=Corp",
		Issuer:     "CN=Corp CA,O=Corp",
		CertSHA256: strings.Repeat("b", 64),
		CertDER:    []byte("cert-der-2"),
		KeyEnc:     encKey2,
		NotBefore:  t0,
		NotAfter:   t1.Add(365 * 24 * time.Hour),
		CreatedBy:  "admin",
	})
	if err != nil {
		t.Fatalf("SaveActiveSecureBootCert(second): %v", err)
	}
	if second.ID == first.ID || second.State != SecureBootCertStateActive {
		t.Fatalf("unexpected second cert: %+v", second)
	}
	var firstState string
	if err := store.Pool.QueryRow(ctx, `SELECT state FROM secure_boot_certs WHERE id = $1`, first.ID).Scan(&firstState); err != nil {
		t.Fatal(err)
	}
	if firstState != SecureBootCertStateArchived {
		t.Fatalf("first cert state = %q, want %q", firstState, SecureBootCertStateArchived)
	}

	// 3. SavePendingSecureBootCSR twice replaces previous pending_csr cleanly.
	csr1, err := store.SavePendingSecureBootCSR(ctx, SecureBootCert{
		Source:    SecureBootCertSourceCSR,
		OwnerGUID: "bbbbbbbb-cccc-dddd-eeee-ffffffffffff",
		Subject:   "CN=CSR 1,O=Corp",
		CSRPEM:    []byte("-----BEGIN CERTIFICATE REQUEST-----\nCSR1\n-----END CERTIFICATE REQUEST-----\n"),
		KeyEnc:    encKeyCSR1,
		CreatedBy: "admin",
	})
	if err != nil {
		t.Fatalf("SavePendingSecureBootCSR(1): %v", err)
	}
	if csr1.State != SecureBootCertStatePendingCSR || csr1.ActivatedAt != nil || !csr1.NotBefore.IsZero() || !csr1.NotAfter.IsZero() {
		t.Fatalf("unexpected csr1: %+v", csr1)
	}

	csr2, err := store.SavePendingSecureBootCSR(ctx, SecureBootCert{
		Source:    SecureBootCertSourceCSR,
		OwnerGUID: "cccccccc-dddd-eeee-ffff-000000000000",
		Subject:   "CN=CSR 2,O=Corp",
		CSRPEM:    []byte("-----BEGIN CERTIFICATE REQUEST-----\nCSR2\n-----END CERTIFICATE REQUEST-----\n"),
		KeyEnc:    encKeyCSR2,
		CreatedBy: "operator",
	})
	if err != nil {
		t.Fatalf("SavePendingSecureBootCSR(2): %v", err)
	}
	if csr2.ID == csr1.ID {
		t.Fatalf("expected new CSR row, got same id %d", csr2.ID)
	}
	gotCSR, ok, err := store.PendingSecureBootCSR(ctx)
	if err != nil || !ok {
		t.Fatalf("PendingSecureBootCSR: ok=%v err=%v", ok, err)
	}
	if gotCSR.ID != csr2.ID || gotCSR.Subject != "CN=CSR 2,O=Corp" || !bytes.Equal(gotCSR.KeyEnc, encKeyCSR2) {
		t.Fatalf("PendingSecureBootCSR mismatch: %+v", gotCSR)
	}
	// Active cert must still be second.
	gotActive, ok, err = store.ActiveSecureBootCert(ctx)
	if err != nil || !ok || gotActive.ID != second.ID {
		t.Fatalf("active cert disturbed by CSR save: ok=%v id=%d err=%v", ok, gotActive.ID, err)
	}

	// 4. ActivatePendingSecureBootCSR archives second and promotes csr2 to active.
	csrNotBefore := t0.Add(24 * time.Hour)
	csrNotAfter := t1.Add(2 * 365 * 24 * time.Hour)
	activated, err := store.ActivatePendingSecureBootCSR(
		ctx,
		[]byte("signed-csr-cert-der"),
		"CN=CSR 2 Signed,O=Corp",
		"CN=Corp Issuing CA,O=Corp",
		strings.Repeat("c", 64),
		csrNotBefore,
		csrNotAfter,
	)
	if err != nil {
		t.Fatalf("ActivatePendingSecureBootCSR: %v", err)
	}
	if activated.ID != csr2.ID || activated.State != SecureBootCertStateActive || activated.ActivatedAt == nil {
		t.Fatalf("unexpected activated cert: %+v", activated)
	}
	if activated.OwnerGUID != csr2.OwnerGUID || !bytes.Equal(activated.KeyEnc, encKeyCSR2) || !bytes.Equal(activated.CertDER, []byte("signed-csr-cert-der")) {
		t.Fatalf("activated cert fields mismatch: %+v", activated)
	}
	if activated.Issuer != "CN=Corp Issuing CA,O=Corp" || activated.CertSHA256 != strings.Repeat("c", 64) {
		t.Fatalf("activated cert metadata mismatch: %+v", activated)
	}
	if !activated.NotBefore.Equal(csrNotBefore) || !activated.NotAfter.Equal(csrNotAfter) {
		t.Fatalf("activated cert validity mismatch: %v..%v", activated.NotBefore, activated.NotAfter)
	}

	// No pending CSR left.
	if _, ok, err := store.PendingSecureBootCSR(ctx); err != nil || ok {
		t.Fatalf("expected no pending CSR after activation: ok=%v err=%v", ok, err)
	}
	// Previous active (second) is archived.
	var secondState string
	if err := store.Pool.QueryRow(ctx, `SELECT state FROM secure_boot_certs WHERE id = $1`, second.ID).Scan(&secondState); err != nil {
		t.Fatal(err)
	}
	if secondState != SecureBootCertStateArchived {
		t.Fatalf("second cert state = %q, want %q", secondState, SecureBootCertStateArchived)
	}

	// 5. ActivatePendingSecureBootCSR without pending CSR fails and keeps active intact.
	if _, err := store.ActivatePendingSecureBootCSR(ctx, []byte("x"), "CN=X", "CN=CA", strings.Repeat("d", 64), t0, t1); !errors.Is(err, ErrSecureBootPendingCSRNotFound) {
		t.Fatalf("ActivatePendingSecureBootCSR without pending: err=%v, want ErrSecureBootPendingCSRNotFound", err)
	}
	gotActive, ok, err = store.ActiveSecureBootCert(ctx)
	if err != nil || !ok || gotActive.ID != activated.ID {
		t.Fatalf("active cert lost after failed CSR activation: ok=%v id=%d err=%v", ok, gotActive.ID, err)
	}

	// 6. CancelPendingSecureBootCSR deletes pending_csr and is idempotent.
	if _, err := store.SavePendingSecureBootCSR(ctx, SecureBootCert{
		Source:    SecureBootCertSourceCSR,
		OwnerGUID: "dddddddd-eeee-ffff-0000-111111111111",
		Subject:   "CN=Cancel Me",
		CSRPEM:    []byte("CSR-CANCEL"),
		KeyEnc:    encKeyCSR1,
		CreatedBy: "admin",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CancelPendingSecureBootCSR(ctx); err != nil {
		t.Fatalf("CancelPendingSecureBootCSR: %v", err)
	}
	if _, ok, err := store.PendingSecureBootCSR(ctx); err != nil || ok {
		t.Fatalf("pending CSR still present after cancel: ok=%v err=%v", ok, err)
	}
	if err := store.CancelPendingSecureBootCSR(ctx); err != nil {
		t.Fatalf("idempotent CancelPendingSecureBootCSR: %v", err)
	}

	// 7. DisableActiveSecureBootCert archives active and is idempotent.
	if err := store.DisableActiveSecureBootCert(ctx); err != nil {
		t.Fatalf("DisableActiveSecureBootCert: %v", err)
	}
	if _, ok, err := store.ActiveSecureBootCert(ctx); err != nil || ok {
		t.Fatalf("active cert still present after disable: ok=%v err=%v", ok, err)
	}
	var activatedState string
	if err := store.Pool.QueryRow(ctx, `SELECT state FROM secure_boot_certs WHERE id = $1`, activated.ID).Scan(&activatedState); err != nil {
		t.Fatal(err)
	}
	if activatedState != SecureBootCertStateArchived {
		t.Fatalf("activated cert state after disable = %q, want %q", activatedState, SecureBootCertStateArchived)
	}
	if err := store.DisableActiveSecureBootCert(ctx); err != nil {
		t.Fatalf("idempotent DisableActiveSecureBootCert: %v", err)
	}

	// 8. ListArchivedSecureBootCerts returns all archived certs with non-empty cert_der, newest first.
	// Insert an archived row with empty cert_der to confirm it is filtered out.
	if _, err := store.Pool.Exec(ctx, `
		INSERT INTO secure_boot_certs (state, source, owner_guid, subject, issuer, cert_sha256, cert_der, key_enc, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, ''::bytea, $7, 'admin')`,
		SecureBootCertStateArchived, SecureBootCertSourceCSR, "eeeeeeee-ffff-0000-1111-222222222222",
		"CN=Empty DER", "", "", encKey1,
	); err != nil {
		t.Fatalf("insert empty cert_der archived row: %v", err)
	}

	archived, err := store.ListArchivedSecureBootCerts(ctx)
	if err != nil {
		t.Fatalf("ListArchivedSecureBootCerts: %v", err)
	}
	if len(archived) != 3 {
		t.Fatalf("ListArchivedSecureBootCerts len = %d, want 3: %+v", len(archived), archived)
	}
	// Order: activated (newest) -> second -> first (oldest).
	if archived[0].ID != activated.ID || archived[1].ID != second.ID || archived[2].ID != first.ID {
		t.Fatalf("ListArchivedSecureBootCerts order = [%d, %d, %d], want [%d, %d, %d]",
			archived[0].ID, archived[1].ID, archived[2].ID, activated.ID, second.ID, first.ID)
	}

	// 9. ArchivedSecureBootCertByID finds archived row and returns false for missing ID.
	gotArch, ok, err := store.ArchivedSecureBootCertByID(ctx, first.ID)
	if err != nil || !ok || gotArch.ID != first.ID || !bytes.Equal(gotArch.CertDER, []byte("cert-der-1")) {
		t.Fatalf("ArchivedSecureBootCertByID(first): ok=%v err=%v rec=%+v", ok, err, gotArch)
	}
	if _, ok, err := store.ArchivedSecureBootCertByID(ctx, 999999); err != nil || ok {
		t.Fatalf("ArchivedSecureBootCertByID(missing): ok=%v err=%v", ok, err)
	}

	// 10. ActivateArchivedSecureBootCert promotes first to active and archives any current active.
	restored, err := store.ActivateArchivedSecureBootCert(ctx, first.ID)
	if err != nil {
		t.Fatalf("ActivateArchivedSecureBootCert(first): %v", err)
	}
	if restored.ID != first.ID || restored.State != SecureBootCertStateActive || restored.ActivatedAt == nil {
		t.Fatalf("unexpected restored cert: %+v", restored)
	}
	// Active cert is no longer returned by ArchivedSecureBootCertByID.
	if _, ok, err := store.ArchivedSecureBootCertByID(ctx, first.ID); err != nil || ok {
		t.Fatalf("ArchivedSecureBootCertByID(active): ok=%v err=%v", ok, err)
	}
	// Calling ActivateArchivedSecureBootCert on an already-active or nonexistent ID returns ErrSecureBootArchivedNotFound.
	if _, err := store.ActivateArchivedSecureBootCert(ctx, first.ID); !errors.Is(err, ErrSecureBootArchivedNotFound) {
		t.Fatalf("ActivateArchivedSecureBootCert(active): err=%v, want ErrSecureBootArchivedNotFound", err)
	}
	if _, err := store.ActivateArchivedSecureBootCert(ctx, 999999); !errors.Is(err, ErrSecureBootArchivedNotFound) {
		t.Fatalf("ActivateArchivedSecureBootCert(missing): err=%v, want ErrSecureBootArchivedNotFound", err)
	}

	// Activating second archives first again.
	restored2, err := store.ActivateArchivedSecureBootCert(ctx, second.ID)
	if err != nil {
		t.Fatalf("ActivateArchivedSecureBootCert(second): %v", err)
	}
	if restored2.ID != second.ID || restored2.State != SecureBootCertStateActive {
		t.Fatalf("unexpected restored2 cert: %+v", restored2)
	}
	if _, ok, err := store.ArchivedSecureBootCertByID(ctx, first.ID); err != nil || !ok {
		t.Fatalf("expected first to be archived again: ok=%v err=%v", ok, err)
	}

	// 11. DeleteArchivedSecureBootCert deletes archived row and refuses active/missing rows.
	if err := store.DeleteArchivedSecureBootCert(ctx, second.ID); !errors.Is(err, ErrSecureBootArchivedNotFound) {
		t.Fatalf("DeleteArchivedSecureBootCert(active): err=%v, want ErrSecureBootArchivedNotFound", err)
	}
	if err := store.DeleteArchivedSecureBootCert(ctx, first.ID); err != nil {
		t.Fatalf("DeleteArchivedSecureBootCert(first): %v", err)
	}
	if _, ok, err := store.ArchivedSecureBootCertByID(ctx, first.ID); err != nil || ok {
		t.Fatalf("first cert still present after delete: ok=%v err=%v", ok, err)
	}
	if err := store.DeleteArchivedSecureBootCert(ctx, first.ID); !errors.Is(err, ErrSecureBootArchivedNotFound) {
		t.Fatalf("DeleteArchivedSecureBootCert(already deleted): err=%v, want ErrSecureBootArchivedNotFound", err)
	}
}

func TestSecureBootStoreMigrationIdempotent(t *testing.T) {
	ctx := context.Background()
	store := installationTestStore(t)

	if _, err := store.Pool.Exec(ctx, `DROP TABLE IF EXISTS secure_boot_certs`); err != nil {
		t.Fatal(err)
	}
	migrationPath := filepath.Join("..", "..", "deploy", "sql", "migrations", "omb_control", "0016_secure_boot_certs.sql")
	sqlBytes, err := os.ReadFile(migrationPath)
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := store.Pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration pass %d: %v", i+1, err)
		}
	}
}
