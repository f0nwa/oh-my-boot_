package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"omb/internal/secureboot"
)

func buildTestPE64(t *testing.T, marker byte) []byte {
	t.Helper()

	const (
		eLFANew              = 0x80
		coffOffset           = eLFANew + 4
		optHeaderOffset      = coffOffset + 20
		sizeOfOptionalHeader = 0xF0
		sectionTableOffset   = optHeaderOffset + sizeOfOptionalHeader
		sizeOfHeaders        = 0x200
		textRawOffset        = 0x200
		textRawSize          = 0x200
	)

	buf := make([]byte, textRawOffset+textRawSize)
	buf[0] = 'M'
	buf[1] = 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], eLFANew)
	copy(buf[eLFANew:eLFANew+4], []byte{'P', 'E', 0, 0})

	binary.LittleEndian.PutUint16(buf[coffOffset+0:coffOffset+2], 0x8664)
	binary.LittleEndian.PutUint16(buf[coffOffset+2:coffOffset+4], 1)
	binary.LittleEndian.PutUint16(buf[coffOffset+16:coffOffset+18], sizeOfOptionalHeader)
	binary.LittleEndian.PutUint16(buf[coffOffset+18:coffOffset+20], 0x0022)

	binary.LittleEndian.PutUint16(buf[optHeaderOffset+0:optHeaderOffset+2], 0x020b)
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+32:optHeaderOffset+36], 0x1000)
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+36:optHeaderOffset+40], 0x200)
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+56:optHeaderOffset+60], 0x2000)
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+60:optHeaderOffset+64], sizeOfHeaders)
	binary.LittleEndian.PutUint16(buf[optHeaderOffset+68:optHeaderOffset+70], 10)
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+108:optHeaderOffset+112], 16)

	copy(buf[sectionTableOffset:sectionTableOffset+5], ".text")
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+8:sectionTableOffset+12], textRawSize)
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+12:sectionTableOffset+16], 0x1000)
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+16:sectionTableOffset+20], textRawSize)
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+20:sectionTableOffset+24], textRawOffset)
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+36:sectionTableOffset+40], 0x60000020)

	for i := 0; i < textRawSize; i++ {
		buf[textRawOffset+i] = byte((i*17 + int(marker)) & 0xff)
	}
	return buf
}

