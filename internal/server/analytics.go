// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

const dayMS = int64((24 * time.Hour) / time.Millisecond)
const maxObservations = 100_000

// deltaLookback bounds how far before a window counter deltas look for the
// previous observation. The SDK reports at least every 30 days.
const deltaLookback = 31 * dayMS

var errRange = errors.New("too many observations; narrow the date range")

type Window struct {
	From        int64  `json:"from_ms"`
	To          int64  `json:"to_ms"`
	Environment string `json:"environment,omitempty"`
	Version     string `json:"version,omitempty"`
}

func parseWindow(values url.Values, now time.Time) (Window, error) {
	w := Window{To: now.UnixMilli() + 1, Environment: values.Get("environment"), Version: values.Get("version")}
	for _, field := range []struct {
		key  string
		dest *int64
	}{{"to", &w.To}, {"from", &w.From}} {
		v := values.Get(field.key)
		if v == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			t, err = time.Parse(time.DateOnly, v)
		}
		if err != nil || t.Year() < 2000 || t.Year() > 2100 {
			return w, errInvalid
		}
		*field.dest = t.UnixMilli()
	}
	if w.From == 0 {
		w.From = w.To - 30*dayMS
	}
	if w.To <= w.From || w.To-w.From > 366*dayMS ||
		(w.Environment != "" && !protocol.Label.MatchString(w.Environment)) ||
		(w.Version != "" && !protocol.Version.MatchString(w.Version)) {
		return w, errInvalid
	}
	return w, nil
}

type Count struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type Point struct {
	Time  int64   `json:"time_ms"`
	Value float64 `json:"value"`
}

type Overview struct {
	Reporting7        int     `json:"reporting_7d"`
	Reporting30       int     `json:"reporting_30d"`
	NewlyReporting    int     `json:"newly_reporting"`
	NoLongerReporting int     `json:"no_longer_reporting"`
	UnreadFeedback    int     `json:"unread_feedback"`
	Versions          []Count `json:"versions"`
	Trend             []Point `json:"rolling_7d"`
}

const heartbeatFilter = `h.product=? AND i.excluded=0
	AND (?='' OR h.environment=?) AND (?='' OR h.version=?)
	AND (json_array_length(?)=0 OR h.environment IN (SELECT value FROM json_each(?)))`
const heartbeatJoin = ` FROM heartbeats h JOIN identities i ON i.product=h.product AND i.fingerprint=h.fingerprint `

func audience(product string, w Window, envs []string) []any {
	if w.Environment != "" || len(envs) == 0 {
		envs = []string{}
	}
	return []any{product, w.Environment, w.Environment, w.Version, w.Version, jsonText(envs), jsonText(envs)}
}

