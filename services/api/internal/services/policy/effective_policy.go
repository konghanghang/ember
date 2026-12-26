package policy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/async"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	embytokenpkg "github.com/konghang/ember/backend/internal/services/embytoken"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
)

type embyPolicyClient interface {
	GetUserPolicyRaw(embyUserID string) (map[string]any, error)
	PatchUserPolicyFields(targetUserID string, sourcePolicy map[string]any, fields []string) error
}

// Service 在保留外部字段的前提下应用 Ember 托管的 Emby Policy 字段。
type Service struct {
	embyClient         embyPolicyClient
	db                 *gorm.DB
	revokeUserTokens   func(context.Context, string, embytokenpkg.RevokeReason, string) (int64, error)
	defaultRevoker     bool
	syncLocker         policySyncLocker
	notifyUserDisabled func(context.Context, notifierint.UserDisabledNotification)
	loadTZ             func() *time.Location
	now                func() time.Time
}

// NewService 使用当前数据库句柄创建有效 Policy 服务。
func NewService(embyClient embyPolicyClient) *Service {
	return NewServiceWithDB(db.DB, embyClient)
}

// NewServiceWithDB 为测试或限定事务创建有效 Policy 服务。
func NewServiceWithDB(database *gorm.DB, embyClient embyPolicyClient) *Service {
	service := &Service{db: database, embyClient: embyClient}
	service.revokeUserTokens = newPolicyTokenRevoker(database)
	service.defaultRevoker = true
	service.syncLocker = postgresPolicySyncLocker{}
	service.notifyUserDisabled = func(ctx context.Context, data notifierint.UserDisabledNotification) {
		async.SafeGoCtx(ctx, "policy.notifyUserDisabled", func(ctx context.Context) {
			notifierint.GetSharedBotNotifier().NotifyUserDisabled(ctx, data)
		})
	}
	service.loadTZ = configpkg.LoadConfiguredTimezone
	service.now = time.Now
	return service
}

// ApplyEffectiveUserPolicy 重算并写入某个用户所有 Ember 托管的 Emby Policy 字段。
func (s *Service) ApplyEffectiveUserPolicy(ctx context.Context, userID, reason string) error {
	if s == nil || s.db == nil {
		return errors.New("Policy 服务未配置数据库")
	}
	locker := s.syncLocker
	if locker == nil {
		locker = postgresPolicySyncLocker{}
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "unspecified"
	}
	operatorID, _ := permission.Operator(ctx)
	ctx, cancel := policySyncOperationContext(ctx, s.db)
	defer cancel()
	if operatorID != "" && reason == "admin_user_policy_sync_retry" {
		ctx = permission.WithOperator(ctx, operatorID, "")
	}
	var disableEvent *notifierint.UserDisabledNotification
	err := locker.WithUserLock(ctx, s.db, userID, reason, func(lockedDB *gorm.DB) error {
		scoped := *s
		scoped.db = lockedDB
		if s.defaultRevoker {
			scoped.revokeUserTokens = newPolicyTokenRevoker(lockedDB)
		}
		event, applyErr := scoped.applyEffectiveUserPolicyLocked(ctx, userID, reason)
		disableEvent = event
		return applyErr
	})
	if err != nil {
		return err
	}
	if disableEvent != nil && s.notifyUserDisabled != nil {
		s.notifyUserDisabled(ctx, *disableEvent)
	}
	return nil
}

