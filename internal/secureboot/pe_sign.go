package secureboot

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
)

const (
	dosHeaderMinSize   = 64
	dosLFANewOffset    = 0x3c
	coffHeaderSize     = 20
	pe32PlusMagic      = 0x020b
	pe32PlusMinOptSize = 152 // 112 + 5*8 (up to Security Directory entry #4)
	sectionHeaderSize  = 40

	winCertHeaderSize    = 8
	winCertRevision2_0   = 0x0200
	winCertTypePKCSSig   = 0x0002
	winCertAlignBoundary = 8
)

var (
	oidSignedData             = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidSpcIndirectDataContext = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 2, 1, 4}
	oidSpcPeImageData         = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 311, 2, 1, 15}
	oidContentType            = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	oidMessageDigest          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}

	oidSHA1   = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA384 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}

	oidRSAEncryption = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidSHA1WithRSA   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 5}
	oidSHA256WithRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}
	oidSHA384WithRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 12}
	oidSHA512WithRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 13}
)

// PESignatureInfo describes a single Authenticode signature found in a PE32+
// image's Certificate Table along with its verification status.
type PESignatureInfo struct {
	Subject    string
	Issuer     string
	CertSHA256 string
	DigestOK   bool
	DigestHex  string
}

type peSection struct {
	pointerToRawData uint32
	sizeOfRawData    uint32
}

type peLayout struct {
	checksumOffset    int
	secDirEntryOffset int
	certTableOffset   uint32
	certTableSize     uint32
	sizeOfHeaders     uint32
	sections          []peSection
}

