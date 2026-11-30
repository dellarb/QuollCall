// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

func fixture(t testing.TB) (*Store, time.Time) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "telemetry.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	addProduct(t, s, "demo", Settings{Proof: ptr(0)})
	return s, now
}

func addProduct(t testing.TB, s *Store, slug string, v Settings) {
	t.Helper()
	if err := s.saveProduct(context.Background(), Product{Slug: slug, Name: slug, Settings: v}, true); err != nil {
		t.Fatal(err)
	}
}

func newKey(t testing.TB) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func envelope(t testing.TB, key ed25519.PrivateKey, product string, ts time.Time, data string) protocol.Envelope {
	t.Helper()
	return protocol.Envelope{Product: product, Version: "1.0", Timestamp: ts.UTC().Format(time.RFC3339Nano),
		PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), Proof: "0",
		SubmissionID: protocol.RandomID(), Data: json.RawMessage(data)}
}

// testLimits lifts the per-client request limit for tests that send many
// requests from one address at a fixed clock.
var testLimits = IngestLimits{RequestsPerMinute: maxRequestsPerMinute}

const telemetryData = `{"session_id":"00000000000000000000000000000001","consent_level":1,"consent_version":1,"metrics":{"requests":10,"enabled":true},"errors":{"timeouts":1}}`
const feedbackData = `{"type":"bug","message":"An explicit feedback message"}`

func signed(t testing.TB, path string, e protocol.Envelope, key ed25519.PrivateKey) *http.Request {
	t.Helper()
	body, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Signature", protocol.Sign(key, path, body))
	return r
}

