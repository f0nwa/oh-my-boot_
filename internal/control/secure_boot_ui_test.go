package control

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/secureboot"
)

type fakeSecureBootStore struct {
	authOnlyStore
	active  *SecureBootCert
	pending *SecureBootCert
	audits  []AuditEvent
	nextID  int64
}

func (f *fakeSecureBootStore) Audit(_ context.Context, _ int64, action, result, detail string) error {
	f.audits = append(f.audits, AuditEvent{
		At:     time.Now().UTC(),
		Actor:  f.user.Username,
		Action: action,
		Result: result,
		Detail: detail,
	})
	return nil
}

func (f *fakeSecureBootStore) PasswordPolicy(context.Context) (PasswordPolicy, error) {
	return PasswordPolicy{}, nil
}

func (f *fakeSecureBootStore) MenuDraft(context.Context) (MenuDraft, bool, error) {
	return MenuDraft{}, false, nil
}

func (f *fakeSecureBootStore) MenuVersions(context.Context) ([]MenuVersion, error) {
	return nil, nil
}

func (f *fakeSecureBootStore) ActiveSecureBootCert(context.Context) (SecureBootCert, bool, error) {
	if f.active == nil {
		return SecureBootCert{}, false, nil
	}
	return *f.active, true, nil
}

func (f *fakeSecureBootStore) PendingSecureBootCSR(context.Context) (SecureBootCert, bool, error) {
	if f.pending == nil {
		return SecureBootCert{}, false, nil
	}
	return *f.pending, true, nil
}

func (f *fakeSecureBootStore) SaveActiveSecureBootCert(_ context.Context, cert SecureBootCert) (SecureBootCert, error) {
	f.nextID++
	cert.ID = f.nextID
	cert.State = SecureBootCertStateActive
	now := time.Now().UTC()
	if cert.CreatedAt.IsZero() {
		cert.CreatedAt = now
	}
	if cert.ActivatedAt == nil {
		cert.ActivatedAt = &now
	}
	cp := cert
	f.active = &cp
	return cp, nil
}

func (f *fakeSecureBootStore) SavePendingSecureBootCSR(_ context.Context, cert SecureBootCert) (SecureBootCert, error) {
	f.nextID++
	cert.ID = f.nextID
	cert.State = SecureBootCertStatePendingCSR
	if cert.Source == "" {
		cert.Source = SecureBootCertSourceCSR
	}
	if cert.CreatedAt.IsZero() {
		cert.CreatedAt = time.Now().UTC()
	}
	cp := cert
	f.pending = &cp
	return cp, nil
}

func (f *fakeSecureBootStore) ActivatePendingSecureBootCSR(
	_ context.Context,
	certDER []byte,
	subject, issuer, sha256 string,
	notBefore, notAfter time.Time,
) (SecureBootCert, error) {
	if f.pending == nil {
		return SecureBootCert{}, ErrSecureBootPendingCSRNotFound
	}
	now := time.Now().UTC()
	rec := *f.pending
	rec.State = SecureBootCertStateActive
	rec.CertDER = append([]byte(nil), certDER...)
	rec.Subject = subject
	rec.Issuer = issuer
	rec.CertSHA256 = sha256
	rec.NotBefore = notBefore
	rec.NotAfter = notAfter
	rec.ActivatedAt = &now
	f.active = &rec
	f.pending = nil
	return rec, nil
}

func (f *fakeSecureBootStore) CancelPendingSecureBootCSR(context.Context) error {
	f.pending = nil
	return nil
}

func (f *fakeSecureBootStore) DisableActiveSecureBootCert(context.Context) error {
	f.active = nil
	return nil
}

type fakeSecureBootAgent struct {
	status       agent.SecureBootAgentStatus
	applyCalls   int
	restoreCalls int
	lastCertDER  []byte
	lastOwner    string
	lastSubject  string
	lastKeyPKCS8 []byte
	applyErr     error
	restoreErr   error
}

