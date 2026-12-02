package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTelegramReminderMigrationContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "infrastructure", "database", "20261202_01_add_telegram_reminder_logs.sql"))
	if err != nil {
		t.Fatal(err)
	}
	sql := string(content)
	for _, fragment := range []string{
		"CREATE TABLE IF NOT EXISTS telegram_reminder_logs",
		"dedupe_key",
		"reminder_type",
		"CREATE UNIQUE INDEX IF NOT EXISTS uq_telegram_reminder_logs_type_dedupe",
		"CREATE INDEX IF NOT EXISTS idx_telegram_reminder_logs_user_created",
	} {
		if !strings.Contains(sql, fragment) {
			t.Errorf("missing expected migration fragment: %s", fragment)
		}
	}
	for _, unsafe := range []string{"DROP TABLE", "TRUNCATE", "DELETE FROM"} {
		if strings.Contains(sql, unsafe) {
			t.Errorf("unexpected unsafe statement in migration: %s", unsafe)
		}
	}
}
