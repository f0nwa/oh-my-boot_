package control

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"omb/internal/boot"
	"omb/internal/network"
)

func TestAfterInstallSyncNormalizeAndPolicyBuild(t *testing.T) {
	// Normalization and validation.
	if got, err := normalizeAfterInstallSetting(""); err != nil || got != AfterInstallInherit {
		t.Fatalf("empty setting: got %q, err=%v", got, err)
	}
	if _, err := normalizeAfterInstallSetting("invalid"); err == nil {
		t.Fatalf("expected error for invalid override")
	}

	// Service WinPE forces both to inherit.
	svc := normalizeInstallationAfterInstall(Installation{
		AfterInstallServer: AfterInstallOn,
		AfterInstallClient: AfterInstallOn,
	}, BootProfile{Kind: BootProfileWinPEISO}, nil)
	if svc.AfterInstallServer != AfterInstallInherit || svc.AfterInstallClient != AfterInstallInherit {
		t.Fatalf("service WinPE should force inherit, got %+v", svc)
	}

	// Windows without answer or driver-answer forces client to inherit, keeps server.
	winNoAns := normalizeInstallationAfterInstall(Installation{
		AfterInstallServer: AfterInstallOff,
		AfterInstallClient: AfterInstallOn,
	}, BootProfile{Kind: BootProfileWindowsISO}, nil)
	if winNoAns.AfterInstallServer != AfterInstallOff || winNoAns.AfterInstallClient != AfterInstallInherit {
		t.Fatalf("Windows without answer: got %+v", winNoAns)
	}

	// Windows with driver config containing answer keeps client=on.
	winDrvAns := normalizeInstallationAfterInstall(Installation{
		DriverConfigID:     4,
		AfterInstallServer: AfterInstallOn,
		AfterInstallClient: AfterInstallOn,
	}, BootProfile{Kind: BootProfileWindowsISO}, []DriverConfig{{ID: 4, AnswerID: 9}})
	if winDrvAns.AfterInstallClient != AfterInstallOn {
		t.Fatalf("Windows with driver answer should keep client=on, got %+v", winDrvAns)
	}

	// buildAfterInstallPolicy maps global + per-installation fields.
	cfg := network.Config{
		AfterInstallServerMode:      network.AfterInstallServerDisk,
		AfterInstallPauseSeconds:    7,
		AfterInstallClientUEFIFirst: true,
	}
	profiles := []BootProfile{
		{ID: 1, Kind: BootProfileWindowsISO},
		{ID: 2, Kind: BootProfileWinPEISO},
		{ID: 3, Kind: BootProfileUbuntuISO},
	}
	installs := []Installation{
		{ID: 10, BootProfileID: 1, Title: "Win11", AfterInstallServer: AfterInstallOn, AfterInstallClient: AfterInstallOff},
		{ID: 11, BootProfileID: 2, Title: "Strelec"},
		{ID: 12, BootProfileID: 3, Title: "Ubuntu", AfterInstallServer: AfterInstallOff, AfterInstallClient: AfterInstallOn},
	}
	pol := buildAfterInstallPolicy(cfg, installs, profiles)
	if pol.ServerMode != boot.AfterInstallServerDisk || pol.PauseSeconds != 7 || pol.LocalBootWindowMinutes != 60 || !pol.ClientUEFIFirst {
		t.Fatalf("global policy mismatch: %+v", pol)
	}
	cfg.AfterInstallLocalBootWindowMinutes = 120
	if got := buildAfterInstallPolicy(cfg, installs, profiles).LocalBootWindowMinutes; got != 120 {
		t.Fatalf("configured boot window = %d, want 120", got)
	}
	if !pol.Installations[11].IsService || pol.Installations[10].IsService {
		t.Fatalf("IsService mismatch: %+v", pol.Installations)
	}
	if pol.Installations[10].Server != boot.AfterInstallOn || pol.Installations[10].Client != boot.AfterInstallOff {
		t.Fatalf("install 10 mismatch: %+v", pol.Installations[10])
	}
	if pol.Installations[12].Server != boot.AfterInstallOff || pol.Installations[12].Client != boot.AfterInstallOn {
		t.Fatalf("install 12 mismatch: %+v", pol.Installations[12])
	}
}

