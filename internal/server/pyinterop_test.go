// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dellarb/quollcall/sdk"
)

// TestPythonSDKInterop serves the real ingest handler for the Python SDK's
// interop run (sdk-python/scripts/interop.sh). It is skipped unless the script
// sets QUOLLCALL_PY_INTEROP_ADDR. After the Python client finishes it checks the
// stored rows, then reuses the Python-written identity and proof from the Go SDK.
func TestPythonSDKInterop(t *testing.T) {
	begin(t)
	addr := os.Getenv("QUOLLCALL_PY_INTEROP_ADDR")
	dir := os.Getenv("QUOLLCALL_PY_INTEROP_DIR")
	if addr == "" || dir == "" {
		t.Skip("interop harness not enabled")
	}
	s, _ := fixture(t)
	s.now = time.Now
	addProduct(t, s, "pyinterop", Settings{Proof: ptr(12)})
	ingest, err := NewIngest(s, "", testLimits)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: ingest}
	go server.Serve(listener)
	defer server.Close()
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "done")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("python client never finished")
		}
	}
	if scalar(t, s, "SELECT count(*) FROM identities WHERE product='pyinterop'") != 1 ||
		scalar(t, s, "SELECT count(*) FROM heartbeats") != 1 || scalar(t, s, "SELECT count(*) FROM feedback") != 1 ||
		scalar(t, s, "SELECT count(*) FROM metric_defs WHERE product='pyinterop' AND name='requests_total'") != 1 {
		t.Fatal("python submissions were not stored as expected")
	}
	// The Go SDK must adopt the identity and proof the Python SDK created.
	zero := 12
	c, err := quollcall.New(quollcall.Config{ServerURL: "http://" + addr, AllowLocalHTTP: true, Product: "pyinterop", Version: "1.0",
		DataDir: filepath.Join(dir, "data"), Difficulty: &zero})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.SendFeedback(ctx, quollcall.Feedback{Message: "from the Go SDK with a Python identity"}); err != nil {
		t.Fatal(err)
	}
	if scalar(t, s, "SELECT count(*) FROM identities WHERE product='pyinterop'") != 1 || scalar(t, s, "SELECT count(*) FROM feedback") != 2 {
		t.Fatal("go SDK did not share the python identity")
	}
}
