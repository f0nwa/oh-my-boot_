package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"omb/internal/agent"
)

type uploadTestStore struct {
	authOnlyStore
	pack OSDriverPack
	pkg  SoftwarePackage
}

func (s *uploadTestStore) ListOSDriverPacks(context.Context) ([]OSDriverPack, error) {
	return []OSDriverPack{s.pack}, nil
}

func (s *uploadTestStore) OSDriverPack(_ context.Context, id int64) (OSDriverPack, error) {
	if id != s.pack.ID {
		return OSDriverPack{}, errors.New("not found")
	}
	return s.pack, nil
}

func (s *uploadTestStore) UpsertScannedOSDriverPack(_ context.Context, scan agent.OSDriverPackScan, sourceKind, author string) (OSDriverPack, error) {
	p := s.pack
	if p.ID == 0 {
		p.ID = 1
	}
	p.Slug = scan.Slug
	p.Title = scan.Slug
	p.SourceKind = sourceKind
	p.Author = author
	p.INFCount = scan.INFCount
	p.FileCount = scan.FileCount
	p.SizeBytes = scan.SizeBytes
	s.pack = p
	return p, nil
}

func (s *uploadTestStore) UpdateOSDriverPackMetadata(_ context.Context, id int64, title, description string, isCommon bool, modelPatterns []string) (OSDriverPack, error) {
	s.pack.ID = id
	s.pack.Title = title
	s.pack.Description = description
	s.pack.IsCommon = isCommon
	s.pack.ModelPatterns = modelPatterns
	return s.pack, nil
}

func (s *uploadTestStore) UpdateOSDriverPackStats(_ context.Context, _ int64, scan agent.OSDriverPackScan) (OSDriverPack, error) {
	s.pack.INFCount = scan.INFCount
	s.pack.FileCount = scan.FileCount
	s.pack.SizeBytes = scan.SizeBytes
	return s.pack, nil
}

func (s *uploadTestStore) SetOSDriverPackEnabled(context.Context, int64, bool) (OSDriverPack, error) {
	return s.pack, nil
}

func (s *uploadTestStore) SetOSDriverPacksEnabled(context.Context, []int64, bool) (int, error) {
	return 0, nil
}

func (s *uploadTestStore) SetOSDriverPackDisabledEntries(context.Context, int64, []string) (OSDriverPack, error) {
	return s.pack, nil
}

func (s *uploadTestStore) DeleteOSDriverPack(context.Context, int64) error { return nil }
func (s *uploadTestStore) PruneMissingOSDriverPacks(context.Context, []string) (int, error) {
	return 0, nil
}
func (s *uploadTestStore) KnownMachineModels(context.Context) ([]KnownMachineModel, error) {
	return nil, nil
}

func (s *uploadTestStore) ListSoftwarePackages(context.Context) ([]SoftwarePackage, error) {
	return []SoftwarePackage{s.pkg}, nil
}

func (s *uploadTestStore) GetSoftwarePackage(_ context.Context, id int64) (SoftwarePackage, bool, error) {
	if id != s.pkg.ID {
		return SoftwarePackage{}, false, nil
	}
	return s.pkg, true, nil
}

func (s *uploadTestStore) GetSoftwarePackageBySlug(context.Context, string) (SoftwarePackage, bool, error) {
	return s.pkg, true, nil
}

func (s *uploadTestStore) CreateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	s.pkg = p
	return p, nil
}

func (s *uploadTestStore) UpdateSoftwarePackage(_ context.Context, p SoftwarePackage) (SoftwarePackage, error) {
	s.pkg = p
	return p, nil
}

func (s *uploadTestStore) UpdateSoftwarePackageFiles(_ context.Context, _ int64, files []SoftwarePackageFile, totalBytes int64, _ string) (SoftwarePackage, error) {
	s.pkg.Files = files
	s.pkg.FileCount = len(files)
	s.pkg.TotalBytes = totalBytes
	return s.pkg, nil
}

func (s *uploadTestStore) DeleteSoftwarePackage(context.Context, int64) error { return nil }
func (s *uploadTestStore) ListSoftwareBundles(context.Context) ([]SoftwareBundle, error) {
	return nil, nil
}
func (s *uploadTestStore) GetSoftwareBundle(context.Context, int64) (SoftwareBundle, bool, error) {
	return SoftwareBundle{}, false, nil
}
func (s *uploadTestStore) CreateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	return b, nil
}
func (s *uploadTestStore) UpdateSoftwareBundle(_ context.Context, b SoftwareBundle) (SoftwareBundle, error) {
	return b, nil
}
func (s *uploadTestStore) DeleteSoftwareBundle(context.Context, int64) error { return nil }
func (s *uploadTestStore) ListInstallationSoftwareItems(context.Context, int64) ([]InstallationSoftwareItem, error) {
	return nil, nil
}
func (s *uploadTestStore) ListAllInstallationSoftwareItems(context.Context) (map[int64][]InstallationSoftwareItem, error) {
	return nil, nil
}
func (s *uploadTestStore) SetInstallationSoftwareItems(context.Context, int64, []InstallationSoftwareItem) error {
	return nil
}