func parsePELayout(data []byte) (peLayout, error) {
	if len(data) < dosHeaderMinSize {
		return peLayout{}, errors.New("pe image too short for DOS header")
	}
	if data[0] != 'M' || data[1] != 'Z' {
		return peLayout{}, errors.New("missing MZ DOS signature")
	}

	eLFANew := uint64(binary.LittleEndian.Uint32(data[dosLFANewOffset : dosLFANewOffset+4]))
	if eLFANew+4+coffHeaderSize > uint64(len(data)) {
		return peLayout{}, fmt.Errorf("e_lfanew 0x%x out of bounds for image size %d", eLFANew, len(data))
	}
	if !bytes.Equal(data[eLFANew:eLFANew+4], []byte{'P', 'E', 0, 0}) {
		return peLayout{}, errors.New("missing PE\\0\\0 signature")
	}

	coffOff := eLFANew + 4
	numSections := uint64(binary.LittleEndian.Uint16(data[coffOff+2 : coffOff+4]))
	sizeOfOptHeader := uint64(binary.LittleEndian.Uint16(data[coffOff+16 : coffOff+18]))

	optOff := coffOff + coffHeaderSize
	if sizeOfOptHeader < pe32PlusMinOptSize {
		return peLayout{}, fmt.Errorf("optional header too small (%d < %d)", sizeOfOptHeader, pe32PlusMinOptSize)
	}
	if optOff+sizeOfOptHeader > uint64(len(data)) {
		return peLayout{}, errors.New("optional header exceeds image size")
	}

	magic := binary.LittleEndian.Uint16(data[optOff : optOff+2])
	if magic != pe32PlusMagic {
		return peLayout{}, fmt.Errorf("unsupported PE optional header magic 0x%04x (expected PE32+ 0x%04x)", magic, pe32PlusMagic)
	}

	sizeOfHeaders := binary.LittleEndian.Uint32(data[optOff+60 : optOff+64])
	numRvaAndSizes := binary.LittleEndian.Uint32(data[optOff+108 : optOff+112])
	if numRvaAndSizes < 5 {
		return peLayout{}, fmt.Errorf("NumberOfRvaAndSizes %d too small for Security Directory", numRvaAndSizes)
	}

	checksumOffset := int(optOff + 64)
	secDirEntryOffset := int(optOff + 112 + 4*8)

	certTableOffset := binary.LittleEndian.Uint32(data[secDirEntryOffset : secDirEntryOffset+4])
	certTableSize := binary.LittleEndian.Uint32(data[secDirEntryOffset+4 : secDirEntryOffset+8])

	if (certTableOffset == 0) != (certTableSize == 0) {
		return peLayout{}, fmt.Errorf("inconsistent Security Directory (offset=%d, size=%d)", certTableOffset, certTableSize)
	}
	if certTableOffset != 0 {
		if uint64(certTableOffset) < uint64(sizeOfHeaders) {
			return peLayout{}, fmt.Errorf("Security Directory offset %d inside headers (%d)", certTableOffset, sizeOfHeaders)
		}
		if uint64(certTableOffset)+uint64(certTableSize) > uint64(len(data)) {
			return peLayout{}, fmt.Errorf("Security Directory (%d+%d) exceeds image size %d", certTableOffset, certTableSize, len(data))
		}
	}

	sectionTableOff := optOff + sizeOfOptHeader
	sectionTableEnd := sectionTableOff + numSections*sectionHeaderSize
	if sectionTableEnd > uint64(len(data)) {
		return peLayout{}, errors.New("section table exceeds image size")
	}
	if uint64(sizeOfHeaders) > uint64(len(data)) {
		return peLayout{}, fmt.Errorf("SizeOfHeaders %d exceeds image size %d", sizeOfHeaders, len(data))
	}
	if uint64(sizeOfHeaders) < uint64(secDirEntryOffset+8) || uint64(sizeOfHeaders) < sectionTableEnd {
		return peLayout{}, fmt.Errorf("SizeOfHeaders %d smaller than PE headers and section table (%d)", sizeOfHeaders, sectionTableEnd)
	}

	sections := make([]peSection, 0, numSections)
	for i := uint64(0); i < numSections; i++ {
		off := sectionTableOff + i*sectionHeaderSize
		rawSize := binary.LittleEndian.Uint32(data[off+16 : off+20])
		rawPtr := binary.LittleEndian.Uint32(data[off+20 : off+24])
		if rawSize == 0 {
			continue
		}
		secEnd := uint64(rawPtr) + uint64(rawSize)
		if secEnd > uint64(len(data)) {
			return peLayout{}, fmt.Errorf("section %d raw data (%d+%d) exceeds image size %d", i, rawPtr, rawSize, len(data))
		}
		if certTableOffset != 0 && secEnd > uint64(certTableOffset) {
			return peLayout{}, fmt.Errorf("section %d raw data (%d) overlaps Security Directory (%d)", i, secEnd, certTableOffset)
		}
		sections = append(sections, peSection{
			pointerToRawData: rawPtr,
			sizeOfRawData:    rawSize,
		})
	}

	return peLayout{
		checksumOffset:    checksumOffset,
		secDirEntryOffset: secDirEntryOffset,
		certTableOffset:   certTableOffset,
		certTableSize:     certTableSize,
		sizeOfHeaders:     sizeOfHeaders,
		sections:          sections,
	}, nil
}

// ComputePEAuthenticodeSHA256 computes the Microsoft PE/COFF Authenticode
// SHA-256 image digest of a PE32+ binary, excluding the CheckSum field,
// Security Directory entry, and Certificate Table.
func ComputePEAuthenticodeSHA256(peBytes []byte) ([]byte, error) {
	return computePEAuthenticodeHash(peBytes, crypto.SHA256)
}

func computePEAuthenticodeHash(peBytes []byte, hashAlg crypto.Hash) ([]byte, error) {
	layout, err := parsePELayout(peBytes)
	if err != nil {
		return nil, err
	}

	h := hashAlg.New()

	// 1. Headers excluding CheckSum (4 bytes) and Security Directory entry (8 bytes).
	h.Write(peBytes[0:layout.checksumOffset])
	h.Write(peBytes[layout.checksumOffset+4 : layout.secDirEntryOffset])
	h.Write(peBytes[layout.secDirEntryOffset+8 : layout.sizeOfHeaders])
	sumOfBytesHashed := uint64(layout.sizeOfHeaders)

	// 2. Sections with SizeOfRawData > 0 sorted by PointerToRawData ascending.
	sorted := make([]peSection, len(layout.sections))
	copy(sorted, layout.sections)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].pointerToRawData < sorted[j].pointerToRawData
	})
	for _, sec := range sorted {
		start := uint64(sec.pointerToRawData)
		end := start + uint64(sec.sizeOfRawData)
		h.Write(peBytes[start:end])
		sumOfBytesHashed += uint64(sec.sizeOfRawData)
	}

	// 3. Any extra data between the end of hashed bytes and the Certificate Table
	//    (or EOF if no Certificate Table exists).
	extraEnd := uint64(len(peBytes))
	if layout.certTableOffset != 0 {
		extraEnd = uint64(layout.certTableOffset)
	}
	if extraEnd > sumOfBytesHashed {
		h.Write(peBytes[sumOfBytesHashed:extraEnd])
	}

	return h.Sum(nil), nil
}

