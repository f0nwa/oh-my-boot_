package boot

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type failingStore struct{}

func (failingStore) Insert(context.Context, Event) error { return errors.New("database unavailable") }

type blockedStore struct{ started chan struct{} }

func (s blockedStore) Insert(ctx context.Context, _ Event) error {
	select {
	case s.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestRecorderFallsBackWithoutBreakingMenu(t *testing.T) {
	var logs bytes.Buffer
	recorder := NewRecorder(failingStore{}, log.New(&logs, "", 0))
	handler, err := NewHandler(t.TempDir(), []byte("#!ipxe\necho test\n"), recorder.Record)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/boot/menu.ipxe", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("menu status = %d", response.Code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := recorder.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "database unavailable") || !strings.Contains(logs.String(), "kind=menu") {
		t.Fatalf("missing fallback event: %q", logs.String())
	}
}

func TestRecorderDoesNotWaitForBlockedStore(t *testing.T) {
	store := blockedStore{started: make(chan struct{}, 1)}
	recorder := NewRecorder(store, log.New(os.Stderr, "", 0))
	recorder.Record(Event{Kind: "menu", At: time.Now()})
	select {
	case <-store.started:
	case <-time.After(time.Second):
		t.Fatal("worker never reached store")
	}
	start := time.Now()
	recorder.Record(Event{Kind: "asset", At: time.Now()})
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("record blocked for %s", elapsed)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := recorder.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close = %v, want canceled context", err)
	}
}

type memoryEventStore struct {
	events []Event
}

func (s *memoryEventStore) Insert(_ context.Context, ev Event) error {
	s.events = append(s.events, ev)
	return nil
}

func TestRecorderPropagatesHardwareMachineKey(t *testing.T) {
	store := &memoryEventStore{}
	recorder := NewRecorder(store, log.New(os.Stderr, "", 0))
	mac := "52:54:00:11:22:33"
	recorder.lookupMAC = func(ip string) string {
		if ip == "192.0.2.50" {
			return mac
		}
		return ""
	}

	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	keyA := "uuid:11111111-2222-3333-4444-555555555555"
	keyB := "uuid:aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	// 1. Initial menu arrives before /boot/hello -> falls back to mac:<mac>.
	recorder.Record(Event{Kind: "menu", Path: "/boot/menu.ipxe", RemoteAddr: "192.0.2.50:40001", At: t0})
	// 2. /boot/hello establishes hardware machine_key for this MAC/IP.
	recorder.Record(Event{Kind: "hello", Path: "/boot/hello?mac=" + mac, RemoteAddr: "192.0.2.50:40002", MAC: mac, MachineKey: keyA, At: t0.Add(time.Second)})
	// 3. Subsequent asset download (no MAC/MachineKey in URL) inherits keyA.
	recorder.Record(Event{Kind: "asset", Path: "/assets/windows/wimboot", RemoteAddr: "192.0.2.50:40003", At: t0.Add(5 * time.Second)})
	// 4. Shared USB-Ethernet adapter switches to machine B -> asset inherits keyB.
	recorder.Record(Event{Kind: "hello", Path: "/boot/hello?mac=" + mac, RemoteAddr: "192.0.2.50:40004", MAC: mac, MachineKey: keyB, At: t0.Add(2 * time.Minute)})
	recorder.Record(Event{Kind: "asset", Path: "/assets/windows-driver-wims/abc/boot.wim", RemoteAddr: "192.0.2.50:40005", At: t0.Add(2*time.Minute + 5*time.Second)})
	// 5. After TTL expires, an asset without a fresh hello falls back to mac:<mac>.
	recorder.Record(Event{Kind: "asset", Path: "/assets/windows/wimboot", RemoteAddr: "192.0.2.50:40006", At: t0.Add(40 * time.Minute)})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := recorder.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	byPath := make(map[string][]string)
	for _, ev := range store.events {
		byPath[ev.Kind+":"+ev.Path] = append(byPath[ev.Kind+":"+ev.Path], ev.MachineKey)
	}
	if got := byPath["menu:/boot/menu.ipxe"]; len(got) != 1 || got[0] != "mac:"+mac {
		t.Fatalf("menu machine_key = %v, want [mac:%s]", got, mac)
	}
	if got := byPath["asset:/assets/windows-driver-wims/abc/boot.wim"]; len(got) != 1 || got[0] != keyB {
		t.Fatalf("shared-MAC boot.wim machine_key = %v, want [%s]", got, keyB)
	}
	if got := byPath["asset:/assets/windows/wimboot"]; len(got) != 2 || got[0] != keyA || got[1] != "mac:"+mac {
		t.Fatalf("wimboot machine_keys = %v, want [%s mac:%s]", got, keyA, mac)
	}
}
