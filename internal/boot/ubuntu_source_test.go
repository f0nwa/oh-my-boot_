package boot

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sourceFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	assets := filepath.Join(root, "assets")
	os.MkdirAll(filepath.Join(assets, "ubuntu"), 0755)
	iso := filepath.Join(root, "desktop.iso")
	os.WriteFile(iso, []byte("test-iso"), 0644)
	files := map[string]string{}
	for _, n := range []string{"vmlinuz", "initrd", "bootx64.efi", "install-sources.yaml"} {
		data := []byte("artifact")
		if n == "install-sources.yaml" {
			data = []byte("- id: ubuntu-desktop\n  name:\n    en: Ubuntu Desktop\n  default: true\n")
		}
		os.WriteFile(filepath.Join(assets, "ubuntu", n), data, 0644)
		files[n] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	m := map[string]any{"version": 1, "iso_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("test-iso"))), "iso_size": 8, "files": files}
	data, _ := json.Marshal(m)
	os.WriteFile(filepath.Join(assets, "ubuntu", "manifest.json"), data, 0644)
	return iso, assets
}
func TestUbuntuSourceRejectsReplacedFiles(t *testing.T) {
	for _, name := range []string{"iso", "vmlinuz", "install-sources.yaml"} {
		t.Run(name, func(t *testing.T) {
			iso, assets := sourceFixture(t)
			s := NewUbuntuSource(iso, assets)
			c, e := s.Catalog()
			if e != nil || len(c.Sources) != 1 {
				t.Fatalf("catalog: %#v %v", c, e)
			}
			path := iso
			if name != "iso" {
				path = filepath.Join(assets, "ubuntu", name)
			}
			os.Remove(path)
			os.WriteFile(path, []byte("replaced"), 0644)
			if _, e = s.Catalog(); e == nil {
				t.Fatal("replaced file accepted")
			}
		})
	}
}
func TestUbuntuSourceRejectsBadManifestAndSymlink(t *testing.T) {
	for _, kind := range []string{"missing-manifest", "manifest", "symlink", "contents"} {
		t.Run(kind, func(t *testing.T) {
			iso, assets := sourceFixture(t)
			switch kind {
			case "missing-manifest":
				os.Remove(filepath.Join(assets, "ubuntu", "manifest.json"))
			case "manifest":
				os.WriteFile(filepath.Join(assets, "ubuntu", "manifest.json"), []byte(`{"version":2}`), 0644)
			case "symlink":
				p := filepath.Join(assets, "ubuntu", "initrd")
				os.Remove(p)
				os.Symlink(iso, p)
			case "contents":
				os.WriteFile(iso, []byte("wrong-iso"), 0644)
			}
			if _, e := NewUbuntuSource(iso, assets).Catalog(); e == nil {
				t.Fatal("corrupt source accepted")
			}
		})
	}
}
func TestUbuntuSourceLocalAPI(t *testing.T) {
	iso, assets := sourceFixture(t)
	p, e := NewPublisher(filepath.Join(t.TempDir(), "menu"), []byte("#!ipxe\n"))
	if e != nil {
		t.Fatal(e)
	}
	handler := ControlHandlerWithUbuntuSource(p, nil, nil, nil, nil, NewUbuntuSource(iso, assets))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/ubuntu/source", nil))
	if res.Code != 200 {
		t.Fatalf("API %d %s", res.Code, res.Body.String())
	}
}

func TestUbuntuSourceReadCannotReplaceVerifiedSnapshot(t *testing.T) {
	iso, assets := sourceFixture(t)
	s := NewUbuntuSource(iso, assets)
	if _, err := s.Catalog(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(assets, "ubuntu", "install-sources.yaml")
	verified := s.info[path]
	changed := []byte("- id: ubuntu-desktop-changed\n  name: Changed\n")
	if err := os.WriteFile(path, changed, 0644); err != nil {
		t.Fatal(err)
	}
	later := verified.ModTime().Add(time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := s.read(path, 64*1024); err == nil {
		t.Fatal("read replaced a previously verified snapshot")
	}
	if _, err := s.Catalog(); err == nil {
		t.Fatal("mutated catalog accepted under old manifest")
	}
}

func TestUbuntuSourceStatISOWithMTime(t *testing.T) {
	iso, assets := sourceFixture(t)
	// Overwrite ISO with different bytes of the exact same size to prove
	// iso_mtime_ns skips re-hashing the multi-gigabyte ISO on startup.
	if err := os.WriteFile(iso, []byte("not-hash"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(iso)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(assets, "ubuntu", "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["iso_mtime_ns"] = info.ModTime().UnixNano()
	updated, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, updated, 0644); err != nil {
		t.Fatal(err)
	}

	s := NewUbuntuSource(iso, assets)
	if _, err := s.Catalog(); err != nil {
		t.Fatalf("stat-verified source failed: %v", err)
	}

	// Changing mtime must invalidate both loaded and newly created sources.
	later := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(iso, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Catalog(); err == nil {
		t.Fatal("loaded source accepted changed ISO mtime")
	}
	if _, err := NewUbuntuSource(iso, assets).Catalog(); err == nil {
		t.Fatal("new source accepted changed ISO mtime")
	}

	// Changing size must also be rejected even if mtime matches manifest.
	if err := os.WriteFile(iso, []byte("longer-size"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(iso, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewUbuntuSource(iso, assets).Catalog(); err == nil {
		t.Fatal("accepted changed ISO size")
	}

	// Negative iso_mtime_ns must be rejected as corrupt manifest.
	manifest["iso_mtime_ns"] = -1
	badManifest, _ := json.Marshal(manifest)
	if err := os.WriteFile(manifestPath, badManifest, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewUbuntuSource(iso, assets).Catalog(); err == nil {
		t.Fatal("accepted negative iso_mtime_ns")
	}

	// Symlinked ISO must be rejected even with valid manifest.
	manifest["iso_mtime_ns"] = info.ModTime().UnixNano()
	validManifest, _ := json.Marshal(manifest)
	if err := os.WriteFile(manifestPath, validManifest, 0644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(filepath.Dir(iso), "real.iso")
	if err := os.WriteFile(target, []byte("not-hash"), 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(iso)
	if err := os.Symlink(target, iso); err != nil {
		t.Fatal(err)
	}
	if _, err := NewUbuntuSource(iso, assets).Catalog(); err == nil {
		t.Fatal("accepted symlinked ISO")
	}
}
