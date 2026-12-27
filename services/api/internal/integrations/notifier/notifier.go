package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	logpkg "github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	configpkg "github.com/konghang/ember/backend/internal/config"
)

// SubscriptionNotification 新订阅通知数据
type SubscriptionNotification struct {
	ID         string  `json:"id"`
	UserName   string  `json:"userName"`
	Type       string  `json:"type"`
	Name       string  `json:"name"`
	TmdbID     string  `json:"tmdbId"`
	Season     int     `json:"season"`
	PosterPath *string `json:"posterPath"`
	Note       *string `json:"note"`
}

// SubscriptionAutoApprovedNotification 是按套餐分组额度自动通过后发给管理员的只读通知。
type SubscriptionAutoApprovedNotification struct {
	ID                  string  `json:"id"`
	UserName            string  `json:"userName"`
	Type                string  `json:"type"`
	Name                string  `json:"name"`
	TmdbID              string  `json:"tmdbId"`
	Season              int     `json:"season"`
	PosterPath          *string `json:"posterPath"`
	Note                *string `json:"note"`
	PlanGroupKey        string  `json:"planGroupKey"`
	PlanGroupName       string  `json:"planGroupName,omitempty"`
	AutoApprovedOrdinal int     `json:"autoApprovedOrdinal"`
	DailyLimit          int     `json:"dailyLimit"`
	ReviewedAt          *string `json:"reviewedAt,omitempty"`
}

// SubscriptionAdminDelivery 是 Bot 返回的单条管理员审批消息投递结果。
type SubscriptionAdminDelivery struct {
	AdminTelegramID int64   `json:"adminTelegramId"`
	ChatID          int64   `json:"chatId"`
	MessageID       *int64  `json:"messageId,omitempty"`
	HasPhoto        bool    `json:"hasPhoto"`
	DeliveryStatus  string  `json:"deliveryStatus"`
	FailureReason   *string `json:"failureReason,omitempty"`
}

// SubscriptionAdminNotificationRef 是 API 请求 Bot 同步管理员消息时传入的消息引用。
type SubscriptionAdminNotificationRef struct {
	ID              string `json:"id"`
	AdminTelegramID int64  `json:"adminTelegramId"`
	ChatID          int64  `json:"chatId"`
	MessageID       int64  `json:"messageId"`
	HasPhoto        bool   `json:"hasPhoto"`
}

// SubscriptionAdminSyncRequest 描述一次订阅审批结果对管理员消息的批量同步。
type SubscriptionAdminSyncRequest struct {
	SubscriptionID string                             `json:"subscriptionId"`
	UserName       string                             `json:"userName"`
	Type           string                             `json:"type"`
	Name           string                             `json:"name"`
	TmdbID         string                             `json:"tmdbId"`
	Season         int                                `json:"season"`
	PosterPath     *string                            `json:"posterPath"`
	Note           string                             `json:"note,omitempty"`
	Status         string                             `json:"status"`
	RejectReason   string                             `json:"rejectReason,omitempty"`
	ReviewedAt     *string                            `json:"reviewedAt,omitempty"`
	Notifications  []SubscriptionAdminNotificationRef `json:"notifications"`
}

// SubscriptionAdminSyncResult 是 Bot 对单条管理员审批消息的编辑结果。
type SubscriptionAdminSyncResult struct {
	ID             string  `json:"id"`
	DeliveryStatus string  `json:"deliveryStatus"`
	FailureReason  *string `json:"failureReason,omitempty"`
}

type subscriptionNotifyResponse struct {
	Deliveries []SubscriptionAdminDelivery `json:"deliveries"`
}

type subscriptionAdminSyncResponse struct {
	Results []SubscriptionAdminSyncResult `json:"results"`
}

