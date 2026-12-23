package boot

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type EventReader interface {
	Recent(limit int) ([]Event, error)
	RecentPaged(limit int, beforeTime *time.Time, beforeID int64, mac string) ([]Event, error)
}

type EventSearchReader interface {
	RecentPagedQuery(limit int, beforeTime *time.Time, beforeID int64, mac, q string) ([]Event, error)
}

type EventFilterReader interface {
	RecentPagedFilter(limit int, beforeTime *time.Time, beforeID int64, mac, machineKey, q string) ([]Event, error)
}

type MachineEventDeleter interface {
	DeleteMachineEvents(ctx context.Context, machineKey, legacyMAC string) (int64, error)
}

// ControlHandler is served only over a permission-restricted Unix socket.
func ControlHandler(p *Publisher, events EventReader, assets *AutoinstallAssets) http.Handler {
	return ControlHandlerWithTransfers(p, events, nil, assets)
}

// ControlHandlerWithJournal also manages the request log's cleanup.
func ControlHandlerWithJournal(p *Publisher, events EventReader, transfers *Transfers, journal *Journal, assets *AutoinstallAssets) http.Handler {
	mux := controlMux(p, events, transfers, assets)
	handleJournal(mux, journal)
	return mux
}

// ControlHandlerWithTransfers also answers GET /transfers: the files being
// sent right now.
func ControlHandlerWithTransfers(p *Publisher, events EventReader, transfers *Transfers, assets *AutoinstallAssets) http.Handler {
	return controlMux(p, events, transfers, assets)
}

