package boot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTestHandler builds a boot HTTP handler allowing the standard test PXE subnet 10.30.0.0/24.
func newTestHandler(t *testing.T, assetDir string, menu []byte, record func(Event)) http.Handler {
	t.Helper()
	p, err := NewPublisher(filepath.Join(assetDir, ".legacy-menu-snapshot"), menu)
	if err != nil {
		t.Fatal(err)
	}
	p.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	h, err := NewDynamicHandler(assetDir, p, record)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestHandlerServesMenuAndAssetRange(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ipxe.efi"), []byte("abcdefgh"), 0o644); err != nil {
		t.Fatal(err)
	}
	var events []Event
	h, err := NewHandler(dir, []byte("#!ipxe\necho ready\n"), func(event Event) { events = append(events, event) })
	if err != nil {
		t.Fatal(err)
	}

	menu := httptest.NewRecorder()
	h.ServeHTTP(menu, httptest.NewRequest(http.MethodGet, "/boot/menu.ipxe", nil))
	if menu.Code != http.StatusOK || menu.Body.String() != "#!ipxe\necho ready\n" {
		t.Fatalf("unexpected menu response: %d %q", menu.Code, menu.Body.String())
	}
	if ct := menu.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("wrong menu content type: %q", ct)
	}

	asset := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/assets/ipxe.efi", nil)
	req.Header.Set("Range", "bytes=0-3")
	h.ServeHTTP(asset, req)
	if asset.Code != http.StatusPartialContent || asset.Body.String() != "abcd" {
		t.Fatalf("unexpected range response: %d %q", asset.Code, asset.Body.String())
	}
	if len(events) != 2 || events[0].Kind != "menu" || events[1].Kind != "asset" {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestHandlerKeepsAssetsInsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("private"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)
	for _, path := range []string{"/assets/../secret", "/assets/linked"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if strings.Contains(res.Body.String(), "private") {
			t.Fatalf("asset route exposed file outside root via %q", path)
		}
	}
}

func TestWinPEStartupAssetIsOnlyServedToPXESubnet(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "windows-profiles", "1"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "windows-profiles", "1", "omb-setup.cmd"), []byte("limited-secret"), 0644); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)
	for _, tc := range []struct {
		remote string
		status int
	}{
		{"10.30.0.7:12345", http.StatusOK},
		{"192.168.10.55:12345", http.StatusNotFound},
		{"[::1]:12345", http.StatusNotFound},
	} {
		req := httptest.NewRequest(http.MethodGet, "/assets/windows-profiles/1/omb-setup.cmd", nil)
		req.RemoteAddr = tc.remote
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != tc.status {
			t.Errorf("%s: got status %d, want %d", tc.remote, res.Code, tc.status)
		}
		if tc.status != http.StatusOK && strings.Contains(res.Body.String(), "limited-secret") {
			t.Fatalf("secret reached %s", tc.remote)
		}
	}
	for _, path := range []string{
		"/assets/windows-profiles/1//omb-setup.cmd",
		"/assets/windows-profiles/2/../1/omb-setup.cmd",
		"/assets/windows-profiles%2f1%2fomb-setup.cmd",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "192.168.10.55:12345"
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code == http.StatusOK || strings.Contains(res.Body.String(), "limited-secret") {
			t.Fatalf("alternate path %q exposed startup asset", path)
		}
	}
}

func TestProfileWinPEStartupAssetIsOnlyServedToPXESubnet(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "windows-profiles", "17")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "omb-setup.cmd"), []byte("limited-secret"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "omb-answer-setup.cmd"), []byte("limited-answer-secret"), 0644); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)
	for _, scriptName := range []string{"omb-setup.cmd", "omb-answer-setup.cmd"} {
		for _, tc := range []struct {
			remote string
			want   int
		}{{"10.30.0.7:12345", http.StatusOK}, {"192.168.10.55:12345", http.StatusNotFound}} {
			req := httptest.NewRequest(http.MethodGet, "/assets/windows-profiles/17/"+scriptName, nil)
			req.RemoteAddr = tc.remote
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != tc.want || (tc.want == http.StatusOK && res.Header().Get("Cache-Control") != "no-store") {
				t.Fatalf("%s remote=%s status=%d want=%d cache=%q", scriptName, tc.remote, res.Code, tc.want, res.Header().Get("Cache-Control"))
			}
			if tc.want != http.StatusOK && strings.Contains(res.Body.String(), "limited") {
				t.Fatalf("startup script %s leaked to %s", scriptName, tc.remote)
			}
		}
	}
}

func TestWindowsAnswerAssetsAreLimitedToPXESubnet(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "windows-answers", "4")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"omb-answer.xml", "omb-setup.cmd"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("sensitive"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)
	for _, tc := range []struct {
		addr string
		want int
	}{{"10.30.0.7:1234", http.StatusOK}, {"192.168.10.55:1234", http.StatusNotFound}} {
		req := httptest.NewRequest(http.MethodGet, "/assets/windows-answers/4/omb-answer.xml", nil)
		req.RemoteAddr = tc.addr
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != tc.want || (tc.want == http.StatusOK && res.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("omb-answer.xml %s: status=%d cache=%q", tc.addr, res.Code, res.Header().Get("Cache-Control"))
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/assets/windows-answers/4/omb-setup.cmd", nil)
	req.RemoteAddr = "10.30.0.7:1234"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("legacy omb-setup.cmd in windows-answers was still served: %d", res.Code)
	}
}

