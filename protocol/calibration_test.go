// SPDX-License-Identifier: MIT

package protocol

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"
)

var benchmarkBits int

func BenchmarkProof(b *testing.B) {
	key := ed25519.NewKeyFromSeed(make([]byte, 32))
	input := proofInput("benchmark", key.Public().(ed25519.PublicKey))
	nonce := uint64(0)
	b.ReportAllocs()
	for b.Loop() {
		binary.BigEndian.PutUint64(input[len(input)-8:], nonce)
		benchmarkBits = proofBits(sha256.Sum256(input))
		nonce++
	}
}

func TestProofCalibration(t *testing.T) {
	begin(t)
	if os.Getenv("QUOLLCALL_CALIBRATE") != "1" {
		t.Skip("set QUOLLCALL_CALIBRATE=1 to time real solves")
	}
	var durations []time.Duration
	for i := range 16 {
		seed := sha256.Sum256([]byte(fmt.Sprintf("quollcall-calibration-%d", i)))
		pub := ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey)
		start := time.Now()
		if _, err := Grind(context.Background(), "benchmark", pub, DefaultProof, 0, uint64(8)<<DefaultProof); err != nil {
			t.Fatal(err)
		}
		durations = append(durations, time.Since(start))
	}
	slices.Sort(durations)
	t.Logf("%s %s bits=%d n=%d min=%s p50=%s p95=%s max=%s", runtime.Version(), runtime.GOARCH,
		DefaultProof, len(durations), durations[0], durations[7], durations[15], durations[15])
}
