package control

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	SecureBootCertStatePendingCSR = "pending_csr"
	SecureBootCertStateActive     = "active"
	SecureBootCertStateArchived   = "archived"

	SecureBootCertSourceGenerated = "generated"
	SecureBootCertSourceCSR       = "csr"
	SecureBootCertSourceImported  = "imported"

	secureBootSecretProvider = "secure_boot"
)

var (
	// ErrSecureBootPendingCSRNotFound is returned when activating a CSR while none is pending.
	ErrSecureBootPendingCSRNotFound = errors.New("pending secure boot CSR not found")
	// ErrSecureBootArchivedNotFound is returned when an archived certificate with the given ID is not found.
	ErrSecureBootArchivedNotFound = errors.New("archived secure boot certificate not found")
)

// SecureBootCert represents a row in secure_boot_certs.
type SecureBootCert struct {
	ID          int64
	State       string
	Source      string
	OwnerGUID   string
	Subject     string
	Issuer      string
	CertSHA256  string
	CertDER     []byte
	CSRPEM      []byte
	KeyEnc      []byte
	NotBefore   time.Time
	NotAfter    time.Time
	CreatedBy   string
	CreatedAt   time.Time
	ActivatedAt *time.Time
}

// SecureBootStore manages custom Secure Boot signing certificates and pending CSRs.
type SecureBootStore interface {
	ActiveSecureBootCert(ctx context.Context) (SecureBootCert, bool, error)
	PendingSecureBootCSR(ctx context.Context) (SecureBootCert, bool, error)
	ListArchivedSecureBootCerts(ctx context.Context) ([]SecureBootCert, error)
	ArchivedSecureBootCertByID(ctx context.Context, id int64) (SecureBootCert, bool, error)
	SaveActiveSecureBootCert(ctx context.Context, cert SecureBootCert) (SecureBootCert, error)
	SavePendingSecureBootCSR(ctx context.Context, cert SecureBootCert) (SecureBootCert, error)
	ActivatePendingSecureBootCSR(ctx context.Context, certDER []byte, subject, issuer, sha256 string, notBefore, notAfter time.Time) (SecureBootCert, error)
	ActivateArchivedSecureBootCert(ctx context.Context, id int64) (SecureBootCert, error)
	DeleteArchivedSecureBootCert(ctx context.Context, id int64) error
	CancelPendingSecureBootCSR(ctx context.Context) error
	DisableActiveSecureBootCert(ctx context.Context) error
}

var (
	_ SecureBootStore = Store{}
	_ SecureBootStore = (*Store)(nil)
)

func (s *Server) secureBootStore() SecureBootStore {
	if s == nil || s.Store == nil {
		return nil
	}
	sb, _ := s.Store.(SecureBootStore)
	return sb
}

// EncryptSecureBootKey seals a PKCS#8 private key under the "secure_boot" SecretBox AAD.
func EncryptSecureBootKey(box *SecretBox, keyPKCS8 []byte) ([]byte, error) {
	if box == nil {
		return nil, ErrSecretsKeyMissing
	}
	if len(keyPKCS8) == 0 {
		return nil, fmt.Errorf("secure boot private key is empty")
	}
	return box.Encrypt(secureBootSecretProvider, keyPKCS8)
}

// DecryptSecureBootKey opens a stored Secure Boot private key sealed under the "secure_boot" AAD.
func DecryptSecureBootKey(box *SecretBox, keyEnc []byte) ([]byte, error) {
	if box == nil {
		return nil, ErrSecretsKeyMissing
	}
	return box.Decrypt(secureBootSecretProvider, keyEnc)
}

const secureBootCertColumns = `id, state, source, owner_guid, subject, issuer, cert_sha256,
	cert_der, csr_pem, key_enc, not_before, not_after, created_by, created_at, activated_at`

func scanSecureBootCert(row pgx.Row) (SecureBootCert, error) {
	var (
		rec         SecureBootCert
		notBefore   *time.Time
		notAfter    *time.Time
		activatedAt *time.Time
	)
	if err := row.Scan(
		&rec.ID,
		&rec.State,
		&rec.Source,
		&rec.OwnerGUID,
		&rec.Subject,
		&rec.Issuer,
		&rec.CertSHA256,
		&rec.CertDER,
		&rec.CSRPEM,
		&rec.KeyEnc,
		&notBefore,
		&notAfter,
		&rec.CreatedBy,
		&rec.CreatedAt,
		&activatedAt,
	); err != nil {
		return SecureBootCert{}, err
	}
	if notBefore != nil {
		rec.NotBefore = *notBefore
	}
	if notAfter != nil {
		rec.NotAfter = *notAfter
	}
	rec.ActivatedAt = activatedAt
	return rec, nil
}

