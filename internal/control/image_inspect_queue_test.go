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

func TestImageInspectManagerFIFODeduplicateCancelDismiss(t *testing.T) {
	mgr := NewImageInspectManager()
	started1 := make(chan struct{})
	release1 := make(chan struct{})

	j1, added1 := mgr.Enqueue(ImageInspectJob{Kind: "iso", StorageID: 1, Path: "win11.iso", Title: "win11.iso"}, func(ctx context.Context) (ImageInspectResult, error) {
		close(started1)
		<-release1
		return ImageInspectResult{ResultKind: "windows", ResultURL: "/installations/new?storage_id=1&path=win11.iso", Summary: "Windows ISO"}, nil
	})
	if !added1 {
		t.Fatalf("expected first inspect job to be enqueued")
	}
	<-started1

	// Duplicate active key is ignored.
	j1Dup, addedDup := mgr.Enqueue(ImageInspectJob{Kind: "iso", StorageID: 1, Path: "win11.iso"}, func(ctx context.Context) (ImageInspectResult, error) {
		return ImageInspectResult{}, nil
	})
	if addedDup || j1Dup.ID != j1.ID {
		t.Fatalf("expected active duplicate to return %s, got added=%v id=%s", j1.ID, addedDup, j1Dup.ID)
	}

	j2, added2 := mgr.Enqueue(ImageInspectJob{Kind: "boot_wim", StorageID: 1, Path: "boot.wim", Title: "boot.wim"}, func(ctx context.Context) (ImageInspectResult, error) {
		return ImageInspectResult{}, errors.New("Не удалось проверить boot.wim")
	})
	if !added2 {
		t.Fatalf("expected second inspect job to be enqueued")
	}

	j3, added3 := mgr.Enqueue(ImageInspectJob{Kind: "install_wim", StorageID: 1, Path: "install.wim", Title: "install.wim"}, func(ctx context.Context) (ImageInspectResult, error) {
		t.Errorf("canceled inspect job must not run")
		return ImageInspectResult{}, nil
	})
	if !added3 {
		t.Fatalf("expected third inspect job to be enqueued")
	}

	if found, canceled := mgr.Cancel(j1.ID); !found || canceled {
		t.Fatalf("expected running cancel=(true,false), got (%v,%v)", found, canceled)
	}
	if found, canceled := mgr.Cancel(j3.ID); !found || !canceled {
		t.Fatalf("expected queued cancel=(true,true), got (%v,%v)", found, canceled)
	}

	snap := mgr.Snapshot("ru")
	if snap.ISOState(1, "win11.iso") != "running" {
		t.Fatalf("expected ISOState=running, got %q", snap.ISOState(1, "win11.iso"))
	}
	if snap.QueuedCount != 1 || snap.Queue[0].ID != j2.ID {
		t.Fatalf("unexpected queue: %+v", snap.Queue)
	}

	close(release1)
	if !mgr.WaitIdle(5 * time.Second) {
		t.Fatalf("inspect manager did not become idle")
	}

	finalSnap := mgr.Snapshot("ru")
	if len(finalSnap.Recent) != 2 {
		t.Fatalf("expected 2 recent inspect jobs, got %d", len(finalSnap.Recent))
	}
	if finalSnap.Recent[0].ID != j2.ID || finalSnap.Recent[0].State != "error" {
		t.Fatalf("expected j2 error first, got %+v", finalSnap.Recent[0])
	}
	if finalSnap.Recent[1].ID != j1.ID || finalSnap.Recent[1].State != "done" || finalSnap.Recent[1].ResultURL == "" {
		t.Fatalf("expected j1 done with result_url, got %+v", finalSnap.Recent[1])
	}
	if !mgr.Dismiss(j1.ID) || len(mgr.Snapshot("ru").Recent) != 1 {
		t.Fatalf("expected dismiss of j1 to leave 1 recent entry")
	}
}

func TestImageInspectEndpointsAndSSROnImagesAndNewInstallation(t *testing.T) {
	srv, _, _ := recoveryServer("admin")
	h := srv.Handler()

	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	mgr := srv.imageInspectManager()
	activeJob, _ := mgr.Enqueue(ImageInspectJob{Kind: "iso", StorageID: 2, Path: "ubuntu.iso", Title: "ubuntu.iso"}, func(ctx context.Context) (ImageInspectResult, error) {
		close(started)
		<-release
		return ImageInspectResult{ResultKind: "ubuntu", Summary: "Ubuntu Desktop"}, nil
	})
	<-started
	queuedJob, _ := mgr.Enqueue(ImageInspectJob{Kind: "boot_wim", StorageID: 2, Path: "boot.wim", Title: "boot.wim"}, func(ctx context.Context) (ImageInspectResult, error) {
		return ImageInspectResult{ResultKind: "ready", Summary: "Готово"}, nil
	})

	// SSR on /installations/new renders #image-inspect-bar visible
	newRec := httptest.NewRecorder()
	h.ServeHTTP(newRec, accountRequest(http.MethodGet, "/installations/new", nil))
	if newRec.Code != http.StatusOK {
		t.Fatalf("GET /installations/new = %d", newRec.Code)
	}
	if !strings.Contains(newRec.Body.String(), `id="image-inspect-bar"`) || !strings.Contains(newRec.Body.String(), "ubuntu.iso") {
		t.Fatalf("expected active inspect bar on /installations/new")
	}

	// Status JSON endpoint
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, accountRequest(http.MethodGet, "/images/inspect/status", nil))
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /images/inspect/status = %d", stRec.Code)
	}
	var snap ImageInspectSnapshot
	if err := json.Unmarshal(stRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode inspect status: %v", err)
	}
	if snap.Active == nil || snap.Active.ID != activeJob.ID || snap.QueuedCount != 1 || snap.Queue[0].ID != queuedJob.ID {
		t.Fatalf("unexpected inspect status JSON: %+v", snap)
	}

	// Cancel queued inspect job
	form := url.Values{"csrf": {"test-csrf"}}
	cReq := accountRequest(http.MethodPost, "/images/inspect/"+queuedJob.ID+"/cancel", form)
	cReq.Header.Set("Accept", "application/json")
	cRec := httptest.NewRecorder()
	h.ServeHTTP(cRec, cReq)
	if cRec.Code != http.StatusOK {
		t.Fatalf("cancel queued inspect job = %d, want 200", cRec.Code)
	}
}
