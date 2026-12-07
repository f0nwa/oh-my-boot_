package agent

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"omb/internal/secureboot"
)

const (
	// DefaultSecureBootTFTPRoot is the default TFTP root containing EFI bootloaders.
	DefaultSecureBootTFTPRoot = "/srv/omb/tftp"
	// DefaultSecureBootStateDir is the default directory for Secure Boot signing
	// state (public metadata only) and original bootloader backups.
	DefaultSecureBootStateDir = "/var/lib/omb/agent/secure-boot"
)

// ErrInvalidSecureBootRequest reports invalid signing inputs (empty payload,
// malformed certificate/key, mismatched key pair, or invalid PE binary).
var ErrInvalidSecureBootRequest = errors.New("invalid secure boot request")

var secureBootTargets = []string{
	"ipxeboot/x86_64-sb/shimx64.efi",
	"ubuntu/bootx64.efi",
	"ipxeboot/x86_64-sb/ipxe.efi",
	"ipxeboot/x86_64-sb/snponly.efi",
	"windows/wimboot",
}

// SecureBootFileStatus describes the signature state of a single managed TFTP
// bootloader binary.
type SecureBootFileStatus struct {
	RelPath     string                       `json:"rel_path"`
	Exists      bool                         `json:"exists"`
	SignedByOMB bool                         `json:"signed_by_omb"`
	Signatures  []secureboot.PESignatureInfo `json:"signatures,omitempty"`
	Error       string                       `json:"error,omitempty"`
}

// SecureBootAgentStatus reports the current Secure Boot custom certificate
// state on the agent host together with per-file verification details.
type SecureBootAgentStatus struct {
	Active        bool                   `json:"active"`
	CertSHA256    string                 `json:"cert_sha256,omitempty"`
	Subject       string                 `json:"subject,omitempty"`
	OwnerGUID     string                 `json:"owner_guid,omitempty"`
	CertDERBase64 string                 `json:"cert_der_base64,omitempty"`
	Files         []SecureBootFileStatus `json:"files"`
}

// SecureBootState is the public metadata persisted in <StateDir>/state.json.
// Private key material is NEVER stored here.
type SecureBootState struct {
	Active        bool              `json:"active"`
	CertSHA256    string            `json:"cert_sha256"`
	Subject       string            `json:"subject"`
	OwnerGUID     string            `json:"owner_guid"`
	CertDERBase64 string            `json:"cert_der_base64"`
	Files         map[string]string `json:"files,omitempty"`
}

// SecureBootManager manages Authenticode signing and restoration of EFI
// bootloaders under TFTPRoot.
type SecureBootManager struct {
	mu       sync.Mutex
	TFTPRoot string
	StateDir string
}

func (m *SecureBootManager) tftpRoot() string {
	if m.TFTPRoot != "" {
		return m.TFTPRoot
	}
	return DefaultSecureBootTFTPRoot
}

func (m *SecureBootManager) stateDir() string {
	if m.StateDir != "" {
		return m.StateDir
	}
	return DefaultSecureBootStateDir
}

// ReadSecureBootState reads the persisted public Secure Boot state from
// stateDir/state.json. Returns (zero, false, nil) if state.json does not exist.
func ReadSecureBootState(stateDir string) (SecureBootState, bool, error) {
	if stateDir == "" {
		stateDir = DefaultSecureBootStateDir
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "state.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SecureBootState{}, false, nil
		}
		return SecureBootState{}, false, fmt.Errorf("read secure boot state: %w", err)
	}
	var st SecureBootState
	if err := json.Unmarshal(raw, &st); err != nil {
		return SecureBootState{}, false, fmt.Errorf("parse secure boot state: %w", err)
	}
	return st, true, nil
}

// LoadState reads the manager's persisted public Secure Boot state.
func (m *SecureBootManager) LoadState() (SecureBootState, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ReadSecureBootState(m.stateDir())
}

// Status inspects state.json and all managed bootloader binaries in TFTPRoot.
func (m *SecureBootManager) Status() (SecureBootAgentStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *SecureBootManager) statusLocked() (SecureBootAgentStatus, error) {
	st, exists, err := ReadSecureBootState(m.stateDir())
	if err != nil {
		return SecureBootAgentStatus{}, err
	}

	status := SecureBootAgentStatus{
		Files: make([]SecureBootFileStatus, 0, len(secureBootTargets)),
	}
	if exists && st.Active {
		status.Active = true
		status.CertSHA256 = st.CertSHA256
		status.Subject = st.Subject
		status.OwnerGUID = st.OwnerGUID
		status.CertDERBase64 = st.CertDERBase64
	}

	tftpRoot := m.tftpRoot()
	for _, rel := range secureBootTargets {
		fs := SecureBootFileStatus{RelPath: rel}
		fullPath := filepath.Join(tftpRoot, filepath.FromSlash(rel))
		data, err := os.ReadFile(fullPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				fs.Exists = false
			} else {
				fs.Exists = true
				fs.Error = err.Error()
			}
			status.Files = append(status.Files, fs)
			continue
		}
		fs.Exists = true
		sigs, err := secureboot.VerifyPESignatures(data)
		if err != nil {
			fs.Error = err.Error()
		} else {
			fs.Signatures = sigs
			if status.Active && status.CertSHA256 != "" {
				fs.SignedByOMB = hasValidCertSignature(sigs, status.CertSHA256)
			}
		}
		status.Files = append(status.Files, fs)
	}

	return status, nil
}

