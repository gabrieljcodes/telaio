package sse

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultBufferSize = 128
	defaultHeartbeat  = 15 * time.Second
)

// Event represents a typed SSE message multiplexed over /api/v1/events.
type Event struct {
	Type      string `json:"type"`
	ID        uint64 `json:"id"`
	Timestamp int64  `json:"ts"`
	Data      any    `json:"data"`
}

// Hub manages SSE subscribers with non-blocking fan-out and proxy-safe keepalive heartbeats.
type Hub struct {
	mu                sync.RWMutex
	clients           map[chan Event]struct{}
	seq               atomic.Uint64
	dropped           atomic.Uint64
	HeartbeatInterval time.Duration
	OnConnect         func() []Event
}

func NewHub() *Hub {
	return &Hub{
		clients:           make(map[chan Event]struct{}),
		HeartbeatInterval: defaultHeartbeat,
	}
}

// ClientCount returns the number of currently connected SSE clients.
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// DroppedCount returns the number of events dropped due to slow subscribers.
func (h *Hub) DroppedCount() uint64 { return h.dropped.Load() }

// Subscribe registers a subscriber channel and returns a cleanup function.
func (h *Hub) Subscribe(ctx context.Context) (<-chan Event, func()) {
	ch := make(chan Event, defaultBufferSize)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.clients[ch]; ok {
				delete(h.clients, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
	if ctx != nil {
		go func() {
			<-ctx.Done()
			unsub()
		}()
	}
	return ch, unsub
}

// Publish broadcasts an event to all subscribers without ever blocking the caller.
func (h *Hub) Publish(eventType string, data any) {
	ev := Event{
		Type:      eventType,
		ID:        h.seq.Add(1),
		Timestamp: time.Now().UnixMilli(),
		Data:      data,
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.clients {
		select {
		case ch <- ev:
		default:
			if eventType == "telemetry.gpu" {
				// Coalesce noisy telemetry updates for slow clients.
				h.dropped.Add(1)
				continue
			}
			// Evict oldest buffered event to prioritize latest state transition.
			select {
			case <-ch:
				h.dropped.Add(1)
			default:
			}
			select {
			case ch <- ev:
			default:
				h.dropped.Add(1)
			}
		}
	}
}

// ServeHTTP streams SSE events with Cloudflare/Nginx anti-buffering headers and clear write deadline.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	ch, unsub := h.Subscribe(r.Context())
	defer unsub()

	if h.OnConnect != nil {
		for _, ev := range h.OnConnect() {
			if ev.ID == 0 {
				ev.ID = h.seq.Add(1)
			}
			if ev.Timestamp == 0 {
				ev.Timestamp = time.Now().UnixMilli()
			}
			if err := writeEvent(w, ev); err != nil {
				return
			}
		}
		_ = rc.Flush()
	}

	hb := h.HeartbeatInterval
	if hb <= 0 {
		hb = defaultHeartbeat
	}
	ticker := time.NewTicker(hb)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if err := writeEvent(w, ev); err != nil {
				return
			}
			_ = rc.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprintf(w, ": heartbeat %d\n\n", time.Now().Unix()); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func writeEvent(w http.ResponseWriter, ev Event) error {
	payload, err := json.Marshal(ev.Data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\nid: %d\ndata: %s\n\n", ev.Type, ev.ID, payload)
	return err
}
