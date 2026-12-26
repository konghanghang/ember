// Package p115seatnotice 在车位事务提交后向车主和乘客分别发送私聊通知。
package p115seatnotice

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

// DispatchClosed 在空车队解散后使用同一批次的去重键通知车主。
func DispatchClosed(ctx context.Context, hostID string, ended time.Time) {
	Dispatch(ctx, "closed", closedHost(hostID, ended))
}

func closedHost(hostID string, ended time.Time) models.P115Seat {
	return models.P115Seat{HostUserID: &hostID, EndedAt: &ended}
}

// Dispatch 在返回前完成去重及绑定查找，只有通知投递异步执行。
func Dispatch(ctx context.Context, event string, seats ...models.P115Seat) {
	if len(seats) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	dispatch(ctx, db.DB, event, seats, func(ctx context.Context, n notifier.P115SeatNotification) {
		go notifier.GetSharedBotNotifier().NotifyP115Seat(context.WithoutCancel(ctx), n)
	})
}

// Observe 只在发现暂停或从暂停恢复时通知，查询正常车位不会产生首次恢复通知。
func Observe(ctx context.Context, serviceable bool, seats ...models.P115Seat) {
	if serviceable {
		Dispatch(ctx, "resumed", seats...)
		return
	}
	Dispatch(ctx, "paused", seats...)
}

func key(event, recipient string, seat models.P115Seat) string {
	if event == "resumed" {
		event = "paused"
	}
	id := seat.ID
	// 解散时同一车队的全部关系使用同一个结束时间，车主只收一次。
	if event == "closed" && recipient == "host" && seat.HostUserID != nil && seat.EndedAt != nil {
		id = *seat.HostUserID + ":" + strconv.FormatInt(seat.EndedAt.UnixMicro(), 10)
	}
	return event + ":" + recipient + ":" + id
}

// 同一条语句抢占两侧通知，避免解绑或重复请求产生错误接收人。
const recipientsSQL = `WITH recipients(seat_id, user_id, dedupe_key, recipient) AS (VALUES `

// 在登记或消费暂停标记的同一快照里复核服务资格，避免早先的页面查询在等待用量后覆盖新状态。
// 仅对本次车队计算一次实际在车人数。判断与 SeatAccountReady 和车位视图保持一致。
const serviceableSQL = `, ready_hosts AS (
	SELECT h.host_user_id FROM p115_seat_hosts h
	JOIN users u ON u.id=h.host_user_id
	JOIN plan_groups g ON g.key=COALESCE(u.plan_group, (SELECT key FROM plan_groups WHERE is_default ORDER BY key LIMIT 1)) AND g.p115_seat_host_enabled
	JOIN p115_accounts a ON a.owner_user_id=h.host_user_id AND a.role='playback'
	WHERE h.sharing_enabled AND h.host_user_id IN (SELECT user_id FROM recipients WHERE recipient='host')
	AND u.role='user' AND u.is_active AND u.resource_access_granted AND NOT u.emby_disabled AND NOT u.emby_access_disabled
	AND a.enabled AND a.cleanup_capacity_gb >= ? AND btrim(a.provider_user_id) <> ''
	AND btrim(a.target_parent_id) <> '' AND btrim(a.target_parent_path) <> ''
	AND (a.status='active' OR (a.status='cooling_down' AND a.cooldown_until <= CURRENT_TIMESTAMP))
	AND a.max_concurrent_streams > (SELECT count(*) FROM p115_seats s WHERE s.host_user_id=h.host_user_id AND s.status='active')
), observed AS (
	SELECT s.id, (h.host_user_id IS NOT NULL AND u.role='user' AND u.is_active AND u.resource_access_granted
		AND NOT u.emby_disabled AND NOT u.emby_access_disabled) AS ready
	FROM p115_seats s JOIN users u ON u.id=s.passenger_user_id
	LEFT JOIN ready_hosts h ON s.host_user_id=h.host_user_id
	WHERE s.status='active' AND s.id IN (SELECT seat_id FROM recipients)
)`

// 车主一次查看多名乘客时，只收一条同类状态通知。
const targetsSQL = ` RETURNING dedupe_key)
	SELECT DISTINCT recipient, users.telegram_id FROM claimed
	JOIN recipients USING (dedupe_key)
	LEFT JOIN users ON users.id = recipients.user_id`

// 暂停记录本身是恢复通知的凭据，恢复时原子消费，下一轮暂停可重新登记。
func dispatch(ctx context.Context, database *gorm.DB, event string, seats []models.P115Seat, send func(context.Context, notifier.P115SeatNotification)) {
	values := make([]string, 0, len(seats))
	args := make([]any, 0, 6*len(seats))
	for _, seat := range seats {
		if seat.ID == "" && (event != "closed" || seat.HostUserID == nil || seat.EndedAt == nil) {
			continue
		}
		values = append(values, `(?::varchar, ?::varchar, ?::varchar, 'host'), (?::varchar, ?::varchar, ?::varchar, 'passenger')`)
		args = append(args, seat.ID, seat.HostUserID, key(event, "host", seat), seat.ID, seat.PassengerUserID, key(event, "passenger", seat))
	}
	if len(values) == 0 {
		return
	}
	const insert = `INSERT INTO p115_seat_notifications (dedupe_key, sent_at)
		SELECT dedupe_key, CURRENT_TIMESTAMP FROM recipients WHERE user_id IS NOT NULL`
	const active = ` AND EXISTS (SELECT 1 FROM p115_seats WHERE id = recipients.seat_id AND status = 'active')`
	const once = ` ON CONFLICT (dedupe_key) DO NOTHING`
	var claim, observation string
	switch event {
	case "left", "removed", "closed":
		claim = insert + once
	case "joined":
		claim = insert + active + once
	case "paused", "resumed":
		observation = serviceableSQL
		args = append(args, p115account.MinCleanupCapacityGB)
		claim = insert + ` AND seat_id IN (SELECT id FROM observed WHERE NOT ready)` + once
		if event == "resumed" {
			claim = `DELETE FROM p115_seat_notifications WHERE dedupe_key IN (
				SELECT dedupe_key FROM recipients JOIN observed ON observed.id=recipients.seat_id WHERE observed.ready)`
		}
	default:
		return
	}
	var targets []struct {
		Recipient  string
		TelegramID int64
	}
	query := recipientsSQL + strings.Join(values, ",") + ")" + observation + ", claimed AS (" + claim + targetsSQL
	if err := database.WithContext(ctx).Raw(query, args...).Scan(&targets).Error; err != nil {
		logging.InfoCtx(ctx, "[P115Seat] 通知登记失败 event=%s count=%d", event, len(values))
		return
	}
	for _, t := range targets {
		if t.TelegramID <= 0 {
			logging.InfoCtx(ctx, "[P115Seat] 跳过未绑定接收人 event=%s recipient=%s", event, t.Recipient)
			continue
		}
		send(ctx, notifier.P115SeatNotification{TelegramID: t.TelegramID, Event: event, Recipient: t.Recipient})
	}
}
