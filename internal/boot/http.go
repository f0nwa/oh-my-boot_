package boot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Event struct {
	ID         int64     `json:"id,omitempty"`
	Kind       string    `json:"kind"`
	Path       string    `json:"path"`
	RemoteAddr string    `json:"remote_addr"`
	MAC        string    `json:"mac,omitempty"`
	MachineKey string    `json:"machine_key,omitempty"`
	At         time.Time `json:"at"`
	// Status, Bytes and Size describe how a file request ended: the HTTP
	// status, the body bytes sent and the file's size. Zero in events
	// logged before 23.10.2026 and for the menu.
	Status int   `json:"status,omitempty"`
	Bytes  int64 `json:"bytes,omitempty"`
	Size   int64 `json:"size,omitempty"`
}

// NewHandler serves a menu snapshot and files confined to assetDir.
func NewHandler(assetDir string, menu []byte, record func(Event)) (http.Handler, error) {
	p, err := NewPublisher(filepath.Join(assetDir, ".legacy-menu-snapshot"), menu)
	if err != nil {
		return nil, err
	}
	return NewDynamicHandler(assetDir, p, record)
}

// NewDynamicHandler reads the current published menu for each client request.
func NewDynamicHandler(assetDir string, publisher *Publisher, record func(Event)) (http.Handler, error) {
	return NewDynamicHandlerWithISO(assetDir, publisher, record, "")
}

// NewDynamicHandlerWithISO exposes one explicitly configured Ubuntu ISO.
// The rest of its storage is never mapped into the HTTP server.
func NewDynamicHandlerWithISO(assetDir string, publisher *Publisher, record func(Event), isoPath string) (http.Handler, error) {
	return NewDynamicHandlerWithTransfers(assetDir, publisher, record, isoPath, nil)
}

// DefaultDriverConfigsRoot is the isolated directory storing WinPE driver
// startup scripts outside /srv/omb/tftp so dnsmasq TFTP cannot serve them.
const DefaultDriverConfigsRoot = "/var/lib/omb/windows-driver-configs"

var (
	maxConcurrentAssetTransfers = 64
	assetWriteIdleTimeout       = 60 * time.Second
)

type idleDeadlineWriter struct {
	http.ResponseWriter
	rc   *http.ResponseController
	idle time.Duration
}

func (w *idleDeadlineWriter) Write(p []byte) (int, error) {
	if w.idle > 0 && w.rc != nil {
		_ = w.rc.SetWriteDeadline(time.Now().Add(w.idle))
	}
	return w.ResponseWriter.Write(p)
}

