package ombcli

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

// DefaultReleasePublicKeyPEM is the official oh my boot_ release signing public key
// used to verify SHA256SUMS.sig when no local override exists at /etc/omb/release-public.pem.
const DefaultReleasePublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAucU9rIib4Usfi2lhufuJ
QPxP2QSteK2CFRmcGE3hdyCymPFHVU+xTocb2JB4Beguq7SQkwxpxmZcm6SbilrL
/uEAt31xkc1qRPGQtfg8qizKBLmobz6kWy9UqkG6aU25ler9iKACgw+00eZToDlR
oj7KzRbgzfPSKsqx8569f2M7czygQnDn5TPO3zM7tQYIucbouedhDknCQlvzBBhz
ODkiirWWRBFtnKcB2k+Owg2ZitnLP2jk9CGvzFxHUAHOdTCl/ElxcP4EcpRuvPs6
K51+ujQGR28iocJWKpte3skAbW0ZBHxOTvcySPtsaVQ0cAzQZg83VRamLaNnzVxO
C6NSJBTtw6qGVKfYeGPynh3wUuq28FEMonYbLGsnRoRRVLLZN2iIgB1pO+HXVxNX
C7Yv51F7yh+Idp9/tclZWDerqPysfJbc55O/pe1wjH2oSvUBj8LhLvAcMq+GpBFm
Ljog+cyJ5yDv7tD/V4dMP1WgHf3omswrwV+ANXiilAq7AgMBAAE=
-----END PUBLIC KEY-----
`

// VerifyReleaseSignature verifies a detached cryptographic signature over data
// using a PKIX PEM-encoded RSA, ECDSA, or Ed25519 public key.
// For RSA and ECDSA keys, the signature is verified over SHA-256(data), matching
// `openssl dgst -sha256 -sign`.
func VerifyReleaseSignature(pubKeyPEM, data, sig []byte) error {
	if len(sig) == 0 {
		return errors.New("empty release signature")
	}
	block, _ := pem.Decode(pubKeyPEM)
	if block == nil {
		return errors.New("invalid release public key PEM")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return fmt.Errorf("parse release public key: %w", err)
	}
	switch k := pub.(type) {
	case *rsa.PublicKey:
		sum := sha256.Sum256(data)
		if err := rsa.VerifyPKCS1v15(k, crypto.SHA256, sum[:], sig); err != nil {
			return fmt.Errorf("RSA signature verification failed: %w", err)
		}
		return nil
	case *ecdsa.PublicKey:
		sum := sha256.Sum256(data)
		if !ecdsa.VerifyASN1(k, sum[:], sig) {
			return errors.New("ECDSA signature verification failed")
		}
		return nil
	case ed25519.PublicKey:
		if !ed25519.Verify(k, data, sig) {
			return errors.New("Ed25519 signature verification failed")
		}
		return nil
	default:
		return fmt.Errorf("unsupported release public key type %T", pub)
	}
}

func (a *App) releasePublicKeyPEM() ([]byte, error) {
	for _, rel := range []string{"/etc/omb/release-public.pem", "/usr/share/omb/release-public.pem"} {
		path := a.resolve(rel)
		raw, err := os.ReadFile(path)
		if err == nil && len(raw) > 0 {
			return raw, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read release public key %s: %w", path, err)
		}
	}
	return []byte(DefaultReleasePublicKeyPEM), nil
}
