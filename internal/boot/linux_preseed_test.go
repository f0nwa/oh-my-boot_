package boot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderPreseedISOAndMergeLateCommand(t *testing.T) {
	repoSHA := strings.Repeat("a", 64)
	cfg := LinuxInstallationConfig{
		InstallationID: 15,
		Family:         "debian_netboot",
		RepoMode:       "iso",
		RepoSourceID:   7,
		RepoSourceSHA:  repoSHA,
		PreseedContent: "d-i debian-installer/locale string en_US\nd-i preseed/late_command string in-target echo hi\n",
	}
	out := string(RenderPreseed(cfg, "192.0.2.10:8080", "tok_test_1234567890abcdef"))
	for _, want := range []string{
		"d-i mirror/http/hostname string 192.0.2.10:8080",
		"d-i mirror/http/directory string /assets/linux-repo/7/" + repoSHA,
		"d-i debian-installer/allow_unauthenticated boolean true",
		"d-i preseed/late_command string in-target echo hi; wget -qO- 'http://192.0.2.10:8080/boot/linux-postinstall.sh?token=tok_test_1234567890abcdef&installation=15' | sh || true",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in rendered preseed:\n%s", want, out)
		}
	}
}

func TestLinuxHTTPAssetsRepoPreseedAndPostinstall(t *testing.T) {
	tmp := t.TempDir()
	assetsDir := filepath.Join(tmp, "tftp")
	repoRoot := filepath.Join(tmp, "mnt-linux")
	stateDir := filepath.Join(tmp, "state")
	for _, d := range []string{assetsDir, repoRoot, stateDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	isoSHA := strings.Repeat("b", 64)
	repoSHA := strings.Repeat("c", 64)
	srcDir := filepath.Join(assetsDir, "linux-sources", "3", isoSHA)
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "vmlinuz"), []byte("kernel-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "bootx64.efi"), []byte("raw-shim"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stage signed shim via AutoinstallAssets.
	aiAssets, err := NewAutoinstallAssets(assetsDir)
	if err != nil {
		t.Fatal(err)
	}
	signedShim := append([]byte("MZ-signed-shim"), bytes.Repeat([]byte{'X'}, 2048)...)
	if _, err := aiAssets.StageLinuxShim(3, isoSHA, signedShim); err != nil {
		t.Fatalf("StageLinuxShim: %v", err)
	}

	// Populate fake mounted repo ISO.
	repoFile := filepath.Join(repoRoot, "9", "dists", "bookworm", "Release")
	if err := os.MkdirAll(filepath.Dir(repoFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repoFile, []byte("Codename: bookworm\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	menu, _ := Menu("http://192.0.2.10:8080")
	pub, err := NewPublisher(filepath.Join(stateDir, "menu.ipxe"), menu)
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager(filepath.Join(stateDir, "access.json"), "192.0.2.0/24"))
	pub.SetAfterInstall(NewAfterInstallManager(filepath.Join(stateDir, "after-install.json")))
	pub.SetInstallReportTokenStore(NewMemoryInstallReportTokenStore())
	pub.SetLocalBootStore(NewMemoryLocalBootStore())
	linuxCfg := NewLinuxConfigManager(filepath.Join(stateDir, "linux.json"), repoRoot)
	ansContent := "d-i debian-installer/locale string en_US\n"
	ansSum := sha256.Sum256([]byte(ansContent))
	ansSHA := hex.EncodeToString(ansSum[:])
	if err := linuxCfg.Replace(map[int64]LinuxInstallationConfig{
		12: {
			InstallationID: 12,
			Family:         "debian_netboot",
			RepoMode:       "iso",
			RepoSourceID:   9,
			RepoSourceSHA:  repoSHA,
			AnswerSHA256:   ansSHA,
			PreseedContent: ansContent,
		},
	}); err != nil {
		t.Fatal(err)
	}
	pub.SetLinuxConfig(linuxCfg)

	h, err := NewDynamicHandlerWithDriverConfigs(assetsDir, "", pub, nil, "", NewTransfers())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Signed shim preferred over raw shim.
	reqShim := httptest.NewRequest(http.MethodGet, "/assets/linux/3/"+isoSHA+"/bootx64.efi", nil)
	reqShim.RemoteAddr = "192.0.2.50:12345"
	recShim := httptest.NewRecorder()
	h.ServeHTTP(recShim, reqShim)
	if recShim.Code != http.StatusOK || !bytes.Equal(recShim.Body.Bytes(), signedShim) {
		t.Fatalf("signed shim status=%d len=%d", recShim.Code, recShim.Body.Len())
	}

	// 2. Repo file served; path traversal blocked.
	reqRepo := httptest.NewRequest(http.MethodGet, "/assets/linux-repo/9/"+repoSHA+"/dists/bookworm/Release", nil)
	reqRepo.RemoteAddr = "192.0.2.50:12345"
	recRepo := httptest.NewRecorder()
	h.ServeHTTP(recRepo, reqRepo)
	if recRepo.Code != http.StatusOK || recRepo.Body.String() != "Codename: bookworm\n" {
		t.Fatalf("repo status=%d body=%q", recRepo.Code, recRepo.Body.String())
	}
	if err := os.Symlink(filepath.Join(stateDir, "menu.ipxe"), filepath.Join(repoRoot, "9", "escape")); err != nil {
		t.Fatal(err)
	}
	reqEscape := httptest.NewRequest(http.MethodGet, "/assets/linux-repo/9/"+repoSHA+"/escape", nil)
	reqEscape.RemoteAddr = "192.0.2.50:12345"
	recEscape := httptest.NewRecorder()
	h.ServeHTTP(recEscape, reqEscape)
	if recEscape.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on symlink escape, got %d", recEscape.Code)
	}

	// 3. Preseed served with injected repo + late_command.
	reqPreseed := httptest.NewRequest(http.MethodGet, "/boot/linux/12/"+ansSHA+"/mac/bc2411520232/preseed.cfg", nil)
	reqPreseed.Host = "192.0.2.10:8080"
	reqPreseed.RemoteAddr = "192.0.2.50:12345"
	recPreseed := httptest.NewRecorder()
	h.ServeHTTP(recPreseed, reqPreseed)
	if recPreseed.Code != http.StatusOK {
		t.Fatalf("preseed status=%d body=%q", recPreseed.Code, recPreseed.Body.String())
	}
	if !strings.Contains(recPreseed.Body.String(), "/boot/linux-postinstall.sh?token=") {
		t.Fatalf("expected postinstall bootstrap in preseed:\n%s", recPreseed.Body.String())
	}

	// 4. Postinstall script served.
	reqPost := httptest.NewRequest(http.MethodGet, "/boot/linux-postinstall.sh?token=tok_test_1234567890abcdef&installation=12", nil)
	reqPost.Host = "192.0.2.10:8080"
	reqPost.RemoteAddr = "192.0.2.50:12345"
	recPost := httptest.NewRecorder()
	h.ServeHTTP(recPost, reqPost)
	if recPost.Code != http.StatusOK || !strings.Contains(recPost.Body.String(), "omb-install-report.service") {
		t.Fatalf("postinstall status=%d body=%q", recPost.Code, recPost.Body.String())
	}
}

func TestRenderKickstartISOAndPostHook(t *testing.T) {
	repoSHA := strings.Repeat("e", 64)
	cfg := LinuxInstallationConfig{
		InstallationID: 21,
		Family:         "rhel_anaconda",
		RepoMode:       "iso",
		RepoSourceID:   8,
		RepoSourceSHA:  repoSHA,
		PreseedContent: "lang en_US.UTF-8\nkeyboard us\nreboot\n",
	}
	out := string(RenderKickstart(cfg, "192.0.2.10:8080", "tok_ks_1234567890abcdef"))
	for _, want := range []string{
		`url --url="http://192.0.2.10:8080/assets/linux-repo/8/` + repoSHA + `"`,
		"%post --log=/root/omb-post.log",
		"omb-install-report.service",
		"http://192.0.2.10:8080/boot/linux-stage",
		"%end",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in rendered kickstart:\n%s", want, out)
		}
	}
}