func TestWindowsAnswerVersionedURLFallsBackToLegacyFileWhenHashMatches(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "windows-answers", "3")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	legacyBody := []byte(`<unattend xmlns="urn:schemas-microsoft-com:unattend"/>`)
	legacySum := sha256.Sum256(legacyBody)
	legacySHA := hex.EncodeToString(legacySum[:])
	if err := os.WriteFile(filepath.Join(dir, "omb-answer.xml"), legacyBody, 0644); err != nil {
		t.Fatal(err)
	}

	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)

	// Versioned URL falls back to legacy file when SHA-256 matches.
	req := httptest.NewRequest(http.MethodGet, "/assets/windows-answers/3/"+legacySHA+"/omb-answer.xml", nil)
	req.RemoteAddr = "10.30.0.7:1234"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || res.Body.String() != string(legacyBody) || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("legacy fallback failed: status=%d cache=%q body=%q", res.Code, res.Header().Get("Cache-Control"), res.Body.String())
	}

	// Mismatched SHA-256 must NOT serve the legacy file.
	wrongSHA := strings.Repeat("b", 64)
	req = httptest.NewRequest(http.MethodGet, "/assets/windows-answers/3/"+wrongSHA+"/omb-answer.xml", nil)
	req.RemoteAddr = "10.30.0.7:1234"
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("mismatched SHA-256 served legacy file: status=%d", res.Code)
	}

	// Access policy is still enforced on fallback.
	req = httptest.NewRequest(http.MethodGet, "/assets/windows-answers/3/"+legacySHA+"/omb-answer.xml", nil)
	req.RemoteAddr = "192.168.10.55:1234"
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("external client allowed on legacy fallback: status=%d", res.Code)
	}

	// When a versioned file exists, it is served directly instead of legacy.
	v2Body := []byte(`<unattend xmlns="urn:schemas-microsoft-com:unattend"><v2/></unattend>`)
	v2Sum := sha256.Sum256(v2Body)
	v2SHA := hex.EncodeToString(v2Sum[:])
	if err := os.MkdirAll(filepath.Join(dir, v2SHA), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, v2SHA, "omb-answer.xml"), v2Body, 0644); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/assets/windows-answers/3/"+v2SHA+"/omb-answer.xml", nil)
	req.RemoteAddr = "10.30.0.7:1234"
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || res.Body.String() != string(v2Body) {
		t.Fatalf("versioned file not served: status=%d body=%q", res.Code, res.Body.String())
	}
}

func TestUbuntuISOEndpointServesOnlySelectedFile(t *testing.T) {
	assets := t.TempDir()
	storage := t.TempDir()
	iso := filepath.Join(storage, "ubuntu.iso")
	if err := os.WriteFile(iso, []byte("abcdefgh"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewDynamicHandlerWithISO(assets, p, nil, iso)
	if err != nil {
		t.Fatal(err)
	}
	rangeResult := httptest.NewRecorder()
	rangeRequest := httptest.NewRequest(http.MethodGet, "/images/ubuntu-desktop.iso", nil)
	rangeRequest.Header.Set("Range", "bytes=2-5")
	h.ServeHTTP(rangeResult, rangeRequest)
	if rangeResult.Code != http.StatusPartialContent || rangeResult.Body.String() != "cdef" {
		t.Fatalf("unexpected ISO range: %d %q", rangeResult.Code, rangeResult.Body.String())
	}
	for _, path := range []string{"/images/other.iso", "/images/../secret"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusNotFound && res.Code != http.StatusTemporaryRedirect {
			t.Fatalf("unexpected access to %s: %d", path, res.Code)
		}
		if strings.Contains(res.Body.String(), "abcdefgh") {
			t.Fatalf("other path exposed ISO: %s", path)
		}
	}
	if err := os.Remove(iso); err != nil {
		t.Fatal(err)
	}
	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/images/ubuntu-desktop.iso", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing ISO returned %d", missing.Code)
	}
}

func TestUbuntuISOEndpointRejectsSymlink(t *testing.T) {
	assets := t.TempDir()
	storage := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(storage, "ubuntu.iso")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	p, err := NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewDynamicHandlerWithISO(assets, p, nil, link)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/images/ubuntu-desktop.iso", nil))
	if res.Code != http.StatusNotFound || strings.Contains(res.Body.String(), "private") {
		t.Fatalf("symlink exposed: %d %q", res.Code, res.Body.String())
	}
}