// Apply signs all existing managed bootloaders in TFTPRoot with the provided
// certificate and private key, backing up originals under StateDir/originals.
// The private key is used only in memory and is never written to disk.
func (m *SecureBootManager) Apply(ctx context.Context, certDER []byte, ownerGUID, subject string, keyPKCS8 []byte) (SecureBootAgentStatus, error) {
	if err := ctx.Err(); err != nil {
		return SecureBootAgentStatus{}, err
	}
	cert, certSHA256, err := validateSigningPair(certDER, keyPKCS8)
	if err != nil {
		return SecureBootAgentStatus{}, err
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		subject = cert.Subject.String()
	}
	ownerGUID = strings.TrimSpace(ownerGUID)

	m.mu.Lock()
	defer m.mu.Unlock()

	tftpRoot := m.tftpRoot()
	stateDir := m.stateDir()
	originalsDir := filepath.Join(stateDir, "originals")

	prevState, prevExists, err := ReadSecureBootState(stateDir)
	if err != nil {
		return SecureBootAgentStatus{}, err
	}

	type plannedApplyItem struct {
		rel          string
		tftpPath     string
		origPath     string
		origBytes    []byte
		saveOrig     bool
		signedBytes  []byte
		signedSHA256 string
	}

	// Phase 1: read all targets and sign them in memory before any disk write.
	plan := make([]plannedApplyItem, 0, len(secureBootTargets))
	for _, rel := range secureBootTargets {
		if err := ctx.Err(); err != nil {
			return SecureBootAgentStatus{}, err
		}
		tftpPath := filepath.Join(tftpRoot, filepath.FromSlash(rel))
		curBytes, err := os.ReadFile(tftpPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return SecureBootAgentStatus{}, fmt.Errorf("read %s: %w", rel, err)
		}

		origPath := filepath.Join(originalsDir, filepath.FromSlash(rel))
		_, origStatErr := os.Stat(origPath)
		origMissing := errors.Is(origStatErr, os.ErrNotExist)
		if origStatErr != nil && !origMissing {
			return SecureBootAgentStatus{}, fmt.Errorf("stat original %s: %w", rel, origStatErr)
		}

		signedByPrev := false
		if prevExists && prevState.Active && prevState.CertSHA256 != "" {
			if sigs, verifyErr := secureboot.VerifyPESignatures(curBytes); verifyErr == nil {
				signedByPrev = hasValidCertSignature(sigs, prevState.CertSHA256)
			}
		}

		var (
			origBytes []byte
			saveOrig  bool
		)
		if origMissing || !signedByPrev {
			origBytes = curBytes
			saveOrig = true
		} else {
			origBytes, err = os.ReadFile(origPath)
			if err != nil {
				return SecureBootAgentStatus{}, fmt.Errorf("read original %s: %w", rel, err)
			}
		}

		signedBytes, err := secureboot.SignPEAppend(origBytes, cert.Raw, keyPKCS8)
		if err != nil {
			return SecureBootAgentStatus{}, fmt.Errorf("sign %s: %w", rel, err)
		}

		sum := sha256.Sum256(signedBytes)
		plan = append(plan, plannedApplyItem{
			rel:          rel,
			tftpPath:     tftpPath,
			origPath:     origPath,
			origBytes:    origBytes,
			saveOrig:     saveOrig,
			signedBytes:  signedBytes,
			signedSHA256: hex.EncodeToString(sum[:]),
		})
	}

	if err := ctx.Err(); err != nil {
		return SecureBootAgentStatus{}, err
	}

	// Phase 2: write planned originals, then signed EFI binaries, then state.json.
	if err := os.MkdirAll(originalsDir, 0o750); err != nil {
		return SecureBootAgentStatus{}, fmt.Errorf("create secure boot originals dir: %w", err)
	}
	for _, item := range plan {
		if !item.saveOrig {
			continue
		}
		if err := writeFileAtomic(item.origPath, item.origBytes, 0o644); err != nil {
			return SecureBootAgentStatus{}, fmt.Errorf("save original %s: %w", item.rel, err)
		}
	}

	signedFiles := make(map[string]string, len(plan))
	for _, item := range plan {
		if err := writeFileAtomic(item.tftpPath, item.signedBytes, 0o644); err != nil {
			return SecureBootAgentStatus{}, fmt.Errorf("write signed %s: %w", item.rel, err)
		}
		signedFiles[item.rel] = item.signedSHA256
	}

	newState := SecureBootState{
		Active:        true,
		CertSHA256:    certSHA256,
		Subject:       subject,
		OwnerGUID:     ownerGUID,
		CertDERBase64: base64.StdEncoding.EncodeToString(cert.Raw),
		Files:         signedFiles,
	}
	stateJSON, err := json.MarshalIndent(newState, "", "  ")
	if err != nil {
		return SecureBootAgentStatus{}, fmt.Errorf("marshal secure boot state: %w", err)
	}
	stateJSON = append(stateJSON, '\n')
	if err := writeFileAtomic(filepath.Join(stateDir, "state.json"), stateJSON, 0o644); err != nil {
		return SecureBootAgentStatus{}, fmt.Errorf("write secure boot state: %w", err)
	}

	return m.statusLocked()
}

