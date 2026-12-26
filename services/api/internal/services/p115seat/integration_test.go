package p115seat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 每个测试使用独立 schema，执行真实迁移并隔离所有通知。
func integrationService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	dsn := os.Getenv("EMBER_INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置隔离 PostgreSQL 测试库")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("无效的测试库配置")
	}
	schema := fmt.Sprintf("p115seat_%d", time.Now().UnixNano())
	cfg.RuntimeParams["search_path"] = schema
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	conn := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = conn.Close() })
	tx, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("连接测试数据库失败")
	}
	if err := tx.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal("创建车位测试 schema 失败")
	}
	old := db.DB
	db.DB = tx
	t.Cleanup(func() {
		db.DB = old
		if tx.Exec("DROP SCHEMA "+schema+" CASCADE").Error != nil {
			t.Error("清理车位测试 schema 失败")
		}
	})
	dir, err := filepath.Abs("../../../../../infrastructure/database")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMBER_MIGRATIONS_DIR", dir)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	var group models.PlanGroup
	if err := tx.Where("is_default").First(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Model(&group).Update("p115_seat_host_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"captain", "alice", "bravo", "operator", "outsider"} {
		u := models.User{ID: name, Username: name, Email: name + "@example.test", Role: "user", PlanGroup: &group.Key, ResourceAccessGranted: true, IsOperator: name == "operator"}
		if err := tx.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Exec(`INSERT INTO p115_accounts(id,alias,owner_user_id,role,status,enabled,provider_user_id,cookie_ciphertext,app_type,user_agent,target_parent_id,target_parent_path,max_concurrent_streams,cleanup_capacity_gb,last_validated_at) VALUES ('seatacct','test','captain','playback','active',true,'12345','fixture','web','fixture','1','/test',3,200,now())`).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService("Asia/Shanghai")
	s.dispatch = func(context.Context, string, ...models.P115Seat) {}
	s.observe = func(context.Context, bool, ...models.P115Seat) {}
	s.closed = func(context.Context, string, time.Time) {}
	return s, tx
}

// 成员查询后在另一连接关闭再开启车队，旧列表不应拿到新车队的关闭凭据。
func TestIntegrationSeatReopenDuringList(t *testing.T) {
	s, tx := integrationService(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SetSharing(ctx, "captain", true, true, ""))
	must(s.Join(ctx, "alice", newCode(t, s)))
	before, err := s.Host(ctx, "captain")
	must(err)
	reopened := false
	must(tx.Callback().Query().After("gorm:query").Register("test:seat_reopen", func(q *gorm.DB) {
		if _, ok := q.Statement.Dest.(*[]models.P115Seat); !ok || reopened {
			return
		}
		reopened = true
		must(s.Close(ctx, "captain", before.SharingVersion))
		must(s.SetSharing(ctx, "captain", true, true, ""))
		must(s.Join(ctx, "bravo", newCode(t, s)))
	}))
	rows, _, err := s.List(ctx, "", 1, 10)
	must(err)
	if !reopened || len(rows) != 1 || len(rows[0].Passengers) != 1 || rows[0].Passengers[0].Username != "alice" {
		t.Fatal("未复现读取旧成员期间重开车队")
	}
	if err := s.Close(ctx, "captain", rows[0].SharingVersion); !errors.Is(err, ErrStale) {
		t.Fatalf("旧列表误操作重建后的车队: %v", err)
	}
	after, err := s.Seat(ctx, "bravo")
	must(err)
	if !after.IsPassenger {
		t.Fatal("新车队乘客被移除")
	}
}

// 未授权的用户仍可做乘客。切换车主分组只暂停服务，不核销邀请或删除成员。
func TestIntegrationSeatHostPlanSwitch(t *testing.T) {
	s, tx := integrationService(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	blocked := models.PlanGroup{Key: "no-sharing", Name: "No sharing"}
	must(tx.Create(&blocked).Error)
	setGroup := func(id string, key any) {
		t.Helper()
		must(tx.Model(&models.User{}).Where("id=?", id).Update("plan_group", key).Error)
	}
	setGroup("alice", blocked.Key)
	v, err := s.Host(ctx, "alice")
	must(err)
	if !v.CanJoin || v.CanEnable {
		t.Fatal("passenger blocked by own plan")
	}
	must(s.SetSharing(ctx, "captain", true, true, ""))
	must(s.Join(ctx, "alice", newCode(t, s)))
	code := newCode(t, s)
	setGroup("captain", blocked.Key)
	if err := s.Join(ctx, "bravo", code); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("paused invite: %v", err)
	}
	list, total, err := s.List(ctx, "", 1, 10)
	must(err)
	if total != 1 || len(list) != 1 || list[0].Serviceable || list[0].AvailableSeats != 0 || list[0].PassengerCount != 1 {
		t.Fatal("paused team missing or still open")
	}
	// 无指定分组时使用默认分组，旧邀请码仍可在有效期内使用。
	setGroup("captain", nil)
	must(s.Join(ctx, "bravo", code))
	current, err := s.Seat(ctx, "alice")
	must(err)
	if !current.Serviceable || current.PassengerCount != 2 {
		t.Fatal("original passenger was not restored")
	}
	setGroup("captain", blocked.Key)
	must(s.Leave(ctx, "alice", current.SeatID))
	must(s.SetSharing(ctx, "captain", false, false, list[0].SharingVersion))
}

func TestIntegrationSeatLifecycle(t *testing.T) {
	s, tx := integrationService(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	invite := func() CreatedInvite {
		t.Helper()
		v, err := s.CreateInvite(ctx, "captain")
		must(err)
		return v
	}
	if !errors.Is(s.SetSharing(ctx, "captain", true, false, ""), ErrRiskRequired) {
		t.Fatal("missing risk warning")
	}
	must(s.SetSharing(ctx, "captain", true, true, ""))
	expired := invite()
	must(tx.Exec("UPDATE p115_seat_invites SET expires_at = now() WHERE id = ?", expired.ID).Error)
	if !errors.Is(s.Join(ctx, "alice", expired.InviteCode), ErrInvalidInvite) {
		t.Fatal("expired code usable")
	}
	a, b, c := invite(), invite(), invite()
	if !errors.Is(s.RevokeInvite(ctx, "bravo", a.ID), ErrNotFound) {
		t.Fatal("unrelated user revoked another invitation")
	}
	if !errors.Is(s.Join(ctx, "captain", a.InviteCode), ErrConflict) {
		t.Fatal("self invite allowed")
	}
	must(s.Join(ctx, "alice", a.InviteCode))
	if !errors.Is(s.Join(ctx, "bravo", a.InviteCode), ErrInvalidInvite) {
		t.Fatal("invite replay")
	}
	if !errors.Is(s.SetSharing(ctx, "alice", true, true, ""), ErrConflict) {
		t.Fatal("dual role")
	}
	must(s.Join(ctx, "bravo", b.InviteCode))
	if !errors.Is(s.Join(ctx, "outsider", c.InviteCode), ErrConflict) {
		t.Fatal("overbooked")
	}
	v, err := s.Host(ctx, "captain")
	must(err)
	if v.PassengerCount != 2 || v.AvailableSeats != 0 || v.OwnerStreamLimit != 1 || len(v.Invites) != 1 || v.Passengers[0].Username == "alice" {
		t.Fatalf("unexpected capacity %+v", v)
	}
	if !errors.Is(s.Remove(ctx, "outsider", v.Passengers[0].SeatID), ErrNotFound) {
		t.Fatal("unrelated user removed passenger")
	}
	must(tx.Exec("UPDATE users SET resource_access_granted=false WHERE id='alice'").Error)
	seat, err := s.Seat(ctx, "alice")
	must(err)
	if !seat.IsPassenger || seat.Serviceable || seat.HostName == "captain" {
		t.Fatal("expiry must retain membership and privacy")
	}
	must(tx.Exec("UPDATE p115_accounts SET max_concurrent_streams=2 WHERE owner_user_id='captain'").Error)
	v, err = s.Host(ctx, "captain")
	must(err)
	if v.Serviceable || v.PassengerCount != 2 || v.OwnerStreamLimit != 2 || v.Passengers[1].Serviceable {
		t.Fatal("insufficient capacity")
	}
	must(tx.Exec("UPDATE p115_accounts SET enabled=false WHERE id='seatacct'").Error)
	v, err = s.Host(ctx, "captain")
	must(err)
	if !v.SharingEnabled || v.Serviceable || v.PassengerCount != 2 || v.AvailableSeats != 0 {
		t.Fatal("unavailable account should preserve team")
	}
	must(s.Leave(ctx, "alice", seat.SeatID))
	must(tx.Exec("UPDATE p115_accounts SET enabled=true WHERE id='seatacct'").Error)
	seat, err = s.Seat(ctx, "bravo")
	must(err)
	if !seat.Serviceable {
		t.Fatal("automatic recovery failed")
	}
	must(tx.Exec("UPDATE p115_accounts SET max_concurrent_streams=3 WHERE owner_user_id='captain'").Error)
	must(s.Join(ctx, "outsider", c.InviteCode))
	op := permission.WithOperator(ctx, "operator", "")
	list, total, err := s.List(op, "outsider", 1, 20)
	must(err)
	if total != 1 || len(list) != 1 || len(list[0].Passengers) != 2 || list[0].HostName == "captain" || len(list[0].Invites) != 0 {
		t.Fatal("operator search or privacy")
	}
	target := list[0].Passengers[0].SeatID
	if !errors.Is(s.End(op, target), permission.ErrReasonRequired) {
		t.Fatal("reason bypass")
	}
	if !errors.Is(s.Close(op, "captain", v.SharingVersion), permission.ErrProtectedTarget) {
		t.Fatal("operator closed team")
	}
	must(s.End(permission.WithOperator(ctx, "operator", "resolved"), target))
	if !errors.Is(s.End(ctx, target), ErrNotFound) {
		t.Fatal("duplicate end")
	}
	pending := invite()
	must(s.SetSharing(ctx, "captain", true, true, ""))
	if v.SharingVersion == "" || v.SharingVersion != list[0].SharingVersion {
		t.Fatal("missing version")
	}
	must(s.SetSharing(ctx, "captain", false, false, v.SharingVersion))
	must(s.SetSharing(ctx, "captain", true, true, ""))
	if !errors.Is(s.Close(ctx, "captain", v.SharingVersion), ErrStale) {
		t.Fatal("stale admin close")
	}
	if !errors.Is(s.SetSharing(ctx, "captain", false, false, v.SharingVersion), ErrStale) {
		t.Fatal("stale host close")
	}
	if !errors.Is(s.Join(ctx, "bravo", pending.InviteCode), ErrInvalidInvite) {
		t.Fatal("closed team invite replay")
	}
	revoked := invite()
	must(s.RevokeInvite(ctx, "captain", revoked.ID))
	if !errors.Is(s.Join(ctx, "bravo", revoked.InviteCode), ErrInvalidInvite) {
		t.Fatal("revoked invite usable")
	}
	for range 5 {
		if !errors.Is(s.Join(ctx, "outsider", "invalid"), ErrInvalidInvite) {
			t.Fatal("invalid code not rejected")
		}
	}
	valid := invite()
	if !errors.Is(s.Join(ctx, "outsider", valid.InviteCode), ErrRateLimited) {
		t.Fatal("lock was rolled back")
	}
	must(tx.Exec("UPDATE p115_seat_join_attempts SET window_started_at = now() - interval '2 hours', locked_until = now() - interval '1 second' WHERE user_id='outsider'").Error)
	must(s.Join(ctx, "outsider", valid.InviteCode))
	latest, err := s.Seat(ctx, "outsider")
	must(err)
	if !errors.Is(s.Leave(ctx, "outsider", latest.SeatNumber), ErrStale) {
		t.Fatal("display number accepted")
	}
	must(s.Leave(ctx, "outsider", latest.SeatID))
	must(s.Join(ctx, "outsider", invite().InviteCode))
	if !errors.Is(s.Leave(ctx, "outsider", latest.SeatID), ErrStale) {
		t.Fatal("stale leave")
	}
	var attempt models.P115SeatJoinAttempt
	must(tx.First(&attempt, "user_id = ?", "outsider").Error)
	if attempt.Attempts != 2 || attempt.ConsecutiveFailures != 0 || attempt.LockedUntil != nil || time.Since(attempt.WindowStartedAt) >= time.Hour {
		t.Fatal("expired window not reset")
	}
}

func TestIntegrationSeatConcurrentJoins(t *testing.T) {
	s, tx := integrationService(t)
	ctx := t.Context()
	if err := s.SetSharing(ctx, "captain", true, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Join(ctx, "operator", newCode(t, s)); err != nil {
		t.Fatal(err)
	}
	codes := []string{newCode(t, s), newCode(t, s)}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []string{"alice", "bravo"} {
		wg.Go(func() { errs[i] = s.Join(ctx, id, codes[i]) })
	}
	wg.Wait()
	if !(errs[0] == nil && errors.Is(errs[1], ErrConflict) || errs[1] == nil && errors.Is(errs[0], ErrConflict)) {
		t.Fatalf("last seat race: %v", errs)
	}
	op := permission.WithOperator(ctx, "operator", "test")
	rows, _, err := s.List(op, "", 1, 10)
	if err != nil || len(rows) != 1 || len(rows[0].Passengers) != 2 {
		t.Fatalf("list after race %v", err)
	}
	for _, p := range rows[0].Passengers {
		if p.CanEnd || !errors.Is(s.End(op, p.SeatID), permission.ErrProtectedTarget) {
			t.Fatal("operator managed personal team")
		}
	}
	if err := s.Remove(ctx, "captain", rows[0].Passengers[1].SeatID); err != nil {
		t.Fatal(err)
	}
	err = tx.Transaction(func(tr *gorm.DB) error {
		seats, err := EndForDeletion(tr, "operator")
		if err != nil {
			return err
		}
		if len(seats) != 1 || seats[0].PassengerUserID != nil || seats[0].HostUserID == nil {
			return errors.New("invalid deletion snapshot")
		}
		return tr.Delete(&models.User{}, "id = ?", "operator").Error
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Host(ctx, "captain")
	if err != nil || v.PassengerCount != 0 || v.AvailableSeats != 2 {
		t.Fatal("seat not released")
	}
	// 余位充足时两个请求并发使用同一邀请码，只允许一次成功。
	code := newCode(t, s)
	for i, id := range []string{"alice", "bravo"} {
		wg.Go(func() { errs[i] = s.Join(ctx, id, code) })
	}
	wg.Wait()
	if !(errs[0] == nil && errors.Is(errs[1], ErrInvalidInvite) || errs[1] == nil && errors.Is(errs[0], ErrInvalidInvite)) {
		t.Fatalf("duplicate invite race: %v", errs)
	}
	// 降路数和上车必须以同一车主锁串行，不能同时占满最后的车主路数。
	accounts, err := p115account.NewService(tx, strings.Repeat("k", 32), noCredentialCalls{})
	if err != nil {
		t.Fatal(err)
	}
	last := newCode(t, s)
	wg.Go(func() { errs[0] = s.Join(ctx, "outsider", last) })
	wg.Go(func() { _, errs[1] = accounts.UpdatePersonalConcurrency(ctx, "captain", 2) })
	wg.Wait()
	if !(errs[0] == nil && errors.Is(errs[1], p115account.ErrSeatCapacityConflict) || errors.Is(errs[0], ErrConflict) && errs[1] == nil) {
		t.Fatalf("reduction race: %v", errs)
	}
	v, err = s.Host(ctx, "captain")
	if err != nil || v.MaxConcurrentStreams != v.PassengerCount+1 || v.OwnerStreamLimit != 1 {
		t.Fatal("reduction overbooked")
	}
	rollback := errors.New("cancel deletion")
	err = tx.Transaction(func(tr *gorm.DB) error {
		ended, err := EndForDeletion(tr, "captain")
		if err != nil {
			return err
		}
		if len(ended) != v.PassengerCount || ended[0].HostUserID != nil {
			return errors.New("invalid host deletion snapshot")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	restored, err := s.Host(ctx, "captain")
	if err != nil || restored.PassengerCount != v.PassengerCount {
		t.Fatal("deletion rollback lost passengers")
	}
	if err := s.Close(ctx, "captain", restored.SharingVersion); err != nil {
		t.Fatal(err)
	}
	rows, total, err := s.List(ctx, "", 1, 20)
	if err != nil || len(rows) != 0 || total != 0 {
		t.Fatal("closed team still listed")
	}
}

func newCode(t *testing.T, s *Service) string {
	t.Helper()
	v, err := s.CreateInvite(t.Context(), "captain")
	if err != nil {
		t.Fatal(err)
	}
	return v.InviteCode
}

type noCredentialCalls struct{}

func (noCredentialCalls) ValidateCredential(context.Context, p115.Credential) (p115.AccountIdentity, error) {
	panic("unexpected external credential validation")
}

func TestIntegrationSeatInvitationBound(t *testing.T) {
	s, tx := integrationService(t)
	ctx := t.Context()
	if err := s.SetSharing(ctx, "captain", true, true, ""); err != nil {
		t.Fatal(err)
	}
	var first CreatedInvite
	for i := 0; i < 100; i++ {
		inv, err := s.CreateInvite(ctx, "captain")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = inv
		}
	}
	if err := s.RevokeInvite(ctx, "captain", first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateInvite(ctx, "captain"); !errors.Is(err, ErrRateLimited) {
		t.Fatal("hourly limit bypass")
	}
	if err := tx.Exec("UPDATE p115_seat_invites SET created_at=now()-interval '25 hours', expires_at=now()-interval '1 hour'").Error; err != nil {
		t.Fatal(err)
	}
	code := newCode(t, s)
	var n int64
	if err := tx.Model(&models.P115SeatInvite{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatal("expired invitation cleanup")
	}
	if err := tx.Exec("UPDATE p115_accounts SET max_concurrent_streams=2 WHERE owner_user_id='captain'").Error; err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var errs [2]error
	for i, id := range []string{"alice", "bravo"} {
		wg.Go(func() { errs[i] = s.Join(ctx, id, code) })
	}
	wg.Wait()
	if !(errs[0] == nil && errors.Is(errs[1], ErrInvalidInvite) || errs[1] == nil && errors.Is(errs[0], ErrInvalidInvite)) {
		t.Fatalf("last seat duplicate claim: %v", errs)
	}
	team, err := s.Host(ctx, "captain")
	if err != nil || team.PassengerCount != 1 {
		t.Fatal("last seat duplicate claim")
	}
	if err := s.Remove(ctx, "captain", team.Passengers[0].SeatID); err != nil {
		t.Fatal(err)
	}
	var closed int
	s.closed = func(context.Context, string, time.Time) { closed++ }
	v, err := s.Host(ctx, "captain")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(ctx, "captain", v.SharingVersion); err != nil || closed != 1 {
		t.Fatalf("empty team close %v,%d", err, closed)
	}
}