func (s *Store) overview(ctx context.Context, product string, w Window, settings Settings) (Overview, error) {
	var overview Overview
	args := audience(product, w, settings.HeadlineEnvs)
	err := s.db.QueryRowContext(ctx, `SELECT
		count(DISTINCT CASE WHEN h.received>=? THEN h.fingerprint END),
		count(DISTINCT h.fingerprint)`+heartbeatJoin+`WHERE `+heartbeatFilter+
		` AND h.received>=? AND h.received<?`, append([]any{w.To - 7*dayMS}, append(args, w.To-30*dayMS, w.To)...)...).
		Scan(&overview.Reporting7, &overview.Reporting30)
	if err != nil {
		return overview, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(DISTINCT h.fingerprint)`+heartbeatJoin+`WHERE `+heartbeatFilter+
		` AND h.received=i.first_telemetry AND h.received>=? AND h.received<?`, append(args, w.From, w.To)...).Scan(&overview.NewlyReporting)
	if err != nil {
		return overview, err
	}
	inactive := int64(*settings.InactiveDays) * dayMS
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM (
		SELECT h.fingerprint`+heartbeatJoin+`WHERE `+heartbeatFilter+` AND h.received>=? AND h.received<?
		GROUP BY h.fingerprint HAVING max(h.received)<?)`,
		append(args, w.To-2*inactive, w.To, w.To-inactive)...).Scan(&overview.NoLongerReporting)
	if err != nil {
		return overview, err
	}
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM feedback WHERE product=? AND status='new'", product).Scan(&overview.UnreadFeedback); err != nil {
		return overview, err
	}
	overview.Versions, err = list(ctx, s.db, func(r scanner) (Count, error) {
		var v Count
		err := r.Scan(&v.Label, &v.Count)
		return v, err
	}, `WITH ranked AS (SELECT h.version,row_number() OVER(PARTITION BY h.fingerprint ORDER BY h.received DESC,h.id DESC) rank`+
		heartbeatJoin+`WHERE `+heartbeatFilter+` AND h.received>=? AND h.received<?)
		SELECT version,count(*) FROM ranked WHERE rank=1 GROUP BY version ORDER BY count(*) DESC,version LIMIT 1024`,
		append(args, w.From, w.To)...)
	if err != nil {
		return overview, err
	}
	// Sample at most 30 as-of times. A rolling point is an independently counted
	// set of identities, including its seven days before the chart boundary.
	step := max(dayMS, (w.To-w.From+29)/30)
	for end := w.To; end > w.From; end -= step {
		var n float64
		err = s.db.QueryRowContext(ctx, `SELECT count(DISTINCT h.fingerprint)`+heartbeatJoin+`WHERE `+heartbeatFilter+
			` AND h.received>=? AND h.received<?`, append(args, end-7*dayMS, end)...).Scan(&n)
		if err != nil {
			return overview, err
		}
		overview.Trend = append(overview.Trend, Point{Time: end, Value: n})
	}
	slices.Reverse(overview.Trend)
	return overview, nil
}

type Observation struct {
	Time            int64    `json:"received_ms"`
	Fingerprint     string   `json:"fingerprint"`
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	Environment     string   `json:"environment"`
	Session         string   `json:"session_id"`
	Number          *float64 `json:"number,omitempty"`
	Category        *string  `json:"category,omitempty"`
	Previous        *float64 `json:"-"`
	PreviousSession string   `json:"-"`
	PreviousVersion string   `json:"-"`
}

func (s *Store) observations(ctx context.Context, p string, w Window, envs []string, name string, isError, delta bool) ([]Observation, error) {
	table, column, category := "metric_values", "m.number", "m.category"
	if isError {
		table, column, category = "error_values", "m.count", "NULL"
	}
	from, version := ` AND h.received>=? AND (?='' OR h.version=?)`, ""
	previous := `NULL,'',''`
	lookback := []any{}
	if delta {
		from = " AND h.received>=?"
		lookback = []any{w.From - deltaLookback}
		version = ` WHERE received>=? AND (?='' OR version=?)`
		previous = fmt.Sprintf(`lag(%s) OVER series,coalesce(lag(h.session_id) OVER series,''),coalesce(lag(h.version) OVER series,'')`, column)
	}
	// Fixed fragments select the indexed per-snapshot rows. Values never become SQL.
	query := fmt.Sprintf(`WITH observations(received,id,fingerprint,name,version,environment,session_id,number,category,prior,prior_session,prior_version) AS (
		SELECT h.received,h.id,h.fingerprint,m.name,h.version,h.environment,h.session_id,
			%s AS number,%s AS category,%s
		%s JOIN %s m ON m.heartbeat=h.id
		WHERE %s AND h.received<? AND (?='' OR m.name=?) %s
		%s)
		SELECT received,fingerprint,name,version,environment,session_id,number,category,
			prior,prior_session,prior_version FROM observations%s ORDER BY received,id,name LIMIT ?`,
		column, category, previous, heartbeatJoin, table,
		`h.product=? AND i.excluded=0 AND (?='' OR h.environment=?)
		 AND (json_array_length(?)=0 OR h.environment IN (SELECT value FROM json_each(?)))`, from,
		map[bool]string{true: "WINDOW series AS (PARTITION BY h.fingerprint,h.environment,m.name ORDER BY h.received,h.id)"}[delta],
		version)
	args := audience(p, w, envs)
	args = append(append(args[:3:3], args[5:]...), w.To, name, name)
	args = append(append(args, lookback...), w.From, w.Version, w.Version, maxObservations+1)
	rows, err := list(ctx, s.db, func(r scanner) (Observation, error) {
		var o Observation
		err := r.Scan(&o.Time, &o.Fingerprint, &o.Name, &o.Version, &o.Environment, &o.Session, &o.Number, &o.Category, &o.Previous, &o.PreviousSession, &o.PreviousVersion)
		return o, err
	}, query, args...)
	if len(rows) > maxObservations {
		return nil, errRange
	}
	return rows, err
}

