package control

import (
	"fmt"
	"strings"

	"omb/internal/boot"
	"omb/internal/secureboot"
)

const maxMemtestCmdlineBytes = 512

// MemtestSourceRecord holds a stored Memtest86+ ISO source and its extracted
// hybrid x86_64 binary.
type MemtestSourceRecord struct {
	ID            int64
	BootProfileID int64
	StorageID     int64
	Path          string
	BinSHA256     string
	Version       string
	BinaryData    []byte
	State         string
	Error         string
}

// ValidateMemtestCmdline normalizes and validates optional iPXE kernel arguments
// passed to Memtest86+. Rejects non-ASCII, control characters, and any iPXE
// metacharacters to prevent script injection.
func ValidateMemtestCmdline(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	prevSpace := false
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == ' ' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		if ch < 0x21 || ch > 0x7e {
			return "", fmt.Errorf("Параметры запуска Memtest86+ должны содержать только ASCII-символы")
		}
		switch ch {
		case '$', ';', '&', '|', '`', '"', '\'', '\\', '<', '>', '(', ')', '{', '}':
			return "", fmt.Errorf("Недопустимый символ %q в параметрах запуска Memtest86+", string(ch))
		}
		b.WriteByte(ch)
	}
	out := b.String()
	if len(out) > maxMemtestCmdlineBytes {
		return "", fmt.Errorf("Параметры запуска Memtest86+ не должны превышать %d символов", maxMemtestCmdlineBytes)
	}
	return out, nil
}

// PrepareMemtestAssetsForPublish builds the UEFI binary (signed with the active
// OMB UEFI CA if configured, or unsigned otherwise) and returns the combined
// digest used to address /assets/memtest/<source_id>/<digest>/.
func PrepareMemtestAssetsForPublish(bin []byte, cert *SecureBootCert, box *SecretBox) (efi []byte, digest string, signed bool, err error) {
	if len(bin) < boot.MinMemtestAssetBytes || len(bin) > boot.MaxMemtestAssetBytes {
		return nil, "", false, fmt.Errorf("invalid memtest binary size")
	}
	if cert != nil && len(cert.CertDER) > 0 && len(cert.KeyEnc) > 0 {
		if box == nil {
			return nil, "", false, fmt.Errorf("Secure Boot key store is unavailable")
		}
		keyPKCS8, decErr := box.Decrypt(secureBootSecretProvider, cert.KeyEnc)
		if decErr != nil {
			return nil, "", false, fmt.Errorf("decrypt Secure Boot key: %w", decErr)
		}
		signedEFI, signErr := secureboot.SignPEAppend(bin, cert.CertDER, keyPKCS8)
		if signErr != nil {
			return nil, "", false, fmt.Errorf("sign memtest64.efi: %w", signErr)
		}
		return signedEFI, boot.MemtestAssetDigest(bin, signedEFI), true, nil
	}
	efiCopy := append([]byte(nil), bin...)
	return efiCopy, boot.MemtestAssetDigest(bin, efiCopy), false, nil
}

func memtestDefaultTitle(version string) string {
	v := strings.TrimSpace(version)
	if v != "" {
		return "Memtest86+ " + v
	}
	return "Memtest86+"
}