func TestHandlerRecordsInstallationChoice(t *testing.T) {
	var events []Event
	h := newTestHandler(t, t.TempDir(), []byte("#!ipxe\n"), func(e Event) { events = append(events, e) })
	for _, raw := range []string{"", "0", "-1", "abc", "1.5", "+1", "01", "9223372036854775808", "1&id=2"} {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/boot/choice?id="+raw, nil)
		req.RemoteAddr = "10.30.0.19:1234"
		h.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Errorf("id=%q: status=%d", raw, res.Code)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodHead} {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/boot/choice?id=73", nil)
		req.RemoteAddr = "10.30.0.19:1234"
		h.ServeHTTP(res, req)
		if res.Code != http.StatusMethodNotAllowed || res.Header().Get("Allow") != "GET" {
			t.Errorf("method=%s: status=%d allow=%q", method, res.Code, res.Header().Get("Allow"))
		}
	}
	if len(events) != 0 {
		t.Fatalf("invalid requests recorded: %+v", events)
	}
	req := httptest.NewRequest(http.MethodGet, "/boot/choice?id=73&ignored=value", nil)
	req.RemoteAddr = "10.30.0.19:1234"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || res.Body.String() != "#!ipxe\n" || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("response=%d %q headers=%v", res.Code, res.Body.String(), res.Header())
	}
	if len(events) != 1 || events[0].Kind != "choice" || events[0].Path != "/boot/choice?id=73" || events[0].RemoteAddr != req.RemoteAddr || events[0].At.IsZero() || events[0].Status != 0 || events[0].Size != 0 || events[0].Bytes != 0 {
		t.Fatalf("events=%+v", events)
	}
}

func TestGenericAssetStableAliasesRemainAvailable(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "public"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "public", "kernel"), []byte("public kernel"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("public/kernel", filepath.Join(root, "kernel-alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("public", filepath.Join(root, "directory-alias")); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)
	for _, path := range []string{"/assets/kernel-alias", "/assets/directory-alias/kernel"} {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "192.168.10.7:1234"
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != 200 || res.Body.String() != "public kernel" {
			t.Fatalf("stable alias %s: %d %q", path, res.Code, res.Body.String())
		}
	}
}

func TestGenericAssetOpenRejectsSubstitutionAfterResolution(t *testing.T) {
	for _, directory := range []bool{false, true} {
		t.Run(fmt.Sprintf("directory=%v", directory), func(t *testing.T) {
			root := t.TempDir()
			assets, err := NewAutoinstallAssets(root)
			if err != nil {
				t.Fatal(err)
			}
			digest := autoinstallDigest(autoinstallTestData)
			if _, err := assets.Stage(7, digest, autoinstallTestData); err != nil {
				t.Fatal(err)
			}
			public := filepath.Join(root, "public")
			if err := os.Mkdir(public, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(public, "user-data"), []byte("public"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("public/user-data", filepath.Join(root, "alias")); err != nil {
				t.Fatal(err)
			}
			// Resolve a safe stable alias, then substitute either resolved component
			// before the exact open operation the HTTP handler uses.
			resolved, err := filepath.EvalSymlinks(filepath.Join(root, "alias"))
			if err != nil {
				t.Fatal(err)
			}
			relative, err := filepath.Rel(root, resolved)
			if err != nil {
				t.Fatal(err)
			}
			substituted := resolved
			target := filepath.Join(root, "ubuntu-autoinstall", "7", digest, "user-data")
			if directory {
				substituted = public
				target = filepath.Dir(target)
			}
			if err := os.Rename(substituted, substituted+"-old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, substituted); err != nil {
				t.Fatal(err)
			}
			file, err := openResolvedAsset(root, relative)
			if err == nil {
				defer file.Close()
				data, _ := io.ReadAll(file)
				t.Fatalf("post-resolution substitution opened private data: %q", data)
			}
		})
	}
}

func TestWinPEDriverStartupIsLimitedToPXESubnet(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "windows-driver-configs", "17")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "omb-setup.cmd"), []byte("limited-secret"), 0644); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)
	for _, tc := range []struct {
		remote string
		status int
	}{{"10.30.0.7:12345", http.StatusOK}, {"192.168.10.55:12345", http.StatusNotFound}} {
		req := httptest.NewRequest(http.MethodGet, "/assets/windows-driver-configs/17/omb-setup.cmd", nil)
		req.RemoteAddr = tc.remote
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != tc.status {
			t.Fatalf("remote=%s status=%d want=%d", tc.remote, res.Code, tc.status)
		}
		if tc.status == http.StatusOK && res.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("startup script can be cached")
		}
		if tc.status != http.StatusOK && strings.Contains(res.Body.String(), "limited-secret") {
			t.Fatal("driver script leaked outside PXE subnet")
		}
	}
}

