package mailclient

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

const (
	ModeEWS     = "ews"
	ModeSMTP    = "smtp"
	ModeEWSSMTP = "ews_smtp"

	EWSAuthNTLM  = "ntlm"
	EWSAuthBasic = "basic"

	SMTPTLSStartTLS = "starttls"
	SMTPTLSImplicit = "tls"
	SMTPTLSPlain    = "plain"

	defaultTimeout = 15 * time.Second
)

// Config holds transport settings for EWS and/or SMTP delivery.
type Config struct {
	Mode string

	EWSURL      string
	EWSAuth     string // "ntlm" | "basic"
	EWSUsername string
	EWSPassword string
	EWSFrom     string
	EWSSaveCopy bool

	SMTPHost     string
	SMTPPort     int
	SMTPTLS      string // "starttls" | "tls" | "plain"
	SMTPFrom     string
	SMTPUsername string
	SMTPPassword string

	CAPEM   string
	Timeout time.Duration
}

// Message describes an outgoing email with plain-text and HTML bodies.
type Message struct {
	To       []string
	Subject  string
	TextBody string
	HTMLBody string
}

// SendResult describes how a message was delivered.
type SendResult struct {
	Transport         string // "ews" or "smtp"
	FallbackUsed      bool
	PrimaryError      string
	PossibleDuplicate bool
	Duration          time.Duration
}

// ParseRecipients splits a comma/semicolon/newline-separated list of email
// addresses, validates each with net/mail, and deduplicates case-insensitively.
func ParseRecipients(raw string) ([]string, error) {
	replacer := strings.NewReplacer(";", ",", "\r", ",", "\n", ",")
	parts := strings.Split(replacer.Replace(raw), ",")
	var out []string
	seen := make(map[string]struct{})
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		addr, err := mail.ParseAddress(p)
		if err != nil || !strings.Contains(addr.Address, "@") {
			return nil, fmt.Errorf("invalid email address %q", p)
		}
		key := strings.ToLower(addr.Address)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, addr.Address)
	}
	return out, nil
}

// ValidateConfig verifies required fields for the selected delivery mode.
func ValidateConfig(cfg Config) error {
	switch cfg.Mode {
	case ModeEWS, ModeSMTP, ModeEWSSMTP:
	default:
		return fmt.Errorf("unsupported mail mode %q", cfg.Mode)
	}
	if cfg.Mode == ModeEWS || cfg.Mode == ModeEWSSMTP {
		u, err := url.Parse(strings.TrimSpace(cfg.EWSURL))
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("EWS URL must be a valid https:// address")
		}
		if cfg.EWSAuth != "" && cfg.EWSAuth != EWSAuthNTLM && cfg.EWSAuth != EWSAuthBasic {
			return fmt.Errorf("unsupported EWS auth %q", cfg.EWSAuth)
		}
		if strings.TrimSpace(cfg.EWSUsername) == "" {
			return errors.New("EWS username is required")
		}
	}
	if cfg.Mode == ModeSMTP || cfg.Mode == ModeEWSSMTP {
		if strings.TrimSpace(cfg.SMTPHost) == "" {
			return errors.New("SMTP host is required")
		}
		if cfg.SMTPPort <= 0 || cfg.SMTPPort > 65535 {
			return errors.New("SMTP port must be between 1 and 65535")
		}
		switch cfg.SMTPTLS {
		case "", SMTPTLSStartTLS, SMTPTLSImplicit, SMTPTLSPlain:
		default:
			return fmt.Errorf("unsupported SMTP TLS mode %q", cfg.SMTPTLS)
		}
		if from := strings.TrimSpace(cfg.SMTPFrom); from == "" {
			return errors.New("SMTP From address is required")
		} else if _, err := mail.ParseAddress(from); err != nil {
			return fmt.Errorf("invalid SMTP From address %q", from)
		}
	}
	if strings.TrimSpace(cfg.CAPEM) != "" {
		if _, err := buildTLSConfig(cfg.CAPEM, ""); err != nil {
			return err
		}
	}
	return nil
}

func buildTLSConfig(caPEM, serverName string) (*tls.Config, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if trimmed := strings.TrimSpace(caPEM); trimmed != "" {
		if !pool.AppendCertsFromPEM([]byte(trimmed)) {
			return nil, errors.New("invalid CA PEM certificate")
		}
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    pool,
		ServerName: serverName,
	}, nil
}

func effectiveTimeout(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return defaultTimeout
}
