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
	adminPassword string
	active        *SecureBootCert
	pending       *SecureBootCert
	archived      []SecureBootCert
	audits        []AuditEvent
	nextID        int64
}

func (f *fakeSecureBootStore) VerifyLocalPasswordByID(_ context.Context, userID int64, password string) error {
	want := f.adminPassword
	if want == "" {
		want = "AdminPass123!"
	}
	if userID != f.user.ID || password != want {
		return os.ErrPermission
	}
	return nil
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
	if f.active != nil {
		prev := *f.active
		prev.State = SecureBootCertStateArchived
		f.archived = append([]SecureBootCert{prev}, f.archived...)
	}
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
	if f.active != nil {
		prev := *f.active
		prev.State = SecureBootCertStateArchived
		f.archived = append([]SecureBootCert{prev}, f.archived...)
		f.active = nil
	}
	return nil
}

func (f *fakeSecureBootStore) ListArchivedSecureBootCerts(context.Context) ([]SecureBootCert, error) {
	out := make([]SecureBootCert, 0, len(f.archived))
	for _, c := range f.archived {
		if c.State == SecureBootCertStateArchived && len(c.CertDER) > 0 {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeSecureBootStore) ArchivedSecureBootCertByID(_ context.Context, id int64) (SecureBootCert, bool, error) {
	for _, c := range f.archived {
		if c.ID == id && c.State == SecureBootCertStateArchived {
			return c, true, nil
		}
	}
	return SecureBootCert{}, false, nil
}

func (f *fakeSecureBootStore) ActivateArchivedSecureBootCert(_ context.Context, id int64) (SecureBootCert, error) {
	idx := -1
	for i, c := range f.archived {
		if c.ID == id && c.State == SecureBootCertStateArchived {
			idx = i
			break
		}
	}
	if idx < 0 {
		return SecureBootCert{}, ErrSecureBootArchivedNotFound
	}
	target := f.archived[idx]
	f.archived = append(f.archived[:idx], f.archived[idx+1:]...)
	if f.active != nil {
		prev := *f.active
		prev.State = SecureBootCertStateArchived
		f.archived = append([]SecureBootCert{prev}, f.archived...)
	}
	now := time.Now().UTC()
	target.State = SecureBootCertStateActive
	target.ActivatedAt = &now
	f.active = &target
	return target, nil
}

func (f *fakeSecureBootStore) DeleteArchivedSecureBootCert(_ context.Context, id int64) error {
	for i, c := range f.archived {
		if c.ID == id && c.State == SecureBootCertStateArchived {
			f.archived = append(f.archived[:i], f.archived[i+1:]...)
			return nil
		}
	}
	return ErrSecureBootArchivedNotFound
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
	return sbPostMultipartFields(t, s, target, nil, files)
}

func sbPostMultipartFields(t *testing.T, s *Server, target string, fields map[string]string, files map[string][]byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("csrf", CSRFToken("sb-test-session")); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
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
	archivedCert := mustTestCert(t, box)
	archivedCert.ID = 3
	archivedCert.State = SecureBootCertStateArchived
	archivedCert.Subject = "CN=oh my boot_ Archived CA,O=OMB Lab"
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

	for _, state := range []string{"empty", "empty_with_archive", "pending_csr", "active"} {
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
					case "empty_with_archive":
						store.archived = []SecureBootCert{archivedCert}
					case "pending_csr":
						store.pending = &pendingCSR
					case "active":
						store.active = &activeCert
						store.archived = []SecureBootCert{archivedCert}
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
						if !strings.Contains(body, `id="sb-archive-restore-dialog"`) || !strings.Contains(body, `id="sb-archive-delete-dialog"`) {
							t.Fatalf("admin page missing archive dialogs")
						}
					} else {
						if strings.Contains(body, `id="sb-setup-dialog"`) {
							t.Fatalf("observer page must not expose admin setup dialog")
						}
						if strings.Contains(body, `data-sb-archive-restore`) || strings.Contains(body, `data-sb-archive-delete`) {
							t.Fatalf("observer page must not expose admin archive actions")
						}
					}
					if state == "active" {
						for _, link := range []string{"/certificates/secure-boot/kit.zip", "/certificates/secure-boot/cert.cer", "/certificates/secure-boot/cert.esl", "/certificates/secure-boot/cert.pem"} {
							if !strings.Contains(body, link) {
								t.Fatalf("active page missing download link %s", link)
							}
						}
					}
					if state == "active" || state == "empty_with_archive" {
						if !strings.Contains(body, "sb-archive-card") || !strings.Contains(body, "/certificates/secure-boot/archive/3/cert.cer") {
							t.Fatalf("%s page missing archive card or download link", state)
						}
						if !strings.Contains(body, `popovertarget="sb-arch-menu-3"`) {
							t.Fatalf("%s page missing archive row menu", state)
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
	archivedCert := mustTestCert(t, box)
	archivedCert.ID = 7
	archivedCert.State = SecureBootCertStateArchived

	for _, role := range []string{"observer", "operator"} {
		t.Run(role, func(t *testing.T) {
			store := &fakeSecureBootStore{
				authOnlyStore: authOnlyStore{
					user: User{ID: 2, Username: role, Role: role, Enabled: true, Language: langRU},
				},
				active:   &activeCert,
				archived: []SecureBootCert{archivedCert},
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
				"/certificates/secure-boot/archive/7/activate",
				"/certificates/secure-boot/archive/7/delete",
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

			// Public cert downloads, archived .cer, and kit.zip are allowed for all authenticated roles
			for _, getPath := range []string{
				"/certificates/secure-boot/cert.cer",
				"/certificates/secure-boot/cert.esl",
				"/certificates/secure-boot/cert.pem",
				"/certificates/secure-boot/kit.zip",
				"/certificates/secure-boot/archive/7/cert.cer",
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

	// 6. Import pair (replaces active cert -> requires confirm_ack + admin_password)
	impBundle, err := secureboot.GenerateSelfSigned("Imported SB CA", "Org", 5)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: impBundle.KeyPKCS8})
	res = sbPostMultipartFields(t, srv, "/certificates/secure-boot/import", map[string]string{
		"confirm_ack":    "1",
		"admin_password": "AdminPass123!",
	}, map[string][]byte{
		"cert_file": secureboot.EncodePEM(impBundle.CertDER),
		"key_file":  keyPEM,
	})
	if res.Code != http.StatusSeeOther || store.active == nil || store.active.Source != SecureBootCertSourceImported {
		t.Fatalf("import failed: status=%d active=%+v body=%s", res.Code, store.active, res.Body.String())
	}

	// 7. Disable (requires confirm_ack + admin_password)
	res = sbPostForm(t, srv, "/certificates/secure-boot/disable", url.Values{
		"confirm_ack":    {"1"},
		"admin_password": {"AdminPass123!"},
	})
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

func TestSecureBootArchiveRestoreAndDeleteFlows(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x66}, 32))
	if err != nil {
		t.Fatal(err)
	}
	activeCert := mustTestCert(t, box)
	activeCert.ID = 10
	activeCert.Subject = "CN=Active CA"

	archivedCert := mustTestCert(t, box)
	archivedCert.ID = 11
	archivedCert.State = SecureBootCertStateArchived
	archivedCert.Subject = "CN=Archived CA"

	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 1, Username: "admin", Role: "admin", Enabled: true, Language: langRU},
		},
		active:   &activeCert,
		archived: []SecureBootCert{archivedCert},
	}

	// 1. Download archived .cer verifies Content-Type, filename, and DER bytes.
	srvNoAgent := &Server{Store: store, Secrets: box}
	dlRes := httptest.NewRecorder()
	srvNoAgent.Handler().ServeHTTP(dlRes, sbReq(http.MethodGet, "/certificates/secure-boot/archive/11/cert.cer", nil, ""))
	if dlRes.Code != http.StatusOK {
		t.Fatalf("GET archived cert.cer: status=%d body=%s", dlRes.Code, dlRes.Body.String())
	}
	if ct := dlRes.Header().Get("Content-Type"); ct != "application/pkix-cert" {
		t.Fatalf("Content-Type = %q, want application/pkix-cert", ct)
	}
	if cd := dlRes.Header().Get("Content-Disposition"); !strings.Contains(cd, "omb-secureboot-"+archivedCert.CertSHA256[:8]+".cer") {
		t.Fatalf("Content-Disposition = %q, want short sha filename", cd)
	}
	if !bytes.Equal(dlRes.Body.Bytes(), archivedCert.CertDER) {
		t.Fatalf("archived cert.cer body mismatch")
	}

	// 2. Activate without agent fails with 503 + page error and leaves store intact.
	noAgentRes := sbPostForm(t, srvNoAgent, "/certificates/secure-boot/archive/11/activate", nil)
	if noAgentRes.Code != http.StatusServiceUnavailable || !strings.Contains(noAgentRes.Body.String(), "Агент Secure Boot не подключён") {
		t.Fatalf("activate without agent: status=%d body=%s", noAgentRes.Code, noAgentRes.Body.String())
	}
	if store.active == nil || store.active.ID != 10 {
		t.Fatalf("store active mutated without agent: %+v", store.active)
	}

	// 3. Activate with agent re-signs bootloaders, swaps active/archived, and audits secure_boot.restore.
	sbAgent := &fakeSecureBootAgent{}
	srv := &Server{Store: store, Secrets: box, SecureBoot: sbAgent}
	res := sbPostForm(t, srv, "/certificates/secure-boot/archive/11/activate", url.Values{
		"confirm_ack":    {"1"},
		"admin_password": {"AdminPass123!"},
	})
	if res.Code != http.StatusSeeOther {
		t.Fatalf("POST activate archived: status=%d body=%s", res.Code, res.Body.String())
	}
	if sbAgent.applyCalls != 1 || !bytes.Equal(sbAgent.lastCertDER, archivedCert.CertDER) {
		t.Fatalf("ApplySecureBoot not called with archived cert: calls=%d", sbAgent.applyCalls)
	}
	if store.active == nil || store.active.ID != 11 {
		t.Fatalf("expected cert 11 active after restore, got %+v", store.active)
	}
	if len(store.archived) != 1 || store.archived[0].ID != 10 {
		t.Fatalf("expected previous active cert 10 in archive, got %+v", store.archived)
	}

	// 4. Delete archived cert 10 removes it and audits secure_boot.delete_archived.
	delRes := sbPostForm(t, srv, "/certificates/secure-boot/archive/10/delete", url.Values{
		"confirm_ack":    {"1"},
		"admin_password": {"AdminPass123!"},
	})
	if delRes.Code != http.StatusSeeOther {
		t.Fatalf("POST delete archived: status=%d body=%s", delRes.Code, delRes.Body.String())
	}
	if len(store.archived) != 0 {
		t.Fatalf("expected empty archive after delete, got %+v", store.archived)
	}
	dlMissing := httptest.NewRecorder()
	srv.Handler().ServeHTTP(dlMissing, sbReq(http.MethodGet, "/certificates/secure-boot/archive/10/cert.cer", nil, ""))
	if dlMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for deleted archived cert, got %d", dlMissing.Code)
	}

	// 5. Verify both audit actions recorded with id, sha256, subject.
	var foundRestore, foundDelete bool
	for _, ev := range store.audits {
		if ev.Action == "secure_boot.restore" && strings.Contains(ev.Detail, "id=11") && strings.Contains(ev.Detail, archivedCert.CertSHA256) {
			foundRestore = true
		}
		if ev.Action == "secure_boot.delete_archived" && strings.Contains(ev.Detail, "id=10") && strings.Contains(ev.Detail, activeCert.CertSHA256) {
			foundDelete = true
		}
	}
	if !foundRestore || !foundDelete {
		t.Fatalf("missing archive audit events: restore=%v delete=%v audits=%+v", foundRestore, foundDelete, store.audits)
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

func TestSecureBootDangerConfirmationLocalAdmin(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x77}, 32))
	if err != nil {
		t.Fatal(err)
	}
	activeCert := mustTestCert(t, box)
	activeCert.ID = 10
	archivedCert := mustTestCert(t, box)
	archivedCert.ID = 11
	archivedCert.State = SecureBootCertStateArchived

	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 1, Username: "admin", AuthSource: AuthSourceLocal, Role: "admin", Enabled: true, Language: langRU},
		},
		adminPassword: "CorrectAdminPassword!",
		active:        &activeCert,
		archived:      []SecureBootCert{archivedCert},
	}
	sbAgent := &fakeSecureBootAgent{}
	srv := &Server{Store: store, Secrets: box, SecureBoot: sbAgent}

	// Active page renders danger zone with admin_password input and disabled submit buttons.
	pageRes := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pageRes, sbReq(http.MethodGet, "/certificates", nil, ""))
	if pageRes.Code != http.StatusOK {
		t.Fatalf("GET /certificates: status=%d", pageRes.Code)
	}
	body := pageRes.Body.String()
	for _, want := range []string{`name="confirm_ack"`, `name="admin_password"`, `data-admin-confirm-submit disabled`, `Заменить сертификат Secure Boot OMB`} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /certificates active page missing %q", want)
		}
	}

	// Replace generate without ack -> 400, no mutation.
	res := sbPostForm(t, srv, "/certificates/secure-boot/generate", url.Values{
		"common_name":    {"New CA"},
		"admin_password": {"CorrectAdminPassword!"},
	})
	if res.Code != http.StatusBadRequest || store.active.ID != 10 || sbAgent.applyCalls != 0 {
		t.Fatalf("generate without ack: status=%d active=%d applyCalls=%d", res.Code, store.active.ID, sbAgent.applyCalls)
	}

	// Replace generate with wrong password -> 403, no mutation.
	res = sbPostForm(t, srv, "/certificates/secure-boot/generate", url.Values{
		"common_name":    {"New CA"},
		"confirm_ack":    {"1"},
		"admin_password": {"WrongPass"},
	})
	if res.Code != http.StatusForbidden || store.active.ID != 10 || sbAgent.applyCalls != 0 {
		t.Fatalf("generate with wrong password: status=%d active=%d applyCalls=%d", res.Code, store.active.ID, sbAgent.applyCalls)
	}

	// Disable with wrong password -> 403, no restore.
	res = sbPostForm(t, srv, "/certificates/secure-boot/disable", url.Values{
		"confirm_ack":    {"1"},
		"admin_password": {"WrongPass"},
	})
	if res.Code != http.StatusForbidden || store.active == nil || sbAgent.restoreCalls != 0 {
		t.Fatalf("disable with wrong password: status=%d active=%v restoreCalls=%d", res.Code, store.active != nil, sbAgent.restoreCalls)
	}

	// Archive restore & delete with wrong password -> 403, no mutation.
	res = sbPostForm(t, srv, "/certificates/secure-boot/archive/11/activate", url.Values{
		"confirm_ack":    {"1"},
		"admin_password": {"WrongPass"},
	})
	if res.Code != http.StatusForbidden || store.active.ID != 10 || sbAgent.applyCalls != 0 {
		t.Fatalf("archive activate with wrong password: status=%d active=%d", res.Code, store.active.ID)
	}
	res = sbPostForm(t, srv, "/certificates/secure-boot/archive/11/delete", url.Values{
		"confirm_ack":    {"1"},
		"admin_password": {"WrongPass"},
	})
	if res.Code != http.StatusForbidden || len(store.archived) != 1 {
		t.Fatalf("archive delete with wrong password: status=%d archived=%d", res.Code, len(store.archived))
	}

	// Replace generate with ack + correct password -> 303 and replaces active cert.
	res = sbPostForm(t, srv, "/certificates/secure-boot/generate", url.Values{
		"common_name":    {"Replaced CA"},
		"confirm_ack":    {"1"},
		"admin_password": {"CorrectAdminPassword!"},
	})
	if res.Code != http.StatusSeeOther || store.active == nil || !strings.Contains(store.active.Subject, "Replaced CA") || sbAgent.applyCalls != 1 {
		t.Fatalf("generate replace with valid confirm failed: status=%d active=%+v calls=%d", res.Code, store.active, sbAgent.applyCalls)
	}

	// Verify error audit entries were logged for failed confirmations.
	var errAudits int
	for _, ev := range store.audits {
		if ev.Result == "error" {
			errAudits++
		}
	}
	if errAudits < 5 {
		t.Fatalf("expected >=5 error audit events for failed confirmations, got %d (%+v)", errAudits, store.audits)
	}
}

