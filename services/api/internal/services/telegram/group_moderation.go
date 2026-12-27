package telegram

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"regexp"
	"strings"
	"time"

	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	authpkg "github.com/konghang/ember/backend/internal/services/auth"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	turnstileGroupVerifyAction = "telegram_group_verify"
	maxKeywordRegexLength      = 256
	maxKeywordButtons          = 6
	// 超时处置回调 Bot 失败后的重试窗口，自验证到期时刻起算
	groupVerifyExpireRetryWindow = 10 * time.Minute
)

var (
	ErrGroupVerificationNotFound     = errors.New("验证链接无效或不存在")
	ErrGroupVerificationExpired      = errors.New("验证已超时，请重新加入群组")
	ErrGroupVerificationCompleted    = errors.New("该验证已处理完成")
	ErrGroupVerificationUserMismatch = errors.New("当前 Telegram 账号与待验证成员不匹配")
	ErrGroupVerificationInitData     = errors.New("缺少有效的 Telegram 身份校验信息")
	ErrGroupVerificationTurnstile    = errors.New("人机验证失败，请重试")
	ErrGroupVerificationSyncFailed   = errors.New("群解禁失败，请稍后重试；仍失败请联系群管理员放行")
	ErrKeywordRuleNotFound           = errors.New("关键词规则不存在")
	ErrKeywordRuleInvalid            = errors.New("关键词规则参数无效")
	ErrGroupVerificationBanFailed    = errors.New("未确认封禁成功，请核对群成员状态")
	ErrGroupBanNotFound              = errors.New("封禁记录不存在")
	ErrGroupBanNotActive             = errors.New("该封禁记录当前不是生效状态")
)

// GroupModerationConfigReader 定义群管服务所需的运行期配置读取边界。
type GroupModerationConfigReader interface {
	GetString(key string) string
	IsTelegramMiniAppReady() bool
	GetTelegramGroupVerifyTimeoutSeconds() int
	GetTelegramGroupVerifyTimeoutAction() string
	GetTelegramGroupVerifyBanSeconds() int
}

// GroupModerationTurnstileVerifier 定义 Turnstile 校验边界，便于单元测试注入假实现。
type GroupModerationTurnstileVerifier interface {
	VerifyLogin(ctx context.Context, payload authpkg.TurnstileVerifyPayload) error
}

// GroupModerationNotifier 定义群管服务回调 Bot 的边界。
type GroupModerationNotifier interface {
	NotifyGroupJoinRequest(ctx context.Context, chatID, userID int64, verificationID, action string) error
	NotifyGroupVerifyPass(ctx context.Context, data notifier.GroupVerifyPassRequest) error
	NotifyGroupVerifyExpire(ctx context.Context, data notifier.GroupVerifyExpireRequest) (alreadyBanned bool, err error)
	NotifyGroupVerifyBan(ctx context.Context, chatID, userID int64) error
	NotifyGroupBanUnban(ctx context.Context, data notifier.GroupBanUnbanRequest) error
	NotifyKeywordRulesRefresh(ctx context.Context)
}

// GroupModerationService 负责入群网页验证、关键词回复规则与群封禁名单的核心业务。
type GroupModerationService struct {
	db        *gorm.DB
	config    GroupModerationConfigReader
	turnstile GroupModerationTurnstileVerifier
	notifier  GroupModerationNotifier
	nowFn     func() time.Time
}

// NewGroupModerationService 创建使用默认依赖的群管服务实例。
func NewGroupModerationService() *GroupModerationService {
	return NewGroupModerationServiceWithDeps(
		db.DB,
		configpkg.NewConfigService(),
		authpkg.NewCloudflareTurnstileVerifier(),
		notifier.NewBotNotifier(),
		time.Now,
	)
}

// NewGroupModerationServiceWithDeps 允许注入测试数据库、配置、Turnstile 与 Bot 回调依赖。
func NewGroupModerationServiceWithDeps(
	database *gorm.DB,
	cfg GroupModerationConfigReader,
	turnstile GroupModerationTurnstileVerifier,
	botNotifier GroupModerationNotifier,
	nowFn func() time.Time,
) *GroupModerationService {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &GroupModerationService{
		db:        database,
		config:    cfg,
		turnstile: turnstile,
		notifier:  botNotifier,
		nowFn:     nowFn,
	}
}

func (s *GroupModerationService) getDB() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return db.DB
}

func hashVerifyToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func generateVerifyToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// CreateGroupVerificationRequest 是 Bot 创建待验证记录的请求参数。
type CreateGroupVerificationRequest struct {
	EventAt             int64  `json:"eventAt"`
	UpdateID            int64  `json:"updateId"`
	ChatID              int64  `json:"chatId" binding:"required"`
	TelegramUserID      int64  `json:"telegramUserId" binding:"required"`
	TelegramUsername    string `json:"telegramUsername"`
	TelegramDisplayName string `json:"telegramDisplayName"`
}

// CreateGroupVerificationResult 返回新建验证单及需清理的旧提示消息 ID。
type CreateGroupVerificationResult struct {
	ID                   string    `json:"id"`
	Token                string    `json:"token"`
	ExpiresAt            time.Time `json:"expiresAt"`
	TimeoutSeconds       int       `json:"timeoutSeconds"`
	SupersededMessageIDs []int64   `json:"supersededMessageIds"`
}