// SignPEAppend appends an Authenticode PKCS#7 SignedData WIN_CERTIFICATE entry
// to peBytes without disturbing any existing signatures (preserving multi-signature
// chains such as Microsoft + OMB). If peBytes already carries a valid signature
// from the same certificate (matched by SHA-256 of DER), peBytes is returned
// unchanged (as a copy).
func SignPEAppend(peBytes []byte, certDER []byte, keyPKCS8 []byte) ([]byte, error) {
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, fmt.Errorf("parse signing certificate: %w", err)
	}
	rsaPub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("signing certificate public key must be RSA, got %T", cert.PublicKey)
	}
	rsaKey, err := parseRSAPrivateKey(keyPKCS8)
	if err != nil {
		return nil, fmt.Errorf("parse signing private key: %w", err)
	}
	if rsaPub.N.Cmp(rsaKey.N) != 0 || rsaPub.E != rsaKey.E {
		return nil, errors.New("signing certificate does not match private key")
	}

	layout, err := parsePELayout(peBytes)
	if err != nil {
		return nil, fmt.Errorf("invalid PE image: %w", err)
	}
	if layout.certTableOffset != 0 && uint64(layout.certTableOffset)+uint64(layout.certTableSize) != uint64(len(peBytes)) {
		return nil, errors.New("existing Security Directory does not end at EOF")
	}

	certSum := sha256.Sum256(cert.Raw)
	certSHA256 := hex.EncodeToString(certSum[:])

	// Idempotency: if a valid signature from this exact certificate is already
	// present, return an unmodified copy.
	if layout.certTableOffset != 0 {
		existing, err := VerifyPESignatures(peBytes)
		if err == nil {
			for _, sig := range existing {
				if sig.CertSHA256 == certSHA256 && sig.DigestOK {
					return append([]byte(nil), peBytes...), nil
				}
			}
		}
	}

	out := append([]byte(nil), peBytes...)
	var certTableOffset uint32
	var peHash []byte

	if layout.certTableOffset == 0 {
		// Pad the image to an 8-byte boundary BEFORE computing the Authenticode
		// hash so that this pre-table zero padding is included in ExtraData,
		// matching how UEFI OVMF and sbverify hash the signed image.
		if pad := (winCertAlignBoundary - (len(out) % winCertAlignBoundary)) % winCertAlignBoundary; pad > 0 {
			out = append(out, make([]byte, pad)...)
		}
		if uint64(len(out)) > math.MaxUint32 {
			return nil, errors.New("PE image too large for 32-bit Security Directory offset")
		}
		certTableOffset = uint32(len(out))
		peHash, err = ComputePEAuthenticodeSHA256(out)
		if err != nil {
			return nil, fmt.Errorf("compute PE Authenticode hash: %w", err)
		}
	} else {
		peHash, err = ComputePEAuthenticodeSHA256(out)
		if err != nil {
			return nil, fmt.Errorf("compute PE Authenticode hash: %w", err)
		}
		// Ensure the new WIN_CERTIFICATE starts at an 8-byte aligned offset.
		if pad := (winCertAlignBoundary - (len(out) % winCertAlignBoundary)) % winCertAlignBoundary; pad > 0 {
			out = append(out, make([]byte, pad)...)
		}
		certTableOffset = layout.certTableOffset
	}

	pkcs7DER, err := buildAuthenticodePKCS7(peHash, cert, rsaKey)
	if err != nil {
		return nil, fmt.Errorf("build Authenticode PKCS#7: %w", err)
	}

	entryTotal := (winCertHeaderSize + len(pkcs7DER) + winCertAlignBoundary - 1) &^ (winCertAlignBoundary - 1)
	if uint64(len(out))+uint64(entryTotal) > math.MaxUint32 {
		return nil, errors.New("signed PE image exceeds 32-bit size limit")
	}

	winCert := make([]byte, entryTotal)
	binary.LittleEndian.PutUint32(winCert[0:4], uint32(entryTotal))
	binary.LittleEndian.PutUint16(winCert[4:6], winCertRevision2_0)
	binary.LittleEndian.PutUint16(winCert[6:8], winCertTypePKCSSig)
	copy(winCert[winCertHeaderSize:], pkcs7DER)

	out = append(out, winCert...)

	newCertTableSize := uint32(len(out)) - certTableOffset
	binary.LittleEndian.PutUint32(out[layout.secDirEntryOffset:layout.secDirEntryOffset+4], certTableOffset)
	binary.LittleEndian.PutUint32(out[layout.secDirEntryOffset+4:layout.secDirEntryOffset+8], newCertTableSize)

	// Recompute PE CheckSum.
	binary.LittleEndian.PutUint32(out[layout.checksumOffset:layout.checksumOffset+4], 0)
	checksum := computePEChecksum(out)
	binary.LittleEndian.PutUint32(out[layout.checksumOffset:layout.checksumOffset+4], checksum)

	return out, nil
}

