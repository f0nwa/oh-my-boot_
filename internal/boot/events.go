package boot

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

type EventStore interface {
	Insert(context.Context, Event) error
}

const (
	recentMachineKeyTTL     = 30 * time.Minute
	maxRecentMachineKeySize = 4096
)

type recentMachineKey struct {
	key    string
	seenAt time.Time
}

// Recorder keeps database work outside the HTTP request path.
type Recorder struct {
	mu          sync.Mutex
	queue       chan Event
	telemetry   chan Event
	done        chan struct{}
	closed      bool
	store       EventStore
	// lookupMAC finds a client hardware address by IP; tests replace it.
	lookupMAC   func(string) string
	recentByMAC map[string]recentMachineKey
	recentByIP  map[string]recentMachineKey
	fallback    *log.Logger
}

func isTelemetryEvent(kind string) bool {
	return kind == "hello" || kind == "ubuntu_install"
}

func NewRecorder(store EventStore, fallback *log.Logger) *Recorder {
	if fallback == nil {
		fallback = log.Default()
	}
	r := &Recorder{
		queue:       make(chan Event, 256),
		telemetry:   make(chan Event, 256),
		done:        make(chan struct{}),
		store:       store,
		lookupMAC:   readNeighborMAC,
		recentByMAC: make(map[string]recentMachineKey),
		recentByIP:  make(map[string]recentMachineKey),
		fallback:    fallback,
	}
	go r.run()
	return r
}

func (r *Recorder) Record(event Event) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	normMAC, _ := NormalizeMAC(event.MAC)
	ip := remoteIP(event.RemoteAddr)
	if IsHardwareMachineKey(event.MachineKey) {
		r.rememberHardwareKeyLocked(normMAC, ip, event.MachineKey, event.At)
	} else if event.MachineKey == "" {
		if hk := r.lookupHardwareKeyLocked(normMAC, ip, event.At); hk != "" {
			event.MachineKey = hk
		}
	}
	ch := r.queue
	if isTelemetryEvent(event.Kind) {
		ch = r.telemetry
	}
	select {
	case ch <- event:
		r.mu.Unlock()
	default:
		r.mu.Unlock()
		r.logFallback(event, fmt.Errorf("event queue full"))
	}
}

func (r *Recorder) Close(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.queue)
		close(r.telemetry)
	}
	r.mu.Unlock()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Recorder) run() {
	defer close(r.done)
	q := r.queue
	tel := r.telemetry
	for q != nil || tel != nil {
		// Prioritize critical boot events over telemetry when both are ready.
		if q != nil {
			select {
			case event, ok := <-q:
				if !ok {
					q = nil
					continue
				}
				r.persist(event)
				continue
			default:
			}
		}
		select {
		case event, ok := <-q:
			if !ok {
				q = nil
				continue
			}
			r.persist(event)
		case event, ok := <-tel:
			if !ok {
				tel = nil
				continue
			}
			r.persist(event)
		}
	}
}

func (r *Recorder) rememberHardwareKeyLocked(mac, ip, key string, at time.Time) {
	if !IsHardwareMachineKey(key) {
		return
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	if mac != "" {
		if len(r.recentByMAC) >= maxRecentMachineKeySize {
			pruneRecentMachineKeys(r.recentByMAC, at)
		}
		r.recentByMAC[mac] = recentMachineKey{key: key, seenAt: at}
	}
	if ip != "" {
		if len(r.recentByIP) >= maxRecentMachineKeySize {
			pruneRecentMachineKeys(r.recentByIP, at)
		}
		r.recentByIP[ip] = recentMachineKey{key: key, seenAt: at}
	}
}

func pruneRecentMachineKeys(m map[string]recentMachineKey, now time.Time) {
	for k, v := range m {
		if now.Sub(v.seenAt) > recentMachineKeyTTL || v.seenAt.Sub(now) > recentMachineKeyTTL {
			delete(m, k)
		}
	}
}

func (r *Recorder) lookupHardwareKeyLocked(mac, ip string, at time.Time) string {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	if mac != "" {
		if entry, ok := r.recentByMAC[mac]; ok && recentKeyFresh(entry.seenAt, at) {
			return entry.key
		}
	}
	if ip != "" {
		if entry, ok := r.recentByIP[ip]; ok && recentKeyFresh(entry.seenAt, at) {
			return entry.key
		}
	}
	return ""
}

func (r *Recorder) lookupHardwareKey(mac, ip string, at time.Time) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lookupHardwareKeyLocked(mac, ip, at)
}

func recentKeyFresh(seenAt, at time.Time) bool {
	if at.Before(seenAt) {
		return false
	}
	return at.Sub(seenAt) <= recentMachineKeyTTL
}

func (r *Recorder) persist(event Event) {
	if event.MAC == "" && r.lookupMAC != nil {
		event.MAC = r.lookupMAC(remoteIP(event.RemoteAddr))
	}
	normMAC, hasMAC := NormalizeMAC(event.MAC)
	ip := remoteIP(event.RemoteAddr)
	if IsHardwareMachineKey(event.MachineKey) {
		r.mu.Lock()
		r.rememberHardwareKeyLocked(normMAC, ip, event.MachineKey, event.At)
		r.mu.Unlock()
	} else if event.MachineKey == "" {
		if hk := r.lookupHardwareKey(normMAC, ip, event.At); hk != "" {
			event.MachineKey = hk
		} else if hasMAC {
			event.MachineKey = "mac:" + normMAC
		}
	}
	if r.store == nil {
		r.logFallback(event, nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	err := r.store.Insert(ctx, event)
	cancel()
	if err != nil {
		r.logFallback(event, err)
	}
}

func (r *Recorder) logFallback(event Event, cause error) {
	if cause == nil {
		r.fallback.Printf("boot event kind=%s path=%s remote=%s at=%s", event.Kind, event.Path, event.RemoteAddr, event.At.Format(time.RFC3339Nano))
		return
	}
	r.fallback.Printf("boot event fallback kind=%s path=%s remote=%s at=%s error=%v", event.Kind, event.Path, event.RemoteAddr, event.At.Format(time.RFC3339Nano), cause)
}
