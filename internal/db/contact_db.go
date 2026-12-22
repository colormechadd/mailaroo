package db

import (
	"context"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
)

func (db *DB) ListContacts(ctx context.Context, mailboxID uuid.UUID) ([]models.Contact, error) {
	var contacts []models.Contact
	err := db.SelectContext(ctx, &contacts, db.Rebind(`
		SELECT id, mailbox_id, first_name, last_name, email, phone,
		       street, city, state, postal_code, country, notes, custom_css, is_favorite,
		       create_datetime, update_datetime
		FROM contact
		WHERE mailbox_id = ?
		ORDER BY is_favorite DESC, lower(last_name) ASC, lower(first_name) ASC
	`), mailboxID)
	return contacts, err
}

func (db *DB) SearchContacts(ctx context.Context, mailboxID uuid.UUID, query string) ([]models.Contact, error) {
	pattern := "%" + query + "%"
	var contacts []models.Contact
	err := db.SelectContext(ctx, &contacts, db.Rebind(`
		SELECT id, mailbox_id, first_name, last_name, email, phone,
		       street, city, state, postal_code, country, notes, custom_css, is_favorite,
		       create_datetime, update_datetime
		FROM contact
		WHERE mailbox_id = ?
		  AND (
		    lower(first_name) LIKE lower(?)
		    OR lower(last_name) LIKE lower(?)
		    OR lower(email) LIKE lower(?)
		    OR lower(first_name || ' ' || last_name) LIKE lower(?)
		  )
		ORDER BY is_favorite DESC, lower(last_name) ASC, lower(first_name) ASC
		LIMIT 10
	`), mailboxID, pattern, pattern, pattern, pattern)
	return contacts, err
}

// SearchContactsForUser searches contacts across all mailboxes accessible to a user.
// Used by compose autocomplete where no single mailbox context exists.
func (db *DB) SearchContactsForUser(ctx context.Context, userID uuid.UUID, query string) ([]models.Contact, error) {
	pattern := "%" + query + "%"
	var contacts []models.Contact
	err := db.SelectContext(ctx, &contacts, db.Rebind(`
		SELECT c.id, c.mailbox_id, c.first_name, c.last_name, c.email, c.phone,
		       c.street, c.city, c.state, c.postal_code, c.country, c.notes, c.custom_css, c.is_favorite,
		       c.create_datetime, c.update_datetime
		FROM contact c
		JOIN mailbox_user mu ON mu.mailbox_id = c.mailbox_id
		WHERE mu.user_id = ?
		  AND mu.is_active = TRUE
		  AND (
		    lower(c.first_name) LIKE lower(?)
		    OR lower(c.last_name) LIKE lower(?)
		    OR lower(c.email) LIKE lower(?)
		    OR lower(c.first_name || ' ' || c.last_name) LIKE lower(?)
		  )
		ORDER BY c.is_favorite DESC, lower(c.last_name) ASC, lower(c.first_name) ASC
		LIMIT 10
	`), userID, pattern, pattern, pattern, pattern)
	return contacts, err
}

func (db *DB) GetContactByID(ctx context.Context, contactID, mailboxID uuid.UUID) (*models.Contact, error) {
	var c models.Contact
	err := db.GetContext(ctx, &c, db.Rebind(`
		SELECT id, mailbox_id, first_name, last_name, email, phone,
		       street, city, state, postal_code, country, notes, custom_css, is_favorite,
		       create_datetime, update_datetime
		FROM contact
		WHERE id = ? AND mailbox_id = ?
	`), contactID, mailboxID)
	return &c, err
}

func (db *DB) CreateContact(ctx context.Context, c models.Contact) (*models.Contact, error) {
	id := c.ID
	if id == uuid.Nil {
		id = uuid.Must(uuid.NewV7())
	}
	now := time.Now().UTC()

	var result models.Contact
	err := db.GetContext(ctx, &result, db.Rebind(`
		INSERT INTO contact (id, mailbox_id, first_name, last_name, email, phone, street, city, state, postal_code, country, notes, custom_css, is_favorite, create_datetime, update_datetime)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		RETURNING id, mailbox_id, first_name, last_name, email, phone,
		          street, city, state, postal_code, country, notes, custom_css, is_favorite,
		          create_datetime, update_datetime
	`), id, c.MailboxID, c.FirstName, c.LastName, c.Email, c.Phone,
		c.Street, c.City, c.State, c.PostalCode, c.Country, c.Notes, c.CustomCSS, c.IsFavorite, now, now)
	return &result, err
}

func (db *DB) UpdateContact(ctx context.Context, c models.Contact) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE contact
		SET first_name = ?, last_name = ?, email = ?, phone = ?,
		    street = ?, city = ?, state = ?, postal_code = ?, country = ?,
		    notes = ?, custom_css = ?, is_favorite = ?, update_datetime = ?
		WHERE id = ? AND mailbox_id = ?
	`), c.FirstName, c.LastName, c.Email, c.Phone,
		c.Street, c.City, c.State, c.PostalCode, c.Country,
		c.Notes, c.CustomCSS, c.IsFavorite, time.Now().UTC(), c.ID, c.MailboxID)
	return err
}

func (db *DB) DeleteContact(ctx context.Context, contactID, mailboxID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`DELETE FROM contact WHERE id = ? AND mailbox_id = ?`), contactID, mailboxID)
	return err
}

func (db *DB) ToggleContactFavorite(ctx context.Context, contactID, mailboxID uuid.UUID) error {
	_, err := db.ExecContext(ctx, db.Rebind(`
		UPDATE contact SET is_favorite = NOT is_favorite, update_datetime = ?
		WHERE id = ? AND mailbox_id = ?
	`), time.Now().UTC(), contactID, mailboxID)
	return err
}

func (db *DB) GetContactByEmail(ctx context.Context, mailboxID uuid.UUID, email string) (*models.Contact, error) {
	var c models.Contact
	err := db.GetContext(ctx, &c, db.Rebind(`
		SELECT id, mailbox_id, first_name, last_name, email, phone,
		       street, city, state, postal_code, country, notes, custom_css, is_favorite,
		       create_datetime, update_datetime
		FROM contact
		WHERE mailbox_id = ? AND lower(email) = lower(?)
	`), mailboxID, email)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (db *DB) UpsertContactFromEmail(ctx context.Context, mailboxID uuid.UUID, email, firstName, lastName string) error {
	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, db.Rebind(`
		INSERT INTO contact (id, mailbox_id, email, first_name, last_name, create_datetime, update_datetime)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (mailbox_id, email) DO NOTHING
	`), uuid.Must(uuid.NewV7()), mailboxID, email, firstName, lastName, now, now)
	return err
}
