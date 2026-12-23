package mailclient

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testSelfSignedCert(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	return pair, string(certPEM)
}

func TestParseRecipientsAndValidateConfig(t *testing.T) {
	got, err := ParseRecipients(" ops@example.invalid ; HelpDesk@example.invalid,\nOPS@example.invalid ")
	if err != nil {
		t.Fatalf("ParseRecipients: %v", err)
	}
	if len(got) != 2 || got[0] != "ops@example.invalid" || got[1] != "HelpDesk@example.invalid" {
		t.Fatalf("unexpected recipients: %+v", got)
	}
	if _, err := ParseRecipients("not-an-email"); err == nil {
		t.Fatal("expected error for invalid email")
	}
	if err := ValidateConfig(Config{Mode: ModeEWS, EWSURL: "http://mail.example.invalid/EWS/Exchange.asmx", EWSUsername: "u"}); err == nil {
		t.Fatal("expected error for non-HTTPS EWS URL")
	}
}

func TestEWSBasicAndSOAPFault(t *testing.T) {
	var lastAuth, lastBody string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		lastBody = string(b)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <m:CreateItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
      <m:ResponseMessages>
        <m:CreateItemResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
        </m:CreateItemResponseMessage>
      </m:ResponseMessages>
    </m:CreateItemResponse>
  </s:Body>
</s:Envelope>`))
	}))
	defer ts.Close()

	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	res, err := Send(context.Background(), Config{
		Mode:        ModeEWS,
		EWSURL:      ts.URL + "/EWS/Exchange.asmx",
		EWSAuth:     EWSAuthBasic,
		EWSUsername: "svc-omb@example.invalid",
		EWSPassword: "secret",
		CAPEM:       string(caPEM),
	}, Message{
		To:       []string{"ops@example.invalid"},
		Subject:  "Тест OMB",
		HTMLBody: "<p>Привет</p>",
	})
	if err != nil {
		t.Fatalf("Send EWS Basic: %v", err)
	}
	if res.Transport != ModeEWS || res.FallbackUsed {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.HasPrefix(lastAuth, "Basic ") {
		t.Fatalf("expected Basic auth, got %q", lastAuth)
	}
	if !strings.Contains(lastBody, `MessageDisposition="SendOnly"`) || !strings.Contains(lastBody, "ops@example.invalid") {
		t.Fatalf("unexpected SOAP body: %s", lastBody)
	}

	// SOAP Error response must fail.
	if err := parseEWSCreateItemResponse([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><m:CreateItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"><m:ResponseMessages><m:CreateItemResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorAccessDenied</m:ResponseCode><m:MessageText>Denied</m:MessageText></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse></s:Body></s:Envelope>`)); err == nil || !strings.Contains(err.Error(), "ErrorAccessDenied") {
		t.Fatalf("expected ErrorAccessDenied, got %v", err)
	}
}

