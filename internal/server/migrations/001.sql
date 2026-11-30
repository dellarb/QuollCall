-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE settings (name TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE products (
    slug TEXT PRIMARY KEY, name TEXT NOT NULL, settings TEXT NOT NULL
);
CREATE TABLE identities (
    product TEXT NOT NULL REFERENCES products(slug),
    fingerprint TEXT NOT NULL, public_key BLOB NOT NULL, proof TEXT NOT NULL, difficulty INTEGER NOT NULL,
    first_contact INTEGER NOT NULL, last_contact INTEGER NOT NULL,
    first_telemetry INTEGER, last_telemetry INTEGER,
    first_feedback INTEGER, last_feedback INTEGER,
    version TEXT NOT NULL DEFAULT '', environment TEXT NOT NULL DEFAULT '', platform TEXT NOT NULL DEFAULT '',
    deployment TEXT NOT NULL DEFAULT '', consent_level INTEGER, consent_version INTEGER,
    blocked INTEGER NOT NULL DEFAULT 0, excluded INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (product, fingerprint)
);
CREATE INDEX identities_contact ON identities(product,last_contact);
CREATE INDEX identities_telemetry ON identities(product,last_telemetry);
CREATE INDEX identities_first_report ON identities(product,first_telemetry);
CREATE TABLE heartbeats (
    id INTEGER PRIMARY KEY,
    product TEXT NOT NULL, fingerprint TEXT NOT NULL, submission_id TEXT NOT NULL,
    timestamp TEXT NOT NULL, received INTEGER NOT NULL, session_id TEXT NOT NULL,
    version TEXT NOT NULL, environment TEXT NOT NULL, platform TEXT NOT NULL, deployment TEXT NOT NULL,
    consent_level INTEGER NOT NULL, consent_version INTEGER NOT NULL, uptime_seconds INTEGER,
    FOREIGN KEY(product,fingerprint) REFERENCES identities(product,fingerprint) ON DELETE CASCADE
);
CREATE INDEX heartbeats_window ON heartbeats(product,received,id);
CREATE INDEX heartbeats_identity ON heartbeats(product,fingerprint,received,id);
CREATE INDEX heartbeats_prune ON heartbeats(received,id);
CREATE TABLE environments (
    product TEXT NOT NULL REFERENCES products(slug), name TEXT NOT NULL,
    PRIMARY KEY(product,name)
);
CREATE TABLE versions (
    product TEXT NOT NULL REFERENCES products(slug), version TEXT NOT NULL, last_seen INTEGER NOT NULL,
    PRIMARY KEY(product,version)
);
CREATE TABLE metric_defs (
    product TEXT NOT NULL REFERENCES products(slug), name TEXT NOT NULL, kind TEXT NOT NULL,
    first_seen INTEGER, last_seen INTEGER, display_name TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1, headline INTEGER NOT NULL DEFAULT 0,
    format TEXT NOT NULL DEFAULT 'number', chart TEXT NOT NULL DEFAULT 'line',
    aggregation TEXT NOT NULL DEFAULT '', persistent INTEGER NOT NULL DEFAULT 0,
    categories TEXT NOT NULL DEFAULT '[]', PRIMARY KEY(product,name)
);
CREATE TABLE metric_values (
    heartbeat INTEGER NOT NULL REFERENCES heartbeats(id) ON DELETE CASCADE,
    name TEXT NOT NULL, number REAL, category TEXT, PRIMARY KEY(heartbeat,name)
);
CREATE TABLE error_defs (
    product TEXT NOT NULL REFERENCES products(slug), name TEXT NOT NULL,
    PRIMARY KEY(product,name)
);
CREATE TABLE error_values (
    heartbeat INTEGER NOT NULL REFERENCES heartbeats(id) ON DELETE CASCADE,
    name TEXT NOT NULL, count INTEGER NOT NULL, PRIMARY KEY(heartbeat,name)
);
CREATE TABLE feedback (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    product TEXT NOT NULL REFERENCES products(slug), fingerprint TEXT NOT NULL, submission_id TEXT NOT NULL,
    received INTEGER NOT NULL, timestamp TEXT NOT NULL, version TEXT NOT NULL,
    type TEXT NOT NULL, subject TEXT NOT NULL, message TEXT NOT NULL, reply_email TEXT NOT NULL, metadata TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'new', priority TEXT NOT NULL DEFAULT 'normal',
    tags TEXT NOT NULL DEFAULT '[]', notes TEXT NOT NULL DEFAULT ''
);
CREATE INDEX feedback_product ON feedback(product,received,id);
CREATE INDEX feedback_identity ON feedback(product,fingerprint,received);
CREATE TABLE accepted (
    product TEXT NOT NULL, fingerprint TEXT NOT NULL, endpoint TEXT NOT NULL, submission_id TEXT NOT NULL,
    digest BLOB NOT NULL, received INTEGER NOT NULL,
    PRIMARY KEY(product,fingerprint,endpoint,submission_id)
);
CREATE INDEX accepted_rate ON accepted(product,fingerprint,endpoint,received);
CREATE INDEX accepted_expiry ON accepted(received);
CREATE TABLE admissions (received INTEGER NOT NULL);
CREATE INDEX admissions_time ON admissions(received);
