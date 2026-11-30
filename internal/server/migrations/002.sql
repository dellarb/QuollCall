-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE admin_tokens (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, hash BLOB NOT NULL UNIQUE, writable INTEGER NOT NULL,
    created INTEGER NOT NULL, last_used INTEGER, expires INTEGER, revoked INTEGER
);
