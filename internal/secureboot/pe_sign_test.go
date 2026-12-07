package secureboot

import (
	"bytes"
	"encoding/asn1"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// buildMinimalPE64 constructs a valid minimal PE32+ (AMD64) binary with:
//   - DOS header ("MZ", e_lfanew = 0x80)
//   - PE\0\0 signature
//   - COFF header (AMD64, 1 section, SizeOfOptionalHeader = 0xF0)
//   - PE32+ OptionalHeader (Magic = 0x20b, SizeOfHeaders = 0x200, 16 DataDirectories)
//   - 1 section (.text at 0x200..0x400)
//   - optional extraTrailing bytes appended after the .text section
func buildMinimalPE64(t *testing.T, extraTrailing []byte) []byte {
	t.Helper()

	const (
		eLFANew              = 0x80
		coffOffset           = eLFANew + 4
		optHeaderOffset      = coffOffset + 20
		sizeOfOptionalHeader = 0xF0 // 112 + 16*8
		sectionTableOffset   = optHeaderOffset + sizeOfOptionalHeader
		sizeOfHeaders        = 0x200
		textRawOffset        = 0x200
		textRawSize          = 0x200
	)

	buf := make([]byte, textRawOffset+textRawSize+len(extraTrailing))

	// DOS header
	buf[0] = 'M'
	buf[1] = 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], eLFANew)

	// PE signature
	copy(buf[eLFANew:eLFANew+4], []byte{'P', 'E', 0, 0})

	// COFF FileHeader
	binary.LittleEndian.PutUint16(buf[coffOffset+0:coffOffset+2], 0x8664)               // Machine: IMAGE_FILE_MACHINE_AMD64
	binary.LittleEndian.PutUint16(buf[coffOffset+2:coffOffset+4], 1)                    // NumberOfSections
	binary.LittleEndian.PutUint16(buf[coffOffset+16:coffOffset+18], sizeOfOptionalHeader) // SizeOfOptionalHeader
	binary.LittleEndian.PutUint16(buf[coffOffset+18:coffOffset+20], 0x0022)             // Characteristics: EXECUTABLE_IMAGE | LARGE_ADDRESS_AWARE

	// PE32+ OptionalHeader
	binary.LittleEndian.PutUint16(buf[optHeaderOffset+0:optHeaderOffset+2], 0x020b)        // Magic: PE32+
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+32:optHeaderOffset+36], 0x1000)      // SectionAlignment
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+36:optHeaderOffset+40], 0x200)       // FileAlignment
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+56:optHeaderOffset+60], 0x2000)      // SizeOfImage
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+60:optHeaderOffset+64], sizeOfHeaders) // SizeOfHeaders
	binary.LittleEndian.PutUint16(buf[optHeaderOffset+68:optHeaderOffset+70], 10)          // Subsystem: EFI_APPLICATION
	binary.LittleEndian.PutUint32(buf[optHeaderOffset+108:optHeaderOffset+112], 16)        // NumberOfRvaAndSizes

	// Section header: .text (40 bytes)
	copy(buf[sectionTableOffset:sectionTableOffset+5], ".text")
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+8:sectionTableOffset+12], textRawSize)   // VirtualSize
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+12:sectionTableOffset+16], 0x1000)       // VirtualAddress
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+16:sectionTableOffset+20], textRawSize)  // SizeOfRawData
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+20:sectionTableOffset+24], textRawOffset) // PointerToRawData
	binary.LittleEndian.PutUint32(buf[sectionTableOffset+36:sectionTableOffset+40], 0x60000020)   // Characteristics: CODE | EXECUTE | READ

	// Deterministic .text payload
	for i := 0; i < textRawSize; i++ {
		buf[textRawOffset+i] = byte((i*31 + 7) & 0xff)
	}

	if len(extraTrailing) > 0 {
		copy(buf[textRawOffset+textRawSize:], extraTrailing)
	}

	return buf
}

