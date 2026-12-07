package secureboot

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	rsaKeyBits          = 3072
	minRSAKeyBits       = 2048
	maxSubjectFieldLen  = 128
	defaultValidYears   = 10
	minValidYears       = 1
	maxValidYears       = 30
	eslHeaderSize       = 28
	efiGUIDSize         = 16
	sha256HexLength     = 64
)

// efiCertX509GUID is EFI_CERT_X509_GUID (a5c059a1-94e4-4aa7-87b5-ab155c2bf072)
// encoded in UEFI mixed-endian GUID layout:
// Data1 (uint32 LE), Data2 (uint16 LE), Data3 (uint16 LE), Data4 ([8]byte BE).
var efiCertX509GUID = [efiGUIDSize]byte{
	0xa1, 0x59, 0xc0, 0xa5,
	0xe4, 0x94,
	0xa7, 0x4a,
	0x87, 0xb5, 0xab, 0x15, 0x5c, 0x2b, 0xf0, 0x72,
}

// CertBundle holds a Secure Boot signing certificate and its RSA private key
// along with parsed metadata.
type CertBundle struct {
	CertDER   []byte
	KeyPKCS8  []byte
	OwnerGUID string
	Subject   string
	Issuer    string
	SHA256    string
	NotBefore time.Time
	NotAfter  time.Time
}

// CSRBundle holds a generated PKCS#10 certificate signing request and its
// corresponding RSA private key.
type CSRBundle struct {
	CSRPEM    []byte
	KeyPKCS8  []byte
	OwnerGUID string
	Subject   string
}

// GenerateSelfSigned generates a new RSA-3072 key pair and a self-signed X.509
// certificate suitable for UEFI Secure Boot db enrollment and PE/COFF signing.
func GenerateSelfSigned(commonName, org string, validYears int) (CertBundle, error) {
	subject, err := buildSubject(commonName, org)
	if err != nil {
		return CertBundle{}, err
	}
	if validYears == 0 {
		validYears = defaultValidYears
	}
	if validYears < minValidYears || validYears > maxValidYears {
		return CertBundle{}, fmt.Errorf("validYears must be between %d and %d, got %d", minValidYears, maxValidYears, validYears)
	}

	key, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return CertBundle{}, fmt.Errorf("generate rsa key: %w", err)
	}
	serial, err := randomSerialNumber()
	if err != nil {
		return CertBundle{}, fmt.Errorf("generate serial number: %w", err)
	}
	ski, err := subjectKeyID(&key.PublicKey)
	if err != nil {
		return CertBundle{}, fmt.Errorf("compute subject key id: %w", err)
	}

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               subject,
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(validYears, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		BasicConstraintsValid: true,
		IsCA:                  true,
		SubjectKeyId:          ski,
		SignatureAlgorithm:    x509.SHA256WithRSA,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return CertBundle{}, fmt.Errorf("create self-signed certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return CertBundle{}, fmt.Errorf("parse generated certificate: %w", err)
	}
	keyPKCS8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return CertBundle{}, fmt.Errorf("marshal pkcs8 private key: %w", err)
	}
	ownerGUID, err := newUUIDv4()
	if err != nil {
		return CertBundle{}, fmt.Errorf("generate owner guid: %w", err)
	}

	return makeCertBundle(cert, keyPKCS8, ownerGUID), nil
}

// GenerateCSR generates a new RSA-3072 key pair and a PEM-encoded PKCS#10 CSR.
func GenerateCSR(commonName, org string) (CSRBundle, error) {
	subject, err := buildSubject(commonName, org)
	if err != nil {
		return CSRBundle{}, err
	}
	key, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return CSRBundle{}, fmt.Errorf("generate rsa key: %w", err)
	}

	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:            subject,
		SignatureAlgorithm: x509.SHA256WithRSA,
	}, key)
	if err != nil {
		return CSRBundle{}, fmt.Errorf("create csr: %w", err)
	}
	keyPKCS8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return CSRBundle{}, fmt.Errorf("marshal pkcs8 private key: %w", err)
	}
	ownerGUID, err := newUUIDv4()
	if err != nil {
		return CSRBundle{}, fmt.Errorf("generate owner guid: %w", err)
	}

	csrPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE REQUEST",
		Bytes: csrDER,
	})
	return CSRBundle{
		CSRPEM:    csrPEM,
		KeyPKCS8:  keyPKCS8,
		OwnerGUID: ownerGUID,
		Subject:   subject.String(),
	}, nil
}

