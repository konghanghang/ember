package telegram

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type telegramRedeemer interface {
	Redeem(ctx context.Context, userID, code string) (*TelegramRedeemResponse, error)
}

type telegramSubscriber interface {
	Create(ctx context.Context, userID string, req TelegramSubscriptionCommand) error
}

// TelegramService Telegram 绑定与 Bot 能力
type TelegramService struct {
	accountEntitlements  func(string) ([]AccountEntitlement, error)
	businessTimezone     func() *time.Location
	redemptionService    telegramRedeemer
	subscriptionService  telegramSubscriber
	newEmbyService       func() *embyint.EmbyService
	findUserByTelegramID func(telegramID int64) (*models.User, error)
	findUserByID         func(userID string) (*models.User, error)
	findActiveBindCodes  func(code string, now time.Time) ([]models.TelegramBindCode, error)
	upsertBindCode       func(userID, code string, expiresAt time.Time) error
	bindTelegramID       func(userID string, telegramID int64) (*models.User, error)
	clearTelegramID      func(userID string) error
	generateBindCode     func() string
	saveResetPassword    func(user *models.User) error
	now                  func() time.Time
}

func NewTelegramService(
	redeemer telegramRedeemer,
	subscriber telegramSubscriber,
	newEmbyService func() *embyint.EmbyService,
) *TelegramService {
	if newEmbyService == nil {
		newEmbyService = embyint.GetSharedService
	}
	return &TelegramService{
		redemptionService:   redeemer,
		subscriptionService: subscriber,
		newEmbyService:      newEmbyService,
		findUserByTelegramID: func(telegramID int64) (*models.User, error) {
			var user models.User
			if err := db.DB.Where("\"telegram_id\" = ?", telegramID).First(&user).Error; err != nil {
				return nil, err
			}
			return &user, nil
		},
		findUserByID: func(userID string) (*models.User, error) {
			var user models.User
			if err := db.DB.Where("id = ?", userID).First(&user).Error; err != nil {
				return nil, err
			}
			return &user, nil
		},
		findActiveBindCodes: func(code string, now time.Time) ([]models.TelegramBindCode, error) {
			var bindCodes []models.TelegramBindCode
			if err := db.DB.
				Where("code = ? AND \"expires_at\" > ?", code, now.UTC()).
				Order("\"created_at\" DESC").
				Limit(2).
				Find(&bindCodes).Error; err != nil {
				return nil, err
			}
			return bindCodes, nil
		},
		upsertBindCode: func(userID, code string, expiresAt time.Time) error {
			bindCode := models.TelegramBindCode{
				UserID:    userID,
				Code:      code,
				ExpiresAt: expiresAt,
			}
			return db.DB.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "user_id"}},
				DoUpdates: clause.Assignments(map[string]interface{}{
					"code":       code,
					"expires_at": expiresAt,
					"created_at": time.Now().UTC(),
				}),
			}).Create(&bindCode).Error
		},
		bindTelegramID:   bindTelegramIDTx,
		clearTelegramID:  clearTelegramID,
		generateBindCode: generateTelegramBindCode,
		saveResetPassword: func(user *models.User) error {
			return db.DB.Model(&models.User{}).
				Where("id = ?", user.ID).
				Updates(map[string]interface{}{
					"password":                user.Password,
					"password_reset_required": false,
				}).Error
		},
		now: func() time.Time {
			return time.Now().UTC()
		},
	}
}

// BindResult 绑定成功返回
type BindResult struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
}

// AccountInfoResponse Bot 查询账号信息响应
type AccountInfoResponse struct {
	Entitlements          []AccountEntitlement `json:"entitlements"`
	CurrentPlanGroup      *string              `json:"currentPlanGroup"`
	BusinessTimezone      string               `json:"businessTimezone"`
	ResourceAccessGranted bool                 `json:"resourceAccessGranted"`
	Username              string               `json:"username"`
	Email                 string               `json:"email"`
	ExpiresAt             *time.Time           `json:"expiresAt"`
	IsExpired             bool                 `json:"isExpired"`
	IsActive              bool                 `json:"isActive"`
	EmbyDisabled          bool                 `json:"embyDisabled"`
}

