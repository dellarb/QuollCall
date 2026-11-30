// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

func saveHeartbeat(ctx context.Context, tx *sql.Tx, s submission, received int64, reported bool) ([]event, error) {
	p, fp, t := s.envelope.Product, s.fingerprint, s.telemetry
	_, err := tx.ExecContext(ctx, `INSERT INTO environments(product,name)
		SELECT ?,? WHERE (SELECT count(*) FROM environments WHERE product=?) < ?
		ON CONFLICT(product,name) DO NOTHING`, p, t.Environment, p, maxEnvironments)
	if err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM environments WHERE product=? AND name=?)", p, t.Environment).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, deny(400, "invalid_payload")
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO heartbeats(product,fingerprint,submission_id,timestamp,received,session_id,version,environment,
		platform,deployment,consent_level,consent_version,uptime_seconds) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p, fp, s.envelope.SubmissionID, s.envelope.Timestamp, received, t.SessionID, s.envelope.Version, t.Environment, t.Platform, t.Deployment, t.ConsentLevel, t.ConsentVersion, t.UptimeSeconds)
	if err != nil {
		return nil, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE identities SET last_contact=max(last_contact,?),first_telemetry=coalesce(first_telemetry,?),
		last_telemetry=?,version=?,environment=?,platform=?,deployment=?,consent_level=?,consent_version=?
		WHERE product=? AND fingerprint=? AND (last_telemetry IS NULL OR last_telemetry<=?)`, received, received, received, s.envelope.Version,
		t.Environment, t.Platform, t.Deployment, t.ConsentLevel, t.ConsentVersion, p, fp, received)
	if err != nil {
		return nil, err
	}
	var events []event
	if !reported {
		events = append(events, event{Kind: "installation", Product: p, Fingerprint: fp})
	}
	// Versions are kept until the per-product cap needs room, so a returning
	// version is not announced again just because it went unseen for a while.
	result, err = tx.ExecContext(ctx, "UPDATE versions SET last_seen=max(last_seen,?) WHERE product=? AND version=?", received, p, s.envelope.Version)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM versions WHERE rowid IN (SELECT rowid FROM versions WHERE product=?
			ORDER BY last_seen,rowid LIMIT max(0,(SELECT count(*) FROM versions WHERE product=?)-?))`, p, p, maxVersions-1); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO versions(product,version,last_seen) VALUES(?,?,?)", p, s.envelope.Version, received); err != nil {
			return nil, err
		}
		events = append(events, event{Kind: "version", Product: p, Value: s.envelope.Version})
	}
	for name, val := range t.Metrics {
		newMetric, err := saveMetric(ctx, tx, p, name, val, id, received)
		if err != nil {
			return nil, err
		}
		if newMetric {
			events = append(events, event{Kind: "metric", Product: p, Value: name})
		}
	}
	for name, count := range t.Errors {
		_, err = tx.ExecContext(ctx, `INSERT INTO error_defs(product,name)
			SELECT ?,? WHERE (SELECT count(*) FROM error_defs WHERE product=?) < ?
			ON CONFLICT(product,name) DO NOTHING`, p, name, p, maxCatalog)
		if err != nil {
			return nil, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO error_values(heartbeat,name,count)
			SELECT ?,?,? WHERE EXISTS (SELECT 1 FROM error_defs WHERE product=? AND name=?)`, id, name, count, p, name)
		if err != nil {
			return nil, err
		}
	}
	return events, nil
}

func saveMetric(ctx context.Context, tx *sql.Tx, product, name string, value any, id, received int64) (bool, error) {
	var kind string
	var numeric, category any
	switch v := value.(type) {
	case float64:
		kind, numeric = "number", v
	case bool:
		kind, numeric = "boolean", 0
		if v {
			numeric = 1
		}
	case string:
		kind, category = "category", v
	}
	var knownType, catJSON string
	var enabled, observed bool
	err := tx.QueryRowContext(ctx, `SELECT kind,enabled,categories,first_seen IS NOT NULL FROM metric_defs
		WHERE product=? AND name=?`, product, name).Scan(&knownType, &enabled, &catJSON, &observed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if kind == "category" {
			return false, nil
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO metric_defs(product,name,kind,first_seen,last_seen)
			SELECT ?,?,?,?,? WHERE (SELECT count(*) FROM metric_defs WHERE product=?) < ?`, product, name, kind, received, received, product, maxCatalog)
		if err != nil {
			return false, err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return false, err
		}
	case err != nil:
		return false, err
	default:
		if !enabled || knownType != kind {
			return false, nil
		}
		if kind == "category" {
			var allowed []string
			if err := decodeText(catJSON, &allowed); err != nil {
				return false, err
			}
			if !slices.Contains(allowed, category.(string)) {
				return false, nil
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE metric_defs SET first_seen=coalesce(first_seen,?),last_seen=max(coalesce(last_seen,0),?)
			WHERE product=? AND name=?`, received, received, product, name)
		if err != nil {
			return false, err
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO metric_values(heartbeat,name,number,category) VALUES(?,?,?,?)", id, name, numeric, category)
	return !observed, err
}
