package db

import (
	"context"
	"database/sql"
	"regexp"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

type MailDB interface {
	LookupMailboxByAddress(ctx context.Context, address string) (*models.Mailbox, uuid.UUID, error)
}

func (db *DB) LookupMailboxByAddress(ctx context.Context, address string) (*models.Mailbox, uuid.UUID, error) {
	if db.IsSQLite() {
		return db.lookupMailboxByAddressSQLite(ctx, address)
	}

	var result struct {
		models.Mailbox
		MappingID uuid.UUID `db:"mapping_id"`
	}

	// Use PostgreSQL's case-insensitive regex operator (~*) to match the address
	err := db.GetContext(ctx, &result, `
		SELECT
			m.id, m.name,
			am.id as mapping_id
		FROM address_mapping am
		JOIN mailbox m ON am.mailbox_id = m.id
		WHERE am.is_active = TRUE
		  AND $1 ~* am.address_pattern
		ORDER BY am.priority DESC
		LIMIT 1
	`, address)

	if err != nil {
		return nil, uuid.Nil, err
	}

	return &result.Mailbox, result.MappingID, nil
}

func (db *DB) lookupMailboxByAddressSQLite(ctx context.Context, address string) (*models.Mailbox, uuid.UUID, error) {
	var rows []struct {
		models.Mailbox
		MappingID      uuid.UUID `db:"mapping_id"`
		AddressPattern string    `db:"address_pattern"`
	}

	err := db.SelectContext(ctx, &rows, `
		SELECT
			m.id, m.name,
			am.id AS mapping_id,
			am.address_pattern
		FROM address_mapping am
		JOIN mailbox m ON am.mailbox_id = m.id
		WHERE am.is_active = TRUE
		ORDER BY am.priority DESC
	`)
	if err != nil {
		return nil, uuid.Nil, err
	}

	for _, row := range rows {
		re, err := regexp.Compile("(?i)" + row.AddressPattern)
		if err != nil {
			continue
		}
		if re.MatchString(address) {
			mb := row.Mailbox
			return &mb, row.MappingID, nil
		}
	}

	return nil, uuid.Nil, sql.ErrNoRows
}
