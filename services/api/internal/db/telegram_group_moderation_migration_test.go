package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTelegramGroupModerationMigrationContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "infrastructure", "database", "20261202_02_telegram_group_moderation.sql"))
	if err != nil {
		t.Fatal(err)
	}
	sql := string(content)
	for _, fragment := range []string{
		"CREATE TABLE IF NOT EXISTS telegram_group_verifications",
		"CREATE UNIQUE INDEX IF NOT EXISTS uq_telegram_group_verifications_token_hash",
		"CREATE INDEX IF NOT EXISTS idx_telegram_group_verifications_chat_user_status",
		"CREATE INDEX IF NOT EXISTS idx_telegram_group_verifications_status_expires",
		"CREATE TABLE IF NOT EXISTS telegram_keyword_rules",
		"CREATE INDEX IF NOT EXISTS idx_telegram_keyword_rules_enabled_priority",
		"CREATE TABLE IF NOT EXISTS telegram_group_bans",
		"CREATE INDEX IF NOT EXISTS idx_telegram_group_bans_chat_user_status",
		"CREATE INDEX IF NOT EXISTS idx_telegram_group_bans_status_created",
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