type uploadTestAgent struct {
	osDriverCalls atomic.Int32
	softwareCalls atomic.Int32
	lastBytes     atomic.Int64
}

func (a *uploadTestAgent) ScanOSDrivers(context.Context) ([]agent.OSDriverPackScan, error) {
	return nil, nil
}
func (a *uploadTestAgent) CreateOSDriverPack(context.Context, string) (agent.OSDriverPackScan, error) {
	return agent.OSDriverPackScan{}, nil
}
func (a *uploadTestAgent) ImportOSDrivers(_ context.Context, slug, _ string, body io.Reader) (agent.OSDriverPackScan, error) {
	a.osDriverCalls.Add(1)
	n, err := io.Copy(io.Discard, body)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	a.lastBytes.Store(n)
	return agent.OSDriverPackScan{Slug: slug, INFCount: 1, FileCount: 1, SizeBytes: n}, nil
}
func (a *uploadTestAgent) InspectOSDriverPack(_ context.Context, slug string) (agent.OSDriverPackContents, error) {
	return agent.OSDriverPackContents{Slug: slug}, nil
}
func (a *uploadTestAgent) AddOSDriverEntries(_ context.Context, slug, _, _, _ string, body io.Reader) (agent.OSDriverPackScan, error) {
	a.osDriverCalls.Add(1)
	n, err := io.Copy(io.Discard, body)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	a.lastBytes.Store(n)
	return agent.OSDriverPackScan{Slug: slug, INFCount: 1, FileCount: 1, SizeBytes: n}, nil
}
func (a *uploadTestAgent) CreateOSDriverFolder(context.Context, string, string) (agent.OSDriverPackScan, error) {
	return agent.OSDriverPackScan{}, nil
}
func (a *uploadTestAgent) RenameOSDriverEntry(context.Context, string, string, string) (agent.OSDriverPackScan, error) {
	return agent.OSDriverPackScan{}, nil
}
func (a *uploadTestAgent) DeleteOSDriverEntries(context.Context, string, []string) (agent.OSDriverPackScan, error) {
	return agent.OSDriverPackScan{}, nil
}
func (a *uploadTestAgent) DeleteOSDriverINFs(context.Context, string, []string) (agent.OSDriverINFDeleteResult, error) {
	return agent.OSDriverINFDeleteResult{}, nil
}
func (a *uploadTestAgent) MoveOSDriverINFs(context.Context, string, []string, string) (agent.OSDriverINFMoveResult, error) {
	return agent.OSDriverINFMoveResult{}, nil
}
func (a *uploadTestAgent) DeleteOSDriverPack(context.Context, string) error { return nil }
func (a *uploadTestAgent) ExportOSDrivers(context.Context, []agent.OSDriverExportItem) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}

func (a *uploadTestAgent) ScanAllSoftware(context.Context) ([]agent.SoftwarePackageScan, error) {
	return nil, nil
}
func (a *uploadTestAgent) ScanSoftwarePackage(context.Context, string) (agent.SoftwarePackageScan, error) {
	return agent.SoftwarePackageScan{}, nil
}
func (a *uploadTestAgent) EnsureSoftwarePackageDir(context.Context, string) error { return nil }
func (a *uploadTestAgent) UploadSoftwareFiles(_ context.Context, slug string, _ bool, _ string, body io.Reader) (agent.SoftwarePackageScan, error) {
	a.softwareCalls.Add(1)
	n, err := io.Copy(io.Discard, body)
	if err != nil {
		return agent.SoftwarePackageScan{}, err
	}
	a.lastBytes.Store(n)
	return agent.SoftwarePackageScan{
		Slug:       slug,
		FileCount:  1,
		TotalBytes: n,
		Files:      []agent.SoftwareFileEntry{{Path: "setup.exe", Size: n}},
	}, nil
}
func (a *uploadTestAgent) DeleteSoftwareEntry(context.Context, string, string) (agent.SoftwarePackageScan, error) {
	return agent.SoftwarePackageScan{}, nil
}
func (a *uploadTestAgent) DeleteSoftwarePackage(context.Context, string) error { return nil }
func (a *uploadTestAgent) ExportSoftwarePackage(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("")), nil
}