// VerifyPESignatures parses every PKCS#7 WIN_CERTIFICATE entry in the PE32+
// Certificate Table and verifies both the Authenticode PE image digest and the
// cryptographic RSA signature of each SignerInfo.
func VerifyPESignatures(peBytes []byte) ([]PESignatureInfo, error) {
	layout, err := parsePELayout(peBytes)
	if err != nil {
		return nil, err
	}
	if layout.certTableOffset == 0 || layout.certTableSize == 0 {
		return nil, nil
	}

	hashCache := make(map[crypto.Hash][]byte)
	getPEHash := func(alg crypto.Hash) ([]byte, error) {
		if h, ok := hashCache[alg]; ok {
			return h, nil
		}
		h, err := computePEAuthenticodeHash(peBytes, alg)
		if err != nil {
			return nil, err
		}
		hashCache[alg] = h
		return h, nil
	}

	var results []PESignatureInfo
	off := int(layout.certTableOffset)
	end := off + int(layout.certTableSize)

	for off < end {
		if end-off < winCertHeaderSize {
			return nil, fmt.Errorf("truncated WIN_CERTIFICATE header at offset %d", off)
		}
		dwLength := binary.LittleEndian.Uint32(peBytes[off : off+4])
		wRevision := binary.LittleEndian.Uint16(peBytes[off+4 : off+6])
		wCertType := binary.LittleEndian.Uint16(peBytes[off+6 : off+8])
		if dwLength < winCertHeaderSize || uint64(off)+uint64(dwLength) > uint64(end) {
			return nil, fmt.Errorf("invalid WIN_CERTIFICATE dwLength %d at offset %d", dwLength, off)
		}

		if wRevision == winCertRevision2_0 && wCertType == winCertTypePKCSSig {
			pkcs7Bytes := peBytes[off+winCertHeaderSize : off+int(dwLength)]
			sigs, err := verifyAuthenticodePKCS7(pkcs7Bytes, getPEHash)
			if err != nil {
				return nil, fmt.Errorf("verify WIN_CERTIFICATE at offset %d: %w", off, err)
			}
			results = append(results, sigs...)
		}

		step := (int(dwLength) + winCertAlignBoundary - 1) &^ (winCertAlignBoundary - 1)
		if step <= 0 {
			return nil, fmt.Errorf("invalid WIN_CERTIFICATE step at offset %d", off)
		}
		off += step
	}

	return results, nil
}

// --- ASN.1 structures for PKCS#7 SignedData / Authenticode ---

type asn1ContentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue `asn1:"explicit,tag:0"`
}

type asn1SignedDataMarshal struct {
	Version          int
	DigestAlgorithms []pkix.AlgorithmIdentifier `asn1:"set"`
	ContentInfo      asn1ContentInfo
	Certificates     asn1.RawValue           `asn1:"tag:0"`
	SignerInfos      []asn1SignerInfoMarshal `asn1:"set"`
}

