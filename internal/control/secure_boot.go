package control

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/secureboot"
)

const (
	defaultSecureBootCN         = "oh my boot_ Secure Boot CA"
	maxSecureBootUploadBytes    = 64 << 10
	secureBootDefaultValidYears = 10
)

type secureBootSigChip struct {
	Label string
	IsOMB bool
}

type secureBootFileRow struct {
	RelPath     string
	AliasNote   string
	Exists      bool
	SignedByOMB bool
	Signatures  []secureBootSigChip
	Error       string
}

type secureBootArchiveRow struct {
	ID            int64
	Subject       string
	IssuerLabel   string
	SourceLabel   string
	CertSHA256    string
	ShortSHA      string
	ConfirmPrefix string
	CreatedBy     string
	ActivatedAt   *time.Time
	CreatedAt     time.Time
	NotAfter      time.Time
}

type secureBootView struct {
	State          string // "empty", "pending_csr", "active"
	HasActive      bool
	HasPendingCSR  bool
	IsAdmin        bool
	ConfirmMode    string // "password" or "sha256"
	ConfirmPrefix  string
	StoreAvailable bool
	AgentAvailable bool
	AgentError     string
	Active         SecureBootCert
	PendingCSR     SecureBootCert
	IssuerLabel    string
	KeyAlgoLabel   string
	ShortSHA       string
	Files          []secureBootFileRow
	Archived       []secureBootArchiveRow
}

type localPasswordVerifier interface {
	VerifyLocalPasswordByID(ctx context.Context, userID int64, password string) error
}

func (s *Server) secureBootAgent() SecureBootAgentAPI {
	if s == nil {
		return nil
	}
	if s.SecureBoot != nil {
		return s.SecureBoot
	}
	if s.Agent != nil {
		return s.Agent
	}
	return nil
}

func (s *Server) secureBootPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	confirmMode := "password"
	if info.User.AuthSource == AuthSourceKeycloak {
		confirmMode = "sha256"
	}
	view := &secureBootView{
		State:       "empty",
		IsAdmin:     Allowed(info.User.Role, "admin"),
		ConfirmMode: confirmMode,
	}

	var pageErr string
	if sbStore := s.secureBootStore(); sbStore != nil {
		view.StoreAvailable = true
		active, hasActive, err := sbStore.ActiveSecureBootCert(r.Context())
		if err != nil {
			pageErr = "Не удалось загрузить сертификат Secure Boot"
		} else if hasActive {
			view.HasActive = true
			view.Active = active
			view.State = "active"
			view.IssuerLabel = secureBootIssuerLabel(active)
			view.KeyAlgoLabel = secureBootKeyAlgoLabel(active.CertDER)
			view.ShortSHA = shortSecureBootSHA(active.CertSHA256)
			view.ConfirmPrefix = secureBootConfirmPrefix(active.CertSHA256)
		}

		pending, hasPending, err := sbStore.PendingSecureBootCSR(r.Context())
		if err != nil && pageErr == "" {
			pageErr = "Не удалось загрузить запрос CSR"
		} else if hasPending {
			view.HasPendingCSR = true
			view.PendingCSR = pending
			if !view.HasActive {
				view.State = "pending_csr"
			}
		}

		archived, err := sbStore.ListArchivedSecureBootCerts(r.Context())
		if err != nil && pageErr == "" {
			pageErr = "Не удалось загрузить архив сертификатов Secure Boot"
		} else {
			view.Archived = buildSecureBootArchiveRows(archived)
		}
	}

	if sbAgent := s.secureBootAgent(); sbAgent != nil {
		view.AgentAvailable = true
		st, err := sbAgent.SecureBootStatus(r.Context())
		if err != nil {
			view.AgentError = "Агент Secure Boot недоступен"
		} else {
			activeSHA := ""
			if view.HasActive {
				activeSHA = view.Active.CertSHA256
			} else if st.Active {
				activeSHA = st.CertSHA256
			}
			view.Files = buildSecureBootFileRows(st.Files, activeSHA)
		}
	}

	if errMsg := pageError(r); errMsg != "" {
		pageErr = errMsg
	}

	render(w, "secure_boot", pageData{
		Info:       info,
		Message:    r.URL.Query().Get("message"),
		Error:      pageErr,
		SecureBoot: view,
	})
}

