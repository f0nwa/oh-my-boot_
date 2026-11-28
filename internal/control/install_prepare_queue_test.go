package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func waitQueues(t *testing.T, s *Server) {
	t.Helper()
	if !s.installPrepareManager().WaitIdle(5 * time.Second) {
		t.Fatalf("install prepare queue did not become idle")
	}
	if !s.imageInspectManager().WaitIdle(5 * time.Second) {
		t.Fatalf("image inspect queue did not become idle")
	}
}

func TestInstallPrepareManagerFIFODeduplicateCancelDismiss(t *testing.T) {
	mgr := NewInstallPrepareManager()
	started1 := make(chan struct{})
	release1 := make(chan struct{})
	started2 := make(chan struct{})
	release2 := make(chan struct{})

	j1, added1 := mgr.Enqueue(Installation{ID: 10, Title: "Win11 Pro"}, "admin", func(ctx context.Context, setStage func(string)) error {
		setStage("winpe")
		close(started1)
		<-release1
		return nil
	})
	if !added1 {
		t.Fatalf("expected first job to be enqueued")
	}
	<-started1

	// Duplicate of active job must not be enqueued twice.
	j1Dup, added1Dup := mgr.Enqueue(Installation{ID: 10, Title: "Win11 Pro"}, "admin", func(ctx context.Context, setStage func(string)) error {
		return nil
	})
	if added1Dup || j1Dup.ID != j1.ID {
		t.Fatalf("expected active duplicate to return existing job %s, got added=%v id=%s", j1.ID, added1Dup, j1Dup.ID)
	}

	j2, added2 := mgr.Enqueue(Installation{ID: 20, Title: "Win10 LTSC"}, "admin", func(ctx context.Context, setStage func(string)) error {
		setStage("iso")
		close(started2)
		<-release2
		return errors.New("Не удалось подготовить ISO")
	})
	if !added2 {
		t.Fatalf("expected second job to be enqueued")
	}

	// Duplicate of queued job must not be enqueued twice.
	if _, added2Dup := mgr.Enqueue(Installation{ID: 20, Title: "Win10 LTSC"}, "admin", func(ctx context.Context, setStage func(string)) error { return nil }); added2Dup {
		t.Fatalf("expected queued duplicate to be rejected")
	}

	j3, added3 := mgr.Enqueue(Installation{ID: 30, Title: "Ubuntu 24.04"}, "admin", func(ctx context.Context, setStage func(string)) error {
		t.Errorf("canceled job must not run")
		return nil
	})
	if !added3 {
		t.Fatalf("expected third job to be enqueued")
	}

	// Cannot cancel running job.
	if found, canceled := mgr.Cancel(j1.ID); !found || canceled {
		t.Fatalf("expected running job cancel=(true,false), got (%v,%v)", found, canceled)
	}
	// Can cancel queued job.
	if found, canceled := mgr.Cancel(j3.ID); !found || !canceled {
		t.Fatalf("expected queued job cancel=(true,true), got (%v,%v)", found, canceled)
	}

	snapRU := mgr.Snapshot("ru")
	if snapRU.Active == nil || snapRU.Active.ID != j1.ID || snapRU.Active.StageLabel != "Сборка WinPE с драйверами" {
		t.Fatalf("unexpected active snapshot: %+v", snapRU.Active)
	}
	if snapRU.QueuedCount != 1 || snapRU.Queue[0].ID != j2.ID {
		t.Fatalf("unexpected queue snapshot: %+v", snapRU.Queue)
	}

	snapEN := mgr.Snapshot("en")
	if snapEN.Active == nil || snapEN.Active.StageLabel != "Building WinPE with drivers" {
		t.Fatalf("expected English stage label, got %+v", snapEN.Active)
	}

	close(release1)
	<-started2
	close(release2)

	if !mgr.WaitIdle(5 * time.Second) {
		t.Fatalf("manager did not become idle")
	}

	finalSnap := mgr.Snapshot("ru")
	if finalSnap.Active != nil || len(finalSnap.Queue) != 0 {
		t.Fatalf("expected idle manager, got active=%v queue=%d", finalSnap.Active, len(finalSnap.Queue))
	}
	if len(finalSnap.Recent) != 2 {
		t.Fatalf("expected 2 recent entries, got %d", len(finalSnap.Recent))
	}
	if finalSnap.Recent[0].ID != j2.ID || finalSnap.Recent[0].State != "error" {
		t.Fatalf("expected latest recent to be j2 error, got %+v", finalSnap.Recent[0])
	}
	if finalSnap.Recent[1].ID != j1.ID || finalSnap.Recent[1].State != "done" {
		t.Fatalf("expected second recent to be j1 done, got %+v", finalSnap.Recent[1])
	}

	if !mgr.Dismiss(j1.ID) {
		t.Fatalf("expected dismiss of j1 to succeed")
	}
	if len(mgr.Snapshot("ru").Recent) != 1 {
		t.Fatalf("expected 1 recent entry after dismiss")
	}
}

