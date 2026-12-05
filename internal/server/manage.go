// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"github.com/dellarb/quollcall/protocol"
)

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type scanner interface{ Scan(...any) error }

func list[T any](ctx context.Context, q queryer, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func scanProduct(row scanner) (Product, error) {
	var p Product
	var raw string
	err := row.Scan(&p.Slug, &p.Name, &raw)
	if err == nil {
		err = decodeText(raw, &p.Settings)
	}
	return p, err
}

func (s *Store) products(ctx context.Context) ([]Product, error) {
	return list(ctx, s.db, scanProduct, "SELECT slug,name,settings FROM products ORDER BY slug")
}

func (s *Store) product(ctx context.Context, slug string) (Product, error) {
	return scanProduct(s.db.QueryRowContext(ctx, "SELECT slug,name,settings FROM products WHERE slug=?", slug))
}

func (s *Store) defaults(ctx context.Context) (Settings, error) {
	return effective(ctx, s.db, Settings{})
}

func (s *Store) saveDefaults(ctx context.Context, settings Settings) error {
	if !validSettings(settings) {
		return errInvalid
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(name,value) VALUES('defaults',?)
		ON CONFLICT(name) DO UPDATE SET value=excluded.value`, jsonText(settings))
	return err
}

func (s *Store) labels(ctx context.Context, product string) ([]string, error) {
	return list(ctx, s.db, func(r scanner) (string, error) { var label string; err := r.Scan(&label); return label, err },
		"SELECT name FROM environments WHERE product=? ORDER BY name", product)
}

type Installation struct {
	Fingerprint    string `json:"fingerprint"`
	FirstContact   int64  `json:"first_contact_ms"`
	LastContact    int64  `json:"last_contact_ms"`
	FirstTelemetry *int64 `json:"first_telemetry_ms"`
	LastTelemetry  *int64 `json:"last_telemetry_ms"`
	LastFeedback   *int64 `json:"last_feedback_ms"`
	Version        string `json:"version"`
	Environment    string `json:"environment"`
	Platform       string `json:"platform"`
	Deployment     string `json:"deployment"`
	ConsentLevel   *int   `json:"consent_level"`
	ConsentVersion *int   `json:"consent_version"`
	Blocked        bool   `json:"blocked"`
	Excluded       bool   `json:"excluded"`
	Name           string `json:"name"`
	Note           string `json:"note"`
}

const installFields = "fingerprint,first_contact,last_contact,first_telemetry,last_telemetry,last_feedback,version,environment,platform,deployment,consent_level,consent_version,blocked,excluded,name,note"

func scanInstall(row scanner) (Installation, error) {
	var x Installation
	err := row.Scan(&x.Fingerprint, &x.FirstContact, &x.LastContact, &x.FirstTelemetry, &x.LastTelemetry, &x.LastFeedback,
		&x.Version, &x.Environment, &x.Platform, &x.Deployment, &x.ConsentLevel, &x.ConsentVersion, &x.Blocked, &x.Excluded, &x.Name, &x.Note)
	return x, err
}

type Page struct {
	Limit  int
	Offset int
}

func (s *Store) installations(ctx context.Context, product, env string, page Page) ([]Installation, error) {
	return list(ctx, s.db, scanInstall, "SELECT "+installFields+` FROM identities WHERE product=? AND (?='' OR environment=?)
		ORDER BY last_contact DESC,fingerprint LIMIT ? OFFSET ?`, product, env, env, page.Limit, page.Offset)
}

func (s *Store) installation(ctx context.Context, product, fp string) (Installation, error) {
	return scanInstall(s.db.QueryRowContext(ctx, "SELECT "+installFields+" FROM identities WHERE product=? AND fingerprint=?", product, fp))
}

type InstallationEdit struct {
	Blocked  *bool   `json:"blocked,omitempty"`
	Excluded *bool   `json:"excluded,omitempty"`
	Name     *string `json:"name,omitempty"`
	Note     *string `json:"note,omitempty"`
}

func (s *Store) editInstallation(ctx context.Context, product, fp string, edit InstallationEdit) error {
	if edit.Note != nil && !protocol.CleanText(*edit.Note, 1000, true) {
		return errInvalid
	}
	if edit.Name != nil && !protocol.CleanText(*edit.Name, 100, false) {
		return errInvalid
	}
	result, err := s.db.ExecContext(ctx, `UPDATE identities SET blocked=coalesce(?,blocked),excluded=coalesce(?,excluded),
		name=coalesce(?,name),note=coalesce(?,note) WHERE product=? AND fingerprint=?`, edit.Blocked, edit.Excluded, edit.Name, edit.Note, product, fp)
	return changed(result, err, sql.ErrNoRows)
}

func (s *Store) deleteInstallation(ctx context.Context, product, fp string) error {
	// Accepted IDs/limits expire independently. Removing an identity must not
	// remove feedback, allow immediate rate-limit evasion or replay writes.
	result, err := s.db.ExecContext(ctx, "DELETE FROM identities WHERE product=? AND fingerprint=?", product, fp)
	return changed(result, err, sql.ErrNoRows)
}

// deleteProduct removes a product and everything stored for it.
func (s *Store) deleteProduct(ctx context.Context, slug string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"notification_deliveries", "destinations", "feedback", "identities", "accepted", "environments", "versions", "metric_defs", "error_defs", "products"} {
		column := "product"
		if table == "products" {
			column = "slug"
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+column+"=?", slug); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func validFingerprint(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 64 && err == nil && value == strings.ToLower(value)
}

type Snapshot struct {
	ID             int64            `json:"id"`
	Received       int64            `json:"received_ms"`
	Timestamp      string           `json:"timestamp"`
	Version        string           `json:"version"`
	Environment    string           `json:"environment"`
	Session        string           `json:"session_id"`
	Platform       string           `json:"platform"`
	Deployment     string           `json:"deployment"`
	ConsentLevel   int              `json:"consent_level"`
	ConsentVersion int              `json:"consent_version"`
	Uptime         *int64           `json:"uptime_seconds"`
	Metrics        map[string]any   `json:"metrics"`
	Errors         map[string]int64 `json:"errors"`
}

func (s *Store) history(ctx context.Context, product, fp string, page Page) ([]Snapshot, error) {
	return list(ctx, s.db, func(r scanner) (Snapshot, error) {
		var x Snapshot
		var metric, counts string
		err := r.Scan(&x.ID, &x.Received, &x.Timestamp, &x.Version, &x.Environment, &x.Session, &x.Platform, &x.Deployment,
			&x.ConsentLevel, &x.ConsentVersion, &x.Uptime, &metric, &counts)
		if err == nil {
			err = errors.Join(decodeText(metric, &x.Metrics), decodeText(counts, &x.Errors))
		}
		return x, err
	}, `SELECT h.id,h.received,h.timestamp,h.version,h.environment,h.session_id,h.platform,h.deployment,
		h.consent_level,h.consent_version,h.uptime_seconds,
		(SELECT json_group_object(m.name,CASE d.kind WHEN 'category' THEN m.category
			WHEN 'boolean' THEN json(iif(m.number=1,'true','false')) ELSE m.number END)
		 FROM metric_values m JOIN metric_defs d ON d.product=h.product AND d.name=m.name WHERE m.heartbeat=h.id),
		(SELECT json_group_object(e.name,e.count) FROM error_values e WHERE e.heartbeat=h.id)
		FROM heartbeats h WHERE h.product=? AND h.fingerprint=? ORDER BY h.received DESC,h.id DESC LIMIT ? OFFSET ?`,
		product, fp, page.Limit, page.Offset)
}

type FeedbackItem struct {
	ID          int64  `json:"id"`
	Fingerprint string `json:"fingerprint"`
	Received    int64  `json:"received_ms"`
	Timestamp   string `json:"timestamp"`
	Version     string `json:"version"`
	protocol.Feedback
	Status   string   `json:"status"`
	Priority string   `json:"priority"`
	Tags     []string `json:"tags"`
	Notes    string   `json:"notes"`
}

type FeedbackFilter struct {
	Type, Status, Priority, Fingerprint string
}

const feedbackFields = "id,fingerprint,received,timestamp,version,type,subject,message,reply_email,metadata,status,priority,tags,notes"

func scanFeedback(r scanner) (FeedbackItem, error) {
	var f FeedbackItem
	var metadata, tags string
	err := r.Scan(&f.ID, &f.Fingerprint, &f.Received, &f.Timestamp, &f.Version, &f.Type, &f.Subject, &f.Message, &f.ReplyEmail, &metadata, &f.Status, &f.Priority, &tags, &f.Notes)
	if err == nil {
		err = errors.Join(decodeText(metadata, &f.Metadata), decodeText(tags, &f.Tags))
	}
	return f, err
}

func (s *Store) feedback(ctx context.Context, product string, f FeedbackFilter, page Page) ([]FeedbackItem, error) {
	return list(ctx, s.db, scanFeedback, "SELECT "+feedbackFields+` FROM feedback WHERE product=?
		AND (?='' OR type=?) AND (?='' OR status=?) AND (?='' OR priority=?) AND (?='' OR fingerprint=?)
		ORDER BY received DESC,id DESC LIMIT ? OFFSET ?`, product, f.Type, f.Type, f.Status, f.Status, f.Priority, f.Priority,
		f.Fingerprint, f.Fingerprint, page.Limit, page.Offset)
}

func (s *Store) feedbackItem(ctx context.Context, product string, id int64) (FeedbackItem, error) {
	return scanFeedback(s.db.QueryRowContext(ctx, "SELECT "+feedbackFields+" FROM feedback WHERE product=? AND id=?", product, id))
}

type FeedbackEdit struct {
	Status   *string   `json:"status,omitempty"`
	Priority *string   `json:"priority,omitempty"`
	Tags     *[]string `json:"tags,omitempty"`
	Notes    *string   `json:"notes,omitempty"`
}

func in(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}

func (s *Store) editFeedback(ctx context.Context, product string, id int64, edit FeedbackEdit) error {
	var tags any
	if edit.Tags != nil {
		if !validLabels(*edit.Tags, 16) {
			return errInvalid
		}
		tags = jsonText(*edit.Tags)
	}
	if (edit.Status != nil && !in(*edit.Status, "new", "read", "archived")) ||
		(edit.Priority != nil && !in(*edit.Priority, "low", "normal", "high")) ||
		(edit.Notes != nil && !protocol.CleanText(*edit.Notes, 2000, true)) {
		return errInvalid
	}
	result, err := s.db.ExecContext(ctx, `UPDATE feedback SET status=coalesce(?,status),priority=coalesce(?,priority),
		tags=coalesce(?,tags),notes=coalesce(?,notes) WHERE product=? AND id=?`, edit.Status, edit.Priority, tags, edit.Notes, product, id)
	return changed(result, err, sql.ErrNoRows)
}

// setFeedbackStatus moves the given feedback to status, but only from the given
// state, so a bulk action never undoes a status it did not mean to touch. An
// empty from applies to every selected row.
func (s *Store) setFeedbackStatus(ctx context.Context, product, status, from string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, 0, 4+len(ids))
	args = append(args, status, product, from, from)
	for _, id := range ids {
		args = append(args, id)
	}
	placeholders := strings.Repeat("?, ", len(ids)-1) + "?"
	_, err := s.db.ExecContext(ctx, "UPDATE feedback SET status=? WHERE product=? AND (?='' OR status=?) AND id IN ("+placeholders+")", args...)
	return err
}

func (s *Store) deleteFeedback(ctx context.Context, product string, id int64) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM feedback WHERE product=? AND id=?", product, id)
	return changed(result, err, sql.ErrNoRows)
}

type Metric struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	First       *int64   `json:"first_seen_ms"`
	Last        *int64   `json:"last_seen_ms"`
	DisplayName string   `json:"display_name"`
	Enabled     bool     `json:"enabled"`
	Headline    bool     `json:"headline"`
	Format      string   `json:"format"`
	Chart       string   `json:"chart"`
	Aggregation string   `json:"aggregation"`
	Persistent  bool     `json:"persistent_counter"`
	Categories  []string `json:"categories"`
}

const metricFields = "name,kind,first_seen,last_seen,display_name,enabled,headline,format,chart,aggregation,persistent,categories"

func scanMetric(r scanner) (Metric, error) {
	var m Metric
	var cats string
	err := r.Scan(&m.Name, &m.Kind, &m.First, &m.Last, &m.DisplayName, &m.Enabled, &m.Headline, &m.Format, &m.Chart, &m.Aggregation, &m.Persistent, &cats)
	if err == nil {
		err = decodeText(cats, &m.Categories)
	}
	return m, err
}

func (s *Store) metrics(ctx context.Context, product string) ([]Metric, error) {
	return list(ctx, s.db, scanMetric, "SELECT "+metricFields+" FROM metric_defs WHERE product=? ORDER BY name", product)
}

func (s *Store) metric(ctx context.Context, product, name string) (Metric, error) {
	return scanMetric(s.db.QueryRowContext(ctx, "SELECT "+metricFields+" FROM metric_defs WHERE product=? AND name=?", product, name))
}

func (s *Store) saveMetric(ctx context.Context, product string, m Metric) error {
	if !protocol.Name.MatchString(m.Name) || !protocol.CleanText(m.DisplayName, 100, false) ||
		!in(m.Kind, "number", "boolean", "category") ||
		!in(m.Format, "number", "percentage", "duration", "bytes") ||
		!in(m.Chart, "line", "bar", "distribution") ||
		!in(m.Aggregation, "", "latest", "sum", "average", "counter_delta", "percentage") ||
		(m.Aggregation == "percentage" && m.Kind != "boolean") ||
		(in(m.Aggregation, "sum", "average", "counter_delta") && m.Kind != "number") ||
		(m.Kind == "category" && !validLabels(m.Categories, 32)) ||
		(m.Kind != "category" && len(m.Categories) != 0) {
		return errInvalid
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind string
	err = tx.QueryRowContext(ctx, "SELECT kind FROM metric_defs WHERE product=? AND name=?", product, m.Name).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		if m.Kind != "category" || len(m.Categories) == 0 {
			return errInvalid
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO metric_defs(product,name,kind)
			SELECT ?,?,? WHERE EXISTS(SELECT 1 FROM products WHERE slug=?) AND (SELECT count(*) FROM metric_defs WHERE product=?)<?`,
			product, m.Name, m.Kind, product, product, maxCatalog)
		if err := changed(result, err, errFull); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if kind != m.Kind {
		return errInvalid
	}
	if m.Headline {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM metric_defs WHERE product=? AND headline=1 AND name<>?`, product, m.Name).Scan(&count); err != nil {
			return err
		}
		if count >= 8 {
			return errFull
		}
	}
	if m.Categories == nil {
		m.Categories = []string{}
	}
	_, err = tx.ExecContext(ctx, `UPDATE metric_defs SET display_name=?,enabled=?,headline=?,format=?,chart=?,aggregation=?,
		persistent=?,categories=? WHERE product=? AND name=?`, m.DisplayName, m.Enabled, m.Headline, m.Format, m.Chart, m.Aggregation,
		m.Persistent, jsonText(m.Categories), product, m.Name)
	if err != nil {
		return err
	}
	return tx.Commit()
}

var safeCSVStart = regexp.MustCompile(`^[=+@\-\t\r\n]`)

func csvSafe(value string) string {
	trimmed := strings.TrimLeft(value, " \u00a0\ufeff")
	if safeCSVStart.MatchString(trimmed) {
		return "'" + value
	}
	return value
}
