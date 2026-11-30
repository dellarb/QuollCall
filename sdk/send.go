// SPDX-License-Identifier: MIT

package quollcall

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

var (
	ErrPayload    = errors.New("invalid QuollCall payload")
	ErrNetwork    = errors.New("QuollCall delivery could not be confirmed")
	ErrDifficulty = errors.New("QuollCall server proof requirement exceeds local policy")
)

// ResponseError reports the HTTP status and bounded retry hint.
type ResponseError struct {
	Status     int
	Code       string
	RetryAfter time.Duration
}

func (e *ResponseError) Error() string {
	return fmt.Sprintf("QuollCall rejected the submission (HTTP %d)", e.Status)
}

func (c *Client) submit(ctx context.Context, path string, value any, before func() error) error {
	data, err := json.Marshal(value)
	if err != nil {
		return ErrPayload
	}
	limit := protocol.TelemetryMax
	if path == protocol.TelemetryPath {
		_, err = protocol.ParseTelemetry(data)
	} else {
		limit = protocol.FeedbackMax
		_, err = protocol.ParseFeedback(data)
	}
	// Validated payloads stay well under the body limits (see
	// TestLargestPayloadsFit); makeBody checks the exact size.
	if err != nil {
		return ErrPayload
	}
	difficulty := c.difficulty
	proofCtx, cancel := context.WithTimeout(ctx, c.config.ProofTimeout)
	defer cancel()
	key, nonce, err := c.prepare(proofCtx, difficulty)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if before != nil {
		if err := before(); err != nil {
			return err
		}
	}
	makeBody := func(nonce uint64) ([]byte, string, error) {
		env := protocol.Envelope{
			Product: c.config.Product, Version: c.config.Version, Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			PublicKey: base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)),
			Proof:     strconv.FormatUint(nonce, 10), SubmissionID: protocol.RandomID(), Data: data,
		}
		body, err := json.Marshal(env)
		if err != nil || len(body) > limit {
			return nil, "", ErrPayload
		}
		return body, protocol.Sign(key, path, body), nil
	}
	body, sig, err := makeBody(nonce)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Second)
	adjusted := false
	for attempt := 0; attempt < 3; attempt++ {
		var hint *int
		err, hint = c.post(ctx, path, body, sig)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt == 2 {
			break
		}
		if hint != nil {
			if adjusted || *hint <= difficulty || *hint > c.config.MaxDifficulty {
				return ErrDifficulty
			}
			adjusted = true
			_, nonce, err = c.prepare(proofCtx, *hint)
			if err != nil {
				return err
			}
			body, sig, err = makeBody(nonce)
			if err != nil {
				return err
			}
			deadline = time.Now().Add(30 * time.Second)
			continue
		}
		backoff := 250 * time.Millisecond << attempt
		wait := backoff + jitter(backoff/2)
		var response *ResponseError
		if errors.As(err, &response) {
			if response.Status != 429 && (response.Status < 500 || response.Status > 599) {
				return err
			}
			wait = max(wait, response.RetryAfter)
		} else if !errors.Is(err, ErrNetwork) {
			return err
		}
		if !time.Now().Add(wait).Before(deadline) {
			return err
		}
		waitFor(ctx, nil, wait)
	}
	return err
}

func (c *Client) post(ctx context.Context, path string, body []byte, sig string) (error, *int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+path, bytes.NewReader(body))
	if err != nil {
		return ErrConfig, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Signature", sig)
	res, err := c.http.Do(req)
	if err != nil {
		return ErrNetwork, nil
	}
	defer res.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(res.Body, 8193))
	if res.StatusCode == 200 || res.StatusCode == 201 {
		var ok struct{ Status string }
		if readErr != nil || len(raw) > 8192 || json.Unmarshal(raw, &ok) != nil || ok.Status != "accepted" {
			return ErrNetwork, nil
		}
		return nil, nil
	}
	var f protocol.Failure
	if readErr == nil && len(raw) <= 8192 {
		json.Unmarshal(raw, &f)
	}
	response := &ResponseError{Status: res.StatusCode}
	switch f.Code {
	case "invalid_request", "invalid_payload", "timestamp_out_of_range", "invalid_signature", "unknown_product",
		"blocked", "ingestion_disabled", "submission_conflict", "payload_too_large", "unsupported_media_type",
		"insufficient_proof", "rate_limited", "unavailable":
		response.Code = f.Code
	}
	if res.StatusCode == 429 || res.StatusCode == 503 {
		response.RetryAfter = retryAfter(res.Header.Get("Retry-After"))
	}
	if res.StatusCode == 422 && f.Code == "insufficient_proof" {
		if f.RequiredDifficulty == nil {
			return ErrDifficulty, nil
		}
		return response, f.RequiredDifficulty
	}
	return response, nil
}

func retryAfter(raw string) time.Duration {
	if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil {
		return time.Duration(min(seconds, 86400)) * time.Second
	}
	if at, err := http.ParseTime(raw); err == nil {
		return max(0, min(time.Until(at), 24*time.Hour))
	}
	return 0
}