// AccountEntitlement is the Bot-facing grant summary; authorization is still resolved by API.
type AccountEntitlement struct {
	WatchRetentionInvalidatedAt *time.Time `json:"watchRetentionInvalidatedAt,omitempty" gorm:"column:watch_retention_invalidated_at"`
	PlanGroup                   string     `json:"planGroup" gorm:"column:plan_group"`
	PlanGroupName               string     `json:"planGroupName" gorm:"column:plan_group_name"`
	ValidityType                string     `json:"validityType" gorm:"column:validity_type"`
	ExpiresAt                   *time.Time `json:"expiresAt" gorm:"column:expires_at"`
}

// TelegramBindRequest Bot 调 Internal API 验证绑定
type TelegramBindRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	Code       string `json:"code" binding:"required,len=6"`
}

// TelegramRedeemRequest Bot 调 Internal API 兑换
type TelegramRedeemRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	Code       string `json:"code" binding:"required"`
}

type TelegramRedeemResponse struct {
	ValidityType string     `json:"validityType"`
	Message      string     `json:"message"`
	Days         int        `json:"days"`
	ExpiresAt    *time.Time `json:"expiresAt"`
}

// TelegramResetPasswordRequest Bot 调 Internal API 重置密码
type TelegramResetPasswordRequest struct {
	TelegramID  int64  `json:"telegramId" binding:"required"`
	NewPassword string `json:"newPassword" binding:"required,min=6"`
}

// TelegramIDRequest Bot 调 Internal API 查询账号信息
type TelegramIDRequest struct {
	TelegramID int64 `json:"telegramId" binding:"required"`
}

// TelegramSubscribeRequest Bot 调 Internal API 创建求片订阅
type TelegramSubscribeRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	Type       string `json:"type" binding:"required,oneof=MOVIE TV"`
	Name       string `json:"name" binding:"required"`
	TmdbID     string `json:"tmdbId" binding:"required"`
	Season     int    `json:"season"`
	PosterPath string `json:"posterPath"`
}

type TelegramSubscriptionCommand struct {
	Type       models.MediaType
	Name       string
	TmdbID     string
	Season     int
	PosterPath *string
}

// GenerateBindCode 生成绑定验证码
//
// 与 telegram_bind_codes(userId) 上的唯一索引配合：同一用户调用即"原地刷新"，
// 不再依赖事务里的 DELETE + INSERT，避免老路径在并发下的竞态。
func (s *TelegramService) GenerateBindCode(userID string) (string, time.Time, error) {
	user, err := s.findUserByID(userID)
	if err != nil {
		return "", time.Time{}, ErrTelegramUserNotFound
	}
	if user.TelegramID != nil {
		return "", time.Time{}, ErrUserAlreadyBoundTelegram
	}

	expiresAt := s.now().UTC().Add(5 * time.Minute)

	const maxAttempts = 8
	for i := 0; i < maxAttempts; i++ {
		code := s.generateBindCode()
		err := s.upsertBindCode(userID, code, expiresAt)
		if err == nil {
			return code, expiresAt, nil
		}
		if isTelegramCodeDuplicateErr(err) {
			continue
		}
		return "", time.Time{}, errors.New("生成绑定验证码失败")
	}

	return "", time.Time{}, errors.New("生成绑定验证码失败")
}

// VerifyBind 校验绑定验证码并绑定 Telegram 账号
func (s *TelegramService) VerifyBind(ctx context.Context, telegramID int64, code string) (*BindResult, error) {
	bindCodes, err := s.findActiveBindCodes(code, s.now())
	if err != nil {
		return nil, errors.New("绑定失败，请稍后重试")
	}
	if len(bindCodes) == 0 {
		return nil, ErrTelegramBindCodeInvalid
	}
	if len(bindCodes) > 1 {
		// 同 code 命中多条只可能来自历史脏数据或人为构造，不应让所有用户绑不上。
		// 记 ERROR 供运维排障，对调用方仍按"码无效"返回。
		logging.InfoCtx(ctx, "[Telegram] VerifyBind 异常：同 code 命中多条记录 code=[REDACTED] count=%d", len(bindCodes))
		return nil, ErrTelegramBindCodeInvalid
	}
	bindCode := bindCodes[0]

	if _, err := s.findUserByTelegramID(telegramID); err == nil {
		return nil, ErrTelegramAlreadyBound
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("绑定失败，请稍后重试")
	}

	user, err := s.bindTelegramID(bindCode.UserID, telegramID)
	if err != nil {
		return nil, err
	}

	return &BindResult{
		UserID:   user.ID,
		Username: user.Username,
	}, nil
}