func (a *fakeSecureBootAgent) SecureBootStatus(context.Context) (agent.SecureBootAgentStatus, error) {
	return a.status, nil
}

func (a *fakeSecureBootAgent) ApplySecureBoot(_ context.Context, certDER []byte, ownerGUID, subject string, keyPKCS8 []byte) (agent.SecureBootAgentStatus, error) {
	a.applyCalls++
	a.lastCertDER = append([]byte(nil), certDER...)
	a.lastOwner = ownerGUID
	a.lastSubject = subject
	a.lastKeyPKCS8 = append([]byte(nil), keyPKCS8...)
	if a.applyErr != nil {
		return agent.SecureBootAgentStatus{}, a.applyErr
	}
	a.status.Active = true
	a.status.Subject = subject
	a.status.OwnerGUID = ownerGUID
	return a.status, nil
}

func (a *fakeSecureBootAgent) RestoreSecureBoot(context.Context) (agent.SecureBootAgentStatus, error) {
	a.restoreCalls++
	if a.restoreErr != nil {
		return agent.SecureBootAgentStatus{}, a.restoreErr
	}
	a.status.Active = false
	a.status.CertSHA256 = ""
	return a.status, nil
}

func (a *fakeSecureBootAgent) SignEFIWithAgent(_ context.Context, peBytes, _, _ []byte) ([]byte, []secureboot.PESignatureInfo, error) {
	return peBytes, nil, nil
}

func sbSessionCookie() *http.Cookie {
	return &http.Cookie{Name: "omb_session", Value: "sb-test-session"}
}

func sbReq(method, target string, body io.Reader, contentType string) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.AddCookie(sbSessionCookie())
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req
}

func sbPostForm(t *testing.T, s *Server, target string, vals url.Values) *httptest.ResponseRecorder {
	t.Helper()
	if vals == nil {
		vals = url.Values{}
	}
	vals.Set("csrf", CSRFToken("sb-test-session"))
	req := sbReq(http.MethodPost, target, strings.NewReader(vals.Encode()), "application/x-www-form-urlencoded")
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	return res
}

func sbPostMultipart(t *testing.T, s *Server, target string, files map[string][]byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("csrf", CSRFToken("sb-test-session")); err != nil {
		t.Fatal(err)
	}
	for field, content := range files {
		fw, err := mw.CreateFormFile(field, field+".pem")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := sbReq(http.MethodPost, target, &buf, mw.FormDataContentType())
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	return res
}

func mustTestCert(t *testing.T, box *SecretBox) SecureBootCert {
	t.Helper()
	bundle, err := secureboot.GenerateSelfSigned("oh my boot_ Test CA", "OMB Lab", 10)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}
	enc, err := EncryptSecureBootKey(box, bundle.KeyPKCS8)
	if err != nil {
		t.Fatalf("EncryptSecureBootKey: %v", err)
	}
	now := time.Now().UTC()
	return SecureBootCert{
		ID:          1,
		State:       SecureBootCertStateActive,
		Source:      SecureBootCertSourceGenerated,
		OwnerGUID:   bundle.OwnerGUID,
		Subject:     bundle.Subject,
		Issuer:      bundle.Issuer,
		CertSHA256:  bundle.SHA256,
		CertDER:     bundle.CertDER,
		KeyEnc:      enc,
		NotBefore:   bundle.NotBefore,
		NotAfter:    bundle.NotAfter,
		CreatedBy:   "admin",
		CreatedAt:   now,
		ActivatedAt: &now,
	}
}

