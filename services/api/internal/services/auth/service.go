package auth

import (
	"context"
	"errors"
	"regexp"
	"time"

	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
	accountpkg "github.com/konghang/ember/backend/internal/services/account"
	emailpkg "github.com/konghang/ember/backend/internal/services/email"
	embytokenpkg "github.com/konghang/ember/backend/internal/services/embytoken"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
	redemptionpkg "github.com/konghang/ember/backend/internal/services/redemption"
	"gorm.io/gorm"
)

type authEmailVerifier interface {
	IsEnabled() bool
	CheckCode(ctx context.Context, email, code, codeType string) error
	ConsumeCodeTx(ctx context.Context, tx *gorm.DB, email, code, codeType string) error
}

type authRegistrationNotifier interface {
	IsConfigured() bool
	NotifyNewRegistration(ctx context.Context, data notifierint.RegistrationNotification)
}

type authEmbyClient interface {
	AuthenticateUser(username, password string) (*embyint.EmbyUser, error)
	UpdateUserPassword(embyUserID, newPassword string) error
	CreateEmbyUser(ctx context.Context, username, password string) (*embyint.EmbyUser, error)
	CreateEmbyUserWithInitialDisabled(ctx context.Context, username, password string, initialDisabled bool) (*embyint.EmbyUser, error)
	DeleteUser(embyUserID string) error
	GetUsers() ([]embyint.EmbyUser, error)
	GetUserByID(embyUserID string) (*embyint.EmbyUser, error)
	GetUserPolicyRaw(embyUserID string) (map[string]any, error)
	PatchUserPolicyFields(targetUserID string, sourcePolicy map[string]any, fields []string) error
}

type authConfigReader interface {
	GetString(key string) string
}

type authTurnstileVerifier interface {
	VerifyLogin(ctx context.Context, payload TurnstileVerifyPayload) error
}

type AuthServiceDeps struct {
	Notifier                   authRegistrationNotifier
	EmailService               authEmailVerifier
	ConfigReader               authConfigReader
	TurnstileVerifier          authTurnstileVerifier
	NewEmbyClient              func() authEmbyClient
	SaveUser                   func(user *models.User) error
	GetRegistrationMode        func() string
	GetDefaultTrialDays        func() int
	GetDefaultPlanGroup        func() (*models.PlanGroup, error)
	IsRegistrationEmailAllowed func(email string) error
	ValidateRegistrationCode   func(ctx context.Context, code string) (*models.RedemptionCode, error)
	FindLoginUser              func(ctx context.Context, username string) (*models.User, error)
	FindUserByTelegramID       func(telegramID int64) (*models.User, error)
	Now                        func() time.Time
	Compensation               *accountpkg.EmbyCompensation
	NewCompensation            func() *accountpkg.EmbyCompensation
	RevokeUserTokens           func(context.Context, string, embytokenpkg.RevokeReason, string) (int64, error)
	ApplyDefaultViewOrder      func(ctx context.Context, user *models.User)
}

// AuthService 认证服务
type AuthService struct {
	notifier                   authRegistrationNotifier
	emailService               authEmailVerifier
	configReader               authConfigReader
	turnstileVerifier          authTurnstileVerifier
	newEmbyClient              func() authEmbyClient
	saveUser                   func(user *models.User) error
	getRegistrationMode        func() string
	getDefaultTrialDays        func() int
	getDefaultPlanGroup        func() (*models.PlanGroup, error)
	isRegistrationEmailAllowed func(email string) error
	validateRegistrationCode   func(ctx context.Context, code string) (*models.RedemptionCode, error)
	findLoginUserFn            func(ctx context.Context, username string) (*models.User, error)
	findUserByTelegramIDFn     func(telegramID int64) (*models.User, error)
	nowFn                      func() time.Time
	compensation               *accountpkg.EmbyCompensation
	newCompensation            func() *accountpkg.EmbyCompensation
	revokeUserTokensFn         func(context.Context, string, embytokenpkg.RevokeReason, string) (int64, error)
	applyDefaultViewOrderFn    func(ctx context.Context, user *models.User)

	// Emby 绑定 hook：默认走 db.DB，测试时由 newAuthServiceForBinding 注入。
	findUserByIDForBindingFn func(userID string) (*models.User, error)
	findOccupyingUserFn      func(embyID, excludeUserID string) (*models.User, error)
	findUsersByEmbyIDsFn     func(embyIDs []string) ([]models.User, error)
	updateUserEmbyIDFn       func(userID, embyID string) error
}

var (
	ErrAuthInvalidCredentials     = errors.New("用户名或密码错误")
	ErrRegisterEmailCodeRequired  = errors.New("请先获取邮箱验证码")
	ErrRegisterInviteCodeRequired = errors.New("当前为邀请注册模式，请提供兑换码")
	ErrTelegramLoginDisabled      = errors.New("未启用 Telegram 登录")
	ErrTelegramMiniAppDisabled    = errors.New("未启用 Telegram Mini App")
	ErrTelegramAuthInvalid        = errors.New("Telegram 认证失败，请重新授权")
	ErrTelegramAccountNotBound    = errors.New("该 Telegram 账号尚未绑定 Ember 账号，请先使用账号密码登录后在账号中心绑定")
)

// NewAuthService 创建认证服务
func NewAuthService() *AuthService {
	return NewAuthServiceWithDeps(AuthServiceDeps{})
}