// CompleteCSR validates a signed certificate (DER or PEM) against the CSR's
// private key and returns a ready CertBundle preserving ownerGUID.
func CompleteCSR(certInput []byte, keyPKCS8 []byte, ownerGUID string) (CertBundle, error) {
	guid := strings.ToLower(strings.TrimSpace(ownerGUID))
	if guid == "" {
		var err error
		guid, err = newUUIDv4()
		if err != nil {
			return CertBundle{}, fmt.Errorf("generate owner guid: %w", err)
		}
	} else if _, err := parseUEFIGUID(guid); err != nil {
		return CertBundle{}, fmt.Errorf("invalid owner guid: %w", err)
	}
	return parseAndValidatePair(certInput, keyPKCS8, guid)
}

// ParseImportedPair parses and validates an imported certificate (DER or PEM)
// and RSA private key (PKCS#1 or PKCS#8 PEM/DER), generating a fresh OwnerGUID.
func ParseImportedPair(certInput, keyInput []byte) (CertBundle, error) {
	ownerGUID, err := newUUIDv4()
	if err != nil {
		return CertBundle{}, fmt.Errorf("generate owner guid: %w", err)
	}
	return parseAndValidatePair(certInput, keyInput, ownerGUID)
}

// EncodePEM encodes a DER certificate as a PEM CERTIFICATE block.
func EncodePEM(certDER []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: certDER,
	})
}

// EncodeESL wraps a DER X.509 certificate in a UEFI EFI_SIGNATURE_LIST
// (EFI_CERT_X509_GUID) with the given ownerGUID in UEFI mixed-endian layout.
func EncodeESL(certDER []byte, ownerGUID string) ([]byte, error) {
	if len(certDER) == 0 {
		return nil, errors.New("certificate DER is empty")
	}
	if _, err := x509.ParseCertificate(certDER); err != nil {
		return nil, fmt.Errorf("invalid certificate DER: %w", err)
	}
	ownerBytes, err := parseUEFIGUID(ownerGUID)
	if err != nil {
		return nil, fmt.Errorf("invalid owner guid: %w", err)
	}

	sigSize := uint64(efiGUIDSize) + uint64(len(certDER))
	listSize := uint64(eslHeaderSize) + sigSize
	if listSize > math.MaxUint32 {
		return nil, errors.New("certificate too large for EFI_SIGNATURE_LIST")
	}

	out := make([]byte, listSize)
	copy(out[0:16], efiCertX509GUID[:])
	binary.LittleEndian.PutUint32(out[16:20], uint32(listSize))
	binary.LittleEndian.PutUint32(out[20:24], 0) // SignatureHeaderSize is 0 for X.509
	binary.LittleEndian.PutUint32(out[24:28], uint32(sigSize))
	copy(out[28:44], ownerBytes[:])
	copy(out[44:], certDER)
	return out, nil
}

// ParseESL parses one or more concatenated UEFI EFI_SIGNATURE_LIST structures
// (such as a UEFI db variable payload) and returns all X.509 certificates found
// in EFI_CERT_X509_GUID lists. Lists of other signature types are validated for
// framing and skipped.
func ParseESL(raw []byte) ([]*x509.Certificate, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	var certs []*x509.Certificate
	offset := 0
	for offset < len(raw) {
		rem := uint64(len(raw) - offset)
		if rem < eslHeaderSize {
			return nil, fmt.Errorf("truncated EFI_SIGNATURE_LIST header at offset %d", offset)
		}

		sigType := raw[offset : offset+efiGUIDSize]
		listSize := uint64(binary.LittleEndian.Uint32(raw[offset+16 : offset+20]))
		sigHeaderSize := uint64(binary.LittleEndian.Uint32(raw[offset+20 : offset+24]))
		sigSize := uint64(binary.LittleEndian.Uint32(raw[offset+24 : offset+28]))

		if listSize < eslHeaderSize {
			return nil, fmt.Errorf("invalid SignatureListSize %d at offset %d", listSize, offset)
		}
		if listSize > rem {
			return nil, fmt.Errorf("EFI_SIGNATURE_LIST at offset %d exceeds buffer (%d > %d)", offset, listSize, rem)
		}
		if eslHeaderSize+sigHeaderSize > listSize {
			return nil, fmt.Errorf("SignatureHeaderSize %d exceeds SignatureListSize %d at offset %d", sigHeaderSize, listSize, offset)
		}

		payloadSize := listSize - eslHeaderSize - sigHeaderSize
		if payloadSize > 0 {
			if sigSize == 0 {
				return nil, fmt.Errorf("zero SignatureSize with non-empty payload at offset %d", offset)
			}
			if sigSize < efiGUIDSize {
				return nil, fmt.Errorf("SignatureSize %d smaller than EFI_GUID at offset %d", sigSize, offset)
			}
			if payloadSize%sigSize != 0 {
				return nil, fmt.Errorf("payload size %d is not a multiple of SignatureSize %d at offset %d", payloadSize, sigSize, offset)
			}
		}

		if bytes.Equal(sigType, efiCertX509GUID[:]) {
			if payloadSize > 0 && sigSize <= efiGUIDSize {
				return nil, fmt.Errorf("X.509 SignatureSize %d has no certificate data at offset %d", sigSize, offset)
			}
			pos := uint64(offset) + eslHeaderSize + sigHeaderSize
			end := uint64(offset) + listSize
			for pos < end {
				certDER := raw[pos+efiGUIDSize : pos+sigSize]
				cert, err := x509.ParseCertificate(certDER)
				if err != nil {
					return nil, fmt.Errorf("parse X.509 certificate in ESL at offset %d: %w", pos, err)
				}
				certs = append(certs, cert)
				pos += sigSize
			}
		}

		offset += int(listSize)
	}
	return certs, nil
}

