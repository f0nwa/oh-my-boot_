package control

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"omb/internal/secureboot"
)

type usbCertStore struct {
	authOnlyStore
	cert   SecureBootCert
	active bool
}

func (s *usbCertStore) ActiveSecureBootCert(context.Context) (SecureBootCert, bool, error) {
	if !s.active {
		return SecureBootCert{}, false, nil
	}
	return s.cert, true, nil
}
func (s *usbCertStore) PendingSecureBootCSR(context.Context) (SecureBootCert, bool, error) {
	return SecureBootCert{}, false, nil
}
func (s *usbCertStore) ListArchivedSecureBootCerts(context.Context) ([]SecureBootCert, error) {
	return nil, nil
}
func (s *usbCertStore) ArchivedSecureBootCertByID(context.Context, int64) (SecureBootCert, bool, error) {
	return SecureBootCert{}, false, nil
}
func (s *usbCertStore) SaveActiveSecureBootCert(context.Context, SecureBootCert) (SecureBootCert, error) {
	return s.cert, nil
}
func (s *usbCertStore) SavePendingSecureBootCSR(context.Context, SecureBootCert) (SecureBootCert, error) {
	return s.cert, nil
}
func (s *usbCertStore) ActivatePendingSecureBootCSR(context.Context, []byte, string, string, string, time.Time, time.Time) (SecureBootCert, error) {
	return s.cert, nil
}
func (s *usbCertStore) ActivateArchivedSecureBootCert(context.Context, int64) (SecureBootCert, error) {
	return s.cert, nil
}
func (s *usbCertStore) DeleteArchivedSecureBootCert(context.Context, int64) error { return nil }
func (s *usbCertStore) CancelPendingSecureBootCSR(context.Context) error          { return nil }
func (s *usbCertStore) DisableActiveSecureBootCert(context.Context) error         { return nil }
func (s *usbCertStore) Audit(context.Context, int64, string, string, string) error { return nil }

func newUSBTestCert(t *testing.T) SecureBootCert {
	t.Helper()
	gen, err := secureboot.GenerateSelfSigned("OMB USB Test CA", "", 10)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}
	return SecureBootCert{
		ID:         1,
		State:      SecureBootCertStateActive,
		Source:     SecureBootCertSourceGenerated,
		Subject:    gen.Subject,
		Issuer:     gen.Issuer,
		CertSHA256: gen.SHA256,
		OwnerGUID:  gen.OwnerGUID,
		CertDER:    gen.CertDER,
	}
}

func TestUSBPageWithoutActiveCertShowsGuidanceAndTabs(t *testing.T) {
	for _, role := range []string{"observer", "operator", "admin"} {
		store := &usbCertStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: role, Enabled: true}}}
		s := &Server{Store: store}
		body := libraryGet(t, s, "/usb")
		for _, want := range []string{
			`href="/usb"`,
			"USB-носители",
			"Собственный сертификат Secure Boot не настроен.",
			`href="/certificates"`,
			"Подготовка USB-флешки (формат FAT32, MBR или GPT)",
			"Windows",
			"macOS",
			"Linux",
			"Dell (Latitude / Precision)",
			"Lenovo (ThinkPad / ThinkCentre)",
			"HP (EliteBook / ProBook)",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("role %s: /usb missing %q", role, want)
			}
		}
		if strings.Contains(body, `/usb/cert-kit.zip`) {
			t.Errorf("role %s: /usb should not show cert-kit download link without active cert", role)
		}
	}
}

func TestUSBPageWithActiveCertShowsKitDownload(t *testing.T) {
	cert := newUSBTestCert(t)
	store := &usbCertStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "observer", Enabled: true}},
		cert:          cert,
		active:        true,
	}
	s := &Server{Store: store}
	body := libraryGet(t, s, "/usb")
	short := cert.CertSHA256[:8]
	for _, want := range []string{
		cert.Subject,
		short,
		"omb-usb-cert-" + short + ".zip",
		`href="/usb/cert-kit.zip"`,
		`href="/certificates/secure-boot/cert.cer"`,
		`href="/certificates/secure-boot/cert.esl"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/usb missing %q", want)
		}
	}
}

func TestUSBCertKitDownload(t *testing.T) {
	store := &usbCertStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "observer", Enabled: true}},
	}
	s := &Server{Store: store}
	h := s.Handler()

	reqMiss := httptest.NewRequest(http.MethodGet, "/usb/cert-kit.zip", nil)
	reqMiss.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	resMiss := httptest.NewRecorder()
	h.ServeHTTP(resMiss, reqMiss)
	if resMiss.Code != http.StatusNotFound {
		t.Fatalf("without cert: status = %d, want 404", resMiss.Code)
	}

	cert := newUSBTestCert(t)
	store.cert = cert
	store.active = true
	reqHit := httptest.NewRequest(http.MethodGet, "/usb/cert-kit.zip", nil)
	reqHit.AddCookie(&http.Cookie{Name: "omb_session", Value: "test-token"})
	resHit := httptest.NewRecorder()
	h.ServeHTTP(resHit, reqHit)
	if resHit.Code != http.StatusOK {
		t.Fatalf("with cert: status = %d, want 200 (%s)", resHit.Code, resHit.Body.String())
	}
	wantDisp := `attachment; filename="omb-usb-cert-` + cert.CertSHA256[:8] + `.zip"`
	if got := resHit.Header().Get("Content-Disposition"); got != wantDisp {
		t.Fatalf("Content-Disposition = %q, want %q", got, wantDisp)
	}

	zr, err := zip.NewReader(bytes.NewReader(resHit.Body.Bytes()), int64(resHit.Body.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	entries := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		entries[f.Name] = string(b)
	}
	for _, name := range []string{"omb-secureboot.cer", "omb-secureboot.esl", "omb-secureboot.pem", "Check-OMB-SecureBoot.ps1", "README.txt"} {
		if _, ok := entries[name]; !ok {
			t.Fatalf("missing %s in zip", name)
		}
	}
	for _, want := range []string{"FAT32", "diskpart", "diskutil", "mkfs.vfat"} {
		if !strings.Contains(entries["README.txt"], want) {
			t.Errorf("README.txt missing %q", want)
		}
	}
}
