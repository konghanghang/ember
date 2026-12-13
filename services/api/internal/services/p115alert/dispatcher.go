// Package p115alert 把 115 账号运行期状态变化分发为 Telegram 告警：
// expired 发给账号所有者，error 发给管理员，cooling_down 发给管理员并按账号与原因 24 小时去重。
package p115alert

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	redis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

const (
	coolingDownDedupeTTL = 24 * time.Hour
	dedupeKeyPrefix      = "ember:p115_account_alert:v1:"
	dispatchTimeout      = 5 * time.Second
	redisCommandTimeout  = 500 * time.Millisecond
	occurredAtLayout     = "2006-01-02 15:04:05"

	recipientAdmin = "admin"
	recipientOwner = "owner"
)

var errDedupeUnavailable = errors.New("p115 alert dedupe unavailable")

// Dispatcher 实现 p115account.AccountAlertSink，异步决定接收人并调用 Bot。
type Dispatcher struct {
	send            func(context.Context, notifier.P115AccountAlertNotification)
	ownerTelegramID func(ctx context.Context, userID string) (int64, bool, error)
	claim           func(ctx context.Context, key string, ttl time.Duration) (bool, error)
	location        func() *time.Location
}

// NewDispatcherFromURL 使用共享 BotNotifier、全局数据库与 Redis 创建分发器；Redis 不可用时 cooling_down 告警被跳过。
func NewDispatcherFromURL(redisURL string) (*Dispatcher, io.Closer) {
	client := newRedisClient(redisURL)
	d := &Dispatcher{
		send:            notifier.GetSharedBotNotifier().NotifyP115AccountAlert,
		ownerTelegramID: lookupOwnerTelegramID,
		claim:           redisClaim(client),
		location:        configpkg.LoadConfiguredTimezone,
	}
	if client == nil {
		return d, nil
	}
	return d, client
}

// AccountStatusChanged 立即返回，在后台完成接收人解析、去重与发送。
func (d *Dispatcher) AccountStatusChanged(ctx context.Context, event p115account.AccountAlertEvent) {
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dispatchTimeout)
		defer cancel()
		d.dispatch(ctx, event)
	}()
}

// dispatch 按状态决定接收人；任一前置条件不满足时只记日志不发送。
func (d *Dispatcher) dispatch(ctx context.Context, event p115account.AccountAlertEvent) {
	notification := notifier.P115AccountAlertNotification{
		Recipient:    recipientAdmin,
		AccountAlias: event.Alias,
		AccountKind:  accountKind(event.OwnerUserID),
		AccountRole:  string(event.Role),
		ReasonCode:   event.ReasonCode,
		OccurredAt:   event.OccurredAt.In(d.location()).Format(occurredAtLayout),
	}

	switch event.Status {
	case models.P115AccountStatusExpired:
		notification.Event = "expired"
		if event.OwnerUserID != "" {
			telegramID, ok, err := d.ownerTelegramID(ctx, event.OwnerUserID)
			if err != nil || !ok {
				logging.InfoCtx(ctx, "[P115Alert] 跳过所有者告警 accountId=%s ownerUserId=%s reason=%s",
					event.AccountID, event.OwnerUserID, ownerSkipReason(err))
				return
			}
			notification.Recipient = recipientOwner
			notification.OwnerTelegramID = telegramID
		}
	case models.P115AccountStatusError:
		notification.Event = "error"
	case models.P115AccountStatusCoolingDown:
		notification.Event = "cooling_down"
		claimed, err := d.claim(ctx, dedupeKeyPrefix+event.AccountID+":"+event.ReasonCode, coolingDownDedupeTTL)
		if err != nil {
			logging.InfoCtx(ctx, "[P115Alert] 冷却告警去重不可用，跳过 accountId=%s reasonCode=%s", event.AccountID, event.ReasonCode)
			return
		}
		if !claimed {
			return
		}
	default:
		return
	}

	logging.InfoCtx(ctx, "[P115Alert] 发送账号告警 accountId=%s event=%s recipient=%s reasonCode=%s",
		event.AccountID, notification.Event, notification.Recipient, event.ReasonCode)
	d.send(ctx, notification)
}

func accountKind(ownerUserID string) string {
	if ownerUserID != "" {
		return "personal"
	}
	return "system"
}

func ownerSkipReason(err error) string {
	if err != nil {
		return "lookup_failed"
	}
	return "telegram_not_bound"
}

// lookupOwnerTelegramID 读取个人账号所有者绑定的 Telegram ID；未绑定或用户不存在返回 ok=false。
func lookupOwnerTelegramID(ctx context.Context, userID string) (int64, bool, error) {
	var user models.User
	err := db.DB.WithContext(ctx).Select("id", "telegram_id").Where("id = ?", userID).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if user.TelegramID == nil || *user.TelegramID == 0 {
		return 0, false, nil
	}
	return *user.TelegramID, true, nil
}

// redisClaim 用 SET NX EX 抢占去重标记；client 为 nil 时总是返回不可用。
func redisClaim(client *redis.Client) func(context.Context, string, time.Duration) (bool, error) {
	return func(ctx context.Context, key string, ttl time.Duration) (bool, error) {
		if client == nil {
			return false, errDedupeUnavailable
		}
		return client.SetNX(ctx, key, "1", ttl).Result()
	}
}

func newRedisClient(rawURL string) *redis.Client {
	if rawURL == "" || strings.TrimSpace(rawURL) != rawURL {
		return nil
	}
	options, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil
	}
	options.DialTimeout = redisCommandTimeout
	options.ReadTimeout = redisCommandTimeout
	options.WriteTimeout = redisCommandTimeout
	options.ContextTimeoutEnabled = true
	options.MaxRetries = -1
	return redis.NewClient(options)
}
