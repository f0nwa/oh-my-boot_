package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/secureboot"
)

func buildTestPE64(t *testing.T) []byte {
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
		buf[textRawOffset+i] = byte((i*13 + 7) & 0xff)
	}
	return buf
}

func TestSignPEFromStdin(t *testing.T) {
	bundle, err := secureboot.GenerateSelfSigned("OMB ControlCtl Test", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}
	pe := buildTestPE64(t)
	var stdout, stderr bytes.Buffer

	keyBuf := append([]byte(nil), bundle.KeyPKCS8...)
	err = signPEFromStdin(bytes.NewReader(pe), &stdout, &stderr, func() ([]byte, []byte, string, string, error) {
		return bundle.CertDER, keyBuf, bundle.Subject, bundle.SHA256, nil
	})
	if err != nil {
		t.Fatalf("signPEFromStdin: %v", err)
	}

	// Verify key material was cleared.
	for i, b := range keyBuf {
		if b != 0 {
			t.Fatalf("keyBuf[%d] = %d, want 0 (cleared)", i, b)
		}
	}

	// Verify stdout contains valid signed PE.
	sigs, err := secureboot.VerifyPESignatures(stdout.Bytes())
	if err != nil || len(sigs) != 1 || !sigs[0].DigestOK || !strings.EqualFold(sigs[0].CertSHA256, bundle.SHA256) {
		t.Fatalf("unexpected signatures: %+v err=%v", sigs, err)
	}

	// Verify stderr has metadata.
	meta := stderr.String()
	if !strings.Contains(meta, "sha256="+bundle.SHA256) || !strings.Contains(meta, "signatures=1") {
		t.Fatalf("unexpected stderr metadata: %q", meta)
	}
}

func TestSignPEFromStdinRejectsEmptyAndInvalid(t *testing.T) {
	bundle, err := secureboot.GenerateSelfSigned("OMB ControlCtl Test", "OMB", 5)
	if err != nil {
		t.Fatal(err)
	}
	loader := func() ([]byte, []byte, string, string, error) {
		return bundle.CertDER, append([]byte(nil), bundle.KeyPKCS8...), bundle.Subject, bundle.SHA256, nil
	}

	var stdout, stderr bytes.Buffer
	if err := signPEFromStdin(bytes.NewReader(nil), &stdout, &stderr, loader); err == nil {
		t.Fatal("expected error for empty stdin")
	}
	if err := signPEFromStdin(bytes.NewReader([]byte("not a pe")), &stdout, &stderr, loader); err == nil {
		t.Fatal("expected error for invalid PE")
	}
}

func TestResolveSBSignConfigFromEnvFile(t *testing.T) {
	t.Setenv("OMB_CONTROL_DATABASE_URL", "")
	t.Setenv("OMB_CONTROL_DSN", "")
	t.Setenv("OMB_SECRETS_KEY", "")

	envFile := filepath.Join(t.TempDir(), "control.env")
	content := "OMB_CONTROL_DATABASE_URL=\"postgres:///omb_control?user=omb-control\"\nOMB_SECRETS_KEY=/etc/omb/custom.key\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	dsn, keyPath, err := resolveSBSignConfig(envFile)
	if err != nil {
		t.Fatalf("resolveSBSignConfig: %v", err)
	}
	if dsn != "postgres:///omb_control?user=omb-control" {
		t.Fatalf("dsn = %q", dsn)
	}
	if keyPath != "/etc/omb/custom.key" {
		t.Fatalf("keyPath = %q", keyPath)
	}
}