func (w *idleDeadlineWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// NewDynamicHandlerWithTransfers also lists the files being sent in transfers.
func NewDynamicHandlerWithTransfers(assetDir string, publisher *Publisher, record func(Event), isoPath string, transfers *Transfers, registries ...*UbuntuRegistry) (http.Handler, error) {
	return NewDynamicHandlerWithDriverConfigs(assetDir, "", publisher, record, isoPath, transfers, registries...)
}

// NewDynamicHandlerWithDriverConfigs serves /assets/* from assetDir while
// confining /assets/windows-driver-configs/* to driverConfigsDir when non-empty.
func NewDynamicHandlerWithDriverConfigs(assetDir, driverConfigsDir string, publisher *Publisher, record func(Event), isoPath string, transfers *Transfers, registries ...*UbuntuRegistry) (http.Handler, error) {
	if publisher == nil {
		return nil, fmt.Errorf("publisher is required")
	}
	root, err := filepath.EvalSymlinks(assetDir)
	if err != nil {
		return nil, fmt.Errorf("resolve asset directory: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("asset directory is unavailable: %s", assetDir)
	}
	registryRoot := os.Getenv("OMB_BOOT_UBUNTU_REGISTRY")
	if registryRoot == "" {
		registryRoot = DefaultUbuntuRegistryRoot
	}
	ubuntuSources := NewUbuntuRegistry(registryRoot, root)
	if len(registries) > 0 && registries[0] != nil {
		ubuntuSources = registries[0]
	}
	if transfers != nil {
		ubuntuSources.transfers = transfers
	}
	if m := publisher.Maintenance(); m != nil {
		ubuntuSources.maintenance = m
	}
	if a := publisher.Access(); a != nil {
		ubuntuSources.access = a
	}
	if record != nil {
		ubuntuSources.record = record
	}
	strictLegacyUbuntu := len(registries) > 0 && registries[0] != nil

	mux := http.NewServeMux()
	if isoPath != "" {
		if !filepath.IsAbs(isoPath) {
			return nil, fmt.Errorf("Ubuntu ISO path must be absolute")
		}
		mux.HandleFunc("/images/ubuntu-desktop.iso", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if publisher.Maintenance().IsPathBlocked(r.URL.Path) {
				http.Error(w, "installation is in maintenance mode", http.StatusServiceUnavailable)
				return
			}
			info, err := os.Lstat(isoPath)
			if err != nil || !info.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			file, err := os.Open(isoPath)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer file.Close()
			openedInfo, err := file.Stat()
			if err != nil || !openedInfo.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			id, live := transfers.startWithCancel(r.URL.Path, r.RemoteAddr, openedInfo.Size(), cancelWriterDeadline(w))
			defer transfers.finish(id)
			sw := &statusWriter{ResponseWriter: w}
			http.ServeContent(sw, r, "ubuntu-desktop.iso", openedInfo.ModTime(), countingFile{File: file, sent: &live.sent, lastActivity: &live.lastActivity, canceled: &live.canceled})
			if record != nil {
				event := Event{Kind: "iso", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC(), Status: sw.status, Bytes: sw.bytes}
				if r.Method == http.MethodGet {
					event.Size = openedInfo.Size()
				}
				record(event)
			}
		})
	}
	choiceLimiter := newBootRateLimiter(30, time.Minute, 1024)
	gateLimiter := newBootRateLimiter(60, time.Minute, 1024)
	gateEventLimiter := newBootRateLimiter(12, time.Minute, 1024)
	recordGateEvent := func(remoteAddr, path, mac, machineKey string, at time.Time) {
		if record == nil || !gateEventLimiter.allow(clientIPKey(remoteAddr)) {
			return
		}
		record(Event{Kind: "local_boot", Path: path, RemoteAddr: remoteAddr, MAC: mac, MachineKey: machineKey, At: at})
	}
	mux.HandleFunc("/boot/choice", func(w http.ResponseWriter, r *http.Request) {
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !choiceLimiter.allow(clientIPKey(r.RemoteAddr)) {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		ids := query["id"]
		if err != nil || len(ids) != 1 {
			http.Error(w, "invalid installation ID", http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(ids[0], 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != ids[0] {
			http.Error(w, "invalid installation ID", http.StatusBadRequest)
			return
		}
		mac, hasMAC := NormalizeMAC(query.Get("mac"))
		machineKey := ComputeMachineKey(query.Get("uuid"), query.Get("serial"), mac)
		if machineKey != "" {
			if store := publisher.LocalBootStore(); store != nil {
				if action, ok := publisher.AfterInstall().ServerMarksOnChoice(id); ok {
					switch action {
					case "set":
						_ = store.SetLocalBootChoice(r.Context(), LocalBootMark{
							MachineKey:     machineKey,
							MAC:            mac,
							InstallationID: id,
							Source:         LocalBootSourceChoice,
							SetAt:          time.Now().UTC(),
						})
					case "clear":
						_ = store.DeleteLocalBootChoice(r.Context(), machineKey)
					}
				}
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("#!ipxe\n"))
		if record != nil {
			record(Event{Kind: "choice", Path: "/boot/choice?id=" + strconv.FormatInt(id, 10), RemoteAddr: r.RemoteAddr, MAC: mac, MachineKey: machineKey, At: time.Now().UTC()})
		}
		_ = hasMAC
	})
	mux.HandleFunc("/boot/gate", func(w http.ResponseWriter, r *http.Request) {
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !gateLimiter.allow(clientIPKey(r.RemoteAddr)) {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		query := r.URL.Query()
		mac, hasMAC := NormalizeMAC(query.Get("mac"))
		rawUUID := strings.TrimSpace(query.Get("uuid"))
		rawSerial := strings.TrimSpace(query.Get("serial"))
		machineKey := ComputeMachineKey(rawUUID, rawSerial, mac)
		if query.Get("event") == "menu_key" {
			_, _ = w.Write([]byte("#!ipxe\n"))
			if (hasMAC || machineKey != "") && r.Method == http.MethodGet {
				recordGateEvent(r.RemoteAddr, "/boot/gate?mode=menu_key&mac="+mac, mac, machineKey, time.Now().UTC())
			}
			return
		}
		store := publisher.LocalBootStore()
		if machineKey == "" || store == nil {
			_, _ = w.Write([]byte("#!ipxe\nset omb_gate menu\n"))
			return
		}
		mark, found, err := store.GetLocalBootMark(r.Context(), machineKey)
		if err != nil || !found {
			_, _ = w.Write([]byte("#!ipxe\nset omb_gate menu\n"))
			return
		}
		now := time.Now().UTC()
		gate := publisher.AfterInstall().ResolveGate(mark, true, now)
		if gate.Expired && r.Method == http.MethodGet {
			if deleted, err := store.DeleteLocalBootChoiceIfUnchanged(r.Context(), mark); err == nil && deleted {
				recordGateEvent(r.RemoteAddr, "/boot/gate?mode=expired&mac="+mac, mac, machineKey, now)
			}
		}
		if !gate.Active || gate.Mode == AfterInstallServerMenu {
			_, _ = w.Write([]byte("#!ipxe\nset omb_gate menu\n"))
			return
		}
		switch gate.Mode {
		case AfterInstallServerDisk:
			_, _ = w.Write([]byte("#!ipxe\necho Booting local disk...\nset omb_gate local\n"))
			if r.Method == http.MethodGet {
				recordGateEvent(r.RemoteAddr, "/boot/gate?mode=disk&mac="+mac, mac, machineKey, time.Now().UTC())
			}
		default:
			var script strings.Builder
			script.WriteString("#!ipxe\n")
			script.WriteString(fmt.Sprintf("echo Booting local disk in %d s...\n", gate.PauseSeconds))
			script.WriteString(fmt.Sprintf("prompt --key m --timeout %d Press M for menu && goto omb_want_menu || goto omb_want_local\n", gate.PauseSeconds*1000))
			script.WriteString(":omb_want_menu\n")
			menuKeyURL := "gate?event=menu_key&mac=" + mac
			if rawUUID != "" {
				menuKeyURL += "&uuid=" + url.QueryEscape(rawUUID)
			}
			if rawSerial != "" {
				menuKeyURL += "&serial=" + url.QueryEscape(rawSerial)
			}
			script.WriteString("imgfetch --name omb-gate-key " + menuKeyURL + " && imgfree omb-gate-key || echo -n\n")
			script.WriteString("set omb_gate menu\n")
			script.WriteString("exit 0\n")
			script.WriteString(":omb_want_local\n")
			script.WriteString("set omb_gate local\n")
			_, _ = w.Write([]byte(script.String()))
			if r.Method == http.MethodGet {
				recordGateEvent(r.RemoteAddr, "/boot/gate?mode=pause&mac="+mac, mac, machineKey, time.Now().UTC())
			}
		}
	})
	mux.HandleFunc("/boot/menu.ipxe", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		menu, _ := publisher.Current()
		if m := publisher.Maintenance(); m != nil {
			menu = m.RewriteMenu(menu)
		}
		_, _ = w.Write(menu)
		if record != nil {
			record(Event{Kind: "menu", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC()})
		}
	})
	// The menu reports the machine's SMBIOS (maker, model, serial, UUID) here
	// before it shows itself; the answer is an empty script.
	helloLimiter := newBootRateLimiter(30, time.Minute, 1024)
	mux.HandleFunc("/boot/hello", func(w http.ResponseWriter, r *http.Request) {
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !helloLimiter.allow(clientIPKey(r.RemoteAddr)) {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("#!ipxe\n"))
		hq := helloQuery(r.URL.RawQuery)
		helloMAC, _ := NormalizeMAC(hq.Get("mac"))
		helloMK := ComputeMachineKey(hq.Get("uuid"), hq.Get("serial"), helloMAC)
		if odm := publisher.OSDrivers(); odm != nil {
			odm.RecordHello(hq.Get("mac"), r.RemoteAddr, hq.Get("manufacturer"), hq.Get("product"), hq.Get("version"), hq.Get("serial"), hq.Get("uuid"))
		}
		if record != nil {
			record(Event{Kind: "hello", Path: helloPath(hq), RemoteAddr: r.RemoteAddr, MAC: helloMAC, MachineKey: helloMK, At: time.Now().UTC()})
		}
	})
	mux.HandleFunc("/boot/os-drivers-answer.xml", func(w http.ResponseWriter, r *http.Request) {
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var instID int64
		if rawID := strings.TrimSpace(r.URL.Query().Get("installation")); rawID != "" {
			if parsedID, parseErr := strconv.ParseInt(rawID, 10, 64); parseErr == nil && parsedID > 0 && strconv.FormatInt(parsedID, 10) == rawID {
				instID = parsedID
			}
		}
		rawMAC := r.URL.Query().Get("mac")
		targets := publisher.OSDrivers().ResolveTargetsForClient(instID, rawMAC, r.RemoteAddr)
		labels := OSDriverTargetLabels(targets)
		var body []byte
		if len(targets) > 0 {
			body = injectWindowsOSDriverTargets(nil, targets)
		}
		if len(body) == 0 {
			body = []byte("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<unattend xmlns=\"urn:schemas-microsoft-com:unattend\"/>\n")
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		sw := &statusWriter{ResponseWriter: w}
		http.ServeContent(sw, r, "omb-answer.xml", time.Time{}, bytes.NewReader(body))
		if record != nil && r.Method == http.MethodGet && len(labels) > 0 {
			normMAC, _ := NormalizeMAC(rawMAC)
			record(Event{
				Kind:       "os_drivers",
				Path:       "/boot/os-drivers?packs=" + url.QueryEscape(strings.Join(labels, ",")),
				RemoteAddr: r.RemoteAddr,
				MAC:        normMAC,
				At:         time.Now().UTC(),
				Status:     sw.status,
				Bytes:      sw.bytes,
			})
		}
	})
	mux.HandleFunc("/boot/os-drivers-report", func(w http.ResponseWriter, r *http.Request) {
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		pack := strings.TrimSpace(q.Get("pack"))
		if !validOSDriverSlug(pack) {
			http.Error(w, "invalid pack", http.StatusBadRequest)
			return
		}
		status := strings.ToLower(strings.TrimSpace(q.Get("status")))
		switch status {
		case "ok", "error", "missing":
		default:
			status = "error"
		}
		code := 0
		if rawCode := strings.TrimSpace(q.Get("code")); rawCode != "" {
			if parsed, err := strconv.Atoi(rawCode); err == nil {
				code = parsed
			}
		}
		rawMAC := strings.TrimSpace(q.Get("mac"))
		normMAC, _ := NormalizeMAC(rawMAC)
		var machineKey string
		if id, ok := publisher.OSDrivers().ResolveIdentity(normMAC, r.RemoteAddr); ok {
			machineKey = id.MachineKey
		}
		if machineKey == "" && normMAC != "" {
			machineKey = ComputeMachineKey("", "", normMAC)
		}
		if record != nil {
			record(Event{
				Kind:       "os_drivers_run",
				Path:       "/boot/os-drivers-report?pack=" + url.QueryEscape(pack) + "&status=" + status + "&code=" + strconv.Itoa(code),
				RemoteAddr: r.RemoteAddr,
				MAC:        normMAC,
				MachineKey: machineKey,
				At:         time.Now().UTC(),
				Status:     http.StatusOK,
			})
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	// Subiquity/Curtin webhook reporting for Ubuntu Autoinstall progress.
	mux.HandleFunc("/boot/ubuntu-report", handleUbuntuReport(publisher, record, newUbuntuReportDeduper()))
	// First-boot OS completion reporting from installed Windows/Ubuntu clients.
	installReportHandler := handleInstallReport(publisher, record)
	mux.HandleFunc("/boot/install-report", installReportHandler)
	mux.HandleFunc("/boot/ir", installReportHandler)
	mux.HandleFunc("/boot/software/manifest", handleSoftwareManifest(publisher))
	mux.HandleFunc("/boot/software/file/", handleSoftwareFile(publisher, transfers, record))
	mux.HandleFunc("/boot/software/report", handleSoftwareReport(publisher, record))
	mux.HandleFunc("/boot/linux/", handleLinuxPreseed(publisher, record))
	mux.HandleFunc("/boot/linux-postinstall.sh", handleLinuxPostinstall(publisher))
	mux.HandleFunc("/boot/linux-stage", handleLinuxStage(publisher, record))
	mux.HandleFunc("/boot/ir-script.ps1", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !publisher.Access().Allows(r.RemoteAddr) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write([]byte(WindowsInstallReportScript))
	})
	assetSem := make(chan struct{}, maxConcurrentAssetTransfers)
	mux.HandleFunc("/assets/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		select {
		case assetSem <- struct{}{}:
			defer func() { <-assetSem }()
		default:
			w.Header().Set("Retry-After", "5")
			http.Error(w, "too many concurrent asset transfers", http.StatusServiceUnavailable)
			return
		}
		if publisher.Maintenance().IsPathBlocked(r.URL.Path) {
			http.Error(w, "installation is in maintenance mode", http.StatusServiceUnavailable)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/assets/")
		name, ubuntuPathMAC := splitUbuntuAutoinstallMACPath(name)
		// A missing file is logged too: a 404 on boot.wim is where an
		// installation stops.
		notFound := func() {
			http.NotFound(w, r)
			if record != nil {
				record(Event{Kind: "asset", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC(), Status: http.StatusNotFound})
			}
		}
		if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(name, "windows-answers/") && !validWindowsAnswerAsset(name) {
			http.NotFound(w, r)
			return
		}
		autoinstall := validUbuntuAutoinstallAsset(name)
		if (name == "ubuntu-autoinstall" || strings.HasPrefix(name, "ubuntu-autoinstall/")) && !autoinstall {
			notFound()
			return
		}
		if (name == "memtest" || strings.HasPrefix(name, "memtest/")) && !validMemtestAsset(name) {
			notFound()
			return
		}
		if name == "linux-shim" || strings.HasPrefix(name, "linux-shim/") || name == "linux-sources" || strings.HasPrefix(name, "linux-sources/") {
			notFound()
			return
		}
		if name == "linux" || strings.HasPrefix(name, "linux/") {
			srcID, digest, fname, ok := parseLinuxAssetPath(name)
			if !ok {
				notFound()
				return
			}
			f, openErr := resolveLinuxAssetFile(root, srcID, digest, fname)
			if openErr != nil {
				notFound()
				return
			}
			defer f.Close()
			info, statErr := f.Stat()
			if statErr != nil || !info.Mode().IsRegular() {
				notFound()
				return
			}
			sw := &statusWriter{ResponseWriter: w}
			http.ServeContent(sw, r, info.Name(), info.ModTime(), f)
			if record != nil {
				record(Event{Kind: "asset", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC(), Status: sw.status, Bytes: sw.bytes, Size: info.Size()})
			}
			return
		}
		if name == "linux-repo" || strings.HasPrefix(name, "linux-repo/") {
			srcID, _, relPath, ok := parseLinuxRepoAssetPath(name)
			if !ok {
				notFound()
				return
			}
			repoRoot := DefaultLinuxRepoRoot
			if lc := publisher.LinuxConfig(); lc != nil {
				repoRoot = lc.RepoRoot()
			}
			f, openErr := resolveLinuxRepoFile(repoRoot, srcID, relPath)
			if openErr != nil {
				notFound()
				return
			}
			defer f.Close()
			info, statErr := f.Stat()
			if statErr != nil || !info.Mode().IsRegular() {
				notFound()
				return
			}
			sw := &statusWriter{ResponseWriter: w}
			http.ServeContent(sw, r, info.Name(), info.ModTime(), f)
			if record != nil {
				record(Event{Kind: "asset", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC(), Status: sw.status, Bytes: sw.bytes, Size: info.Size()})
			}
			return
		}
		private := privateWinPEScript(name) || validWindowsAnswerAsset(name) || autoinstall
		if private {
			if !publisher.Access().Allows(r.RemoteAddr) {
				notFound()
				return
			}
			w.Header().Set("Cache-Control", "no-store")
		}
		var file *os.File
		if driverConfigsDir != "" && (name == "windows-driver-configs" || strings.HasPrefix(name, "windows-driver-configs/")) {
			if !privateWinPEScript(name) {
				notFound()
				return
			}
			driverRoot, derr := filepath.EvalSymlinks(driverConfigsDir)
			if derr != nil {
				notFound()
				return
			}
			sub := strings.TrimPrefix(name, "windows-driver-configs/")
			candidate := filepath.Join(driverRoot, filepath.FromSlash(sub))
			resolved, rerr := filepath.EvalSymlinks(candidate)
			if rerr != nil {
				notFound()
				return
			}
			rel, rerr := filepath.Rel(driverRoot, resolved)
			if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				http.NotFound(w, r)
				return
			}
			file, err = openResolvedAsset(driverRoot, rel)
			if err != nil {
				notFound()
				return
			}
		} else {
			candidate := filepath.Join(root, filepath.FromSlash(name))
			resolved, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					if id, digest, ok := parseVersionedWindowsAnswerAsset(name); ok {
						file, err = openLegacyWindowsAnswerFallback(root, id, digest)
					}
				}
				if file == nil {
					notFound()
					return
				}
			} else {
				rel, err := filepath.Rel(root, resolved)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					http.NotFound(w, r)
					return
				}
				// Generic asset aliases must not bypass the NoCloud path validator or
				// subnet policy by resolving into its private namespace.
				resolvedName := filepath.ToSlash(rel)
				if publisher.Maintenance().IsPathBlocked("/assets/" + resolvedName) {
					http.Error(w, "installation is in maintenance mode", http.StatusServiceUnavailable)
					return
				}
				if resolvedName == "ubuntu-sources" || strings.HasPrefix(resolvedName, "ubuntu-sources/") {
					notFound()
					return
				}
				if driverConfigsDir != "" && (resolvedName == "windows-driver-configs" || strings.HasPrefix(resolvedName, "windows-driver-configs/")) {
					notFound()
					return
				}
				if (resolvedName == "ubuntu-autoinstall" || strings.HasPrefix(resolvedName, "ubuntu-autoinstall/")) && (!autoinstall || resolvedName != name) {
					notFound()
					return
				}
				if strings.HasPrefix(resolvedName, "windows-answers/") && !validWindowsAnswerAsset(resolvedName) {
					notFound()
					return
				}
				if !private && (privateWinPEScript(resolvedName) || validWindowsAnswerAsset(resolvedName)) {
					if !publisher.Access().Allows(r.RemoteAddr) {
						notFound()
						return
					}
					w.Header().Set("Cache-Control", "no-store")
				}
				if autoinstall {
					file, err = openPublicAutoinstallAsset(root, name)
				} else {
					file, err = openResolvedAsset(root, rel)
				}
				if err != nil {
					notFound()
					return
				}
			}
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			notFound()
			return
		}
		if autoinstall && strings.HasSuffix(name, "/user-data") {
			raw, readErr := io.ReadAll(io.LimitReader(file, MaxAutoinstallUserDataSize+1))
			if readErr != nil || len(raw) > MaxAutoinstallUserDataSize {
				notFound()
				return
			}
			body := injectUbuntuReporting(raw, r.Host)
			instID, hasInstID := parseUbuntuAutoinstallInstallationID(name)
			if hasInstID && publisher.AfterInstall().ClientUEFIFirstFor(instID) {
				body = injectUbuntuUEFIBootFirst(body)
			}
			if r.Method == http.MethodGet {
				if tok, ok := issueInstallReportToken(r.Context(), publisher, ubuntuPathMAC, r.RemoteAddr, instID, InstallReportOSUbuntu); ok {
					body = injectUbuntuInstallReport(body, r.Host, tok)
				}
			}
			sw := &statusWriter{ResponseWriter: w}
			http.ServeContent(sw, r, info.Name(), info.ModTime(), bytes.NewReader(body))
			if record != nil {
				event := Event{Kind: "asset", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC(), Status: sw.status, Bytes: sw.bytes}
				if r.Method == http.MethodGet {
					event.Size = int64(len(body))
				}
				record(event)
			}
			return
		}
		if validWindowsAnswerAsset(name) {
			var instID int64
			if rawID := strings.TrimSpace(r.URL.Query().Get("installation")); rawID != "" {
				if parsedID, parseErr := strconv.ParseInt(rawID, 10, 64); parseErr == nil && parsedID > 0 && strconv.FormatInt(parsedID, 10) == rawID {
					instID = parsedID
				}
			}
			needUEFI := instID > 0 && publisher.AfterInstall().ClientUEFIFirstFor(instID)
			var reportToken string
			if r.Method == http.MethodGet {
				reportToken, _ = issueInstallReportToken(r.Context(), publisher, r.URL.Query().Get("mac"), r.RemoteAddr, instID, InstallReportOSWindows)
			}
			raw, readErr := io.ReadAll(io.LimitReader(file, maxWindowsAnswerInjectSize+1))
			if readErr == nil && len(raw) <= maxWindowsAnswerInjectSize {
				body := softenWindowsPEBCDEdit(raw)
				body = guardWindowsPEDiskZero(body)
				if needUEFI {
					body = injectWindowsUEFIBootFirst(body)
				}
				if reportToken != "" {
					body = injectWindowsInstallReport(body, r.Host, reportToken)
				}
				osDriverTargets := publisher.OSDrivers().ResolveTargetsForClient(instID, r.URL.Query().Get("mac"), r.RemoteAddr)
				osDriverLabels := OSDriverTargetLabels(osDriverTargets)
				if len(osDriverTargets) > 0 {
					body = injectWindowsOSDriverTargetsWithReport(body, osDriverTargets, r.Host, r.URL.Query().Get("mac"))
				}
				sw := &statusWriter{ResponseWriter: w}
				http.ServeContent(sw, r, info.Name(), info.ModTime(), bytes.NewReader(body))
				if record != nil {
					event := Event{Kind: "asset", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC(), Status: sw.status, Bytes: sw.bytes}
					if r.Method == http.MethodGet {
						event.Size = int64(len(body))
					}
					record(event)
					if r.Method == http.MethodGet && len(osDriverLabels) > 0 {
						normMAC, _ := NormalizeMAC(r.URL.Query().Get("mac"))
						record(Event{
							Kind:       "os_drivers",
							Path:       "/boot/os-drivers?packs=" + url.QueryEscape(strings.Join(osDriverLabels, ",")),
							RemoteAddr: r.RemoteAddr,
							MAC:        normMAC,
							At:         time.Now().UTC(),
							Status:     sw.status,
						})
					}
				}
				return
			}
			_, _ = file.Seek(0, io.SeekStart)
		}
		id, live := transfers.startWithCancel(r.URL.Path, r.RemoteAddr, info.Size(), cancelWriterDeadline(w))
		defer transfers.finish(id)
		dw := &idleDeadlineWriter{ResponseWriter: w, rc: http.NewResponseController(w), idle: assetWriteIdleTimeout}
		sw := &statusWriter{ResponseWriter: dw}
		http.ServeContent(sw, r, info.Name(), info.ModTime(), countingFile{File: file, sent: &live.sent, lastActivity: &live.lastActivity, canceled: &live.canceled})
		if record != nil {
			event := Event{Kind: "asset", Path: r.URL.Path, RemoteAddr: r.RemoteAddr, At: time.Now().UTC(), Status: sw.status, Bytes: sw.bytes}
			if r.Method == http.MethodGet {
				event.Size = info.Size()
			}
			record(event)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strictLegacyUbuntu && r.URL.Path == "/images/ubuntu-desktop.iso" {
			ubuntuSources.serveLegacy(w, r, "")
			return
		}
		if strictLegacyUbuntu && strings.HasPrefix(r.URL.Path, "/assets/ubuntu/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/assets/ubuntu/"), "/") {
			ubuntuSources.serveLegacy(w, r, strings.TrimPrefix(r.URL.Path, "/assets/ubuntu/"))
			return
		}
		// The isolated source namespace is served only through the registry;
		// direct asset paths must not bypass its integrity and network checks.
		cleanPath := path.Clean(r.URL.Path)
		if strings.HasPrefix(r.URL.Path, "/images/ubuntu/") {
			if cleanPath != r.URL.Path {
				http.NotFound(w, r)
				return
			}
			ubuntuSources.serve(w, r, true)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/ubuntu/") && strings.Contains(strings.TrimPrefix(r.URL.Path, "/assets/ubuntu/"), "/") {
			if cleanPath != r.URL.Path {
				http.NotFound(w, r)
				return
			}
			ubuntuSources.serve(w, r, false)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/ubuntu-sources/") || strings.HasPrefix(cleanPath, "/assets/ubuntu-sources/") {
			http.NotFound(w, r)
			return
		}
		// ServeMux redirects dot segments and repeated slashes before routing.
		// Reject malformed NoCloud paths here so they get an exact 404 instead.
		name := strings.TrimPrefix(r.URL.Path, "/assets/")
		name, _ = splitUbuntuAutoinstallMACPath(name)
		cleanName := strings.TrimPrefix(path.Clean(r.URL.Path), "/assets/")
		if name == "ubuntu-autoinstall" || strings.HasPrefix(name, "ubuntu-autoinstall/") || cleanName == "ubuntu-autoinstall" || strings.HasPrefix(cleanName, "ubuntu-autoinstall/") {
			if !validUbuntuAutoinstallAsset(name) {
				http.NotFound(w, r)
				return
			}
		}
		if name == "memtest" || strings.HasPrefix(name, "memtest/") || cleanName == "memtest" || strings.HasPrefix(cleanName, "memtest/") {
			if !validMemtestAsset(name) {
				http.NotFound(w, r)
				return
			}
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func parseVersionedWindowsAnswerAsset(name string) (id, digest string, ok bool) {
	parts := strings.Split(name, "/")
	if len(parts) == 4 && parts[0] == "windows-answers" && parts[3] == "omb-answer.xml" {
		parsedID, err := strconv.ParseUint(parts[1], 10, 63)
		if err == nil && parsedID > 0 && strconv.FormatUint(parsedID, 10) == parts[1] && validSHA256(parts[2]) {
			return parts[1], parts[2], true
		}
	}
	return "", "", false
}

func validWindowsAnswerAsset(name string) bool {
	if _, _, ok := parseVersionedWindowsAnswerAsset(name); ok {
		return true
	}
	parts := strings.Split(name, "/")
	if len(parts) == 3 && parts[0] == "windows-answers" && parts[2] == "omb-answer.xml" {
		id, err := strconv.ParseUint(parts[1], 10, 63)
		return err == nil && id > 0 && strconv.FormatUint(id, 10) == parts[1]
	}
	return false
}

// openLegacyWindowsAnswerFallback serves a pre-v0.2.7 unversioned
// windows-answers/<id>/omb-answer.xml when the versioned path is absent,
// only if its SHA-256 exactly matches the requested digest.
func openLegacyWindowsAnswerFallback(root, id, digest string) (*os.File, error) {
	file, err := openResolvedAsset(root, path.Join("windows-answers", id, "omb-answer.xml"))
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1<<20 {
		file.Close()
		return nil, os.ErrNotExist
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(file, (1<<20)+1)); err != nil {
		file.Close()
		return nil, err
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		file.Close()
		return nil, os.ErrNotExist
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func privateWinPEScript(name string) bool {
	parts := strings.Split(name, "/")
	if len(parts) != 3 {
		return false
	}
	switch parts[0] {
	case "windows-profiles":
		if parts[2] != "omb-setup.cmd" && parts[2] != "omb-answer-setup.cmd" {
			return false
		}
	case "windows-driver-configs":
		if parts[2] != "omb-setup.cmd" {
			return false
		}
	case "windows-install-images":
		if !strings.HasPrefix(parts[2], "omb-") || !strings.HasSuffix(parts[2], ".cmd") {
			return false
		}
	default:
		return false
	}
	id, err := strconv.ParseUint(parts[1], 10, 63)
	return err == nil && id > 0
}

// HelloFields are the machine details the menu reports to /boot/hello.
var HelloFields = []string{"manufacturer", "product", "version", "bios", "serial", "uuid", "platform"}

// helloPath keeps the known fields of a hello request, each cut to 128
// characters, as the logged path.
// helloQuery reads the hello report. iPXE's uristring encodes a space as
// %20 and leaves '+' alone, so '+' is a plus sign here, not a space as in
// HTML forms: QEMU's model is "Standard PC (Q35 + ICH9, 2009)".
func helloQuery(raw string) url.Values {
	q, _ := url.ParseQuery(strings.ReplaceAll(raw, "+", "%2B"))
	return q
}

func helloPath(query url.Values) string {
	kept := url.Values{}
	for _, field := range HelloFields {
		value := strings.TrimSpace(query.Get(field))
		if len(value) > 128 {
			value = value[:128]
		}
		if value != "" {
			kept.Set(field, value)
		}
	}
	return "/boot/hello?" + kept.Encode()
}

// Alias resolution happens before the namespace policy check. Open the resolved
// path without following any subsequent symlink substitutions, retaining stable
// aliases while preventing a concurrent update from redirecting this request.
func openResolvedAsset(root, relative string) (*os.File, error) {
	if !filepath.IsLocal(relative) {
		return nil, fmt.Errorf("asset path is outside the root")
	}
	parts := strings.Split(filepath.ToSlash(relative), "/")
	dir, err := openAutoinstallDirectory(root, parts[:len(parts)-1], false)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return openAutoinstallFile(dir, parts[len(parts)-1])
}

type rateBucket struct {
	windowStart time.Time
	count       int
}

type bootRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	buckets map[string]rateBucket
}

func newBootRateLimiter(limit int, window time.Duration, maxKeys int) *bootRateLimiter {
	return &bootRateLimiter{
		limit:   limit,
		window:  window,
		maxKeys: maxKeys,
		buckets: make(map[string]rateBucket),
	}
}

func (l *bootRateLimiter) allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buckets) >= l.maxKeys {
		for k, b := range l.buckets {
			if now.Sub(b.windowStart) >= l.window {
				delete(l.buckets, k)
			}
		}
		if len(l.buckets) >= l.maxKeys {
			clear(l.buckets)
		}
	}
	b, ok := l.buckets[key]
	if !ok || now.Sub(b.windowStart) >= l.window {
		l.buckets[key] = rateBucket{windowStart: now, count: 1}
		return true
	}
	if b.count >= l.limit {
		return false
	}
	b.count++
	l.buckets[key] = b
	return true
}

func clientIPKey(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil && host != "" {
		return host
	}
	return remoteAddr
}