func TestSignPEAppendSingleAndMultiSignature(t *testing.T) {
	t.Parallel()

	certA, err := GenerateSelfSigned("OMB Test Signer A", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned A: %v", err)
	}
	certB, err := GenerateSelfSigned("OMB Test Signer B", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned B: %v", err)
	}

	pe := buildMinimalPE64(t, nil)
	wantHash, err := ComputePEAuthenticodeSHA256(pe)
	if err != nil {
		t.Fatalf("ComputePEAuthenticodeSHA256: %v", err)
	}
	wantHashHex := hex.EncodeToString(wantHash)

	// 1. Sign with key A
	signedA, err := SignPEAppend(pe, certA.CertDER, certA.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend A: %v", err)
	}
	sigsA, err := VerifyPESignatures(signedA)
	if err != nil {
		t.Fatalf("VerifyPESignatures after A: %v", err)
	}
	if len(sigsA) != 1 {
		t.Fatalf("expected 1 signature after A, got %d", len(sigsA))
	}
	if !sigsA[0].DigestOK {
		t.Errorf("signature A DigestOK = false, want true")
	}
	if sigsA[0].CertSHA256 != certA.SHA256 {
		t.Errorf("signature A CertSHA256 = %q, want %q", sigsA[0].CertSHA256, certA.SHA256)
	}
	if sigsA[0].Subject != certA.Subject {
		t.Errorf("signature A Subject = %q, want %q", sigsA[0].Subject, certA.Subject)
	}
	if sigsA[0].Issuer != certA.Issuer {
		t.Errorf("signature A Issuer = %q, want %q", sigsA[0].Issuer, certA.Issuer)
	}
	if sigsA[0].DigestHex != wantHashHex {
		t.Errorf("signature A DigestHex = %q, want %q", sigsA[0].DigestHex, wantHashHex)
	}

	// 2. Append signature with key B
	signedAB, err := SignPEAppend(signedA, certB.CertDER, certB.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend B: %v", err)
	}
	sigsAB, err := VerifyPESignatures(signedAB)
	if err != nil {
		t.Fatalf("VerifyPESignatures after AB: %v", err)
	}
	if len(sigsAB) != 2 {
		t.Fatalf("expected 2 signatures after AB, got %d", len(sigsAB))
	}
	if sigsAB[0].CertSHA256 != certA.SHA256 || !sigsAB[0].DigestOK {
		t.Errorf("sig[0] = %+v, want A with DigestOK=true", sigsAB[0])
	}
	if sigsAB[1].CertSHA256 != certB.SHA256 || !sigsAB[1].DigestOK {
		t.Errorf("sig[1] = %+v, want B with DigestOK=true", sigsAB[1])
	}

	// 3. Idempotent re-sign with key B must not duplicate
	signedABB, err := SignPEAppend(signedAB, certB.CertDER, certB.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend B (idempotent): %v", err)
	}
	if !bytes.Equal(signedABB, signedAB) {
		t.Errorf("idempotent SignPEAppend B modified bytes (len %d -> %d)", len(signedAB), len(signedABB))
	}
	sigsABB, err := VerifyPESignatures(signedABB)
	if err != nil {
		t.Fatalf("VerifyPESignatures after ABB: %v", err)
	}
	if len(sigsABB) != 2 {
		t.Fatalf("expected 2 signatures after idempotent B, got %d", len(sigsABB))
	}

	// 4. Idempotent re-sign with key A must not duplicate
	signedABA, err := SignPEAppend(signedAB, certA.CertDER, certA.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend A (idempotent): %v", err)
	}
	if !bytes.Equal(signedABA, signedAB) {
		t.Errorf("idempotent SignPEAppend A modified bytes (len %d -> %d)", len(signedAB), len(signedABA))
	}
}

func TestSignPEAppendPreservesOriginalHash(t *testing.T) {
	t.Parallel()

	certA, err := GenerateSelfSigned("OMB Hash Test A", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned A: %v", err)
	}
	certB, err := GenerateSelfSigned("OMB Hash Test B", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned B: %v", err)
	}

	pe := buildMinimalPE64(t, nil)
	hash0, err := ComputePEAuthenticodeSHA256(pe)
	if err != nil {
		t.Fatalf("ComputePEAuthenticodeSHA256 initial: %v", err)
	}
	if len(hash0) != 32 {
		t.Fatalf("expected 32-byte SHA-256 hash, got %d", len(hash0))
	}

	signed1, err := SignPEAppend(pe, certA.CertDER, certA.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend 1: %v", err)
	}
	hash1, err := ComputePEAuthenticodeSHA256(signed1)
	if err != nil {
		t.Fatalf("ComputePEAuthenticodeSHA256 after 1: %v", err)
	}
	if !bytes.Equal(hash0, hash1) {
		t.Fatalf("hash changed after 1st sign: %x != %x", hash0, hash1)
	}

	signed2, err := SignPEAppend(signed1, certB.CertDER, certB.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend 2: %v", err)
	}
	hash2, err := ComputePEAuthenticodeSHA256(signed2)
	if err != nil {
		t.Fatalf("ComputePEAuthenticodeSHA256 after 2: %v", err)
	}
	if !bytes.Equal(hash0, hash2) {
		t.Fatalf("hash changed after 2nd sign: %x != %x", hash0, hash2)
	}
}

