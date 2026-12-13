package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/konghang/ember/backend/internal/async"
	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	accountpkg "github.com/konghang/ember/backend/internal/services/account"
	emailpkg "github.com/konghang/ember/backend/internal/services/email"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
	redemptionpkg "github.com/konghang/ember/backend/internal/services/redemption"
	userpkg "github.com/konghang/ember/backend/internal/services/user"
)

type registerPreparation struct {
	validityType          string
	mode                  string
	defaultDays           int
	registrationPlanGroup *string
	redemptionCode        *models.RedemptionCode
}

func (s *AuthService) RegisterUser(ctx context.Context, req *RegisterUserRequest) (*RegisterUserResponse, error) {
	if err := s.validateRegisterRequest(req); err != nil {
		return nil, err
	}

	if err := s.enforceRegisterEmailDomain(ctx, req); err != nil {
		return nil, err
	}

	if err := s.verifyRegisterEmailCode(ctx, req); err != nil {
		return nil, err
	}

	prepared, err := s.prepareRegister(ctx, req)
	if err != nil {
		return nil, err
	}

	if err := s.ensureRegisterUserUnique(req); err != nil {
		return nil, err
	}

	embyService := s.newEmbyClient()
	embyUser, err := s.createEmbyUserForRegistration(ctx, embyService, req, prepared)
	if err != nil {
		return nil, errors.New("创建 Emby 用户失败：" + err.Error())
	}

	user, policySyncStatus, err := s.persistRegisteredUser(ctx, req, prepared, embyUser)
	if err != nil {
		s.rollbackEmbyRegistration(ctx, embyService, embyUser.ID, req.Username)
		return nil, err
	}

	s.applyRegisteredUserDefaultViewOrder(ctx, user)
	s.notifyNewRegistration(ctx, *user, prepared.mode)

	token, err := common.GenerateToken(user.ID, user.Username, "user", common.ComputePasswordSignature(user.Password))
	if err != nil {
		return nil, errors.New("生成 Token 失败")
	}

	return &RegisterUserResponse{
		Token:            token,
		User:             user,
		PolicySyncStatus: policySyncStatus,
	}, nil
}

// applyRegisteredUserDefaultViewOrder 在注册落库与 Policy 同步之后触发默认媒体库顺序写入；钩子不返回错误，不影响注册结果。
func (s *AuthService) applyRegisteredUserDefaultViewOrder(ctx context.Context, user *models.User) {
	if s.applyDefaultViewOrderFn == nil || user == nil {
		return
	}
	s.applyDefaultViewOrderFn(ctx, user)
}

// scheduleRegisteredUserDefaultViewOrder 异步为注册用户写入全局默认媒体库顺序，失败只记日志。
func scheduleRegisteredUserDefaultViewOrder(ctx context.Context, user *models.User) {
	target := policypkg.ViewOrderTargetUser{ID: user.ID, Username: user.Username, EmbyID: user.EmbyID, PlanGroup: user.PlanGroup}
	async.SafeGoCtx(ctx, "auth.applyDefaultViewOrder", func(ctx context.Context) {
		policypkg.GetSharedDefaultViewOrderService().ApplyToNewUser(ctx, target)
	})
}

// createEmbyUserForRegistration 创建注册用户对应的 Emby 账号。
// 非永久权益且 defaultDays <= 0 时要求 Emby 账号在设置密码前先写入禁用策略，避免 0 天试用用户获得短暂可用窗口。
func (s *AuthService) createEmbyUserForRegistration(
	ctx context.Context,
	embyService authEmbyClient,
	req *RegisterUserRequest,
	prepared *registerPreparation,
) (*embyint.EmbyUser, error) {
	initialDisabled := prepared != nil && prepared.validityType != "permanent" && prepared.defaultDays <= 0
	embyUser, err := embyService.CreateEmbyUserWithInitialDisabled(ctx, req.Username, req.Password, initialDisabled)
	if err != nil {
		// 建号中途失败且 Emby 端删除未成功时，残留账号交给回滚与补偿队列清理。
		s.rollbackEmbyRegistration(ctx, embyService, embyint.OrphanedUserID(err), req.Username)
		return nil, err
	}
	return embyUser, nil
}

func (s *AuthService) validateRegisterRequest(req *RegisterUserRequest) error {
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)
	req.EmailCode = strings.TrimSpace(req.EmailCode)
	req.Code = strings.TrimSpace(req.Code)
	if len(req.Username) < 3 || len(req.Username) > 50 {
		return userpkg.ErrUsernameLengthInvalid
	}
	if !usernamePattern.MatchString(req.Username) {
		return userpkg.ErrUsernameCharsetInvalid
	}
	return nil
}

func (s *AuthService) verifyRegisterEmailCode(ctx context.Context, req *RegisterUserRequest) error {
	if !s.emailService.IsEnabled() {
		return nil
	}
	if req.EmailCode == "" {
		return ErrRegisterEmailCodeRequired
	}
	return s.emailService.CheckCode(ctx, req.Email, req.EmailCode, models.VerificationTypeRegister)
}

