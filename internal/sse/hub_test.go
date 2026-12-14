package sse

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHubPublishAndServeHTTP(t *testing.T) {
	hub := NewHub()
	hub.HeartbeatInterval = 80 * time.Millisecond
	hub.OnConnect = func() []Event {
		return []Event{{Type: "system.hello", Data: map[string]any{"state": "idle"}}}
	}

	srv := httptest.NewServer(hub)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("unexpected Content-Type: %s", ct)
	}
	if xab := resp.Header.Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("expected X-Accel-Buffering: no, got %q", xab)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-transform") {
		t.Fatalf("expected no-transform Cache-Control, got %q", cc)
	}

	scanner := bufio.NewScanner(resp.Body)
	readLine := func() string {
		if !scanner.Scan() {
			t.Fatalf("unexpected EOF reading SSE stream: %v", scanner.Err())
		}
		return scanner.Text()
	}

	// Read immediate system.hello event.
	if line := readLine(); line != "event: system.hello" {
		t.Fatalf("expected event: system.hello, got %q", line)
	}
	_ = readLine() // id
	dataLine := readLine()
	if !strings.Contains(dataLine, `"idle"`) {
		t.Fatalf("unexpected hello data: %q", dataLine)
	}
	_ = readLine() // blank separator

	if hub.ClientCount() != 1 {
		t.Fatalf("expected 1 client, got %d", hub.ClientCount())
	}

	// Publish a live event and verify delivery.
	hub.Publish("job.progress", map[string]any{"job_id": "j1", "progress": 50})
	found := false
	for i := 0; i < 12; i++ {
		line := readLine()
		if line == "event: job.progress" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("did not receive job.progress event")
	}

	cancel()
	// Wait briefly for disconnect cleanup.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && hub.ClientCount() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if hub.ClientCount() != 0 {
		t.Fatalf("expected client count 0 after cancel, got %d", hub.ClientCount())
	}
}
