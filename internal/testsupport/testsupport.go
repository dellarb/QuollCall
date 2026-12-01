// SPDX-License-Identifier: MIT

// Package testsupport emits the record protocol read by scripts/test.
//
// Every record is one stdout line starting with "##QC ". The shell layer is
// the only place that formats results; this package never prints a summary.
//
//	##QC PKG <pkg>
//	##QC BEGIN <pkg>/<Test> <file>
//	##QC TEST PASS|FAIL|SKIP <pkg>/<Test> <ms>
//	##QC ASSERT <pkg>/<Test> <file>:<line>: <msg>
//	##QC NOTE <pkg>/<Test> <text>
//	##QC SUMMARY <pkg> total=N pass=N fail=N skip=N
package testsupport

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const prefix = "##QC "

var (
	mu                       sync.Mutex
	pkg                      string
	total, pass, fail, skips atomic.Int64
)

func emit(format string, args ...any) {
	mu.Lock()
	defer mu.Unlock()
	fmt.Fprintf(os.Stdout, prefix+format+"\n", args...)
}

func clean(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

// Main runs the package's tests and emits PKG and SUMMARY records. Call it
// from TestMain: func TestMain(m *testing.M) { os.Exit(testsupport.Main(m)) }.
func Main(m *testing.M) int {
	pkg = packageName()
	emit("PKG %s", pkg)
	code := m.Run()
	emit("SUMMARY %s total=%d pass=%d fail=%d skip=%d", pkg, total.Load(), pass.Load(), fail.Load(), skips.Load())
	return code
}

// packageName is the working directory relative to the module root.
func packageName() string {
	dir, err := os.Getwd()
	if err != nil {
		return "unknown"
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			rel, _ := filepath.Rel(d, dir)
			if rel == "." {
				return "."
			}
			return filepath.ToSlash(rel)
		}
		if filepath.Dir(d) == d {
			return filepath.Base(dir)
		}
	}
}

// Start brackets a top-level test. Call it first; it registers its own
// cleanup. A bracket with no TEST record means the process died.
func Start(t testing.TB) { t.Helper(); StartSkip(t, 1) }

// StartSkip is Start for per-package wrappers; skip is the number of extra
// frames between the test function and this call.
func StartSkip(t testing.TB, skip int) {
	t.Helper()
	_, file, _, _ := runtime.Caller(1 + skip)
	id := pkg + "/" + t.Name()
	emit("BEGIN %s %s", id, filepath.Base(file))
	begin := time.Now()
	t.Cleanup(func() {
		status := "PASS"
		switch {
		case t.Failed():
			status = "FAIL"
			fail.Add(1)
		case t.Skipped():
			status = "SKIP"
			skips.Add(1)
		default:
			pass.Add(1)
		}
		total.Add(1)
		emit("TEST %s %s %d", status, id, time.Since(begin).Milliseconds())
	})
}

// Note records a diagnostic line in the test's own log.
func Note(t testing.TB, format string, args ...any) {
	t.Helper()
	emit("NOTE %s/%s %s", pkg, t.Name(), clean(fmt.Sprintf(format, args...)))
}

func assertFailure(t testing.TB, msg string) {
	t.Helper()
	_, file, line, _ := runtime.Caller(2)
	emit("ASSERT %s/%s %s:%d: %s", pkg, t.Name(), filepath.Base(file), line, clean(msg))
	t.Fatalf("%s", msg)
}

// Equal fails the test with expected/got and the caller's file:line.
func Equal[T any](t testing.TB, got, want T, what string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		assertFailure(t, fmt.Sprintf("%s: expected %v, got %v", what, want, got))
	}
}

// True fails the test with the caller's file:line when ok is false.
func True(t testing.TB, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		assertFailure(t, fmt.Sprintf(format, args...))
	}
}