func TestSecureBootPageStatesAndRoles(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	activeCert := mustTestCert(t, box)
	csrBundle, err := secureboot.GenerateCSR("oh my boot_ CSR CA", "OMB Lab")
	if err != nil {
		t.Fatal(err)
	}
	pendingCSR := SecureBootCert{
		ID:        2,
		State:     SecureBootCertStatePendingCSR,
		Source:    SecureBootCertSourceCSR,
		OwnerGUID: csrBundle.OwnerGUID,
		Subject:   csrBundle.Subject,
		CSRPEM:    csrBundle.CSRPEM,
		CreatedBy: "admin",
		CreatedAt: time.Now().UTC(),
	}

	for _, state := range []string{"empty", "pending_csr", "active"} {
		for _, role := range []string{"admin", "observer"} {
			for _, lang := range []string{langRU, langEN} {
				t.Run(state+"/"+role+"/"+lang, func(t *testing.T) {
					store := &fakeSecureBootStore{
						authOnlyStore: authOnlyStore{
							user: User{ID: 1, Username: role, Role: role, Enabled: true, Language: lang},
						},
					}
					sbAgent := &fakeSecureBootAgent{
						status: agent.SecureBootAgentStatus{
							Files: []agent.SecureBootFileStatus{
								{
									RelPath:     "ipxeboot/x86_64-sb/shimx64.efi",
									Exists:      true,
									SignedByOMB: state == "active",
									Signatures: []secureboot.PESignatureInfo{
										{Subject: "CN=Microsoft Corporation UEFI CA 2011", DigestOK: true},
										{Subject: activeCert.Subject, CertSHA256: activeCert.CertSHA256, DigestOK: true},
									},
								},
								{RelPath: "ubuntu/bootx64.efi", Exists: true, SignedByOMB: state == "active"},
							},
						},
					}
					switch state {
					case "pending_csr":
						store.pending = &pendingCSR
					case "active":
						store.active = &activeCert
						sbAgent.status.Active = true
						sbAgent.status.CertSHA256 = activeCert.CertSHA256
					}

					srv := &Server{Store: store, Secrets: box, SecureBoot: sbAgent}
					res := httptest.NewRecorder()
					srv.Handler().ServeHTTP(res, sbReq(http.MethodGet, "/certificates", nil, ""))
					if res.Code != http.StatusOK {
						t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
					}
					body := res.Body.String()
					if strings.Contains(body, "<details") || strings.Contains(body, "<summary") {
						t.Fatalf("page must not contain <details>/<summary>")
					}
					if strings.Contains(body, "onclick=") {
						t.Fatalf("page must not contain inline onclick handlers")
					}
					if lang == langEN {
						cleaned := strings.ReplaceAll(body, "Русский", "")
						if found := cyrillic.FindAllString(cleaned, 5); len(found) > 0 {
							t.Fatalf("English page contains Russian text: %q", found)
						}
					}
					if role == "admin" {
						if !strings.Contains(body, `id="sb-setup-dialog"`) {
							t.Fatalf("admin page missing setup dialog")
						}
					} else {
						if strings.Contains(body, `id="sb-setup-dialog"`) {
							t.Fatalf("observer page must not expose admin setup dialog")
						}
					}
					if state == "active" {
						for _, link := range []string{"/certificates/secure-boot/kit.zip", "/certificates/secure-boot/cert.cer", "/certificates/secure-boot/cert.esl", "/certificates/secure-boot/cert.pem"} {
							if !strings.Contains(body, link) {
								t.Fatalf("active page missing download link %s", link)
							}
						}
					}
				})
			}
		}
	}
}