func TestWinPESplitInstallStartupIsLimitedToPXESubnet(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "windows-install-images", "20")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	scripts := []string{"omb-setup.cmd", "omb-answer-setup.cmd", "omb-setup-iso-17.cmd", "omb-answer-setup-iso-17.cmd"}
	for _, name := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("split-secret-"+name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	h := newTestHandler(t, root, []byte("#!ipxe\n"), nil)
	for _, name := range scripts {
		for _, tc := range []struct {
			remote string
			status int
		}{{"10.30.0.7:12345", http.StatusOK}, {"192.168.10.55:12345", http.StatusNotFound}} {
			req := httptest.NewRequest(http.MethodGet, "/assets/windows-install-images/20/"+name, nil)
			req.RemoteAddr = tc.remote
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != tc.status {
				t.Fatalf("script=%s remote=%s status=%d want=%d", name, tc.remote, res.Code, tc.status)
			}
			if tc.status == http.StatusOK && res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("script=%s can be cached", name)
			}
			if tc.status != http.StatusOK && strings.Contains(res.Body.String(), "split-secret-") {
				t.Fatalf("script=%s leaked outside PXE subnet", name)
			}
		}
	}
}

func TestBootChoiceUpdatesLocalBootMarks(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	aiMgr := NewAfterInstallManager("")
	_ = aiMgr.Update(AfterInstallPolicy{
		ServerMode:   AfterInstallServerPause,
		PauseSeconds: 3,
		Installations: map[int64]AfterInstallInstallationPolicy{
			10: {ID: 10, Title: "Windows 11", Server: AfterInstallInherit},
			11: {ID: 11, Title: "Ubuntu 24.04", Server: AfterInstallOn},
			12: {ID: 12, Title: "Lab Off", Server: AfterInstallOff},
			13: {ID: 13, Title: "Strelec", IsService: true, Server: AfterInstallInherit},
		},
	})
	store := NewMemoryLocalBootStore()
	pub.SetAfterInstall(aiMgr)
	pub.SetLocalBootStore(store)

	var recorded []Event
	h, err := NewDynamicHandler(assets, pub, func(e Event) { recorded = append(recorded, e) })
	if err != nil {
		t.Fatal(err)
	}

	mac := "52:54:00:aa:bb:cc"
	pxeReq := func(method, target string) *http.Request {
		r := httptest.NewRequest(method, target, nil)
		r.RemoteAddr = "10.30.0.19:1234"
		return r
	}

	// 1. OS install with inherit under pause + valid MAC -> sets mark.
	res := httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/choice?id=10&mac=52:54:00:AA:BB:CC"))
	if res.Code != http.StatusOK || res.Body.String() != "#!ipxe\n" {
		t.Fatalf("choice 10: code=%d body=%q", res.Code, res.Body.String())
	}
	mark, found, err := store.GetLocalBootMark(t.Context(), mac)
	if err != nil || !found || mark.InstallationID != 10 || mark.Source != LocalBootSourceChoice {
		t.Fatalf("expected mark for installation 10, got found=%v mark=%+v err=%v", found, mark, err)
	}
	if len(recorded) != 1 || recorded[0].Path != "/boot/choice?id=10" || recorded[0].MAC != mac {
		t.Fatalf("unexpected choice event: %+v", recorded)
	}

	// 2. Service WinPE/Strelec -> keeps existing mark untouched.
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/choice?id=13&mac="+mac))
	if res.Code != http.StatusOK {
		t.Fatalf("choice 13 status=%d", res.Code)
	}
	mark, found, _ = store.GetLocalBootMark(t.Context(), mac)
	if !found || mark.InstallationID != 10 {
		t.Fatalf("service choice altered mark: found=%v mark=%+v", found, mark)
	}

	// 3. Another OS install -> updates mark.
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/choice?id=11&mac="+mac))
	if res.Code != http.StatusOK {
		t.Fatalf("choice 11 status=%d", res.Code)
	}
	mark, found, _ = store.GetLocalBootMark(t.Context(), mac)
	if !found || mark.InstallationID != 11 {
		t.Fatalf("expected updated mark 11, got found=%v mark=%+v", found, mark)
	}

	// 4. OS install with explicit off -> clears existing mark.
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/choice?id=12&mac="+mac))
	if res.Code != http.StatusOK {
		t.Fatalf("choice 12 status=%d", res.Code)
	}
	_, found, _ = store.GetLocalBootMark(t.Context(), mac)
	if found {
		t.Fatalf("expected mark to be cleared on choice 12 (off)")
	}

	// 5. Missing MAC -> no mark set, 200 #!ipxe.
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/choice?id=10"))
	if res.Code != http.StatusOK || res.Body.String() != "#!ipxe\n" {
		t.Fatalf("choice without mac: code=%d body=%q", res.Code, res.Body.String())
	}
	marks, _ := store.ListLocalBootMarks(t.Context())
	if len(marks) != 0 {
		t.Fatalf("choice without mac should not create marks, got %+v", marks)
	}

	// 6. Existing manual mark must not be overwritten or cleared by /boot/choice.
	manualSetAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	manual := LocalBootMark{MachineKey: "mac:" + mac, MAC: mac, Source: LocalBootSourceManual, SetBy: "admin", SetAt: manualSetAt}
	if err := store.SetLocalBootMark(t.Context(), manual); err != nil {
		t.Fatal(err)
	}
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/choice?id=10&mac="+mac))
	if res.Code != http.StatusOK {
		t.Fatalf("choice 10 over manual status=%d", res.Code)
	}
	got, found, err := store.GetLocalBootMark(t.Context(), mac)
	if err != nil || !found || got != manual {
		t.Fatalf("manual mark overwritten by /boot/choice set: got %+v found=%v err=%v", got, found, err)
	}
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/choice?id=12&mac="+mac))
	if res.Code != http.StatusOK {
		t.Fatalf("choice 12 over manual status=%d", res.Code)
	}
	got, found, err = store.GetLocalBootMark(t.Context(), mac)
	if err != nil || !found || got != manual {
		t.Fatalf("manual mark deleted by /boot/choice clear: got %+v found=%v err=%v", got, found, err)
	}
}