// applyEffectiveUserPolicyLocked 在用户级串行边界内重读本地状态并同步 Emby Policy。
func (s *Service) applyEffectiveUserPolicyLocked(ctx context.Context, userID, reason string) (*notifierint.UserDisabledNotification, error) {
	var user models.User
	if err := s.db.Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, normalizePolicyError("读取用户失败", err)
	}
	// 等待同步锁期间目标可能被任命为运营，重试前按最新身份复核。
	if actor, _ := permission.Operator(ctx); actor != "" && !permission.CanManageUser(actor, &user) {
		return nil, permission.ErrProtectedTarget
	}
	if user.IsAdmin() {
		logging.InfoCtx(ctx, "[Policy] 跳过 Emby Policy 同步：管理员不接管普通用户权益模板 userID=%s reason=%s", user.ID, reason)
		return nil, nil
	}
	if !shouldApplyEffectivePolicyToUser(&user) {
		logging.InfoCtx(ctx, "[Policy] 跳过 Emby Policy 同步：用户未绑定 Emby userId=%s reason=%s", user.ID, reason)
		return nil, nil
	}
	if s.embyClient == nil {
		return nil, errors.New("Policy 服务未配置 Emby 客户端")
	}

	planGroupKey, err := resolveEffectivePlanGroupKey(s.db, user.PlanGroup)
	if err != nil {
		return nil, normalizePolicyError("解析用户有效分组失败", err)
	}
	group, err := getPlanGroupByKey(s.db, planGroupKey)
	if err != nil {
		return nil, normalizePolicyError("读取用户有效分组失败", err)
	}

	template, err := s.loadPolicyTemplate(planGroupKey)
	if err != nil {
		return nil, err
	}
	libraryIDs, err := s.resolveEnabledLibraryIDs(ctx, user.ID, planGroupKey)
	if err != nil {
		return nil, err
	}

	syncCtx := policySyncDBContext(s.db)
	if err := syncCtx.Err(); err != nil {
		return nil, normalizePolicyError("Emby Policy 同步已取消", err)
	}
	rawPolicy, err := s.embyClient.GetUserPolicyRaw(user.EmbyID)
	if err != nil {
		return nil, normalizePolicyError("读取 Emby Policy 失败", err)
	}
	if err := syncCtx.Err(); err != nil {
		return nil, normalizePolicyError("Emby Policy 同步已取消", err)
	}
	if isEmbyAdministratorPolicy(rawPolicy) {
		logging.InfoCtx(ctx, "[Policy] 跳过 Emby Policy 同步：绑定的 Emby 账号是管理员 userID=%s embyID=%s reason=%s", user.ID, user.EmbyID, reason)
		return nil, s.resolveFailedUserPolicySyncTasks(user.ID)
	}

	targetDisabled := !user.ResourceAccessGranted || user.EmbyAccessDisabled
	managedPolicy, fields := buildManagedPolicyFields(ctx, rawPolicy, targetDisabled, template, libraryIDs)
	logging.InfoCtx(ctx, "[Policy] 应用用户有效 Emby Policy: userID=%s embyID=%s planGroup=%s reason=%s libraryCount=%d isDisabled=%t",
		user.ID, user.EmbyID, planGroupKey, reason, len(libraryIDs), managedPolicy["IsDisabled"])
	if disabled, _ := managedPolicy["IsDisabled"].(bool); disabled || user.EmbyDisabled {
		revokeReason := embytokenpkg.RevokeReasonEmbyDisabled
		if !disabled {
			revokeReason = embytokenpkg.RevokeReasonSecurityRevoke
		}
		revokeCtx := context.WithoutCancel(ctx)
		if s.db != nil && s.db.Statement != nil && s.db.Statement.Context != nil {
			revokeCtx = s.db.Statement.Context
		}
		count, revokeErr := s.revokeUserTokens(revokeCtx, user.ID, revokeReason, "system:policy")
		if revokeErr != nil {
			return nil, ErrUserTokenRevocation
		}
		logging.InfoCtx(ctx, "[Policy] 写入 Emby 禁用状态前已撤销登录 userID=%s targetDisabled=%t reason=%s count=%d",
			user.ID, disabled, revokeReason, count)
	}

	if err := s.embyClient.PatchUserPolicyFields(user.EmbyID, managedPolicy, fields); err != nil {
		return nil, normalizePolicyError("写入 Emby Policy 失败", err)
	}
	if err := syncCtx.Err(); err != nil {
		return nil, normalizePolicyError("Emby Policy 同步已取消", err)
	}

	if err := s.db.Model(&models.User{}).
		Where("id = ?", user.ID).
		Updates(map[string]any{
			"emby_disabled":                          managedPolicy["IsDisabled"],
			"applied_media_library_template_version": group.MediaLibraryTemplateVersion,
		}).Error; err != nil {
		return nil, normalizePolicyError("更新本地 Emby 同步状态失败", err)
	}
	if err := s.resolveFailedUserPolicySyncTasks(user.ID); err != nil {
		return nil, normalizePolicyError("收口用户 Emby Policy 失败任务失败", err)
	}

	if targetDisabled && !user.EmbyDisabled && isAutoDisableNotifyReason(reason) && s.notifyUserDisabled != nil {
		return s.buildUserDisabledNotification(ctx, &user, group, reason), nil
	}
	return nil, nil
}

// isAutoDisableNotifyReason 仅对观看保号失效与权益到期自动禁用发送管理员通知。
func isAutoDisableNotifyReason(reason string) bool {
	return reason == "watch_retention" || reason == "expired_user_check"
}

