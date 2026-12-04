package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"omb/internal/control"
	"omb/internal/secureboot"
)

const (
	defaultControlEnvPath = "/etc/omb/control.env"
	defaultSecretsKeyPath = "/etc/omb/secrets.key"
	maxSBSignInputBytes   = 64 << 20
)

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "create-admin" && os.Args[1] != "reset-password" && os.Args[1] != "reset-2fa" && os.Args[1] != "sb-sign-stdin") {
		log.Fatal("usage: omb-controlctl create-admin|reset-password|reset-2fa|sb-sign-stdin [-username NAME] [-language ru|en]")
	}
	cmd := os.Args[1]
	if cmd == "sb-sign-stdin" {
		options := flag.NewFlagSet(cmd, flag.ExitOnError)
		envPath := options.String("env", defaultControlEnvPath, "path to control.env")
		if err := options.Parse(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		if err := runSBSignStdin(context.Background(), *envPath, os.Stdin, os.Stdout, os.Stderr); err != nil {
			log.Fatal(err)
		}
		return
	}

	options := flag.NewFlagSet(cmd, flag.ExitOnError)
	username := options.String("username", "", "local username")
	language := options.String("language", "ru", "initial language for create-admin (ru or en)")
	if err := options.Parse(os.Args[2:]); err != nil {
		log.Fatal(err)
	}
	if *username == "" {
		log.Fatal("username is required")
	}
	if cmd == "create-admin" && *language != "ru" && *language != "en" {
		log.Fatal("language must be ru or en")
	}
	dsn := os.Getenv("OMB_CONTROL_DATABASE_URL")
	if dsn == "" {
		log.Fatal("OMB_CONTROL_DATABASE_URL is required")
	}
	var password string
	if cmd != "reset-2fa" {
		fmt.Fprint(os.Stderr, "Новый пароль (из stdin): ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			log.Fatal("password must end with a newline")
		}
		password = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	store := control.Store{Pool: pool}
	switch cmd {
	case "create-admin":
		ctx := context.Background()
		if err := store.CreateInitialAdmin(ctx, *username, password); err != nil {
			log.Fatal(err)
		}
		if *language == "en" {
			id, err := store.UserID(ctx, *username)
			if err != nil {
				log.Fatal(err)
			}
			if err := store.SetUserLanguage(ctx, id, "en"); err != nil {
				log.Fatal(err)
			}
		}
		fmt.Fprintln(os.Stderr, "Администратор создан")
	case "reset-password":
		id, err := store.UserID(context.Background(), *username)
		if err != nil {
			log.Fatal(err)
		}
		if err := store.ResetPassword(context.Background(), id, password); err != nil {
			log.Fatal(err)
		}
		if err := store.AuditSystem(context.Background(), "user.reset-password", "ok", *username); err != nil {
			log.Printf("password reset succeeded, audit failed: %v", err)
		}
		fmt.Fprintln(os.Stderr, "Пароль изменён; прежние сеансы завершены")
	case "reset-2fa":
		id, err := store.UserID(context.Background(), *username)
		if err != nil {
			log.Fatal(err)
		}
		if err := store.ResetUserTOTP(context.Background(), id); err != nil {
			log.Fatal(err)
		}
		if err := store.AuditSystem(context.Background(), "user.reset_2fa", "ok", *username); err != nil {
			log.Printf("2fa reset succeeded, audit failed: %v", err)
		}
		fmt.Fprintln(os.Stderr, "2FA сброшена; прежние сеансы завершены")
	}
}

func runSBSignStdin(ctx context.Context, envPath string, stdin io.Reader, stdout, stderr io.Writer) error {
	dsn, secretsKeyPath, err := resolveSBSignConfig(envPath)
	if err != nil {
		return err
	}

	loadCert := func() ([]byte, []byte, string, string, error) {
		box, err := control.LoadSecretBox(secretsKeyPath)
		if err != nil {
			if errors.Is(err, control.ErrSecretsKeyMissing) {
				return nil, nil, "", "", fmt.Errorf("secrets encryption key not found (%s)", secretsKeyPath)
			}
			return nil, nil, "", "", fmt.Errorf("load secrets key: %w", err)
		}

		pool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			return nil, nil, "", "", fmt.Errorf("connect omb_control database: %w", err)
		}
		defer pool.Close()

		store := control.Store{Pool: pool}
		rec, ok, err := store.ActiveSecureBootCert(ctx)
		if err != nil {
			return nil, nil, "", "", fmt.Errorf("query active secure boot certificate: %w", err)
		}
		if !ok {
			return nil, nil, "", "", errors.New("no active custom Secure Boot certificate is configured")
		}

		keyPKCS8, err := control.DecryptSecureBootKey(box, rec.KeyEnc)
		if err != nil {
			return nil, nil, "", "", fmt.Errorf("decrypt secure boot private key: %w", err)
		}
		return rec.CertDER, keyPKCS8, rec.Subject, rec.CertSHA256, nil
	}

	return signPEFromStdin(stdin, stdout, stderr, loadCert)
}