func TestGateIsolatesDifferentUUIDsSharingSameMAC(t *testing.T) {
	dir := t.TempDir()
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "198.51.100.0/24"))
	aiMgr := NewAfterInstallManager("")
	if err := aiMgr.Update(AfterInstallPolicy{
		ServerMode:             AfterInstallServerPause,
		PauseSeconds:           3,
		LocalBootWindowMinutes: 60,
		Installations: map[int64]AfterInstallInstallationPolicy{
			10: {ID: 10, Title: "Win11", Server: AfterInstallInherit},
		},
	}); err != nil {
		t.Fatal(err)
	}
	pub.SetAfterInstall(aiMgr)
	store := NewMemoryLocalBootStore()
	pub.SetLocalBootStore(store)

	h, err := NewDynamicHandler(dir, pub, nil)
	if err != nil {
		t.Fatal(err)
	}

	const sharedMAC = "00:e0:4c:68:01:2a"
	const uuidA = "4c4c4544-0000-0000-0000-000000000001"
	const uuidB = "4c4c4544-0000-0000-0000-000000000002"

	reqChoice := httptest.NewRequest(http.MethodGet, "/boot/choice?id=10&mac="+sharedMAC+"&uuid="+uuidA, nil)
	reqChoice.RemoteAddr = "198.51.100.42:12345"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, reqChoice)
	if res.Code != http.StatusOK {
		t.Fatalf("choice status=%d", res.Code)
	}

	// Machine B on the exact same USB-Ethernet MAC must get menu, not local disk.
	reqGateB := httptest.NewRequest(http.MethodGet, "/boot/gate?mac="+sharedMAC+"&uuid="+uuidB+"&platform=efi", nil)
	reqGateB.RemoteAddr = "198.51.100.43:12345"
	resB := httptest.NewRecorder()
	h.ServeHTTP(resB, reqGateB)
	if !strings.Contains(resB.Body.String(), "set omb_gate menu") || strings.Contains(resB.Body.String(), "set omb_gate local") {
		t.Fatalf("machine B on shared MAC got wrong gate script:\n%s", resB.Body.String())
	}

	// Machine A must still get the pause/local script.
	reqGateA := httptest.NewRequest(http.MethodGet, "/boot/gate?mac="+sharedMAC+"&uuid="+uuidA+"&platform=efi", nil)
	reqGateA.RemoteAddr = "198.51.100.42:12346"
	resA := httptest.NewRecorder()
	h.ServeHTTP(resA, reqGateA)
	if !strings.Contains(resA.Body.String(), "set omb_gate local") {
		t.Fatalf("machine A expected local gate script, got:\n%s", resA.Body.String())
	}
}

func TestBootGateRateLimitsLocalBootEvents(t *testing.T) {
	dir := t.TempDir()
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	store := NewMemoryLocalBootStore()
	pub.SetLocalBootStore(store)
	const mac = "52:54:00:aa:bb:ee"
	if err := store.SetLocalBootMark(t.Context(), LocalBootMark{MAC: mac, Source: LocalBootSourceManual, SetBy: "admin"}); err != nil {
		t.Fatal(err)
	}
	var events []Event
	h, err := NewDynamicHandler(dir, pub, func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 20; i++ {
		req := httptest.NewRequest(http.MethodGet, "/boot/gate?mac="+mac, nil)
		req.RemoteAddr = "10.30.0.44:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d status=%d, want 200", i, rec.Code)
		}
	}
	if len(events) != 12 {
		t.Fatalf("recorded %d local_boot events for 20 requests from one IP, want 12", len(events))
	}
}

func TestBootHelloAccessAndRateLimit(t *testing.T) {
	dir := t.TempDir()
	h := newTestHandler(t, dir, []byte("#!ipxe\n"), nil)
	// Disallowed IP gets 403.
	reqDenied := httptest.NewRequest(http.MethodGet, "/boot/hello?platform=efi", nil)
	reqDenied.RemoteAddr = "192.168.10.50:1234"
	recDenied := httptest.NewRecorder()
	h.ServeHTTP(recDenied, reqDenied)
	if recDenied.Code != http.StatusForbidden {
		t.Fatalf("disallowed /boot/hello status=%d, want 403", recDenied.Code)
	}
	// Burst from allowed IP hits 429.
	var limited bool
	for i := 0; i < 40; i++ {
		req := httptest.NewRequest(http.MethodGet, "/boot/hello?platform=efi", nil)
		req.RemoteAddr = "10.30.0.77:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("expected 429 on /boot/hello burst")
	}
}