func TestEWSNTLMHandshake(t *testing.T) {
	var steps []int
	challenge := make([]byte, 48)
	copy(challenge[0:8], "NTLMSSP\x00")
	binary.LittleEndian.PutUint32(challenge[8:12], 2) // Type 2
	binary.LittleEndian.PutUint32(challenge[20:24], ntlmFlagUnicode|ntlmFlagNTLM)
	copy(challenge[24:32], []byte{1, 2, 3, 4, 5, 6, 7, 8})
	chalB64 := base64.StdEncoding.EncodeToString(challenge)

	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "NTLM ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "NTLM "))
		if err != nil || len(raw) < 12 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		msgType := int(binary.LittleEndian.Uint32(raw[8:12]))
		steps = append(steps, msgType)
		if msgType == 1 {
			w.Header().Set("WWW-Authenticate", "NTLM "+chalB64)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if msgType == 3 {
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "CreateItem") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><m:CreateItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"><m:ResponseMessages><m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse></s:Body></s:Envelope>`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer ts.Close()

	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	_, err := Send(context.Background(), Config{
		Mode:        ModeEWS,
		EWSURL:      ts.URL + "/EWS/Exchange.asmx",
		EWSAuth:     EWSAuthNTLM,
		EWSUsername: `EXAMPLE\svc-omb`,
		EWSPassword: "secret",
		EWSSaveCopy: true,
		CAPEM:       string(caPEM),
	}, Message{
		To:       []string{"ops@example.invalid"},
		Subject:  "NTLM test",
		TextBody: "hello",
	})
	if err != nil {
		t.Fatalf("Send EWS NTLM: %v", err)
	}
	if len(steps) != 2 || steps[0] != 1 || steps[1] != 3 {
		t.Fatalf("expected NTLM Type 1 -> Type 3, got %v", steps)
	}
}

func startMockSMTP(t *testing.T, mode string, cert tls.Certificate) (int, *string, *sync.Mutex, func()) {
	t.Helper()
	var ln net.Listener
	var err error
	if mode == SMTPTLSImplicit {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatalf("listen mock SMTP: %v", err)
	}
	var mu sync.Mutex
	var captured string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
				writeLine := func(s string) {
					_, _ = rw.WriteString(s + "\r\n")
					_ = rw.Flush()
				}
				writeLine("220 mock.example.invalid ESMTP")
				for {
					line, err := rw.ReadString('\n')
					if err != nil {
						return
					}
					cmd := strings.TrimSpace(line)
					upper := strings.ToUpper(cmd)
					switch {
					case strings.HasPrefix(upper, "EHLO"):
						writeLine("250-mock.example.invalid")
						if mode == SMTPTLSStartTLS {
							writeLine("250-STARTTLS")
						}
						writeLine("250 AUTH PLAIN LOGIN")
					case upper == "STARTTLS":
						writeLine("220 Ready to start TLS")
						tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
						if err := tc.Handshake(); err != nil {
							return
						}
						conn = tc
						rw = bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
					case strings.HasPrefix(upper, "AUTH PLAIN"):
						writeLine("235 Auth OK")
					case strings.HasPrefix(upper, "MAIL FROM:"):
						writeLine("250 OK")
					case strings.HasPrefix(upper, "RCPT TO:"):
						writeLine("250 OK")
					case upper == "DATA":
						writeLine("354 End data with <CR><LF>.<CR><LF>")
						var sb strings.Builder
						for {
							dl, err := rw.ReadString('\n')
							if err != nil {
								return
							}
							if strings.TrimRight(dl, "\r\n") == "." {
								break
							}
							sb.WriteString(dl)
						}
						mu.Lock()
						captured = sb.String()
						mu.Unlock()
						writeLine("250 Queued")
					case upper == "QUIT":
						writeLine("221 Bye")
						return
					default:
						writeLine("250 OK")
					}
				}
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, &captured, &mu, func() { _ = ln.Close() }
}

func TestSMTPModesAndEWSSMTPFallback(t *testing.T) {
	cert, caPEM := testSelfSignedCert(t)
	for _, tlsMode := range []string{SMTPTLSPlain, SMTPTLSStartTLS, SMTPTLSImplicit} {
		port, captured, mu, stop := startMockSMTP(t, tlsMode, cert)
		res, err := Send(context.Background(), Config{
			Mode:         ModeSMTP,
			SMTPHost:     "127.0.0.1",
			SMTPPort:     port,
			SMTPTLS:      tlsMode,
			SMTPFrom:     "omb@example.invalid",
			SMTPUsername: "svc-omb",
			SMTPPassword: "secret",
			CAPEM:        caPEM,
		}, Message{
			To:       []string{"ops@example.invalid"},
			Subject:  "Отчёт OMB",
			TextBody: "Plain text",
			HTMLBody: "<p>HTML body</p>",
		})
		stop()
		if err != nil {
			t.Fatalf("SMTP mode %s failed: %v", tlsMode, err)
		}
		if res.Transport != ModeSMTP || res.FallbackUsed {
			t.Fatalf("unexpected result for %s: %+v", tlsMode, res)
		}
		mu.Lock()
		got := *captured
		mu.Unlock()
		if !strings.Contains(got, "multipart/alternative") || !strings.Contains(got, "omb@example.invalid") {
			t.Fatalf("unexpected MIME payload for %s:\n%s", tlsMode, got)
		}
	}

	// EWS -> SMTP fallback when EWS returns 500.
	badEWS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer badEWS.Close()
	ewsCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: badEWS.Certificate().Raw}))
	port, _, _, stop := startMockSMTP(t, SMTPTLSStartTLS, cert)
	defer stop()

	res, err := Send(context.Background(), Config{
		Mode:        ModeEWSSMTP,
		EWSURL:      badEWS.URL + "/EWS/Exchange.asmx",
		EWSAuth:     EWSAuthBasic,
		EWSUsername: "svc",
		EWSPassword: "pwd",
		SMTPHost:    "127.0.0.1",
		SMTPPort:    port,
		SMTPTLS:     SMTPTLSStartTLS,
		SMTPFrom:    "omb@example.invalid",
		CAPEM:       ewsCA + "\n" + caPEM,
	}, Message{
		To:       []string{"ops@example.invalid"},
		Subject:  "Fallback test",
		TextBody: "body",
	})
	if err != nil {
		t.Fatalf("EWS->SMTP fallback failed: %v", err)
	}
	if !res.FallbackUsed || res.Transport != ModeSMTP || !strings.Contains(res.PrimaryError, "500") {
		t.Fatalf("unexpected fallback result: %+v", res)
	}
}