type asn1SignedDataUnmarshal struct {
	Version          int
	DigestAlgorithms []pkix.AlgorithmIdentifier `asn1:"set"`
	ContentInfo      asn1ContentInfo
	Certificates     asn1.RawValue             `asn1:"optional,tag:0"`
	CRLs             asn1.RawValue             `asn1:"optional,tag:1"`
	SignerInfos      []asn1SignerInfoUnmarshal `asn1:"set"`
}

type asn1IssuerAndSerial struct {
	Issuer       asn1.RawValue
	SerialNumber *big.Int
}

type asn1SignerInfoMarshal struct {
	Version                   int
	IssuerAndSerialNumber     asn1IssuerAndSerial
	DigestAlgorithm           pkix.AlgorithmIdentifier
	AuthenticatedAttributes   asn1.RawValue `asn1:"tag:0"`
	DigestEncryptionAlgorithm pkix.AlgorithmIdentifier
	EncryptedDigest           []byte
}

type asn1SignerInfoUnmarshal struct {
	Version                   int
	IssuerAndSerialNumber     asn1IssuerAndSerial
	DigestAlgorithm           pkix.AlgorithmIdentifier
	AuthenticatedAttributes   asn1.RawValue `asn1:"optional,tag:0"`
	DigestEncryptionAlgorithm pkix.AlgorithmIdentifier
	EncryptedDigest           []byte
	UnauthenticatedAttributes asn1.RawValue `asn1:"optional,tag:1"`
}

type asn1SpcIndirectDataContent struct {
	Data          asn1SpcAttributeTypeAndOptionalValue
	MessageDigest asn1DigestInfo
}

type asn1SpcAttributeTypeAndOptionalValue struct {
	Type  asn1.ObjectIdentifier
	Value asn1.RawValue `asn1:"optional"`
}

type asn1SpcPeImageData struct {
	Flags asn1.BitString
	File  asn1.RawValue `asn1:"optional"`
}

type asn1DigestInfo struct {
	DigestAlgorithm pkix.AlgorithmIdentifier
	Digest          []byte
}

type asn1Attribute struct {
	Type   asn1.ObjectIdentifier
	Values asn1.RawValue `asn1:"set"`
}