type slowChunkReader struct {
	chunks int
	delay  time.Duration
	chunk  []byte
	sent   int
}

func (r *slowChunkReader) Read(p []byte) (int, error) {
	if r.sent >= r.chunks {
		return 0, io.EOF
	}
	time.Sleep(r.delay)
	n := copy(p, r.chunk)
	r.sent++
	return n, nil
}

type failingReader struct {
	called atomic.Bool
}

func (r *failingReader) Read([]byte) (int, error) {
	r.called.Store(true)
	return 0, errors.New("body must not be read when Content-Length exceeds limit")
}

func TestHTTP2LongUploadsIgnoreShortServerWriteTimeout(t *testing.T) {
	store := &uploadTestStore{
		authOnlyStore: authOnlyStore{
			user: User{ID: 1, Username: "admin", Role: "admin", Language: langRU},
		},
		pack: OSDriverPack{ID: 7, Slug: "dell-5440", Title: "Dell 5440", Enabled: true},
		pkg:  SoftwarePackage{ID: 9, Slug: "app-pkg", Name: "App"},
	}
	fakeAgent := &uploadTestAgent{}
	srv := &Server{
		Store:     store,
		OSDrivers: fakeAgent,
		Software:  fakeAgent,
	}

	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.EnableHTTP2 = true
	ts.Config.ReadTimeout = 150 * time.Millisecond
	ts.Config.WriteTimeout = 150 * time.Millisecond
	ts.StartTLS()
	defer ts.Close()

	client := ts.Client()
	const sessionToken = "h2-upload-session"
	csrf := CSRFToken(sessionToken)

	cases := []struct {
		name string
		path string
	}{
		{name: "os_drivers_import", path: "/drivers/os/import?slug=slow-pack"},
		{name: "os_drivers_add_items", path: "/drivers/os/7/items/add?subdir=wlan"},
		{name: "software_upload", path: "/software/9/upload"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 5 chunks * 80ms = 400ms > 150ms WriteTimeout & ReadTimeout.
			body := &slowChunkReader{
				chunks: 5,
				delay:  80 * time.Millisecond,
				chunk:  bytes.Repeat([]byte("A"), 1024),
			}
			req, err := http.NewRequest(http.MethodPost, ts.URL+tc.path, body)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			req.AddCookie(&http.Cookie{Name: "omb_session", Value: sessionToken})
			req.Header.Set("X-CSRF-Token", csrf)
			req.Header.Set("Accept", "application/json")
			req.Header.Set("Content-Type", "multipart/form-data; boundary=test")

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("HTTP/2 slow upload failed (likely WriteTimeout): %v", err)
			}
			defer resp.Body.Close()
			respBody, _ := io.ReadAll(resp.Body)
			if resp.ProtoMajor != 2 {
				t.Fatalf("expected HTTP/2 response, got %s", resp.Proto)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", resp.StatusCode, string(respBody))
			}
			if got := fakeAgent.lastBytes.Load(); got != 5*1024 {
				t.Fatalf("agent received %d bytes, want %d", got, 5*1024)
			}
		})
	}
}