// enforceRegisterEmailDomain 在用户名整理完成后、邮件码校验之前做注册邮箱域名白名单门控。
//
// 与 SendVerificationCode 共用同一份 ConfigService.IsRegistrationEmailAllowed 语义，
// 避免“验证码能发、注册被拦”的裂缝。失败路径不调用 Emby、不消耗邀请码、不写库。
//
// 当 isRegistrationEmailAllowed 未注入时（理论上不会发生，构造期已默认填充），
// 视作白名单关闭，保持当前开放注册行为，不会误把所有人挡在外面。
func (s *AuthService) enforceRegisterEmailDomain(ctx context.Context, req *RegisterUserRequest) error {
	if s.isRegistrationEmailAllowed == nil {
		return nil
	}
	if err := s.isRegistrationEmailAllowed(req.Email); err != nil {
		logging.InfoCtx(ctx, "[Auth] 注册因邮箱域名白名单拦截 username=%s domain=%s reason=%v",
			req.Username, registrationEmailDomain(req.Email), err)
		return err
	}
	return nil
}

// registrationEmailDomain 仅用于注册链路日志，从原始请求邮箱中提取小写域名。
// 输入异常时返回 "unknown"，不要让日志格式化失败掩盖真实拦截原因。
func registrationEmailDomain(email string) string {
	trimmed := strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(trimmed, "@")
	if at <= 0 || at >= len(trimmed)-1 {
		return "unknown"
	}
	return trimmed[at+1:]
}

// prepareRegister resolves invite grants through the same validity rules as existing-user redemption.
func (s *AuthService) prepareRegister(ctx context.Context, req *RegisterUserRequest) (*registerPreparation, error) {
	mode := s.currentRegistrationMode()

	prepared := &registerPreparation{
		mode:         mode,
		validityType: "duration",
	}
	if mode != "invite" {
		prepared.defaultDays = s.currentDefaultTrialDays()
		return prepared, nil
	}

	if req.Code == "" {
		return nil, ErrRegisterInviteCodeRequired
	}

	redemptionCode, err := s.validateInviteRegistrationCode(ctx, req.Code)
	if err != nil {
		return nil, err
	}
	benefit, err := redemptionpkg.CodeBenefit(redemptionCode)
	if err != nil {
		return nil, err
	}
	prepared.validityType = benefit.ValidityType
	prepared.redemptionCode = redemptionCode
	prepared.defaultDays = redemptionCode.DefaultDays
	registrationPlanGroup := redemptionCode.RegistrationPlanGroup
	prepared.registrationPlanGroup = &registrationPlanGroup
	logging.InfoCtx(ctx, "[Auth] 邀请注册使用显式套餐分组: codeID=%s planGroup=%s", redemptionCode.ID, registrationPlanGroup)
	return prepared, nil
}

func (s *AuthService) ensureRegisterUserUnique(req *RegisterUserRequest) error {
	var existingUser models.User
	result := db.DB.Where("lower(username) = ?", strings.ToLower(req.Username)).First(&existingUser)
	if result.Error == nil {
		return userpkg.ErrUsernameAlreadyExists
	}

	var existingEmail models.User
	result = db.DB.Where("lower(email) = ?", strings.ToLower(req.Email)).First(&existingEmail)
	if result.Error == nil {
		return emailpkg.ErrEmailAlreadyRegistered
	}

	return nil
}

// rollbackEmbyRegistration 在本地落库失败时清理 Emby 端账号；DeleteUser 失败时
// 入补偿队列，由 cron @every 10m 重试，避免 Emby 端孤儿账号永久阻塞同名注册。
//
// embyClient 接口要求带 DeleteUser 方法（Emby 端 404 已视作幂等成功，无需特殊处理）。
func (s *AuthService) rollbackEmbyRegistration(ctx context.Context, embyService authEmbyClient, embyUserID, username string) {
	embyUserID = strings.TrimSpace(embyUserID)
	if embyUserID == "" {
		return
	}
	if err := embyService.DeleteUser(embyUserID); err == nil {
		return
	} else {
		logging.InfoCtx(ctx, "[Auth] Emby 注册回滚失败 embyUserId=%s err=%v；尝试入补偿队列", embyUserID, err)
	}

	compensation := s.compensationQueue()
	if compensation == nil {
		logging.InfoCtx(ctx, "[Auth] 补偿队列未配置，Emby 账号残留 embyUserId=%s", embyUserID)
		return
	}
	if err := compensation.EnqueueRegisterCleanup(context.WithoutCancel(ctx), embyUserID, username); err != nil {
		logging.InfoCtx(ctx, "[Auth] 补偿队列入队失败 embyUserId=%s err=%v", embyUserID, err)
	}
}

func (s *AuthService) compensationQueue() *accountpkg.EmbyCompensation {
	if s.compensation != nil {
		return s.compensation
	}
	s.compensation = s.newCompensation()
	return s.compensation
}
