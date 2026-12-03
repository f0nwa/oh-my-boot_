package peercred

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRestrictListenerAllowsMatchingUIDAndRejectsOthers(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "test.sock")
	base, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer base.Close()

	var (
		mu         sync.Mutex
		currentUID uint32 = 1001
		uidErr     error
	)
	setPeer := func(uid uint32, err error) {
		mu.Lock()
		currentUID = uid
		uidErr = err
		mu.Unlock()
	}

	ln := restrictListener(base, func(net.Conn) (uint32, error) {
		mu.Lock()
		defer mu.Unlock()
		return currentUID, uidErr
	}, 0, 1001)

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "ok")
		}),
		ReadHeaderTimeout: 2 * time.Second,
	}
	defer srv.Close()
	go func() { _ = srv.Serve(ln) }()

	newClient := func() *http.Client {
		return &http.Client{
			Timeout: 2 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
				DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
					return net.Dial("unix", sock)
				},
			},
		}
	}

	// Allowed UID (1001) succeeds.
	resp, err := newClient().Get("http://localhost/")
	if err != nil {
		t.Fatalf("allowed uid 1001 failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("unexpected response for allowed uid: %d %q", resp.StatusCode, string(body))
	}

	// Allowed UID (0 / root) succeeds.
	setPeer(0, nil)
	resp, err = newClient().Get("http://localhost/")
	if err != nil {
		t.Fatalf("allowed uid 0 failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status for root: %d", resp.StatusCode)
	}

	// Unauthorized UID (2002) is rejected (connection closed).
	setPeer(2002, nil)
	resp, err = newClient().Get("http://localhost/")
	if err == nil {
		resp.Body.Close()
		t.Fatalf("expected unauthorized uid 2002 to be rejected, got HTTP %d", resp.StatusCode)
	}

	// Error reading peer credentials fails closed.
	setPeer(0, errors.New("getsockopt failed"))
	resp, err = newClient().Get("http://localhost/")
	if err == nil {
		resp.Body.Close()
		t.Fatalf("expected credential lookup error to fail closed, got HTTP %d", resp.StatusCode)
	}

	// Listener still accepts valid connections after rejections.
	setPeer(1001, nil)
	resp, err = newClient().Get("http://localhost/")
	if err != nil {
		t.Fatalf("allowed uid after rejection failed: %v", err)
	}
	resp.Body.Close()
}

func TestResolveAllowedUIDs(t *testing.T) {
	uids, err := ResolveAllowedUIDs("root")
	if err != nil {
		t.Fatalf("ResolveAllowedUIDs(root): %v", err)
	}
	if len(uids) != 1 || uids[0] != 0 {
		t.Fatalf("expected [0], got %v", uids)
	}

	if _, err := ResolveAllowedUIDs("omb-nonexistent-user-xyz-99999"); err == nil {
		t.Fatal("expected error for unknown user")
	}

	if _, err := ResolveAllowedUIDs(); err == nil {
		t.Fatal("expected error for empty username list")
	}
}