type Measure struct {
	Number        *float64 `json:"number,omitempty"`
	Category      *string  `json:"category,omitempty"`
	Samples       int      `json:"samples"`
	Installations int      `json:"installations"`
	Comparable    int      `json:"comparable_intervals"`
	Resets        int      `json:"resets"`
}

func difference(o Observation, persistent, versionBoundary bool) (float64, bool, bool) {
	if o.Previous == nil || o.Number == nil || (!persistent && o.PreviousSession != o.Session) ||
		(versionBoundary && o.PreviousVersion != o.Version) {
		return 0, false, false
	}
	if *o.Number < *o.Previous || *o.Number < 0 || *o.Previous < 0 {
		return 0, false, true
	}
	return *o.Number - *o.Previous, true, false
}

func aggregate(obs []Observation, m Metric) Measure {
	result := Measure{Samples: len(obs)}
	latest := make(map[string]Observation)
	for _, o := range obs {
		latest[o.Fingerprint] = o
	}
	result.Installations = len(latest)
	if len(obs) == 0 {
		return result
	}
	switch m.Aggregation {
	case "latest":
		last := obs[len(obs)-1]
		result.Number, result.Category = last.Number, last.Category
	case "sum", "average", "percentage":
		var sum float64
		for _, o := range latest {
			sum += *o.Number
		}
		if m.Aggregation == "average" {
			sum /= float64(len(latest))
		}
		if m.Aggregation == "percentage" {
			sum = 100 * sum / float64(len(latest))
		}
		result.Number = &sum
	case "counter_delta":
		var sum float64
		for _, o := range obs {
			increment, ok, reset := difference(o, m.Persistent, false)
			sum += increment
			if ok {
				result.Comparable++
			}
			if reset {
				result.Resets++
			}
		}
		if result.Comparable > 0 {
			result.Number = &sum
		}
	}
	return result
}

type MetricReport struct {
	Metric       Metric        `json:"metric"`
	Measure      Measure       `json:"measure"`
	Trend        []Point       `json:"trend"`
	Distribution []Count       `json:"distribution"`
	History      []Observation `json:"history"`
}

