// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"database/sql"
	"errors"

	"github.com/dellarb/quollcall/protocol"
)

const systemConnector = "default"

var errConnectorInUse = errors.New("connector is in use")

type alertConnector struct {
	Destination
	IsDefault bool
	UsedBy    string
}

type alertPolicy struct {
	Events                                       []string
	IncludeMessage, IncludeContext, IncludeReply bool
}

func (p alertPolicy) apply(d *Destination) {
	d.Events = p.Events
	d.IncludeMessage, d.IncludeContext, d.IncludeReply = p.IncludeMessage, p.IncludeContext, p.IncludeReply
}

type connectorSelection struct {
	Choice string
	alertPolicy
}

func (s *Store) alertConnectors(ctx context.Context) ([]alertConnector, error) {
	return list(ctx, s.db, func(r scanner) (alertConnector, error) {
		var c alertConnector
		var id, name, config string
		err := r.Scan(&id, &name, &config, &c.IsDefault, &c.UsedBy)
		if err == nil {
			err = decodeText(config, &c.Destination)
		}
		c.ID, c.Name = id, name
		return c, err
	}, `SELECT c.id,c.name,c.config,c.is_default,coalesce((
		SELECT group_concat(p.product, ', ' ORDER BY p.product) FROM product_alert_connectors p
		WHERE p.connector=c.id OR (p.connector IS NULL AND c.is_default=1)
	), '') FROM alert_connectors c ORDER BY c.name,c.id`)
}

func (s *Store) alertConnector(ctx context.Context, id string) (Destination, error) {
	return scanDestination(s.db.QueryRowContext(ctx, "SELECT id,'',name,config FROM alert_connectors WHERE id=?", id))
}

func (s *Store) saveAlertConnector(ctx context.Context, d Destination) error {
	if !validTransport(d) {
		return errInvalid
	}
	id, name := d.ID, d.Name
	d.ID, d.Name = "", ""
	if id == "" {
		result, err := s.db.ExecContext(ctx, `INSERT INTO alert_connectors(id,name,config) VALUES(?,?,?)
			ON CONFLICT(name) DO NOTHING`, protocol.RandomID(), name, jsonText(d))
		return changed(result, err, errInvalid)
	}
	result, err := s.db.ExecContext(ctx, `UPDATE alert_connectors SET name=?,config=? WHERE id=?
		AND NOT EXISTS (SELECT 1 FROM alert_connectors WHERE name=? AND id<>?)`, name, jsonText(d), id, name, id)
	return changed(result, err, errInvalid)
}

func (s *Store) deleteAlertConnector(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM alert_connectors WHERE id=? AND NOT EXISTS (
		SELECT 1 FROM product_alert_connectors WHERE connector=alert_connectors.id
		OR (connector IS NULL AND alert_connectors.is_default=1)
	)`, id)
	return changed(result, err, errConnectorInUse)
}

func (s *Store) setDefaultAlertConnector(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE alert_connectors SET is_default=0 WHERE is_default=1
		AND (?<>'' OR NOT EXISTS (SELECT 1 FROM product_alert_connectors WHERE connector IS NULL))`, id); err != nil {
		return err
	}
	if id == "" {
		var inUse bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM alert_connectors WHERE is_default=1)").Scan(&inUse); err != nil {
			return err
		}
		if inUse {
			return errConnectorInUse
		}
	} else {
		result, err := tx.ExecContext(ctx, "UPDATE alert_connectors SET is_default=1 WHERE id=?", id)
		if err := changed(result, err, errInvalid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) connectorSelection(ctx context.Context, product string) (connectorSelection, error) {
	selection := connectorSelection{alertPolicy: alertPolicy{Events: []string{"feedback"}}}
	var config string
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(connector,?),config FROM product_alert_connectors WHERE product=?`, systemConnector, product).
		Scan(&selection.Choice, &config)
	if errors.Is(err, sql.ErrNoRows) {
		return selection, nil
	}
	if err == nil {
		err = decodeText(config, &selection.alertPolicy)
	}
	return selection, err
}

func (s *Store) saveConnectorSelection(ctx context.Context, product, choice string, policy alertPolicy) error {
	if choice == "" {
		_, err := s.db.ExecContext(ctx, "DELETE FROM product_alert_connectors WHERE product=?", product)
		return err
	}
	if (choice != systemConnector && !protocol.ID.MatchString(choice)) || !validAlertEvents(policy.Events) {
		return errInvalid
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO product_alert_connectors(product,connector,config)
		SELECT ?,nullif(?,?),? WHERE EXISTS (
			SELECT 1 FROM alert_connectors WHERE id=? OR (?=? AND is_default=1)
		) ON CONFLICT(product) DO UPDATE SET connector=excluded.connector,config=excluded.config`,
		product, choice, systemConnector, jsonText(policy), choice, choice, systemConnector)
	return changed(result, err, errInvalid)
}

func (s *Store) notificationDestinations(ctx context.Context, product string) ([]Destination, error) {
	destinations, err := s.destinations(ctx, product)
	if err != nil {
		return nil, err
	}
	var d Destination
	var name, config, policyConfig string
	err = s.db.QueryRowContext(ctx, `SELECT c.name,c.config,p.config FROM product_alert_connectors p
		JOIN alert_connectors c ON c.id=p.connector OR (p.connector IS NULL AND c.is_default=1)
		WHERE p.product=?`, product).Scan(&name, &config, &policyConfig)
	if errors.Is(err, sql.ErrNoRows) {
		return destinations, nil
	}
	if err != nil {
		return nil, err
	}
	var policy alertPolicy
	if err := decodeText(config, &d); err != nil {
		return nil, err
	}
	if err := decodeText(policyConfig, &policy); err != nil {
		return nil, err
	}
	d.Name, d.Product = name, product
	policy.apply(&d)
	return append(destinations, d), nil
}