func TestUploadContentLengthRejectedImmediatelyWith413(t *testing.T) {
	const sessionToken = "limit-session"
	csrf := CSRFToken(sessionToken)

	cases := []struct {
		name          string
		lang          string
		path          string
		contentLength int64
		wantHint      string
	}{
		{
			name:          "os_drivers_import_ru",
			lang:          langRU,
			path:          "/drivers/os/import?slug=huge",
			contentLength: agent.MaxOSDriverImportBytes + multipartUploadOverheadBytes + 1,
			wantHint:      "SMB [os-drivers]",
		},
		{
			name:          "os_drivers_add_en",
			lang:          langEN,
			path:          "/drivers/os/7/items/add?subdir=huge",
			contentLength: agent.MaxOSDriverImportBytes + multipartUploadOverheadBytes + 1,
			wantHint:      "SFTP /os-drivers",
		},
		{
			name:          "software_upload_ru",
			lang:          langRU,
			path:          "/software/9/upload",
			contentLength: agent.MaxSoftwarePackageBytes + multipartUploadOverheadBytes + 1,
			wantHint:      "SMB [software]",
		},
		{
			name:          "software_upload_en",
			lang:          langEN,
			path:          "/software/9/upload",
			contentLength: agent.MaxSoftwarePackageBytes + multipartUploadOverheadBytes + 1,
			wantHint:      "SFTP /software",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &uploadTestStore{
				authOnlyStore: authOnlyStore{
					user: User{ID: 1, Username: "admin", Role: "admin", Language: tc.lang},
				},
				pack: OSDriverPack{ID: 7, Slug: "dell-5440", Title: "Dell 5440", Enabled: true},
				pkg:  SoftwarePackage{ID: 9, Slug: "app-pkg", Name: "App"},
			}
			fakeAgent := &uploadTestAgent{}
			srv := &Server{
				Store:     store,
				OSDrivers: fakeAgent,
				Software:  fakeAgent,
			}

			fr := &failingReader{}
			req := httptest.NewRequest(http.MethodPost, tc.path, fr)
			req.ContentLength = tc.contentLength
			req.AddCookie(&http.Cookie{Name: "omb_session", Value: sessionToken})
			req.Header.Set("X-CSRF-Token", csrf)
			req.Header.Set("Accept", "application/json")
			req.Header.Set("Content-Type", "multipart/form-data; boundary=test")

			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413; body = %s", rec.Code, rec.Body.String())
			}
			if fr.called.Load() {
				t.Fatalf("request body was read despite oversized Content-Length")
			}
			if fakeAgent.osDriverCalls.Load() != 0 || fakeAgent.softwareCalls.Load() != 0 {
				t.Fatalf("agent should not be called when Content-Length exceeds limit")
			}
			var payload struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("expected JSON error response, got %q (%v)", rec.Body.String(), err)
			}
			if !strings.Contains(payload.Error, tc.wantHint) {
				t.Fatalf("error %q does not contain %q", payload.Error, tc.wantHint)
			}
		})
	}
}

