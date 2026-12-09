package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSoftwareManagerUploadScanExportDelete(t *testing.T) {
	root := t.TempDir()
	mutated := 0
	mgr := &SoftwareManager{
		Root: root,
		OnMutation: func() {
			mutated++
		},
	}

	if !ValidSoftwareSlug("7zip-x64") || ValidSoftwareSlug("../bad") || ValidSoftwareSlug("BadCase") {
		t.Fatalf("unexpected slug validation result")
	}

	h := HandlerWithSoftware(http.NotFoundHandler(), mgr)

	// Ensure directory
	req := httptest.NewRequest(http.MethodPost, "/software/7zip-x64/ensure", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("ensure status = %d, want 204", rec.Code)
	}

	// Upload plain file
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "7z.msi")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("fake-msi-payload"))
	_ = mw.Close()

	req = httptest.NewRequest(http.MethodPost, "/software/7zip-x64/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var scan SoftwarePackageScan
	if err := json.Unmarshal(rec.Body.Bytes(), &scan); err != nil {
		t.Fatal(err)
	}
	if scan.FileCount != 1 || scan.Files[0].Path != "7z.msi" || len(scan.Files[0].SHA256) != 64 {
		t.Fatalf("unexpected scan: %+v", scan)
	}

	// Upload ZIP with unpack_zip=1
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	zf, _ := zw.Create("sub/readme.txt")
	_, _ = zf.Write([]byte("hello"))
	_ = zw.Close()

	body.Reset()
	mw = multipart.NewWriter(&body)
	fw, _ = mw.CreateFormFile("file", "extra.zip")
	_, _ = fw.Write(zipBuf.Bytes())
	_ = mw.Close()

	req = httptest.NewRequest(http.MethodPost, "/software/7zip-x64/upload?unpack_zip=1", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("zip upload status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &scan); err != nil {
		t.Fatal(err)
	}
	if scan.FileCount != 2 {
		t.Fatalf("want 2 files after zip unpack, got %+v", scan.Files)
	}

	// Export ZIP
	req = httptest.NewRequest(http.MethodGet, "/software/7zip-x64/export", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "zip") {
		t.Fatalf("export status=%d ct=%s", rec.Code, rec.Header().Get("Content-Type"))
	}

	// Delete entry
	req = httptest.NewRequest(http.MethodDelete, "/software/7zip-x64/entry?path=sub/readme.txt", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete entry status=%d body=%s", rec.Code, rec.Body.String())
	}

	// ScanAll
	scans, err := mgr.ScanAll(context.Background())
	if err != nil || len(scans) != 1 || scans[0].FileCount != 1 {
		t.Fatalf("ScanAll = %+v, err=%v", scans, err)
	}

	// Delete package
	req = httptest.NewRequest(http.MethodDelete, "/software/7zip-x64", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete package status=%d", rec.Code)
	}
	if mutated == 0 {
		t.Fatalf("expected OnMutation to be called")
	}
}
