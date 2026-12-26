package p115account

import (
	"context"
	"errors"
	"strconv"
	"strings"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BindingCandidate 仅供内部加密暂存。对外确认只展示 Previous、Next 及目标角色。
type BindingCandidate struct {
	OwnerID, AccountID                             string
	ConfigVersion                                  int64
	Role                                           models.P115AccountRole
	Alias, AppType, UserAgent, CookieCiphertext    string
	Previous, Next                                 string
	Different                                      bool
	OldProviderUserID, ProviderUserID              string
	EmbyPathPrefix, SourceRootID, TargetParentPath string
}

// PrepareBinding 在当前绑定之外验证候选凭证，失败时不改变原账号健康和启用状态。
func (s *Service) PrepareBinding(ctx context.Context, ownerID, accountID string, in CreateAccountInput) (BindingCandidate, error) {
	var zero BindingCandidate
	if ownerID != "" && strings.TrimSpace(ownerID) == "" {
		return zero, ErrOwnerUserIDRequired
	}
	if accountID != "" && strings.TrimSpace(accountID) == "" {
		return zero, ErrAccountIDRequired
	}
	c := BindingCandidate{OwnerID: ownerID, AccountID: accountID}
	if err := s.bindingTarget(ctx, &c, &in); err != nil {
		return zero, err
	}
	if err := normalizeBindingInput(&c, &in); err != nil {
		return zero, err
	}
	providerID, err := s.validateBindingCredential(ctx, c, in.Cookie)
	if err != nil {
		return zero, err
	}
	c.ProviderUserID = providerID
	c.Next = stringValue(maskProviderUserID(&c.ProviderUserID))
	c.Different = accountID != "" && c.ProviderUserID != c.OldProviderUserID
	c.CookieCiphertext, err = s.cipher.Encrypt(in.Cookie)
	if err != nil {
		return zero, err
	}
	return c, nil
}

// bindingTarget 固定目标归属和配置版本，换凭证时沿用原配置。
func (s *Service) bindingTarget(ctx context.Context, c *BindingCandidate, in *CreateAccountInput) error {
	ownerID, accountID := c.OwnerID, c.AccountID
	if accountID != "" {
		old, err := s.store.GetByID(ctx, accountID)
		if err != nil {
			return err
		}
		if !bindingOwner(old, ownerID) {
			return ErrAccountNotFound
		}
		if in.Role != "" && in.Role != old.Role {
			return ErrInvalidRole
		}
		c.ConfigVersion = old.ConfigVersion
		c.OldProviderUserID = s.bindingIdentity(old)
		if c.OldProviderUserID == "" {
			return ErrAccountUnavailable
		}
		c.Previous = stringValue(maskProviderUserID(&c.OldProviderUserID))
		in.Role, in.Alias, in.UserAgent = old.Role, old.Alias, stringValue(old.UserAgent)
		in.EmbyPathPrefix, in.SourceRootID = stringValue(old.EmbyPathPrefix), stringValue(old.SourceRootID)
		c.TargetParentPath = stringValue(old.TargetParentPath)
	} else if ownerID != "" {
		if _, err := s.store.GetByOwner(ctx, ownerID); err == nil {
			return ErrPersonalAccountAlreadyExists
		} else if !errors.Is(err, ErrAccountNotFound) {
			return err
		}
	}
	return nil
}

// normalizeBindingInput 个人账号只接受 Cookie，源账号允许首次绑定后再补齐映射。
func normalizeBindingInput(c *BindingCandidate, in *CreateAccountInput) error {
	if c.OwnerID != "" {
		if in.Role != "" && in.Role != models.P115AccountRolePlayback {
			return ErrInvalidRole
		}
		in.Role, in.Alias, in.UserAgent = models.P115AccountRolePlayback, personalPlaybackAlias, personalProviderUserAgent
		_, app, err := p115.ParsePersonalCookie(in.Cookie)
		if err != nil {
			return ErrCookieInvalid
		}
		in.AppType = app
	}
	if err := normalizeAccountCredential(in); err != nil {
		return err
	}
	if in.Role == models.P115AccountRoleSource {
		if in.TargetParentID != "" {
			return ErrSourceTargetParentUnexpected
		}
		if in.SourceRootID != "" {
			if _, _, err := normalizeSourceLocation(in.EmbyPathPrefix, in.SourceRootID); err != nil {
				return err
			}
		} else if in.EmbyPathPrefix != "" && !validEmbyPathPrefix(in.EmbyPathPrefix) {
			return ErrEmbyPathPrefixInvalid
		}
		c.EmbyPathPrefix, c.SourceRootID = in.EmbyPathPrefix, in.SourceRootID
	} else if in.EmbyPathPrefix != "" || in.SourceRootID != "" {
		return ErrPlaybackSourceLocationUnexpected
	}
	c.Role, c.Alias, c.AppType, c.UserAgent = in.Role, in.Alias, in.AppType, in.UserAgent
	return nil
}

// validateBindingCredential 只向调用方返回已验证的账号和脱敏错误。
func (s *Service) validateBindingCredential(ctx context.Context, c BindingCandidate, cookie string) (string, error) {
	if s.validator == nil {
		return "", ErrValidatorUnavailable
	}
	identity, err := s.validator.ValidateCredential(ctx, p115.Credential{AccountID: c.AccountID, AppType: c.AppType, UserAgent: c.UserAgent, Cookie: cookie})
	if err != nil {
		for _, safe := range []error{p115.ErrCredentialRejected, p115.ErrProviderProtocol, p115.ErrProviderRiskControl, p115.ErrProviderRateLimited} {
			if errors.Is(err, safe) {
				return "", safe
			}
		}
		return "", p115.ErrProviderUnavailable
	}
	id := canonicalBindingID(identity.ProviderUserID)
	if id == "" {
		return "", p115.ErrProviderProtocol
	}
	return id, nil
}

// RevalidateBinding 在确认异号替换时复核候选凭证是否仍有效且归属未改变。
func (s *Service) RevalidateBinding(ctx context.Context, c BindingCandidate) error {
	cookie, err := s.cipher.Decrypt(c.CookieCiphertext)
	if err != nil || cookie == "" {
		return ErrCredentialChanged
	}
	id, err := s.validateBindingCredential(ctx, c, cookie)
	if err != nil {
		return err
	}
	if id != c.ProviderUserID {
		return ErrCredentialChanged
	}
	return nil
}

// canonicalBindingID 限制为 115 的正整数账号标识，避免零值或前导零影响比较。
func canonicalBindingID(value string) string {
	n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
	if err != nil || n == 0 {
		return ""
	}
	return strconv.FormatUint(n, 10)
}

// bindingIdentity 对未完成旧式验证的账号从原凭证中提取唯一 UID。
func (s *Service) bindingIdentity(old *models.P115Account) string {
	if old.ProviderUserID != nil {
		return canonicalBindingID(*old.ProviderUserID)
	}
	raw, err := s.cipher.Decrypt(stringValue(old.CookieCiphertext))
	if err != nil {
		return ""
	}
	id, _, err := p115.ParsePersonalCookie(raw)
	if err != nil {
		return ""
	}
	return id
}

// bindingOwner 同时保护管理员和个人入口，不允许替换历史解绑记录。
func bindingOwner(a *models.P115Account, owner string) bool {
	if a == nil || a.Status == models.P115AccountStatusRevoked {
		return false
	}
	if owner == "" {
		return a.OwnerUserID == nil
	}
	return a.Role == models.P115AccountRolePlayback && a.OwnerUserID != nil && *a.OwnerUserID == owner
}

// bindingDirectory 仅返回新凭证下核实过的目录 ID。核实失败保留路径，等待补配。
func (s *Service) bindingDirectory(ctx context.Context, c BindingCandidate, cred p115.Credential) *string {
	if c.Role == models.P115AccountRoleSource {
		if c.Different || c.SourceRootID == "" {
			return nil
		}
		checker, ok := s.validator.(interface {
			CheckDirectoryByID(context.Context, p115.Credential, string) error
		})
		if !ok || checker.CheckDirectoryByID(ctx, cred, c.SourceRootID) != nil {
			return nil
		}
		return stringPointer(c.SourceRootID)
	}
	if c.TargetParentPath == "" || s.directoryResolver == nil {
		return nil
	}
	dir, err := s.directoryResolver.ResolveDirectoryByPath(ctx, cred, p115.DirectoryPathQuery{RootID: p115RootDirectoryID, RelativePath: c.TargetParentPath})
	if err != nil || dir == nil || dir.Path != c.TargetParentPath || canonicalBindingID(dir.ID) == "" {
		return nil
	}
	return stringPointer(dir.ID)
}

// CommitBinding 仅消费服务端已验证且已完成换号确认的候选，远端校验在事务外执行。
func (s *Service) CommitBinding(ctx context.Context, c BindingCandidate) (*models.P115Account, error) {
	store, ok := s.store.(*gormAccountStore)
	if !ok {
		return nil, ErrStoreUnavailable
	}
	cookie, err := s.cipher.Decrypt(c.CookieCiphertext)
	if err != nil || cookie == "" || c.ProviderUserID == "" {
		return nil, ErrCredentialChanged
	}
	dir := s.bindingDirectory(ctx, c, p115.Credential{AccountID: c.AccountID, Cookie: cookie, UserAgent: c.UserAgent, AppType: c.AppType})
	if dir == nil && (c.SourceRootID != "" || c.TargetParentPath != "") {
		logging.InfoCtx(ctx, "[P115Account] 绑定后需重新配置目录 accountId=%s role=%s changed=%t", c.AccountID, c.Role, c.Different)
	}
	var saved models.P115Account
	err = store.database(ctx).Transaction(func(tx *gorm.DB) error {
		if c.AccountID == "" {
			saved = models.P115Account{Role: c.Role, Alias: c.Alias, AuthMode: models.P115AuthModeLegacyCookie, EnableRequested: true, ConfigVersion: 1}
			if c.OwnerID != "" {
				saved.OwnerUserID = stringPointer(c.OwnerID)
			}
			if c.EmbyPathPrefix != "" {
				saved.EmbyPathPrefix = stringPointer(c.EmbyPathPrefix)
			}
		} else {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", c.AccountID).First(&saved).Error; err != nil {
				return err
			}
			if !bindingOwner(&saved, c.OwnerID) || saved.Role != c.Role || saved.ConfigVersion != c.ConfigVersion || s.bindingIdentity(&saved) != c.OldProviderUserID {
				return ErrCredentialChanged
			}
			saved.ConfigVersion++
		}
		now := s.now().UTC()
		saved.Enabled = false
		saved.CookieCiphertext, saved.UserAgent, saved.AppType = stringPointer(c.CookieCiphertext), stringPointer(c.UserAgent), stringPointer(c.AppType)
		saved.ProviderUserID = stringPointer(c.ProviderUserID)
		saved.Status, saved.LastValidatedAt = models.P115AccountStatusActive, &now
		saved.CooldownUntil, saved.LastSucceededAt, saved.LastErrorCode, saved.LastErrorMessage = nil, &now, nil, nil
		if c.Role == models.P115AccountRoleSource {
			saved.SourceRootID = dir
		} else {
			saved.TargetParentID = dir
		}
		if c.AccountID == "" {
			return tx.Create(&saved).Error
		}
		return tx.Model(&saved).Select("config_version", "enabled", "cookie_ciphertext", "user_agent", "app_type", "provider_user_id", "status", "last_validated_at", "cooldown_until", "last_succeeded_at", "last_error_code", "last_error_message", "source_root_id", "target_parent_id", "updated_at").Updates(&saved).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrCredentialChanged
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "commit_binding", mapP115AccountConstraintError(err))
	}
	if c.Different && s.forgetAccount != nil {
		s.forgetAccount(c.OldProviderUserID)
	}
	logging.InfoCtx(ctx, "[P115Account] 候选凭证已保存 accountId=%s role=%s changed=%t", saved.ID, saved.Role, c.Different)
	// 绑定已提交，启用失败时返回保存的待启用记录，避免再次交换或提交凭证。
	restored, restoreErr := s.restoreRequested(ctx, &saved)
	if errors.Is(restoreErr, ErrAccountNotFound) || errors.Is(restoreErr, ErrCredentialChanged) || errors.Is(restoreErr, ErrRuntimeStateChanged) || errors.Is(restoreErr, ErrAccountUnavailable) {
		return nil, ErrRuntimeStateChanged
	}
	if restoreErr != nil {
		logging.InfoCtx(ctx, "[P115Account] 绑定后自动启用失败 accountId=%s role=%s errorType=%T", saved.ID, saved.Role, restoreErr)
		return &saved, nil
	}
	return restored, nil
}
