package ombcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"omb/internal/control"
	"omb/internal/secureboot"
)

// ActiveSecureBootCert holds the decrypted signing material for `omb sb-sign`.
type ActiveSecureBootCert struct {
	CertDER    []byte
	KeyPKCS8   []byte
	Subject    string
	CertSHA256 string
}

// SBSignOptions configures `omb sb-sign`.
type SBSignOptions struct {
	InputPath  string
	OutputPath string
}

// SBSign signs an arbitrary PE32+ EFI executable with the active custom OMB
// Secure Boot certificate, preserving existing signatures (dual-signing),
// verifies the resulting signatures, and writes the output atomically.
func (a *App) SBSign(ctx context.Context, opts SBSignOptions) error {
	if err := a.requireRoot(); err != nil {
		return err
	}
	inputPath := strings.TrimSpace(opts.InputPath)
	if inputPath == "" {
		return fmt.Errorf("%s", a.t(
			"укажите путь к EFI-файлу: sudo omb sb-sign <input.efi> [-o <output.efi>]",
			"specify an EFI file path: sudo omb sb-sign <input.efi> [-o <output.efi>]",
		))
	}
	outputPath := strings.TrimSpace(opts.OutputPath)
	if outputPath == "" {
		outputPath = inputPath
	}

	inputInfo, err := os.Stat(inputPath)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("не удалось прочитать входной файл", "failed to read input file"), err)
	}
	if !inputInfo.Mode().IsRegular() {
		return fmt.Errorf("%s: %s", a.t("входной путь не является обычным файлом", "input path is not a regular file"), inputPath)
	}
	inputBytes, err := os.ReadFile(inputPath)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("не удалось прочитать входной файл", "failed to read input file"), err)
	}

	cert, err := a.loadActiveSecureBootCert(ctx)
	if err != nil {
		return err
	}
	defer clear(cert.KeyPKCS8)

	signedBytes, err := secureboot.SignPEAppend(inputBytes, cert.CertDER, cert.KeyPKCS8)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("не удалось подписать EFI-файл", "failed to sign EFI file"), err)
	}

	sigs, err := secureboot.VerifyPESignatures(signedBytes)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("не удалось проверить подписи результата", "failed to verify signed output"), err)
	}

	expectedSHA := cert.CertSHA256
	if expectedSHA == "" && len(cert.CertDER) > 0 {
		sum := sha256.Sum256(cert.CertDER)
		expectedSHA = hex.EncodeToString(sum[:])
	}
	ombSigValid := false
	for _, s := range sigs {
		if s.DigestOK && strings.EqualFold(s.CertSHA256, expectedSHA) {
			ombSigValid = true
			break
		}
	}
	if !ombSigValid {
		return fmt.Errorf("%s", a.t(
			"подпись сертификатом OMB не прошла проверку после записи",
			"OMB certificate signature failed verification",
		))
	}

	perm := inputInfo.Mode().Perm()
	if perm == 0 {
		perm = 0o644
	}
	if err := writeFileAtomic(outputPath, signedBytes, perm); err != nil {
		return fmt.Errorf("%s: %w", a.t("не удалось записать подписанный файл", "failed to write signed file"), err)
	}

	shortSHA := expectedSHA
	if len(shortSHA) > 16 {
		shortSHA = shortSHA[:16]
	}
	a.PrintHeader(a.t("подпись EFI-файла сертификатом Secure Boot OMB", "Secure Boot EFI signing"))
	a.PrintOK(a.t(
		fmt.Sprintf("Файл подписан: %s", outputPath),
		fmt.Sprintf("Signed file: %s", outputPath),
	))
	if cert.Subject != "" {
		a.printKV(a.t("Сертификат:", "Certificate:"), cert.Subject)
	}
	if shortSHA != "" {
		a.printKV("SHA-256:", shortSHA)
	}
	a.printKV(a.t("Подписей в файле:", "Signatures:"), fmt.Sprintf("%d", len(sigs)))
	return nil
}

func (a *App) loadActiveSecureBootCert(ctx context.Context) (ActiveSecureBootCert, error) {
	if a.LoadActiveSecureBootCert != nil {
		return a.LoadActiveSecureBootCert(ctx)
	}

	envPath := a.resolve(DefaultControlEnvPath)
	envMap, err := ParseEnvFile(envPath)
	if err != nil {
		return ActiveSecureBootCert{}, fmt.Errorf("read %s: %w", DefaultControlEnvPath, err)
	}
	dsn := strings.TrimSpace(envMap["OMB_CONTROL_DATABASE_URL"])
	if dsn == "" {
		dsn = strings.TrimSpace(envMap["OMB_CONTROL_DSN"])
	}
	if dsn == "" {
		return ActiveSecureBootCert{}, fmt.Errorf("OMB_CONTROL_DATABASE_URL is missing in %s", DefaultControlEnvPath)
	}
	secretsKeyPath := strings.TrimSpace(envMap["OMB_SECRETS_KEY"])
	if secretsKeyPath == "" {
		secretsKeyPath = DefaultSecretsKeyPath
	}

	box, err := control.LoadSecretBox(a.resolve(secretsKeyPath))
	if err != nil {
		if errors.Is(err, control.ErrSecretsKeyMissing) {
			return ActiveSecureBootCert{}, fmt.Errorf("%s (%s)", a.t(
				"ключ шифрования секретов не найден",
				"secrets encryption key not found",
			), secretsKeyPath)
		}
		return ActiveSecureBootCert{}, fmt.Errorf("load secrets key: %w", err)
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return ActiveSecureBootCert{}, fmt.Errorf("connect omb_control database: %w", err)
	}
	defer pool.Close()

	store := control.Store{Pool: pool}
	rec, ok, err := store.ActiveSecureBootCert(ctx)
	if err != nil {
		return ActiveSecureBootCert{}, fmt.Errorf("query active secure boot certificate: %w", err)
	}
	if !ok {
		return ActiveSecureBootCert{}, fmt.Errorf("%s", a.t(
			"активный собственный сертификат Secure Boot не настроен",
			"no active custom Secure Boot certificate is configured",
		))
	}

	keyPKCS8, err := control.DecryptSecureBootKey(box, rec.KeyEnc)
	if err != nil {
		return ActiveSecureBootCert{}, fmt.Errorf("decrypt secure boot private key: %w", err)
	}
	return ActiveSecureBootCert{
		CertDER:    rec.CertDER,
		KeyPKCS8:   keyPKCS8,
		Subject:    rec.Subject,
		CertSHA256: rec.CertSHA256,
	}, nil
}