func call(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func status(t testing.TB, h http.Handler, r *http.Request, want int, code string) {
	t.Helper()
	w := call(h, r)
	if w.Code != want || !strings.Contains(w.Body.String(), code) {
		t.Fatalf("%s: want %d %s; got %d %s", r.URL.Path, want, code, w.Code, w.Body.String())
	}
	if want == 429 && w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func scalar(t testing.TB, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIngestionAndRestart(t *testing.T) {
	beginParallel(t)
	s, now := fixture(t)
	h, _ := NewIngest(s, "", testLimits)
	key := newKey(t)
	f := envelope(t, key, "demo", now, feedbackData)
	status(t, h, signed(t, protocol.FeedbackPath, f, key), 201, "accepted")
	if scalar(t, s, "SELECT count(*) FROM identities WHERE first_telemetry IS NULL") != 1 {
		t.Fatal("feedback counted as telemetry")
	}
	report := envelope(t, key, "demo", now, telemetryData)
	status(t, h, signed(t, protocol.TelemetryPath, report, key), 201, "accepted")
	status(t, h, signed(t, protocol.TelemetryPath, report, key), 201, "accepted")
	changed := report
	changed.Version = "2.0"
	status(t, h, signed(t, protocol.TelemetryPath, changed, key), 409, "submission_conflict")
	changed.SubmissionID = protocol.RandomID()
	status(t, h, signed(t, protocol.TelemetryPath, changed, key), 429, "rate_limited")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reopened.now = func() time.Time { return now.Add(20 * time.Minute) }
	h, _ = NewIngest(reopened, "", testLimits)
	status(t, h, signed(t, protocol.TelemetryPath, report, key), 201, "accepted")
	status(t, h, signed(t, protocol.TelemetryPath, changed, key), 400, "timestamp_out_of_range")
	if _, err := reopened.db.Exec("UPDATE identities SET blocked=1"); err != nil {
		t.Fatal(err)
	}
	status(t, h, signed(t, protocol.TelemetryPath, report, key), 403, "blocked")
	if scalar(t, reopened, "SELECT count(*) FROM heartbeats") != 1 || scalar(t, reopened, "SELECT count(*) FROM feedback") != 1 ||
		scalar(t, reopened, "SELECT count(*) FROM metric_values") != 2 {
		t.Fatal("duplicate or missing records")
	}
}

func TestIngestionRejectsWithoutRegistration(t *testing.T) {
	beginParallel(t)
	s, now := fixture(t)
	addProduct(t, s, "proof", Settings{Proof: ptr(26)})
	h, _ := NewIngest(s, "", testLimits)
	key := newKey(t)
	valid := envelope(t, key, "demo", now, telemetryData)

	for _, tc := range []struct {
		name, path string
		change     func(*protocol.Envelope, *http.Request)
		status     int
		code       string
	}{
		{"unknown product", protocol.TelemetryPath, func(e *protocol.Envelope, r *http.Request) { e.Product = "unknown" }, 403, "unknown_product"},
		{"proof", protocol.TelemetryPath, func(e *protocol.Envelope, r *http.Request) { e.Product = "proof" }, 422, "insufficient_proof"},
		{"future", protocol.TelemetryPath, func(e *protocol.Envelope, r *http.Request) {
			e.Timestamp = now.Add(6 * time.Minute).Format(time.RFC3339)
		}, 400, "timestamp_out_of_range"},
		{"consent zero", protocol.TelemetryPath, func(e *protocol.Envelope, r *http.Request) {
			e.Data = json.RawMessage(strings.Replace(telemetryData, `"consent_level":1`, `"consent_level":0`, 1))
		}, 400, "invalid_payload"},
		{"attachment", protocol.FeedbackPath, func(e *protocol.Envelope, r *http.Request) {
			e.Data = json.RawMessage(`{"message":"a","attachments":[{"name":"file"}]}`)
		}, 400, "invalid_payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := valid
			tc.change(&e, nil)
			status(t, h, signed(t, tc.path, e, key), tc.status, tc.code)
		})
	}
	r := signed(t, protocol.TelemetryPath, valid, key)
	r.URL.Path = protocol.FeedbackPath
	status(t, h, r, 401, "invalid_signature")
	r = signed(t, protocol.TelemetryPath, valid, key)
	r.Header.Set("X-Signature", "bad")
	status(t, h, r, 401, "invalid_signature")
	r = httptest.NewRequest("POST", protocol.TelemetryPath, strings.NewReader(strings.Repeat(" ", protocol.TelemetryMax+1)))
	r.Header.Set("Content-Type", "application/json")
	status(t, h, r, 413, "payload_too_large")
	if scalar(t, s, "SELECT count(*) FROM identities") != 0 {
		t.Fatal("failed submissions created identities")
	}

	status(t, h, signed(t, protocol.TelemetryPath, valid, key), 201, "accepted")
	addProduct(t, s, "other", Settings{Proof: ptr(0)})
	other := valid
	other.Product = "other"
	status(t, h, signed(t, protocol.TelemetryPath, other, key), 201, "accepted")
	p := Product{Slug: "demo", Name: "Demo", Settings: Settings{Proof: ptr(26)}}
	if err := s.saveProduct(context.Background(), p, false); err != nil {
		t.Fatal(err)
	}
	status(t, h, signed(t, protocol.FeedbackPath, envelope(t, key, "demo", now, feedbackData), key), 201, "accepted")
	if scalar(t, s, "SELECT count(*) FROM identities") != 2 {
		t.Fatal("identity was not product scoped")
	}
}

func TestConcurrentRetriesPrivacyAndIP(t *testing.T) {
	beginParallel(t)
	s, now := fixture(t)
	h, _ := NewIngest(s, "", testLimits)
	key := newKey(t)
	e := envelope(t, key, "demo", now, strings.ReplaceAll(telemetryData, `"metrics":`, `"unknown":"canary-raw-123","metrics":`))
	const forwarded = "192.0.2.240"
	const peer = "192.0.2.241"
	const agent = "canary-agent-123"
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		r := signed(t, protocol.TelemetryPath, e, key)
		r.RemoteAddr = peer + ":12345"
		r.Header.Set("X-Forwarded-For", forwarded)
		r.Header.Set("User-Agent", agent)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := call(h, r); w.Code != 201 {
				t.Errorf("duplicate: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	if scalar(t, s, "SELECT count(*) FROM identities") != 1 || scalar(t, s, "SELECT count(*) FROM heartbeats") != 1 {
		t.Fatal("concurrent first submit duplicated writes")
	}
	for i := 0; i < 5; i++ {
		key := newKey(t)
		r := signed(t, protocol.FeedbackPath, envelope(t, key, "demo", now, feedbackData), key)
		r.RemoteAddr = peer + ":12345"
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
		if i < 4 {
			status(t, h, r, 201, "accepted")
		} else {
			status(t, h, r, 429, "rate_limited")
		}
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		b, err := os.ReadFile(s.path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		for _, canary := range []string{forwarded, peer, agent, "canary-raw-123"} {
			if bytes.Contains(b, []byte(canary)) {
				t.Fatalf("unapproved data in DB%s", suffix)
			}
		}
	}
}