// BindByWebApp 在 Mini App 登录后通过已验签的 Telegram ID 为当前用户直接完成绑定。
// 若当前用户已绑定同一 Telegram ID 则幂等返回成功；已被其他用户占用则返回 ErrTelegramAlreadyBound。
func (s *TelegramService) BindByWebApp(userID string, telegramID int64) (*BindResult, error) {
	if strings.TrimSpace(userID) == "" || telegramID <= 0 {
		return nil, errors.New("绑定参数无效")
	}

	user, err := s.findUserByID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTelegramUserNotFound
		}
		return nil, errors.New("绑定失败，请稍后重试")
	}

	if user.TelegramID != nil {
		if *user.TelegramID == telegramID {
			return &BindResult{
				UserID:   user.ID,
				Username: user.Username,
			}, nil
		}
		return nil, ErrUserAlreadyBoundTelegram
	}

	if existing, err := s.findUserByTelegramID(telegramID); err == nil {
		if existing.ID != userID {
			return nil, ErrTelegramAlreadyBound
		}
		return &BindResult{
			UserID:   existing.ID,
			Username: existing.Username,
		}, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("绑定失败，请稍后重试")
	}

	bound, err := s.bindTelegramID(userID, telegramID)
	if err != nil {
		return nil, err
	}

	return &BindResult{
		UserID:   bound.ID,
		Username: bound.Username,
	}, nil
}

func bindTelegramIDTx(userID string, telegramID int64) (*models.User, error) {
	tx := db.DB.Begin()
	if tx.Error != nil {
		return nil, errors.New("绑定失败，请稍后重试")
	}

	var user models.User
	if err := tx.
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", userID).
		First(&user).Error; err != nil {
		tx.Rollback()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTelegramBindCodeInvalid
		}
		return nil, errors.New("绑定失败，请稍后重试")
	}

	if user.TelegramID != nil {
		tx.Rollback()
		return nil, ErrUserAlreadyBoundTelegram
	}

	user.TelegramID = &telegramID
	if err := tx.Model(&models.User{}).
		Where("id = ?", user.ID).
		Update("telegram_id", telegramID).Error; err != nil {
		tx.Rollback()
		if isTelegramUniqueViolation(err, "telegramid") {
			return nil, ErrTelegramAlreadyBound
		}
		return nil, errors.New("绑定失败，请稍后重试")
	}

	if err := tx.Where("\"user_id\" = ?", userID).Delete(&models.TelegramBindCode{}).Error; err != nil {
		tx.Rollback()
		return nil, errors.New("绑定失败，请稍后重试")
	}

	if err := tx.Commit().Error; err != nil {
		return nil, errors.New("绑定失败，请稍后重试")
	}

	return &user, nil
}

// Unbind 解绑 Telegram
func (s *TelegramService) Unbind(userID string) error {
	user, err := s.findUserByID(userID)
	if err != nil {
		return ErrTelegramUserNotFound
	}
	if user.TelegramID == nil {
		return ErrTelegramNotBound
	}

	if err := s.clearTelegramID(userID); err != nil {
		return errors.New("解绑失败，请稍后重试")
	}

	return nil
}

func clearTelegramID(userID string) error {
	return db.DB.Model(&models.User{}).
		Where("id = ?", userID).
		Update("telegram_id", nil).Error
}