func buildAuthenticodePKCS7(peHash []byte, cert *x509.Certificate, rsaKey *rsa.PrivateKey) ([]byte, error) {
	sha256Alg := pkix.AlgorithmIdentifier{
		Algorithm:  oidSHA256,
		Parameters: asn1.NullRawValue,
	}
	rsaAlg := pkix.AlgorithmIdentifier{
		Algorithm:  oidRSAEncryption,
		Parameters: asn1.NullRawValue,
	}

	// SpcPeImageData { flags: BIT STRING (0 bits), file: [0] EXPLICIT [2] IMPLICIT "" }
	spcPeImageDataDER, err := asn1.Marshal(asn1SpcPeImageData{
		Flags: asn1.BitString{Bytes: []byte{}, BitLength: 0},
		File: asn1.RawValue{
			Class:      asn1.ClassContextSpecific,
			Tag:        0,
			IsCompound: true,
			Bytes:      []byte{0x82, 0x00},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal SpcPeImageData: %w", err)
	}
	var spcPeImageDataRaw asn1.RawValue
	if _, err := asn1.Unmarshal(spcPeImageDataDER, &spcPeImageDataRaw); err != nil {
		return nil, fmt.Errorf("unmarshal SpcPeImageData raw: %w", err)
	}

	spcIndirect := asn1SpcIndirectDataContent{
		Data: asn1SpcAttributeTypeAndOptionalValue{
			Type:  oidSpcPeImageData,
			Value: spcPeImageDataRaw,
		},
		MessageDigest: asn1DigestInfo{
			DigestAlgorithm: sha256Alg,
			Digest:          peHash,
		},
	}
	spcDER, err := asn1.Marshal(spcIndirect)
	if err != nil {
		return nil, fmt.Errorf("marshal SpcIndirectDataContent: %w", err)
	}

	// Extract the inner content octets of SpcIndirectDataContent (excluding outer
	// SEQUENCE tag and length) for the PKCS#7 messageDigest attribute, matching
	// RFC 2315 / Authenticode / OpenSSL PKCS7_verify / EDK2 OVMF.
	var spcRaw asn1.RawValue
	if _, err := asn1.Unmarshal(spcDER, &spcRaw); err != nil {
		return nil, fmt.Errorf("unmarshal SpcIndirectDataContent raw: %w", err)
	}
	contentDigest := sha256.Sum256(spcRaw.Bytes)

	// Build authenticatedAttributes (SET OF Attribute sorted by DER bytes).
	ctAttrDER, err := marshalSingleValueAttr(oidContentType, oidSpcIndirectDataContext)
	if err != nil {
		return nil, fmt.Errorf("marshal contentType attribute: %w", err)
	}
	mdAttrDER, err := marshalSingleValueAttr(oidMessageDigest, contentDigest[:])
	if err != nil {
		return nil, fmt.Errorf("marshal messageDigest attribute: %w", err)
	}
	attrs := [][]byte{ctAttrDER, mdAttrDER}
	sort.Slice(attrs, func(i, j int) bool {
		return bytes.Compare(attrs[i], attrs[j]) < 0
	})
	attrsBody := bytes.Join(attrs, nil)

	// Sign DER encoding of SET OF Attribute (tag 0x31).
	setForSigning, err := asn1.Marshal(asn1.RawValue{
		Class:      asn1.ClassUniversal,
		Tag:        asn1.TagSet,
		IsCompound: true,
		Bytes:      attrsBody,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal authenticatedAttributes SET: %w", err)
	}
	attrHash := sha256.Sum256(setForSigning)
	sigBytes, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, attrHash[:])
	if err != nil {
		return nil, fmt.Errorf("rsa sign authenticatedAttributes: %w", err)
	}

	var issuerRaw asn1.RawValue
	if _, err := asn1.Unmarshal(cert.RawIssuer, &issuerRaw); err != nil {
		return nil, fmt.Errorf("unmarshal certificate RawIssuer: %w", err)
	}

	signerInfo := asn1SignerInfoMarshal{
		Version: 1,
		IssuerAndSerialNumber: asn1IssuerAndSerial{
			Issuer:       issuerRaw,
			SerialNumber: cert.SerialNumber,
		},
		DigestAlgorithm: sha256Alg,
		AuthenticatedAttributes: asn1.RawValue{
			Class:      asn1.ClassContextSpecific,
			Tag:        0,
			IsCompound: true,
			Bytes:      attrsBody,
		},
		DigestEncryptionAlgorithm: rsaAlg,
		EncryptedDigest:           sigBytes,
	}

	signedData := asn1SignedDataMarshal{
		Version:          1,
		DigestAlgorithms: []pkix.AlgorithmIdentifier{sha256Alg},
		ContentInfo: asn1ContentInfo{
			ContentType: oidSpcIndirectDataContext,
			Content: asn1.RawValue{
				Class:      asn1.ClassContextSpecific,
				Tag:        0,
				IsCompound: true,
				Bytes:      spcDER,
			},
		},
		Certificates: asn1.RawValue{
			Class:      asn1.ClassContextSpecific,
			Tag:        0,
			IsCompound: true,
			Bytes:      cert.Raw,
		},
		SignerInfos: []asn1SignerInfoMarshal{signerInfo},
	}

	signedDataDER, err := asn1.Marshal(signedData)
	if err != nil {
		return nil, fmt.Errorf("marshal SignedData: %w", err)
	}

	outer := asn1ContentInfo{
		ContentType: oidSignedData,
		Content: asn1.RawValue{
			Class:      asn1.ClassContextSpecific,
			Tag:        0,
			IsCompound: true,
			Bytes:      signedDataDER,
		},
	}
	return asn1.Marshal(outer)
}

func marshalSingleValueAttr(oid asn1.ObjectIdentifier, value any) ([]byte, error) {
	valDER, err := asn1.Marshal(value)
	if err != nil {
		return nil, err
	}
	return asn1.Marshal(asn1Attribute{
		Type: oid,
		Values: asn1.RawValue{
			Class:      asn1.ClassUniversal,
			Tag:        asn1.TagSet,
			IsCompound: true,
			Bytes:      valDER,
		},
	})
}

func verifyAuthenticodePKCS7(pkcs7Bytes []byte, getPEHash func(crypto.Hash) ([]byte, error)) ([]PESignatureInfo, error) {
	var outer asn1ContentInfo
	if _, err := asn1.Unmarshal(pkcs7Bytes, &outer); err != nil {
		return nil, fmt.Errorf("unmarshal PKCS#7 ContentInfo: %w", err)
	}
	if !outer.ContentType.Equal(oidSignedData) {
		return nil, fmt.Errorf("unexpected PKCS#7 contentType %s", outer.ContentType)
	}

	var sd asn1SignedDataUnmarshal
	if _, err := asn1.Unmarshal(outer.Content.Bytes, &sd); err != nil {
		return nil, fmt.Errorf("unmarshal PKCS#7 SignedData: %w", err)
	}
	if !sd.ContentInfo.ContentType.Equal(oidSpcIndirectDataContext) {
		return nil, fmt.Errorf("unexpected SignedData contentType %s", sd.ContentInfo.ContentType)
	}

	// Parse SpcIndirectDataContent and capture its inner content bytes
	// (excluding outer SEQUENCE tag and length, which PKCS#7 messageDigest hashes).
	var spcRaw asn1.RawValue
	if _, err := asn1.Unmarshal(sd.ContentInfo.Content.Bytes, &spcRaw); err != nil {
		return nil, fmt.Errorf("unmarshal SpcIndirectDataContent raw: %w", err)
	}
	var spc asn1SpcIndirectDataContent
	if _, err := asn1.Unmarshal(spcRaw.FullBytes, &spc); err != nil {
		return nil, fmt.Errorf("unmarshal SpcIndirectDataContent: %w", err)
	}
	spcContentBytes := spcRaw.Bytes

	// Verify PE Authenticode digest against SpcIndirectDataContent.MessageDigest.
	spcHashAlg, spcAlgOK := oidToHash(spc.MessageDigest.DigestAlgorithm.Algorithm)
	peDigestOK := false
	if spcAlgOK {
		computedPEHash, err := getPEHash(spcHashAlg)
		if err == nil && bytes.Equal(computedPEHash, spc.MessageDigest.Digest) {
			peDigestOK = true
		}
	}
	digestHex := hex.EncodeToString(spc.MessageDigest.Digest)

	// Parse all X.509 certificates embedded in SignedData.Certificates.
	var certs []*x509.Certificate
	rest := sd.Certificates.Bytes
	for len(rest) > 0 {
		var rawCert asn1.RawValue
		var err error
		rest, err = asn1.Unmarshal(rest, &rawCert)
		if err != nil {
			return nil, fmt.Errorf("unmarshal embedded certificate: %w", err)
		}
		cert, err := x509.ParseCertificate(rawCert.FullBytes)
		if err != nil {
			return nil, fmt.Errorf("parse embedded X.509 certificate: %w", err)
		}
		certs = append(certs, cert)
	}

	if len(sd.SignerInfos) == 0 {
		return nil, errors.New("PKCS#7 SignedData has no SignerInfos")
	}

	infos := make([]PESignatureInfo, 0, len(sd.SignerInfos))
	for _, si := range sd.SignerInfos {
		signerCert := findSignerCert(certs, si.IssuerAndSerialNumber)
		info := PESignatureInfo{
			DigestHex: digestHex,
		}
		if signerCert != nil {
			sum := sha256.Sum256(signerCert.Raw)
			info.Subject = signerCert.Subject.String()
			info.Issuer = signerCert.Issuer.String()
			info.CertSHA256 = hex.EncodeToString(sum[:])
			if peDigestOK && verifySignerInfo(si, signerCert, spcContentBytes) {
				info.DigestOK = true
			}
		}
		infos = append(infos, info)
	}

	return infos, nil
}

func findSignerCert(certs []*x509.Certificate, id asn1IssuerAndSerial) *x509.Certificate {
	if id.SerialNumber == nil {
		return nil
	}
	for _, c := range certs {
		if c.SerialNumber.Cmp(id.SerialNumber) == 0 && bytes.Equal(c.RawIssuer, id.Issuer.FullBytes) {
			return c
		}
	}
	return nil
}

func verifySignerInfo(si asn1SignerInfoUnmarshal, cert *x509.Certificate, spcContentBytes []byte) bool {
	rsaPub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return false
	}
	if !isRSASignatureOID(si.DigestEncryptionAlgorithm.Algorithm) {
		return false
	}
	hashAlg, ok := oidToHash(si.DigestAlgorithm.Algorithm)
	if !ok {
		return false
	}

	contentHasher := hashAlg.New()
	contentHasher.Write(spcContentBytes)
	expectedContentDigest := contentHasher.Sum(nil)

	if len(si.AuthenticatedAttributes.FullBytes) > 0 {
		// Parse attributes and validate contentType (if present) and messageDigest (required).
		rest := si.AuthenticatedAttributes.Bytes
		var gotMessageDigest []byte
		hasMessageDigest := false
		for len(rest) > 0 {
			var attr asn1Attribute
			var err error
			rest, err = asn1.Unmarshal(rest, &attr)
			if err != nil {
				return false
			}
			switch {
			case attr.Type.Equal(oidContentType):
				var ct asn1.ObjectIdentifier
				if _, err := asn1.Unmarshal(attr.Values.Bytes, &ct); err != nil {
					return false
				}
				if !ct.Equal(oidSpcIndirectDataContext) {
					return false
				}
			case attr.Type.Equal(oidMessageDigest):
				var md []byte
				if _, err := asn1.Unmarshal(attr.Values.Bytes, &md); err != nil {
					return false
				}
				gotMessageDigest = md
				hasMessageDigest = true
			}
		}
		if !hasMessageDigest || !bytes.Equal(gotMessageDigest, expectedContentDigest) {
			return false
		}

		// Re-tag authenticatedAttributes from [0] IMPLICIT (0xA0) to SET (0x31)
		// without altering the inner bytes, then hash and verify RSA signature.
		setEncoded, err := asn1.Marshal(asn1.RawValue{
			Class:      asn1.ClassUniversal,
			Tag:        asn1.TagSet,
			IsCompound: true,
			Bytes:      si.AuthenticatedAttributes.Bytes,
		})
		if err != nil {
			return false
		}
		attrHasher := hashAlg.New()
		attrHasher.Write(setEncoded)
		attrDigest := attrHasher.Sum(nil)
		return rsa.VerifyPKCS1v15(rsaPub, hashAlg, attrDigest, si.EncryptedDigest) == nil
	}

	// Direct signature over content digest (no authenticatedAttributes).
	return rsa.VerifyPKCS1v15(rsaPub, hashAlg, expectedContentDigest, si.EncryptedDigest) == nil
}

func oidToHash(oid asn1.ObjectIdentifier) (crypto.Hash, bool) {
	switch {
	case oid.Equal(oidSHA256):
		return crypto.SHA256, true
	case oid.Equal(oidSHA384):
		return crypto.SHA384, true
	case oid.Equal(oidSHA512):
		return crypto.SHA512, true
	case oid.Equal(oidSHA1):
		return crypto.SHA1, true
	default:
		return 0, false
	}
}

func isRSASignatureOID(oid asn1.ObjectIdentifier) bool {
	return oid.Equal(oidRSAEncryption) ||
		oid.Equal(oidSHA256WithRSA) ||
		oid.Equal(oidSHA384WithRSA) ||
		oid.Equal(oidSHA512WithRSA) ||
		oid.Equal(oidSHA1WithRSA)
}

func computePEChecksum(data []byte) uint32 {
	var sum uint64
	n := len(data)
	for i := 0; i < n; i += 2 {
		var word uint16
		if i+1 < n {
			word = binary.LittleEndian.Uint16(data[i : i+2])
		} else {
			word = uint16(data[i])
		}
		sum += uint64(word)
		sum = (sum & 0xffff) + (sum >> 16)
	}
	sum = (sum & 0xffff) + (sum >> 16)
	return uint32(sum + uint64(n))
}