// CreateGroupVerification 为新入群成员创建待验证记录，并作废同群同用户残留的旧 pending 记录。
func (s *GroupModerationService) CreateGroupVerification(req CreateGroupVerificationRequest) (*CreateGroupVerificationResult, error) {
	now := s.nowFn().UTC()
	timeoutSeconds := 120
	if s.config != nil {
		timeoutSeconds = s.config.GetTelegramGroupVerifyTimeoutSeconds()
	}

	token, err := generateVerifyToken()
	if err != nil {
		return nil, fmt.Errorf("生成验证 token 失败: %w", err)
	}

	var supersededIDs []int64
	var record models.TelegramGroupVerification
	err = s.getDB().Transaction(func(tx *gorm.DB) error {
		var oldPending []models.TelegramGroupVerification
		if err := tx.Where(
			"chat_id = ? AND telegram_user_id = ? AND status = ?",
			req.ChatID, req.TelegramUserID, models.TelegramGroupVerifyStatusPending,
		).Find(&oldPending).Error; err != nil {
			return err
		}
		for _, item := range oldPending {
			if item.PromptMessageID != nil {
				supersededIDs = append(supersededIDs, *item.PromptMessageID)
			}
		}
		if len(oldPending) > 0 {
			if err := tx.Model(&models.TelegramGroupVerification{}).
				Where("chat_id = ? AND telegram_user_id = ? AND status = ?",
					req.ChatID, req.TelegramUserID, models.TelegramGroupVerifyStatusPending).
				Updates(map[string]any{
					"status":      models.TelegramGroupVerifyStatusLeft,
					"resolved_at": now,
					"updated_at":  now,
				}).Error; err != nil {
				return err
			}
		}

		record = models.TelegramGroupVerification{
			ChatID:              req.ChatID,
			TelegramUserID:      req.TelegramUserID,
			TelegramUsername:    strings.TrimSpace(req.TelegramUsername),
			TelegramDisplayName: strings.TrimSpace(req.TelegramDisplayName),
			TokenHash:           hashVerifyToken(token),
			Status:              models.TelegramGroupVerifyStatusPending,
			ExpiresAt:           now.Add(time.Duration(timeoutSeconds) * time.Second),
		}
		if req.EventAt > 0 && req.UpdateID > 0 {
			at := time.Unix(req.EventAt, 0).UTC()
			record.MemberEventAt, record.MemberUpdateID = &at, &req.UpdateID
		}
		return tx.Create(&record).Error
	})
	if err != nil {
		return nil, err
	}

	if supersededIDs == nil {
		supersededIDs = []int64{}
	}
	return &CreateGroupVerificationResult{
		ID:                   record.ID,
		Token:                token,
		ExpiresAt:            record.ExpiresAt,
		TimeoutSeconds:       timeoutSeconds,
		SupersededMessageIDs: supersededIDs,
	}, nil
}

// AttachVerificationMessage 回填群内验证提示消息 ID，供验证通过或超时时清理。
func (s *GroupModerationService) AttachVerificationMessage(id string, promptMessageID int64) error {
	result := s.getDB().Model(&models.TelegramGroupVerification{}).
		Where("id = ? AND source = ?", strings.TrimSpace(id), "direct").
		Updates(map[string]any{
			"prompt_message_id": promptMessageID,
			"updated_at":        s.nowFn().UTC(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrGroupVerificationNotFound
	}
	return nil
}

// LookupVerificationByTokenResult 供 Bot 私聊 /start verify_<token> 校验所属用户。
type LookupVerificationByTokenResult struct {
	ID             string    `json:"id"`
	ChatID         int64     `json:"chatId"`
	TelegramUserID int64     `json:"telegramUserId"`
	Status         string    `json:"status"`
	ExpiresAt      time.Time `json:"expiresAt"`
}

// LookupVerificationByToken 根据一次性明文 token 查询验证单归属与状态。
func (s *GroupModerationService) LookupVerificationByToken(token string) (*LookupVerificationByTokenResult, error) {
	if strings.TrimSpace(token) == "" {
		return nil, ErrGroupVerificationNotFound
	}
	var record models.TelegramGroupVerification
	if err := s.getDB().Where("token_hash = ? AND source = ?", hashVerifyToken(token), "direct").First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGroupVerificationNotFound
		}
		return nil, err
	}
	return &LookupVerificationByTokenResult{
		ID:             record.ID,
		ChatID:         record.ChatID,
		TelegramUserID: record.TelegramUserID,
		Status:         record.Status,
		ExpiresAt:      record.ExpiresAt,
	}, nil
}

// PublicGroupVerificationInfo 是公开验证页 GET 返回的非敏感摘要。
type PublicGroupVerificationInfo struct {
	Source           string    `json:"source"`
	Status           string    `json:"status"`
	DisplayName      string    `json:"displayName"`
	ExpiresAt        time.Time `json:"expiresAt"`
	TurnstileSiteKey string    `json:"turnstileSiteKey"`
	RequireInitData  bool      `json:"requireInitData"`
}

// GetPublicVerification 查询公开验证页展示所需的摘要信息。
func (s *GroupModerationService) GetPublicVerification(token string) (*PublicGroupVerificationInfo, error) {
	if strings.TrimSpace(token) == "" {
		return nil, ErrGroupVerificationNotFound
	}
	var record models.TelegramGroupVerification
	if err := s.getDB().Where("token_hash = ?", hashVerifyToken(token)).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGroupVerificationNotFound
		}
		return nil, err
	}

	status := record.Status
	if record.Source == joinSource && (status == joinPending || status == joinConfirm) && !s.joinEnabled(record.ChatID) {
		status = joinPaused
	} else if (status == models.TelegramGroupVerifyStatusPending || status == joinPending || status == joinConfirm) && !record.ExpiresAt.After(s.nowFn().UTC()) {
		status = "expired"
	}

	siteKey := ""
	requireInitData := false
	if s.config != nil {
		siteKey = strings.TrimSpace(s.config.GetString("turnstile_site_key"))
		requireInitData = s.config.IsTelegramMiniAppReady()
	}

	return &PublicGroupVerificationInfo{
		Source:           record.Source,
		Status:           status,
		DisplayName:      record.TelegramDisplayName,
		ExpiresAt:        record.ExpiresAt,
		TurnstileSiteKey: siteKey,
		RequireInitData:  requireInitData,
	}, nil
}

// SubmitGroupVerificationRequest 是公开验证页提交 Turnstile 与可选 initData 的请求。
type SubmitGroupVerificationRequest struct {
	TurnstileToken string `json:"turnstileToken" binding:"required"`
	InitData       string `json:"initData"`
	ClientIP       string `json:"-"`
}