// HasCertSHA256InESL reports whether raw UEFI signature database bytes contain
// an X.509 certificate whose DER SHA-256 matches sha256Hex (case-insensitive).
func HasCertSHA256InESL(raw []byte, sha256Hex string) (bool, error) {
	norm := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(norm) != sha256HexLength {
		return false, fmt.Errorf("invalid sha256 hex length: got %d, want %d", len(norm), sha256HexLength)
	}
	target, err := hex.DecodeString(norm)
	if err != nil {
		return false, fmt.Errorf("invalid sha256 hex: %w", err)
	}

	certs, err := ParseESL(raw)
	if err != nil {
		return false, err
	}
	for _, cert := range certs {
		sum := sha256.Sum256(cert.Raw)
		if bytes.Equal(sum[:], target) {
			return true, nil
		}
	}
	return false, nil
}

func buildSubject(commonName, org string) (pkix.Name, error) {
	cn := strings.TrimSpace(commonName)
	if cn == "" {
		return pkix.Name{}, errors.New("commonName must not be empty")
	}
	if utf8.RuneCountInString(cn) > maxSubjectFieldLen {
		return pkix.Name{}, fmt.Errorf("commonName must be at most %d characters", maxSubjectFieldLen)
	}
	o := strings.TrimSpace(org)
	if utf8.RuneCountInString(o) > maxSubjectFieldLen {
		return pkix.Name{}, fmt.Errorf("organization must be at most %d characters", maxSubjectFieldLen)
	}
	name := pkix.Name{CommonName: cn}
	if o != "" {
		name.Organization = []string{o}
	}
	return name, nil
}

func randomSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, err
	}
	if serial.Sign() <= 0 {
		serial.SetInt64(1)
	}
	return serial, nil
}

func subjectKeyID(pub *rsa.PublicKey) ([]byte, error) {
	spki, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(spki)
	return sum[:], nil
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		binary.BigEndian.Uint32(b[0:4]),
		binary.BigEndian.Uint16(b[4:6]),
		binary.BigEndian.Uint16(b[6:8]),
		binary.BigEndian.Uint16(b[8:10]),
		b[10:16],
	), nil
}

func parseUEFIGUID(s string) ([efiGUIDSize]byte, error) {
	var out [efiGUIDSize]byte
	trimmed := strings.TrimSpace(s)
	if len(trimmed) != 36 || trimmed[8] != '-' || trimmed[13] != '-' || trimmed[18] != '-' || trimmed[23] != '-' {
		return out, fmt.Errorf("malformed UUID %q", s)
	}
	hexStr := trimmed[0:8] + trimmed[9:13] + trimmed[14:18] + trimmed[19:23] + trimmed[24:36]
	raw, err := hex.DecodeString(hexStr)
	if err != nil || len(raw) != efiGUIDSize {
		return out, fmt.Errorf("malformed UUID hex %q", s)
	}
	// Data1 (uint32 LE)
	out[0], out[1], out[2], out[3] = raw[3], raw[2], raw[1], raw[0]
	// Data2 (uint16 LE)
	out[4], out[5] = raw[5], raw[4]
	// Data3 (uint16 LE)
	out[6], out[7] = raw[7], raw[6]
	// Data4 ([8]byte BE)
	copy(out[8:16], raw[8:16])
	return out, nil
}

