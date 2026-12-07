package secureboot

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestGenerateSelfSignedAndESLRoundTrip(t *testing.T) {
	b, err := GenerateSelfSigned("oh my boot_ Secure Boot CA", "Corp IT", 10)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}
	if len(b.CertDER) == 0 || len(b.KeyPKCS8) == 0 || len(b.SHA256) != 64 || b.OwnerGUID == "" {
		t.Fatalf("incomplete bundle: sha=%q guid=%q", b.SHA256, b.OwnerGUID)
	}
	esl, err := EncodeESL(b.CertDER, b.OwnerGUID)
	if err != nil {
		t.Fatalf("EncodeESL: %v", err)
	}
	found, err := HasCertSHA256InESL(esl, b.SHA256)
	if err != nil || !found {
		t.Fatalf("HasCertSHA256InESL: found=%v err=%v", found, err)
	}
	// Case-insensitive SHA-256 lookup
	foundUpper, err := HasCertSHA256InESL(esl, strings.ToUpper(b.SHA256))
	if err != nil || !foundUpper {
		t.Fatalf("HasCertSHA256InESL uppercase: found=%v err=%v", foundUpper, err)
	}
	other, _ := GenerateSelfSigned("Other CA", "", 5)
	if found, err := HasCertSHA256InESL(esl, other.SHA256); err != nil || found {
		t.Fatalf("unexpected match for other cert: found=%v err=%v", found, err)
	}
}

func TestGenerateSelfSignedValidationAndProperties(t *testing.T) {
	if _, err := GenerateSelfSigned("", "Org", 10); err == nil {
		t.Fatalf("expected error for empty commonName")
	}
	if _, err := GenerateSelfSigned("   ", "Org", 10); err == nil {
		t.Fatalf("expected error for whitespace commonName")
	}
	if _, err := GenerateSelfSigned(strings.Repeat("a", 129), "Org", 10); err == nil {
		t.Fatalf("expected error for commonName > 128 chars")
	}
	if _, err := GenerateSelfSigned("Valid CA", "Org", -1); err == nil {
		t.Fatalf("expected error for negative validYears")
	}
	if _, err := GenerateSelfSigned("Valid CA", "Org", 31); err == nil {
		t.Fatalf("expected error for validYears > 30")
	}

	// Default validYears (0 -> 10)
	b, err := GenerateSelfSigned("Default Years CA", "OMB Org", 0)
	if err != nil {
		t.Fatalf("GenerateSelfSigned default years: %v", err)
	}
	cert, err := x509.ParseCertificate(b.CertDER)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok || pub.N.BitLen() != 3072 {
		t.Fatalf("expected RSA-3072 public key, got %T (%v)", cert.PublicKey, pub)
	}
	if cert.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageCertSign) != (x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign) {
		t.Fatalf("unexpected KeyUsage: %v", cert.KeyUsage)
	}
	hasCodeSign := false
	for _, eku := range cert.ExtKeyUsage {
		if eku == x509.ExtKeyUsageCodeSigning {
			hasCodeSign = true
		}
	}
	if !hasCodeSign {
		t.Fatalf("expected ExtKeyUsageCodeSigning")
	}
	if len(cert.SubjectKeyId) != 32 {
		t.Fatalf("expected 32-byte SHA-256 SubjectKeyId, got %d", len(cert.SubjectKeyId))
	}
	if cert.NotAfter.Sub(cert.NotBefore) < 9*365*24*time.Hour {
		t.Fatalf("expected ~10 years validity, got %v..%v", cert.NotBefore, cert.NotAfter)
	}

	pemBytes := EncodePEM(b.CertDER)
	blk, _ := pem.Decode(pemBytes)
	if blk == nil || blk.Type != "CERTIFICATE" || !bytes.Equal(blk.Bytes, b.CertDER) {
		t.Fatalf("EncodePEM mismatch")
	}
}

func TestCSRGenerateAndComplete(t *testing.T) {
	csrBundle, err := GenerateCSR("OMB Lab CA", "IT")
	if err != nil {
		t.Fatalf("GenerateCSR: %v", err)
	}
	block, _ := pem.Decode(csrBundle.CSRPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		t.Fatalf("invalid CSR PEM")
	}
	req, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		t.Fatalf("ParseCertificateRequest: %v", err)
	}
	// Sign CSR with a fake corporate CA
	caKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "Corp Root CA"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		IsCA:         true,
		KeyUsage:     x509.KeyUsageCertSign,
	}
	certTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      req.Subject,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	signedDER, err := x509.CreateCertificate(rand.Reader, certTmpl, caTmpl, req.PublicKey, caKey)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	done, err := CompleteCSR(signedDER, csrBundle.KeyPKCS8, csrBundle.OwnerGUID)
	if err != nil {
		t.Fatalf("CompleteCSR: %v", err)
	}
	if done.Issuer != "CN=Corp Root CA" {
		t.Fatalf("issuer = %q", done.Issuer)
	}
	if done.OwnerGUID != csrBundle.OwnerGUID {
		t.Fatalf("ownerGUID = %q, want %q", done.OwnerGUID, csrBundle.OwnerGUID)
	}
	// Also works with PEM-encoded signed certificate
	donePEM, err := CompleteCSR(EncodePEM(signedDER), csrBundle.KeyPKCS8, csrBundle.OwnerGUID)
	if err != nil {
		t.Fatalf("CompleteCSR PEM: %v", err)
	}
	if donePEM.SHA256 != done.SHA256 {
		t.Fatalf("SHA256 mismatch between DER and PEM")
	}
	// Mismatched key must fail
	other, _ := GenerateSelfSigned("Mismatch", "", 5)
	if _, err := CompleteCSR(other.CertDER, csrBundle.KeyPKCS8, csrBundle.OwnerGUID); err == nil {
		t.Fatalf("expected key mismatch error")
	}
}

