// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/dellarb/quollcall/protocol"
	_ "modernc.org/sqlite"
)

const (
	maxProducts     = 64
	maxIdentities   = 100_000
	maxCatalog      = 250
	maxEnvironments = 32
	maxVersions     = 1024
	defaultCapacity = 5_000_000_000
)

var (
	//go:embed migrations/*.sql
	migrations embed.FS
	errInvalid = errors.New("invalid settings or record")
	errFull    = errors.New("resource limit reached")
)

type Settings struct {
	Telemetry      *bool    `json:"telemetry,omitempty"`
	Feedback       *bool    `json:"feedback,omitempty"`
	Proof          *int     `json:"proof,omitempty"`
	TelemetryRate  *int     `json:"telemetry_rate,omitempty"`
	FeedbackRate   *int     `json:"feedback_rate,omitempty"`
	NewIPRate      *int     `json:"registration_ip_rate,omitempty"`
	FeedbackIPRate *int     `json:"feedback_ip_rate,omitempty"`
	TelemetryDays  *int     `json:"telemetry_days,omitempty"`
	IdentityDays   *int     `json:"identity_days,omitempty"`
	FeedbackDays   *int     `json:"feedback_days,omitempty"`
	InactiveDays   *int     `json:"inactive_days,omitempty"`
	HeadlineEnvs   []string `json:"headline_environments,omitempty"`
	FeedbackTypes  []string `json:"feedback_types,omitempty"`
}

type Product struct {
	Slug     string   `json:"slug"`
	Name     string   `json:"name"`
	Settings Settings `json:"settings"`
}

type Store struct {
	db       *sql.DB
	path     string
	dsn      string
	now      func() time.Time
	capacity int64
}

func Open(path string, capacity int64) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: path}
	dsn.RawQuery = "_pragma=foreign_keys(1)&_pragma=busy_timeout(4000)&_pragma=journal_mode(WAL)&_pragma=journal_size_limit(16777216)&_pragma=secure_delete(ON)"
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	// One connection serializes SQLite transactions and avoids writer-upgrade races.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if capacity == 0 {
		capacity = defaultCapacity
	}
	s := &Store{db: db, path: path, dsn: dsn.String(), now: time.Now, capacity: capacity}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	if version > len(files) {
		return errors.New("database schema is newer than this binary")
	}
	for i := version; i < len(files); i++ {
		f, err := migrations.ReadFile("migrations/" + files[i].Name())
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(f)); err != nil {
			return fmt.Errorf("migration %s: %w", files[i].Name(), err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			return err
		}
	}
	var check string
	if err := tx.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return errors.New("SQLite quick check failed")
	}
	return tx.Commit()
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadJSON(ctx context.Context, q querier, sql string, dst any, args ...any) error {
	var raw string
	if err := q.QueryRowContext(ctx, sql, args...).Scan(&raw); err != nil {
		return err
	}
	return decodeText(raw, dst)
}

func decodeText(raw string, dst any) error { return json.Unmarshal([]byte(raw), dst) }

func jsonText(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func ptr[T any](v T) *T { return &v }

func baseSettings() Settings {
	return Settings{
		Telemetry: ptr(true), Feedback: ptr(true), Proof: ptr(protocol.DefaultProof), TelemetryRate: ptr(1),
		FeedbackRate: ptr(5), NewIPRate: ptr(5), FeedbackIPRate: ptr(5),
		TelemetryDays: ptr(365), IdentityDays: ptr(365), FeedbackDays: ptr(365), InactiveDays: ptr(30),
		FeedbackTypes: []string{"general", "bug", "feature_request"},
	}
}

func effective(ctx context.Context, q querier, overrides Settings) (Settings, error) {
	settings := baseSettings()
	err := loadJSON(ctx, q, "SELECT value FROM settings WHERE name='defaults'", &settings)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return settings, err
	}
	err = json.Unmarshal([]byte(jsonText(overrides)), &settings)
	return settings, err
}

func validSettings(v Settings) bool {
	ranges := []struct {
		value    *int
		min, max int
	}{
		{v.Proof, 0, protocol.MaxProof}, {v.TelemetryRate, 1, 60}, {v.FeedbackRate, 1, 60},
		{v.NewIPRate, 1, 60}, {v.FeedbackIPRate, 1, 60}, {v.TelemetryDays, 1, 730}, {v.IdentityDays, 1, 730},
		{v.FeedbackDays, 1, 730}, {v.InactiveDays, 1, 365},
	}
	for _, r := range ranges {
		if r.value != nil && (*r.value < r.min || *r.value > r.max) {
			return false
		}
	}
	return validLabels(v.FeedbackTypes, 16) && validLabels(v.HeadlineEnvs, maxEnvironments)
}

func validLabels(labels []string, max int) bool {
	if len(labels) > max {
		return false
	}
	seen := make(map[string]bool, len(labels))
	for _, label := range labels {
		if seen[label] || !protocol.Label.MatchString(label) {
			return false
		}
		seen[label] = true
	}
	return true
}

func (s *Store) saveProduct(ctx context.Context, p Product, create bool) error {
	if !protocol.Slug.MatchString(p.Slug) || p.Name == "" || !protocol.CleanText(p.Name, 100, false) || !validSettings(p.Settings) {
		return errInvalid
	}
	if create {
		result, err := s.db.ExecContext(ctx, `INSERT INTO products(slug,name,settings)
			SELECT ?,?,? WHERE (SELECT count(*) FROM products) < ? ON CONFLICT(slug) DO NOTHING`, p.Slug, p.Name, jsonText(p.Settings), maxProducts)
		return changed(result, err, errFull)
	}
	result, err := s.db.ExecContext(ctx, "UPDATE products SET name=?,settings=? WHERE slug=?", p.Name, jsonText(p.Settings), p.Slug)
	return changed(result, err, sql.ErrNoRows)
}

func changed(result sql.Result, err, missing error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return missing
	}
	return err
}

func pageUsage(ctx context.Context, q querier) (int64, error) {
	var bytes int64
	err := q.QueryRowContext(ctx, `SELECT (p.page_count-f.freelist_count)*s.page_size
		FROM pragma_page_count p, pragma_freelist_count f, pragma_page_size s`).Scan(&bytes)
	return bytes, err
}

func (s *Store) walSize() int64 {
	if info, err := os.Stat(s.path + "-wal"); err == nil {
		return info.Size()
	}
	return 0
}

func (s *Store) walLimit() int64 {
	return min(256<<20, max(16<<20, s.capacity/8))
}

func (s *Store) capacityTarget() int64 {
	// Leave room for one maximum submission and its indexes.
	return s.capacity - min(256<<10, s.capacity/8)
}

func (s *Store) ensureCapacity(ctx context.Context, tx *sql.Tx) (bool, error) {
	if s.walSize() > s.walLimit() {
		return false, nil
	}
	usage, err := pageUsage(ctx, tx)
	if err != nil {
		return false, err
	}
	target := s.capacityTarget()
	if usage <= target {
		return true, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM heartbeats WHERE id IN
		(SELECT id FROM heartbeats ORDER BY received,id LIMIT 128)`); err != nil {
		return false, err
	}
	usage, err = pageUsage(ctx, tx)
	return usage <= target, err
}
