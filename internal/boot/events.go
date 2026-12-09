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

// Recorder keeps database work outside the HTTP request path.
type Recorder struct {
	mu        sync.Mutex
	queue     chan Event
	telemetry chan Event
	done      chan struct{}
	closed    bool
	store     EventStore
	// lookupMAC finds a client hardware address by IP; tests replace it.
	lookupMAC func(string) string
	fallback  *log.Logger
}

func isTelemetryEvent(kind string) bool {
	return kind == "hello" || kind == "ubuntu_install"
}

func NewRecorder(store EventStore, fallback *log.Logger) *Recorder {
	if fallback == nil {
		fallback = log.Default()
	}
	r := &Recorder{
		queue:     make(chan Event, 256),
		telemetry: make(chan Event, 256),
		done:      make(chan struct{}),
		store:     store,
		lookupMAC: readNeighborMAC,
		fallback:  fallback,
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

func (r *Recorder) persist(event Event) {
	if event.MAC == "" && r.lookupMAC != nil {
		event.MAC = r.lookupMAC(remoteIP(event.RemoteAddr))
	}
	if event.MachineKey == "" && event.MAC != "" {
		if m, ok := NormalizeMAC(event.MAC); ok {
			event.MachineKey = "mac:" + m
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