func TestSecureBootRBACAndDownloads(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x43}, 32))
	if err != nil {
		t.Fatal(err)
	}
	activeCert := mustTestCert(t, box)

	for _, role := range []string{"observer", "operator"} {
		t.Run(role, func(t *testing.T) {
			store := &fakeSecureBootStore{
				authOnlyStore: authOnlyStore{
					user: User{ID: 2, Username: role, Role: role, Enabled: true, Language: langRU},
				},
				active: &activeCert,
			}
			srv := &Server{Store: store, Secrets: box, SecureBoot: &fakeSecureBootAgent{}}

			for _, postPath := range []string{
				"/certificates/secure-boot/generate",
				"/certificates/secure-boot/csr",
				"/certificates/secure-boot/csr/complete",
				"/certificates/secure-boot/csr/cancel",
				"/certificates/secure-boot/import",
				"/certificates/secure-boot/resign",
				"/certificates/secure-boot/disable",
			} {
				res := sbPostForm(t, srv, postPath, url.Values{"common_name": {"test"}})
				if res.Code != http.StatusForbidden {
					t.Errorf("%s POST %s: got %d, want 403", role, postPath, res.Code)
				}
			}

			// CSR download is admin-only
			resCSR := httptest.NewRecorder()
			srv.Handler().ServeHTTP(resCSR, sbReq(http.MethodGet, "/certificates/secure-boot/csr.pem", nil, ""))
			if resCSR.Code != http.StatusForbidden {
				t.Errorf("%s GET /certificates/secure-boot/csr.pem: got %d, want 403", role, resCSR.Code)
			}

			// Public cert downloads and kit.zip are allowed for all authenticated roles
			for _, getPath := range []string{
				"/certificates/secure-boot/cert.cer",
				"/certificates/secure-boot/cert.esl",
				"/certificates/secure-boot/cert.pem",
				"/certificates/secure-boot/kit.zip",
			} {
				res := httptest.NewRecorder()
				srv.Handler().ServeHTTP(res, sbReq(http.MethodGet, getPath, nil, ""))
				if res.Code != http.StatusOK || res.Body.Len() == 0 {
					t.Errorf("%s GET %s: got %d len=%d, want 200 non-empty", role, getPath, res.Code, res.Body.Len())
				}
			}
		})
	}
}

func TestSecureBootKitZipContents(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x44}, 32))
	if err != nil {
		t.Fatal(err)
	}
	activeCert := mustTestCert(t, box)
	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 1, Username: "observer", Role: "observer", Enabled: true, Language: langRU},
		},
		active: &activeCert,
	}
	srv := &Server{Store: store, Secrets: box}

	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, sbReq(http.MethodGet, "/certificates/secure-boot/kit.zip", nil, ""))
	if res.Code != http.StatusOK {
		t.Fatalf("GET /certificates/secure-boot/kit.zip: status=%d body=%s", res.Code, res.Body.String())
	}

	zr, err := zip.NewReader(bytes.NewReader(res.Body.Bytes()), int64(res.Body.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	entries := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		entries[f.Name] = data
	}

	for _, name := range []string{"omb-secureboot.cer", "omb-secureboot.esl", "omb-secureboot.pem", "Check-OMB-SecureBoot.ps1", "README.txt"} {
		if len(entries[name]) == 0 {
			t.Fatalf("kit.zip missing or empty %s", name)
		}
	}
	if !bytes.Equal(entries["omb-secureboot.cer"], activeCert.CertDER) {
		t.Fatalf("omb-secureboot.cer does not match active CertDER")
	}
	hasESL, err := secureboot.HasCertSHA256InESL(entries["omb-secureboot.esl"], activeCert.CertSHA256)
	if err != nil || !hasESL {
		t.Fatalf("omb-secureboot.esl check failed: has=%v err=%v", hasESL, err)
	}
	if !bytes.Contains(entries["omb-secureboot.pem"], []byte("BEGIN CERTIFICATE")) {
		t.Fatalf("omb-secureboot.pem missing PEM header")
	}
	ps1 := string(entries["Check-OMB-SecureBoot.ps1"])
	for _, want := range []string{
		activeCert.CertSHA256,
		"Get-SecureBootUEFI",
		"-Backup",
		"BitLocker",
		"Microsoft Windows Production PCA 2011",
		"Windows UEFI CA 2023",
		"Microsoft Corporation UEFI CA 2011",
		"Microsoft UEFI CA 2023",
		"exit 0",
		"exit 10",
		"exit 1",
	} {
		if !strings.Contains(ps1, want) {
			t.Errorf("Check-OMB-SecureBoot.ps1 missing %q", want)
		}
	}
}

