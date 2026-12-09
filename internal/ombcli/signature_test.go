package ombcli

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"omb/internal/setup"
)

func installTestReleaseKey(t *testing.T, root string) func([]byte) []byte {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	keyPath := filepath.Join(root, "etc", "omb", "release-public.pem")
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o755); err != nil {
		t.Fatalf("mkdir etc/omb: %v", err)
	}
	if err := os.WriteFile(keyPath, pubPEM, 0o644); err != nil {
		t.Fatalf("write release-public.pem: %v", err)
	}
	return func(data []byte) []byte {
		sum := sha256.Sum256(data)
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
		if err != nil {
			t.Fatalf("sign data: %v", err)
		}
		return sig
	}
}

func TestVerifyReleaseSignatureAlgorithmsAndTampering(t *testing.T) {
	data := []byte("abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789  omb_0.2.12_amd64.deb\n")
	tampered := []byte("0000000000000000000000000000000000000000000000000000000000000000  omb_0.2.12_amd64.deb\n")

	// Default embedded public key parses cleanly and rejects bogus signatures.
	if err := VerifyReleaseSignature([]byte(DefaultReleasePublicKeyPEM), data, []byte("not-a-valid-signature")); err == nil {
		t.Fatal("expected embedded key to reject invalid signature")
	}

	// RSA PKCS#1 v1.5 SHA-256.
	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaDER, _ := x509.MarshalPKIXPublicKey(&rsaPriv.PublicKey)
	rsaPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rsaDER})
	sum := sha256.Sum256(data)
	rsaSig, err := rsa.SignPKCS1v15(rand.Reader, rsaPriv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyReleaseSignature(rsaPEM, data, rsaSig); err != nil {
		t.Fatalf("valid RSA signature rejected: %v", err)
	}
	if err := VerifyReleaseSignature(rsaPEM, tampered, rsaSig); err == nil {
		t.Fatal("tampered RSA payload accepted")
	}

	// ECDSA SHA-256.
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, _ := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecDER})
	ecSig, err := ecdsa.SignASN1(rand.Reader, ecPriv, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyReleaseSignature(ecPEM, data, ecSig); err != nil {
		t.Fatalf("valid ECDSA signature rejected: %v", err)
	}
	if err := VerifyReleaseSignature(ecPEM, tampered, ecSig); err == nil {
		t.Fatal("tampered ECDSA payload accepted")
	}

	// Ed25519.
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edDER, _ := x509.MarshalPKIXPublicKey(edPub)
	edPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: edDER})
	edSig := ed25519.Sign(edPriv, data)
	if err := VerifyReleaseSignature(edPEM, data, edSig); err != nil {
		t.Fatalf("valid Ed25519 signature rejected: %v", err)
	}
	if err := VerifyReleaseSignature(edPEM, tampered, edSig); err == nil {
		t.Fatal("tampered Ed25519 payload accepted")
	}
}

func TestUpdateRejectsMissingOrInvalidSHA256SUMSSignature(t *testing.T) {
	debBytes := []byte("valid-deb-bytes")
	debSHA := sha256Hex(debBytes)
	sumsContent := fmt.Sprintf("%s  omb_0.2.12_amd64.deb\n", debSHA)

	for _, tc := range []struct {
		name      string
		sigStatus int
		sigBody   []byte
		wantErr   string
	}{
		{name: "missing signature", sigStatus: http.StatusNotFound, wantErr: "download SHA256SUMS.sig"},
		{name: "invalid signature", sigStatus: http.StatusOK, sigBody: []byte("corrupt-sig"), wantErr: "signature verification failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTestOSRelease(t, root, "ubuntu", "24.04")
			_ = installTestReleaseKey(t, root)
			debRequested := false

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/f0nwa/oh-my-boot_/releases/latest":
					_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": "v0.2.12"})
				case "/f0nwa/oh-my-boot_/releases/download/v0.2.12/SHA256SUMS":
					_, _ = w.Write([]byte(sumsContent))
				case "/f0nwa/oh-my-boot_/releases/download/v0.2.12/SHA256SUMS.sig":
					w.WriteHeader(tc.sigStatus)
					_, _ = w.Write(tc.sigBody)
				case "/f0nwa/oh-my-boot_/releases/download/v0.2.12/omb_0.2.12_amd64.deb":
					debRequested = true
					_, _ = w.Write(debBytes)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			app := &App{
				RootDir:         root,
				APIBaseURL:      srv.URL,
				DownloadBaseURL: srv.URL,
				HTTPClient:      srv.Client(),
				Lang:            "en",
				Out:             &bytes.Buffer{},
				ErrOut:          &bytes.Buffer{},
				Euid: func() int { return 0 },
				Runner: &mockRunner{
					fn: func(_ context.Context, spec setup.CmdSpec) ([]byte, error) {
						if spec.Name == "dpkg" && len(spec.Args) == 1 && spec.Args[0] == "--print-architecture" {
							return []byte("amd64\n"), nil
						}
						return nil, nil
					},
				},
			}
			err := app.Update(context.Background(), UpdateOptions{Channel: "stable", Yes: true})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
			if debRequested {
				t.Fatal("expected .deb download to be skipped when SHA256SUMS.sig fails")
			}
		})
	}
}
