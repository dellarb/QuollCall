// SPDX-License-Identifier: MIT

package quollcall

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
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
