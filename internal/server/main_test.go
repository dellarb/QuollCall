// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"os"
	"testing"

	"github.com/dellarb/quollcall/internal/testsupport"
)

func TestMain(m *testing.M) {
	// The SDK honours DO_NOT_TRACK. Neutralise an ambient value once for the whole
	// process; only TestSDKCancelAndDNT changes it, and it runs serially.
	os.Setenv("DO_NOT_TRACK", "")
	os.Exit(testsupport.Main(m))
}

// begin brackets a test for scripts/test; call it first in every Test function.
func begin(t *testing.T) { t.Helper(); testsupport.StartSkip(t, 1) }

// beginParallel is begin for tests that share no process-wide state (no
// t.Setenv, no globals). BEGIN is emitted once the test actually starts.
func beginParallel(t *testing.T) { t.Helper(); t.Parallel(); testsupport.StartSkip(t, 1) }