// SubmitPublicVerification 校验网页 Turnstile 与身份，通过后原子更新状态并回调 Bot 解禁。
func (s *GroupModerationService) SubmitPublicVerification(ctx context.Context, token string, req SubmitGroupVerificationRequest) (string, error) {
	if strings.TrimSpace(token) == "" {
		return "", ErrGroupVerificationNotFound
	}
	var record models.TelegramGroupVerification
	if err := s.getDB().Where("token_hash = ?", hashVerifyToken(token)).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrGroupVerificationNotFound
		}
		return "", err
	}

	now := s.nowFn().UTC()
	if record.Source == joinSource {
		if record.Status != joinPending {
			return "", ErrGroupVerificationCompleted
		}
		if !s.joinEnabled(record.ChatID) {
			return "", ErrJoinRequestDisabled
		}
	} else if record.Status != models.TelegramGroupVerifyStatusPending {
		if record.Status == models.TelegramGroupVerifyStatusExpiredKicked || record.Status == models.TelegramGroupVerifyStatusExpiredBanned {
			return "", ErrGroupVerificationExpired
		}
		return "", ErrGroupVerificationCompleted
	}
	if !record.ExpiresAt.After(now) {
		return "", ErrGroupVerificationExpired
	}

	// Mini App 可用时或前端传入了 initData 时，校验 Telegram 签名并确认是待验证本人。
	initData := strings.TrimSpace(req.InitData)
	requireInitData := s.config != nil && s.config.IsTelegramMiniAppReady()
	if requireInitData || initData != "" {
		if initData == "" {
			return "", ErrGroupVerificationInitData
		}
		botToken := ""
		if s.config != nil {
			botToken = strings.TrimSpace(s.config.GetString("TELEGRAM_BOT_TOKEN"))
		}
		tgUser, err := authpkg.VerifyTelegramWebAppInitData(initData, botToken, now)
		if err != nil {
			logging.InfoCtx(ctx, "[GroupVerify] initData 验签失败 verificationId=%s userId=%d err=%v", record.ID, record.TelegramUserID, err)
			return "", ErrGroupVerificationInitData
		}
		if tgUser.ID != record.TelegramUserID {
			logging.InfoCtx(ctx, "[GroupVerify] initData 用户不匹配 verificationId=%s expected=%d actual=%d", record.ID, record.TelegramUserID, tgUser.ID)
			return "", ErrGroupVerificationUserMismatch
		}
	}

	expectedHostname := ""
	if s.config != nil {
		expectedHostname = strings.TrimSpace(s.config.GetString("turnstile_expected_hostname"))
	}
	if s.turnstile == nil {
		return "", ErrGroupVerificationTurnstile
	}
	if err := s.turnstile.VerifyLogin(ctx, authpkg.TurnstileVerifyPayload{
		Token:            strings.TrimSpace(req.TurnstileToken),
		RemoteIP:         strings.TrimSpace(req.ClientIP),
		ExpectedAction:   turnstileGroupVerifyAction,
		ExpectedHostname: expectedHostname,
	}); err != nil {
		logging.InfoCtx(ctx, "[GroupVerify] Turnstile 校验失败 verificationId=%s userId=%d err=%v", record.ID, record.TelegramUserID, err)
		return "", ErrGroupVerificationTurnstile
	}

	if record.Source == joinSource {
		var result *JoinRequestResult
		var err error
		// 普通网页即使附带有效的 Telegram 数据，也必须由原私聊消息确认。
		if requireInitData {
			result, err = s.decideJoin(ctx, record, true)
		} else {
			result, err = s.advanceJoin(ctx, record, map[string]any{"status": joinConfirm})
		}
		if err != nil {
			return "", err
		}
		return result.Status, nil
	}

	// 原子条件更新，防止与超时清理或管理员放行并发竞争。
	updateRes := s.getDB().Model(&models.TelegramGroupVerification{}).
		Where("id = ? AND status = ?", record.ID, models.TelegramGroupVerifyStatusPending).
		Updates(map[string]any{
			"status":      models.TelegramGroupVerifyStatusPassed,
			"resolved_at": now,
			"updated_at":  now,
		})
	if updateRes.Error != nil {
		return "", updateRes.Error
	}
	if updateRes.RowsAffected == 0 {
		return "", ErrGroupVerificationCompleted
	}

	if s.notifier != nil {
		if err := s.notifier.NotifyGroupVerifyPass(ctx, notifier.GroupVerifyPassRequest{
			VerificationID:  record.ID,
			ChatID:          record.ChatID,
			TelegramUserID:  record.TelegramUserID,
			DisplayName:     record.TelegramDisplayName,
			PromptMessageID: record.PromptMessageID,
		}); err != nil {
			reverted := s.revertVerificationToPending(ctx, record.ID, models.TelegramGroupVerifyStatusPassed, now)
			logging.InfoCtx(ctx, "[GroupVerify] 回调 Bot 解禁失败 verificationId=%s chatId=%d userId=%d reverted=%t err=%v", record.ID, record.ChatID, record.TelegramUserID, reverted, err)
			return "", ErrGroupVerificationSyncFailed
		}
	}
	return models.TelegramGroupVerifyStatusPassed, nil
}

// ResolveGroupVerificationRequest 是 Bot 侧手动放行或用户退群回写终态的请求。
type ResolveGroupVerificationRequest struct {
	ID                   string `json:"id"`
	ChatID               int64  `json:"chatId"`
	TelegramUserID       int64  `json:"telegramUserId"`
	Status               string `json:"status" binding:"required"`
	ResolvedByTelegramID *int64 `json:"resolvedByTelegramId"`
	PromptMessageID      int64  `json:"promptMessageId"`
}

// ResolveGroupVerificationResult 返回被更新记录的元数据（含群内验证消息 ID 便于清理）。
type ResolveGroupVerificationResult struct {
	ID              string `json:"id"`
	ChatID          int64  `json:"chatId"`
	TelegramUserID  int64  `json:"telegramUserId"`
	DisplayName     string `json:"displayName"`
	PromptMessageID *int64 `json:"promptMessageId"`
	Status          string `json:"status"`
	Updated         bool   `json:"updated"`
}

