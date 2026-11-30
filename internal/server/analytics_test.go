// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

func TestAnalyticsAndCatalogue(t *testing.T) {
	beginParallel(t)
	s, now := fixture(t)
	ctx := context.Background()
	h, _ := NewIngest(s, "", IngestLimits{})
	hour := now
	s.now = func() time.Time { return hour }
	key := newKey(t)
	if err := s.saveMetric(ctx, "demo", Metric{Name: "tier", Kind: "category", Enabled: true, Format: "number", Chart: "distribution", Categories: []string{"approved"}}); err != nil {
		t.Fatal(err)
	}
	for i, row := range []struct {
		count, session int
		version, tier  string
		flag           bool
	}{
		{10, 1, "1", "approved", false}, {17, 1, "1", "private", false}, {2, 1, "1", "approved", true},
		{30, 2, "2", "approved", false}, {34, 2, "2", "approved", true},
	} {
		hour = now.Add(time.Duration(i) * time.Hour)
		data := fmt.Sprintf(`{"session_id":"%032x","consent_level":1,"consent_version":1,"metrics":{"requests":%d,"flag":%t,"tier":%q},"errors":{"oops":%d}}`,
			row.session, row.count, row.flag, row.tier, row.count)
		e := envelope(t, key, "demo", hour, data)
		e.Version = row.version
		status(t, h, signed(t, protocol.TelemetryPath, e, key), 201, "accepted")
	}
	other := newKey(t)
	e := envelope(t, other, "demo", hour, `{"session_id":"00000000000000000000000000000009","consent_level":1,"consent_version":1,"environment":"development","metrics":{"requests":true,"flag":false}}`)
	status(t, h, signed(t, protocol.TelemetryPath, e, other), 201, "accepted")
	status(t, h, signed(t, protocol.FeedbackPath, envelope(t, newKey(t), "demo", hour, feedbackData), newKey(t)), 401, "invalid_signature")
	feedbackOnly := newKey(t)
	status(t, h, signed(t, protocol.FeedbackPath, envelope(t, feedbackOnly, "demo", hour, feedbackData), feedbackOnly), 201, "accepted")
	w := Window{From: now.Add(time.Hour).UnixMilli(), To: hour.UnixMilli() + 1}
	m, err := s.metric(ctx, "demo", "requests")
	if err != nil {
		t.Fatal(err)
	}
	m.Aggregation = "counter_delta"
	report, err := s.metricReport(ctx, "demo", w, nil, m, Page{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if report.Measure.Number == nil || *report.Measure.Number != 11 || report.Measure.Resets != 1 ||
		report.Measure.Comparable != 2 || report.Measure.Samples != 4 || len(report.History) != 4 || *report.History[0].Number != 34 {
		t.Fatalf("counter report %+v", report)
	}
	m.Persistent = true
	report, err = s.metricReport(ctx, "demo", w, nil, m, Page{})
	if err != nil || report.Measure.Number == nil || *report.Measure.Number != 39 {
		t.Fatalf("persistent counter %+v %v", report, err)
	}
	errors, err := s.errorsReport(ctx, "demo", w, "")
	if err != nil || len(errors) != 1 || errors[0].Observed != 11 || errors[0].Versions["1"] != 7 ||
		errors[0].Versions["2"] != 4 || errors[0].Affected != 1 || errors[0].Resets != 1 {
		t.Fatalf("error analytics %+v %v", errors, err)
	}
	flag, err := s.metric(ctx, "demo", "flag")
	if err != nil {
		t.Fatal(err)
	}
	flag.Aggregation = "percentage"
	report, err = s.metricReport(ctx, "demo", w, nil, flag, Page{})
	if err != nil || report.Measure.Number == nil || *report.Measure.Number != 50 || report.Measure.Installations != 2 {
		t.Fatalf("percentage %+v %v", report, err)
	}
	if scalar(t, s, "SELECT count(*) FROM metric_values WHERE category='approved'") != 4 ||
		scalar(t, s, "SELECT count(*) FROM metric_values WHERE category='private'") != 0 {
		t.Fatal("category allowed improperly")
	}
	if scalar(t, s, "SELECT count(*) FROM metric_values WHERE name='requests'") != 5 {
		t.Fatal("type mismatch stored")
	}
	flag.Enabled = false
	if err := s.saveMetric(ctx, "demo", flag); err != nil {
		t.Fatal(err)
	}
	hour = hour.Add(time.Hour)
	e = envelope(t, key, "demo", hour, `{"session_id":"00000000000000000000000000000002","consent_level":1,"consent_version":1,"metrics":{"flag":true}}`)
	status(t, h, signed(t, protocol.TelemetryPath, e, key), 201, "accepted")
	if scalar(t, s, "SELECT count(*) FROM metric_values WHERE name='flag'") != 6 {
		t.Fatal("disabled metric stored")
	}

	w.From = now.Add(-time.Hour).UnixMilli()
	summary, err := s.overview(ctx, "demo", w, baseSettings())
	if err != nil || summary.Reporting7 != 2 || summary.Reporting30 != 2 || summary.NewlyReporting != 2 || summary.UnreadFeedback != 1 ||
		len(summary.Versions) != 2 || len(summary.Trend) != 1 || summary.Trend[0].Value != 2 {
		t.Fatalf("overview %+v %v", summary, err)
	}
	w.Environment = "development"
	summary, err = s.overview(ctx, "demo", w, baseSettings())
	if err != nil || summary.Reporting7 != 1 || summary.NewlyReporting != 1 || len(summary.Versions) != 1 {
		t.Fatalf("environment overview %+v %v", summary, err)
	}
	w.Version = "2"
	summary, err = s.overview(ctx, "demo", w, baseSettings())
	if err != nil || summary.Reporting7 != 0 {
		t.Fatalf("version overview %+v %v", summary, err)
	}
	history, err := s.history(ctx, "demo", eFingerprint(t, key), Page{Limit: 10})
	if err != nil || len(history) != 6 || history[1].Metrics["flag"] != true {
		t.Fatalf("history %+v %v", history, err)
	}
}

func eFingerprint(t *testing.T, key []byte) string {
	t.Helper()
	return protocol.Fingerprint(key[32:])
}

func TestTriageAndCapacityPreserveFeedback(t *testing.T) {
	beginParallel(t)
	s, now := fixture(t)
	h, _ := NewIngest(s, "", IngestLimits{})
	ctx := context.Background()
	key := newKey(t)
	status(t, h, signed(t, protocol.TelemetryPath, envelope(t, key, "demo", now, telemetryData), key), 201, "accepted")
	status(t, h, signed(t, protocol.FeedbackPath, envelope(t, key, "demo", now, feedbackData), key), 201, "accepted")
	fp := eFingerprint(t, key)
	if err := s.editInstallation(ctx, "demo", fp, InstallationEdit{Excluded: ptr(true), Note: ptr("Internal note")}); err != nil {
		t.Fatal(err)
	}
	if err := s.editFeedback(ctx, "demo", 1, FeedbackEdit{Status: ptr("archived"), Priority: ptr("high"), Tags: ptr([]string{"verified"}), Notes: ptr("Reviewed")}); err != nil {
		t.Fatal(err)
	}
	f, err := s.feedback(ctx, "demo", FeedbackFilter{Type: "bug", Status: "archived", Priority: "high"}, Page{Limit: 5})
	if err != nil || len(f) != 1 || f[0].Tags[0] != "verified" || f[0].Notes != "Reviewed" {
		t.Fatalf("triage %+v %v", f, err)
	}
	s.capacity = 1
	second := newKey(t)
	status(t, h, signed(t, protocol.TelemetryPath, envelope(t, second, "demo", now, telemetryData), second), 503, "unavailable")
	if scalar(t, s, "SELECT count(*) FROM heartbeats") != 0 || scalar(t, s, "SELECT count(*) FROM feedback") != 1 ||
		scalar(t, s, "SELECT count(*) FROM identities") != 1 {
		t.Fatal("capacity recovery touched feedback or admitted new identity")
	}
	if err := s.deleteInstallation(ctx, "demo", fp); err != nil {
		t.Fatal(err)
	}
	if scalar(t, s, "SELECT count(*) FROM feedback") != 1 {
		t.Fatal("installation deletion cascaded to feedback")
	}
	if err := s.deleteFeedback(ctx, "demo", 1); err != nil || scalar(t, s, "SELECT count(*) FROM feedback") != 0 {
		t.Fatal("feedback not deleted")
	}
}
