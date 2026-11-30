// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dellarb/quollcall/protocol"
	"github.com/dellarb/quollcall/sdk"
)

func eventually(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("condition never became true")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSDKConsentAndRestart(t *testing.T) {
	begin(t)
	t.Setenv("DO_NOT_TRACK", "")
	s, _ := fixture(t)
	s.now = time.Now
	ingest, _ := NewIngest(s, "", IngestLimits{})
	var requests, providers atomic.Int32
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		ingest.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	dir := t.TempDir()
	config := quollcall.Config{ServerURL: httpServer.URL, AllowLocalHTTP: true, Product: "demo", Version: "1.0", DataDir: dir,
		Difficulty: ptr(0), Interval: time.Hour, ExcludePlatform: true, ExcludeUptime: true}
	client, err := quollcall.New(config)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Stop()
	client.SetMetricsProvider(func() map[string]any { providers.Add(1); return map[string]any{"requests": 1} })
	p := client.PreviewTelemetry(1, 1, nil, nil)
	if p.Platform != "" || p.UptimeSeconds != nil || p.SessionID != "00000000000000000000000000000000" {
		t.Fatal("preview metadata not suppressed")
	}
	client.Start()
	time.Sleep(80 * time.Millisecond)
	path := filepath.Join(dir, "quollcall", "demo", "identity")
	if _, err := os.Stat(path); !os.IsNotExist(err) || requests.Load() != 0 || providers.Load() != 0 {
		t.Fatal("pre-consent activity")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.SendFeedback(ctx, quollcall.Feedback{Message: "Manual feedback"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("identity file mode")
	}
	if scalar(t, s, "SELECT count(*) FROM identities WHERE first_telemetry IS NULL") != 1 || providers.Load() != 0 {
		t.Fatal("manual feedback enabled telemetry")
	}
	client.SetConsent(1, 1)
	eventually(t, func() bool { return scalar(t, s, "SELECT count(*) FROM heartbeats") == 1 })
	if providers.Load() != 1 {
		t.Fatal("opt-in did not collect exactly once")
	}
	client.SetConsent(0, 0)
	client.Stop()

	second, err := quollcall.New(config)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Stop()
	second.SetConsent(1, 1)
	second.Start()
	time.Sleep(80 * time.Millisecond)
	if requests.Load() != 2 {
		t.Fatal("restart guard did not coalesce automatic reports")
	}
	if err := second.SendFeedback(ctx, quollcall.Feedback{Message: "Second explicit feedback"}); err != nil {
		t.Fatal(err)
	}
	if scalar(t, s, "SELECT count(*) FROM identities") != 1 || scalar(t, s, "SELECT count(*) FROM feedback") != 2 {
		t.Fatal("identity failed to persist")
	}
}

func TestSDKProofAndAmbiguousRetry(t *testing.T) {
	begin(t)
	s, _ := fixture(t)
	s.now = time.Now
	if err := s.saveProduct(context.Background(), Product{Slug: "demo", Name: "Demo", Settings: Settings{Proof: ptr(12)}}, false); err != nil {
		t.Fatal(err)
	}
	ingest, _ := NewIngest(s, "", IngestLimits{})
	var attempts atomic.Int32
	seen := make(chan []byte, 3)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen <- body
		r.Body = io.NopCloser(bytes.NewReader(body))
		switch attempts.Add(1) {
		case 1:
			w.WriteHeader(422)
			w.Write([]byte(`{"code":"insufficient_proof","required_difficulty":12}`))
			return
		case 2:
			rec := httptest.NewRecorder()
			ingest.ServeHTTP(rec, r)
			if rec.Code != 201 {
				t.Errorf("proof adjustment: %d %s", rec.Code, rec.Body.String())
			}
			w.WriteHeader(503)
			return
		}
		ingest.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	dir := t.TempDir()
	c, err := quollcall.New(quollcall.Config{ServerURL: httpServer.URL, AllowLocalHTTP: true, Product: "demo", Version: "1", DataDir: dir, Difficulty: ptr(0)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.SendFeedback(ctx, quollcall.Feedback{Message: "Accepted after retry"}); err != nil {
		t.Fatal(err)
	}
	close(seen)
	var sent [][]byte
	for body := range seen {
		sent = append(sent, body)
	}
	if len(sent) != 3 || string(sent[1]) != string(sent[2]) || scalar(t, s, "SELECT count(*) FROM feedback") != 1 {
		t.Fatal("retry changed body or duplicated feedback")
	}
	e1, _, _, _, _ := protocol.Parse(sent[0])
	e2, _, _, _, _ := protocol.Parse(sent[1])
	if e1.SubmissionID == e2.SubmissionID || e1.PublicKey != e2.PublicKey {
		t.Fatal("proof adjustment changed wrong fields")
	}
}

func TestSDKCancelAndDNT(t *testing.T) {
	begin(t)
	t.Setenv("DO_NOT_TRACK", "true")
	started, canceled := make(chan struct{}, 1), make(chan struct{}, 1)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			canceled <- struct{}{}
		case <-time.After(2 * time.Second):
		}
	}))
	defer httpServer.Close()
	c, err := quollcall.New(quollcall.Config{ServerURL: httpServer.URL, AllowLocalHTTP: true, Product: "demo", Version: "1", DataDir: t.TempDir(), Difficulty: ptr(0)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	c.SetConsent(1, 1)
	c.Start()
	select {
	case <-started:
		t.Fatal("DNT sent traffic")
	case <-time.After(80 * time.Millisecond):
	}
	c.Stop()
	t.Setenv("DO_NOT_TRACK", "")
	c.Start()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("report did not start")
	}
	c.SetConsent(0, 0)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("disable did not cancel delivery")
	}
}