func controlMux(p *Publisher, events EventReader, transfers *Transfers, assets *AutoinstallAssets) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/autoinstall/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut && r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET, PUT")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if assets == nil {
			http.Error(w, "autoinstall assets unavailable", http.StatusServiceUnavailable)
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/autoinstall/"), "/")
		if len(parts) != 2 || !canonicalPositiveID(parts[0]) || !validSHA256(parts[1]) {
			http.Error(w, "invalid autoinstall path", http.StatusBadRequest)
			return
		}
		id, _ := strconv.ParseInt(parts[0], 10, 64)
		var info AssetInfo
		var err error
		if r.Method == http.MethodPut {
			body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxAutoinstallUserDataSize))
			if readErr != nil {
				http.Error(w, "autoinstall user-data too large or unreadable", http.StatusRequestEntityTooLarge)
				return
			}
			info, err = assets.Stage(id, parts[1], body)
		} else {
			info, err = assets.Check(id, parts[1])
		}
		if err != nil {
			status := http.StatusBadRequest
			if r.Method == http.MethodGet {
				status = http.StatusNotFound
			}
			http.Error(w, "autoinstall assets unavailable or invalid", status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("/memtest/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.Header().Set("Allow", "PUT")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if assets == nil {
			http.Error(w, "memtest assets unavailable", http.StatusServiceUnavailable)
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/memtest/"), "/")
		if len(parts) != 2 || !canonicalPositiveID(parts[0]) || !validSHA256(parts[1]) {
			http.Error(w, "invalid memtest path", http.StatusBadRequest)
			return
		}
		id, _ := strconv.ParseInt(parts[0], 10, 64)
		body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxMemtestPutBody))
		if readErr != nil {
			http.Error(w, "memtest payload too large or unreadable", http.StatusRequestEntityTooLarge)
			return
		}
		var payload struct {
			Bin []byte `json:"bin"`
			EFI []byte `json:"efi"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			http.Error(w, "invalid memtest payload", http.StatusBadRequest)
			return
		}
		info, err := assets.StageMemtest(id, parts[1], payload.Bin, payload.EFI)
		if err != nil {
			log.Printf("stage memtest %d/%s: %v", id, parts[1], err)
			http.Error(w, "memtest assets unavailable or invalid", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("/linux/shim/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.Header().Set("Allow", "PUT")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if assets == nil {
			http.Error(w, "linux shim assets unavailable", http.StatusServiceUnavailable)
			return
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/linux/shim/"), "/")
		if len(parts) != 2 || !canonicalPositiveID(parts[0]) || !validSHA256(parts[1]) {
			http.Error(w, "invalid linux shim path", http.StatusBadRequest)
			return
		}
		id, _ := strconv.ParseInt(parts[0], 10, 64)
		body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxLinuxShimBytes))
		if readErr != nil {
			http.Error(w, "linux shim payload too large or unreadable", http.StatusRequestEntityTooLarge)
			return
		}
		info, err := assets.StageLinuxShim(id, parts[1], body)
		if err != nil {
			log.Printf("stage linux shim %d/%s: %v", id, parts[1], err)
			http.Error(w, "linux shim invalid", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("PUT /linux/installations", func(w http.ResponseWriter, r *http.Request) {
		mgr := p.LinuxConfig()
		if mgr == nil {
			http.Error(w, "linux config unavailable", http.StatusServiceUnavailable)
			return
		}
		var payload map[int64]LinuxInstallationConfig
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&payload); err != nil {
			http.Error(w, "invalid linux installations payload", http.StatusBadRequest)
			return
		}
		if err := mgr.Replace(payload); err != nil {
			log.Printf("save linux installations: %v", err)
			http.Error(w, "failed to save linux installations", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /access", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.Access().Current())
	})
	mux.HandleFunc("PUT /access", func(w http.ResponseWriter, r *http.Request) {
		a := p.Access()
		if a == nil {
			http.Error(w, "access policy unavailable", http.StatusServiceUnavailable)
			return
		}
		var policy ClientAccessPolicy
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&policy); err != nil {
			http.Error(w, "invalid access policy payload", http.StatusBadRequest)
			return
		}
		if err := a.Set(policy); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(a.Current())
	})
	mux.HandleFunc("GET /maintenance", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.Maintenance().Current())
	})
	mux.HandleFunc("PUT /maintenance", func(w http.ResponseWriter, r *http.Request) {
		m := p.Maintenance()
		if m == nil {
			http.Error(w, "maintenance mode unavailable", http.StatusServiceUnavailable)
			return
		}
		var state MaintenanceState
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&state); err != nil {
			http.Error(w, "invalid maintenance payload", http.StatusBadRequest)
			return
		}
		if err := m.Set(state); err != nil {
			http.Error(w, "failed to save maintenance state", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(m.Current())
	})
	mux.HandleFunc("GET /after-install/policy", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.AfterInstall().Current())
	})
	mux.HandleFunc("PUT /after-install/policy", func(w http.ResponseWriter, r *http.Request) {
		m := p.AfterInstall()
		if m == nil {
			http.Error(w, "after-install policy unavailable", http.StatusServiceUnavailable)
			return
		}
		var policy AfterInstallPolicy
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&policy); err != nil {
			http.Error(w, "invalid after-install policy payload", http.StatusBadRequest)
			return
		}
		if err := m.Update(policy); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(m.Current())
	})
	mux.HandleFunc("GET /os-drivers/policy", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.OSDrivers().Current())
	})
	mux.HandleFunc("PUT /os-drivers/policy", func(w http.ResponseWriter, r *http.Request) {
		m := p.OSDrivers()
		if m == nil {
			http.Error(w, "OS drivers policy unavailable", http.StatusServiceUnavailable)
			return
		}
		var policy OSDriversPolicy
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&policy); err != nil {
			http.Error(w, "invalid OS drivers policy payload", http.StatusBadRequest)
			return
		}
		if err := m.Update(policy); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(m.Current())
	})
	mux.HandleFunc("GET /software/policy", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.Software().Current())
	})
	mux.HandleFunc("PUT /software/policy", func(w http.ResponseWriter, r *http.Request) {
		m := p.Software()
		if m == nil {
			http.Error(w, "software policy unavailable", http.StatusServiceUnavailable)
			return
		}
		var policy SoftwarePolicy
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&policy); err != nil {
			http.Error(w, "invalid software policy payload", http.StatusBadRequest)
			return
		}
		if err := m.Update(policy); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(m.Current())
	})
	mux.HandleFunc("GET /after-install/marks", func(w http.ResponseWriter, r *http.Request) {
		store := p.LocalBootStore()
		if store == nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]\n"))
			return
		}
		marks, err := store.ListLocalBootMarks(r.Context())
		if err != nil {
			http.Error(w, "failed to list local-boot marks", http.StatusInternalServerError)
			return
		}
		if marks == nil {
			marks = []LocalBootMark{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(marks)
	})
	putLocalBootMark := func(w http.ResponseWriter, r *http.Request, rawKey string) {
		store := p.LocalBootStore()
		if store == nil {
			http.Error(w, "local-boot store unavailable", http.StatusServiceUnavailable)
			return
		}
		key, ok := NormalizeMachineKey(rawKey)
		if !ok {
			http.Error(w, "invalid machine key", http.StatusBadRequest)
			return
		}
		var req struct {
			MAC            string `json:"mac"`
			InstallationID int64  `json:"installation_id"`
			Source         string `json:"source"`
			SetBy          string `json:"set_by"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
			http.Error(w, "invalid mark payload", http.StatusBadRequest)
			return
		}
		if req.Source == "" {
			req.Source = LocalBootSourceManual
		}
		mac := ""
		if req.MAC != "" {
			if m, ok := NormalizeMAC(req.MAC); ok {
				mac = m
			}
		} else if strings.HasPrefix(key, "mac:") {
			mac = strings.TrimPrefix(key, "mac:")
		}
		mark := LocalBootMark{
			MachineKey:     key,
			MAC:            mac,
			InstallationID: req.InstallationID,
			Source:         req.Source,
			SetBy:          strings.TrimSpace(req.SetBy),
			SetAt:          time.Now().UTC(),
		}
		if err := store.SetLocalBootMark(r.Context(), mark); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(mark)
	}
	deleteLocalBootMark := func(w http.ResponseWriter, r *http.Request, rawKey string) {
		store := p.LocalBootStore()
		if store == nil {
			http.Error(w, "local-boot store unavailable", http.StatusServiceUnavailable)
			return
		}
		key, ok := NormalizeMachineKey(rawKey)
		if !ok {
			http.Error(w, "invalid machine key", http.StatusBadRequest)
			return
		}
		if err := store.DeleteLocalBootMark(r.Context(), key); err != nil {
			http.Error(w, "failed to delete local-boot mark", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"deleted": true})
	}
	mux.HandleFunc("PUT /after-install/marks", func(w http.ResponseWriter, r *http.Request) {
		putLocalBootMark(w, r, r.URL.Query().Get("key"))
	})
	mux.HandleFunc("DELETE /after-install/marks", func(w http.ResponseWriter, r *http.Request) {
		deleteLocalBootMark(w, r, r.URL.Query().Get("key"))
	})
	mux.HandleFunc("PUT /after-install/marks/{mac}", func(w http.ResponseWriter, r *http.Request) {
		putLocalBootMark(w, r, r.PathValue("mac"))
	})
	mux.HandleFunc("DELETE /after-install/marks/{mac}", func(w http.ResponseWriter, r *http.Request) {
		deleteLocalBootMark(w, r, r.PathValue("mac"))
	})
	mux.HandleFunc("GET /os-drivers/stats", func(w http.ResponseWriter, r *http.Request) {
		statsReader, ok := events.(OSDriverStatsReader)
		if !ok || statsReader == nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]\n"))
			return
		}
		items, err := statsReader.OSDriverPackStats(r.Context())
		if err != nil {
			http.Error(w, "failed to load os driver stats", http.StatusInternalServerError)
			return
		}
		if items == nil {
			items = []OSDriverPackStats{}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(items)
	})
	mux.HandleFunc("GET /answers/stats", func(w http.ResponseWriter, r *http.Request) {
		statsReader, ok := events.(AnswerScriptStatsReader)
		if !ok || statsReader == nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]\n"))
			return
		}
		items, err := statsReader.AnswerScriptStats(r.Context())
		if err != nil {
			http.Error(w, "failed to load answer script stats", http.StatusInternalServerError)
			return
		}
		if items == nil {
			items = []AnswerScriptStats{}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(items)
	})
	mux.HandleFunc("GET /install-reports/summary", func(w http.ResponseWriter, r *http.Request) {
		dataStore, ok := p.InstallReportTokens().(InstallReportDataStore)
		if !ok || dataStore == nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]\n"))
			return
		}
		items, err := dataStore.LatestReportSummaries(r.Context())
		if err != nil {
			http.Error(w, "failed to load report summaries", http.StatusInternalServerError)
			return
		}
		if items == nil {
			items = []InstallReportMachineSummary{}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(items)
	})
	mux.HandleFunc("GET /install-reports/hardware", func(w http.ResponseWriter, r *http.Request) {
		dataStore, ok := p.InstallReportTokens().(InstallReportDataStore)
		if !ok || dataStore == nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("[]\n"))
			return
		}
		items, err := dataStore.LatestHardware(r.Context())
		if err != nil {
			http.Error(w, "failed to load hardware snapshots", http.StatusInternalServerError)
			return
		}
		if items == nil {
			items = []InstallReportHardwareSnapshot{}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(items)
	})
	serveLatestReport := func(w http.ResponseWriter, r *http.Request, rawKey string) {
		key, ok := NormalizeMachineKey(rawKey)
		if !ok {
			http.Error(w, "invalid machine key", http.StatusBadRequest)
			return
		}
		dataStore, ok := p.InstallReportTokens().(InstallReportDataStore)
		if !ok || dataStore == nil {
			http.NotFound(w, r)
			return
		}
		rec, found, err := dataStore.LatestInstallReport(r.Context(), key)
		if err != nil {
			http.Error(w, "failed to load install report", http.StatusInternalServerError)
			return
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(rec)
	}
	serveListReports := func(w http.ResponseWriter, r *http.Request, rawKey string) {
		key, ok := NormalizeMachineKey(rawKey)
		if !ok {
			http.Error(w, "invalid machine key", http.StatusBadRequest)
			return
		}
		dataStore, ok := p.InstallReportTokens().(InstallReportDataStore)
		if !ok || dataStore == nil {
			http.NotFound(w, r)
			return
		}
		limit := maxInstallReportsPerMAC
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= maxInstallReportsPerMAC {
				limit = n
			}
		}
		list, err := dataStore.ListInstallReports(r.Context(), key, limit)
		if err != nil {
			http.Error(w, "failed to list install reports", http.StatusInternalServerError)
			return
		}
		if list == nil {
			list = []InstallReportSummary{}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(list)
	}
	serveReportByID := func(w http.ResponseWriter, r *http.Request, rawKey, rawID string) {
		key, ok := NormalizeMachineKey(rawKey)
		if !ok {
			http.Error(w, "invalid machine key", http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid report id", http.StatusBadRequest)
			return
		}
		dataStore, ok := p.InstallReportTokens().(InstallReportDataStore)
		if !ok || dataStore == nil {
			http.NotFound(w, r)
			return
		}
		rec, found, err := dataStore.GetInstallReport(r.Context(), key, id)
		if err != nil {
			http.Error(w, "failed to load install report", http.StatusInternalServerError)
			return
		}
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(rec)
	}
	mux.HandleFunc("GET /install-reports/latest", func(w http.ResponseWriter, r *http.Request) {
		serveLatestReport(w, r, r.URL.Query().Get("key"))
	})
	mux.HandleFunc("GET /install-reports/list", func(w http.ResponseWriter, r *http.Request) {
		serveListReports(w, r, r.URL.Query().Get("key"))
	})
	mux.HandleFunc("GET /install-reports/item", func(w http.ResponseWriter, r *http.Request) {
		serveReportByID(w, r, r.URL.Query().Get("key"), r.URL.Query().Get("id"))
	})
	mux.HandleFunc("GET /install-reports/{mac}", func(w http.ResponseWriter, r *http.Request) {
		serveLatestReport(w, r, r.PathValue("mac"))
	})
	mux.HandleFunc("GET /install-reports/{mac}/list", func(w http.ResponseWriter, r *http.Request) {
		serveListReports(w, r, r.PathValue("mac"))
	})
	mux.HandleFunc("GET /install-reports/{mac}/{id}", func(w http.ResponseWriter, r *http.Request) {
		serveReportByID(w, r, r.PathValue("mac"), r.PathValue("id"))
	})
	mux.HandleFunc("POST /install-reports/prune", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			MachineKey string `json:"machine_key"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		key, ok := NormalizeMachineKey(input.MachineKey)
		if !ok {
			http.Error(w, "invalid machine key", http.StatusBadRequest)
			return
		}
		pruner, ok := p.InstallReportTokens().(InstallReportPruner)
		if !ok || pruner == nil {
			http.Error(w, "install report pruning unavailable", http.StatusServiceUnavailable)
			return
		}
		deleted, keptID, err := pruner.PruneInstallReports(r.Context(), key)
		if err != nil {
			http.Error(w, "failed to prune install reports", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]int64{
			"deleted": deleted,
			"kept_id": keptID,
		})
	})
	mux.HandleFunc("POST /events/clear-machine", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			MachineKey string `json:"machine_key"`
			LegacyMAC  string `json:"legacy_mac"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		key, ok := NormalizeMachineKey(input.MachineKey)
		if !ok {
			http.Error(w, "invalid machine key", http.StatusBadRequest)
			return
		}
		legacyMAC := ""
		if strings.TrimSpace(input.LegacyMAC) != "" {
			normMAC, ok := NormalizeMAC(input.LegacyMAC)
			if !ok {
				http.Error(w, "invalid legacy mac", http.StatusBadRequest)
				return
			}
			legacyMAC = normMAC
		}
		deleter, ok := events.(MachineEventDeleter)
		if !ok || deleter == nil {
			http.Error(w, "event deletion unavailable", http.StatusServiceUnavailable)
			return
		}
		deleted, err := deleter.DeleteMachineEvents(r.Context(), key, legacyMAC)
		if err != nil {
			http.Error(w, "failed to clear machine events", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]int64{"deleted": deleted})
	})
	mux.HandleFunc("GET /transfers", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(transfers.List())
	})
	mux.HandleFunc("POST /transfers/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id <= 0 {
			http.Error(w, "invalid transfer id", http.StatusBadRequest)
			return
		}
		if !transfers.Cancel(id) {
			http.Error(w, "transfer not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"canceled": true})
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		_, hash := p.Current()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ready": true, "sha256": hash})
	})
	mux.HandleFunc("GET /menu", func(w http.ResponseWriter, _ *http.Request) {
		menu, _ := p.Current()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(menu)
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		if events == nil {
			http.Error(w, "event store unavailable", http.StatusServiceUnavailable)
			return
		}
		limit := 30
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				http.Error(w, "invalid limit", http.StatusBadRequest)
				return
			}
			limit = n
		}
		if limit > 1000 {
			limit = 1000
		}
		var beforeTime *time.Time
		if raw := r.URL.Query().Get("before_time"); raw != "" {
			t, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				t, err = time.Parse(time.RFC3339, raw)
			}
			if err != nil {
				http.Error(w, "invalid before_time", http.StatusBadRequest)
				return
			}
			beforeTime = &t
		}
		var beforeID int64
		if raw := r.URL.Query().Get("before_id"); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id < 0 {
				http.Error(w, "invalid before_id", http.StatusBadRequest)
				return
			}
			beforeID = id
		}
		mac := strings.TrimSpace(r.URL.Query().Get("mac"))
		machineKey := strings.TrimSpace(r.URL.Query().Get("machine_key"))
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		var rows []Event
		var err error
		if machineKey != "" {
			if fr, ok := events.(EventFilterReader); ok {
				rows, err = fr.RecentPagedFilter(limit, beforeTime, beforeID, mac, machineKey, q)
			} else {
				rows, err = events.RecentPaged(limit, beforeTime, beforeID, mac)
			}
		} else if q != "" {
			if sr, ok := events.(EventSearchReader); ok {
				rows, err = sr.RecentPagedQuery(limit, beforeTime, beforeID, mac, q)
			} else {
				rows, err = events.RecentPaged(limit, beforeTime, beforeID, mac)
			}
		} else {
			rows, err = events.RecentPaged(limit, beforeTime, beforeID, mac)
		}
		if err != nil {
			http.Error(w, "event store unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	})
	mux.HandleFunc("POST /publish", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMenuSize+1))
		if err != nil {
			http.Error(w, "menu too large", 413)
			return
		}
		hash, err := p.Publish(body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"sha256": hash})
	})
	return mux
}

