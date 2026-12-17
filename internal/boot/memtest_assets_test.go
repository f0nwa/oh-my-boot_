package boot

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestMemtestAssetsStageAndHTTPServe(t *testing.T) {
	root := t.TempDir()
	assets, err := NewAutoinstallAssets(root)
	if err != nil {
		t.Fatalf("NewAutoinstallAssets: %v", err)
	}
	bin := bytes.Repeat([]byte("B"), 40<<10)
	efi := bytes.Repeat([]byte("E"), 44<<10)
	digest := MemtestAssetDigest(bin, efi)

	pub, err := NewPublisher(filepath.Join(t.TempDir(), "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	ctrl := ControlHandler(pub, nil, assets)

	body, _ := json.Marshal(map[string][]byte{"bin": bin, "efi": efi})
	req := httptest.NewRequest(http.MethodPut, "/memtest/7/"+digest, bytes.NewReader(body))
	rec := httptest.NewRecorder()
	ctrl.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /memtest status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Idempotent second PUT.
	req2 := httptest.NewRequest(http.MethodPut, "/memtest/7/"+digest, bytes.NewReader(body))
	rec2 := httptest.NewRecorder()
	ctrl.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second PUT /memtest status = %d", rec2.Code)
	}

	// Wrong digest must fail with 400.
	badReq := httptest.NewRequest(http.MethodPut, "/memtest/7/"+assetDigest([]byte("wrong")), bytes.NewReader(body))
	badRec := httptest.NewRecorder()
	ctrl.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("bad digest PUT status = %d, want 400", badRec.Code)
	}

	// Serve via HTTP handler.
	h, err := NewHandler(root, []byte("#!ipxe\nexit\n"), nil)
	if err != nil {
		t.Fatalf("Handler: %v", err)
	}
	for name, want := range map[string][]byte{
		"memtest64.bin": bin,
		"memtest64.efi": efi,
	} {
		getReq := httptest.NewRequest(http.MethodGet, "/assets/memtest/7/"+digest+"/"+name, nil)
		getRec := httptest.NewRecorder()
		h.ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", name, getRec.Code)
		}
		if !bytes.Equal(getRec.Body.Bytes(), want) {
			t.Fatalf("GET %s body mismatch", name)
		}
	}

	// Directory listing / invalid path under /assets/memtest/ must 404.
	for _, badPath := range []string{"/assets/memtest/", "/assets/memtest/7/", "/assets/memtest/7/" + digest + "/other.bin"} {
		getReq := httptest.NewRequest(http.MethodGet, badPath, nil)
		getRec := httptest.NewRecorder()
		h.ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", badPath, getRec.Code)
		}
	}
}