func TestParseImportedPairFormatsAndRejections(t *testing.T) {
	// Generate RSA-2048 pair
	key2048, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "Imported RSA 2048"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key2048.PublicKey, key2048)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	certPEM := EncodePEM(certDER)

	pkcs1PEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key2048),
	})
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(key2048)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	pkcs8PEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8DER,
	})

	cases := []struct {
		name string
		cert []byte
		key  []byte
	}{
		{"DER+PKCS1-PEM", certDER, pkcs1PEM},
		{"PEM+PKCS1-PEM", certPEM, pkcs1PEM},
		{"DER+PKCS8-PEM", certDER, pkcs8PEM},
		{"PEM+PKCS8-PEM", certPEM, pkcs8PEM},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := ParseImportedPair(tc.cert, tc.key)
			if err != nil {
				t.Fatalf("ParseImportedPair(%s): %v", tc.name, err)
			}
			if b.Subject != "CN=Imported RSA 2048" || len(b.SHA256) != 64 || b.OwnerGUID == "" {
				t.Fatalf("unexpected bundle: %+v", b)
			}
		})
	}

	// Reject RSA < 2048 (1024-bit)
	key1024, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("rsa 1024: %v", err)
	}
	cert1024, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key1024.PublicKey, key1024)
	if err != nil {
		t.Fatalf("CreateCertificate 1024: %v", err)
	}
	key1024PEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key1024),
	})
	if _, err := ParseImportedPair(cert1024, key1024PEM); err == nil {
		t.Fatalf("expected rejection for 1024-bit RSA")
	}

	// Reject ECDSA
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa: %v", err)
	}
	ecCert, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &ecKey.PublicKey, ecKey)
	if err != nil {
		t.Fatalf("ec cert: %v", err)
	}
	ecPKCS8, _ := x509.MarshalPKCS8PrivateKey(ecKey)
	ecKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPKCS8})
	if _, err := ParseImportedPair(ecCert, ecKeyPEM); err == nil {
		t.Fatalf("expected rejection for ECDSA key/cert")
	}

	// Reject Ed25519
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519: %v", err)
	}
	edCert, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, edPub, edPriv)
	if err != nil {
		t.Fatalf("ed cert: %v", err)
	}
	edPKCS8, _ := x509.MarshalPKCS8PrivateKey(edPriv)
	edKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: edPKCS8})
	if _, err := ParseImportedPair(edCert, edKeyPEM); err == nil {
		t.Fatalf("expected rejection for Ed25519 key/cert")
	}

	// Reject mismatched RSA keys
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	otherKeyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(otherKey),
	})
	if _, err := ParseImportedPair(certDER, otherKeyPEM); err == nil {
		t.Fatalf("expected rejection for mismatched RSA key")
	}
}

