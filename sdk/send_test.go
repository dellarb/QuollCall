// SPDX-License-Identifier: MIT

package quollcall

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

func TestRejectRedirectAndProofCeiling(t *testing.T) {
	beginParallel(t)
	zero := 0
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
	defer target.Close()
	for _, proof := range []bool{false, true} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if proof {
				w.WriteHeader(422)
				w.Write([]byte(`{"code":"insufficient_proof","required_difficulty":255}`))
				return
			}
			http.Redirect(w, r, target.URL, 307)
		}))
		c, err := New(Config{ServerURL: s.URL, AllowLocalHTTP: true, Product: "sample", Version: "1", DataDir: t.TempDir(), Difficulty: &zero})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = c.SendFeedback(ctx, Feedback{Message: "Private message"})
		cancel()
		c.Stop()
		s.Close()
		if err == nil || leaked.Load() != 0 || (proof && !errors.Is(err, ErrDifficulty)) {
			t.Fatalf("unsafe response handling: %v, redirects=%d", err, leaked.Load())
		}
	}
}

// A 429 Retry-After must defer the next automatic report instead of letting
// the normal interval (here one second) fire again.
func TestRetryAfterDefersNextReport(t *testing.T) {
	begin(t)
	t.Setenv("DO_NOT_TRACK", "")
	synctest.Test(t, checkRetryAfterDefersNextReport)
}

func checkRetryAfterDefersNextReport(t *testing.T) {
	zero := 0
	var calls atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
		w.Write([]byte(`{"code":"rate_limited"}`))
	}))
	// The normal HTTP transport and server still exchange real HTTP messages.
	// net.Pipe lets synctest advance time once both sides are waiting.
	listener := &pipeListener{addr: s.Listener.Addr(), incoming: make(chan net.Conn), done: make(chan struct{})}
	if err := s.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	s.Listener = listener
	s.Start()
	defer s.Close()
	dir := t.TempDir()
	// The fake clock predates the real process start used by the uptime field.
	c, err := New(Config{ServerURL: s.URL, AllowLocalHTTP: true, Product: "sample", Version: "1", DataDir: dir,
		Difficulty: &zero, Interval: time.Second, ExcludeUptime: true})
	if err != nil {
		t.Fatal(err)
	}
	transport := c.http.Transport.(*http.Transport)
	transport.DialContext = listener.dial
	defer transport.CloseIdleConnections()
	start := time.Now()
	c.SetConsent(1, 1)
	c.Start()
	defer c.Stop()
	var state scheduleState
	synctest.Wait()
	readState(filepath.Join(dir, "quollcall", "sample", "schedule.json"), &state)
	if state.NotBefore.Before(start.Add(110 * time.Second)) {
		t.Fatalf("not_before %v ignores Retry-After", state.NotBefore)
	}
	<-time.After(1500 * time.Millisecond)
	synctest.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("client sent %d requests despite Retry-After", n)
	}
}

type pipeListener struct {
	addr     net.Addr
	incoming chan net.Conn
	done     chan struct{}
	once     sync.Once
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.incoming:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Addr() net.Addr { return l.addr }

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *pipeListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.incoming <- server:
		return client, nil
	case <-ctx.Done():
		client.Close()
		server.Close()
		return nil, ctx.Err()
	case <-l.done:
		client.Close()
		server.Close()
		return nil, net.ErrClosed
	}
}

// The largest payloads the protocol accepts must fit in a request body with
// the longest product and version names, so size never fails after proof work.
func TestLargestPayloadsFit(t *testing.T) {
	beginParallel(t)
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(201)
		w.Write([]byte(`{"status":"accepted"}`))
	}))
	defer s.Close()
	zero := 0
	product, version := "p"+strings.Repeat("x", 46)+"p", "v"+strings.Repeat("1", 63)
	c, err := New(Config{ServerURL: s.URL, AllowLocalHTTP: true, Product: product, Version: version, DataDir: t.TempDir(), Difficulty: &zero})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	uptime := uint64(protocol.MaxCount)
	telemetry := protocol.Telemetry{ConsentLevel: math.MaxInt32, ConsentVersion: math.MaxInt32, SessionID: strings.Repeat("f", 32),
		Environment: strings.Repeat("e", 32), Platform: strings.Repeat("o", 15) + "/" + strings.Repeat("a", 15),
		Deployment: strings.Repeat("d", 32), UptimeSeconds: &uptime, Metrics: map[string]any{}, Errors: map[string]uint64{}}
	for i := range 50 {
		name := fmt.Sprintf("m%063d", i)
		telemetry.Metrics[name] = strings.Repeat("c", 32)
		telemetry.Errors[name] = protocol.MaxCount
	}
	feedback := Feedback{Type: strings.Repeat("t", 32), Subject: strings.Repeat("😀", 200), Message: strings.Repeat("😀", 5000),
		ReplyEmail: strings.Repeat("r", 64) + "@" + strings.Repeat("h", 63) + ".example",
		Metadata:   map[string]string{"environment": strings.Repeat("e", 32), "deployment": strings.Repeat("d", 32), "platform": "linux/amd64"}}
	ctx := context.Background()
	if err := c.submit(ctx, protocol.TelemetryPath, telemetry, nil); err != nil {
		t.Fatalf("largest telemetry rejected: %v", err)
	}
	if err := c.SendFeedback(ctx, feedback); err != nil {
		t.Fatalf("largest feedback rejected: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("sent %d of 2 requests", calls.Load())
	}
}