func TestSignPEAppendUnalignedLength(t *testing.T) {
	t.Parallel()

	certA, err := GenerateSelfSigned("OMB Unaligned A", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned A: %v", err)
	}
	certB, err := GenerateSelfSigned("OMB Unaligned B", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned B: %v", err)
	}

	// File length = 0x400 + 3 = 0x403 (not a multiple of 8).
	// SignPEAppend must pad with 5 zero bytes before CertificateTable AND include
	// that padding in the Authenticode hash so verification succeeds.
	pe := buildMinimalPE64(t, []byte{0xDE, 0xAD, 0xBE})
	if len(pe)%8 == 0 {
		t.Fatalf("test setup error: expected unaligned PE length, got %d", len(pe))
	}

	signedA, err := SignPEAppend(pe, certA.CertDER, certA.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend A on unaligned PE: %v", err)
	}
	sigsA, err := VerifyPESignatures(signedA)
	if err != nil {
		t.Fatalf("VerifyPESignatures A on unaligned PE: %v", err)
	}
	if len(sigsA) != 1 || !sigsA[0].DigestOK {
		t.Fatalf("expected 1 valid signature on unaligned PE, got %+v", sigsA)
	}

	hashA, err := ComputePEAuthenticodeSHA256(signedA)
	if err != nil {
		t.Fatalf("ComputePEAuthenticodeSHA256 signedA: %v", err)
	}

	signedAB, err := SignPEAppend(signedA, certB.CertDER, certB.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend B on unaligned PE: %v", err)
	}
	hashAB, err := ComputePEAuthenticodeSHA256(signedAB)
	if err != nil {
		t.Fatalf("ComputePEAuthenticodeSHA256 signedAB: %v", err)
	}
	if !bytes.Equal(hashA, hashAB) {
		t.Fatalf("hash changed between 1st and 2nd sign on unaligned PE: %x != %x", hashA, hashAB)
	}

	sigsAB, err := VerifyPESignatures(signedAB)
	if err != nil {
		t.Fatalf("VerifyPESignatures AB on unaligned PE: %v", err)
	}
	if len(sigsAB) != 2 || !sigsAB[0].DigestOK || !sigsAB[1].DigestOK {
		t.Fatalf("expected 2 valid signatures on unaligned PE, got %+v", sigsAB)
	}
}

func TestVerifyPESignaturesDetectsTampering(t *testing.T) {
	t.Parallel()

	certA, err := GenerateSelfSigned("OMB Tamper Test", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}

	pe := buildMinimalPE64(t, nil)
	signed, err := SignPEAppend(pe, certA.CertDER, certA.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend: %v", err)
	}

	// 1. Tamper with a byte in .text section (breaks peHash)
	tampered := append([]byte(nil), signed...)
	tampered[0x210] ^= 0xff

	sigs, err := VerifyPESignatures(tampered)
	if err != nil {
		t.Fatalf("VerifyPESignatures on tampered PE returned error: %v", err)
	}
	if len(sigs) != 1 {
		t.Fatalf("expected 1 signature, got %d", len(sigs))
	}
	if sigs[0].DigestOK {
		t.Errorf("expected DigestOK=false after .text tampering, got true")
	}

	// 2. Tamper with a byte inside the RSA signature bytes at the end of PKCS#7
	// (peHash still matches, but RSA signature verification must fail).
	tamperedSig := append([]byte(nil), signed...)
	// encryptedDigest is the last field in SignerInfo -> near the end of the PKCS#7 blob.
	tamperedSig[len(tamperedSig)-16] ^= 0xff

	sigs2, err := VerifyPESignatures(tamperedSig)
	if err != nil {
		t.Fatalf("VerifyPESignatures on tampered RSA sig returned error: %v", err)
	}
	if len(sigs2) != 1 {
		t.Fatalf("expected 1 signature, got %d", len(sigs2))
	}
	if sigs2[0].DigestOK {
		t.Errorf("expected DigestOK=false after RSA signature tampering, got true")
	}

	// 3. Verify PE CheckSum was updated and is non-zero.
	const checksumOffset = 0x80 + 4 + 20 + 64
	if binary.LittleEndian.Uint32(signed[checksumOffset:checksumOffset+4]) == 0 {
		t.Errorf("expected non-zero PE CheckSum after SignPEAppend")
	}
}

