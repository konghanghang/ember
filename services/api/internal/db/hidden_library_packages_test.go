package db

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const packageMigration = "20261226_08_hidden_library_packages"

func TestPackageMigrationFingerprint(t *testing.T) {
	for _, required := range []string{"hidden_library_configs.config_version", "hidden_library_members.package_id", "user_hidden_library_history.library_id", "user_hidden_library_access.active"} {
		found := false
		for _, c := range schemaFingerprintColumns {
			if c.migration == packageMigration && c.table+"."+c.column == required {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing fingerprint %s", required)
		}
	}
}

// 在独立事务内模拟旧库升级、重叠来源和成员移除，避免依赖线上实例。
func TestIntegrationPackageMigration(t *testing.T) {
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
	migrate := func(name string) {
		t.Helper()
		body, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "infrastructure", "database", name+".sql"))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
	}
	check := func(q string) {
		t.Helper()
		var ok bool
		if err := tx.QueryRow(ctx, q).Scan(&ok); err != nil || !ok {
			t.Fatalf("migration assertion failed: %s (%v)", q, err)
		}
	}
	schema := fmt.Sprintf("itest_packages_%d", time.Now().UnixNano())
	exec("CREATE SCHEMA " + schema + "; SET LOCAL search_path TO " + schema)
	exec(`CREATE TABLE users(id varchar(25) PRIMARY KEY); INSERT INTO users VALUES ('member');
		CREATE TABLE point_ledger(id text PRIMARY KEY);`)
	migrate("20261226_07_hidden_libraries")
	exec(`INSERT INTO hidden_library_configs(library_id,library_name,library_type,points_per_month,enabled,unavailable)
		VALUES ('one','旧库','movies',20,false,false),('two','二','tvshows',40,true,false),('three','三','tvshows',50,false,true);
		INSERT INTO user_hidden_library_grants(id,user_id,library_id,status,version,expires_at,last_redeemed_at,expiry_notified_for)
		VALUES ('g1','member','one','active',4,now()+interval '2 days',now(),now()+interval '2 days'),
		('g2','member','two','expired',2,now()-interval '1 day',now(),NULL),
		('g3','member','three','active',1,now()+interval '2 days',now(),NULL);
		INSERT INTO point_ledger VALUES ('existing','{"version":4}');`)
	migrate(packageMigration)
	check(`SELECT config_version=1 AND points_per_month=20 AND NOT enabled AND library_type='movies' FROM hidden_library_configs WHERE library_id='one'`)
	check(`SELECT count(*)=3 AND bool_and(library_id=package_id) FROM hidden_library_members`)
	check(`SELECT count(*)=3 AND bool_and(user_id='member' AND library_id IN ('one','two','three')) FROM user_hidden_library_history`)
	check(`SELECT count(*)=3 AND count(*) FILTER (WHERE active AND library_id='one')=1 AND count(*) FILTER (WHERE active)=1 FROM user_hidden_library_access`)
	exec(`UPDATE hidden_library_configs SET config_version=3 WHERE library_id='one';
		INSERT INTO hidden_library_configs(library_id,library_name,library_type,points_per_month) VALUES ('bundle','组合','bundle',40);
		INSERT INTO user_hidden_library_grants(id,user_id,library_id,status,version,expires_at,last_redeemed_at)
		VALUES ('g4','member','bundle','expired',1,now()-interval '1 day',now());
		INSERT INTO hidden_library_members VALUES ('one','two','二','tvshows');
		INSERT INTO hidden_library_members VALUES ('two','after-expiry','后增库','movies');
		DELETE FROM hidden_library_members WHERE package_id='one' AND library_id='one';`)
	migrate(packageMigration)
	check(`SELECT NOT EXISTS (SELECT 1 FROM user_hidden_library_access WHERE library_id='after-expiry')`)
	check(`SELECT count(*)=3 FROM user_hidden_library_history`)
	check(`SELECT count(*)=3 AND count(*) FILTER (WHERE active)=1 AND bool_or(library_id='two' AND library_name='二' AND active) AND bool_or(library_id='one' AND NOT active) FROM user_hidden_library_access`)
	check(`SELECT count(*)=1 AND min(library_id)='two' FROM hidden_library_members WHERE package_id='one'`)
	check(`SELECT config_version=3 FROM hidden_library_configs WHERE library_id='one'`)
	check(`SELECT config_version=1 AND NOT EXISTS (SELECT 1 FROM hidden_library_members WHERE package_id='bundle') FROM hidden_library_configs WHERE library_id='bundle'`)
	check(`SELECT version=4 AND expires_at=expiry_notified_for FROM user_hidden_library_grants WHERE id='g1'`)
	check(`SELECT redemption='{"version":4}'::jsonb FROM point_ledger WHERE id='existing'`)
	exec(`UPDATE user_hidden_library_grants SET expires_at=now()-interval '1 hour' WHERE id='g1'`)
	check(`SELECT NOT bool_or(active) FROM user_hidden_library_access`)
	exec(`UPDATE user_hidden_library_grants SET status='revoked',expires_at=now()+interval '1 day' WHERE id='g1';
		INSERT INTO hidden_library_members VALUES ('one','after-revocation','后增库','movies');`)
	migrate(packageMigration)
	check(`SELECT NOT EXISTS (SELECT 1 FROM user_hidden_library_access WHERE library_id='after-revocation')`)
	check(`SELECT NOT bool_or(active) FROM user_hidden_library_access`)
	exec("DELETE FROM users WHERE id='member'")
	check("SELECT count(*)=0 FROM user_hidden_library_access")
}
