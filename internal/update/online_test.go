package update

import (
	"archive/tar"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.18", "0.2.18", 0},
		{"0.2.18", "0.2.19", -1},
		{"0.2.19", "0.2.18", 1},
		{"0.2.19~dev.1", "0.2.19", -1},
		{"0.2.19", "0.2.19~dev.1", 1},
		{"0.2.18", "0.2.19~dev.1", -1},
		{"0.2.19~dev.2", "0.2.19~dev.10", -1},
		{"v0.2.18", "0.2.18", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func makeTestKeyPair(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return priv, pubPEM
}

func signTestBytes(t *testing.T, priv *rsa.PrivateKey, data []byte) []byte {
	t.Helper()
	h := sha256.Sum256(data)
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, h[:])
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func setupOnlineFixture(t *testing.T, version, channel, osVer string, pubPEM []byte, baseURL string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	metaPath := filepath.Join(dir, "release.json")
	osPath := filepath.Join(dir, "os-release")
	keyPath := filepath.Join(dir, "release-public.pem")
	chPath := filepath.Join(dir, "CHANNEL")

	meta, _ := json.Marshal(map[string]string{
		"version":     version,
		"channel":     channel,
		"source_repo": "acme/omb",
	})
	if err := os.WriteFile(metaPath, meta, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(osPath, []byte("ID=ubuntu\nVERSION_ID=\""+osVer+"\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pubPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chPath, []byte(channel+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	svcDir := filepath.Join(dir, "state")
	inst := &testInstaller{
		check: func() (Release, error) {
			return Release{Current: version, Target: "0.2.19", Channel: channel}, nil
		},
		apply: func(func(string)) error { return nil },
	}
	svc, err := NewService(svcDir, inst)
	if err != nil {
		t.Fatal(err)
	}
	svc.SetOnlineConfig(OnlineConfig{
		ReleaseInfoPath: metaPath,
		ChannelPath:     chPath,
		OSReleasePath:   osPath,
		PublicKeyPath:   keyPath,
		APIBaseURL:      baseURL,
		DownloadBaseURL: baseURL,
	})
	return svc, svcDir
}

func TestOnlineCheckStates(t *testing.T) {
	_, pubPEM := makeTestKeyPair(t)

	var handler http.HandlerFunc
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler(w, r)
	}))
	defer srv.Close()

	// 1. Stable available
	handler = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/omb/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName:     "v0.2.19",
			HTMLURL:     "https://github.com/acme/omb/releases/tag/v0.2.19",
			PublishedAt: "2026-12-09T18:00:00Z",
			Assets: []githubAsset{
				{Name: "omb-update-0.2.19-ubuntu24.04-amd64.tar.gz", Size: 12345},
			},
		})
	}
	svc, _ := setupOnlineFixture(t, "0.2.18", "stable", "24.04", pubPEM, srv.URL)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, httptest.NewRequest("POST", "/check", nil))
	if rec.Code != 200 {
		t.Fatalf("POST /check: %d %s", rec.Code, rec.Body.String())
	}
	var res OnlineCheckResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.State != "available" || res.Tag != "v0.2.19" || res.AssetSize != 12345 {
		t.Fatalf("unexpected available result: %+v", res)
	}

	// 2. Up to date
	svcUp, _ := setupOnlineFixture(t, "0.2.19", "stable", "24.04", pubPEM, srv.URL)
	rec = httptest.NewRecorder()
	svcUp.ServeHTTP(rec, httptest.NewRequest("POST", "/check", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.State != "up_to_date" {
		t.Fatalf("expected up_to_date, got %+v", res)
	}

	// 3. No asset for Ubuntu 26.04
	svcNoAsset, _ := setupOnlineFixture(t, "0.2.18", "stable", "26.04", pubPEM, srv.URL)
	rec = httptest.NewRecorder()
	svcNoAsset.ServeHTTP(rec, httptest.NewRequest("POST", "/check", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.State != "no_asset" {
		t.Fatalf("expected no_asset, got %+v", res)
	}

	// 4. Dev channel
	handler = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/omb/releases" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode([]githubRelease{
			{TagName: "v0.2.18", Draft: false},
			{
				TagName: "v0.2.19-dev.2",
				Assets:  []githubAsset{{Name: "omb-update-0.2.19-dev.2-ubuntu24.04-amd64.tar.gz", Size: 999}},
			},
		})
	}
	svcDev, _ := setupOnlineFixture(t, "0.2.19~dev.1", "dev", "24.04", pubPEM, srv.URL)
	rec = httptest.NewRecorder()
	svcDev.ServeHTTP(rec, httptest.NewRequest("POST", "/check", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.State != "available" || res.Tag != "v0.2.19-dev.2" || res.TargetVersion != "0.2.19~dev.2" {
		t.Fatalf("unexpected dev result: %+v", res)
	}

	// 5. Unreachable
	handler = func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}
	rec = httptest.NewRecorder()
	svc.ServeHTTP(rec, httptest.NewRequest("POST", "/check", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.State != "unreachable" || res.Error == "" {
		t.Fatalf("expected unreachable, got %+v", res)
	}
}

func TestOnlineFetchSuccessAndVerificationFailures(t *testing.T) {
	priv, pubPEM := makeTestKeyPair(t)
	archive := updateArchive(t, tar.Header{Name: "apt-repo/repo-manifest.json", Mode: 0600, Size: 1})
	sum := sha256.Sum256(archive)
	assetName := "omb-update-0.2.19-ubuntu24.04-amd64.tar.gz"
	sumsContent := []byte(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), assetName))
	sigContent := signTestBytes(t, priv, sumsContent)

	badSig := false
	corruptArchive := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/omb/releases/tags/v0.2.19":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.2.19",
				Assets: []githubAsset{
					{Name: assetName, Size: int64(len(archive))},
					{Name: "SHA256SUMS", Size: int64(len(sumsContent))},
					{Name: "SHA256SUMS.sig", Size: int64(len(sigContent))},
				},
			})
		case "/acme/omb/releases/download/v0.2.19/SHA256SUMS":
			_, _ = w.Write(sumsContent)
		case "/acme/omb/releases/download/v0.2.19/SHA256SUMS.sig":
			if badSig {
				_, _ = w.Write([]byte("not-a-valid-sig"))
				return
			}
			_, _ = w.Write(sigContent)
		case "/acme/omb/releases/download/v0.2.19/" + assetName:
			if corruptArchive {
				_, _ = w.Write([]byte("corrupted"))
				return
			}
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Happy path
	svc, _ := setupOnlineFixture(t, "0.2.18", "stable", "24.04", pubPEM, srv.URL)
	// Channel mismatch rejected synchronously with 400.
	updateRequest(t, svc, "POST", "/fetch", []byte(`{"tag":"v0.2.19-dev.1"}`), 400)

	accepted := updateRequest(t, svc, "POST", "/fetch", []byte(`{"tag":"v0.2.19"}`), 202)
	if accepted.State != "checking" || accepted.Phase != "downloading" {
		t.Fatalf("unexpected accepted status: %+v", accepted)
	}
	ready := awaitState(t, svc, "ready")
	if ready.Release.Target != "0.2.19" || ready.LogBytes == 0 {
		t.Fatalf("unexpected ready status: %+v", ready)
	}

	// 2. Bad signature -> rejected(verification_failed)
	badSig = true
	updateRequest(t, svc, "POST", "/fetch", []byte(`{"tag":"v0.2.19"}`), 202)
	rej := awaitState(t, svc, "rejected")
	if rej.Reason != "verification_failed" {
		t.Fatalf("expected verification_failed on bad sig, got %+v", rej)
	}
	badSig = false

	// 3. Corrupted archive -> rejected(verification_failed)
	corruptArchive = true
	updateRequest(t, svc, "POST", "/fetch", []byte(`{"tag":"v0.2.19"}`), 202)
	rej = awaitState(t, svc, "rejected")
	if rej.Reason != "verification_failed" {
		t.Fatalf("expected verification_failed on SHA mismatch, got %+v", rej)
	}

	// Verify log recorded SHA mismatch
	logRec := httptest.NewRecorder()
	svc.ServeHTTP(logRec, httptest.NewRequest("GET", "/log?offset=0", nil))
	if !bytes.Contains(logRec.Body.Bytes(), []byte("SHA-256 mismatch")) {
		t.Fatalf("expected SHA-256 mismatch in log, got %s", logRec.Body.String())
	}
}
