//go:build linux

package peercred

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestrictListenerLinuxSO_PEERCRED(t *testing.T) {
	myUID := uint32(os.Getuid())
	otherUID := myUID + 1

	for _, tc := range []struct {
		name        string
		allowedUID  uint32
		expectAllow bool
	}{
		{name: "allows current process uid", allowedUID: myUID, expectAllow: true},
		{name: "rejects mismatched uid", allowedUID: otherUID, expectAllow: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock := filepath.Join(t.TempDir(), "linux.sock")
			base, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatalf("listen unix: %v", err)
			}
			defer base.Close()

			ln := RestrictListener(base, tc.allowedUID)
			srv := &http.Server{
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, "ok")
				}),
				ReadHeaderTimeout: 2 * time.Second,
			}
			defer srv.Close()
			go func() { _ = srv.Serve(ln) }()

			client := &http.Client{
				Timeout: 2 * time.Second,
				Transport: &http.Transport{
					DisableKeepAlives: true,
					DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
						return net.Dial("unix", sock)
					},
				},
			}
			resp, err := client.Get("http://localhost/")
			if tc.expectAllow {
				if err != nil {
					t.Fatalf("expected allowed connection, got error: %v", err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("expected 200, got %d", resp.StatusCode)
				}
			} else if err == nil {
				resp.Body.Close()
				t.Fatalf("expected rejected connection, got HTTP %d", resp.StatusCode)
			}
		})
	}
}