// ResolveGroupVerification 供 Bot 管理员快捷放行或捕获退群时幂等结束 pending 验证单。
func (s *GroupModerationService) ResolveGroupVerification(ctx context.Context, req ResolveGroupVerificationRequest) (*ResolveGroupVerificationResult, error) {
	switch req.Status {
	case models.TelegramGroupVerifyStatusManualPassed,
		models.TelegramGroupVerifyStatusLeft,
		models.TelegramGroupVerifyStatusExpiredKicked,
		models.TelegramGroupVerifyStatusExpiredBanned:
	default:
		return nil, errors.New("不支持的验证终态")
	}

	var record models.TelegramGroupVerification
	query := s.getDB().Model(&models.TelegramGroupVerification{}).Where("source = ?", "direct")
	if strings.TrimSpace(req.ID) != "" {
		query = query.Where("id = ?", strings.TrimSpace(req.ID))
	} else if req.ChatID != 0 && req.TelegramUserID != 0 {
		query = query.Where("chat_id = ? AND telegram_user_id = ? AND status = ?",
			req.ChatID, req.TelegramUserID, models.TelegramGroupVerifyStatusPending).Order("created_at DESC")
	} else {
		return nil, ErrGroupVerificationNotFound
	}

	if err := query.First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGroupVerificationNotFound
		}
		return nil, err
	}

	if err := permission.CheckTelegramTarget(ctx, s.getDB(), record.TelegramUserID); err != nil {
		return nil, err
	}
	now := s.nowFn().UTC()
	pending := s.getDB().Model(&models.TelegramGroupVerification{}).
		Where("id = ? AND status = ?", record.ID, models.TelegramGroupVerifyStatusPending)
	// 按钮必须仍对应本群的有效提示，自动清理和退群事件不携带按钮上下文。
	button := req.Status == models.TelegramGroupVerifyStatusManualPassed && req.PromptMessageID != 0
	if button {
		pending = pending.Where("chat_id = ? AND prompt_message_id = ? AND expires_at > ?", req.ChatID, req.PromptMessageID, now)
	}
	updateRes := pending.Updates(map[string]any{
		"status":                  req.Status,
		"resolved_by_telegram_id": req.ResolvedByTelegramID,
		"resolved_at":             now,
		"updated_at":              now,
	})
	if updateRes.Error != nil {
		return nil, updateRes.Error
	}

	if button && updateRes.RowsAffected == 0 {
		return nil, ErrGroupVerificationCompleted
	}
	finalStatus := record.Status
	if updateRes.RowsAffected > 0 {
		finalStatus = req.Status
	}
	return &ResolveGroupVerificationResult{
		ID:              record.ID,
		ChatID:          record.ChatID,
		TelegramUserID:  record.TelegramUserID,
		DisplayName:     record.TelegramDisplayName,
		PromptMessageID: record.PromptMessageID,
		Status:          finalStatus,
		Updated:         updateRes.RowsAffected > 0,
	}, nil
}

// BanGroupVerificationRequest 仅携带按钮上下文，封禁目标以验证单为准。
type BanGroupVerificationRequest struct {
	VerificationID  string `json:"verificationId" binding:"required,max=32"`
	ChatID          int64  `json:"chatId" binding:"lt=0"`
	PromptMessageID int64  `json:"promptMessageId" binding:"gt=0"`
	OperatorName    string `json:"operatorName"`
}

// BanGroupVerification 先与网页验证、放行和超时任务竞争同一条待验证记录。
// 仅在名单写入成功后调用 Bot，回调失败时一并回滚，避免误记永久封禁。
func (s *GroupModerationService) BanGroupVerification(ctx context.Context, req BanGroupVerificationRequest, actor int64) error {
	if actor <= 0 {
		return permission.ErrProtectedTarget
	}
	if s.notifier == nil {
		return ErrGroupVerificationBanFailed
	}
	now := s.nowFn().UTC()
	var applied bool
	err := s.getDB().Transaction(func(tx *gorm.DB) error {
		var v models.TelegramGroupVerification
		claim := tx.Model(&v).Clauses(clause.Returning{}).
			Where("id = ? AND chat_id = ? AND prompt_message_id = ? AND source = ?", req.VerificationID, req.ChatID, req.PromptMessageID, "direct").
			Where("status = ? AND expires_at > ?", models.TelegramGroupVerifyStatusPending, now).
			Updates(map[string]any{
				"status":      models.TelegramGroupVerifyStatusManualBanned,
				"resolved_at": now, "resolved_by_telegram_id": actor, "updated_at": now,
			})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected != 1 {
			return ErrGroupVerificationCompleted
		}
		if v.TelegramUserID == actor {
			return permission.ErrProtectedTarget
		}
		writer := *s
		writer.db = tx
		_, err := writer.RecordGroupBan(ctx, RecordGroupBanRequest{
			ChatID: v.ChatID, TelegramUserID: v.TelegramUserID,
			TelegramUsername: v.TelegramUsername, TelegramDisplayName: v.TelegramDisplayName,
			Source: models.TelegramGroupBanSourceVerifyManual, Reason: "入群验证时管理员永久封禁",
			OperatorTelegramID: &actor, OperatorName: req.OperatorName,
		})
		if err != nil {
			return err
		}
		if err := s.notifier.NotifyGroupVerifyBan(ctx, v.ChatID, v.TelegramUserID); err != nil {
			logging.InfoCtx(ctx, "[GroupVerify] 手动封禁回调未成功 verificationId=%s errorType=%T", v.ID, err)
			return ErrGroupVerificationBanFailed
		}
		applied = true
		return nil
	})
	if applied && err != nil {
		logging.InfoCtx(ctx, "[GroupVerify] Telegram 已封禁但数据库提交失败 verificationId=%s errorType=%T", req.VerificationID, err)
	}
	return err
}

