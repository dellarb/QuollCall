// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"encoding/json"
	"math"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

func ParseTelemetry(raw []byte) (Telemetry, error) {
	var t Telemetry
	var metrics, counts map[string]json.RawMessage
	obj, err := Object(raw)
	if err != nil || Fields(obj, map[string]any{
		"consent_level": &t.ConsentLevel, "consent_version": &t.ConsentVersion, "session_id": &t.SessionID,
	}, map[string]any{
		"environment": &t.Environment, "platform": &t.Platform, "deployment": &t.Deployment,
		"uptime_seconds": &t.UptimeSeconds, "metrics": &metrics, "errors": &counts,
	}) != nil || t.ConsentLevel < 1 || t.ConsentLevel > math.MaxInt32 ||
		t.ConsentVersion < 0 || t.ConsentVersion > math.MaxInt32 || !ID.MatchString(t.SessionID) ||
		(obj["environment"] != nil && !Label.MatchString(t.Environment)) ||
		(obj["deployment"] != nil && !Label.MatchString(t.Deployment)) ||
		(obj["platform"] != nil && !Platform.MatchString(t.Platform)) ||
		(t.UptimeSeconds != nil && *t.UptimeSeconds > MaxCount) ||
		len(metrics) > 50 || len(counts) > 50 {
		return t, ErrInvalid
	}
	if t.Environment == "" {
		t.Environment = "self-hosted"
	}
	t.Metrics = make(map[string]any, len(metrics))
	for name, value := range metrics {
		var v any
		if !Name.MatchString(name) || json.Unmarshal(value, &v) != nil {
			return t, ErrInvalid
		}
		switch val := v.(type) {
		case float64:
			if math.Abs(val) > MaxNumber {
				return t, ErrInvalid
			}
		case string:
			if !Label.MatchString(val) {
				return t, ErrInvalid
			}
		case bool:
		default:
			return t, ErrInvalid
		}
		t.Metrics[name] = v
	}
	t.Errors = make(map[string]uint64, len(counts))
	for name, value := range counts {
		var count uint64
		if !Name.MatchString(name) || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, &count) != nil || count > MaxCount {
			return t, ErrInvalid
		}
		t.Errors[name] = count
	}
	return t, nil
}

func CleanText(s string, max int, multiline bool) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max &&
		strings.IndexFunc(s, func(r rune) bool {
			return unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\r' || r == '\t'))
		}) < 0
}

func Address(s string) bool {
	a, err := mail.ParseAddress(s)
	return len(s) <= 254 && err == nil && a.Name == "" && a.Address == s && CleanText(s, 254, false)
}

func ParseFeedback(raw []byte) (Feedback, error) {
	var f Feedback
	var meta map[string]json.RawMessage
	obj, err := Object(raw)
	if err != nil || Fields(obj, map[string]any{"message": &f.Message}, map[string]any{
		"type": &f.Type, "subject": &f.Subject, "reply_email": &f.ReplyEmail, "metadata": &meta,
	}) != nil || strings.TrimSpace(f.Message) == "" || !CleanText(f.Message, 5000, true) ||
		!CleanText(f.Subject, 200, false) || (f.ReplyEmail != "" && !Address(f.ReplyEmail)) ||
		(obj["type"] != nil && !Label.MatchString(f.Type)) {
		return f, ErrInvalid
	}
	if raw, ok := obj["attachments"]; ok && !bytes.Equal(raw, []byte("null")) {
		var attachments []json.RawMessage
		if json.Unmarshal(raw, &attachments) != nil || len(attachments) != 0 {
			return f, ErrInvalid
		}
	}
	if f.Type == "" {
		f.Type = "general"
	}
	f.Metadata = make(map[string]string)
	for name, pattern := range map[string]func(string) bool{
		"environment": Label.MatchString, "deployment": Label.MatchString, "platform": Platform.MatchString,
	} {
		if value, ok := meta[name]; ok {
			var label string
			if json.Unmarshal(value, &label) != nil || !pattern(label) {
				return f, ErrInvalid
			}
			f.Metadata[name] = label
		}
	}
	return f, nil
}