func TestSecureBootGenerateFlowAndAudit(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "secrets.key")
	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 7, Username: "admin", Role: "admin", Enabled: true, Language: langRU},
		},
	}
	sbAgent := &fakeSecureBootAgent{}
	srv := &Server{
		Store:          store,
		SecretsKeyPath: keyPath, // Secrets is nil to verify lazy initialization via ensureSecretBox
		SecureBoot:     sbAgent,
	}

	res := sbPostForm(t, srv, "/certificates/secure-boot/generate", url.Values{
		"common_name":  {"OMB Corp SB CA"},
		"organization": {"Corp IT"},
		"valid_years":  {"10"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST /certificates/secure-boot/generate: status=%d body=%s", res.Code, res.Body.String())
	}
	if !strings.HasPrefix(res.Header().Get("Location"), "/certificates") {
		t.Fatalf("unexpected redirect location: %q", res.Header().Get("Location"))
	}
	if sbAgent.applyCalls != 1 {
		t.Fatalf("expected 1 ApplySecureBoot call, got %d", sbAgent.applyCalls)
	}
	if store.active == nil {
		t.Fatalf("expected active cert in store")
	}
	if !strings.Contains(store.active.Subject, "OMB Corp SB CA") {
		t.Fatalf("unexpected subject: %q", store.active.Subject)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("expected SecretsKeyPath to be created lazily: %v", err)
	}
	foundAudit := false
	for _, ev := range store.audits {
		if ev.Action == "secure_boot.generate" && ev.Result == "ok" {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("expected audit event secure_boot.generate, got %+v", store.audits)
	}
}

func TestSecureBootCSRImportResignDisableFlows(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x55}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true, Language: langRU},
		},
	}
	sbAgent := &fakeSecureBootAgent{}
	srv := &Server{Store: store, Secrets: box, SecureBoot: sbAgent}

	// 1. Create CSR
	res := sbPostForm(t, srv, "/certificates/secure-boot/csr", url.Values{"common_name": {"OMB CSR Test"}})
	if res.Code != http.StatusSeeOther || store.pending == nil {
		t.Fatalf("POST /certificates/secure-boot/csr failed: status=%d pending=%v", res.Code, store.pending)
	}

	// 2. Download CSR
	csrRes := httptest.NewRecorder()
	srv.Handler().ServeHTTP(csrRes, sbReq(http.MethodGet, "/certificates/secure-boot/csr.pem", nil, ""))
	if csrRes.Code != http.StatusOK || !bytes.Contains(csrRes.Body.Bytes(), []byte("CERTIFICATE REQUEST")) {
		t.Fatalf("GET /certificates/secure-boot/csr.pem failed: status=%d", csrRes.Code)
	}

	// 3. Sign CSR with an external test CA and complete CSR
	block, _ := pem.Decode(csrRes.Body.Bytes())
	if block == nil {
		t.Fatal("failed to decode CSR PEM")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		t.Fatalf("ParseCertificateRequest: %v", err)
	}
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Corp Root CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	signedDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      csr.Subject,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}, caTmpl, csr.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	signedPEM := secureboot.EncodePEM(signedDER)

	res = sbPostMultipart(t, srv, "/certificates/secure-boot/csr/complete", map[string][]byte{"cert_file": signedPEM})
	if res.Code != http.StatusSeeOther || store.active == nil || store.pending != nil {
		t.Fatalf("POST /certificates/secure-boot/csr/complete failed: status=%d active=%v pending=%v body=%s", res.Code, store.active != nil, store.pending != nil, res.Body.String())
	}

	// 4. Create & cancel another CSR
	res = sbPostForm(t, srv, "/certificates/secure-boot/csr", url.Values{"common_name": {"OMB CSR Cancel"}})
	if res.Code != http.StatusSeeOther || store.pending == nil {
		t.Fatalf("second CSR failed: %d", res.Code)
	}
	res = sbPostForm(t, srv, "/certificates/secure-boot/csr/cancel", nil)
	if res.Code != http.StatusSeeOther || store.pending != nil {
		t.Fatalf("cancel CSR failed: %d pending=%v", res.Code, store.pending)
	}

	// 5. Resign
	prevApply := sbAgent.applyCalls
	res = sbPostForm(t, srv, "/certificates/secure-boot/resign", nil)
	if res.Code != http.StatusSeeOther || sbAgent.applyCalls != prevApply+1 {
		t.Fatalf("resign failed: status=%d calls=%d", res.Code, sbAgent.applyCalls)
	}

	// 6. Import pair
	impBundle, err := secureboot.GenerateSelfSigned("Imported SB CA", "Org", 5)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: impBundle.KeyPKCS8})
	res = sbPostMultipart(t, srv, "/certificates/secure-boot/import", map[string][]byte{
		"cert_file": secureboot.EncodePEM(impBundle.CertDER),
		"key_file":  keyPEM,
	})
	if res.Code != http.StatusSeeOther || store.active == nil || store.active.Source != SecureBootCertSourceImported {
		t.Fatalf("import failed: status=%d active=%+v body=%s", res.Code, store.active, res.Body.String())
	}

	// 7. Disable
	res = sbPostForm(t, srv, "/certificates/secure-boot/disable", nil)
	if res.Code != http.StatusSeeOther || store.active != nil || sbAgent.restoreCalls != 1 {
		t.Fatalf("disable failed: status=%d active=%v restoreCalls=%d", res.Code, store.active, sbAgent.restoreCalls)
	}

	// Verify audit actions recorded
	actions := map[string]bool{}
	for _, ev := range store.audits {
		actions[ev.Action] = true
	}
	for _, want := range []string{"secure_boot.csr", "secure_boot.resign", "secure_boot.import", "secure_boot.disable"} {
		if !actions[want] {
			t.Errorf("missing audit action %q in %+v", want, store.audits)
		}
	}
}