// ProcessExpiredGroupVerifications 扫描并处置已超时的 pending 入群验证记录。
func (s *GroupModerationService) ProcessExpiredGroupVerifications(ctx context.Context) (int, error) {
	now := s.nowFn().UTC()
	var expired []models.TelegramGroupVerification
	if err := s.getDB().
		Where("status = ? AND expires_at <= ?", models.TelegramGroupVerifyStatusPending, now).
		Order("expires_at ASC").
		Limit(50).
		Find(&expired).Error; err != nil {
		return 0, err
	}
	if len(expired) == 0 {
		return 0, nil
	}

	action := "kick"
	banSeconds := 0
	if s.config != nil {
		action = s.config.GetTelegramGroupVerifyTimeoutAction()
		banSeconds = s.config.GetTelegramGroupVerifyBanSeconds()
	}
	targetStatus := models.TelegramGroupVerifyStatusExpiredKicked
	if action == "ban" {
		targetStatus = models.TelegramGroupVerifyStatusExpiredBanned
	}

	processed := 0
	for _, item := range expired {
		updateRes := s.getDB().Model(&models.TelegramGroupVerification{}).
			Where("id = ? AND status = ?", item.ID, models.TelegramGroupVerifyStatusPending).
			Updates(map[string]any{
				"status":      targetStatus,
				"resolved_at": now,
				"updated_at":  now,
			})
		if updateRes.Error != nil {
			logging.InfoCtx(ctx, "[GroupVerify] 标记超时状态失败 verificationId=%s err=%v", item.ID, updateRes.Error)
			continue
		}
		if updateRes.RowsAffected == 0 {
			continue
		}

		if s.notifier != nil {
			alreadyBanned, err := s.notifier.NotifyGroupVerifyExpire(context.WithoutCancel(ctx), notifier.GroupVerifyExpireRequest{
				VerificationID:  item.ID,
				ChatID:          item.ChatID,
				TelegramUserID:  item.TelegramUserID,
				PromptMessageID: item.PromptMessageID,
				Action:          action,
				BanSeconds:      banSeconds,
			})
			if err != nil {
				willRetry := s.requeueExpiredVerification(ctx, item, targetStatus, now)
				logging.InfoCtx(ctx, "[GroupVerify] 回调 Bot 超时清理失败 verificationId=%s chatId=%d userId=%d action=%s willRetry=%t err=%v",
					item.ID, item.ChatID, item.TelegramUserID, action, willRetry, err)
				continue
			}
			// 已有封禁不归本次超时任务所有，不能覆盖操作者和到期时间。
			if alreadyBanned {
				processed++
				continue
			}
		}

		// Bot 处置成功后才写封禁名单，避免名单与 Telegram 实际状态不一致
		if action == "ban" {
			var expiresAt *time.Time
			if banSeconds > 0 {
				t := now.Add(time.Duration(banSeconds) * time.Second)
				expiresAt = &t
			}
			_, _ = s.RecordGroupBan(ctx, RecordGroupBanRequest{
				ChatID:              item.ChatID,
				TelegramUserID:      item.TelegramUserID,
				TelegramUsername:    item.TelegramUsername,
				TelegramDisplayName: item.TelegramDisplayName,
				Source:              models.TelegramGroupBanSourceVerifyTimeout,
				Reason:              "入群验证超时",
				OperatorName:        "系统自动",
				ExpiresAt:           expiresAt,
			})
		}
		processed++
	}
	return processed, nil
}

// requeueExpiredVerification 在 Bot 处置失败时把记录退回 pending，交给下一轮扫描重试。
// 超过重试窗口后保留超时终态不再重试，避免 Bot 长期不可用时无限重扫；返回是否已退回。
func (s *GroupModerationService) requeueExpiredVerification(ctx context.Context, item models.TelegramGroupVerification, expiredStatus string, now time.Time) bool {
	if now.Sub(item.ExpiresAt) >= groupVerifyExpireRetryWindow {
		return false
	}
	return s.revertVerificationToPending(ctx, item.ID, expiredStatus, now)
}

// revertVerificationToPending 在 Bot 回调失败时把记录从 fromStatus 条件退回 pending；返回是否已退回。
func (s *GroupModerationService) revertVerificationToPending(ctx context.Context, id string, fromStatus string, now time.Time) bool {
	updateRes := s.getDB().Model(&models.TelegramGroupVerification{}).
		Where("id = ? AND status = ?", id, fromStatus).
		Updates(map[string]any{
			"status":      models.TelegramGroupVerifyStatusPending,
			"resolved_at": nil,
			"updated_at":  now,
		})
	if updateRes.Error != nil {
		logging.InfoCtx(ctx, "[GroupVerify] 退回待重试状态失败 verificationId=%s err=%v", id, updateRes.Error)
		return false
	}
	return updateRes.RowsAffected > 0
}

// ListGroupVerificationsRequest 是管理后台分页查询验证记录的筛选参数。
type ListGroupVerificationsRequest struct {
	Operator bool
	Page     int
	PageSize int
	Status   string
	Keyword  string
}

