// SPDX-License-Identifier: MIT

package quollcall

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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