// GetAccountInfo 按 Telegram ID 查询账号信息
func (s *TelegramService) GetAccountInfo(telegramID int64) (*AccountInfoResponse, error) {
	user, err := s.findUserByTelegramID(telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTelegramNotBound
		}
		return nil, errors.New("查询账号信息失败，请稍后重试")
	}

	var entitlements []AccountEntitlement
	if s.accountEntitlements != nil {
		entitlements, err = s.accountEntitlements(user.ID)
		if err != nil {
			return nil, err
		}
	}
	timezone := ""
	if s.businessTimezone != nil {
		timezone = s.businessTimezone().String()
	}
	return &AccountInfoResponse{
		Entitlements: entitlements, CurrentPlanGroup: user.PlanGroup, BusinessTimezone: timezone, ResourceAccessGranted: user.ResourceAccessGranted,
		Username:     user.Username,
		Email:        user.Email,
		ExpiresAt:    user.ExpiresAt,
		IsExpired:    user.IsAccessExpired(),
		IsActive:     user.IsActive,
		EmbyDisabled: user.EmbyDisabled,
	}, nil
}

// RedeemByTelegram 通过 Telegram 兑换续期码
func (s *TelegramService) RedeemByTelegram(ctx context.Context, telegramID int64, code string) (*TelegramRedeemResponse, error) {
	user, err := s.findUserByTelegramID(telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTelegramNotBound
		}
		return nil, errors.New("兑换失败，请稍后重试")
	}

	return s.redeemForUser(ctx, user.ID, code)
}

// ResetPassword 通过 Telegram 身份重置密码
func (s *TelegramService) ResetPassword(telegramID int64, newPassword string) error {
	user, err := s.findUserByTelegramID(telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTelegramNotBound
		}
		return errors.New("密码重置失败，请稍后重试")
	}

	if user.EmbyID != "" {
		embyService := s.newEmbyService()
		if err := embyService.UpdateUserPassword(user.EmbyID, newPassword); err != nil {
			return errors.New("密码重置失败：" + err.Error())
		}
	}

	if err := user.SetPassword(newPassword); err != nil {
		return errors.New("密码重置失败：本地密码更新失败")
	}
	user.PasswordResetRequired = false
	if err := s.saveResetPassword(user); err != nil {
		return errors.New("密码重置失败：本地密码保存失败")
	}

	return nil
}

// SubscribeByTelegram 通过 Telegram 身份创建求片订阅
func (s *TelegramService) SubscribeByTelegram(ctx context.Context, req TelegramSubscribeRequest) error {
	user, err := s.findUserByTelegramID(req.TelegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTelegramNotBound
		}
		return errors.New("订阅失败，请稍后重试")
	}

	var posterPath *string
	if req.PosterPath != "" {
		posterPath = &req.PosterPath
	}
	return s.subscribeForUser(ctx, user.ID, req, posterPath)
}

// CleanupExpiredBindCodes 清理过期绑定码
func (s *TelegramService) CleanupExpiredBindCodes() (int64, error) {
	result := db.DB.Where("\"expires_at\" < ?", time.Now().UTC()).Delete(&models.TelegramBindCode{})
	return result.RowsAffected, result.Error
}

func isTelegramCodeDuplicateErr(err error) bool {
	return isTelegramUniqueViolation(err, "code")
}

func isTelegramUniqueViolation(err error, field string) bool {
	if err == nil {
		return false
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}

	field = strings.ToLower(strings.TrimSpace(field))
	if field == "" {
		return true
	}

	return strings.Contains(strings.ToLower(pgErr.ConstraintName), field) ||
		strings.Contains(strings.ToLower(pgErr.Detail), field)
}

func (s *TelegramService) redeemForUser(ctx context.Context, userID, code string) (*TelegramRedeemResponse, error) {
	return s.redemptionService.Redeem(ctx, userID, code)
}

func (s *TelegramService) subscribeForUser(
	ctx context.Context,
	userID string,
	req TelegramSubscribeRequest,
	posterPath *string,
) error {
	return s.subscriptionService.Create(ctx, userID, TelegramSubscriptionCommand{
		Type:       models.MediaType(req.Type),
		Name:       req.Name,
		TmdbID:     req.TmdbID,
		Season:     req.Season,
		PosterPath: posterPath,
	})
}

func generateTelegramBindCode() string {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "000000"
	}
	num := (int(b[0])<<16 | int(b[1])<<8 | int(b[2])) % 1000000
	return fmt.Sprintf("%06d", num)
}