// ListGroupVerifications 分页返回入群验证历史记录。
func (s *GroupModerationService) ListGroupVerifications(req ListGroupVerificationsRequest) ([]models.TelegramGroupVerification, int64, error) {
	page, pageSize := normalizePagination(req.Page, req.PageSize)
	query := s.getDB().Model(&models.TelegramGroupVerification{})
	if status := strings.TrimSpace(req.Status); status != "" {
		query = query.Where("status = ?", status)
	}
	if kw := strings.TrimSpace(req.Keyword); kw != "" {
		like := "%" + kw + "%"
		if req.Operator {
			query = query.Where("telegram_username ILIKE ? OR NULLIF(telegram_display_name, CAST(telegram_user_id AS TEXT)) ILIKE ?", like, like)
		} else {
			query = query.Where("telegram_username ILIKE ? OR telegram_display_name ILIKE ? OR CAST(telegram_user_id AS TEXT) LIKE ?", like, like, like)
		}
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []models.TelegramGroupVerification
	if err := query.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// KeywordReplyButton 表示关键词回复消息下方的单个 URL 跳转按钮。
type KeywordReplyButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// KeywordRuleDTO 是关键词规则对外（管理后台与 Bot Internal API）的统一响应结构。
type KeywordRuleDTO struct {
	ID                 string               `json:"id"`
	Name               string               `json:"name"`
	MatchType          string               `json:"matchType"`
	Pattern            string               `json:"pattern"`
	ReplyText          string               `json:"replyText"`
	ReplyButtons       []KeywordReplyButton `json:"replyButtons"`
	CooldownSeconds    int                  `json:"cooldownSeconds"`
	DeleteAfterSeconds int                  `json:"deleteAfterSeconds"`
	Priority           int                  `json:"priority"`
	Enabled            bool                 `json:"enabled"`
	CreatedAt          time.Time            `json:"createdAt"`
	UpdatedAt          time.Time            `json:"updatedAt"`
}

// UpsertKeywordRuleRequest 是创建或更新关键词规则的请求载荷。
type UpsertKeywordRuleRequest struct {
	Name               string               `json:"name" binding:"required"`
	MatchType          string               `json:"matchType" binding:"required"`
	Pattern            string               `json:"pattern" binding:"required"`
	ReplyText          string               `json:"replyText" binding:"required"`
	ReplyButtons       []KeywordReplyButton `json:"replyButtons"`
	CooldownSeconds    int                  `json:"cooldownSeconds"`
	DeleteAfterSeconds int                  `json:"deleteAfterSeconds"`
	Priority           int                  `json:"priority"`
	Enabled            *bool                `json:"enabled"`
}

func validateAndNormalizeKeywordRule(req UpsertKeywordRuleRequest) (models.TelegramKeywordRule, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 100 {
		return models.TelegramKeywordRule{}, fmt.Errorf("%w: 规则名称长度必须在 1-100 字之间", ErrKeywordRuleInvalid)
	}
	matchType := strings.ToLower(strings.TrimSpace(req.MatchType))
	switch matchType {
	case models.TelegramKeywordMatchExact, models.TelegramKeywordMatchContains, models.TelegramKeywordMatchRegex:
	default:
		return models.TelegramKeywordRule{}, fmt.Errorf("%w: matchType 仅支持 exact、contains、regex", ErrKeywordRuleInvalid)
	}

	pattern := strings.TrimSpace(req.Pattern)
	if pattern == "" {
		return models.TelegramKeywordRule{}, fmt.Errorf("%w: 匹配关键词不能为空", ErrKeywordRuleInvalid)
	}
	if matchType == models.TelegramKeywordMatchRegex {
		if len(pattern) > maxKeywordRegexLength {
			return models.TelegramKeywordRule{}, fmt.Errorf("%w: 正则表达式不能超过 %d 字符", ErrKeywordRuleInvalid, maxKeywordRegexLength)
		}
		if _, err := regexp.Compile(pattern); err != nil {
			return models.TelegramKeywordRule{}, fmt.Errorf("%w: 正则表达式语法无效: %v", ErrKeywordRuleInvalid, err)
		}
	}

	replyText := strings.TrimSpace(req.ReplyText)
	if replyText == "" {
		return models.TelegramKeywordRule{}, fmt.Errorf("%w: 回复内容不能为空", ErrKeywordRuleInvalid)
	}
	if len(req.ReplyButtons) > maxKeywordButtons {
		return models.TelegramKeywordRule{}, fmt.Errorf("%w: 回复按钮最多 %d 个", ErrKeywordRuleInvalid, maxKeywordButtons)
	}

	cleanButtons := make([]KeywordReplyButton, 0, len(req.ReplyButtons))
	for _, btn := range req.ReplyButtons {
		text := strings.TrimSpace(btn.Text)
		rawURL := strings.TrimSpace(btn.URL)
		if text == "" || rawURL == "" {
			return models.TelegramKeywordRule{}, fmt.Errorf("%w: 按钮文案和链接不能为空", ErrKeywordRuleInvalid)
		}
		parsed, err := neturl.ParseRequestURI(rawURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			return models.TelegramKeywordRule{}, fmt.Errorf("%w: 按钮链接必须是有效的 http/https 地址", ErrKeywordRuleInvalid)
		}
		cleanButtons = append(cleanButtons, KeywordReplyButton{Text: text, URL: rawURL})
	}
	buttonsJSON, err := json.Marshal(cleanButtons)
	if err != nil {
		return models.TelegramKeywordRule{}, err
	}

	cooldown := req.CooldownSeconds
	if cooldown < 0 || cooldown > 86400 {
		return models.TelegramKeywordRule{}, fmt.Errorf("%w: 冷却时间必须在 0-86400 秒之间", ErrKeywordRuleInvalid)
	}
	deleteAfter := req.DeleteAfterSeconds
	if deleteAfter < 0 || deleteAfter > 86400 {
		return models.TelegramKeywordRule{}, fmt.Errorf("%w: 自动撤回时间必须在 0-86400 秒之间", ErrKeywordRuleInvalid)
	}
	priority := req.Priority
	if priority == 0 {
		priority = 100
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	return models.TelegramKeywordRule{
		Name:               name,
		MatchType:          matchType,
		Pattern:            pattern,
		ReplyText:          replyText,
		ReplyButtons:       string(buttonsJSON),
		CooldownSeconds:    cooldown,
		DeleteAfterSeconds: deleteAfter,
		Priority:           priority,
		Enabled:            enabled,
	}, nil
}

func toKeywordRuleDTO(row models.TelegramKeywordRule) KeywordRuleDTO {
	buttons := []KeywordReplyButton{}
	if strings.TrimSpace(row.ReplyButtons) != "" {
		_ = json.Unmarshal([]byte(row.ReplyButtons), &buttons)
	}
	return KeywordRuleDTO{
		ID:                 row.ID,
		Name:               row.Name,
		MatchType:          row.MatchType,
		Pattern:            row.Pattern,
		ReplyText:          row.ReplyText,
		ReplyButtons:       buttons,
		CooldownSeconds:    row.CooldownSeconds,
		DeleteAfterSeconds: row.DeleteAfterSeconds,
		Priority:           row.Priority,
		Enabled:            row.Enabled,
		CreatedAt:          row.CreatedAt,
		UpdatedAt:          row.UpdatedAt,
	}
}

// ListKeywordRules 返回关键词规则列表（按优先级升序）。
func (s *GroupModerationService) ListKeywordRules(onlyEnabled bool) ([]KeywordRuleDTO, error) {
	query := s.getDB().Model(&models.TelegramKeywordRule{})
	if onlyEnabled {
		query = query.Where("enabled = ?", true)
	}
	var rows []models.TelegramKeywordRule
	if err := query.Order("priority ASC, created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]KeywordRuleDTO, 0, len(rows))
	for _, row := range rows {
		result = append(result, toKeywordRuleDTO(row))
	}
	return result, nil
}

// CreateKeywordRule 新增关键词规则并通知 Bot 刷新缓存。
func (s *GroupModerationService) CreateKeywordRule(ctx context.Context, req UpsertKeywordRuleRequest) (*KeywordRuleDTO, error) {
	rule, err := validateAndNormalizeKeywordRule(req)
	if err != nil {
		return nil, err
	}
	if err := s.getDB().Create(&rule).Error; err != nil {
		return nil, err
	}
	if s.notifier != nil {
		s.notifier.NotifyKeywordRulesRefresh(context.WithoutCancel(ctx))
	}
	dto := toKeywordRuleDTO(rule)
	return &dto, nil
}

// UpdateKeywordRule 更新指定关键词规则并通知 Bot 刷新缓存。
func (s *GroupModerationService) UpdateKeywordRule(ctx context.Context, id string, req UpsertKeywordRuleRequest) (*KeywordRuleDTO, error) {
	var existing models.TelegramKeywordRule
	if err := s.getDB().Where("id = ?", strings.TrimSpace(id)).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrKeywordRuleNotFound
		}
		return nil, err
	}
	normalized, err := validateAndNormalizeKeywordRule(req)
	if err != nil {
		return nil, err
	}
	existing.Name = normalized.Name
	existing.MatchType = normalized.MatchType
	existing.Pattern = normalized.Pattern
	existing.ReplyText = normalized.ReplyText
	existing.ReplyButtons = normalized.ReplyButtons
	existing.CooldownSeconds = normalized.CooldownSeconds
	existing.DeleteAfterSeconds = normalized.DeleteAfterSeconds
	existing.Priority = normalized.Priority
	existing.Enabled = normalized.Enabled

	if err := s.getDB().Save(&existing).Error; err != nil {
		return nil, err
	}
	if s.notifier != nil {
		s.notifier.NotifyKeywordRulesRefresh(context.WithoutCancel(ctx))
	}
	dto := toKeywordRuleDTO(existing)
	return &dto, nil
}

// DeleteKeywordRule 删除指定关键词规则并通知 Bot 刷新缓存。
func (s *GroupModerationService) DeleteKeywordRule(ctx context.Context, id string) error {
	result := s.getDB().Where("id = ?", strings.TrimSpace(id)).Delete(&models.TelegramKeywordRule{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrKeywordRuleNotFound
	}
	if s.notifier != nil {
		s.notifier.NotifyKeywordRulesRefresh(context.WithoutCancel(ctx))
	}
	return nil
}

// RecordGroupBanRequest 是记录群成员封禁的请求载荷。
type RecordGroupBanRequest struct {
	ChatID              int64      `json:"chatId" binding:"required"`
	TelegramUserID      int64      `json:"telegramUserId" binding:"required"`
	TelegramUsername    string     `json:"telegramUsername"`
	TelegramDisplayName string     `json:"telegramDisplayName"`
	Source              string     `json:"source" binding:"required"`
	Reason              string     `json:"reason"`
	OperatorTelegramID  *int64     `json:"operatorTelegramId"`
	OperatorName        string     `json:"operatorName"`
	ExpiresAt           *time.Time `json:"expiresAt"`
}

// RecordGroupBan 写入或刷新同群同用户的活跃封禁记录。
func (s *GroupModerationService) RecordGroupBan(ctx context.Context, req RecordGroupBanRequest) (*models.TelegramGroupBan, error) {
	if err := permission.CheckTelegramTarget(ctx, s.getDB(), req.TelegramUserID); err != nil {
		return nil, err
	}
	now := s.nowFn().UTC()
	source := strings.TrimSpace(req.Source)
	switch source {
	case models.TelegramGroupBanSourceCommand, models.TelegramGroupBanSourceVerifyTimeout, models.TelegramGroupBanSourceTelegramNative, models.TelegramGroupBanSourceVerifyManual:
	default:
		source = models.TelegramGroupBanSourceCommand
	}

	var record models.TelegramGroupBan
	err := s.getDB().Transaction(func(tx *gorm.DB) error {
		var existing models.TelegramGroupBan
		findErr := tx.Where("chat_id = ? AND telegram_user_id = ? AND status = ?",
			req.ChatID, req.TelegramUserID, models.TelegramGroupBanStatusActive).
			Order("created_at DESC").First(&existing).Error
		if findErr == nil {
			// 同用户重复封禁（或原生事件与命令并发）时更新现有活跃记录，避免列表重复。
			existing.TelegramUsername = pickNonEmpty(strings.TrimSpace(req.TelegramUsername), existing.TelegramUsername)
			existing.TelegramDisplayName = pickNonEmpty(strings.TrimSpace(req.TelegramDisplayName), existing.TelegramDisplayName)
			if source == models.TelegramGroupBanSourceVerifyManual || (existing.Source == models.TelegramGroupBanSourceTelegramNative && source != models.TelegramGroupBanSourceTelegramNative) {
				existing.Source = source
			}
			if reason := strings.TrimSpace(req.Reason); reason != "" {
				existing.Reason = reason
			}
			if req.OperatorTelegramID != nil {
				existing.OperatorTelegramID = req.OperatorTelegramID
			}
			if opName := strings.TrimSpace(req.OperatorName); opName != "" {
				existing.OperatorName = opName
			}
			if req.ExpiresAt != nil || source == models.TelegramGroupBanSourceVerifyManual {
				existing.ExpiresAt = req.ExpiresAt
			}
			existing.UpdatedAt = now
			if err := tx.Save(&existing).Error; err != nil {
				return err
			}
			record = existing
			return nil
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}

		record = models.TelegramGroupBan{
			ChatID:              req.ChatID,
			TelegramUserID:      req.TelegramUserID,
			TelegramUsername:    strings.TrimSpace(req.TelegramUsername),
			TelegramDisplayName: strings.TrimSpace(req.TelegramDisplayName),
			Source:              source,
			Reason:              strings.TrimSpace(req.Reason),
			OperatorTelegramID:  req.OperatorTelegramID,
			OperatorName:        strings.TrimSpace(req.OperatorName),
			ExpiresAt:           req.ExpiresAt,
			Status:              models.TelegramGroupBanStatusActive,
		}
		return tx.Create(&record).Error
	})
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// LookupGroupBan 按 ID 读取封禁记录，不改变其状态；供 Bot 在调用 Telegram 解封前确定目标成员。
func (s *GroupModerationService) LookupGroupBan(id string) (*models.TelegramGroupBan, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrGroupBanNotFound
	}
	var record models.TelegramGroupBan
	if err := s.getDB().Where("id = ?", id).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGroupBanNotFound
		}
		return nil, err
	}
	return &record, nil
}

// MarkGroupUnbannedRequest 是 Bot 侧解封或原生解封事件回写记录的请求。
type MarkGroupUnbannedRequest struct {
	BanID          string `json:"banId"`
	ChatID         int64  `json:"chatId"`
	TelegramUserID int64  `json:"telegramUserId"`
	UnbannedBy     string `json:"unbannedBy"`
}

// MarkGroupUnbanned 将目标活跃封禁记录标记为已解封。
func (s *GroupModerationService) MarkGroupUnbanned(ctx context.Context, req MarkGroupUnbannedRequest) (*models.TelegramGroupBan, error) {
	now := s.nowFn().UTC()
	var record models.TelegramGroupBan
	query := s.getDB().Model(&models.TelegramGroupBan{})
	if strings.TrimSpace(req.BanID) != "" {
		query = query.Where("id = ?", strings.TrimSpace(req.BanID))
	} else if req.ChatID != 0 && req.TelegramUserID != 0 {
		query = query.Where("chat_id = ? AND telegram_user_id = ? AND status = ?",
			req.ChatID, req.TelegramUserID, models.TelegramGroupBanStatusActive).Order("created_at DESC")
	} else {
		return nil, ErrGroupBanNotFound
	}

	if err := query.First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGroupBanNotFound
		}
		return nil, err
	}

	if err := permission.CheckTelegramTarget(ctx, s.getDB(), record.TelegramUserID); err != nil {
		return nil, err
	}
	unbannedBy := strings.TrimSpace(req.UnbannedBy)
	if err := s.getDB().Model(&models.TelegramGroupBan{}).
		Where("chat_id = ? AND telegram_user_id = ? AND status = ?",
			record.ChatID, record.TelegramUserID, models.TelegramGroupBanStatusActive).
		Updates(map[string]any{
			"status":      models.TelegramGroupBanStatusUnbanned,
			"unbanned_at": now,
			"unbanned_by": unbannedBy,
			"updated_at":  now,
		}).Error; err != nil {
		return nil, err
	}

	record.Status = models.TelegramGroupBanStatusUnbanned
	record.UnbannedAt = &now
	record.UnbannedBy = unbannedBy
	return &record, nil
}