func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	v := t
	return &v
}

// ActiveSecureBootCert returns the currently active custom Secure Boot certificate, if any.
func (s Store) ActiveSecureBootCert(ctx context.Context) (SecureBootCert, bool, error) {
	row := s.Pool.QueryRow(ctx,
		`SELECT `+secureBootCertColumns+` FROM secure_boot_certs WHERE state = $1 LIMIT 1`,
		SecureBootCertStateActive,
	)
	rec, err := scanSecureBootCert(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return SecureBootCert{}, false, nil
	}
	if err != nil {
		return SecureBootCert{}, false, err
	}
	return rec, true, nil
}

// PendingSecureBootCSR returns the pending CSR waiting for a signed certificate, if any.
func (s Store) PendingSecureBootCSR(ctx context.Context) (SecureBootCert, bool, error) {
	row := s.Pool.QueryRow(ctx,
		`SELECT `+secureBootCertColumns+` FROM secure_boot_certs WHERE state = $1 LIMIT 1`,
		SecureBootCertStatePendingCSR,
	)
	rec, err := scanSecureBootCert(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return SecureBootCert{}, false, nil
	}
	if err != nil {
		return SecureBootCert{}, false, err
	}
	return rec, true, nil
}

// SaveActiveSecureBootCert archives any existing active certificate and inserts cert as active.
func (s Store) SaveActiveSecureBootCert(ctx context.Context, cert SecureBootCert) (SecureBootCert, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SecureBootCert{}, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`UPDATE secure_boot_certs SET state = $1 WHERE state = $2`,
		SecureBootCertStateArchived, SecureBootCertStateActive,
	); err != nil {
		return SecureBootCert{}, err
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO secure_boot_certs (
			state, source, owner_guid, subject, issuer, cert_sha256,
			cert_der, csr_pem, key_enc, not_before, not_after, created_by, activated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12, COALESCE($13::timestamptz, now())
		)
		RETURNING `+secureBootCertColumns,
		SecureBootCertStateActive,
		cert.Source,
		cert.OwnerGUID,
		cert.Subject,
		cert.Issuer,
		cert.CertSHA256,
		cert.CertDER,
		cert.CSRPEM,
		cert.KeyEnc,
		nullableTime(cert.NotBefore),
		nullableTime(cert.NotAfter),
		cert.CreatedBy,
		cert.ActivatedAt,
	)
	saved, err := scanSecureBootCert(row)
	if err != nil {
		return SecureBootCert{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SecureBootCert{}, err
	}
	return saved, nil
}

// SavePendingSecureBootCSR replaces any existing pending CSR and stores the new one.
func (s Store) SavePendingSecureBootCSR(ctx context.Context, cert SecureBootCert) (SecureBootCert, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SecureBootCert{}, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`DELETE FROM secure_boot_certs WHERE state = $1`,
		SecureBootCertStatePendingCSR,
	); err != nil {
		return SecureBootCert{}, err
	}

	source := cert.Source
	if source == "" {
		source = SecureBootCertSourceCSR
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO secure_boot_certs (
			state, source, owner_guid, subject, issuer, cert_sha256,
			cert_der, csr_pem, key_enc, not_before, not_after, created_by, activated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12, NULL
		)
		RETURNING `+secureBootCertColumns,
		SecureBootCertStatePendingCSR,
		source,
		cert.OwnerGUID,
		cert.Subject,
		cert.Issuer,
		cert.CertSHA256,
		cert.CertDER,
		cert.CSRPEM,
		cert.KeyEnc,
		nullableTime(cert.NotBefore),
		nullableTime(cert.NotAfter),
		cert.CreatedBy,
	)
	saved, err := scanSecureBootCert(row)
	if err != nil {
		return SecureBootCert{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SecureBootCert{}, err
	}
	return saved, nil
}