func TestInstallPrepareEndpointsAndSSRBar(t *testing.T) {
	srv, _, _ := recoveryServer("admin")
	h := srv.Handler()

	// Script endpoint
	scriptRec := httptest.NewRecorder()
	h.ServeHTTP(scriptRec, httptest.NewRequest(http.MethodGet, "/assets/install-prepare.js", nil))
	if scriptRec.Code != http.StatusOK || !strings.Contains(scriptRec.Body.String(), "/installations/prepare/status") {
		t.Fatalf("expected install-prepare.js 200, got %d", scriptRec.Code)
	}

	// Put a blocking active job and a queued job into the queue to verify SSR bar and API.
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	mgr := srv.installPrepareManager()
	activeJob, _ := mgr.Enqueue(Installation{ID: 101, Title: "Win11 Active"}, "admin", func(ctx context.Context, setStage func(string)) error {
		setStage("winpe")
		close(started)
		<-release
		return nil
	})
	<-started
	queuedJob, _ := mgr.Enqueue(Installation{ID: 102, Title: "Win10 Queued"}, "admin", func(ctx context.Context, setStage func(string)) error {
		return nil
	})

	// SSR on /installations renders #install-prepare-bar visible with active and queued items.
	pageRec := httptest.NewRecorder()
	h.ServeHTTP(pageRec, accountRequest(http.MethodGet, "/installations", nil))
	if pageRec.Code != http.StatusOK {
		t.Fatalf("GET /installations = %d", pageRec.Code)
	}
	body := pageRec.Body.String()
	if !strings.Contains(body, `id="install-prepare-bar"`) || strings.Contains(body, `data-initial-busy="1" hidden`) {
		t.Fatalf("expected visible #install-prepare-bar in SSR HTML")
	}
	if !strings.Contains(body, "Win11 Active") || !strings.Contains(body, "Win10 Queued") || !strings.Contains(body, "Сборка WinPE с драйверами") {
		t.Fatalf("expected active and queued jobs in SSR bar")
	}
	wantSig := `data-initial-sig="a:` + activeJob.ID + `:winpe|q:` + queuedJob.ID + `"`
	if !strings.Contains(body, wantSig) {
		t.Fatalf("expected %s in SSR #install-prepare-bar", wantSig)
	}
	if !strings.Contains(body, `data-prepare-timer data-elapsed-sec="`) {
		t.Fatalf("expected SSR timer attributes in #install-prepare-main")
	}

	// Status JSON endpoint
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, accountRequest(http.MethodGet, "/installations/prepare/status", nil))
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /installations/prepare/status = %d", stRec.Code)
	}
	var snap InstallPrepareSnapshot
	if err := json.Unmarshal(stRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if snap.Active == nil || snap.Active.ID != activeJob.ID || snap.QueuedCount != 1 || snap.Queue[0].ID != queuedJob.ID {
		t.Fatalf("unexpected status JSON: %+v", snap)
	}

	// Cancel running job -> 409
	form := url.Values{"csrf": {"test-csrf"}}
	c1Req := accountRequest(http.MethodPost, "/installations/prepare/"+activeJob.ID+"/cancel", form)
	c1Req.Header.Set("Accept", "application/json")
	c1Rec := httptest.NewRecorder()
	h.ServeHTTP(c1Rec, c1Req)
	if c1Rec.Code != http.StatusConflict {
		t.Fatalf("cancel running job = %d, want 409", c1Rec.Code)
	}

	// Cancel queued job -> 200
	c2Req := accountRequest(http.MethodPost, "/installations/prepare/"+queuedJob.ID+"/cancel", form)
	c2Req.Header.Set("Accept", "application/json")
	c2Rec := httptest.NewRecorder()
	h.ServeHTTP(c2Rec, c2Req)
	if c2Rec.Code != http.StatusOK {
		t.Fatalf("cancel queued job = %d, want 200", c2Rec.Code)
	}
}

func TestInstallPrepareManagerCancelForInstallation(t *testing.T) {
	mgr := NewInstallPrepareManager()
	activeStarted := make(chan struct{})
	activeCanceled := make(chan struct{})

	_, ok := mgr.Enqueue(Installation{ID: 10, Title: "Active"}, "admin", func(ctx context.Context, _ func(string)) error {
		close(activeStarted)
		<-ctx.Done()
		close(activeCanceled)
		return ctx.Err()
	})
	if !ok {
		t.Fatal("failed to enqueue active")
	}
	_, ok = mgr.Enqueue(Installation{ID: 20, Title: "Queued"}, "admin", func(context.Context, func(string)) error {
		return nil
	})
	if !ok {
		t.Fatal("failed to enqueue queued")
	}

	<-activeStarted
	mgr.CancelForInstallation(20)
	snap := mgr.Snapshot("ru")
	if snap.QueuedCount != 0 {
		t.Fatalf("expected queued job for installation 20 to be removed, got %+v", snap.Queue)
	}

	mgr.CancelForInstallation(10)
	select {
	case <-activeCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected active job for installation 10 to be canceled")
	}
	if !mgr.WaitIdle(2 * time.Second) {
		t.Fatal("manager did not become idle")
	}
}