func secureBootIssuerLabel(cert SecureBootCert) string {
	if cert.Issuer == "" || cert.Issuer == cert.Subject {
		return "Самоподписанный (OMB)"
	}
	return cert.Issuer
}

func secureBootSourceLabel(source string) string {
	switch source {
	case SecureBootCertSourceGenerated:
		return "Сгенерирован"
	case SecureBootCertSourceCSR:
		return "CSR"
	case SecureBootCertSourceImported:
		return "Импортирован"
	default:
		return source
	}
}

func buildSecureBootArchiveRows(certs []SecureBootCert) []secureBootArchiveRow {
	if len(certs) == 0 {
		return nil
	}
	rows := make([]secureBootArchiveRow, 0, len(certs))
	for _, c := range certs {
		rows = append(rows, secureBootArchiveRow{
			ID:            c.ID,
			Subject:       c.Subject,
			IssuerLabel:   secureBootIssuerLabel(c),
			SourceLabel:   secureBootSourceLabel(c.Source),
			CertSHA256:    c.CertSHA256,
			ShortSHA:      shortSecureBootSHA(c.CertSHA256),
			ConfirmPrefix: secureBootConfirmPrefix(c.CertSHA256),
			CreatedBy:     c.CreatedBy,
			ActivatedAt:   c.ActivatedAt,
			CreatedAt:     c.CreatedAt,
			NotAfter:      c.NotAfter,
		})
	}
	return rows
}

func secureBootKeyAlgoLabel(certDER []byte) string {
	if len(certDER) > 0 {
		if parsed, err := x509.ParseCertificate(certDER); err == nil {
			if pub, ok := parsed.PublicKey.(*rsa.PublicKey); ok {
				return fmt.Sprintf("RSA %d · SHA-256 (Authenticode)", pub.N.BitLen())
			}
		}
	}
	return "RSA 3072 · SHA-256 (Authenticode)"
}

func shortSecureBootSHA(sha string) string {
	if len(sha) <= 16 {
		return sha
	}
	return sha[:8] + "…" + sha[len(sha)-8:]
}

func secureBootConfirmPrefix(sha string) string {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func (s *Server) verifySecureBootDangerConfirm(r *http.Request, info requestContext, action, targetSHA string) (int, string) {
	return s.verifyAdminDangerConfirm(r, info, action, targetSHA, "Неверный отпечаток сертификата для подтверждения")
}

func (s *Server) verifyAdminDangerConfirm(r *http.Request, info requestContext, action, targetSHA, shaMismatchMsg string) (int, string) {
	if strings.TrimSpace(r.FormValue("confirm_ack")) != "1" {
		_ = s.Store.Audit(r.Context(), info.User.ID, action, "error", "confirm_ack missing")
		return http.StatusBadRequest, "Подтвердите осознание последствий операции"
	}
	switch info.User.AuthSource {
	case AuthSourceKeycloak:
		want := secureBootConfirmPrefix(targetSHA)
		got := strings.ToLower(strings.TrimSpace(r.FormValue("confirm_sha256")))
		if want == "" || got != want {
			_ = s.Store.Audit(r.Context(), info.User.ID, action, "error", "wrong confirm_sha256")
			return http.StatusForbidden, shaMismatchMsg
		}
		return 0, ""
	case AuthSourceLDAP:
		pw := r.FormValue("admin_password")
		if pw == "" {
			_ = s.Store.Audit(r.Context(), info.User.ID, action, "error", "empty password")
			return http.StatusForbidden, "Введите пароль администратора для подтверждения"
		}
		ident, err := s.authenticateLDAP(r.Context(), info.User.Username, pw)
		if err != nil || !Allowed(ident.Role, "admin") {
			_ = s.Store.Audit(r.Context(), info.User.ID, action, "error", "wrong ldap password")
			return http.StatusForbidden, "Неверный пароль администратора"
		}
		return 0, ""
	default:
		pw := r.FormValue("admin_password")
		if pw == "" {
			_ = s.Store.Audit(r.Context(), info.User.ID, action, "error", "empty password")
			return http.StatusForbidden, "Введите пароль администратора для подтверждения"
		}
		verifier, ok := s.Store.(localPasswordVerifier)
		if !ok {
			return http.StatusServiceUnavailable, "Проверка пароля недоступна"
		}
		if err := verifier.VerifyLocalPasswordByID(r.Context(), info.User.ID, pw); err != nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, action, "error", "wrong password")
			return http.StatusForbidden, "Неверный пароль администратора"
		}
		return 0, ""
	}
}

