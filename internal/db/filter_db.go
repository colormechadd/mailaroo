package db

import (
	"context"
	"database/sql"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

func (db *DB) fetchFilterRules(ctx context.Context, query string, args ...any) ([]*models.FilterRule, error) {
	var rawRules []models.FilterRule
	if err := db.SelectContext(ctx, &rawRules, db.Rebind(query), args...); err != nil {
		return nil, err
	}

	rules := make([]*models.FilterRule, len(rawRules))
	if len(rawRules) == 0 {
		return rules, nil
	}

	ruleIDs := make([]uuid.UUID, len(rawRules))
	byID := make(map[uuid.UUID]*models.FilterRule, len(rawRules))
	for i := range rawRules {
		rawRules[i].Conditions = []models.FilterCondition{}
		rules[i] = &rawRules[i]
		ruleIDs[i] = rawRules[i].ID
		byID[rawRules[i].ID] = rules[i]
	}

	condQuery, condArgs, err := sqlx.In(`
		SELECT id, rule_id, field, operator, value
		FROM mailbox_filter_condition
		WHERE rule_id IN (?)
		ORDER BY id ASC
	`, ruleIDs)
	if err != nil {
		return nil, err
	}

	var conds []models.FilterCondition
	if err := db.SelectContext(ctx, &conds, db.Rebind(condQuery), condArgs...); err != nil {
		return nil, err
	}

	for _, c := range conds {
		if r, ok := byID[c.RuleID]; ok {
			r.Conditions = append(r.Conditions, c)
		}
	}

	return rules, nil
}

func (db *DB) ListFilterRules(ctx context.Context, mailboxID uuid.UUID) ([]*models.FilterRule, error) {
	return db.fetchFilterRules(ctx, `
		SELECT id, mailbox_id, name, priority, is_active, match_all, action, stop_processing
		FROM mailbox_filter_rule
		WHERE mailbox_id = ?
		ORDER BY priority ASC
	`, mailboxID)
}

func (db *DB) GetActiveFilterRulesForMailbox(ctx context.Context, mailboxID uuid.UUID) ([]*models.FilterRule, error) {
	return db.fetchFilterRules(ctx, `
		SELECT id, mailbox_id, name, priority, is_active, match_all, action, stop_processing
		FROM mailbox_filter_rule
		WHERE mailbox_id = ? AND is_active = TRUE
		ORDER BY priority ASC
	`, mailboxID)
}

func (db *DB) GetFilterRuleByID(ctx context.Context, ruleID, mailboxID uuid.UUID) (*models.FilterRule, error) {
	rules, err := db.fetchFilterRules(ctx, `
		SELECT id, mailbox_id, name, priority, is_active, match_all, action, stop_processing
		FROM mailbox_filter_rule
		WHERE mailbox_id = ? AND id = ?
		ORDER BY priority ASC
	`, mailboxID, ruleID)
	if err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return nil, sql.ErrNoRows
	}
	return rules[0], nil
}

func (db *DB) CreateFilterRule(ctx context.Context, rule *models.FilterRule) error {
	if rule.ID == uuid.Nil {
		rule.ID = uuid.Must(uuid.NewV7())
	}

	return db.WithTx(ctx, func(tx *sqlx.Tx) error {
		_, err := tx.NamedExecContext(ctx, `
			INSERT INTO mailbox_filter_rule
				(id, mailbox_id, name, priority, is_active, match_all, action, stop_processing)
			VALUES
				(:id, :mailbox_id, :name, :priority, :is_active, :match_all, :action, :stop_processing)
		`, rule)
		if err != nil {
			return err
		}

		for i := range rule.Conditions {
			if rule.Conditions[i].ID == uuid.Nil {
				rule.Conditions[i].ID = uuid.Must(uuid.NewV7())
			}
			rule.Conditions[i].RuleID = rule.ID
			if _, err := tx.NamedExecContext(ctx, `
				INSERT INTO mailbox_filter_condition (id, rule_id, field, operator, value)
				VALUES (:id, :rule_id, :field, :operator, :value)
			`, rule.Conditions[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

func (db *DB) UpdateFilterRule(ctx context.Context, rule *models.FilterRule) error {
	return db.WithTx(ctx, func(tx *sqlx.Tx) error {
		res, err := tx.ExecContext(ctx, tx.Rebind(`
			UPDATE mailbox_filter_rule SET
				name = ?,
				priority = ?,
				is_active = ?,
				match_all = ?,
				action = ?,
				stop_processing = ?,
				update_datetime = ?
			WHERE id = ? AND mailbox_id = ?
		`), rule.Name, rule.Priority, rule.IsActive, rule.MatchAll, rule.Action, rule.StopProcessing, time.Now().UTC(), rule.ID, rule.MailboxID)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return sql.ErrNoRows
		}

		if _, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM mailbox_filter_condition WHERE rule_id = ?`), rule.ID); err != nil {
			return err
		}

		for i := range rule.Conditions {
			if rule.Conditions[i].ID == uuid.Nil {
				rule.Conditions[i].ID = uuid.Must(uuid.NewV7())
			}
			rule.Conditions[i].RuleID = rule.ID
			if _, err := tx.NamedExecContext(ctx, `
				INSERT INTO mailbox_filter_condition (id, rule_id, field, operator, value)
				VALUES (:id, :rule_id, :field, :operator, :value)
			`, rule.Conditions[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

func (db *DB) DeleteFilterRule(ctx context.Context, ruleID, mailboxID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		DELETE FROM mailbox_filter_rule WHERE id = ? AND mailbox_id = ?
	`), ruleID, mailboxID)
	return err
}

func (db *DB) ReorderFilterRules(ctx context.Context, mailboxID uuid.UUID, orderedIDs []uuid.UUID) error {
	now := time.Now().UTC()
	return db.WithTx(ctx, func(tx *sqlx.Tx) error {
		for i, id := range orderedIDs {
			if _, err := tx.ExecContext(ctx, tx.Rebind(`
				UPDATE mailbox_filter_rule SET priority = ?, update_datetime = ?
				WHERE id = ? AND mailbox_id = ?
			`), i, now, id, mailboxID); err != nil {
				return err
			}
		}
		return nil
	})
}
