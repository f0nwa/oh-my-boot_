package ombcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"omb/internal/secureboot"
	"omb/internal/setup"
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

	var (
		signedBytes []byte
		expectedSHA string
		subject     string
	)
	if a.LoadActiveSecureBootCert != nil {
		cert, err := a.LoadActiveSecureBootCert(ctx)
		if err != nil {
			return err
		}
		defer clear(cert.KeyPKCS8)

		signedBytes, err = secureboot.SignPEAppend(inputBytes, cert.CertDER, cert.KeyPKCS8)
		if err != nil {
			return fmt.Errorf("%s: %w", a.t("не удалось подписать EFI-файл", "failed to sign EFI file"), err)
		}
		expectedSHA = cert.CertSHA256
		if expectedSHA == "" && len(cert.CertDER) > 0 {
			sum := sha256.Sum256(cert.CertDER)
			expectedSHA = hex.EncodeToString(sum[:])
		}
		subject = cert.Subject
	} else {
		signedBytes, err = a.signPEViaControlCtl(ctx, inputBytes)
		if err != nil {
			return fmt.Errorf("%s: %w", a.t("не удалось подписать EFI-файл", "failed to sign EFI file"), err)
		}
	}

	sigs, err := secureboot.VerifyPESignatures(signedBytes)
	if err != nil {
		return fmt.Errorf("%s: %w", a.t("не удалось проверить подписи результата", "failed to verify signed output"), err)
	}

	ombSigValid := false
	if expectedSHA != "" {
		for _, s := range sigs {
			if s.DigestOK && strings.EqualFold(s.CertSHA256, expectedSHA) {
				ombSigValid = true
				break
			}
		}
	} else if len(sigs) > 0 {
		last := sigs[len(sigs)-1]
		if last.DigestOK {
			ombSigValid = true
			expectedSHA = last.CertSHA256
			subject = last.Subject
		}
	}
	if !ombSigValid {
		return fmt.Errorf("%s", a.t(
			"подпись сертификатом OMB не прошла проверку после подписи",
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
	if subject != "" {
		a.printKV(a.t("Сертификат:", "Certificate:"), subject)
	}
	if shortSHA != "" {
		a.printKV("SHA-256:", shortSHA)
	}
	a.printKV(a.t("Подписей в файле:", "Signatures:"), fmt.Sprintf("%d", len(sigs)))
	return nil
}

func (a *App) signPEViaControlCtl(ctx context.Context, inputBytes []byte) ([]byte, error) {
	envPath := a.resolve(DefaultControlEnvPath)
	envMap, err := ParseEnvFile(envPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", DefaultControlEnvPath, err)
	}
	dsn := strings.TrimSpace(envMap["OMB_CONTROL_DATABASE_URL"])
	if dsn == "" {
		dsn = strings.TrimSpace(envMap["OMB_CONTROL_DSN"])
	}
	if dsn == "" {
		return nil, fmt.Errorf("OMB_CONTROL_DATABASE_URL is missing in %s", DefaultControlEnvPath)
	}
	secretsKeyPath := strings.TrimSpace(envMap["OMB_SECRETS_KEY"])
	if secretsKeyPath == "" {
		secretsKeyPath = DefaultSecretsKeyPath
	}

	return a.runSpec(ctx, setup.CmdSpec{
		Name: "runuser",
		Args: []string{
			"-u", "omb-control", "--",
			"env",
			"OMB_CONTROL_DATABASE_URL=" + dsn,
			"OMB_SECRETS_KEY=" + secretsKeyPath,
			"/usr/bin/omb-controlctl", "sb-sign-stdin",
		},
		Stdin: inputBytes,
	})
}
