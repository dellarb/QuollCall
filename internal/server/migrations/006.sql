-- SPDX-License-Identifier: AGPL-3.0-only
CREATE TABLE product_alert_rules (
    product TEXT NOT NULL REFERENCES products(slug) ON DELETE CASCADE,
    event TEXT NOT NULL CHECK (event IN ('feedback','installation','version','metric')),
    connector TEXT REFERENCES alert_connectors(id), config TEXT NOT NULL,
    PRIMARY KEY (product,event)
);
CREATE INDEX product_alert_rules_reference ON product_alert_rules(connector);

-- No row means off. A NULL connector follows the system default.
INSERT INTO product_alert_rules(product,event,connector,config)
    SELECT DISTINCT p.product,e.value,p.connector,p.config
    FROM product_alert_connectors p, json_each(p.config,'$.Events') e
    WHERE e.value IN ('feedback','installation','version','metric');
DROP TABLE product_alert_connectors;