func TestESLBinaryLayoutAndMultiListParsing(t *testing.T) {
	b1, err := GenerateSelfSigned("Cert One", "Org1", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned 1: %v", err)
	}
	b2, err := GenerateSelfSigned("Cert Two", "Org2", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned 2: %v", err)
	}

	owner := "12345678-9abc-4def-8123-456789abcdef"
	esl1, err := EncodeESL(b1.CertDER, owner)
	if err != nil {
		t.Fatalf("EncodeESL 1: %v", err)
	}

	// Verify exact mixed-endian EFI_CERT_X509_GUID header
	wantX509GUID := []byte{0xa1, 0x59, 0xc0, 0xa5, 0xe4, 0x94, 0xa7, 0x4a, 0x87, 0xb5, 0xab, 0x15, 0x5c, 0x2b, 0xf0, 0x72}
	if !bytes.Equal(esl1[:16], wantX509GUID) {
		t.Fatalf("EFI_CERT_X509_GUID mismatch: got %x, want %x", esl1[:16], wantX509GUID)
	}
	// Verify exact mixed-endian ownerGUID at offset 28..44
	wantOwnerGUID := []byte{
		0x78, 0x56, 0x34, 0x12, // Data1 LE
		0xbc, 0x9a, // Data2 LE
		0xef, 0x4d, // Data3 LE
		0x81, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, // Data4 BE
	}
	if !bytes.Equal(esl1[28:44], wantOwnerGUID) {
		t.Fatalf("ownerGUID mismatch: got %x, want %x", esl1[28:44], wantOwnerGUID)
	}
	// Verify header sizes
	listSize := binary.LittleEndian.Uint32(esl1[16:20])
	sigHeaderSize := binary.LittleEndian.Uint32(esl1[20:24])
	sigSize := binary.LittleEndian.Uint32(esl1[24:28])
	if int(listSize) != len(esl1) || sigHeaderSize != 0 || int(sigSize) != 16+len(b1.CertDER) {
		t.Fatalf("unexpected ESL header sizes: list=%d hdr=%d sig=%d len=%d", listSize, sigHeaderSize, sigSize, len(esl1))
	}

	// Build a fake EFI_CERT_SHA256_GUID list (c1c41626-504c-4092-aca9-41f936934328)
	// with 2 SHA-256 entries (each 16 + 32 = 48 bytes)
	sha256List := make([]byte, 28+2*48)
	copy(sha256List[:16], []byte{0x26, 0x16, 0xc4, 0xc1, 0x4c, 0x50, 0x92, 0x40, 0xac, 0xa9, 0x41, 0xf9, 0x36, 0x93, 0x43, 0x28})
	binary.LittleEndian.PutUint32(sha256List[16:20], uint32(len(sha256List)))
	binary.LittleEndian.PutUint32(sha256List[20:24], 0)
	binary.LittleEndian.PutUint32(sha256List[24:28], 48)

	esl2, err := EncodeESL(b2.CertDER, b2.OwnerGUID)
	if err != nil {
		t.Fatalf("EncodeESL 2: %v", err)
	}

	combined := append(append(append([]byte{}, esl1...), sha256List...), esl2...)
	certs, err := ParseESL(combined)
	if err != nil {
		t.Fatalf("ParseESL combined: %v", err)
	}
	if len(certs) != 2 {
		t.Fatalf("expected 2 certs, got %d", len(certs))
	}
	if found, err := HasCertSHA256InESL(combined, b1.SHA256); err != nil || !found {
		t.Fatalf("expected b1 in combined: found=%v err=%v", found, err)
	}
	if found, err := HasCertSHA256InESL(combined, b2.SHA256); err != nil || !found {
		t.Fatalf("expected b2 in combined: found=%v err=%v", found, err)
	}
}

func TestParseESLRejectsMalformedInputs(t *testing.T) {
	// Empty buffer is valid (0 certs)
	certs, err := ParseESL(nil)
	if err != nil || len(certs) != 0 {
		t.Fatalf("ParseESL(nil): certs=%d err=%v", len(certs), err)
	}

	b, _ := GenerateSelfSigned("Malformed Test", "", 1)
	validESL, _ := EncodeESL(b.CertDER, b.OwnerGUID)

	badInputs := []struct {
		name string
		data []byte
	}{
		{"truncated-header", validESL[:10]},
		{"truncated-body", validESL[:len(validESL)-5]},
		{"zero-list-size", func() []byte {
			buf := append([]byte{}, validESL...)
			binary.LittleEndian.PutUint32(buf[16:20], 0)
			return buf
		}()},
		{"list-size-smaller-than-header", func() []byte {
			buf := append([]byte{}, validESL...)
			binary.LittleEndian.PutUint32(buf[16:20], 20)
			return buf
		}()},
		{"list-size-exceeds-buffer", func() []byte {
			buf := append([]byte{}, validESL...)
			binary.LittleEndian.PutUint32(buf[16:20], uint32(len(buf)+100))
			return buf
		}()},
		{"sig-header-size-overflow", func() []byte {
			buf := append([]byte{}, validESL...)
			binary.LittleEndian.PutUint32(buf[20:24], uint32(len(buf)))
			return buf
		}()},
		{"zero-sig-size", func() []byte {
			buf := append([]byte{}, validESL...)
			binary.LittleEndian.PutUint32(buf[24:28], 0)
			return buf
		}()},
		{"sig-size-too-small-for-guid", func() []byte {
			buf := make([]byte, 28+16)
			copy(buf[:16], validESL[:16])
			binary.LittleEndian.PutUint32(buf[16:20], uint32(len(buf)))
			binary.LittleEndian.PutUint32(buf[20:24], 0)
			binary.LittleEndian.PutUint32(buf[24:28], 16)
			return buf
		}()},
		{"misaligned-sig-size", func() []byte {
			buf := append([]byte{}, validESL...)
			binary.LittleEndian.PutUint32(buf[24:28], uint32(len(b.CertDER)+15))
			return buf
		}()},
		{"corrupt-x509-der", func() []byte {
			buf := append([]byte{}, validESL...)
			for i := 44; i < len(buf); i++ {
				buf[i] = 0xff
			}
			return buf
		}()},
	}

	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseESL(tc.data); err == nil {
				t.Fatalf("ParseESL(%s): expected error, got nil", tc.name)
			}
		})
	}

	// EncodeESL rejects bad GUID or empty cert
	if _, err := EncodeESL(b.CertDER, "not-a-guid"); err == nil {
		t.Fatalf("EncodeESL: expected error for invalid GUID")
	}
	if _, err := EncodeESL(nil, b.OwnerGUID); err == nil {
		t.Fatalf("EncodeESL: expected error for empty certDER")
	}
}
