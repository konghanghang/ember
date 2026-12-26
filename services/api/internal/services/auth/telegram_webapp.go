package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/logging"
)

// TelegramWebAppLoginRequest 是 Telegram Mini App 提交的 initData 鉴权请求。
type TelegramWebAppLoginRequest struct {
	InitData string `json:"initData" binding:"required"`
}

// TelegramWebAppUser 是 Telegram WebApp initData 中 user JSON 字段的最小子集。
type TelegramWebAppUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// VerifyTelegramWebAppInitData 按 Telegram WebApp 官方规范校验 initData 签名与时效，
// 成功时返回解析后的 Telegram 用户身份；任何格式、签名或时效异常统一返回 ErrTelegramAuthInvalid。
func VerifyTelegramWebAppInitData(initData, botToken string, now time.Time) (*TelegramWebAppUser, error) {
	raw := strings.TrimSpace(initData)
	token := strings.TrimSpace(botToken)
	if raw == "" || token == "" {
		return nil, ErrTelegramAuthInvalid
	}

	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, ErrTelegramAuthInvalid
	}

	providedHex := strings.TrimSpace(values.Get("hash"))
	providedHash, err := hex.DecodeString(providedHex)
	if err != nil || len(providedHash) != sha256.Size {
		return nil, ErrTelegramAuthInvalid
	}

	authDateStr := strings.TrimSpace(values.Get("auth_date"))
	authDate, err := strconv.ParseInt(authDateStr, 10, 64)
	if err != nil || authDate <= 0 {
		return nil, ErrTelegramAuthInvalid
	}
	authTime := time.Unix(authDate, 0)
	if now.Sub(authTime) > telegramAuthMaxAge || authTime.Sub(now) > telegramAuthMaxFutureSkew {
		return nil, ErrTelegramAuthInvalid
	}

	keys := make([]string, 0, len(values))
	for k := range values {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+values.Get(k))
	}
	dataCheckString := strings.Join(parts, "\n")

	// Telegram WebApp 规范：secret_key = HMAC-SHA256(key="WebAppData", msg=bot_token)
	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(token))
	secretKey := secretMAC.Sum(nil)

	checkMAC := hmac.New(sha256.New, secretKey)
	checkMAC.Write([]byte(dataCheckString))
	expectedHash := checkMAC.Sum(nil)
	if !hmac.Equal(providedHash, expectedHash) {
		return nil, ErrTelegramAuthInvalid
	}

	userRaw := strings.TrimSpace(values.Get("user"))
	if userRaw == "" {
		return nil, ErrTelegramAuthInvalid
	}
	var tgUser TelegramWebAppUser
	if err := json.Unmarshal([]byte(userRaw), &tgUser); err != nil || tgUser.ID <= 0 {
		return nil, ErrTelegramAuthInvalid
	}

	return &tgUser, nil
}

// LoginWithTelegramWebApp 校验 Telegram Mini App initData 并为已绑定账号签发统一 JWT。
// 不自动注册新账号；未绑定时返回 ErrTelegramAccountNotBound，便于前端平滑回落登录页提示绑定。
func (s *AuthService) LoginWithTelegramWebApp(ctx context.Context, initData string) (*LoginResponse, error) {
	if s.configReader.GetString("TELEGRAM_MINI_APP_ENABLED") != "true" {
		logging.InfoCtx(ctx, "[TelegramWebAppLogin] outcome=rejected reason=disabled")
		return nil, ErrTelegramMiniAppDisabled
	}

	botToken := strings.TrimSpace(s.configReader.GetString("TELEGRAM_BOT_TOKEN"))
	if botToken == "" {
		logging.InfoCtx(ctx, "[TelegramWebAppLogin] outcome=rejected reason=bot_token_missing")
		return nil, ErrTelegramMiniAppDisabled
	}

	tgUser, err := VerifyTelegramWebAppInitData(initData, botToken, s.nowFn())
	if err != nil {
		logging.InfoCtx(ctx, "[TelegramWebAppLogin] outcome=rejected reason=invalid_init_data")
		return nil, ErrTelegramAuthInvalid
	}

	user, err := s.findUserByTelegramID(tgUser.ID)
	if err != nil {
		if errors.Is(err, ErrTelegramAccountNotBound) {
			logging.InfoCtx(ctx, "[TelegramWebAppLogin] outcome=rejected reason=not_bound telegramId=%d", tgUser.ID)
		}
		return nil, err
	}

	if !user.IsActive {
		logging.InfoCtx(ctx, "[TelegramWebAppLogin] outcome=rejected reason=inactive_user telegramId=%d userId=%s", tgUser.ID, user.ID)
		return nil, ErrAuthInvalidCredentials
	}

	token, err := common.GenerateToken(user.ID, user.Username, user.Role, common.ComputePasswordSignature(user.Password))
	if err != nil {
		return nil, errors.New("生成 Token 失败")
	}

	logging.InfoCtx(ctx, "[TelegramWebAppLogin] outcome=ok telegramId=%d userId=%s role=%s", tgUser.ID, user.ID, user.Role)
	return &LoginResponse{
		Token:                 token,
		User:                  loginUserView(user),
		IsExpired:             user.IsAccessExpired(),
		PasswordResetRequired: user.PasswordResetRequired,
	}, nil
}