func parseAndValidatePair(certInput, keyInput []byte, ownerGUID string) (CertBundle, error) {
	cert, err := parseCertificate(certInput)
	if err != nil {
		return CertBundle{}, err
	}
	rsaPub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return CertBundle{}, fmt.Errorf("certificate public key must be RSA, got %T", cert.PublicKey)
	}
	if rsaPub.N.BitLen() < minRSAKeyBits {
		return CertBundle{}, fmt.Errorf("certificate RSA key size %d bits is below minimum %d bits", rsaPub.N.BitLen(), minRSAKeyBits)
	}

	rsaPriv, err := parseRSAPrivateKey(keyInput)
	if err != nil {
		return CertBundle{}, err
	}
	if rsaPriv.N.BitLen() < minRSAKeyBits {
		return CertBundle{}, fmt.Errorf("private RSA key size %d bits is below minimum %d bits", rsaPriv.N.BitLen(), minRSAKeyBits)
	}
	if rsaPub.N.Cmp(rsaPriv.N) != 0 || rsaPub.E != rsaPriv.E {
		return CertBundle{}, errors.New("certificate public key does not match private key")
	}

	keyPKCS8, err := x509.MarshalPKCS8PrivateKey(rsaPriv)
	if err != nil {
		return CertBundle{}, fmt.Errorf("marshal pkcs8 private key: %w", err)
	}
	return makeCertBundle(cert, keyPKCS8, ownerGUID), nil
}

func parseCertificate(input []byte) (*x509.Certificate, error) {
	trimmed := bytes.TrimSpace(input)
	if len(trimmed) == 0 {
		return nil, errors.New("certificate input is empty")
	}
	if bytes.Contains(trimmed, []byte("-----BEGIN ")) {
		rest := trimmed
		for len(rest) > 0 {
			var block *pem.Block
			block, rest = pem.Decode(rest)
			if block == nil {
				break
			}
			if block.Type == "CERTIFICATE" {
				cert, err := x509.ParseCertificate(block.Bytes)
				if err != nil {
					return nil, fmt.Errorf("parse PEM certificate: %w", err)
				}
				return cert, nil
			}
		}
		return nil, errors.New("no CERTIFICATE PEM block found")
	}
	cert, err := x509.ParseCertificate(input)
	if err != nil {
		return nil, fmt.Errorf("parse DER certificate: %w", err)
	}
	return cert, nil
}

func parseRSAPrivateKey(input []byte) (*rsa.PrivateKey, error) {
	trimmed := bytes.TrimSpace(input)
	if len(trimmed) == 0 {
		return nil, errors.New("private key input is empty")
	}
	if bytes.Contains(trimmed, []byte("-----BEGIN ")) {
		block, _ := pem.Decode(trimmed)
		if block == nil {
			return nil, errors.New("invalid private key PEM")
		}
		if strings.Contains(block.Type, "ENCRYPTED") || block.Headers["Proc-Type"] != "" {
			return nil, errors.New("encrypted private keys are not supported")
		}
		switch block.Type {
		case "PRIVATE KEY":
			key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("parse PKCS#8 private key: %w", err)
			}
			rsaKey, ok := key.(*rsa.PrivateKey)
			if !ok {
				return nil, fmt.Errorf("private key must be RSA, got %T", key)
			}
			return rsaKey, nil
		case "RSA PRIVATE KEY":
			rsaKey, err := x509.ParsePKCS1PrivateKey(block.Bytes)
			if err != nil {
				return nil, fmt.Errorf("parse PKCS#1 RSA private key: %w", err)
			}
			return rsaKey, nil
		default:
			return nil, fmt.Errorf("unsupported private key PEM type %q (expected RSA PRIVATE KEY or PRIVATE KEY)", block.Type)
		}
	}

	if key, err := x509.ParsePKCS8PrivateKey(input); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("private key must be RSA, got %T", key)
		}
		return rsaKey, nil
	}
	if rsaKey, err := x509.ParsePKCS1PrivateKey(input); err == nil {
		return rsaKey, nil
	}
	return nil, errors.New("unsupported or invalid RSA private key format")
}

func makeCertBundle(cert *x509.Certificate, keyPKCS8 []byte, ownerGUID string) CertBundle {
	sum := sha256.Sum256(cert.Raw)
	return CertBundle{
		CertDER:   append([]byte(nil), cert.Raw...),
		KeyPKCS8:  append([]byte(nil), keyPKCS8...),
		OwnerGUID: ownerGUID,
		Subject:   cert.Subject.String(),
		Issuer:    cert.Issuer.String(),
		SHA256:    hex.EncodeToString(sum[:]),
		NotBefore: cert.NotBefore,
		NotAfter:  cert.NotAfter,
	}
}
