// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"os"
	"testing"

	"github.com/dellarb/quollcall/internal/testsupport"
)

func TestMain(m *testing.M) { os.Exit(testsupport.Main(m)) }

// begin brackets a test for scripts/test; call it first in every Test function.
func begin(t *testing.T) { t.Helper(); testsupport.StartSkip(t, 1) }