func TestSecureBootManagerApplyAndRestore(t *testing.T) {
	tftpDir := t.TempDir()
	stateDir := t.TempDir()

	shimRel := "ipxeboot/x86_64-sb/shimx64.efi"
	ubuntuRel := "ubuntu/bootx64.efi"
	shimPath := filepath.Join(tftpDir, filepath.FromSlash(shimRel))
	ubuntuPath := filepath.Join(tftpDir, filepath.FromSlash(ubuntuRel))

	if err := os.MkdirAll(filepath.Dir(shimPath), 0o755); err != nil {
		t.Fatalf("mkdir shim dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(ubuntuPath), 0o755); err != nil {
		t.Fatalf("mkdir ubuntu dir: %v", err)
	}

	origShim := buildTestPE64(t, 1)
	origUbuntu := buildTestPE64(t, 2)
	if err := os.WriteFile(shimPath, origShim, 0o644); err != nil {
		t.Fatalf("write shim: %v", err)
	}
	if err := os.WriteFile(ubuntuPath, origUbuntu, 0o644); err != nil {
		t.Fatalf("write ubuntu: %v", err)
	}

	ipxeLink := filepath.Join(filepath.Dir(shimPath), "ipxe-shim.efi")
	snponlyLink := filepath.Join(filepath.Dir(shimPath), "snponly-shim.efi")
	if err := os.Symlink("shimx64.efi", ipxeLink); err != nil {
		t.Fatalf("symlink ipxe-shim.efi: %v", err)
	}
	if err := os.Symlink("shimx64.efi", snponlyLink); err != nil {
		t.Fatalf("symlink snponly-shim.efi: %v", err)
	}

	mgr := &SecureBootManager{
		TFTPRoot: tftpDir,
		StateDir: stateDir,
	}

	// 1. Initial status: inactive, files exist and unsigned.
	st, err := mgr.Status()
	if err != nil {
		t.Fatalf("initial Status: %v", err)
	}
	if st.Active {
		t.Fatalf("initial Status.Active = true, want false")
	}
	for _, f := range st.Files {
		if f.SignedByOMB {
			t.Errorf("initial file %s SignedByOMB = true, want false", f.RelPath)
		}
		if (f.RelPath == shimRel || f.RelPath == ubuntuRel) && !f.Exists {
			t.Errorf("initial file %s Exists = false, want true", f.RelPath)
		}
	}

	// 2. Apply certificate A.
	certA, err := secureboot.GenerateSelfSigned("OMB Agent Test A", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned A: %v", err)
	}
	st, err = mgr.Apply(context.Background(), certA.CertDER, certA.OwnerGUID, certA.Subject, certA.KeyPKCS8)
	if err != nil {
		t.Fatalf("Apply A: %v", err)
	}
	if !st.Active {
		t.Fatalf("Status.Active after Apply = false, want true")
	}
	if st.CertSHA256 != certA.SHA256 {
		t.Errorf("CertSHA256 = %q, want %q", st.CertSHA256, certA.SHA256)
	}
	if st.OwnerGUID != certA.OwnerGUID {
		t.Errorf("OwnerGUID = %q, want %q", st.OwnerGUID, certA.OwnerGUID)
	}
	if st.Subject != certA.Subject {
		t.Errorf("Subject = %q, want %q", st.Subject, certA.Subject)
	}
	if st.CertDERBase64 != base64.StdEncoding.EncodeToString(certA.CertDER) {
		t.Errorf("CertDERBase64 mismatch")
	}

	for _, f := range st.Files {
		if f.RelPath == shimRel || f.RelPath == ubuntuRel {
			if !f.Exists || !f.SignedByOMB {
				t.Errorf("file %s after Apply: Exists=%v SignedByOMB=%v Error=%q", f.RelPath, f.Exists, f.SignedByOMB, f.Error)
			}
		}
	}

	// Verify originals were saved.
	savedOrigShim, err := os.ReadFile(filepath.Join(stateDir, "originals", filepath.FromSlash(shimRel)))
	if err != nil {
		t.Fatalf("read saved original shim: %v", err)
	}
	if !bytes.Equal(savedOrigShim, origShim) {
		t.Errorf("saved original shim differs from original bytes")
	}

	// Verify symlinks are intact and resolve to signed shimx64.efi.
	for _, link := range []string{ipxeLink, snponlyLink} {
		target, err := os.Readlink(link)
		if err != nil {
			t.Fatalf("Readlink %s: %v", link, err)
		}
		if target != "shimx64.efi" {
			t.Errorf("symlink %s target = %q, want shimx64.efi", link, target)
		}
		viaLink, err := os.ReadFile(link)
		if err != nil {
			t.Fatalf("ReadFile via symlink %s: %v", link, err)
		}
		sigs, err := secureboot.VerifyPESignatures(viaLink)
		if err != nil || len(sigs) != 1 || !sigs[0].DigestOK || sigs[0].CertSHA256 != certA.SHA256 {
			t.Errorf("symlink %s signatures invalid: sigs=%+v err=%v", link, sigs, err)
		}
	}

	// Verify private key bytes NEVER appear in stateDir (raw or base64).
	keyB64 := []byte(base64.StdEncoding.EncodeToString(certA.KeyPKCS8))
	err = filepath.WalkDir(stateDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(content, certA.KeyPKCS8) || bytes.Contains(content, keyB64) {
			t.Errorf("private key material leaked into %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk stateDir: %v", err)
	}

	// Verify LoadState and ReadSecureBootState.
	loaded, ok, err := mgr.LoadState()
	if err != nil || !ok {
		t.Fatalf("LoadState: ok=%v err=%v", ok, err)
	}
	if !loaded.Active || loaded.CertSHA256 != certA.SHA256 || loaded.OwnerGUID != certA.OwnerGUID {
		t.Errorf("LoadState unexpected: %+v", loaded)
	}

	// 3. Simulate a .deb package updating ubuntu/bootx64.efi with a new unsigned PE,
	//    then re-apply with cert B. Original for ubuntu must refresh, while shim keeps origShim.
	updatedUbuntu := buildTestPE64(t, 99)
	if err := os.WriteFile(ubuntuPath, updatedUbuntu, 0o644); err != nil {
		t.Fatalf("write updated ubuntu: %v", err)
	}
	certB, err := secureboot.GenerateSelfSigned("OMB Agent Test B", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned B: %v", err)
	}
	st, err = mgr.Apply(context.Background(), certB.CertDER, certB.OwnerGUID, certB.Subject, certB.KeyPKCS8)
	if err != nil {
		t.Fatalf("Apply B: %v", err)
	}
	if !st.Active || st.CertSHA256 != certB.SHA256 {
		t.Fatalf("Status after Apply B: %+v", st)
	}
	savedOrigUbuntu, err := os.ReadFile(filepath.Join(stateDir, "originals", filepath.FromSlash(ubuntuRel)))
	if err != nil {
		t.Fatalf("read refreshed original ubuntu: %v", err)
	}
	if !bytes.Equal(savedOrigUbuntu, updatedUbuntu) {
		t.Errorf("originals/ubuntu/bootx64.efi was not refreshed after external update")
	}

	// 4. Restore: files must match their saved originals byte-for-byte; state inactive.
	st, err = mgr.Restore(context.Background())
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if st.Active {
		t.Fatalf("Status.Active after Restore = true, want false")
	}
	restoredShim, err := os.ReadFile(shimPath)
	if err != nil {
		t.Fatalf("read restored shim: %v", err)
	}
	if !bytes.Equal(restoredShim, origShim) {
		t.Errorf("restored shim differs from original")
	}
	restoredUbuntu, err := os.ReadFile(ubuntuPath)
	if err != nil {
		t.Fatalf("read restored ubuntu: %v", err)
	}
	if !bytes.Equal(restoredUbuntu, updatedUbuntu) {
		t.Errorf("restored ubuntu differs from refreshed original")
	}
	if _, ok, err := mgr.LoadState(); err != nil || ok {
		t.Errorf("LoadState after Restore: ok=%v err=%v, want false/nil", ok, err)
	}
}

func TestSecureBootManagerSignFileEndpoint(t *testing.T) {
	tftpDir := t.TempDir()
	stateDir := t.TempDir()
	mgr := &SecureBootManager{
		TFTPRoot: tftpDir,
		StateDir: stateDir,
	}
	h := HandlerWithSecureBoot(http.NotFoundHandler(), mgr)

	cert, err := secureboot.GenerateSelfSigned("OMB SignFile Test", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}
	pe := buildTestPE64(t, 42)

	body, err := json.Marshal(map[string]string{
		"pe_base64": base64.StdEncoding.EncodeToString(pe),
		"cert_der":  base64.StdEncoding.EncodeToString(cert.CertDER),
		"key_pkcs8": base64.StdEncoding.EncodeToString(cert.KeyPKCS8),
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/secure-boot/sign-file", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("POST /secure-boot/sign-file status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		PEBase64   string                       `json:"pe_base64"`
		Signatures []secureboot.PESignatureInfo `json:"signatures"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	signedPE, err := base64.StdEncoding.DecodeString(resp.PEBase64)
	if err != nil {
		t.Fatalf("decode signed PE: %v", err)
	}
	if len(resp.Signatures) != 1 || !resp.Signatures[0].DigestOK || resp.Signatures[0].CertSHA256 != cert.SHA256 {
		t.Fatalf("unexpected signatures in response: %+v", resp.Signatures)
	}
	verified, err := secureboot.VerifyPESignatures(signedPE)
	if err != nil || len(verified) != 1 || !verified[0].DigestOK || verified[0].CertSHA256 != cert.SHA256 {
		t.Fatalf("VerifyPESignatures on returned PE failed: sigs=%+v err=%v", verified, err)
	}

	// Also verify GET /secure-boot/status, POST /secure-boot/apply, POST /secure-boot/restore via HTTP.
	shimRel := "ipxeboot/x86_64-sb/shimx64.efi"
	shimPath := filepath.Join(tftpDir, filepath.FromSlash(shimRel))
	if err := os.MkdirAll(filepath.Dir(shimPath), 0o755); err != nil {
		t.Fatalf("mkdir shim dir: %v", err)
	}
	if err := os.WriteFile(shimPath, pe, 0o644); err != nil {
		t.Fatalf("write shim: %v", err)
	}

	reqStatus := httptest.NewRequest(http.MethodGet, "/secure-boot/status", nil)
	recStatus := httptest.NewRecorder()
	h.ServeHTTP(recStatus, reqStatus)
	if recStatus.Code != http.StatusOK {
		t.Fatalf("GET /secure-boot/status = %d, body = %s", recStatus.Code, recStatus.Body.String())
	}

	applyBody, err := json.Marshal(map[string]string{
		"cert_der":   base64.StdEncoding.EncodeToString(cert.CertDER),
		"owner_guid": cert.OwnerGUID,
		"subject":    cert.Subject,
		"key_pkcs8":  base64.StdEncoding.EncodeToString(cert.KeyPKCS8),
	})
	if err != nil {
		t.Fatalf("marshal apply: %v", err)
	}
	recApply := httptest.NewRecorder()
	h.ServeHTTP(recApply, httptest.NewRequest(http.MethodPost, "/secure-boot/apply", bytes.NewReader(applyBody)))
	if recApply.Code != http.StatusOK {
		t.Fatalf("POST /secure-boot/apply = %d, body = %s", recApply.Code, recApply.Body.String())
	}
	var applyStatus SecureBootAgentStatus
	if err := json.Unmarshal(recApply.Body.Bytes(), &applyStatus); err != nil {
		t.Fatalf("unmarshal apply status: %v", err)
	}
	if !applyStatus.Active || applyStatus.CertSHA256 != cert.SHA256 {
		t.Fatalf("unexpected apply status: %+v", applyStatus)
	}

	recRestore := httptest.NewRecorder()
	h.ServeHTTP(recRestore, httptest.NewRequest(http.MethodPost, "/secure-boot/restore", nil))
	if recRestore.Code != http.StatusOK {
		t.Fatalf("POST /secure-boot/restore = %d, body = %s", recRestore.Code, recRestore.Body.String())
	}
	var restoreStatus SecureBootAgentStatus
	if err := json.Unmarshal(recRestore.Body.Bytes(), &restoreStatus); err != nil {
		t.Fatalf("unmarshal restore status: %v", err)
	}
	if restoreStatus.Active {
		t.Fatalf("restore status Active = true, want false")
	}

	// Invalid apply request (empty key) returns 400.
	badApply, _ := json.Marshal(map[string]string{
		"cert_der": base64.StdEncoding.EncodeToString(cert.CertDER),
	})
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, httptest.NewRequest(http.MethodPost, "/secure-boot/apply", bytes.NewReader(badApply)))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("bad apply status = %d, want 400", recBad.Code)
	}

	// Nil manager returns 503.
	hNil := HandlerWithSecureBoot(http.NotFoundHandler(), nil)
	recNil := httptest.NewRecorder()
	hNil.ServeHTTP(recNil, httptest.NewRequest(http.MethodGet, "/secure-boot/status", nil))
	if recNil.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil manager status = %d, want 503", recNil.Code)
	}
}

func TestSecureBootManagerApplyNoDiskWritesOnCorruptSecondFile(t *testing.T) {
	tftpDir := t.TempDir()
	stateDir := t.TempDir()

	shimRel := "ipxeboot/x86_64-sb/shimx64.efi"
	ubuntuRel := "ubuntu/bootx64.efi"
	shimPath := filepath.Join(tftpDir, filepath.FromSlash(shimRel))
	ubuntuPath := filepath.Join(tftpDir, filepath.FromSlash(ubuntuRel))

	if err := os.MkdirAll(filepath.Dir(shimPath), 0o755); err != nil {
		t.Fatalf("mkdir shim dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(ubuntuPath), 0o755); err != nil {
		t.Fatalf("mkdir ubuntu dir: %v", err)
	}

	origShim := buildTestPE64(t, 7)
	corruptUbuntu := []byte("corrupt-not-a-pe-binary")
	if err := os.WriteFile(shimPath, origShim, 0o644); err != nil {
		t.Fatalf("write shim: %v", err)
	}
	if err := os.WriteFile(ubuntuPath, corruptUbuntu, 0o644); err != nil {
		t.Fatalf("write corrupt ubuntu: %v", err)
	}

	cert, err := secureboot.GenerateSelfSigned("OMB Atomicity Test", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}

	mgr := &SecureBootManager{
		TFTPRoot: tftpDir,
		StateDir: stateDir,
	}
	if _, err := mgr.Apply(context.Background(), cert.CertDER, cert.OwnerGUID, cert.Subject, cert.KeyPKCS8); err == nil {
		t.Fatal("expected Apply to fail on corrupt second EFI file, got nil")
	}

	// First file must remain completely untouched.
	afterShim, err := os.ReadFile(shimPath)
	if err != nil {
		t.Fatalf("read shim after failed Apply: %v", err)
	}
	if !bytes.Equal(afterShim, origShim) {
		t.Fatal("first EFI file was modified despite failure on second file")
	}

	// originals/ and state.json must not have been created.
	if _, err := os.Stat(filepath.Join(stateDir, "originals")); !os.IsNotExist(err) {
		t.Fatalf("originals directory should not exist after failed Apply, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "state.json")); !os.IsNotExist(err) {
		t.Fatalf("state.json should not exist after failed Apply, stat err=%v", err)
	}
}