func TestOSDriversAndSoftwareScriptsRejectOversizedClientSelection(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available in PATH")
	}

	tmpDir := t.TempDir()
	runner := filepath.Join(tmpDir, "check_size_limits.js")
	script := `
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

function makeEl(id, extra) {
  const listeners = {};
  return Object.assign({
    id,
    value: '',
    checked: false,
    disabled: false,
    hidden: false,
    textContent: '',
    innerHTML: '',
    files: [],
    dataset: {},
    style: {},
    parentNode: null,
    classList: { toggle() {}, add() {}, remove() {} },
    setAttribute() {},
    getAttribute() { return ''; },
    appendChild() {},
    scrollIntoView() {},
    showModal() {},
    close() {},
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
    insertBefore(node) { node.parentNode = this; return node; },
  }, extra || {});
}

// 1) Test os_drivers.js size limit (4 GiB) on both upload and add dialogs.
{
  const byId = {};
  const reg = (id, extra) => (byId[id] = makeEl(id, extra));
  const uploadForm = reg('os-driver-upload-form', {
    dataset: {
      defaultTab: 'existing',
      maxBytes: String(4 * 1024 * 1024 * 1024),
      errTooLarge: 'Размер ({size}) > 4 ГБ. Используйте SMB [os-drivers] или SFTP /os-drivers и Пересканировать.',
      txtSubmitExisting: 'Загрузить в пакет',
      txtSubmitNew: 'Создать пакет',
      txtSubmitNewFiles: 'Создать и загрузить',
    }
  });
  const folderRadio = reg('os-driver-kind-folder', { checked: true });
  reg('os-driver-kind-zip', { checked: false });
  const folderInput = reg('os-driver-folder-files');
  reg('os-driver-zip-file');
  reg('os-existing-pack', { value: '1' });
  const uploadErr = reg('os-driver-upload-error', { hidden: true });
  const uploadSubmit = reg('os-driver-upload-submit', { disabled: true });

  const contentsRoot = reg('os-pack-contents-root', { dataset: { packId: '1', packSlug: 'dell' } });
  const addForm = reg('os-driver-add-form', {
    dataset: {
      packId: '1',
      maxBytes: String(4 * 1024 * 1024 * 1024),
      errTooLarge: 'Размер ({size}) > 4 ГБ. Используйте SMB [os-drivers] или SFTP /os-drivers и Пересканировать.',
    }
  });
  const addFolderRadio = reg('os-add-kind-folder', { checked: true });
  reg('os-add-kind-zip', { checked: false });
  const addFolderInput = reg('os-add-folder-files');
  reg('os-add-zip-file');
  const addErr = reg('os-add-error', { hidden: true });
  const addSubmit = reg('os-add-submit', { disabled: true });

  const ctx = vm.createContext({
    document: {
      documentElement: { lang: 'ru' },
      getElementById: (id) => byId[id] || null,
      querySelector: () => null,
      querySelectorAll: () => [],
      addEventListener() {},
      createElement: (tag) => makeEl(tag),
      createTextNode: (t) => ({ textContent: t }),
    },
    window: { location: { href: '' } },
    fetch: () => Promise.resolve({ ok: true, json: () => Promise.resolve({ entries: [] }) }),
    Event: function (t) { this.type = t; },
    console,
  });
  vm.runInContext(fs.readFileSync(process.argv[2], 'utf8'), ctx);

  // Oversized 5 GiB folder disables submit and shows SMB/SFTP hint.
  folderInput.files = [
    { name: 'a.sys', webkitRelativePath: 'big/a.sys', size: 3 * 1024 * 1024 * 1024 },
    { name: 'b.sys', webkitRelativePath: 'big/b.sys', size: 2 * 1024 * 1024 * 1024 },
  ];
  folderInput.dispatch('change');
  assert.strictEqual(uploadSubmit.disabled, true, 'oversized folder must disable upload submit');
  assert.strictEqual(uploadErr.hidden, false, 'oversized folder must show error');
  assert(uploadErr.textContent.includes('SMB [os-drivers]'), 'error must mention SMB [os-drivers]');
  assert(uploadErr.textContent.includes('5 ГБ'), 'error must format total size, got: ' + uploadErr.textContent);

  // Replacing with small folder clears size error and enables submit.
  folderInput.files = [{ name: 'ok.inf', webkitRelativePath: 'ok/ok.inf', size: 1024 }];
  folderInput.dispatch('change');
  assert.strictEqual(uploadSubmit.disabled, false, 'small folder must re-enable upload submit');
  assert.strictEqual(uploadErr.hidden, true, 'small folder must hide size error');

  // Same check for add-to-pack dialog.
  addFolderInput.files = [{ name: 'huge.bin', webkitRelativePath: 'huge/huge.bin', size: 5 * 1024 * 1024 * 1024 }];
  addFolderInput.dispatch('change');
  assert.strictEqual(addSubmit.disabled, true, 'oversized folder must disable add submit');
  assert.strictEqual(addErr.hidden, false, 'oversized folder must show add error');
  assert(addErr.textContent.includes('SFTP /os-drivers'), 'add error must mention SFTP /os-drivers');
  assert.ok(contentsRoot && uploadForm && folderRadio && addFolderRadio && addForm);
}

// 2) Test software.js size limit (16 GiB).
{
  const byId = {};
  const errBox = (byId['sw-inline-error'] = makeEl('sw-inline-error', { hidden: true }));
  const fileInput = makeEl('sw-pick-files');
  const clearBtn = makeEl('sw-clear');
  const startUploadBtn = makeEl('sw-start');
  const uploader = makeEl('sw-uploader', {
    dataset: {
      mode: 'detail',
      uploadUrl: '/software/9/upload',
      csrf: 'tok',
      maxBytes: String(16 * 1024 * 1024 * 1024),
      errTooLarge: 'Размер ({size}) > 16 ГБ. Используйте SMB [software] или SFTP /software и Обновить с диска.',
    },
    querySelector(sel) {
      if (sel === '[data-sw-pick-files]') return fileInput;
      if (sel === '[data-sw-clear-files]') return clearBtn;
      if (sel === '[data-sw-start-upload]') return startUploadBtn;
      return null;
    },
  });

  const ctx = vm.createContext({
    document: {
      documentElement: { lang: 'ru' },
      getElementById: (id) => byId[id] || null,
      querySelector: (sel) => (sel === '[data-sw-uploader]' ? uploader : null),
      querySelectorAll: () => [],
      createElement: (tag) => makeEl(tag),
    },
    window: { alert() {}, location: { href: '', pathname: '/software/9' } },
    console,
  });
  vm.runInContext(fs.readFileSync(process.argv[3], 'utf8'), ctx);

  fileInput.files = [{ name: 'iso-bundle.bin', size: 17 * 1024 * 1024 * 1024 }];
  fileInput.dispatch('change');
  assert.strictEqual(startUploadBtn.disabled, true, 'oversized software files must disable upload button');
  assert.strictEqual(errBox.hidden, false, 'oversized software files must show inline error');
  assert(errBox.textContent.includes('SMB [software]'), 'software error must mention SMB [software]');

  clearBtn.dispatch('click');
  assert.strictEqual(startUploadBtn.disabled, false, 'clearing files must re-enable upload button');
  assert.strictEqual(errBox.hidden, true, 'clearing files must hide inline error');
}
`
	if err := os.WriteFile(runner, []byte(script), 0o600); err != nil {
		t.Fatalf("write runner: %v", err)
	}
	cmd := exec.Command("node", runner, "os_drivers.js", "software.js")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node client size limit test failed: %v\n%s", err, string(out))
	}
}