// ControlHandlerWithUbuntuSource exposes verified source metadata only on the local control socket.
func ControlHandlerWithUbuntuSource(p *Publisher, events EventReader, transfers *Transfers, journal *Journal, assets *AutoinstallAssets, source *UbuntuSource) http.Handler {
	var registry *UbuntuRegistry
	if source != nil {
		registry = NewUbuntuRegistry(os.Getenv("OMB_BOOT_UBUNTU_REGISTRY"), filepath.Dir(source.assetDir))
	}
	return ControlHandlerWithUbuntuRegistry(p, events, transfers, journal, assets, source, registry)
}

func ControlHandlerWithUbuntuRegistry(p *Publisher, events EventReader, transfers *Transfers, journal *Journal, assets *AutoinstallAssets, source *UbuntuSource, registry *UbuntuRegistry) http.Handler {
	mux := controlMux(p, events, transfers, assets)
	handleJournal(mux, journal)
	mux.HandleFunc("GET /ubuntu/legacy", func(w http.ResponseWriter, r *http.Request) {
		if registry == nil {
			http.Error(w, "legacy Ubuntu source unavailable", http.StatusServiceUnavailable)
			return
		}
		config, err := registry.legacy()
		if err != nil {
			http.Error(w, "legacy Ubuntu source unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(config)
	})
	mux.HandleFunc("GET /ubuntu/sources/{id}/{digest}", func(w http.ResponseWriter, r *http.Request) {
		idText, digest := r.PathValue("id"), r.PathValue("digest")
		if registry == nil || !canonicalPositiveID(idText) || !validSHA256(digest) {
			http.Error(w, "Ubuntu source metadata unavailable", http.StatusServiceUnavailable)
			return
		}
		id, _ := strconv.ParseInt(idText, 10, 64)
		verified, err := registry.source(id, digest)
		if err != nil {
			http.Error(w, "Ubuntu source metadata unavailable", http.StatusServiceUnavailable)
			return
		}
		catalog, err := verified.Catalog()
		if err != nil {
			http.Error(w, "Ubuntu source metadata unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(catalog)
	})
	mux.HandleFunc("GET /ubuntu/location", func(w http.ResponseWriter, r *http.Request) {
		if source == nil || source.ISOPath() == "" {
			http.Error(w, "Ubuntu ISO location unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]string{"path": source.ISOPath()})
	})
	mux.HandleFunc("GET /ubuntu/source", func(w http.ResponseWriter, r *http.Request) {
		catalog, err := source.Catalog()
		if err != nil {
			http.Error(w, "Ubuntu source metadata unavailable", http.StatusServiceUnavailable)
			return
		}
		data, err := json.Marshal(catalog)
		if err != nil || len(data) > 64*1024 {
			http.Error(w, "Ubuntu source metadata invalid", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
	return mux
}
