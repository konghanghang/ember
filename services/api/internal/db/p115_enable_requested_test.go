package db

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestIntegrationP115EnableRequestedMigration(t *testing.T) {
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
	exec := func(q string) {
		t.Helper()
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "infrastructure", "database", "20261226_09_p115_enable_requested.sql"))
	if err != nil {
		t.Fatal(err)
	}
	exec(`CREATE TEMP TABLE p115_accounts(
   role text, enabled boolean, status text, owner_user_id text, emby_path_prefix text, source_root_id text,
   target_parent_id text, target_parent_path text, max_concurrent_streams int
 );
 INSERT INTO p115_accounts(role,enabled,status) VALUES ('playback',true,'active'),('playback',false,'expired'),('playback',false,'revoked')`)
	exec(string(body))
	// 模拟凭证拒绝后的等待恢复状态与换号后待核实路径。
	exec(`UPDATE p115_accounts SET enabled=false WHERE status='active';
 INSERT INTO p115_accounts(role,enabled,status,owner_user_id,target_parent_path) VALUES ('playback',false,'pending','owner','/video');
 INSERT INTO p115_accounts(role,enabled,status,emby_path_prefix) VALUES ('source',false,'pending','/media')`)
	exec(string(body))
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT bool_and(enable_requested = (status='active')) FROM p115_accounts`).Scan(&ok); err != nil || !ok {
		t.Fatalf("错误的启用意愿回填: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE p115_accounts SET enabled=true WHERE status='pending'`); err == nil {
		t.Fatal("未核实目录不应允许启用")
	}
}
