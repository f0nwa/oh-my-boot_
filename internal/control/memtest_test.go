package control

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"omb/internal/network"
	"omb/internal/secureboot"
)

func TestValidateMemtestCmdline(t *testing.T) {
	good := map[string]string{
		"":                                    "",
		"   ":                                 "",
		"onepass":                             "onepass",
		"  onepass   nobench  nosmp ":         "onepass nobench nosmp",
		"console=ttyS0,115200 keyboard=legacy": "console=ttyS0,115200 keyboard=legacy",
	}
	for in, want := range good {
		got, err := ValidateMemtestCmdline(in)
		if err != nil {
			t.Fatalf("ValidateMemtestCmdline(%q) unexpected error: %v", in, err)
		}
		if got != want {
			t.Fatalf("ValidateMemtestCmdline(%q) = %q, want %q", in, got, want)
		}
	}
	bad := []string{
		"onepass;reboot",
		"onepass && reboot",
		"onepass || goto local",
		"${net0/mac}",
		"`id`",
		"onepass\nboot",
		"onepass\tquiet",
		"параметр",
		strings.Repeat("a", maxMemtestCmdlineBytes+1),
	}
	for _, in := range bad {
		if _, err := ValidateMemtestCmdline(in); err == nil {
			t.Fatalf("ValidateMemtestCmdline(%q) expected error, got nil", in)
		}
	}
}

func TestValidateInstallationMemtestISO(t *testing.T) {
	profile := BootProfile{
		ID:               55,
		Kind:             BootProfileMemtestISO,
		Title:            "Memtest86+ 7.20",
		MemtestSourceID:  7,
		MemtestStorageID: 1,
		MemtestPath:      "mt86plus_7.20_64.iso",
		MemtestSHA256:    strings.Repeat("a", 64),
		MemtestVersion:   "7.20",
		MemtestState:     "ready",
	}
	okItem := Installation{
		BootProfileID: 55,
		Title:         "Memtest86+ 7.20",
		Folder:        "Tools",
		KernelCmdline: "onepass nobench",
	}
	if err := ValidateInstallation(okItem, profile, nil, nil, nil); err != nil {
		t.Fatalf("valid memtest installation rejected: %v", err)
	}
	badAnswer := okItem
	badAnswer.AnswerID = 1
	if err := ValidateInstallation(badAnswer, profile, nil, nil, nil); err == nil {
		t.Fatalf("expected error when answer_id is set on memtest_iso")
	}
	badCmd := okItem
	badCmd.KernelCmdline = "onepass;reboot"
	if err := ValidateInstallation(badCmd, profile, nil, nil, nil); err == nil {
		t.Fatalf("expected error on invalid cmdline")
	}
}

func TestAfterInstallSyncMarksMemtestAsService(t *testing.T) {
	profiles := []BootProfile{{ID: 55, Kind: BootProfileMemtestISO}}
	installs := []Installation{{
		ID:                 9,
		BootProfileID:      55,
		Title:              "Memtest86+ 7.20",
		AfterInstallServer: AfterInstallOn,
		AfterInstallClient: AfterInstallOn,
	}}
	norm := normalizeInstallationAfterInstall(installs[0], profiles[0], nil)
	if norm.AfterInstallServer != AfterInstallInherit || norm.AfterInstallClient != AfterInstallInherit {
		t.Fatalf("expected memtest after-install overrides normalized to inherit, got %+v", norm)
	}
	pol := buildAfterInstallPolicy(network.Config{}, installs, profiles)
	if !pol.Installations[9].IsService {
		t.Fatalf("expected IsService=true for memtest_iso")
	}
}

func TestPrepareMemtestAssetsForPublishUnsigned(t *testing.T) {
	bin := bytes.Repeat([]byte("M"), 40<<10)
	efi, digest, signed, err := PrepareMemtestAssetsForPublish(bin, nil, nil)
	if err != nil {
		t.Fatalf("PrepareMemtestAssetsForPublish unsigned: %v", err)
	}
	if signed {
		t.Fatalf("expected signed=false when cert is nil")
	}
	if !bytes.Equal(efi, bin) || len(digest) != 64 {
		t.Fatalf("unexpected unsigned output: len=%d digest=%q", len(efi), digest)
	}
}

func makeMinimalPE32PlusForMemtest(t *testing.T, size int) []byte {
	t.Helper()
	buf := make([]byte, size)
	buf[0], buf[1] = 'M', 'Z'
	const peOff = 0x80
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peOff)
	copy(buf[peOff:peOff+4], "PE\x00\x00")
	binary.LittleEndian.PutUint16(buf[peOff+4:peOff+6], 0x8664)  // AMD64
	binary.LittleEndian.PutUint16(buf[peOff+6:peOff+8], 1)       // NumberOfSections
	binary.LittleEndian.PutUint16(buf[peOff+20:peOff+22], 240)   // SizeOfOptionalHeader
	optOff := peOff + 24
	binary.LittleEndian.PutUint16(buf[optOff:optOff+2], 0x20b)   // PE32+
	binary.LittleEndian.PutUint32(buf[optOff+60:optOff+64], 0x200) // SizeOfHeaders
	binary.LittleEndian.PutUint16(buf[optOff+68:optOff+70], 10)  // EFI Application
	binary.LittleEndian.PutUint32(buf[optOff+108:optOff+112], 16) // NumberOfRvaAndSizes
	secOff := optOff + 240
	copy(buf[secOff:secOff+8], ".text\x00\x00\x00")
	binary.LittleEndian.PutUint32(buf[secOff+16:secOff+20], uint32(size-0x200)) // SizeOfRawData
	binary.LittleEndian.PutUint32(buf[secOff+20:secOff+24], 0x200)              // PointerToRawData
	return buf
}

