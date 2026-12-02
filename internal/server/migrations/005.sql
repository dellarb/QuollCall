-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE alert_connectors (
    id TEXT PRIMARY KEY, name TEXT NOT NULL COLLATE NOCASE UNIQUE, config TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0,1))
);
CREATE UNIQUE INDEX alert_connectors_default ON alert_connectors(is_default) WHERE is_default=1;

-- No row means no shared connector. A NULL connector follows the system default.
CREATE TABLE product_alert_connectors (
    product TEXT PRIMARY KEY REFERENCES products(slug) ON DELETE CASCADE,
    connector TEXT REFERENCES alert_connectors(id), config TEXT NOT NULL
);
CREATE INDEX product_alert_connectors_reference ON product_alert_connectors(connector);