// ListGroupBansRequest 是管理后台分页查询封禁名单的筛选参数。
type ListGroupBansRequest struct {
	Operator bool
	Page     int
	PageSize int
	Status   string
	Keyword  string
}

// ListGroupBans 分页返回群封禁名单，查询前顺手把已到期的限时封禁同步为 expired。
func (s *GroupModerationService) ListGroupBans(req ListGroupBansRequest) ([]models.TelegramGroupBan, int64, error) {
	now := s.nowFn().UTC()
	_ = s.getDB().Model(&models.TelegramGroupBan{}).
		Where("status = ? AND expires_at IS NOT NULL AND expires_at <= ?", models.TelegramGroupBanStatusActive, now).
		Updates(map[string]any{
			"status":     models.TelegramGroupBanStatusExpired,
			"updated_at": now,
		}).Error

	page, pageSize := normalizePagination(req.Page, req.PageSize)
	query := s.getDB().Model(&models.TelegramGroupBan{})
	if status := strings.TrimSpace(req.Status); status != "" {
		query = query.Where("status = ?", status)
	}
	if kw := strings.TrimSpace(req.Keyword); kw != "" {
		like := "%" + kw + "%"
		if req.Operator {
			query = query.Where("telegram_username ILIKE ? OR NULLIF(telegram_display_name, CAST(telegram_user_id AS TEXT)) ILIKE ? OR reason ILIKE ?", like, like, like)
		} else {
			query = query.Where("telegram_username ILIKE ? OR telegram_display_name ILIKE ? OR reason ILIKE ? OR CAST(telegram_user_id AS TEXT) LIKE ?", like, like, like, like)
		}
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []models.TelegramGroupBan
	if err := query.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// AdminUnbanGroupMember 由管理后台触发一键解封：先调用 Bot 解除群黑名单，再更新记录为 unbanned。
func (s *GroupModerationService) AdminUnbanGroupMember(ctx context.Context, id string, operatorName string) (*models.TelegramGroupBan, error) {
	var record models.TelegramGroupBan
	if err := s.getDB().Where("id = ?", strings.TrimSpace(id)).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGroupBanNotFound
		}
		return nil, err
	}
	if err := permission.CheckTelegramTarget(ctx, s.getDB(), record.TelegramUserID); err != nil {
		return nil, err
	}
	if record.Status != models.TelegramGroupBanStatusActive {
		return nil, ErrGroupBanNotActive
	}

	if s.notifier != nil {
		if err := s.notifier.NotifyGroupBanUnban(context.WithoutCancel(ctx), notifier.GroupBanUnbanRequest{
			BanID:          record.ID,
			ChatID:         record.ChatID,
			TelegramUserID: record.TelegramUserID,
		}); err != nil {
			return nil, fmt.Errorf("通知 Bot 解封失败: %w", err)
		}
	}

	return s.MarkGroupUnbanned(ctx, MarkGroupUnbannedRequest{
		BanID:          record.ID,
		ChatID:         record.ChatID,
		TelegramUserID: record.TelegramUserID,
		UnbannedBy:     pickNonEmpty(strings.TrimSpace(operatorName), "管理后台"),
	})
}

func normalizePagination(page int, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}

func pickNonEmpty(primary string, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}