func TestPrepareMemtestAssetsForPublishSigned(t *testing.T) {
	bin := makeMinimalPE32PlusForMemtest(t, 40<<10)
	gen, err := secureboot.GenerateSelfSigned("OMB Test UEFI CA", "OMB", 1)
	if err != nil {
		t.Fatalf("GenerateSelfSignedCert: %v", err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	box, err := NewSecretBox(key)
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	encKey, err := box.Encrypt(secureBootSecretProvider, gen.KeyPKCS8)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cert := &SecureBootCert{
		State:   "active",
		CertDER: gen.CertDER,
		KeyEnc:  encKey,
	}
	efi, digest, signed, err := PrepareMemtestAssetsForPublish(bin, cert, box)
	if err != nil {
		t.Fatalf("PrepareMemtestAssetsForPublish signed: %v", err)
	}
	if !signed {
		t.Fatalf("expected signed=true")
	}
	if len(digest) != 64 {
		t.Fatalf("unexpected digest %q", digest)
	}
	sigs, err := secureboot.VerifyPESignatures(efi)
	if err != nil || len(sigs) == 0 {
		t.Fatalf("VerifyPESignatures failed: sigs=%d err=%v", len(sigs), err)
	}
	if realPath := os.Getenv("OMB_TEST_REAL_MEMTEST"); realPath != "" {
		realBin, rerr := os.ReadFile(realPath)
		if rerr != nil {
			t.Fatalf("read real memtest: %v", rerr)
		}
		realEFI, realDigest, realSigned, serr := PrepareMemtestAssetsForPublish(realBin, cert, box)
		if serr != nil || !realSigned || len(realDigest) != 64 {
			t.Fatalf("real PrepareMemtestAssetsForPublish failed: signed=%v err=%v", realSigned, serr)
		}
		realSigs, verr := secureboot.VerifyPESignatures(realEFI)
		if verr != nil || len(realSigs) == 0 {
			t.Fatalf("real VerifyPESignatures failed: sigs=%d err=%v", len(realSigs), verr)
		}
		t.Logf("real memtest signed OK: %d -> %d bytes, sigs=%d, subject=%s", len(realBin), len(realEFI), len(realSigs), realSigs[0].Subject)
	}
}

func TestBuildMenuFromDraftMemtestISO(t *testing.T) {
	digest := strings.Repeat("b", 64)
	sources := InstallationMenuSources{
		BootProfiles: []BootProfile{{
			ID:               55,
			Kind:             BootProfileMemtestISO,
			Title:            "Memtest86+ 7.20",
			MemtestSourceID:  7,
			MemtestStorageID: 1,
			MemtestPath:      "mt86plus_7.20_64.iso",
			MemtestSHA256:    strings.Repeat("a", 64),
			MemtestVersion:   "7.20",
			MemtestState:     "ready",
		}},
		Installations: []Installation{
			{ID: 101, BootProfileID: 55, Title: "Memtest86+ 7.20", Folder: "Tools"},
			{ID: 102, BootProfileID: 55, Title: "Memtest86+ OnePass", Folder: "Tools", KernelCmdline: "onepass nobench"},
		},
		MemtestAssetDigests: map[int64]string{55: digest},
	}
	draft := MenuDraft{
		Title:        "oh my boot_",
		Label:        "pxe",
		Message:      "Select OS",
		LocalTimeout: 10,
		Items: []MenuDraftItem{
			{InstallationID: 101, Title: "Memtest86+ 7.20", Folder: "Tools"},
			{InstallationID: 102, Title: "Memtest86+ OnePass", Folder: "Tools"},
		},
	}
	scriptBytes, err := BuildMenuFromDraft(draft, "http://192.0.2.10:8080", nil, nil, nil, sources)
	if err != nil {
		t.Fatalf("BuildMenuFromDraft: %v", err)
	}
	script := string(scriptBytes)
	wantSnippets := []string{
		"iseq ${platform} efi && goto install_101_efi || goto install_101_bios",
		"kernel http://192.0.2.10:8080/assets/memtest/7/" + digest + "/memtest64.efi || goto install_101_failed",
		"kernel http://192.0.2.10:8080/assets/memtest/7/" + digest + "/memtest64.bin || goto install_101_failed",
		"kernel http://192.0.2.10:8080/assets/memtest/7/" + digest + "/memtest64.efi onepass nobench || goto install_102_failed",
		"kernel http://192.0.2.10:8080/assets/memtest/7/" + digest + "/memtest64.bin onepass nobench || goto install_102_failed",
	}
	for _, want := range wantSnippets {
		if !strings.Contains(script, want) {
			t.Fatalf("generated menu missing %q\nfull script:\n%s", want, script)
		}
	}
}