func TestVerifyPESignaturesUnsignedPE(t *testing.T) {
	t.Parallel()

	pe := buildMinimalPE64(t, nil)
	sigs, err := VerifyPESignatures(pe)
	if err != nil {
		t.Fatalf("VerifyPESignatures on unsigned PE: %v", err)
	}
	if len(sigs) != 0 {
		t.Fatalf("expected 0 signatures on unsigned PE, got %d", len(sigs))
	}
}

func TestSignPEAppendRejectsCorruptedPE(t *testing.T) {
	t.Parallel()

	cert, err := GenerateSelfSigned("OMB Corrupt Test", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("not a PE file at all")},
		{"mz_only", []byte{'M', 'Z', 0, 0}},
		{"bad_pe_sig", func() []byte {
			b := buildMinimalPE64(t, nil)
			b[0x80] = 'X'
			return b
		}()},
		{"pe32_not_pe32plus", func() []byte {
			b := buildMinimalPE64(t, nil)
			binary.LittleEndian.PutUint16(b[0x98:0x9a], 0x010b)
			return b
		}()},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ComputePEAuthenticodeSHA256(tc.data); err == nil {
				t.Errorf("ComputePEAuthenticodeSHA256(%s): expected error, got nil", tc.name)
			}
			if _, err := SignPEAppend(tc.data, cert.CertDER, cert.KeyPKCS8); err == nil {
				t.Errorf("SignPEAppend(%s): expected error, got nil", tc.name)
			}
			if _, err := VerifyPESignatures(tc.data); err == nil {
				t.Errorf("VerifyPESignatures(%s): expected error, got nil", tc.name)
			}
		})
	}
}

