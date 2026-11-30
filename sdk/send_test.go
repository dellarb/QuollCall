// SPDX-License-Identifier: MIT

package quollcall

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

func TestRejectRedirectAndProofCeiling(t *testing.T) {
	begin(t)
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
	zero := 0
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
		w.Write([]byte(`{"code":"rate_limited"}`))
	}))
	defer s.Close()
	dir := t.TempDir()
	c, err := New(Config{ServerURL: s.URL, AllowLocalHTTP: true, Product: "sample", Version: "1", DataDir: dir,
		Difficulty: &zero, Interval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	c.SetConsent(1, 1)
	c.Start()
	defer c.Stop()
	var state scheduleState
	for deadline := time.Now().Add(5 * time.Second); state.NotBefore.IsZero() && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		readState(filepath.Join(dir, "quollcall", "sample", "schedule.json"), &state)
	}
	if state.NotBefore.Before(start.Add(110 * time.Second)) {
		t.Fatalf("not_before %v ignores Retry-After", state.NotBefore)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("client sent %d requests despite Retry-After", n)
	}
}

// The largest payloads the protocol accepts must fit in a request body with
// the longest product and version names, so size never fails after proof work.
func TestLargestPayloadsFit(t *testing.T) {
	begin(t)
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