// buildUserDisabledNotification 组装管理员自动禁用通知载荷，保号场景附带最近一次失效统计。
func (s *Service) buildUserDisabledNotification(ctx context.Context, user *models.User, group *models.PlanGroup, reason string) *notifierint.UserDisabledNotification {
	tz := time.UTC
	if s.loadTZ != nil {
		if loaded := s.loadTZ(); loaded != nil {
			tz = loaded
		}
	}
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	planGroupKey := ""
	planGroupName := ""
	if group != nil {
		planGroupKey = group.Key
		planGroupName = group.Name
	} else if user.PlanGroup != nil {
		planGroupKey = *user.PlanGroup
	}
	event := &notifierint.UserDisabledNotification{
		UserID:           user.ID,
		UserName:         user.Username,
		EmbyID:           user.EmbyID,
		Reason:           reason,
		PlanGroup:        planGroupKey,
		PlanGroupName:    planGroupName,
		DisabledAt:       nowFn().In(tz).Format(time.RFC3339),
		BusinessTimezone: tz.String(),
	}
	if reason == "watch_retention" && s.db != nil && planGroupKey != "" {
		var check models.WatchRetentionCheck
		err := s.db.Where("user_id = ? AND plan_group = ? AND invalidated = ?", user.ID, planGroupKey, true).
			Order("checked_at DESC").
			First(&check).Error
		if err == nil {
			watched := check.WatchedSeconds
			event.PeriodDays = check.PeriodDays
			event.MinMinutes = check.MinMinutes
			event.WatchedSeconds = &watched
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			logging.InfoCtx(ctx, "[Policy] 读取保号失效记录用于通知失败 userId=%s group=%s errorType=%T", user.ID, planGroupKey, err)
		}
	}
	return event
}

func newPolicyTokenRevoker(database *gorm.DB) func(context.Context, string, embytokenpkg.RevokeReason, string) (int64, error) {
	return func(ctx context.Context, userID string, reason embytokenpkg.RevokeReason, actor string) (int64, error) {
		revoker, err := embytokenpkg.NewControlPlaneRevoker(database)
		if err != nil {
			return 0, err
		}
		return revoker.RevokeUserTokens(ctx, userID, reason, actor)
	}
}

// ApplyEffectiveUserPolicyOrRecordFailure 应用用户当前有效 Policy；失败时写入单用户 failed 处理记录。
func (s *Service) ApplyEffectiveUserPolicyOrRecordFailure(ctx context.Context, userID, reason string) error {
	if err := s.ApplyEffectiveUserPolicy(ctx, userID, reason); err != nil {
		if recordErr := s.RecordUserPolicySyncFailure(ctx, userID, reason, err); recordErr != nil {
			return fmt.Errorf("%w；记录同步失败任务失败：%v", err, recordErr)
		}
		return err
	}
	return nil
}

// RecordUserPolicySyncFailure 记录单用户 Emby Policy 同步失败，供管理员在后台人工重试。
func (s *Service) RecordUserPolicySyncFailure(ctx context.Context, userID, reason string, cause error) error {
	if s == nil || s.db == nil {
		return errors.New("Policy 服务未配置数据库")
	}
	var user models.User
	if err := s.db.Where("id = ?", userID).First(&user).Error; err != nil {
		return normalizePolicyError("读取用户失败", err)
	}
	if user.EmbyID == "" {
		logging.InfoCtx(ctx, "[Policy] 跳过记录 Emby Policy 同步失败：用户未绑定 Emby userID=%s reason=%s", user.ID, strings.TrimSpace(reason))
		return nil
	}
	planGroupKey, err := resolveEffectivePlanGroupKey(s.db, user.PlanGroup)
	if err != nil {
		return normalizePolicyError("解析用户有效分组失败", err)
	}
	return s.recordUserPolicySyncFailure(&user, planGroupKey, reason, cause)
}

func (s *Service) loadPolicyTemplate(planGroupKey string) (models.PlanGroupEmbyPolicyTemplate, error) {
	var template models.PlanGroupEmbyPolicyTemplate
	if err := s.db.Where("plan_group_key = ?", planGroupKey).First(&template).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return template, fmt.Errorf("分组 %s 缺少 Emby 权益模板", planGroupKey)
		}
		return template, normalizePolicyError("读取分组 Emby 权益模板失败", err)
	}
	return template, nil
}