// SubscriptionResultNotification 订阅结果通知数据
type SubscriptionResultNotification struct {
	TelegramID     int64   `json:"telegramId"`
	SubscriptionID string  `json:"subscriptionId"`
	UserName       string  `json:"userName"`
	Type           string  `json:"type"`
	Name           string  `json:"name"`
	TmdbID         string  `json:"tmdbId"`
	Season         int     `json:"season"`
	PosterPath     *string `json:"posterPath"`
	Status         string  `json:"status"`
	RejectReason   string  `json:"rejectReason,omitempty"`
	ReviewedAt     *string `json:"reviewedAt,omitempty"`
	IngestedAt     *string `json:"ingestedAt,omitempty"`
}

// RegistrationNotification 新用户注册通知数据
type RegistrationNotification struct {
	ID               string  `json:"id"`
	UserName         string  `json:"userName"`
	Email            string  `json:"email"`
	EmbyID           string  `json:"embyId"`
	RegistrationMode string  `json:"registrationMode"`
	ExpiresAt        *string `json:"expiresAt"`
}

// UserDisabledNotification 用户自动禁用管理员通知数据
type UserDisabledNotification struct {
	UserID           string `json:"userId"`
	UserName         string `json:"userName"`
	EmbyID           string `json:"embyId"`
	Reason           string `json:"reason"`
	PlanGroup        string `json:"planGroup,omitempty"`
	PlanGroupName    string `json:"planGroupName,omitempty"`
	DisabledAt       string `json:"disabledAt"`
	BusinessTimezone string `json:"businessTimezone,omitempty"`
	PeriodDays       int    `json:"periodDays,omitempty"`
	MinMinutes       int    `json:"minMinutes,omitempty"`
	WatchedSeconds   *int64 `json:"watchedSeconds,omitempty"`
}

// PaymentSuccessNotification 支付成功通知数据
//
// 出于"通知内容长期落 Telegram 服务器"的考虑，admin 通知载荷不再包含
// Email / StripeSessionID / StripePaymentIntentID 等可定位单笔支付的强标识；
// 运维需要追溯单笔支付，请走后台审计页通过 paymentId / userId 查询。
type PaymentSuccessNotification struct {
	Benefits         []models.PlanBenefit `json:"benefits,omitempty"`
	BusinessTimezone string               `json:"businessTimezone,omitempty"`
	PaymentID        string               `json:"paymentId"`
	UserID           string               `json:"userId"`
	UserName         string               `json:"userName"`
	PlanID           string               `json:"planId"`
	PlanName         string               `json:"planName"`
	Amount           int64                `json:"amount"`
	Currency         string               `json:"currency"`
	Days             int                  `json:"days"`
	OldExpiresAt     *string              `json:"oldExpiresAt"`
	NewExpiresAt     string               `json:"newExpiresAt"`
}

// BotNotifier Bot 通知客户端
type BotNotifier struct {
	botURL          string
	secret          string
	client          *http.Client
	mu              sync.RWMutex
	lastRefreshedAt time.Time
	requestSeq      atomic.Uint64
}

const botNotifierRefreshTTL = 30 * time.Second