func (s *Store) metricReport(ctx context.Context, product string, w Window, envs []string, m Metric, page Page) (MetricReport, error) {
	report := MetricReport{Metric: m}
	obs, err := s.observations(ctx, product, w, envs, m.Name, false, m.Aggregation == "counter_delta")
	if err != nil {
		return report, err
	}
	report.Measure = aggregate(obs, m)
	step := max(dayMS, (w.To-w.From+29)/30)
	for start := 0; start < len(obs); {
		at := w.From + (obs[start].Time-w.From)/step*step
		end := start + 1
		for end < len(obs) && obs[end].Time < at+step {
			end++
		}
		if value := aggregate(obs[start:end], m).Number; value != nil {
			report.Trend = append(report.Trend, Point{Time: at, Value: *value})
		}
		start = end
	}
	if m.Chart == "distribution" || m.Kind == "category" {
		latest := make(map[string]Observation)
		for _, o := range obs {
			latest[o.Fingerprint] = o
		}
		counts, lower := map[string]int{}, map[string]float64{}
		minimum, maximum := math.Inf(1), math.Inf(-1)
		for _, o := range latest {
			if o.Number != nil {
				minimum, maximum = min(minimum, *o.Number), max(maximum, *o.Number)
			}
		}
		for _, o := range latest {
			var label string
			switch m.Kind {
			case "category":
				label = *o.Category
			case "boolean":
				label = fmt.Sprint(*o.Number != 0)
			default:
				label = fmt.Sprintf("%.4g", minimum)
				if maximum > minimum {
					width := max((maximum-minimum)/10, math.SmallestNonzeroFloat64)
					bucket := min(9, int((*o.Number-minimum)/width))
					label = fmt.Sprintf("%.4g – %.4g", minimum+float64(bucket)*width, minimum+float64(bucket+1)*width)
				}
				lower[label] = *o.Number
				if maximum > minimum {
					width := max((maximum-minimum)/10, math.SmallestNonzeroFloat64)
					lower[label] = minimum + float64(min(9, int((*o.Number-minimum)/width)))*width
				}
			}
			counts[label]++
		}
		for label, count := range counts {
			report.Distribution = append(report.Distribution, Count{Label: label, Count: count})
		}
		// Numeric buckets sort by their lower bound; labels otherwise.
		slices.SortFunc(report.Distribution, func(a, b Count) int {
			if m.Kind == "number" {
				return cmp.Compare(lower[a.Label], lower[b.Label])
			}
			return strings.Compare(a.Label, b.Label)
		})
	}
	if page.Limit > 0 && page.Offset < len(obs) {
		end := len(obs) - page.Offset
		report.History = obs[max(0, end-page.Limit):end]
		slices.Reverse(report.History)
	}
	return report, nil
}

type ErrorSummary struct {
	Code       string           `json:"code"`
	Observed   int64            `json:"observed_increments"`
	Affected   int              `json:"affected_installations"`
	Comparable int              `json:"comparable_intervals"`
	Resets     int              `json:"resets"`
	First      int64            `json:"first_observed_ms"`
	Last       int64            `json:"last_observed_ms"`
	Versions   map[string]int64 `json:"increments_by_version"`
	Trend      []Point          `json:"trend"`
}

func (s *Store) errorsReport(ctx context.Context, product string, w Window, code string) ([]ErrorSummary, error) {
	rows, err := s.observations(ctx, product, w, nil, code, true, true)
	if err != nil {
		return nil, err
	}
	type accum struct {
		ErrorSummary
		affected map[string]bool
	}
	byName := map[string]*accum{}
	step := max(dayMS, (w.To-w.From+29)/30)
	for _, row := range rows {
		a := byName[row.Name]
		if a == nil {
			a = &accum{ErrorSummary: ErrorSummary{Code: row.Name, First: row.Time, Versions: map[string]int64{}},
				affected: make(map[string]bool)}
			byName[row.Name] = a
		}
		a.Last = row.Time
		v, ok, reset := difference(row, false, true)
		if reset {
			a.Resets++
		}
		if !ok {
			continue
		}
		a.Comparable++
		delta := int64(v)
		if math.MaxInt64-a.Observed < delta {
			return nil, errRange
		}
		a.Observed += delta
		a.Versions[row.Version] += delta
		if delta > 0 {
			a.affected[row.Fingerprint] = true
		}
		bucket := w.From + (row.Time-w.From)/step*step
		last := len(a.Trend) - 1
		if last >= 0 && a.Trend[last].Time == bucket {
			a.Trend[last].Value += v
		} else {
			a.Trend = append(a.Trend, Point{Time: bucket, Value: v})
		}
	}
	result := make([]ErrorSummary, 0, len(byName))
	for _, a := range byName {
		a.Affected = len(a.affected)
		result = append(result, a.ErrorSummary)
	}
	slices.SortFunc(result, func(a, b ErrorSummary) int { return strings.Compare(a.Code, b.Code) })
	return result, nil
}