func TestAssetsConcurrencyLimitReturns503(t *testing.T) {
	orig := maxConcurrentAssetTransfers
	maxConcurrentAssetTransfers = 1
	defer func() { maxConcurrentAssetTransfers = orig }()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "boot.wim"), bytes.Repeat([]byte("A"), 128<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t, dir, []byte("#!ipxe\n"), nil)

	started := make(chan struct{})
	release := make(chan struct{})
	bw := &blockingResponseWriter{
		ResponseWriter: httptest.NewRecorder(),
		started:        started,
		release:        release,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(bw, httptest.NewRequest(http.MethodGet, "/assets/boot.wim", nil))
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first asset transfer to start")
	}

	recOver := httptest.NewRecorder()
	h.ServeHTTP(recOver, httptest.NewRequest(http.MethodGet, "/assets/boot.wim", nil))
	if recOver.Code != http.StatusServiceUnavailable {
		t.Fatalf("second concurrent asset status=%d, want 503", recOver.Code)
	}
	if recOver.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header on 503")
	}

	close(release)
	<-done
}

type blockingResponseWriter struct {
	http.ResponseWriter
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *blockingResponseWriter) Write(p []byte) (int, error) {
	w.once.Do(func() {
		close(w.started)
		<-w.release
	})
	return w.ResponseWriter.Write(p)
}

func TestBootGateResponsesAndSanitization(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	aiMgr := NewAfterInstallManager("")
	_ = aiMgr.Update(AfterInstallPolicy{
		ServerMode:   AfterInstallServerPause,
		PauseSeconds: 4,
		Installations: map[int64]AfterInstallInstallationPolicy{
			10: {ID: 10, Title: "Win11\nset x ${bad} тест", Server: AfterInstallInherit},
		},
	})
	store := NewMemoryLocalBootStore()
	pub.SetAfterInstall(aiMgr)
	pub.SetLocalBootStore(store)

	var recorded []Event
	h, err := NewDynamicHandler(assets, pub, func(e Event) { recorded = append(recorded, e) })
	if err != nil {
		t.Fatal(err)
	}

	mac := "52:54:00:11:22:33"
	pxeReq := func(method, target string) *http.Request {
		r := httptest.NewRequest(method, target, nil)
		r.RemoteAddr = "10.30.0.19:1234"
		return r
	}

	// 1. No mark -> menu, no local_boot event.
	res := httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/gate?mac="+mac+"&platform=efi"))
	if res.Code != http.StatusOK || res.Body.String() != "#!ipxe\nset omb_gate menu\n" {
		t.Fatalf("unmarked gate: code=%d body=%q", res.Code, res.Body.String())
	}
	if len(recorded) != 0 {
		t.Fatalf("unmarked gate should not record local_boot event: %+v", recorded)
	}

	// 2. Pause mode omits installation title to prevent cross-MAC OS disclosure.
	_ = store.SetLocalBootMark(t.Context(), LocalBootMark{MAC: mac, InstallationID: 10, Source: LocalBootSourceChoice})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/gate?mac="+mac+"&platform=efi"))
	body := res.Body.String()
	if res.Code != http.StatusOK {
		t.Fatalf("pause gate code=%d", res.Code)
	}
	if strings.Contains(body, "System installed:") || strings.Contains(body, "Win11") || strings.Contains(body, "${bad}") || strings.Contains(body, "тест") || strings.Contains(body, "\nset x") {
		t.Fatalf("installation title leaked into iPXE script:\n%s", body)
	}
	for _, want := range []string{
		"echo Booting local disk in 4 s...",
		"prompt --key m --timeout 4000 Press M for menu && goto omb_want_menu || goto omb_want_local",
		"gate?event=menu_key&mac=" + mac,
		"set omb_gate local",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("pause gate missing %q:\n%s", want, body)
		}
	}
	if len(recorded) != 1 || recorded[0].Kind != "local_boot" || !strings.Contains(recorded[0].Path, "mode=pause") || recorded[0].MAC != mac {
		t.Fatalf("unexpected pause event: %+v", recorded)
	}

	// 3. event=menu_key telemetry.
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/gate?event=menu_key&mac="+mac))
	if res.Code != http.StatusOK || res.Body.String() != "#!ipxe\n" {
		t.Fatalf("menu_key response: code=%d body=%q", res.Code, res.Body.String())
	}
	if len(recorded) != 2 || recorded[1].Kind != "local_boot" || !strings.Contains(recorded[1].Path, "mode=menu_key") {
		t.Fatalf("unexpected menu_key event: %+v", recorded)
	}

	// 4. Manual mark in pause mode -> no "System installed:" line.
	_ = store.SetLocalBootMark(t.Context(), LocalBootMark{MAC: mac, Source: LocalBootSourceManual, SetBy: "admin"})
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/gate?mac="+mac+"&platform=pcbios"))
	if strings.Contains(res.Body.String(), "System installed:") || !strings.Contains(res.Body.String(), "prompt --key m --timeout 4000") {
		t.Fatalf("manual pause gate unexpected:\n%s", res.Body.String())
	}

	// 5. Disk mode -> immediate local boot, no prompt; HEAD does not record event.
	_ = aiMgr.Update(AfterInstallPolicy{ServerMode: AfterInstallServerDisk, PauseSeconds: 4})
	prevCount := len(recorded)
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodHead, "/boot/gate?mac="+mac+"&platform=efi"))
	if res.Code != http.StatusOK || len(recorded) != prevCount {
		t.Fatalf("HEAD /boot/gate code=%d recorded=%d want=%d", res.Code, len(recorded), prevCount)
	}
	res = httptest.NewRecorder()
	h.ServeHTTP(res, pxeReq(http.MethodGet, "/boot/gate?mac="+mac+"&platform=efi"))
	if !strings.Contains(res.Body.String(), "echo Booting local disk...") || !strings.Contains(res.Body.String(), "set omb_gate local") || strings.Contains(res.Body.String(), "prompt ") {
		t.Fatalf("disk gate unexpected:\n%s", res.Body.String())
	}
	if recorded[len(recorded)-1].Kind != "local_boot" || !strings.Contains(recorded[len(recorded)-1].Path, "mode=disk") {
		t.Fatalf("unexpected disk event: %+v", recorded[len(recorded)-1])
	}
}