func TestSecureBootDangerConfirmationKeycloakSHA256(t *testing.T) {
	box, err := NewSecretBox(bytes.Repeat([]byte{0x88}, 32))
	if err != nil {
		t.Fatal(err)
	}
	activeCert := mustTestCert(t, box)
	activeCert.ID = 20
	archivedCert := mustTestCert(t, box)
	archivedCert.ID = 21
	archivedCert.State = SecureBootCertStateArchived

	store := &fakeSecureBootStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 2, Username: "oidc-admin", AuthSource: AuthSourceKeycloak, ExternalID: "kc:2", Role: "admin", Enabled: true, Language: langRU},
		},
		active:   &activeCert,
		archived: []SecureBootCert{archivedCert},
	}
	sbAgent := &fakeSecureBootAgent{}
	srv := &Server{
		Store:           store,
		Secrets:         box,
		SecureBoot:      sbAgent,
		ExternalChecker: &stubExternalChecker{status: ExternalUserStatus{Active: true, Role: "admin"}},
	}

	// Keycloak admin sees confirm_sha256 instead of admin_password.
	pageRes := httptest.NewRecorder()
	srv.Handler().ServeHTTP(pageRes, sbReq(http.MethodGet, "/certificates", nil, ""))
	if pageRes.Code != http.StatusOK {
		t.Fatalf("GET /certificates (keycloak): status=%d", pageRes.Code)
	}
	body := pageRes.Body.String()
	if !strings.Contains(body, `name="confirm_sha256"`) || !strings.Contains(body, activeCert.CertSHA256[:8]) {
		t.Fatalf("expected confirm_sha256 and active prefix %q on page", activeCert.CertSHA256[:8])
	}
	if strings.Contains(body, `name="admin_password"`) {
		t.Fatalf("keycloak admin page should not render admin_password input")
	}

	// Wrong SHA prefix rejected.
	res := sbPostForm(t, srv, "/certificates/secure-boot/disable", url.Values{
		"confirm_ack":    {"1"},
		"confirm_sha256": {"00000000"},
	})
	if res.Code != http.StatusForbidden || store.active == nil {
		t.Fatalf("disable with wrong sha prefix: status=%d active=%v", res.Code, store.active != nil)
	}

	// Matching uppercase SHA prefix accepted for archive delete.
	res = sbPostForm(t, srv, "/certificates/secure-boot/archive/21/delete", url.Values{
		"confirm_ack":    {"1"},
		"confirm_sha256": {strings.ToUpper(archivedCert.CertSHA256[:8])},
	})
	if res.Code != http.StatusSeeOther || len(store.archived) != 0 {
		t.Fatalf("archive delete with valid sha prefix failed: status=%d archived=%d", res.Code, len(store.archived))
	}

	// Matching SHA prefix accepted for disable.
	res = sbPostForm(t, srv, "/certificates/secure-boot/disable", url.Values{
		"confirm_ack":    {"1"},
		"confirm_sha256": {activeCert.CertSHA256[:8]},
	})
	if res.Code != http.StatusSeeOther || store.active != nil || sbAgent.restoreCalls != 1 {
		t.Fatalf("disable with valid sha prefix failed: status=%d active=%v calls=%d", res.Code, store.active != nil, sbAgent.restoreCalls)
	}
}