func buildSecureBootFileRows(files []agent.SecureBootFileStatus, activeSHA string) []secureBootFileRow {
	rows := make([]secureBootFileRow, 0, len(files))
	for _, f := range files {
		row := secureBootFileRow{
			RelPath:     f.RelPath,
			Exists:      f.Exists,
			SignedByOMB: f.SignedByOMB,
			Error:       f.Error,
		}
		if f.RelPath == "ipxeboot/x86_64-sb/shimx64.efi" {
			row.AliasNote = "ipxe-shim.efi · snponly-shim.efi"
		}
		for _, sig := range f.Signatures {
			row.Signatures = append(row.Signatures, formatSecureBootSigChip(sig, activeSHA))
		}
		rows = append(rows, row)
	}
	return rows
}

func formatSecureBootSigChip(sig secureboot.PESignatureInfo, activeSHA string) secureBootSigChip {
	if activeSHA != "" && strings.EqualFold(sig.CertSHA256, activeSHA) {
		return secureBootSigChip{Label: "OMB CA", IsOMB: true}
	}
	combined := sig.Subject + " " + sig.Issuer
	switch {
	case strings.Contains(combined, "Microsoft Corporation UEFI CA 2011"):
		return secureBootSigChip{Label: "MS CA 2011"}
	case strings.Contains(combined, "Microsoft UEFI CA 2023"):
		return secureBootSigChip{Label: "MS CA 2023"}
	case strings.Contains(combined, "Microsoft Windows Production PCA 2011"):
		return secureBootSigChip{Label: "MS Win 2011"}
	case strings.Contains(combined, "Windows UEFI CA 2023"):
		return secureBootSigChip{Label: "MS Win 2023"}
	case strings.Contains(combined, "iPXE"):
		return secureBootSigChip{Label: "iPXE CA"}
	}
	if cn := extractCNFromSubject(sig.Subject); cn != "" {
		return secureBootSigChip{Label: cn}
	}
	if sig.CertSHA256 != "" {
		return secureBootSigChip{Label: shortSHA(sig.CertSHA256)}
	}
	return secureBootSigChip{Label: "X.509"}
}

func extractCNFromSubject(subject string) string {
	for _, part := range strings.Split(subject, ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "CN=") {
			cn := strings.TrimSpace(strings.TrimPrefix(part, "CN="))
			if len(cn) > 28 {
				return cn[:28] + "…"
			}
			return cn
		}
	}
	return ""
}

func (s *Server) activeSecureBootCertForDownload(w http.ResponseWriter, r *http.Request) (SecureBootCert, bool) {
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return SecureBootCert{}, false
	}
	active, ok, err := sbStore.ActiveSecureBootCert(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return SecureBootCert{}, false
	}
	if !ok || len(active.CertDER) == 0 {
		http.Error(w, "Активный сертификат Secure Boot не найден", http.StatusNotFound)
		return SecureBootCert{}, false
	}
	return active, true
}