func TestSignPEAppendOpenSSLCompat(t *testing.T) {
	t.Parallel()

	opensslPath, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not found in PATH")
	}

	certA, err := GenerateSelfSigned("OMB OpenSSL Compat", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}

	pe := buildMinimalPE64(t, nil)
	signed, err := SignPEAppend(pe, certA.CertDER, certA.KeyPKCS8)
	if err != nil {
		t.Fatalf("SignPEAppend: %v", err)
	}

	// Extract PKCS#7 DER from Security Directory
	const secDirOffset = 0x80 + 4 + 20 + 144
	certOff := binary.LittleEndian.Uint32(signed[secDirOffset : secDirOffset+4])
	certSize := binary.LittleEndian.Uint32(signed[secDirOffset+4 : secDirOffset+8])
	if certOff == 0 || certSize < 8 {
		t.Fatalf("invalid security directory: off=%d size=%d", certOff, certSize)
	}
	pkcs7Bytes := signed[certOff+8 : certOff+certSize]

	// 1. Parse and inspect the PKCS#7 SignedData with OpenSSL pkcs7.
	cmdPrint := exec.Command(opensslPath, "pkcs7", "-inform", "DER", "-print", "-noout")
	cmdPrint.Stdin = bytes.NewReader(pkcs7Bytes)
	outPrint, err := cmdPrint.CombinedOutput()
	if err != nil {
		t.Fatalf("openssl pkcs7 -print failed: %v\noutput: %s", err, string(outPrint))
	}
	if !bytes.Contains(outPrint, []byte("1.3.6.1.4.1.311.2.1.4")) {
		t.Fatalf("openssl pkcs7 output missing spcIndirectDataContext OID:\n%s", string(outPrint))
	}
	if !bytes.Contains(outPrint, []byte("OMB OpenSSL Compat")) {
		t.Fatalf("openssl pkcs7 output missing signer CN:\n%s", string(outPrint))
	}

	// 2. Verify cryptographic PKCS#7 signature (messageDigest + RSA signature)
	// via OpenSSL smime -verify (uses OpenSSL PKCS7_verify, same as OVMF/sbverify).
	// OpenSSL 3.0 and LibreSSL do not strip the outer SEQUENCE tag/length of
	// embedded spcIndirectDataContext in PKCS7_dataInit (fixed in OpenSSL 3.2+),
	// so sbverify and OVMF pass the inner SpcIndirectDataContent octets as
	// detached content. Mirror that here while keeping Certificates and
	// SignerInfos byte-for-byte identical.
	var outer asn1ContentInfo
	if _, err := asn1.Unmarshal(pkcs7Bytes, &outer); err != nil {
		t.Fatalf("unmarshal outer ContentInfo: %v", err)
	}
	var sd asn1SignedDataUnmarshal
	if _, err := asn1.Unmarshal(outer.Content.Bytes, &sd); err != nil {
		t.Fatalf("unmarshal SignedData: %v", err)
	}
	var spcRaw asn1.RawValue
	if _, err := asn1.Unmarshal(sd.ContentInfo.Content.Bytes, &spcRaw); err != nil {
		t.Fatalf("unmarshal SpcIndirectDataContent: %v", err)
	}
	type detachedContentInfo struct {
		ContentType asn1.ObjectIdentifier
	}
	type detachedSignedData struct {
		Version          int
		DigestAlgorithms asn1.RawValue
		ContentInfo      detachedContentInfo
		Certificates     asn1.RawValue `asn1:"tag:0"`
		SignerInfos      asn1.RawValue
	}
	// Re-marshal SignedData with only ContentInfo.Content omitted, preserving
	// DigestAlgorithms, Certificates and SignerInfos verbatim.
	var sdSeq []asn1.RawValue
	rest := outer.Content.Bytes
	var sdOuter asn1.RawValue
	if _, err := asn1.Unmarshal(rest, &sdOuter); err != nil {
		t.Fatalf("unmarshal SignedData sequence: %v", err)
	}
	for b := sdOuter.Bytes; len(b) > 0; {
		var elem asn1.RawValue
		var err error
		b, err = asn1.Unmarshal(b, &elem)
		if err != nil {
			t.Fatalf("unmarshal SignedData element: %v", err)
		}
		sdSeq = append(sdSeq, elem)
	}
	if len(sdSeq) != 5 {
		t.Fatalf("unexpected SignedData elements: got %d, want 5", len(sdSeq))
	}
	detachedSDDER, err := asn1.Marshal(detachedSignedData{
		Version:          sd.Version,
		DigestAlgorithms: sdSeq[1],
		ContentInfo:      detachedContentInfo{ContentType: sd.ContentInfo.ContentType},
		Certificates:     sdSeq[3],
		SignerInfos:      sdSeq[4],
	})
	if err != nil {
		t.Fatalf("marshal detached SignedData: %v", err)
	}
	detachedOuterDER, err := asn1.Marshal(asn1ContentInfo{
		ContentType: outer.ContentType,
		Content: asn1.RawValue{
			Class:      asn1.ClassContextSpecific,
			Tag:        0,
			IsCompound: true,
			Bytes:      detachedSDDER,
		},
	})
	if err != nil {
		t.Fatalf("marshal detached outer ContentInfo: %v", err)
	}
	contentPath := filepath.Join(t.TempDir(), "spc-content.bin")
	if err := os.WriteFile(contentPath, spcRaw.Bytes, 0o600); err != nil {
		t.Fatalf("write spc content: %v", err)
	}
	cmdVerify := exec.Command(opensslPath, "smime", "-verify", "-inform", "DER", "-noverify", "-binary", "-content", contentPath)
	cmdVerify.Stdin = bytes.NewReader(detachedOuterDER)
	outVerify, err := cmdVerify.CombinedOutput()
	if err != nil {
		t.Fatalf("openssl smime -verify failed: %v\noutput: %s", err, string(outVerify))
	}
}
