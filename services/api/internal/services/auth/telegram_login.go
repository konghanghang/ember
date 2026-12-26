package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

const (
	telegramAuthMaxAge        = 5 * time.Minute
	telegramAuthMaxFutureSkew = 60 * time.Second
)

// TelegramLoginRequest 是 Telegram Login Widget 授权回调提交的登录请求。
type TelegramLoginRequest struct {
	ID        int64  `json:"id" binding:"required"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Username  string `json:"username"`
	PhotoURL  string `json:"photoUrl"`
	AuthDate  int64  `json:"authDate" binding:"required"`
	Hash      string `json:"hash" binding:"required"`
}

// buildTelegramDataCheckString 按 Telegram Login Widget 官方规范拼装待验签字符串。
// 仅纳入白名单内存在的非空字段，并按官方原始字段名（snake_case）字典序以 '\n' 拼接。
func buildTelegramDataCheckString(req *TelegramLoginRequest) string {
	parts := make([]string, 0, 6)
	parts = append(parts, "auth_date="+strconv.FormatInt(req.AuthDate, 10))
	if req.FirstName != "" {
		parts = append(parts, "first_name="+req.FirstName)
	}
	parts = append(parts, "id="+strconv.FormatInt(req.ID, 10))
	if req.LastName != "" {
		parts = append(parts, "last_name="+req.LastName)
	}
	if req.PhotoURL != "" {
		parts = append(parts, "photo_url="+req.PhotoURL)
	}
	if req.Username != "" {
		parts = append(parts, "username="+req.Username)
	}
	return strings.Join(parts, "\n")
}

// VerifyTelegramLoginHash 按 Telegram 官方规范校验 HMAC-SHA256 签名。
func VerifyTelegramLoginHash(req *TelegramLoginRequest, botToken string) bool {
	if req == nil || req.ID <= 0 || req.AuthDate <= 0 || strings.TrimSpace(botToken) == "" {
		return false
	}

	providedHex := strings.TrimSpace(req.Hash)
	providedHash, err := hex.DecodeString(providedHex)
	if err != nil || len(providedHash) != sha256.Size {
		return false
	}

	secretKey := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secretKey[:])
	mac.Write([]byte(buildTelegramDataCheckString(req)))
	expectedHash := mac.Sum(nil)

	return hmac.Equal(providedHash, expectedHash)
}

// LoginWithTelegram 校验 Telegram Login Widget 授权数据并为已绑定账号签发 JWT。
// 不自动注册新账号；签名或时效异常、未绑定、账号已禁用均返回 401 语义错误。
func (s *AuthService) LoginWithTelegram(ctx context.Context, req *TelegramLoginRequest) (*LoginResponse, error) {
	if s.configReader.GetString("TELEGRAM_LOGIN_ENABLED") != "true" {
		logging.InfoCtx(ctx, "[TelegramLogin] outcome=rejected reason=disabled")
		return nil, ErrTelegramLoginDisabled
	}

	botToken := strings.TrimSpace(s.configReader.GetString("TELEGRAM_BOT_TOKEN"))
	if botToken == "" {
		logging.InfoCtx(ctx, "[TelegramLogin] outcome=rejected reason=bot_token_missing")
		return nil, ErrTelegramLoginDisabled
	}

	if req == nil || req.ID <= 0 || req.AuthDate <= 0 || strings.TrimSpace(req.Hash) == "" {
		logging.InfoCtx(ctx, "[TelegramLogin] outcome=rejected reason=invalid_params")
		return nil, ErrTelegramAuthInvalid
	}

	now := s.nowFn()
	authTime := time.Unix(req.AuthDate, 0)
	if now.Sub(authTime) > telegramAuthMaxAge || authTime.Sub(now) > telegramAuthMaxFutureSkew {
		logging.InfoCtx(ctx, "[TelegramLogin] outcome=rejected reason=expired_auth_date telegramId=%d authDate=%d", req.ID, req.AuthDate)
		return nil, ErrTelegramAuthInvalid
	}

	if !VerifyTelegramLoginHash(req, botToken) {
		logging.InfoCtx(ctx, "[TelegramLogin] outcome=rejected reason=invalid_signature telegramId=%d", req.ID)
		return nil, ErrTelegramAuthInvalid
	}

	user, err := s.findUserByTelegramID(req.ID)
	if err != nil {
		if errors.Is(err, ErrTelegramAccountNotBound) {
			logging.InfoCtx(ctx, "[TelegramLogin] outcome=rejected reason=not_bound telegramId=%d", req.ID)
		}
		return nil, err
	}

	if !user.IsActive {
		logging.InfoCtx(ctx, "[TelegramLogin] outcome=rejected reason=inactive_user telegramId=%d userId=%s", req.ID, user.ID)
		return nil, ErrAuthInvalidCredentials
	}

	token, err := common.GenerateToken(user.ID, user.Username, user.Role, common.ComputePasswordSignature(user.Password))
	if err != nil {
		return nil, errors.New("生成 Token 失败")
	}

	logging.InfoCtx(ctx, "[TelegramLogin] outcome=ok telegramId=%d userId=%s role=%s", req.ID, user.ID, user.Role)
	return &LoginResponse{
		Token:                 token,
		User:                  loginUserView(user),
		IsExpired:             user.IsAccessExpired(),
		PasswordResetRequired: user.PasswordResetRequired,
	}, nil
}

func (s *AuthService) findUserByTelegramID(telegramID int64) (*models.User, error) {
	if s.findUserByTelegramIDFn == nil {
		return s.findUserByTelegramIDFromDB(telegramID)
	}
	return s.findUserByTelegramIDFn(telegramID)
}

func (s *AuthService) findUserByTelegramIDFromDB(telegramID int64) (*models.User, error) {
	var user models.User
	result := db.DB.Where("telegram_id = ?", telegramID).First(&user)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return nil, ErrTelegramAccountNotBound
		}
		return nil, result.Error
	}
	return &user, nil
}
