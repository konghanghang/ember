package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/konghang/ember/backend/internal/models"
)

// 验证迁移可在已有车队上重放，物理删除用户后仍保留历史且已用邀请码不会复活。
func TestIntegrationP115SeatMigration(t *testing.T) {
	h := newIntegrationHarness(t)
	host := h.seedUser(t, models.User{Username: "seat-host", Email: "host@example.org"})
	member := h.seedUser(t, models.User{Username: "seat-member", Email: "member@example.org"})
	exec := func(query string, args ...any) {
		t.Helper()
		if err := h.database.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	reject := func(constraint, query string, args ...any) {
		t.Helper()
		err := h.database.Exec(query, args...).Error
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != constraint {
			t.Fatalf("expected %s, got %v", constraint, err)
		}
	}
	check := func(query string) {
		t.Helper()
		var ok bool
		if err := h.database.Raw(query).Scan(&ok).Error; err != nil || !ok {
			t.Fatalf("expected true for %s: %v", query, err)
		}
	}

	now := time.Now()
	seat := models.P115Seat{HostUserID: &host.ID, PassengerUserID: &member.ID, Status: "active"}
	invite := models.P115SeatInvite{
		HostUserID: host.ID, CodeHash: strings.Repeat("a", 64), ExpiresAt: now.Add(24 * time.Hour),
		UsedAt: &now, UsedByUserID: &member.ID,
	}
	for _, record := range []any{
		&models.P115SeatHost{HostUserID: host.ID, SharingEnabled: true, RiskAcknowledgedAt: &now},
		&seat, &invite,
		&models.P115SeatNotification{DedupeKey: "first"},
		&models.P115SeatJoinAttempt{UserID: member.ID, Attempts: 5, ConsecutiveFailures: 5},
	} {
		if err := h.database.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	if seat.ID == "" || invite.ID == "" {
		t.Fatal("seat and invite require generated IDs")
	}
	const join = "INSERT INTO p115_seats (id,host_user_id,passenger_user_id,status) VALUES (?, ?, ?, 'active')"
	sql, err := os.ReadFile(filepath.Join(integrationMigrationsDir(t), "20261226_02_p115_shared_seats.sql"))
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sql))
	check("SELECT to_regclass('idx_playback_transfer_tasks_physical') IS NOT NULL")
	check("SELECT sharing_enabled FROM p115_seat_hosts")
	check("SELECT attempts = 5 FROM p115_seat_join_attempts")
	reject("uq_p115_seats_active_passenger", join, "duplicate", host.ID, member.ID)
	reject("ck_p115_seats_distinct_users", join, "self", host.ID, host.ID)
	reject("p115_seat_notifications_pkey", "INSERT INTO p115_seat_notifications (dedupe_key) VALUES ('first')")
	reject("uq_p115_seat_invites_code_hash", "INSERT INTO p115_seat_invites (id, host_user_id, code_hash, expires_at) SELECT 'duplicate', host_user_id, code_hash, expires_at FROM p115_seat_invites")
	reject("ck_p115_seat_invites_terminal", "UPDATE p115_seat_invites SET revoked_at = now()")
	reject("ck_p115_seats_status", "DELETE FROM users WHERE id = ?", member.ID)
	exec("UPDATE p115_seats SET status = 'ended', ended_at = now(), end_reason = 'left'")
	exec(join, "again", host.ID, member.ID)
	exec("UPDATE p115_seats SET status = 'ended', ended_at = now(), end_reason = 'deleted' WHERE status = 'active'")
	exec("DELETE FROM users WHERE id = ?", member.ID)
	check("SELECT used_at IS NOT NULL AND used_by_user_id IS NULL FROM p115_seat_invites")
	check("SELECT count(*) = 0 FROM p115_seat_join_attempts")
	exec("DELETE FROM users WHERE id = ?", host.ID)
	check("SELECT count(*) = 0 FROM p115_seat_hosts")
	check("SELECT count(*) = 0 FROM p115_seat_invites")
	check("SELECT count(*) = 2 AND count(host_user_id) = 0 AND count(passenger_user_id) = 0 FROM p115_seats")
}
