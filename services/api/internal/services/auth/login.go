package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
)

// LoginRequest 统一登录请求
type LoginRequest struct {
	Username       string `json:"username" binding:"required"`
	Password       string `json:"password" binding:"required"`
	TurnstileToken string `json:"turnstileToken"`
	ClientIP       string `json:"-" swaggerignore:"true"`
}

func loginUserView(user *models.User) *models.User {
	user.Permissions = permission.List(user.Role, user.IsOperator)
	return user
}

// LoginResponse 统一登录响应
type LoginResponse struct {
	Token                 string       `json:"token"`
	User                  *models.User `json:"user"`
	IsExpired             bool         `json:"isExpired"`
	PasswordResetRequired bool         `json:"passwordResetRequired,omitempty"`
}

func (s *AuthService) Login(ctx context.Context, req *LoginRequest) (*LoginResponse, error) {
	if err := s.verifyTurnstileForLogin(ctx, req); err != nil {
		return nil, err
	}

	user, err := s.findLoginUser(ctx, req.Username)
	if err != nil {
		return nil, err
	}

	if err := s.authenticateLoginUser(ctx, user, req.Password); err != nil {
		return nil, err
	}

	token, err := common.GenerateToken(user.ID, user.Username, user.Role, common.ComputePasswordSignature(user.Password))
	if err != nil {
		return nil, errors.New("生成 Token 失败")
	}

	return &LoginResponse{
		Token:                 token,
		User:                  loginUserView(user),
		IsExpired:             user.IsAccessExpired(),
		PasswordResetRequired: user.PasswordResetRequired,
	}, nil
}

func (s *AuthService) findLoginUser(ctx context.Context, username string) (*models.User, error) {
	if s.findLoginUserFn == nil {
		return s.findLoginUserFromDB(ctx, username)
	}
	return s.findLoginUserFn(ctx, username)
}

func (s *AuthService) findLoginUserFromDB(ctx context.Context, username string) (*models.User, error) {
	var user models.User
	result := db.DB.Where("lower(username) = ?", strings.ToLower(username)).
		Order("\"created_at\" ASC").
		First(&user)
	if result.Error != nil {
		if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
			logging.InfoCtx(ctx, "[Login] 查询账号失败 err=%v", result.Error)
			return nil, ErrAuthCredentialsUnverified
		}
		return nil, ErrAuthInvalidCredentials
	}
	return &user, nil
}

func (s *AuthService) authenticateLoginUser(ctx context.Context, user *models.User, password string) error {
	// 账号被管理员显式停用（is_active=false）直接拒绝，避免停用账号重新登录换取新 token。
	// 仅校验 Ember 账号状态；过期 / Emby 侧停用用户不在此拦截，仍可登录续费/兑换。
	if !user.IsActive {
		return ErrAuthInvalidCredentials
	}

	if user.IsAdmin() {
		if user.CheckPassword(password) {
			return nil
		}
		return ErrAuthInvalidCredentials
	}

	embyService := s.newEmbyClient()
	embyUser, err := embyService.AuthenticateUser(user.Username, password)
	if err == nil {
		if embyUser.ID != user.EmbyID {
			logging.InfoCtx(ctx, "[Login] EmbyID 错配 username=%s localEmbyID=%s remoteEmbyID=%s", user.Username, user.EmbyID, embyUser.ID)
			return ErrAuthInvalidCredentials
		}
		s.syncLocalLoginHash(ctx, user, password)
		return nil
	}

	if user.Password != "" && user.CheckPassword(password) {
		return nil
	}

	return ErrAuthInvalidCredentials
}

func (s *AuthService) syncLocalLoginHash(ctx context.Context, user *models.User, password string) {
	if user.CheckPassword(password) {
		return
	}
	if err := user.SetPassword(password); err != nil {
		logging.InfoCtx(ctx, "⚠️  登录时更新本地密码哈希失败（不影响登录）：userID=%s, err=%v", user.ID, err)
		return
	}
	if err := s.saveUser(user); err != nil {
		logging.InfoCtx(ctx, "⚠️  登录时保存本地密码哈希失败（不影响登录）：userID=%s, err=%v", user.ID, err)
	}
}
