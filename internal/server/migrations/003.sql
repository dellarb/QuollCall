-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE destinations (
    id TEXT PRIMARY KEY, product TEXT NOT NULL REFERENCES products(slug), name TEXT NOT NULL,
    config TEXT NOT NULL
);
CREATE INDEX destinations_product ON destinations(product,name);
CREATE TABLE notification_deliveries (
    id TEXT PRIMARY KEY, product TEXT NOT NULL REFERENCES products(slug),
    destination_name TEXT NOT NULL, event TEXT NOT NULL,
    feedback_id INTEGER REFERENCES feedback(id) ON DELETE CASCADE, created INTEGER NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'pending', http_status INTEGER
);
CREATE INDEX deliveries_feedback ON notification_deliveries(feedback_id,created);
CREATE INDEX deliveries_product ON notification_deliveries(product,created);
CREATE INDEX deliveries_expiry ON notification_deliveries(created);
