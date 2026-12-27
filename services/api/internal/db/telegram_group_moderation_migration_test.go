package db

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// 旧验证单默认属于直接入群，重复升级不得丢失新申请或破坏事件幂等。
func TestIntegrationTelegramJoinRequestMigration(t *testing.T) {
	dsn := os.Getenv("EMBER_INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("需要独立集成测试库")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	migrate := func(file string) {
		t.Helper()
		body, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "infrastructure", "database", file))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
	}
	schema := fmt.Sprintf("itest_join_requests_%d", time.Now().UnixNano())
	exec("CREATE SCHEMA " + schema + "; SET LOCAL search_path TO " + schema)
	migrate("20261202_02_telegram_group_moderation.sql")
	exec(`INSERT INTO telegram_group_verifications (id,chat_id,telegram_user_id,token_hash,status,expires_at)
		VALUES ('old',-1,42,'hash1','pending',now()), ('old2',-1,42,'hash2','left',now())`)
	const migration = "20261227_01_telegram_join_requests.sql"
	migrate(migration)
	const insert = `INSERT INTO telegram_group_verifications
		(id,chat_id,telegram_user_id,token_hash,status,expires_at,source,request_update_id,requested_at,private_message_id,member_update_id) VALUES `
	exec(insert + `('new',-1,42,'hash3','join_pending',now(),'join_request',1,now(),12,13),
		('next',-1,42,'hash4','join_pending',now(),'join_request',2,now(),NULL,NULL)`)
	exec(`UPDATE telegram_group_verifications SET member_event_at = now() WHERE id = 'new'`)
	migrate(migration)
	var ok bool
	err = tx.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE source='direct' AND request_update_id IS NULL AND requested_at IS NULL AND member_event_at IS NULL)=2 AND
		count(*) FILTER (WHERE source='join_request' AND request_update_id=1 AND requested_at IS NOT NULL AND private_message_id=12 AND member_update_id=13 AND member_event_at=now())=1
		FROM telegram_group_verifications`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("旧记录兼容或重复迁移失败: %v", err)
	}
	_, err = tx.Exec(ctx, insert+`('dup',-1,42,'hash5','join_pending',now(),'join_request',1,now(),NULL,NULL)`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "uq_telegram_group_verifications_request_update" {
		t.Fatalf("重复申请事件缺少唯一约束: %v", err)
	}
}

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