func TestSecureBootGracefulWithoutStoreOrAgent(t *testing.T) {
	store := authOnlyStore{user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true, Language: langRU}}
	srv := &Server{Store: store}
	res := httptest.NewRecorder()
	srv.Handler().ServeHTTP(res, sbReq(http.MethodGet, "/certificates", nil, ""))
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200 without SecureBootStore/Agent, got %d: %s", res.Code, res.Body.String())
	}
}

func TestSecureBootAgentClientRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "agent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	mgr := &agent.SecureBootManager{
		TFTPRoot: filepath.Join(dir, "tftp"),
		StateDir: filepath.Join(dir, "state"),
	}
	httpSrv := &http.Server{Handler: agent.HandlerWithSecureBoot(http.NotFoundHandler(), mgr)}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()

	client := NewAgentClient(sock)
	ctx := context.Background()

	st, err := client.SecureBootStatus(ctx)
	if err != nil {
		t.Fatalf("SecureBootStatus: %v", err)
	}
	if st.Active {
		t.Fatalf("expected inactive initial status")
	}

	bundle, err := secureboot.GenerateSelfSigned("Agent RoundTrip CA", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	st, err = client.ApplySecureBoot(ctx, bundle.CertDER, bundle.OwnerGUID, bundle.Subject, bundle.KeyPKCS8)
	if err != nil {
		t.Fatalf("ApplySecureBoot: %v", err)
	}
	if !st.Active || st.CertSHA256 != bundle.SHA256 {
		t.Fatalf("unexpected status after apply: %+v", st)
	}

	st, err = client.RestoreSecureBoot(ctx)
	if err != nil {
		t.Fatalf("RestoreSecureBoot: %v", err)
	}
	if st.Active {
		t.Fatalf("expected inactive after restore")
	}
}