func (s *Server) secureBootDownloadCER(w http.ResponseWriter, r *http.Request) {
	active, ok := s.activeSecureBootCertForDownload(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/pkix-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="omb-secureboot.cer"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(active.CertDER)
}

func (s *Server) secureBootDownloadESL(w http.ResponseWriter, r *http.Request) {
	active, ok := s.activeSecureBootCertForDownload(w, r)
	if !ok {
		return
	}
	esl, err := secureboot.EncodeESL(active.CertDER, active.OwnerGUID)
	if err != nil {
		http.Error(w, "Не удалось сформировать файл ESL", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="omb-secureboot.esl"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(esl)
}

func (s *Server) secureBootDownloadPEM(w http.ResponseWriter, r *http.Request) {
	active, ok := s.activeSecureBootCertForDownload(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="omb-secureboot.pem"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(secureboot.EncodePEM(active.CertDER))
}

func (s *Server) secureBootDownloadKit(w http.ResponseWriter, r *http.Request) {
	active, ok := s.activeSecureBootCertForDownload(w, r)
	if !ok {
		return
	}
	kitZip, err := BuildSecureBootKitZip(active)
	if err != nil {
		http.Error(w, "Не удалось собрать комплект Secure Boot", http.StatusInternalServerError)
		return
	}
	short := active.CertSHA256
	if len(short) > 8 {
		short = short[:8]
	}
	filename := "omb-secureboot-kit.zip"
	if short != "" {
		filename = fmt.Sprintf("omb-secureboot-kit-%s.zip", short)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(kitZip)
}

func (s *Server) secureBootDownloadCSR(w http.ResponseWriter, r *http.Request) {
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	pending, ok, err := sbStore.PendingSecureBootCSR(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить запрос CSR", http.StatusInternalServerError)
		return
	}
	if !ok || len(pending.CSRPEM) == 0 {
		http.Error(w, "Ожидающий запрос CSR не найден", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/pkcs10")
	w.Header().Set("Content-Disposition", `attachment; filename="omb-secureboot.csr"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pending.CSRPEM)
}

func secureBootRedirect(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/certificates?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) secureBootGenerate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	sbAgent := s.secureBootAgent()
	if sbAgent == nil {
		http.Error(w, "Агент Secure Boot недоступен", http.StatusServiceUnavailable)
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		http.Error(w, "Ключ шифрования секретов недоступен", http.StatusServiceUnavailable)
		return
	}
	active, hasActive, err := sbStore.ActiveSecureBootCert(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if hasActive {
		if status, msg := s.verifySecureBootDangerConfirm(r, info, "secure_boot.generate", active.CertSHA256); status != 0 {
			http.Error(w, msg, status)
			return
		}
	}

	cn := strings.TrimSpace(r.FormValue("common_name"))
	if cn == "" {
		cn = defaultSecureBootCN
	}
	org := strings.TrimSpace(r.FormValue("organization"))
	years := secureBootDefaultValidYears
	if rawYears := strings.TrimSpace(r.FormValue("valid_years")); rawYears != "" {
		parsed, err := strconv.Atoi(rawYears)
		if err != nil || parsed < 1 || parsed > 30 {
			http.Error(w, "Срок действия сертификата должен быть от 1 до 30 лет", http.StatusBadRequest)
			return
		}
		years = parsed
	}

	bundle, err := secureboot.GenerateSelfSigned(cn, org, years)
	if err != nil {
		http.Error(w, "Не удалось выпустить сертификат Secure Boot", http.StatusBadRequest)
		return
	}
	keyEnc, err := EncryptSecureBootKey(box, bundle.KeyPKCS8)
	if err != nil {
		http.Error(w, "Не удалось зашифровать закрытый ключ", http.StatusInternalServerError)
		return
	}
	if _, err := sbAgent.ApplySecureBoot(r.Context(), bundle.CertDER, bundle.OwnerGUID, bundle.Subject, bundle.KeyPKCS8); err != nil {
		http.Error(w, "Не удалось подписать загрузчики UEFI", http.StatusServiceUnavailable)
		return
	}
	if _, err := sbStore.SaveActiveSecureBootCert(r.Context(), SecureBootCert{
		Source:     SecureBootCertSourceGenerated,
		OwnerGUID:  bundle.OwnerGUID,
		Subject:    bundle.Subject,
		Issuer:     bundle.Issuer,
		CertSHA256: bundle.SHA256,
		CertDER:    bundle.CertDER,
		KeyEnc:     keyEnc,
		NotBefore:  bundle.NotBefore,
		NotAfter:   bundle.NotAfter,
		CreatedBy:  info.User.Username,
	}); err != nil {
		http.Error(w, "Не удалось сохранить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.generate", "ok", fmt.Sprintf("sha256=%s subject=%s", bundle.SHA256, bundle.Subject))
	secureBootRedirect(w, r, "Сертификат Secure Boot выпущен и загрузчики подписаны")
}

func (s *Server) secureBootCreateCSR(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		http.Error(w, "Ключ шифрования секретов недоступен", http.StatusServiceUnavailable)
		return
	}

	cn := strings.TrimSpace(r.FormValue("common_name"))
	if cn == "" {
		cn = defaultSecureBootCN
	}
	org := strings.TrimSpace(r.FormValue("organization"))

	csrBundle, err := secureboot.GenerateCSR(cn, org)
	if err != nil {
		http.Error(w, "Не удалось создать запрос CSR", http.StatusBadRequest)
		return
	}
	keyEnc, err := EncryptSecureBootKey(box, csrBundle.KeyPKCS8)
	if err != nil {
		http.Error(w, "Не удалось зашифровать закрытый ключ", http.StatusInternalServerError)
		return
	}
	if _, err := sbStore.SavePendingSecureBootCSR(r.Context(), SecureBootCert{
		Source:    SecureBootCertSourceCSR,
		OwnerGUID: csrBundle.OwnerGUID,
		Subject:   csrBundle.Subject,
		CSRPEM:    csrBundle.CSRPEM,
		KeyEnc:    keyEnc,
		CreatedBy: info.User.Username,
	}); err != nil {
		http.Error(w, "Не удалось сохранить запрос CSR", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.csr", "ok", fmt.Sprintf("subject=%s", csrBundle.Subject))
	secureBootRedirect(w, r, "Запрос CSR создан. Скачайте его и подпишите в УЦ")
}

func readUploadedField(r *http.Request, field string) ([]byte, error) {
	file, _, err := r.FormFile(field)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSecureBootUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxSecureBootUploadBytes {
		return nil, fmt.Errorf("invalid upload size")
	}
	return data, nil
}

func (s *Server) secureBootCompleteCSR(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	sbAgent := s.secureBootAgent()
	if sbAgent == nil {
		http.Error(w, "Агент Secure Boot недоступен", http.StatusServiceUnavailable)
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		http.Error(w, "Ключ шифрования секретов недоступен", http.StatusServiceUnavailable)
		return
	}

	pending, ok, err := sbStore.PendingSecureBootCSR(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить запрос CSR", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "Ожидающий запрос CSR не найден", http.StatusBadRequest)
		return
	}
	active, hasActive, err := sbStore.ActiveSecureBootCert(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if hasActive {
		if status, msg := s.verifySecureBootDangerConfirm(r, info, "secure_boot.csr", active.CertSHA256); status != 0 {
			http.Error(w, msg, status)
			return
		}
	}

	certBytes, err := readUploadedField(r, "cert_file")
	if err != nil {
		http.Error(w, "Загрузите файл подписанного сертификата", http.StatusBadRequest)
		return
	}
	keyPKCS8, err := DecryptSecureBootKey(box, pending.KeyEnc)
	if err != nil {
		http.Error(w, "Не удалось расшифровать закрытый ключ CSR", http.StatusInternalServerError)
		return
	}
	defer clear(keyPKCS8)
	bundle, err := secureboot.CompleteCSR(certBytes, keyPKCS8, pending.OwnerGUID)
	if err != nil {
		http.Error(w, "Сертификат не соответствует ключу CSR", http.StatusBadRequest)
		return
	}

	if _, err := sbAgent.ApplySecureBoot(r.Context(), bundle.CertDER, bundle.OwnerGUID, bundle.Subject, bundle.KeyPKCS8); err != nil {
		http.Error(w, "Не удалось подписать загрузчики UEFI", http.StatusServiceUnavailable)
		return
	}
	if _, err := sbStore.ActivatePendingSecureBootCSR(
		r.Context(),
		bundle.CertDER,
		bundle.Subject,
		bundle.Issuer,
		bundle.SHA256,
		bundle.NotBefore,
		bundle.NotAfter,
	); err != nil {
		http.Error(w, "Не удалось активировать сертификат по CSR", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.csr", "ok", fmt.Sprintf("complete sha256=%s subject=%s", bundle.SHA256, bundle.Subject))
	secureBootRedirect(w, r, "Сертификат по CSR активирован и загрузчики подписаны")
}

func (s *Server) secureBootCancelCSR(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	if err := sbStore.CancelPendingSecureBootCSR(r.Context()); err != nil {
		http.Error(w, "Не удалось отменить запрос CSR", http.StatusInternalServerError)
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.csr", "ok", "cancel")
	secureBootRedirect(w, r, "Запрос CSR отменён")
}

func (s *Server) secureBootImport(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	sbAgent := s.secureBootAgent()
	if sbAgent == nil {
		http.Error(w, "Агент Secure Boot недоступен", http.StatusServiceUnavailable)
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		http.Error(w, "Ключ шифрования секретов недоступен", http.StatusServiceUnavailable)
		return
	}
	active, hasActive, err := sbStore.ActiveSecureBootCert(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if hasActive {
		if status, msg := s.verifySecureBootDangerConfirm(r, info, "secure_boot.import", active.CertSHA256); status != 0 {
			http.Error(w, msg, status)
			return
		}
	}

	certBytes, err := readUploadedField(r, "cert_file")
	if err != nil {
		http.Error(w, "Загрузите файл сертификата", http.StatusBadRequest)
		return
	}
	keyBytes, err := readUploadedField(r, "key_file")
	if err != nil {
		http.Error(w, "Загрузите файл закрытого ключа", http.StatusBadRequest)
		return
	}
	bundle, err := secureboot.ParseImportedPair(certBytes, keyBytes)
	if err != nil {
		http.Error(w, "Не удалось проверить пару сертификата и закрытого ключа", http.StatusBadRequest)
		return
	}
	keyEnc, err := EncryptSecureBootKey(box, bundle.KeyPKCS8)
	if err != nil {
		http.Error(w, "Не удалось зашифровать закрытый ключ", http.StatusInternalServerError)
		return
	}
	if _, err := sbAgent.ApplySecureBoot(r.Context(), bundle.CertDER, bundle.OwnerGUID, bundle.Subject, bundle.KeyPKCS8); err != nil {
		http.Error(w, "Не удалось подписать загрузчики UEFI", http.StatusServiceUnavailable)
		return
	}
	if _, err := sbStore.SaveActiveSecureBootCert(r.Context(), SecureBootCert{
		Source:     SecureBootCertSourceImported,
		OwnerGUID:  bundle.OwnerGUID,
		Subject:    bundle.Subject,
		Issuer:     bundle.Issuer,
		CertSHA256: bundle.SHA256,
		CertDER:    bundle.CertDER,
		KeyEnc:     keyEnc,
		NotBefore:  bundle.NotBefore,
		NotAfter:   bundle.NotAfter,
		CreatedBy:  info.User.Username,
	}); err != nil {
		http.Error(w, "Не удалось сохранить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.import", "ok", fmt.Sprintf("sha256=%s subject=%s", bundle.SHA256, bundle.Subject))
	secureBootRedirect(w, r, "Сертификат импортирован и загрузчики подписаны")
}

func (s *Server) secureBootResign(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	sbAgent := s.secureBootAgent()
	if sbAgent == nil {
		http.Error(w, "Агент Secure Boot недоступен", http.StatusServiceUnavailable)
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		http.Error(w, "Ключ шифрования секретов недоступен", http.StatusServiceUnavailable)
		return
	}

	active, ok, err := sbStore.ActiveSecureBootCert(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "Активный сертификат Secure Boot не найден", http.StatusBadRequest)
		return
	}
	keyPKCS8, err := DecryptSecureBootKey(box, active.KeyEnc)
	if err != nil {
		http.Error(w, "Не удалось расшифровать закрытый ключ", http.StatusInternalServerError)
		return
	}
	defer clear(keyPKCS8)
	if _, err := sbAgent.ApplySecureBoot(r.Context(), active.CertDER, active.OwnerGUID, active.Subject, keyPKCS8); err != nil {
		http.Error(w, "Не удалось подписать загрузчики UEFI", http.StatusServiceUnavailable)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.resign", "ok", fmt.Sprintf("sha256=%s", active.CertSHA256))
	secureBootRedirect(w, r, "Загрузчики UEFI переподписаны")
}

func (s *Server) secureBootDisable(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	sbAgent := s.secureBootAgent()
	if sbAgent == nil {
		http.Error(w, "Агент Secure Boot недоступен", http.StatusServiceUnavailable)
		return
	}
	active, hasActive, err := sbStore.ActiveSecureBootCert(r.Context())
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if !hasActive {
		http.Error(w, "Активный сертификат Secure Boot не найден", http.StatusBadRequest)
		return
	}
	if status, msg := s.verifySecureBootDangerConfirm(r, info, "secure_boot.disable", active.CertSHA256); status != 0 {
		http.Error(w, msg, status)
		return
	}

	if _, err := sbAgent.RestoreSecureBoot(r.Context()); err != nil {
		http.Error(w, "Не удалось восстановить штатные загрузчики", http.StatusServiceUnavailable)
		return
	}
	if err := sbStore.DisableActiveSecureBootCert(r.Context()); err != nil {
		http.Error(w, "Не удалось отключить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.disable", "ok", "")
	secureBootRedirect(w, r, "Подпись OMB отключена, восстановлены штатные загрузчики")
}

func parseSecureBootArchiveID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (s *Server) secureBootArchiveDownloadCER(w http.ResponseWriter, r *http.Request) {
	id, ok := parseSecureBootArchiveID(r)
	if !ok {
		http.Error(w, "Некорректный идентификатор сертификата", http.StatusBadRequest)
		return
	}
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	rec, found, err := sbStore.ArchivedSecureBootCertByID(r.Context(), id)
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if !found || len(rec.CertDER) == 0 {
		http.Error(w, "Архивный сертификат Secure Boot не найден", http.StatusNotFound)
		return
	}
	short := rec.CertSHA256
	if len(short) > 8 {
		short = short[:8]
	}
	filename := "omb-secureboot.cer"
	if short != "" {
		filename = fmt.Sprintf("omb-secureboot-%s.cer", short)
	}
	w.Header().Set("Content-Type", "application/pkix-cert")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filename))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(rec.CertDER)
}

func (s *Server) secureBootArchiveActivate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	id, ok := parseSecureBootArchiveID(r)
	if !ok {
		http.Error(w, "Некорректный идентификатор сертификата", http.StatusBadRequest)
		return
	}
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	sbAgent := s.secureBootAgent()
	if sbAgent == nil {
		http.Error(w, "Агент Secure Boot не подключён", http.StatusServiceUnavailable)
		return
	}
	box, err := s.ensureSecretBox()
	if err != nil {
		http.Error(w, "Ключ шифрования секретов недоступен", http.StatusServiceUnavailable)
		return
	}

	rec, found, err := sbStore.ArchivedSecureBootCertByID(r.Context(), id)
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if !found || len(rec.CertDER) == 0 {
		http.Error(w, "Архивный сертификат Secure Boot не найден", http.StatusNotFound)
		return
	}
	if status, msg := s.verifySecureBootDangerConfirm(r, info, "secure_boot.restore", rec.CertSHA256); status != 0 {
		http.Error(w, msg, status)
		return
	}

	keyPKCS8, err := DecryptSecureBootKey(box, rec.KeyEnc)
	if err != nil {
		http.Error(w, "Не удалось расшифровать закрытый ключ", http.StatusInternalServerError)
		return
	}
	defer clear(keyPKCS8)

	if _, err := sbAgent.ApplySecureBoot(r.Context(), rec.CertDER, rec.OwnerGUID, rec.Subject, keyPKCS8); err != nil {
		http.Error(w, "Не удалось подписать загрузчики UEFI", http.StatusServiceUnavailable)
		return
	}
	activated, err := sbStore.ActivateArchivedSecureBootCert(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrSecureBootArchivedNotFound) {
			http.Error(w, "Архивный сертификат Secure Boot не найден", http.StatusNotFound)
			return
		}
		http.Error(w, "Не удалось активировать сертификат из архива", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.restore", "ok", fmt.Sprintf("id=%d sha256=%s subject=%s", activated.ID, activated.CertSHA256, activated.Subject))
	secureBootRedirect(w, r, "Сертификат восстановлен из архива и загрузчики переподписаны")
}

func (s *Server) secureBootArchiveDelete(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	id, ok := parseSecureBootArchiveID(r)
	if !ok {
		http.Error(w, "Некорректный идентификатор сертификата", http.StatusBadRequest)
		return
	}
	sbStore := s.secureBootStore()
	if sbStore == nil {
		http.Error(w, "Хранилище сертификатов Secure Boot недоступно", http.StatusServiceUnavailable)
		return
	}
	rec, found, err := sbStore.ArchivedSecureBootCertByID(r.Context(), id)
	if err != nil {
		http.Error(w, "Не удалось загрузить сертификат Secure Boot", http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "Архивный сертификат Secure Boot не найден", http.StatusNotFound)
		return
	}
	if status, msg := s.verifySecureBootDangerConfirm(r, info, "secure_boot.delete_archived", rec.CertSHA256); status != 0 {
		http.Error(w, msg, status)
		return
	}
	if err := sbStore.DeleteArchivedSecureBootCert(r.Context(), id); err != nil {
		if errors.Is(err, ErrSecureBootArchivedNotFound) {
			http.Error(w, "Архивный сертификат Secure Boot не найден", http.StatusNotFound)
			return
		}
		http.Error(w, "Не удалось удалить сертификат из архива", http.StatusInternalServerError)
		return
	}

	_ = s.Store.Audit(r.Context(), info.User.ID, "secure_boot.delete_archived", "ok", fmt.Sprintf("id=%d sha256=%s subject=%s", rec.ID, rec.CertSHA256, rec.Subject))
	secureBootRedirect(w, r, "Сертификат удалён из архива")
}