func TestBootGateExpiresChoiceOnlyOnGet(t *testing.T) {
	dir := t.TempDir()
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	store := NewMemoryLocalBootStore()
	pub.SetLocalBootStore(store)
	var events []Event
	h, err := NewDynamicHandler(dir, pub, func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}

	const mac = "52:54:00:11:22:33"
	request := func(method string) *http.Request {
		r := httptest.NewRequest(method, "/boot/gate?mac="+mac, nil)
		r.RemoteAddr = "10.30.0.19:1234"
		return r
	}
	old := LocalBootMark{MAC: mac, Source: LocalBootSourceChoice, SetAt: time.Now().Add(-2 * time.Hour)}
	if err := store.SetLocalBootMark(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodHead, http.MethodGet, http.MethodGet} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, request(method))
		if rec.Code != http.StatusOK || rec.Body.String() != "#!ipxe\nset omb_gate menu\n" {
			t.Fatalf("%s gate status=%d body=%q", method, rec.Code, rec.Body.String())
		}
		_, found, err := store.GetLocalBootMark(t.Context(), mac)
		if err != nil || found != (method == http.MethodHead) {
			t.Fatalf("%s mark found=%t err=%v", method, found, err)
		}
		if method == http.MethodHead && len(events) != 0 {
			t.Fatalf("HEAD recorded events: %+v", events)
		}
	}
	if len(events) != 1 || events[0].Kind != "local_boot" || events[0].Path != "/boot/gate?mode=expired&mac="+mac {
		t.Fatalf("unexpected expiry events: %+v", events)
	}

	old.Source = LocalBootSourceManual
	if err := store.SetLocalBootMark(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet))
	if !strings.Contains(rec.Body.String(), "set omb_gate local") {
		t.Fatalf("manual mark must continue to boot from disk: %q", rec.Body.String())
	}
}

func TestBootChoiceAndGateEnforceAccessPolicyAndRateLimit(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	aiMgr := NewAfterInstallManager(filepath.Join(dir, "after-install.json"))
	_ = aiMgr.Update(AfterInstallPolicy{
		ServerMode: AfterInstallServerDisk,
		Installations: map[int64]AfterInstallInstallationPolicy{
			10: {ID: 10, Title: "Win11", Server: AfterInstallInherit},
		},
	})
	store := NewMemoryLocalBootStore()
	pub.SetAfterInstall(aiMgr)
	pub.SetLocalBootStore(store)

	h, err := NewDynamicHandler(assets, pub, nil)
	if err != nil {
		t.Fatal(err)
	}

	mac := "52:54:00:aa:bb:cc"

	// 1. Disallowed client on /boot/choice and /boot/gate -> 403 and no store mutation.
	reqChoiceDenied := httptest.NewRequest(http.MethodGet, "/boot/choice?id=10&mac="+mac, nil)
	reqChoiceDenied.RemoteAddr = "192.0.2.50:5555"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, reqChoiceDenied)
	if res.Code != http.StatusForbidden {
		t.Fatalf("disallowed /boot/choice code=%d, want 403", res.Code)
	}
	if _, found, _ := store.GetLocalBootMark(t.Context(), mac); found {
		t.Fatalf("disallowed /boot/choice must not write local boot mark")
	}

	reqGateDenied := httptest.NewRequest(http.MethodGet, "/boot/gate?mac="+mac, nil)
	reqGateDenied.RemoteAddr = "192.0.2.50:5555"
	res = httptest.NewRecorder()
	h.ServeHTTP(res, reqGateDenied)
	if res.Code != http.StatusForbidden {
		t.Fatalf("disallowed /boot/gate code=%d, want 403", res.Code)
	}

	// 2. Burst of mutating /boot/choice calls from one allowed IP gets rate-limited (429).
	limited := false
	for i := 0; i < 40; i++ {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/boot/choice?id=10&mac=52:54:00:00:00:%02x", i), nil)
		req.RemoteAddr = "10.30.0.44:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			limited = true
			break
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("unexpected status on iteration %d: %d", i, rec.Code)
		}
	}
	if !limited {
		t.Fatalf("expected 429 Too Many Requests on burst of mutating /boot/choice calls")
	}
}

