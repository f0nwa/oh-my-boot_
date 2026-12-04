package ombcli

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/secureboot"
	"omb/internal/setup"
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
		buf[textRawOffset+i] = byte((i*17 + 3) & 0xff)
	}
	return buf
}

func TestSBSignOutputFileAndInPlaceDualSign(t *testing.T) {
	bundle1, err := secureboot.GenerateSelfSigned("OMB CLI Signer 1", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned 1: %v", err)
	}
	bundle2, err := secureboot.GenerateSelfSigned("OMB CLI Signer 2", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned 2: %v", err)
	}

	dir := t.TempDir()
	inPath := filepath.Join(dir, "shim.efi")
	outPath := filepath.Join(dir, "shim-signed.efi")
	pe := buildTestPE64(t)
	if err := os.WriteFile(inPath, pe, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout bytes.Buffer
	app := &App{
		Lang: "en",
		Out:  &stdout,
		Euid: func() int { return 0 },
		LoadActiveSecureBootCert: func(context.Context) (ActiveSecureBootCert, error) {
			keyCopy := append([]byte(nil), bundle1.KeyPKCS8...)
			return ActiveSecureBootCert{
				CertDER:    bundle1.CertDER,
				KeyPKCS8:   keyCopy,
				Subject:    bundle1.Subject,
				CertSHA256: bundle1.SHA256,
			}, nil
		},
	}

	// Sign to separate output path.
	if err := app.SBSign(context.Background(), SBSignOptions{
		InputPath:  inPath,
		OutputPath: outPath,
	}); err != nil {
		t.Fatalf("SBSign -o: %v", err)
	}
	if !strings.Contains(stdout.String(), "Signed file: "+outPath) {
		t.Fatalf("unexpected stdout:\n%s", stdout.String())
	}

	origAfter, err := os.ReadFile(inPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(origAfter, pe) {
		t.Fatal("input file was modified when -o was specified")
	}

	signed1, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	sigs1, err := secureboot.VerifyPESignatures(signed1)
	if err != nil || len(sigs1) != 1 || !sigs1[0].DigestOK || !strings.EqualFold(sigs1[0].CertSHA256, bundle1.SHA256) {
		t.Fatalf("unexpected sigs1: %+v err=%v", sigs1, err)
	}

	// Sign outPath in-place with a second certificate (dual-sign append).
	app.LoadActiveSecureBootCert = func(context.Context) (ActiveSecureBootCert, error) {
		keyCopy := append([]byte(nil), bundle2.KeyPKCS8...)
		return ActiveSecureBootCert{
			CertDER:    bundle2.CertDER,
			KeyPKCS8:   keyCopy,
			Subject:    bundle2.Subject,
			CertSHA256: bundle2.SHA256,
		}, nil
	}
	if err := app.SBSign(context.Background(), SBSignOptions{InputPath: outPath}); err != nil {
		t.Fatalf("SBSign in-place: %v", err)
	}

	signed2, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	sigs2, err := secureboot.VerifyPESignatures(signed2)
	if err != nil || len(sigs2) != 2 {
		t.Fatalf("expected 2 signatures after dual-sign, got %+v err=%v", sigs2, err)
	}
	if !sigs2[0].DigestOK || !sigs2[1].DigestOK {
		t.Fatalf("expected both signatures valid: %+v", sigs2)
	}
}

func TestSBSignErrors(t *testing.T) {
	app := &App{
		Lang: "en",
		Euid: func() int { return 1000 },
	}
	if err := app.SBSign(context.Background(), SBSignOptions{InputPath: "/tmp/a.efi"}); err == nil || !strings.Contains(err.Error(), "root") {
		t.Fatalf("expected root error, got %v", err)
	}

	app.Euid = func() int { return 0 }
	if err := app.SBSign(context.Background(), SBSignOptions{}); err == nil {
		t.Fatal("expected error for empty input path")
	}

	badFile := filepath.Join(t.TempDir(), "not-pe.efi")
	if err := os.WriteFile(badFile, []byte("not a pe binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle, err := secureboot.GenerateSelfSigned("OMB CLI Signer", "OMB", 5)
	if err != nil {
		t.Fatal(err)
	}
	app.LoadActiveSecureBootCert = func(context.Context) (ActiveSecureBootCert, error) {
		return ActiveSecureBootCert{
			CertDER:    bundle.CertDER,
			KeyPKCS8:   append([]byte(nil), bundle.KeyPKCS8...),
			Subject:    bundle.Subject,
			CertSHA256: bundle.SHA256,
		}, nil
	}
	if err := app.SBSign(context.Background(), SBSignOptions{InputPath: badFile}); err == nil {
		t.Fatal("expected error for non-PE file")
	}
}

type mockSBSignRunner struct {
	gotSpec setup.CmdSpec
	bundle  secureboot.CertBundle
}

func (m *mockSBSignRunner) Run(_ context.Context, spec setup.CmdSpec) ([]byte, error) {
	m.gotSpec = spec
	return secureboot.SignPEAppend(spec.Stdin, m.bundle.CertDER, m.bundle.KeyPKCS8)
}

func TestSBSignViaControlCtlRunuser(t *testing.T) {
	bundle, err := secureboot.GenerateSelfSigned("OMB ControlCtl Runner", "OMB", 5)
	if err != nil {
		t.Fatalf("GenerateSelfSigned: %v", err)
	}

	root := t.TempDir()
	envPath := filepath.Join(root, "etc", "omb", "control.env")
	if err := os.MkdirAll(filepath.Dir(envPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envPath, []byte("OMB_CONTROL_DATABASE_URL=\"postgres:///omb_control?user=omb-control\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	pe := buildTestPE64(t)
	inPath := filepath.Join(root, "input.efi")
	outPath := filepath.Join(root, "output.efi")
	if err := os.WriteFile(inPath, pe, 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &mockSBSignRunner{bundle: bundle}
	var stdout bytes.Buffer
	app := &App{
		RootDir: root,
		Lang:    "en",
		Out:     &stdout,
		Euid:    func() int { return 0 },
		Runner:  runner,
	}

	if err := app.SBSign(context.Background(), SBSignOptions{
		InputPath:  inPath,
		OutputPath: outPath,
	}); err != nil {
		t.Fatalf("SBSign via runuser: %v", err)
	}

	if runner.gotSpec.Name != "runuser" {
		t.Fatalf("runner Name = %q, want runuser", runner.gotSpec.Name)
	}
	argsJoined := strings.Join(runner.gotSpec.Args, " ")
	for _, want := range []string{"-u omb-control", "/usr/bin/omb-controlctl", "sb-sign-stdin", "OMB_CONTROL_DATABASE_URL=postgres:///omb_control?user=omb-control", "OMB_SECRETS_KEY=/etc/omb/secrets.key"} {
		if !strings.Contains(argsJoined, want) {
			t.Fatalf("runner Args %q missing %q", argsJoined, want)
		}
	}
	if !bytes.Equal(runner.gotSpec.Stdin, pe) {
		t.Fatal("runner Stdin did not match input PE bytes")
	}

	signed, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	sigs, err := secureboot.VerifyPESignatures(signed)
	if err != nil || len(sigs) != 1 || !sigs[0].DigestOK || !strings.EqualFold(sigs[0].CertSHA256, bundle.SHA256) {
		t.Fatalf("unexpected sigs: %+v err=%v", sigs, err)
	}
	if !strings.Contains(stdout.String(), "Signed file: "+outPath) {
		t.Fatalf("unexpected stdout:\n%s", stdout.String())
	}
}
