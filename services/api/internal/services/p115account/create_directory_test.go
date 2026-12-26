package p115account

import (
	"context"
	"errors"
	"testing"
	"time"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
)

type directoryCreatorStub struct{ fakeDirectoryResolver }

// 模拟创建及回查期间的换绑，复用目录查询的凭证和输入记录。
func (s *directoryCreatorStub) CreateDirectoryByPath(ctx context.Context, cred p115.Credential, q p115.DirectoryPathQuery) (*p115.Directory, error) {
	return s.ResolveDirectoryByPath(ctx, cred, q)
}

// 确认只能作用于当前归属和版本匹配的已验证播放账号，创建不写本地配置。
func TestCreatePlaybackDirectory(t *testing.T) {
	for _, tc := range []struct {
		name, owner  string
		accountOwner *string
		want         error
		calls        int
	}{
		{"personal", "member", stringPointer("member"), nil, 1},
		{"admin", "", nil, nil, 1},
		{"other", "member", stringPointer("other"), ErrAccountNotFound, 0},
		{"admin private", "", stringPointer("member"), ErrAccountNotFound, 0},
		{"user public", "member", nil, ErrAccountNotFound, 0},
		{"source", "", nil, ErrPlaybackConfigOnly, 0},
		{"pending", "", nil, ErrAccountUnavailable, 0},
		{"unverified", "", nil, ErrAccountUnavailable, 0},
		{"stale", "", nil, ErrCredentialChanged, 0},
		{"changed", "member", stringPointer("member"), ErrCredentialChanged, 1},
		{"failed", "", nil, p115.ErrProviderRateLimited, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			a := &models.P115Account{
				ID: "account", OwnerUserID: tc.accountOwner, Role: models.P115AccountRolePlayback, ConfigVersion: 7,
				Status: models.P115AccountStatusActive, LastValidatedAt: &now, ProviderUserID: stringPointer("123"),
				CookieCiphertext: stringPointer("encrypted:cookie"), AppType: stringPointer("web"), UserAgent: stringPointer("test-agent"),
			}
			store := &fakeAccountStore{accounts: map[string]*models.P115Account{a.ID: a}}
			service := newServiceWithDependencies(store, fakeCredentialCipher{})
			creator := &directoryCreatorStub{}
			creator.directory = &p115.Directory{ID: "34", Path: "/Cache"}
			service.directoryResolver = creator
			switch tc.name {
			case "source":
				a.Role = models.P115AccountRoleSource
			case "pending":
				a.Status = models.P115AccountStatusPending
			case "unverified":
				a.LastValidatedAt = nil
			case "stale":
				a.ConfigVersion++
			case "changed":
				creator.duringLookup = func() { a.ConfigVersion++ }
			case "failed":
				creator.err = p115.ErrProviderRateLimited
			}
			err := service.CreatePlaybackDirectory(context.Background(), tc.owner, a.ID, 7, "Cache")
			if !errors.Is(err, tc.want) || creator.calls != tc.calls {
				t.Fatalf("err=%v calls=%d", err, creator.calls)
			}
			if creator.calls > 0 && (creator.credential.AccountID != a.ID || creator.credential.Cookie != "cookie" || creator.query.RootID != "0" || creator.query.RelativePath != "Cache") {
				t.Error("unexpected directory input")
			}
			if a.TargetParentID != nil || a.TargetParentPath != nil || a.Enabled {
				t.Fatal("creation changed local account")
			}
		})
	}
}