func resolveSBSignConfig(envPath string) (dsn, secretsKeyPath string, err error) {
	dsn = strings.TrimSpace(os.Getenv("OMB_CONTROL_DATABASE_URL"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("OMB_CONTROL_DSN"))
	}
	secretsKeyPath = strings.TrimSpace(os.Getenv("OMB_SECRETS_KEY"))

	if (dsn == "" || secretsKeyPath == "") && envPath != "" {
		envMap, readErr := parseSimpleEnvFile(envPath)
		if readErr == nil {
			if dsn == "" {
				dsn = strings.TrimSpace(envMap["OMB_CONTROL_DATABASE_URL"])
				if dsn == "" {
					dsn = strings.TrimSpace(envMap["OMB_CONTROL_DSN"])
				}
			}
			if secretsKeyPath == "" {
				secretsKeyPath = strings.TrimSpace(envMap["OMB_SECRETS_KEY"])
			}
		} else if dsn == "" {
			return "", "", fmt.Errorf("read %s: %w", envPath, readErr)
		}
	}

	if dsn == "" {
		return "", "", fmt.Errorf("OMB_CONTROL_DATABASE_URL is missing in environment and %s", envPath)
	}
	if secretsKeyPath == "" {
		secretsKeyPath = defaultSecretsKeyPath
	}
	return dsn, secretsKeyPath, nil
}

func parseSimpleEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	res := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		res[k] = v
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

func signPEFromStdin(
	stdin io.Reader,
	stdout, stderr io.Writer,
	loadCert func() (certDER, keyPKCS8 []byte, subject, certSHA256 string, err error),
) error {
	inputBytes, err := io.ReadAll(io.LimitReader(stdin, maxSBSignInputBytes+1))
	if err != nil {
		return fmt.Errorf("read PE from stdin: %w", err)
	}
	if len(inputBytes) == 0 {
		return errors.New("empty PE input on stdin")
	}
	if len(inputBytes) > maxSBSignInputBytes {
		return fmt.Errorf("PE input exceeds maximum size of %d bytes", maxSBSignInputBytes)
	}

	certDER, keyPKCS8, subject, certSHA256, err := loadCert()
	if err != nil {
		return err
	}
	defer clear(keyPKCS8)

	signedBytes, err := secureboot.SignPEAppend(inputBytes, certDER, keyPKCS8)
	if err != nil {
		return fmt.Errorf("sign PE: %w", err)
	}

	sigs, err := secureboot.VerifyPESignatures(signedBytes)
	if err != nil {
		return fmt.Errorf("verify signed PE: %w", err)
	}

	expectedSHA := certSHA256
	if expectedSHA == "" && len(certDER) > 0 {
		sum := sha256.Sum256(certDER)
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
		return errors.New("OMB certificate signature failed verification")
	}

	if stderr != nil {
		fmt.Fprintf(stderr, "subject=%s\nsha256=%s\nsignatures=%d\n", subject, expectedSHA, len(sigs))
	}
	if _, err := stdout.Write(signedBytes); err != nil {
		return fmt.Errorf("write signed PE to stdout: %w", err)
	}
	return nil
}
