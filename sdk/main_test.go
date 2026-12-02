// SPDX-License-Identifier: MIT

package quollcall

import (
	"os"
	"testing"

	"github.com/dellarb/quollcall/internal/testsupport"
)

func TestMain(m *testing.M) { os.Exit(testsupport.Main(m)) }

// begin brackets a test for scripts/test; call it first in every Test function.
func begin(t *testing.T) { t.Helper(); testsupport.StartSkip(t, 1) }

func beginParallel(t *testing.T) {
	t.Helper()
	t.Parallel()
	testsupport.StartSkip(t, 1)
}