func TestAfterInstallSyncPushesPolicyAndMarksToBoot(t *testing.T) {
	dir := t.TempDir()
	pub, err := boot.NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	aiMgr := boot.NewAfterInstallManager(filepath.Join(dir, "after-install.json"))
	pub.SetAfterInstall(aiMgr)
	pub.SetLocalBootStore(boot.NewMemoryLocalBootStore())

	sock := filepath.Join(dir, "boot.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: boot.ControlHandler(pub, nil, nil)}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })

	client := NewBootClient(sock)
	policy := boot.AfterInstallPolicy{
		ServerMode:      boot.AfterInstallServerPause,
		PauseSeconds:    5,
		ClientUEFIFirst: true,
		Installations: map[int64]boot.AfterInstallInstallationPolicy{
			7: {ID: 7, Title: "Ubuntu", Server: boot.AfterInstallOn, Client: boot.AfterInstallInherit},
		},
	}
	if err := client.SetAfterInstallPolicy(context.Background(), policy); err != nil {
		t.Fatalf("SetAfterInstallPolicy: %v", err)
	}
	got := aiMgr.Current()
	if got.PauseSeconds != 5 || !got.ClientUEFIFirst || got.Installations[7].Title != "Ubuntu" {
		t.Fatalf("policy not synced: %+v", got)
	}

	if err := client.SetLocalBootMark(context.Background(), "mac:52:54:00:aa:bb:cc", "52:54:00:aa:bb:cc", "admin"); err != nil {
		t.Fatalf("SetLocalBootMark: %v", err)
	}
	marks, err := client.LocalBootMarks(context.Background())
	if err != nil || len(marks) != 1 || marks[0].MAC != "52:54:00:aa:bb:cc" || marks[0].SetBy != "admin" {
		t.Fatalf("LocalBootMarks: %+v err=%v", marks, err)
	}
	if err := client.ClearLocalBootMark(context.Background(), "mac:52:54:00:aa:bb:cc"); err != nil {
		t.Fatalf("ClearLocalBootMark: %v", err)
	}
	marks, err = client.LocalBootMarks(context.Background())
	if err != nil || len(marks) != 0 {
		t.Fatalf("expected empty marks after clear, got %+v err=%v", marks, err)
	}
}

func TestSystemEventMonitorResyncsAfterInstallOnBootRecovery(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "boot.sock")
	var bootUp atomic.Bool
	var policyPutCount atomic.Int32

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, r *http.Request) {
		if !bootUp.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]\n"))
	})
	mux.HandleFunc("PUT /after-install/policy", func(w http.ResponseWriter, r *http.Request) {
		policyPutCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })

	store := &sysEventTestStore{
		authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
	}
	mon := NewSystemEventMonitor(&Server{
		Store: store,
		Boot:  NewBootClient(sock),
	})
	now := time.Date(2026, 11, 28, 3, 0, 0, 0, time.UTC)

	// 1. Boot is down -> serviceUp becomes false, no policy PUT.
	mon.CheckOnce(context.Background(), now)
	if policyPutCount.Load() != 0 {
		t.Fatalf("unexpected policy PUT while boot down: %d", policyPutCount.Load())
	}

	// 2. Boot recovers -> SyncBootAfterInstall is triggered once.
	bootUp.Store(true)
	mon.CheckOnce(context.Background(), now.Add(30*time.Second))
	if policyPutCount.Load() != 1 {
		t.Fatalf("expected 1 policy PUT on boot recovery, got %d", policyPutCount.Load())
	}

	// 3. Steady healthy tick -> no redundant policy PUT.
	mon.CheckOnce(context.Background(), now.Add(60*time.Second))
	if policyPutCount.Load() != 1 {
		t.Fatalf("expected no extra policy PUT on steady tick, got %d", policyPutCount.Load())
	}
}

type failingAfterInstallStore struct {
	authOnlyStore
	installErr error
	profileErr error
}

func (f failingAfterInstallStore) Installations(context.Context) ([]Installation, error) {
	if f.installErr != nil {
		return nil, f.installErr
	}
	return nil, nil
}

func (f failingAfterInstallStore) BootProfiles(context.Context) ([]BootProfile, error) {
	if f.profileErr != nil {
		return nil, f.profileErr
	}
	return nil, nil
}

func TestSyncBootAfterInstallSkipsPushOnAgentOrStoreError(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "boot.sock")
	var putCount atomic.Int32

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /after-install/policy", func(w http.ResponseWriter, r *http.Request) {
		putCount.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { _ = srv.Close() })

	bootClient := NewBootClient(sock)
	downAgent := NewAgentClient(filepath.Join(dir, "missing-agent.sock"))

	// 1. Agent.Config failure -> error returned, no PUT to omb-boot.
	sAgentFail := &Server{
		Store: failingAfterInstallStore{authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}}},
		Agent: downAgent,
		Boot:  bootClient,
	}
	if err := sAgentFail.SyncBootAfterInstall(context.Background()); err == nil {
		t.Fatalf("expected error when Agent.Config fails")
	}

	// 2. Store.Installations failure -> error returned, no PUT to omb-boot.
	sInstallFail := &Server{
		Store: failingAfterInstallStore{
			authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
			installErr:    errors.New("db unavailable"),
		},
		Boot: bootClient,
	}
	if err := sInstallFail.SyncBootAfterInstall(context.Background()); err == nil {
		t.Fatalf("expected error when Store.Installations fails")
	}

	// 3. Store.BootProfiles failure -> error returned, no PUT to omb-boot.
	sProfileFail := &Server{
		Store: failingAfterInstallStore{
			authOnlyStore: authOnlyStore{user: User{ID: 1, Role: "admin", Enabled: true}},
			profileErr:    errors.New("db unavailable"),
		},
		Boot: bootClient,
	}
	if err := sProfileFail.SyncBootAfterInstall(context.Background()); err == nil {
		t.Fatalf("expected error when Store.BootProfiles fails")
	}

	if putCount.Load() != 0 {
		t.Fatalf("expected 0 PUT /after-install/policy calls on errors, got %d", putCount.Load())
	}
}
