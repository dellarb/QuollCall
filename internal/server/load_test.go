// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

func TestLocalLoad(t *testing.T) {
	beginParallel(t)
	if os.Getenv("QUOLLCALL_LOAD") != "1" {
		t.Skip("set QUOLLCALL_LOAD=1 for the 1,000-installation exercise")
	}
	s, now := fixture(t)
	var clock atomic.Int64
	s.now = func() time.Time { return time.UnixMilli(clock.Load()).UTC() }
	h, _ := NewIngest(s, "127.0.0.1/32", IngestLimits{})
	listener := httptest.NewServer(Public(h.ServeHTTP))
	defer listener.Close()
	const installations = 1000
	keys := make([]ed25519.PrivateKey, installations)
	for i := range keys {
		keys[i] = newKey(t)
	}
	var latencies []time.Duration
	begin := time.Now()
	take := func(start, end int, at time.Time, path string) {
		for offset := start; offset < end; offset += 80 {
			at = at.Add(time.Second)
			clock.Store(at.UnixMilli())
			last := min(end, offset+80)
			delays := make([]time.Duration, last-offset)
			var wg sync.WaitGroup
			jobs := make(chan int, last-offset)
			for id := offset; id < last; id++ {
				jobs <- id
			}
			close(jobs)
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := range jobs {
						data := telemetryData
						if path == protocol.FeedbackPath {
							data = feedbackData
						}
						e := envelope(t, keys[i], "demo", at, data)
						r := signed(t, path, e, keys[i])
						raw, _ := io.ReadAll(r.Body)
						req, _ := http.NewRequest("POST", listener.URL+path, bytes.NewReader(raw))
						req.Header = r.Header.Clone()
						req.Header.Set("X-Forwarded-For", fmt.Sprintf("10.0.%d.%d", i/256, i%256))
						started := time.Now()
						res, err := listener.Client().Do(req)
						delays[i-offset] = time.Since(started)
						if err != nil {
							t.Error(err)
							continue
						}
						io.Copy(io.Discard, res.Body)
						res.Body.Close()
						if res.StatusCode != 201 {
							t.Errorf("load ingest HTTP %d", res.StatusCode)
						}
					}
				}()
			}
			wg.Wait()
			latencies = append(latencies, delays...)
		}
	}
	take(0, 500, now, protocol.TelemetryPath)
	take(500, 1000, now.Add(2*time.Hour), protocol.TelemetryPath)
	for n := 1; n <= 3; n++ {
		take(0, 1000, now.Add(time.Duration(n)*24*time.Hour), protocol.TelemetryPath)
	}
	take(0, 100, now.Add(74*time.Hour), protocol.FeedbackPath)
	elapsed := time.Since(begin)
	slices.Sort(latencies)
	w := Window{From: now.UnixMilli() - 1, To: s.now().UnixMilli() + 1}
	queryStart := time.Now()
	overview, err := s.overview(context.Background(), "demo", w, baseSettings())
	queryTime := time.Since(queryStart)
	if err != nil || overview.Reporting30 != 1000 || overview.UnreadFeedback != 100 ||
		scalar(t, s, "SELECT count(*) FROM heartbeats") != 4000 {
		t.Fatalf("load data mismatch: %+v %v", overview, err)
	}
	m, err := s.metric(context.Background(), "demo", "requests")
	if err != nil {
		t.Fatal(err)
	}
	m.Aggregation = "counter_delta"
	queryStart = time.Now()
	report, err := s.metricReport(context.Background(), "demo", w, nil, m, Page{Limit: 50})
	metricTime := time.Since(queryStart)
	if err != nil || report.Measure.Installations != 1000 || report.Measure.Comparable != 3000 {
		t.Fatalf("load metric error: %v %+v", err, report.Measure)
	}
	var sizes []int64
	for _, suffix := range []string{"", "-wal"} {
		info, err := os.Stat(s.path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, info.Size())
	}
	runtime.GC()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	t.Logf("%s/%s %d requests in %s (%.1f/s); p50=%s p95=%s p99=%s; overview=%s metric=%s; DB=%d WAL=%d Go heap=%d",
		runtime.Version(), runtime.GOARCH, len(latencies), elapsed, float64(len(latencies))/elapsed.Seconds(),
		latencies[len(latencies)*50/100], latencies[len(latencies)*95/100], latencies[len(latencies)*99/100],
		queryTime, metricTime, sizes[0], sizes[1], memory.HeapAlloc)
}
