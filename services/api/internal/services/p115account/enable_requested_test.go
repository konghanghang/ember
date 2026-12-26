package p115account

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
)

func TestDisableExpiredCancelsIntent(t *testing.T) {
	for _, personal := range []bool{false, true} {
		s, mock := newAcquireStoreForTest(t)
		row := func(intent bool) *sqlmock.Rows {
			var owner any
			if personal {
				owner = "holder"
			}
			return sqlmock.NewRows([]string{"id", "status", "role", "enabled", "enable_requested", "owner_user_id"}).AddRow("account", "expired", "playback", false, intent, owner)
		}
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT .*p115_accounts.*FOR UPDATE`).WillReturnRows(row(true))
		mock.ExpectExec(`UPDATE "p115_accounts" SET .*config_version.*enable_requested.*enabled`).WithArgs(false, false, "account").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT .*p115_accounts`).WillReturnRows(row(false))
		mock.ExpectCommit()
		service := newServiceWithDependencies(s, fakeCredentialCipher{})
		if personal {
			result, err := service.SetPersonalEnabled(t.Context(), "holder", false)
			if err != nil || result.EnableRequested || result.Enabled {
				t.Fatalf("personal err=%v", err)
			}
		} else {
			_, err := s.SetEnabled(t.Context(), "account", false, nil)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRestoreCannotOverrideManualDisable(t *testing.T) {
	s, mock := newAcquireStoreForTest(t)
	now := time.Now()
	account := &models.P115Account{
		ID: "account", Role: models.P115AccountRolePlayback, Status: models.P115AccountStatusActive,
		EnableRequested: true, ConfigVersion: 1, LastValidatedAt: &now, ProviderUserID: stringPointer("provider"),
		CookieCiphertext: stringPointer("encrypted:cookie"), AppType: stringPointer("android"), UserAgent: stringPointer("ua"),
		TargetParentID: stringPointer("1"), TargetParentPath: stringPointer("/media"), MaxConcurrentStreams: intPointer(1),
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*p115_accounts.*FOR UPDATE`).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "status", "enable_requested", "config_version"}).AddRow("account", "playback", "active", false, 2))
	mock.ExpectRollback()
	_, err := newServiceWithDependencies(s, fakeCredentialCipher{}).restoreRequested(t.Context(), account)
	if !errors.Is(err, ErrRuntimeStateChanged) {
		t.Fatalf("got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalExpiredAccountRemembersIntentAndRechecksPlan(t *testing.T) {
	account := &models.P115Account{
		ID: "personal", OwnerUserID: stringPointer("member"), Role: models.P115AccountRolePlayback,
		Status: models.P115AccountStatusActive, ConfigVersion: 7, Enabled: true, EnableRequested: true,
		CookieCiphertext: stringPointer("encrypted:cookie"), AppType: stringPointer("android"), UserAgent: stringPointer("ua"),
		TargetParentID: stringPointer("1"), TargetParentPath: stringPointer("/media"), MaxConcurrentStreams: intPointer(1),
	}
	store := &fakeAccountStore{accounts: map[string]*models.P115Account{"personal": account}}
	service := newServiceWithDependencies(store, fakeCredentialCipher{})
	validator := &fakeCredentialValidator{err: p115integration.ErrCredentialRejected}
	service.validator = validator
	result, err := service.ValidatePersonalAccount(t.Context(), "member")
	if err != nil || result.Valid || result.Account.Enabled || !result.Account.EnableRequested || result.Account.ConfigVersion != account.ConfigVersion {
		t.Fatalf("凭证失效应保留启用意愿及版本: %v", err)
	}
	validator.err = nil
	validator.identity.ProviderUserID = "provider"
	store.personalEnableErr = ErrPersonalPlanPolicyUnavailable
	result, err = service.ValidatePersonalAccount(t.Context(), "member")
	if err != nil || !result.Valid || result.Account.Enabled || !result.Account.EnableRequested || account.Enabled {
		t.Fatalf("验证成功但套餐不可用时应保持待启用: %v", err)
	}
	store.personalEnableErr = nil
	result, err = service.ValidatePersonalAccount(t.Context(), "member")
	if err != nil || !result.Valid || !result.Account.Enabled || !result.Account.EnableRequested {
		t.Fatalf("个人账号配置完整后未恢复: %v", err)
	}
}

func TestSourceRoleConflictLeavesConfigurationPending(t *testing.T) {
	now := time.Now()
	account := &models.P115Account{
		ID: "source", Role: models.P115AccountRoleSource, EnableRequested: true, Status: models.P115AccountStatusActive,
		CookieCiphertext: stringPointer("encrypted:cookie"), AppType: stringPointer("android"), UserAgent: stringPointer("ua"),
		ProviderUserID: stringPointer("provider"), LastValidatedAt: &now,
	}
	store := &fakeAccountStore{accounts: map[string]*models.P115Account{"source": account}, enableErr: ErrRoleAlreadyEnabled}
	service := newServiceWithDependencies(store, fakeCredentialCipher{})
	service.validator = &sourceCheckValidator{}
	result, err := service.UpdateSourceLocation(t.Context(), "source", SourceLocationInput{EmbyPathPrefix: "/mnt/test", SourceRootID: "1"})
	if err != nil || result.Enabled || !result.EnableRequested || stringValue(result.SourceRootID) != "1" {
		t.Fatalf("源账号冲突应保留配置并等待启用: %v", err)
	}
}

type sourceCheckValidator struct {
	fakeCredentialValidator
	root    string
	failure error
}

func TestValidationRestoresOnlyRequestedAndConfigured(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		requested, configured, want bool
	}{
		{"expired", true, true, true}, {"manual", false, true, false}, {"unresolved", true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &models.P115Account{
				ID: "source", Role: models.P115AccountRoleSource, EnableRequested: tc.requested, Status: models.P115AccountStatusExpired,
				CookieCiphertext: stringPointer("encrypted:cookie"), AppType: stringPointer("android"), UserAgent: stringPointer("ua"),
				EmbyPathPrefix: stringPointer("/video"),
			}
			if tc.configured {
				account.SourceRootID = stringPointer("0")
			}
			service := newServiceWithDependencies(&fakeAccountStore{accounts: map[string]*models.P115Account{"source": account}}, fakeCredentialCipher{})
			service.validator = &fakeCredentialValidator{identity: p115integration.AccountIdentity{ProviderUserID: "owner"}}
			res, err := service.Validate(t.Context(), "source")
			if err != nil || res.Account.Enabled != tc.want || res.Account.EnableRequested != tc.requested {
				t.Fatalf("校验后启用状态错误: %v", err)
			}
		})
	}
}

func TestSourceLocationRejectedBeforeWrite(t *testing.T) {
	account := &models.P115Account{ID: "source", Role: models.P115AccountRoleSource, CookieCiphertext: stringPointer("encrypted:cookie"), AppType: stringPointer("android"), UserAgent: stringPointer("ua")}
	store := &fakeAccountStore{accounts: map[string]*models.P115Account{"source": account}}
	service := newServiceWithDependencies(store, fakeCredentialCipher{})
	service.validator = &sourceCheckValidator{failure: p115integration.ErrProviderUnavailable}
	_, err := service.UpdateSourceLocation(t.Context(), "source", SourceLocationInput{EmbyPathPrefix: "/mnt/test", SourceRootID: "1"})
	if !errors.Is(err, p115integration.ErrProviderUnavailable) || store.sourceLocationID != "" {
		t.Fatalf("未验证不得写入目录: %v", err)
	}
}

func (v *sourceCheckValidator) CheckDirectoryByID(_ context.Context, _ p115integration.Credential, id string) error {
	v.root = id
	return v.failure
}
