// SPDX-License-Identifier: MIT

package protocol

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
)

func TestVectors(t *testing.T) {
	beginParallel(t)
	seed := make([]byte, 32)
	for i := range seed {
		seed[i] = byte(i)
	}
	key := ed25519.NewKeyFromSeed(seed)
	pub := key.Public().(ed25519.PublicKey)
	const signature = "jZ51ypPoEcPg2xGpl4anGYu54XSXvAqVTJP7rngKvk6a2jgPfZIP7hNndhBpbS8tJ5GdvJW4XvfB/FE+cuGuBw=="
	if Fingerprint(pub) != "56475aa75463474c0285df5dbf2bcab73da651358839e9b77481b2eab107708c" ||
		Sign(key, TelemetryPath, []byte("{}")) != signature ||
		!Verify(pub, TelemetryPath, []byte("{}"), signature) ||
		Verify(pub, FeedbackPath, []byte("{}"), signature) ||
		Verify(pub, TelemetryPath, []byte("{ }"), signature) {
		t.Fatal("signing vector mismatch")
	}
	nonce, err := Grind(context.Background(), "demo-product", pub, 12, 0, 20_000)
	if err != nil || nonce != 15721 || ProofBits("demo-product", pub, nonce) != 12 {
		t.Fatalf("proof vector mismatch: %d %v", nonce, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Grind(ctx, "demo-product", pub, 12, 0, 20_000); !errors.Is(err, context.Canceled) {
		t.Fatalf("grind ignored cancellation: %v", err)
	}
}

func TestJSON(t *testing.T) {
	beginParallel(t)
	for _, raw := range []string{`{"x":1,"\u0078":2}`, `{"x":{"y":0,"y":1}}`, `{}{}`, `{"x":1e9999}`, `{"x":"\ud800"}`, `{"x":[[[[[[[[[0]]]]]]]]]}`, "null", "{\"x\":\"\xff\"}"} {
		if _, err := Object([]byte(raw)); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	e := Envelope{
		Product: "demo-product", Version: "1.0", Timestamp: "2026-11-30T12:00:00Z",
		PublicKey: base64.StdEncoding.EncodeToString(make([]byte, 32)), Proof: "18446744073709551615",
		SubmissionID: "1234567890abcdef1234567890abcdef", Data: json.RawMessage(`{"x":"\ud83d\ude00"}`),
	}
	raw, _ := json.Marshal(e)
	if _, _, _, nonce, err := Parse(raw); err != nil || nonce != ^uint64(0) {
		t.Fatalf("valid envelope rejected: %v", err)
	}
	e.Proof = "01"
	raw, _ = json.Marshal(e)
	if _, _, _, _, err := Parse(raw); err == nil {
		t.Fatal("noncanonical proof accepted")
	}
}