func TestBootGateAndChoiceWithoutMACRateLimitedAndSymlinkEnforcesPrivatePolicy(t *testing.T) {
	root := t.TempDir()
	privDir := filepath.Join(root, "windows-driver-configs", "9")
	if err := os.MkdirAll(privDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privDir, "omb-setup.cmd"), []byte("secret-winpe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(privDir, "omb-setup.cmd"), filepath.Join(root, "public-alias.txt")); err != nil {
		t.Fatal(err)
	}

	pub, err := NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	h, err := NewDynamicHandler(root, pub, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Symlink to private WinPE script must be blocked from outside PXE subnet.
	reqAlias := httptest.NewRequest(http.MethodGet, "/assets/public-alias.txt", nil)
	reqAlias.RemoteAddr = "192.168.10.99:5555"
	recAlias := httptest.NewRecorder()
	h.ServeHTTP(recAlias, reqAlias)
	if recAlias.Code != http.StatusNotFound {
		t.Fatalf("symlink to private script from outside subnet: status=%d want 404", recAlias.Code)
	}

	// From allowed subnet it must set Cache-Control: no-store.
	reqAliasOK := httptest.NewRequest(http.MethodGet, "/assets/public-alias.txt", nil)
	reqAliasOK.RemoteAddr = "10.30.0.20:5555"
	recAliasOK := httptest.NewRecorder()
	h.ServeHTTP(recAliasOK, reqAliasOK)
	if recAliasOK.Code != http.StatusOK || recAliasOK.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("symlink to private script from PXE subnet: status=%d cache=%q", recAliasOK.Code, recAliasOK.Header().Get("Cache-Control"))
	}

	// 2. /boot/gate burst from one IP gets 429.
	gateLimited := false
	for i := 0; i < 70; i++ {
		req := httptest.NewRequest(http.MethodGet, "/boot/gate?mac=52:54:00:00:00:01", nil)
		req.RemoteAddr = "10.30.0.55:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			gateLimited = true
			break
		}
	}
	if !gateLimited {
		t.Fatal("expected 429 Too Many Requests on /boot/gate burst")
	}

	// 3. /boot/choice without mac also gets 429 on burst.
	choiceLimited := false
	for i := 0; i < 40; i++ {
		req := httptest.NewRequest(http.MethodGet, "/boot/choice?id=1", nil)
		req.RemoteAddr = "10.30.0.56:1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			choiceLimited = true
			break
		}
	}
	if !choiceLimited {
		t.Fatal("expected 429 Too Many Requests on /boot/choice without mac")
	}
}

func TestIsolatedDriverConfigsRootBlocksTFTPRootAndEnforcesSubnet(t *testing.T) {
	tftpRoot := t.TempDir()
	isolatedRoot := t.TempDir()

	// Put a decoy in tftpRoot and the real script in isolatedRoot.
	if err := os.MkdirAll(filepath.Join(tftpRoot, "windows-driver-configs", "17"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tftpRoot, "windows-driver-configs", "17", "omb-setup.cmd"), []byte("DECOY-TFTP"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(isolatedRoot, "17"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(isolatedRoot, "17", "omb-setup.cmd"), []byte("ISOLATED-SECRET"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(isolatedRoot, "17", "build.json"), []byte(`{"internal":true}`), 0640); err != nil {
		t.Fatal(err)
	}

	pub, err := NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "10.30.0.0/24"))
	h, err := NewDynamicHandlerWithDriverConfigs(tftpRoot, isolatedRoot, pub, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. PXE client gets isolated omb-setup.cmd, never the decoy in tftpRoot.
	req := httptest.NewRequest(http.MethodGet, "/assets/windows-driver-configs/17/omb-setup.cmd", nil)
	req.RemoteAddr = "10.30.0.15:5000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "ISOLATED-SECRET" {
		t.Fatalf("PXE request: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", rec.Header().Get("Cache-Control"))
	}

	// 2. Non-PXE client is denied with 404.
	req2 := httptest.NewRequest(http.MethodGet, "/assets/windows-driver-configs/17/omb-setup.cmd", nil)
	req2.RemoteAddr = "192.168.10.55:5000"
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusNotFound || strings.Contains(rec2.Body.String(), "ISOLATED-SECRET") {
		t.Fatalf("non-PXE request: status=%d body=%q", rec2.Code, rec2.Body.String())
	}

	// 3. Non-script files like build.json in isolatedRoot are never served.
	req3 := httptest.NewRequest(http.MethodGet, "/assets/windows-driver-configs/17/build.json", nil)
	req3.RemoteAddr = "10.30.0.15:5000"
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusNotFound {
		t.Fatalf("build.json must return 404, got %d", rec3.Code)
	}
}