func NewAuthServiceWithDeps(deps AuthServiceDeps) *AuthService {
	defaultConfigReader := configpkg.NewConfigService()
	redemptionCodeService := &redemptionpkg.RedemptionCodeService{}

	service := &AuthService{
		notifier:                   deps.Notifier,
		emailService:               deps.EmailService,
		configReader:               deps.ConfigReader,
		turnstileVerifier:          deps.TurnstileVerifier,
		newEmbyClient:              deps.NewEmbyClient,
		saveUser:                   deps.SaveUser,
		getRegistrationMode:        deps.GetRegistrationMode,
		getDefaultTrialDays:        deps.GetDefaultTrialDays,
		getDefaultPlanGroup:        deps.GetDefaultPlanGroup,
		isRegistrationEmailAllowed: deps.IsRegistrationEmailAllowed,
		validateRegistrationCode:   deps.ValidateRegistrationCode,
		findLoginUserFn:            deps.FindLoginUser,
		findUserByTelegramIDFn:     deps.FindUserByTelegramID,
		nowFn:                      deps.Now,
		compensation:               deps.Compensation,
		newCompensation:            deps.NewCompensation,
		revokeUserTokensFn:         deps.RevokeUserTokens,
		applyDefaultViewOrderFn:    deps.ApplyDefaultViewOrder,
	}

	if service.notifier == nil {
		service.notifier = notifierint.GetSharedBotNotifier()
	}
	if service.emailService == nil {
		service.emailService = emailpkg.NewEmailService()
	}
	if service.configReader == nil {
		service.configReader = defaultConfigReader
	}
	if service.turnstileVerifier == nil {
		service.turnstileVerifier = NewCloudflareTurnstileVerifier()
	}
	if service.newEmbyClient == nil {
		service.newEmbyClient = func() authEmbyClient { return embyint.GetSharedService() }
	}
	if service.saveUser == nil {
		service.saveUser = func(user *models.User) error {
			return db.DB.Model(&models.User{}).
				Where("id = ?", user.ID).
				Select("password", "updated_at").
				Updates(map[string]any{
					"password":   user.Password,
					"updated_at": time.Now(),
				}).Error
		}
	}
	if service.getRegistrationMode == nil {
		service.getRegistrationMode = func() string {
			return defaultConfigReader.GetRegistrationMode()
		}
	}
	if service.getDefaultTrialDays == nil {
		service.getDefaultTrialDays = func() int {
			return defaultConfigReader.GetDefaultTrialDays()
		}
	}
	if service.getDefaultPlanGroup == nil {
		service.getDefaultPlanGroup = func() (*models.PlanGroup, error) {
			return paymentpkg.GetDefaultPlanGroup(nil)
		}
	}
	if service.isRegistrationEmailAllowed == nil {
		service.isRegistrationEmailAllowed = func(email string) error {
			return defaultConfigReader.IsRegistrationEmailAllowed(email)
		}
	}
	if service.validateRegistrationCode == nil {
		service.validateRegistrationCode = redemptionCodeService.ValidateRegistrationCode
	}
	if service.findLoginUserFn == nil {
		service.findLoginUserFn = service.findLoginUserFromDB
	}
	if service.findUserByTelegramIDFn == nil {
		service.findUserByTelegramIDFn = service.findUserByTelegramIDFromDB
	}
	if service.nowFn == nil {
		service.nowFn = time.Now
	}
	if service.newCompensation == nil {
		service.newCompensation = func() *accountpkg.EmbyCompensation {
			return accountpkg.NewEmbyCompensation(embyint.GetSharedService())
		}
	}
	if service.revokeUserTokensFn == nil {
		service.revokeUserTokensFn = func(ctx context.Context, userID string, reason embytokenpkg.RevokeReason, actor string) (int64, error) {
			revoker, err := embytokenpkg.NewControlPlaneRevoker(db.DB)
			if err != nil {
				return 0, err
			}
			return revoker.RevokeUserTokens(ctx, userID, reason, actor)
		}
	}
	if service.applyDefaultViewOrderFn == nil {
		service.applyDefaultViewOrderFn = scheduleRegisteredUserDefaultViewOrder
	}
	return service
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func (s *AuthService) currentRegistrationMode() string {
	return s.getRegistrationMode()
}

func (s *AuthService) currentDefaultTrialDays() int {
	return s.getDefaultTrialDays()
}

func (s *AuthService) validateInviteRegistrationCode(ctx context.Context, code string) (*models.RedemptionCode, error) {
	return s.validateRegistrationCode(ctx, code)
}

// RegisterUserRequest 用户注册请求
type RegisterUserRequest struct {
	Username  string `json:"username" binding:"required,min=3,max=50"`
	Password  string `json:"password" binding:"required,min=6"`
	Email     string `json:"email" binding:"required,email"`
	Code      string `json:"code"`      // 兑换码（invite 模式必填，open 模式忽略）
	EmailCode string `json:"emailCode"` // 邮箱验证码（启用时必填）
}

// RegisterUserResponse 用户注册响应
type RegisterUserResponse struct {
	Token            string       `json:"token"`
	User             *models.User `json:"user"`
	PolicySyncStatus string       `json:"policySyncStatus,omitempty"`
}

// authCredentialsUnverifiedError 对外与凭证错误同文案，用于标识未能完成校验的系统故障。
type authCredentialsUnverifiedError struct{}

// Error 沿用凭证错误文案，避免暴露内部状态。
func (authCredentialsUnverifiedError) Error() string { return ErrAuthInvalidCredentials.Error() }

// Unwrap 使调用方按凭证错误处理响应。
func (authCredentialsUnverifiedError) Unwrap() error { return ErrAuthInvalidCredentials }

// ErrAuthCredentialsUnverified 表示查询账号时发生系统故障，不应计入登录失败次数。
var ErrAuthCredentialsUnverified error = authCredentialsUnverifiedError{}
