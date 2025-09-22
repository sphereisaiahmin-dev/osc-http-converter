package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/hypebeast/go-osc/osc"
)

type requestRecorder struct {
	mu     sync.Mutex
	counts map[int]int
	total  int
	err    error
}

func newRequestRecorder() *requestRecorder {
	return &requestRecorder{counts: make(map[int]int)}
}

func (r *requestRecorder) record(command, val, header, path, body string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return
	}
	if command != "volume" {
		r.err = fmt.Errorf("unexpected command %q", command)
		return
	}
	seq, err := strconv.Atoi(val)
	if err != nil {
		r.err = fmt.Errorf("invalid val %q: %w", val, err)
		return
	}
	if header != val {
		r.err = fmt.Errorf("header mismatch for %d: got %q", seq, header)
		return
	}
	expectedPath := fmt.Sprintf("/requests/%d", seq)
	if path != expectedPath {
		r.err = fmt.Errorf("path mismatch for %d: got %q", seq, path)
		return
	}
	expectedBody := fmt.Sprintf("level=%d", seq)
	if body != expectedBody {
		r.err = fmt.Errorf("body mismatch for %d: got %q", seq, body)
		return
	}
	r.counts[seq]++
	r.total++
}

func (r *requestRecorder) totals() (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.total, r.err
}

func (r *requestRecorder) verify(expected int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if r.total != expected {
		return fmt.Errorf("expected %d requests, got %d", expected, r.total)
	}
	for i := 0; i < expected; i++ {
		if r.counts[i] != 1 {
			return fmt.Errorf("expected request %d exactly once, got %d", i, r.counts[i])
		}
	}
	return nil
}

func mustFreeUDPPort(t *testing.T) int {
	t.Helper()
	addr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("resolve UDP addr: %v", err)
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("listen UDP: %v", err)
	}
	defer conn.Close()
	udpAddr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", conn.LocalAddr())
	}
	return udpAddr.Port
}

func TestStressBridgeHandlesBurstTraffic(t *testing.T) {
	const totalMessages = 500

	recorder := newRequestRecorder()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		r.Body.Close()
		recorder.record(
			r.URL.Query().Get("command"),
			r.URL.Query().Get("val"),
			r.Header.Get("X-Seq"),
			r.URL.Path,
			string(body),
		)
		w.WriteHeader(http.StatusOK)
	}))
	defer httpServer.Close()

	port := mustFreeUDPPort(t)
	cfg := &Config{
		OSC: OSCConfig{
			ListenAddress: fmt.Sprintf("127.0.0.1:%d", port),
		},
		HTTP: HTTPConfig{
			BaseURL: httpServer.URL,
			Timeout: 2 * time.Second,
		},
		Routes: []RouteConfig{
			{
				Address: "/stress/volume",
				Method:  "POST",
				Path:    "/requests/{0}",
				Query: map[string]string{
					"command": "volume",
					"val":     "{0}",
				},
				Body: "level={0}",
				Headers: map[string]string{
					"X-Seq": "{0}",
				},
			},
		},
	}
	applyDefaults(cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- RunContext(ctx, cfg)
	}()

	time.Sleep(100 * time.Millisecond)

	client := osc.NewClient("127.0.0.1", port)
	for i := 0; i < totalMessages; i++ {
		msg := osc.NewMessage("/stress/volume")
		msg.Append(int32(i))
		if err := client.Send(msg); err != nil {
			t.Fatalf("send OSC message %d: %v", i, err)
		}
	}

	deadline := time.After(10 * time.Second)
	for {
		total, err := recorder.totals()
		if err != nil {
			t.Fatalf("HTTP recorder error: %v", err)
		}
		if total >= totalMessages {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %d HTTP requests, received %d", totalMessages, total)
		case <-time.After(20 * time.Millisecond):
		}
	}

	if err := recorder.verify(totalMessages); err != nil {
		t.Fatalf("%v", err)
	}

	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("server returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down after cancellation")
	}
}
