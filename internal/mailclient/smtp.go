package mailclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

type smtpLoginAuth struct {
	username string
	password string
}

func (a smtpLoginAuth) Start(_ *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", nil, nil
}

func (a smtpLoginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.Contains(prompt, "user"):
		return []byte(a.username), nil
	case strings.Contains(prompt, "pass"):
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected SMTP LOGIN prompt %q", string(fromServer))
	}
}

func buildMIMEMessage(from string, msg Message, now time.Time) ([]byte, error) {
	randBytes := make([]byte, 12)
	_, _ = rand.Read(randBytes)
	boundary := "omb-alt-" + hex.EncodeToString(randBytes[:8])
	msgIDDomain := "omb.local"
	if at := strings.LastIndexByte(from, '@'); at >= 0 && at+1 < len(from) {
		msgIDDomain = from[at+1:]
	}
	msgID := fmt.Sprintf("<%d.%s@%s>", now.UnixNano(), hex.EncodeToString(randBytes[8:]), msgIDDomain)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s\r\n", from)
	fmt.Fprintf(&buf, "To: %s\r\n", strings.Join(msg.To, ", "))
	fmt.Fprintf(&buf, "Date: %s\r\n", now.UTC().Format(time.RFC1123Z))
	fmt.Fprintf(&buf, "Message-ID: %s\r\n", msgID)
	fmt.Fprintf(&buf, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", msg.Subject))
	fmt.Fprintf(&buf, "MIME-Version: 1.0\r\n")

	writeBase64Body := func(content string) {
		enc := base64.StdEncoding.EncodeToString([]byte(content))
		for i := 0; i < len(enc); i += 76 {
			end := i + 76
			if end > len(enc) {
				end = len(enc)
			}
			buf.WriteString(enc[i:end])
			buf.WriteString("\r\n")
		}
	}

	if strings.TrimSpace(msg.HTMLBody) != "" && strings.TrimSpace(msg.TextBody) != "" {
		fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)
		fmt.Fprintf(&buf, "--%s\r\n", boundary)
		buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Body(msg.TextBody)
		fmt.Fprintf(&buf, "\r\n--%s\r\n", boundary)
		buf.WriteString("Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Body(msg.HTMLBody)
		fmt.Fprintf(&buf, "\r\n--%s--\r\n", boundary)
	} else if strings.TrimSpace(msg.HTMLBody) != "" {
		buf.WriteString("Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Body(msg.HTMLBody)
	} else {
		buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		writeBase64Body(msg.TextBody)
	}
	return buf.Bytes(), nil
}

func sendViaSMTP(ctx context.Context, cfg Config, msg Message) error {
	host := strings.TrimSpace(cfg.SMTPHost)
	addr := net.JoinHostPort(host, strconv.Itoa(cfg.SMTPPort))
	timeout := effectiveTimeout(cfg.Timeout)
	tlsMode := cfg.SMTPTLS
	if tlsMode == "" {
		tlsMode = SMTPTLSStartTLS
	}
	var tlsCfg *tls.Config
	if tlsMode == SMTPTLSStartTLS || tlsMode == SMTPTLSImplicit {
		var err error
		tlsCfg, err = buildTLSConfig(cfg.CAPEM, host)
		if err != nil {
			return err
		}
	}

	dialer := &net.Dialer{Timeout: timeout}
	var conn net.Conn
	var err error
	if tlsMode == SMTPTLSImplicit {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer func() {
		_ = client.Close()
	}()

	if err := client.Hello("omb.local"); err != nil {
		return fmt.Errorf("SMTP EHLO: %w", err)
	}
	if tlsMode == SMTPTLSStartTLS {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			return errors.New("SMTP server does not advertise STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("SMTP STARTTLS: %w", err)
		}
	}

	if user := strings.TrimSpace(cfg.SMTPUsername); user != "" {
		_, authParam := client.Extension("AUTH")
		upperAuth := strings.ToUpper(authParam)
		var auth smtp.Auth
		if strings.Contains(upperAuth, "PLAIN") {
			auth = smtp.PlainAuth("", user, cfg.SMTPPassword, host)
		} else if strings.Contains(upperAuth, "LOGIN") {
			auth = smtpLoginAuth{username: user, password: cfg.SMTPPassword}
		} else {
			auth = smtp.PlainAuth("", user, cfg.SMTPPassword, host)
		}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP AUTH: %w", err)
		}
	}

	from := strings.TrimSpace(cfg.SMTPFrom)
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("SMTP MAIL FROM: %w", err)
	}
	for _, rcpt := range msg.To {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("SMTP RCPT TO %s: %w", rcpt, err)
		}
	}
	rawMsg, err := buildMIMEMessage(from, msg, time.Now())
	if err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA: %w", err)
	}
	if _, err := w.Write(rawMsg); err != nil {
		_ = w.Close()
		return fmt.Errorf("SMTP write body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("SMTP finish DATA: %w", err)
	}
	_ = client.Quit()
	return nil
}
