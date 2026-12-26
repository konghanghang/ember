package p115account

import (
	"context"
	"strings"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

// CreatePlaybackDirectory 只使用确认时的播放凭证创建目录，不修改本地路径和启用状态。
func (s *Service) CreatePlaybackDirectory(ctx context.Context, ownerID, accountID string, version int64, path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return ErrTargetParentPathRequired
	}
	if strings.TrimSpace(accountID) == "" {
		return ErrAccountIDRequired
	}
	creator, ok := s.directoryResolver.(interface {
		CreateDirectoryByPath(context.Context, p115.Credential, p115.DirectoryPathQuery) (*p115.Directory, error)
	})
	if !ok {
		return ErrDirectoryResolverUnavailable
	}
	account, err := s.directoryAccount(ctx, ownerID, accountID, version)
	if err != nil {
		return err
	}
	// 首次配置目录时账号尚未启用，凭证须已通过验证。
	cred, err := s.credentialFromAccount(ctx, account, false)
	if err != nil {
		return err
	}
	dir, err := creator.CreateDirectoryByPath(ctx, cred, p115.DirectoryPathQuery{RootID: p115RootDirectoryID, RelativePath: path})
	if err != nil {
		logging.InfoCtx(ctx, "[P115Account] 创建或核实目录失败 accountId=%s version=%d errorType=%T", accountID, version, err)
		return err
	}
	if dir == nil || canonicalBindingID(dir.ID) == "" || dir.Path != "/"+strings.TrimPrefix(path, "/") {
		return p115.ErrProviderProtocol
	}
	// 外部写入不可回滚，换绑后不能将旧凭证的结果用于下一步保存。
	_, err = s.directoryAccount(ctx, ownerID, accountID, version)
	return err
}

// directoryAccount 限定本人或公共播放账号，防止同一记录换绑后旧确认仍能生效。
func (s *Service) directoryAccount(ctx context.Context, ownerID, accountID string, version int64) (*models.P115Account, error) {
	a, err := s.store.GetByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if !bindingOwner(a, ownerID) {
		return nil, ErrAccountNotFound
	}
	if a.Role != models.P115AccountRolePlayback {
		return nil, ErrPlaybackConfigOnly
	}
	if version < 1 || a.ConfigVersion != version {
		return nil, ErrCredentialChanged
	}
	if a.Status != models.P115AccountStatusActive || a.LastValidatedAt == nil || canonicalBindingID(stringValue(a.ProviderUserID)) == "" {
		return nil, ErrAccountUnavailable
	}
	return a, nil
}