// Restore restores all saved original bootloaders from StateDir/originals back
// into TFTPRoot and removes state.json.
func (m *SecureBootManager) Restore(ctx context.Context) (SecureBootAgentStatus, error) {
	if err := ctx.Err(); err != nil {
		return SecureBootAgentStatus{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	tftpRoot := m.tftpRoot()
	stateDir := m.stateDir()
	originalsDir := filepath.Join(stateDir, "originals")

	for _, rel := range secureBootTargets {
		if err := ctx.Err(); err != nil {
			return SecureBootAgentStatus{}, err
		}
		origPath := filepath.Join(originalsDir, filepath.FromSlash(rel))
		origBytes, err := os.ReadFile(origPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return SecureBootAgentStatus{}, fmt.Errorf("read original %s: %w", rel, err)
		}
		tftpPath := filepath.Join(tftpRoot, filepath.FromSlash(rel))
		if err := writeFileAtomic(tftpPath, origBytes, 0o644); err != nil {
			return SecureBootAgentStatus{}, fmt.Errorf("restore %s: %w", rel, err)
		}
	}

	if err := os.Remove(filepath.Join(stateDir, "state.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return SecureBootAgentStatus{}, fmt.Errorf("remove secure boot state: %w", err)
	}

	return m.statusLocked()
}

// SignFile signs an arbitrary PE32+ binary in memory using certDER and keyPKCS8
// and returns the signed bytes along with verified signature metadata.
func (m *SecureBootManager) SignFile(ctx context.Context, peBytes, certDER, keyPKCS8 []byte) ([]byte, []secureboot.PESignatureInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(peBytes) == 0 {
		return nil, nil, fmt.Errorf("%w: empty PE payload", ErrInvalidSecureBootRequest)
	}
	cert, _, err := validateSigningPair(certDER, keyPKCS8)
	if err != nil {
		return nil, nil, err
	}
	signed, err := secureboot.SignPEAppend(peBytes, cert.Raw, keyPKCS8)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidSecureBootRequest, err)
	}
	sigs, err := secureboot.VerifyPESignatures(signed)
	if err != nil {
		return nil, nil, fmt.Errorf("verify signed PE: %w", err)
	}
	return signed, sigs, nil
}

func validateSigningPair(certDER, keyPKCS8 []byte) (*x509.Certificate, string, error) {
	if len(certDER) == 0 || len(keyPKCS8) == 0 {
		return nil, "", fmt.Errorf("%w: certificate and private key are required", ErrInvalidSecureBootRequest)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, "", fmt.Errorf("%w: parse certificate: %v", ErrInvalidSecureBootRequest, err)
	}
	rsaPub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, "", fmt.Errorf("%w: certificate public key must be RSA", ErrInvalidSecureBootRequest)
	}
	var rsaKey *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS8PrivateKey(keyPKCS8); err == nil {
		rsaKey, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, "", fmt.Errorf("%w: private key must be RSA", ErrInvalidSecureBootRequest)
		}
	} else if parsed1, err1 := x509.ParsePKCS1PrivateKey(keyPKCS8); err1 == nil {
		rsaKey = parsed1
	} else {
		return nil, "", fmt.Errorf("%w: parse private key: %v", ErrInvalidSecureBootRequest, err)
	}
	if rsaPub.N.Cmp(rsaKey.N) != 0 || rsaPub.E != rsaKey.E {
		return nil, "", fmt.Errorf("%w: certificate does not match private key", ErrInvalidSecureBootRequest)
	}
	sum := sha256.Sum256(cert.Raw)
	return cert, hex.EncodeToString(sum[:]), nil
}

func hasValidCertSignature(sigs []secureboot.PESignatureInfo, certSHA256 string) bool {
	for _, s := range sigs {
		if s.DigestOK && strings.EqualFold(s.CertSHA256, certSHA256) {
			return true
		}
	}
	return false
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".omb-sb-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