func (s *Service) resolveEnabledLibraryIDs(ctx context.Context, userID, planGroupKey string) ([]string, error) {
	var groupLibraries []models.PlanGroupMediaLibrary
	if err := s.db.
		Where("plan_group_key = ?", planGroupKey).
		Where("LOWER(COALESCE(library_type, '')) <> ?", systemCollectionLibraryType).
		Order("sort_order ASC, library_name ASC, library_id ASC").
		Find(&groupLibraries).Error; err != nil {
		return nil, normalizePolicyError("读取分组媒体库模板失败", err)
	}
	if len(groupLibraries) == 0 {
		logging.InfoCtx(ctx, "[Policy] 分组媒体库模板为空：userID=%s planGroup=%s", userID, planGroupKey)
		return []string{}, nil
	}

	groupSet := make(map[string]struct{}, len(groupLibraries))
	groupOrder := make([]string, 0, len(groupLibraries))
	for _, library := range groupLibraries {
		groupSet[library.LibraryID] = struct{}{}
		groupOrder = append(groupOrder, library.LibraryID)
	}

	var preferences []models.UserMediaLibraryPreference
	if err := s.db.Where("user_id = ?", userID).Find(&preferences).Error; err != nil {
		return nil, normalizePolicyError("读取用户媒体库偏好失败", err)
	}
	if len(preferences) == 0 {
		return groupOrder, nil
	}

	enabledPreferenceSet := make(map[string]struct{}, len(preferences))
	for _, preference := range preferences {
		if preference.Enabled {
			enabledPreferenceSet[preference.LibraryID] = struct{}{}
		}
	}

	finalIDs := make([]string, 0, len(groupOrder))
	for _, libraryID := range groupOrder {
		if _, inGroup := groupSet[libraryID]; !inGroup {
			continue
		}
		if _, enabled := enabledPreferenceSet[libraryID]; enabled {
			finalIDs = append(finalIDs, libraryID)
		}
	}
	return finalIDs, nil
}

func shouldApplyEffectivePolicyToUser(user *models.User) bool {
	return user != nil && !user.IsAdmin() && strings.TrimSpace(user.EmbyID) != ""
}

func isEmbyAdministratorPolicy(rawPolicy map[string]any) bool {
	return boolPolicyValue(rawPolicy["IsAdministrator"])
}

func buildManagedPolicyFields(ctx context.Context,
	rawPolicy map[string]any,
	isDisabled bool,
	template models.PlanGroupEmbyPolicyTemplate,
	enabledLibraryIDs []string,
) (map[string]any, []string) {
	managed := map[string]any{
		"IsDisabled":                     isDisabled,
		"IsHidden":                       true,
		"IsAdministrator":                false,
		"EnableContentDeletion":          false,
		"EnableAllFolders":               false,
		"EnabledFolders":                 enabledLibraryIDs,
		"EnableContentDownloading":       template.EnableContentDownloading,
		"EnableLiveTvAccess":             template.EnableLiveTvAccess,
		"EnableSyncTranscoding":          template.EnableSyncTranscoding,
		"EnableAudioPlaybackTranscoding": template.EnableAudioPlaybackTranscoding,
		"EnableVideoPlaybackTranscoding": template.EnableVideoPlaybackTranscoding,
		"EnablePlaybackRemuxing":         template.EnablePlaybackRemuxing,
		"EnableRemoteAccess":             template.EnableRemoteAccess,
	}
	fields := []string{
		"IsDisabled",
		"IsHidden",
		"IsAdministrator",
		"EnableContentDeletion",
		"EnableAllFolders",
		"EnabledFolders",
		"EnableContentDownloading",
		"EnableLiveTvAccess",
		"EnableSyncTranscoding",
		"EnableAudioPlaybackTranscoding",
		"EnableVideoPlaybackTranscoding",
		"EnablePlaybackRemuxing",
		"EnableRemoteAccess",
	}

	if _, ok := rawPolicy["IsHiddenRemotely"]; ok {
		managed["IsHiddenRemotely"] = true
		fields = append(fields, "IsHiddenRemotely")
	}
	if _, ok := rawPolicy["IsHiddenFromUnusedDevices"]; ok {
		managed["IsHiddenFromUnusedDevices"] = true
		fields = append(fields, "IsHiddenFromUnusedDevices")
	}

	if _, ok := rawPolicy["SimultaneousStreamLimit"]; ok {
		managed["SimultaneousStreamLimit"] = template.SimultaneousStreamLimit
		fields = append(fields, "SimultaneousStreamLimit")
	} else if _, ok := rawPolicy["MaxActiveSessions"]; ok {
		managed["MaxActiveSessions"] = template.SimultaneousStreamLimit
		fields = append(fields, "MaxActiveSessions")
	} else {
		logging.InfoCtx(ctx, "[Policy] Emby Policy 缺少并发播放限制字段，跳过写入 SimultaneousStreamLimit/MaxActiveSessions")
	}

	return managed, fields
}

func normalizePolicyError(prefix string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s：%w", prefix, err)
}
