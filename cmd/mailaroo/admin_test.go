package main

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/colormechadd/mailaroo/internal/config"
	"github.com/colormechadd/mailaroo/internal/db"
	"github.com/colormechadd/mailaroo/pkg/auth"
	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// executeCommand is a helper to run a cobra command and capture output
func executeCommand(args ...string) (string, error) {
	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs(args)

	err := rootCmd.Execute()
	return buf.String(), err
}

func setupCLITestDB(t *testing.T) (*db.DB, func()) {
	t.Helper()

	testURL := "sqlite://" + filepath.Join(t.TempDir(), "mailaroo_test_cli.db")

	t.Setenv("MAILAROO_DATABASE_URL", testURL)
	t.Setenv("DATABASE_URL", testURL)

	database, err := db.Connect(testURL)
	require.NoError(t, err)

	_, err = database.MigrateUp(context.Background())
	require.NoError(t, err)

	cfg, err = config.LoadConfig()
	require.NoError(t, err)

	return database, func() {
		database.Close()
	}
}

func TestAdminUserCommands(t *testing.T) {
	database, cleanup := setupCLITestDB(t)
	defer cleanup()

	ctx := context.Background()

	t.Run("user add", func(t *testing.T) {
		output, err := executeCommand("admin", "user", "add", "clitest", "password123")
		assert.NoError(t, err)
		assert.Contains(t, output, "User clitest created")

		user, err := database.GetUserByUsername(ctx, "clitest")
		assert.NoError(t, err)
		assert.Equal(t, "clitest", user.Username)
		assert.False(t, user.IsAdmin)

		match, _ := auth.ComparePassword("password123", user.PasswordHash)
		assert.True(t, match)
	})

	t.Run("user add --admin", func(t *testing.T) {
		output, err := executeCommand("admin", "user", "add", "--admin", "adminuser", "adminpass")
		assert.NoError(t, err)
		assert.Contains(t, output, "User adminuser created")

		user, err := database.GetUserByUsername(ctx, "adminuser")
		assert.NoError(t, err)
		assert.True(t, user.IsAdmin)

		match, _ := auth.ComparePassword("adminpass", user.PasswordHash)
		assert.True(t, match)
	})

	t.Run("user list", func(t *testing.T) {
		output, err := executeCommand("admin", "user", "list")
		assert.NoError(t, err)
		assert.Contains(t, output, "clitest")
	})
}

func TestAdminMailboxCommands(t *testing.T) {
	database, cleanup := setupCLITestDB(t)
	defer cleanup()

	ctx := context.Background()

	// Seed user
	userID := uuid.Must(uuid.NewV7())
	user := &models.User{
		ID:           userID,
		Username:     "mailboxuser",
		PasswordHash: "hash",
		IsActive:     true,
	}
	err := database.CreateUser(ctx, user)
	assert.NoError(t, err)

	t.Run("mailbox add", func(t *testing.T) {
		output, err := executeCommand("admin", "mailbox", "add", "mailboxuser", "Work")
		assert.NoError(t, err)
		assert.Contains(t, output, "Mailbox Work created")

		// Verify in DB
		var count int
		err = database.GetContext(ctx, &count, database.Rebind("SELECT COUNT(*) FROM mailbox m JOIN mailbox_user mu ON mu.mailbox_id = m.id WHERE mu.user_id = ? AND m.name = 'Work'"), user.ID)
		assert.NoError(t, err)
		assert.Equal(t, 1, count)
	})

	t.Run("add-mapping", func(t *testing.T) {
		var mailboxID string
		err := database.GetContext(ctx, &mailboxID, "SELECT id FROM mailbox WHERE name = 'Work' LIMIT 1")
		assert.NoError(t, err)

		output, err := executeCommand("admin", "mailbox", "add-mapping", mailboxID, `.*@work.com`, "50")
		assert.NoError(t, err)
		assert.Contains(t, output, "Mapping .*@work.com created")

		// Verify in DB
		var pattern string
		err = database.GetContext(ctx, &pattern, database.Rebind("SELECT address_pattern FROM address_mapping WHERE mailbox_id = ?"), mailboxID)
		assert.NoError(t, err)
		assert.Equal(t, `.*@work.com`, pattern)
	})
}

func TestAdminSendingAddressCommands(t *testing.T) {
	database, cleanup := setupCLITestDB(t)
	defer cleanup()

	ctx := context.Background()

	// Seed user
	userID := uuid.Must(uuid.NewV7())
	user := &models.User{
		ID:           userID,
		Username:     "sauser",
		PasswordHash: "hash",
		IsActive:     true,
	}
	err := database.CreateUser(ctx, user)
	assert.NoError(t, err)

	t.Run("sending-address add", func(t *testing.T) {
		// First create a mailbox
		mbID := uuid.Must(uuid.NewV7())
		err := database.CreateMailbox(ctx, &models.Mailbox{ID: mbID, Name: "Inbox"}, user.ID)
		assert.NoError(t, err)

		output, err := executeCommand("admin", "sending-address", "add", "sauser", mbID.String(), "me@example.com")
		assert.NoError(t, err)
		assert.Contains(t, output, "Sending address me@example.com added")

		// Verify in DB
		var count int
		err = database.GetContext(ctx, &count, database.Rebind("SELECT COUNT(*) FROM sending_address WHERE user_id = ? AND address = 'me@example.com'"), user.ID)
		assert.NoError(t, err)
		assert.Equal(t, 1, count)
	})

	t.Run("sending-address list", func(t *testing.T) {
		output, err := executeCommand("admin", "sending-address", "list", "sauser")
		assert.NoError(t, err)
		assert.Contains(t, output, "me@example.com")
	})

	t.Run("sending-address deactivate", func(t *testing.T) {
		var saID string
		err := database.GetContext(ctx, &saID, "SELECT id FROM sending_address WHERE address = 'me@example.com' LIMIT 1")
		assert.NoError(t, err)

		output, err := executeCommand("admin", "sending-address", "deactivate", saID)
		assert.NoError(t, err)
		assert.Contains(t, output, "deactivated")

		// Verify in DB
		var isActive bool
		err = database.GetContext(ctx, &isActive, database.Rebind("SELECT is_active FROM sending_address WHERE id = ?"), saID)
		assert.NoError(t, err)
		assert.False(t, isActive)
	})
}
