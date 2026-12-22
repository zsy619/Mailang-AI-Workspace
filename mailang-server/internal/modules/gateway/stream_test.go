package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The old implementation used a non-blocking send and silently dropped events
// when the buffer was full, which loses tokens with no error anywhere.
func TestEmitBlocksInsteadOfDropping(t *testing.T) {
	ch := make(chan StreamEvent, 1)
	ch <- StreamEvent{Type: EventContentDelta, Text: "first"}

	delivered := make(chan bool, 1)
	go func() {
		delivered <- emit(context.Background(), ch, StreamEvent{Type: EventContentDelta, Text: "second"})
	}()

	select {
	case <-delivered:
		t.Fatal("emit must block while the buffer is full, not drop the event")
	case <-time.After(60 * time.Millisecond):
	}

	if ev := <-ch; ev.Text != "first" {
		t.Fatalf("unexpected first event: %+v", ev)
	}
	select {
	case ok := <-delivered:
		if !ok {
			t.Fatal("emit should succeed once the consumer catches up")
		}
	case <-time.After(time.Second):
		t.Fatal("emit did not resume after drain")
	}
}

func TestEmitStopsWhenConsumerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	ch := make(chan StreamEvent) // no reader, unbuffered
	if emit(ctx, ch, StreamEvent{Type: EventContentDelta}) {
		t.Fatal("emit must report failure when the context is cancelled")
	}
}

// A cancelled run must not leak the producer goroutine.
func TestProviderStopsWhenContextCancelled(t *testing.T) {
	p := NewMockProvider()
	ctx, cancel := context.WithCancel(context.Background())
	events, err := p.ChatStream(ctx, ProviderConfig{}, &ChatRequest{
		Messages: []Message{{Role: "user", Content: "取消后会停止吗"}},
	})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	<-events // one event
	cancel()

	deadline := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return // channel closed: producer exited
			}
		case <-deadline:
			t.Fatal("producer goroutine did not stop after cancel")
		}
	}
}

// A stalled upstream must surface as an error instead of pinning the reader.
func TestOpenAIAdapterIdleTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"开始\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// Simulate a half-open upstream: headers are fine, then silence.
		time.Sleep(2 * time.Second)
	}))
	defer srv.Close()

	p := &OpenAIProvider{client: newStreamClient(), idle: 120 * time.Millisecond}
	events, err := p.ChatStream(context.Background(), ProviderConfig{
		BaseURL: srv.URL, APIKey: "k", ModelCode: "m",
	}, &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	deadline := time.After(2 * time.Second)
	var sawTimeout bool
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				if !sawTimeout {
					t.Fatal("stream closed without an explicit timeout error")
				}
				return
			}
			if ev.Type == EventError {
				if !strings.Contains(ev.Err, "超时") {
					t.Fatalf("unexpected error: %q", ev.Err)
				}
				sawTimeout = true
			}
		case <-deadline:
			t.Fatal("idle guard did not fire")
		}
	}
}

// A slow consumer must still receive every token (backpressure, not loss).
func TestSlowConsumerGetsFullText(t *testing.T) {
	p := NewMockProvider()
	req := &ChatRequest{Messages: []Message{{Role: "user", Content: "慢消费也要完整"}}}

	want, _, err := p.Chat(context.Background(), ProviderConfig{}, req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	events, err := p.ChatStream(context.Background(), ProviderConfig{}, req)
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}

	var got strings.Builder
	count := 0
	for ev := range events {
		if ev.Type == EventContentDelta {
			got.WriteString(ev.Text)
			count++
			// every 20th token, stall long enough to fill the channel buffer
			if count%20 == 0 {
				time.Sleep(25 * time.Millisecond)
			}
		}
	}
	if got.String() != want {
		_ = io.Discard
		t.Fatalf("content mismatch: got %d chars, want %d chars", len(got.String()), len(want))
	}
}