// ActivatePendingSecureBootCSR archives any current active certificate and promotes the pending CSR to active.
func (s Store) ActivatePendingSecureBootCSR(
	ctx context.Context,
	certDER []byte,
	subject, issuer, sha256 string,
	notBefore, notAfter time.Time,
) (SecureBootCert, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SecureBootCert{}, err
	}
	defer tx.Rollback(ctx)

	var pendingID int64
	if err := tx.QueryRow(ctx,
		`SELECT id FROM secure_boot_certs WHERE state = $1 FOR UPDATE`,
		SecureBootCertStatePendingCSR,
	).Scan(&pendingID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SecureBootCert{}, ErrSecureBootPendingCSRNotFound
		}
		return SecureBootCert{}, err
	}

	if _, err := tx.Exec(ctx,
		`UPDATE secure_boot_certs SET state = $1 WHERE state = $2`,
		SecureBootCertStateArchived, SecureBootCertStateActive,
	); err != nil {
		return SecureBootCert{}, err
	}

	row := tx.QueryRow(ctx, `
		UPDATE secure_boot_certs
		SET state = $1,
		    cert_der = $2,
		    subject = $3,
		    issuer = $4,
		    cert_sha256 = $5,
		    not_before = $6,
		    not_after = $7,
		    activated_at = now()
		WHERE id = $8
		RETURNING `+secureBootCertColumns,
		SecureBootCertStateActive,
		certDER,
		subject,
		issuer,
		sha256,
		nullableTime(notBefore),
		nullableTime(notAfter),
		pendingID,
	)
	activated, err := scanSecureBootCert(row)
	if err != nil {
		return SecureBootCert{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SecureBootCert{}, err
	}
	return activated, nil
}

// CancelPendingSecureBootCSR removes the pending CSR row, if any.
func (s Store) CancelPendingSecureBootCSR(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM secure_boot_certs WHERE state = $1`,
		SecureBootCertStatePendingCSR,
	)
	return err
}

// DisableActiveSecureBootCert archives the active certificate, if any.
func (s Store) DisableActiveSecureBootCert(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE secure_boot_certs SET state = $1 WHERE state = $2`,
		SecureBootCertStateArchived, SecureBootCertStateActive,
	)
	return err
}

// ListArchivedSecureBootCerts returns archived certificates with a non-empty DER payload, newest first.
func (s Store) ListArchivedSecureBootCerts(ctx context.Context) ([]SecureBootCert, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+secureBootCertColumns+`
		FROM secure_boot_certs
		WHERE state = $1 AND cert_der IS NOT NULL AND octet_length(cert_der) > 0
		ORDER BY COALESCE(activated_at, created_at) DESC, id DESC`,
		SecureBootCertStateArchived,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SecureBootCert
	for rows.Next() {
		rec, err := scanSecureBootCert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ArchivedSecureBootCertByID returns a specific archived certificate by ID.
func (s Store) ArchivedSecureBootCertByID(ctx context.Context, id int64) (SecureBootCert, bool, error) {
	row := s.Pool.QueryRow(ctx,
		`SELECT `+secureBootCertColumns+` FROM secure_boot_certs WHERE id = $1 AND state = $2`,
		id, SecureBootCertStateArchived,
	)
	rec, err := scanSecureBootCert(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return SecureBootCert{}, false, nil
	}
	if err != nil {
		return SecureBootCert{}, false, err
	}
	return rec, true, nil
}

// ActivateArchivedSecureBootCert archives any current active certificate and promotes the archived row to active.
func (s Store) ActivateArchivedSecureBootCert(ctx context.Context, id int64) (SecureBootCert, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SecureBootCert{}, err
	}
	defer tx.Rollback(ctx)

	var archivedID int64
	if err := tx.QueryRow(ctx,
		`SELECT id FROM secure_boot_certs WHERE id = $1 AND state = $2 FOR UPDATE`,
		id, SecureBootCertStateArchived,
	).Scan(&archivedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SecureBootCert{}, ErrSecureBootArchivedNotFound
		}
		return SecureBootCert{}, err
	}

	if _, err := tx.Exec(ctx,
		`UPDATE secure_boot_certs SET state = $1 WHERE state = $2`,
		SecureBootCertStateArchived, SecureBootCertStateActive,
	); err != nil {
		return SecureBootCert{}, err
	}

	row := tx.QueryRow(ctx, `
		UPDATE secure_boot_certs
		SET state = $1,
		    activated_at = now()
		WHERE id = $2
		RETURNING `+secureBootCertColumns,
		SecureBootCertStateActive,
		archivedID,
	)
	activated, err := scanSecureBootCert(row)
	if err != nil {
		return SecureBootCert{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SecureBootCert{}, err
	}
	return activated, nil
}

// DeleteArchivedSecureBootCert permanently deletes an archived certificate by ID.
func (s Store) DeleteArchivedSecureBootCert(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx,
		`DELETE FROM secure_boot_certs WHERE id = $1 AND state = $2`,
		id, SecureBootCertStateArchived,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrSecureBootArchivedNotFound
	}
	return nil
}
