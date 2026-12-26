package app

import (
	"context"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115seat"
	"github.com/konghang/ember/backend/internal/services/p115seatnotice"
)

// 两侧均未绑定 Telegram，验证真实 PostgreSQL 去重且不接触任何外部服务。
func TestIntegrationP115SeatNotify(t *testing.T) {
	h := newIntegrationHarness(t)
	host := h.seedUser(t, models.User{Username: "host", Email: "host@example.org"})
	member := h.seedUser(t, models.User{Username: "passenger", Email: "passenger@example.org"})
	other := h.seedUser(t, models.User{Username: "passenger2", Email: "passenger2@example.org"})
	seat := models.P115Seat{HostUserID: &host.ID, PassengerUserID: &member.ID, Status: "active"}
	seats := []models.P115Seat{seat, {HostUserID: &host.ID, PassengerUserID: &other.ID, Status: "active"}}
	if err := h.database.Create(&seats).Error; err != nil {
		t.Fatal(err)
	}
	seat = seats[0]
	check := func(event string, count int64) {
		t.Helper()
		var got int64
		err := h.database.Model(&models.P115SeatNotification{}).Where("dedupe_key LIKE ?", event+":%").Count(&got).Error
		if err != nil || got != count {
			t.Fatalf("%s notice count=%d want=%d err=%v", event, got, count, err)
		}
	}
	ctx := context.Background()
	ack := time.Now()
	if err := h.database.Create(&models.P115SeatHost{HostUserID: host.ID, SharingEnabled: true, RiskAcknowledgedAt: &ack}).Error; err != nil {
		t.Fatal(err)
	}
	account := integrationP115Account("notify", models.P115AccountRolePlayback, "fixture", "123")
	target, path, streams, capacity := "123", "/Playback", 3, 200
	account.OwnerUserID = &host.ID
	account.TargetParentID, account.TargetParentPath = &target, &path
	account.MaxConcurrentStreams, account.CleanupCapacityGB = &streams, &capacity
	account.Enabled, account.Status = true, models.P115AccountStatusActive
	if err := h.database.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	setAccess := func(allowed bool) {
		t.Helper()
		if err := h.database.Model(&models.User{}).Where("id = ?", host.ID).Update("resource_access_granted", allowed).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		p115seatnotice.Dispatch(ctx, "joined", seat)
	}
	check("joined", 2)
	// 过期开启快照不得在分组撤权后误报恢复。
	p115seatnotice.Observe(ctx, false, seats...)
	p115seatnotice.Observe(ctx, true, seats...)
	check("paused", 4)
	if err := h.database.Model(&models.PlanGroup{}).Where("key = ?", *host.PlanGroup).Update("p115_seat_host_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	p115seatnotice.Observe(ctx, true, seats...)
	check("paused", 0)
	for range 2 {
		setAccess(false)
		p115seatnotice.Observe(ctx, false, seats...)
		p115seatnotice.Observe(ctx, false, seat)
		// 旧的可用快照延迟抵达，不得误消费当前暂停标记。
		p115seatnotice.Observe(ctx, true, seat)
		check("paused", 4)
		setAccess(true)
		p115seatnotice.Observe(ctx, true, seats...)
		// 已恢复后即使先前不可用快照延迟到达，也不应再次通知暂停。
		p115seatnotice.Observe(ctx, false, seat)
		check("paused", 0)
	}
	now := time.Now()
	if err := h.database.Exec("UPDATE p115_seats SET status = 'ended', ended_at = ? WHERE host_user_id = ?", now, host.ID).Error; err != nil {
		t.Fatal(err)
	}
	p115seatnotice.Observe(ctx, false, seats...)
	p115seatnotice.Dispatch(ctx, "joined", seats[1])
	check("paused", 0)
	check("joined", 2)
	for i := range seats {
		seats[i].EndedAt = &now
	}
	p115seatnotice.Dispatch(ctx, "closed", seats...)
	check("closed", 3)
	team := p115seat.NewService("Asia/Shanghai")
	v, err := team.Host(ctx, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := team.Close(ctx, host.ID, v.SharingVersion); err != nil {
		t.Fatal(err)
	}
	check("closed", 4)
}