// NewBotNotifier 创建 BotNotifier
func NewBotNotifier() *BotNotifier {
	notifier := &BotNotifier{
		secret: os.Getenv("INTERNAL_API_SECRET"),
		client: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
	notifier.refreshConfig(true)
	return notifier
}

var (
	sharedBotNotifierOnce sync.Once
	sharedBotNotifier     *BotNotifier
)

// GetSharedBotNotifier 返回进程内共享的 BotNotifier 单例。
func GetSharedBotNotifier() *BotNotifier {
	sharedBotNotifierOnce.Do(func() {
		sharedBotNotifier = NewBotNotifier()
	})
	return sharedBotNotifier
}

func (n *BotNotifier) refreshConfig(force bool) {
	n.mu.RLock()
	shouldSkip := !force && !n.lastRefreshedAt.IsZero() && time.Since(n.lastRefreshedAt) < botNotifierRefreshTTL
	n.mu.RUnlock()
	if shouldSkip {
		return
	}

	configService := configpkg.NewConfigService()
	botURL := strings.TrimRight(configService.GetString("BOT_NOTIFY_URL"), "/")

	n.mu.Lock()
	n.botURL = botURL
	n.lastRefreshedAt = time.Now().UTC()
	n.mu.Unlock()
}

func (n *BotNotifier) Reload() {
	n.refreshConfig(true)
}

// IsConfigured 检查 Bot 通知配置
func (n *BotNotifier) IsConfigured() bool {
	n.refreshConfig(false)
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.botURL != ""
}

func notifierEventName(path string) string {
	event := strings.Trim(path, "/")
	if event == "" {
		return "unknown"
	}
	return strings.ReplaceAll(event, "/", ".")
}

// post 发送通知并忽略响应体；ctx 只用于携带 traceId，请求不随 ctx 取消。
func (n *BotNotifier) post(ctx context.Context, path string, data interface{}) {
	if !n.IsConfigured() {
		return
	}
	ctx, traceID := logpkg.EnsureTraceID(ctx)

	n.mu.RLock()
	botURL := n.botURL
	n.mu.RUnlock()

	body, err := json.Marshal(data)
	if err != nil {
		logpkg.InfoCtx(ctx, "[BotNotifier] 序列化请求失败 endpoint=%s event=%s err=%v", path, notifierEventName(path), err)
		return
	}

	requestID := fmt.Sprintf("bot-notify-%d", n.requestSeq.Add(1))
	payloadSize := len(body)
	start := time.Now()

	req, err := http.NewRequest("POST", botURL+path, bytes.NewBuffer(body))
	if err != nil {
		logpkg.InfoCtx(ctx,
			"[BotNotifier] 创建请求失败 endpoint=%s event=%s payloadSize=%d requestId=%s err=%v",
			path, notifierEventName(path), payloadSize, requestID, err,
		)
		return
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Secret", n.secret)
	req.Header.Set("X-Request-Id", traceID)

	resp, err := n.client.Do(req)
	if err != nil {
		logpkg.InfoCtx(ctx,
			"[BotNotifier] 请求发送失败 endpoint=%s event=%s payloadSize=%d requestId=%s latency=%s err=%v",
			path, notifierEventName(path), payloadSize, requestID, time.Since(start), err,
		)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logpkg.InfoCtx(ctx,
			"[BotNotifier] 请求失败 endpoint=%s event=%s payloadSize=%d requestId=%s status=%d latency=%s",
			path, notifierEventName(path), payloadSize, requestID, resp.StatusCode, time.Since(start),
		)
	}
}

// postAndDecode 发送通知并解析响应；ctx 只用于携带 traceId，请求不随 ctx 取消。
func (n *BotNotifier) postAndDecode(ctx context.Context, path string, data interface{}, out interface{}) error {
	return n.postAndDecodeWithClient(ctx, n.client, path, data, out)
}

func (n *BotNotifier) postAndDecodeWithClient(ctx context.Context, client *http.Client, path string, data, out any) error {
	if !n.IsConfigured() {
		return nil
	}
	_, traceID := logpkg.EnsureTraceID(ctx)

	n.mu.RLock()
	botURL := n.botURL
	n.mu.RUnlock()

	body, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("序列化请求失败 endpoint=%s event=%s: %w", path, notifierEventName(path), err)
	}

	requestID := fmt.Sprintf("bot-notify-%d", n.requestSeq.Add(1))
	payloadSize := len(body)
	start := time.Now()

	req, err := http.NewRequest("POST", botURL+path, bytes.NewBuffer(body))
	if err != nil {
		return fmt.Errorf("创建请求失败 endpoint=%s event=%s payloadSize=%d requestId=%s: %w",
			path, notifierEventName(path), payloadSize, requestID, err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Secret", n.secret)
	req.Header.Set("X-Request-Id", traceID)

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("请求发送失败 endpoint=%s event=%s payloadSize=%d requestId=%s latency=%s: %w",
			path, notifierEventName(path), payloadSize, requestID, time.Since(start), err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("请求失败 endpoint=%s event=%s payloadSize=%d requestId=%s status=%d latency=%s body=%s",
			path, notifierEventName(path), payloadSize, requestID, resp.StatusCode, time.Since(start), strings.TrimSpace(string(respBody)))
	}

	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("解析响应失败 endpoint=%s event=%s requestId=%s: %w", path, notifierEventName(path), requestID, err)
	}
	return nil
}

// NotifyNewSubscription 通知 Bot 有新的订阅请求（fire-and-forget）
func (n *BotNotifier) NotifyNewSubscription(ctx context.Context, data SubscriptionNotification) {
	n.post(ctx, "/notify/subscription", data)
}

// NotifyNewSubscriptionWithDeliveries 通知 Bot 发送订阅审批消息并返回每条管理员消息的投递引用。
func (n *BotNotifier) NotifyNewSubscriptionWithDeliveries(ctx context.Context, data SubscriptionNotification) ([]SubscriptionAdminDelivery, error) {
	var resp subscriptionNotifyResponse
	if err := n.postAndDecode(ctx, "/notify/subscription", data, &resp); err != nil {
		return nil, err
	}
	return resp.Deliveries, nil
}

// NotifySubscriptionAutoApproved 通知管理员：订阅已按分组额度自动通过，无需审批操作。
func (n *BotNotifier) NotifySubscriptionAutoApproved(ctx context.Context, data SubscriptionAutoApprovedNotification) {
	n.post(ctx, "/notify/subscription-auto-approved", data)
}

// NotifyNewRegistration 通知 Bot 有新用户注册（fire-and-forget）
func (n *BotNotifier) NotifyNewRegistration(ctx context.Context, data RegistrationNotification) {
	n.post(ctx, "/notify/registration", data)
}

// NotifyUserDisabled 通知管理员：用户因观看保号失效或权益到期被自动禁用（fire-and-forget）
func (n *BotNotifier) NotifyUserDisabled(ctx context.Context, data UserDisabledNotification) {
	n.post(ctx, "/notify/user-disabled", data)
}

// NotifyPaymentSuccess 通知 Bot 有新的支付成功记录（fire-and-forget）
func (n *BotNotifier) NotifyPaymentSuccess(ctx context.Context, data PaymentSuccessNotification) {
	n.post(ctx, "/notify/payment", data)
}

// RankingNotification 排行榜推送数据
type RankingNotification struct {
	BatchID       string              `json:"batchId,omitempty"` // 关联榜单与发送日志，不作为重试标识
	Period        string              `json:"period"`            // "daily" 或 "weekly"
	PeriodStart   string              `json:"periodStart"`       // "2026-02-14"
	PeriodEnd     string              `json:"periodEnd"`         // "2026-02-14"
	CutoffAt      string              `json:"cutoffAt"`          // 兼容旧 Bot 的生成时分，不代表精确统计截止
	SnapshotAt    string              `json:"snapshotAt"`        // CRON_TIMEZONE 下的 RFC3339 生成时间
	TotalDuration int64               `json:"totalDuration"`     // 秒
	Movies        []RankingItemNotify `json:"movies"`
	Episodes      []RankingItemNotify `json:"episodes"`
}

// RankingItemNotify 排行条目
type RankingItemNotify struct {
	Rank     int    `json:"rank"`
	Name     string `json:"name"`
	Duration int64  `json:"duration"` // 秒
	Count    int    `json:"count"`
}

// NotifySubscriptionApproved 通知用户订阅已审核通过。
func (n *BotNotifier) NotifySubscriptionApproved(ctx context.Context, data SubscriptionResultNotification) {
	n.post(ctx, "/notify/subscription-result", data)
}

// NotifySubscriptionRejected 通知用户订阅已拒绝。
func (n *BotNotifier) NotifySubscriptionRejected(ctx context.Context, data SubscriptionResultNotification) {
	n.post(ctx, "/notify/subscription-result", data)
}

// NotifySubscriptionIngested 通知用户订阅已入库。
func (n *BotNotifier) NotifySubscriptionIngested(ctx context.Context, data SubscriptionResultNotification) {
	n.post(ctx, "/notify/subscription-result", data)
}

// SyncSubscriptionAdminMessages 请求 Bot 批量同步订阅管理员审批消息状态。
func (n *BotNotifier) SyncSubscriptionAdminMessages(ctx context.Context, data SubscriptionAdminSyncRequest) ([]SubscriptionAdminSyncResult, error) {
	var resp subscriptionAdminSyncResponse
	if err := n.postAndDecode(ctx, "/notify/subscription-admin-sync", data, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

// ExpiryReminderNotification 到期预警私聊通知载荷。
type ExpiryReminderNotification struct {
	TelegramID       int64  `json:"telegramId"`
	Username         string `json:"username"`
	PlanGroupName    string `json:"planGroupName"`
	ExpiresAt        string `json:"expiresAt"`
	RemainingDays    int    `json:"remainingDays"`
	BusinessTimezone string `json:"businessTimezone"`
}

// RetentionReminderNotification 保号临检预警私聊通知载荷。
type RetentionReminderNotification struct {
	TelegramID           int64  `json:"telegramId"`
	Username             string `json:"username"`
	PlanGroupName        string `json:"planGroupName"`
	CheckAt              string `json:"checkAt"`
	PeriodDays           int    `json:"periodDays"`
	RequiredWatchMinutes int    `json:"requiredWatchMinutes"`
	WatchedMinutes       int    `json:"watchedMinutes"`
	WatchMeasuredAt      string `json:"watchMeasuredAt"`
	RequiredCheckinDays  *int   `json:"requiredCheckinDays,omitempty"`
	CheckinDays          *int   `json:"checkinDays,omitempty"`
	BusinessTimezone     string `json:"businessTimezone"`
}

// ReminderDeliveryResult 是 Bot 返回的单条私聊预警投递结果。
type ReminderDeliveryResult struct {
	OK        bool   `json:"ok"`
	Sent      bool   `json:"sent"`
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
}

// NotifyExpiryReminder 向指定用户发送限时权益到期预警私聊通知。
func (n *BotNotifier) NotifyExpiryReminder(ctx context.Context, data ExpiryReminderNotification) (*ReminderDeliveryResult, error) {
	if !n.IsConfigured() {
		return &ReminderDeliveryResult{OK: false, Sent: false, ErrorCode: "bot_not_configured"}, nil
	}
	var resp ReminderDeliveryResult
	if err := n.postAndDecode(ctx, "/notify/expiry-reminder", data, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// NotifyRetentionReminder 向指定用户发送观看保号临检预警私聊通知。
func (n *BotNotifier) NotifyRetentionReminder(ctx context.Context, data RetentionReminderNotification) (*ReminderDeliveryResult, error) {
	if !n.IsConfigured() {
		return &ReminderDeliveryResult{OK: false, Sent: false, ErrorCode: "bot_not_configured"}, nil
	}
	var resp ReminderDeliveryResult
	if err := n.postAndDecode(ctx, "/notify/retention-reminder", data, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// MediaGapSummaryNotification 是缺集扫描新增缺集时推送给管理员的摘要载荷。
type MediaGapSummaryNotification struct {
	ScanID        string   `json:"scanId,omitempty"`
	ScannedSeries int      `json:"scannedSeries"`
	NewGapCount   int      `json:"newGapCount"`
	TotalOpenGaps int64    `json:"totalOpenGaps"`
	SampleShows   []string `json:"sampleShows,omitempty"`
	ScannedAt     string   `json:"scannedAt"`
}

// NotifyMediaGapSummary 向管理员推送缺集扫描新增摘要（fire-and-forget）。
func (n *BotNotifier) NotifyMediaGapSummary(ctx context.Context, data MediaGapSummaryNotification) {
	n.post(ctx, "/notify/media-gap-summary", data)
}

// DeviceRiskNotification 是设备风控异常告警推送给管理员的载荷。
type DeviceRiskNotification struct {
	RiskEventID string `json:"riskEventId,omitempty"`
	UserID      string `json:"userId,omitempty"`
	Username    string `json:"username"`
	DeviceID    string `json:"deviceId"`
	DeviceName  string `json:"deviceName"`
	ClientName  string `json:"clientName"`
	RiskType    string `json:"riskType"`
	Reason      string `json:"reason,omitempty"`
	DetectedAt  string `json:"detectedAt"`
}

// NotifyDeviceRisk 向管理员推送设备风险告警及一键注销入口（fire-and-forget）。
func (n *BotNotifier) NotifyDeviceRisk(ctx context.Context, data DeviceRiskNotification) {
	n.post(ctx, "/notify/device-risk", data)
}

// P115SeatNotification 只传收件人与模板标识，避免透传车队成员资料和管理原因。
type P115SeatNotification struct {
	TelegramID int64  `json:"telegramId"`
	Event      string `json:"event"`
	Recipient  string `json:"recipient"`
}

func (n *BotNotifier) NotifyP115Seat(ctx context.Context, data P115SeatNotification) {
	n.post(ctx, "/notify/p115-seat", data)
}

// P115AccountAlertNotification 是 115 账号状态告警载荷；recipient=owner 时只私聊 OwnerTelegramID。
type P115AccountAlertNotification struct {
	Event           string `json:"event"`
	Recipient       string `json:"recipient"`
	OwnerTelegramID int64  `json:"ownerTelegramId,omitempty"`
	AccountAlias    string `json:"accountAlias"`
	AccountKind     string `json:"accountKind"`
	AccountRole     string `json:"accountRole"`
	ReasonCode      string `json:"reasonCode"`
	OccurredAt      string `json:"occurredAt"`
}

// NotifyP115AccountAlert 推送 115 账号状态告警（fire-and-forget）。
func (n *BotNotifier) NotifyP115AccountAlert(ctx context.Context, data P115AccountAlertNotification) {
	n.post(ctx, "/notify/p115-account-alert", data)
}

// EmbyCompensationAlertNotification 是 Emby 补偿任务重试超限时推送给管理员的载荷；不携带原始错误信息。
type EmbyCompensationAlertNotification struct {
	Action     string `json:"action"`
	EmbyUserID string `json:"embyUserId"`
	Username   string `json:"username,omitempty"`
	Retries    int    `json:"retries"`
	QueuedAt   string `json:"queuedAt"`
}

// NotifyEmbyCompensationExhausted 向管理员推送 Emby 补偿任务重试超限告警（fire-and-forget）。
func (n *BotNotifier) NotifyEmbyCompensationExhausted(ctx context.Context, data EmbyCompensationAlertNotification) {
	n.post(ctx, "/notify/emby-compensation-alert", data)
}

// GroupVerifyPassRequest 是网页验证通过后通知 Bot 解禁并清理验证消息的载荷。
type GroupVerifyPassRequest struct {
	VerificationID  string `json:"verificationId"`
	ChatID          int64  `json:"chatId"`
	TelegramUserID  int64  `json:"telegramUserId"`
	DisplayName     string `json:"displayName"`
	PromptMessageID *int64 `json:"promptMessageId,omitempty"`
}

// GroupVerifyExpireRequest 是入群验证超时后通知 Bot 处置并清理消息的载荷。
type GroupVerifyExpireRequest struct {
	VerificationID  string `json:"verificationId"`
	ChatID          int64  `json:"chatId"`
	TelegramUserID  int64  `json:"telegramUserId"`
	PromptMessageID *int64 `json:"promptMessageId,omitempty"`
	Action          string `json:"action"`
	BanSeconds      int    `json:"banSeconds"`
}

// GroupBanUnbanRequest 是管理后台一键解封时通知 Bot 解除群黑名单的载荷。
type GroupBanUnbanRequest struct {
	BanID          string `json:"banId"`
	ChatID         int64  `json:"chatId"`
	TelegramUserID int64  `json:"telegramUserId"`
}

type botActionResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// NotifyGroupVerifyPass 通知 Bot 解除新成员禁言、清理验证提示并顺延发送欢迎语。
func (n *BotNotifier) NotifyGroupVerifyPass(ctx context.Context, data GroupVerifyPassRequest) error {
	if !n.IsConfigured() {
		return fmt.Errorf("bot_not_configured")
	}
	var resp botActionResult
	if err := n.postAndDecode(ctx, "/internal/group-verify/pass", data, &resp); err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("bot group-verify pass failed: %s", resp.Error)
	}
	return nil
}

// NotifyGroupJoinRequest 只提交一次审批，回执不明确时交给成员事件或管理员核对。
func (n *BotNotifier) NotifyGroupJoinRequest(ctx context.Context, chatID, userID int64, verificationID, action string) error {
	if !n.IsConfigured() || strings.TrimSpace(n.secret) == "" {
		return fmt.Errorf("bot_not_configured")
	}
	if chatID >= 0 || userID <= 0 || verificationID == "" || (action != "approve" && action != "decline") {
		return fmt.Errorf("invalid group join request")
	}
	data := map[string]any{
		"chatId": chatID, "telegramUserId": userID,
		"verificationId": verificationID, "action": action,
	}
	client := *n.client
	client.Timeout = 12 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var resp botActionResult
	if err := n.postAndDecodeWithClient(ctx, &client, "/internal/group-verify/join-request", data, &resp); err != nil || !resp.OK {
		logpkg.InfoCtx(ctx, "[GroupVerify] 入群申请回调未确认 verificationId=%s action=%s", verificationID, action)
		return fmt.Errorf("bot join request result unknown")
	}
	return nil
}

// NotifyGroupVerifyBan 在管理员确认后单次请求 Bot 核验成员并永久封禁。
func (n *BotNotifier) NotifyGroupVerifyBan(ctx context.Context, chatID, userID int64) error {
	if !n.IsConfigured() {
		return fmt.Errorf("bot_not_configured")
	}
	client := *n.client
	client.Timeout = 12 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var resp botActionResult
	data := map[string]int64{"chatId": chatID, "telegramUserId": userID}
	if err := n.postAndDecodeWithClient(ctx, &client, "/internal/group-verify/ban", data, &resp); err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("bot group-verify ban failed")
	}
	return nil
}

// NotifyGroupVerifyExpire 通知 Bot 对超时未验证成员执行移出或封禁并清理验证提示，返回是否已存在封禁。
func (n *BotNotifier) NotifyGroupVerifyExpire(ctx context.Context, data GroupVerifyExpireRequest) (alreadyBanned bool, err error) {
	if !n.IsConfigured() {
		return false, fmt.Errorf("bot_not_configured")
	}
	var resp struct {
		botActionResult
		AlreadyBanned bool `json:"alreadyBanned"`
	}
	if err := n.postAndDecode(ctx, "/internal/group-verify/expire", data, &resp); err != nil {
		return false, err
	}
	if !resp.OK {
		return false, fmt.Errorf("bot group-verify expire failed: %s", resp.Error)
	}
	return resp.AlreadyBanned, nil
}

// NotifyGroupBanUnban 通知 Bot 对指定群成员执行 unban_chat_member。
func (n *BotNotifier) NotifyGroupBanUnban(ctx context.Context, data GroupBanUnbanRequest) error {
	if !n.IsConfigured() {
		return fmt.Errorf("bot_not_configured")
	}
	var resp botActionResult
	if err := n.postAndDecode(ctx, "/internal/group-bans/unban", data, &resp); err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("bot group-ban unban failed: %s", resp.Error)
	}
	return nil
}

// NotifyKeywordRulesRefresh 异步通知 Bot 刷新本地关键词规则缓存（fire-and-forget）。
func (n *BotNotifier) NotifyKeywordRulesRefresh(ctx context.Context) {
	n.post(ctx, "/internal/keyword-rules/refresh", map[string]any{})
}
