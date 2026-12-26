package p115account

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/security/secretbox"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestBindingCandidateIsolation(t *testing.T) {
	old := &models.P115Account{ID: "a", Role: models.P115AccountRolePlayback, OwnerUserID: stringPointer("owner"), ProviderUserID: stringPointer("123456"), ConfigVersion: 17, Enabled: true, CookieCiphertext: stringPointer("old")}
	cipher, err := secretbox.NewDerived("fixture", credentialEncryptionPurpose)
	if err != nil {
		t.Fatal(err)
	}
	s := newServiceWithDependencies(&fakeAccountStore{accounts: map[string]*models.P115Account{"a": old}}, cipher)
	v := &fakeCredentialValidator{identity: p115.AccountIdentity{ProviderUserID: "456789"}}
	s.validator = v
	in := CreateAccountInput{Cookie: "UID=456789_F1_1700000001; CID=fixture"}
	for _, owner := range []string{"", "other"} {
		if _, err = s.PrepareBinding(t.Context(), owner, "a", in); !errors.Is(err, ErrAccountNotFound) {
			t.Fatal(err)
		}
	}
	if _, err = s.PrepareBinding(t.Context(), "owner", "", in); !errors.Is(err, ErrPersonalAccountAlreadyExists) {
		t.Fatal(err)
	}
	if v.credential.Cookie != "" {
		t.Fatal("validated before scope check")
	}
	v.err = p115.ErrCredentialRejected
	if _, err = s.PrepareBinding(t.Context(), "owner", "a", in); err == nil {
		t.Fatal("invalid credential accepted")
	}
	v.err = nil
	c, err := s.PrepareBinding(t.Context(), "owner", "a", in)
	if err != nil || !c.Different || c.Previous != "****3456" || c.Next != "****6789" || c.ConfigVersion != 17 || v.credential.UserAgent != personalProviderUserAgent {
		t.Fatalf("identity %v", err)
	}
	raw, err := json.Marshal(c)
	if err != nil || strings.Contains(string(raw), "UID=") || !old.Enabled || *old.CookieCiphertext != "old" {
		t.Fatal("candidate leaked or overwrote existing credentials")
	}
	if err = s.RevalidateBinding(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	v.identity.ProviderUserID = "123456"
	if err = s.RevalidateBinding(t.Context(), c); !errors.Is(err, ErrCredentialChanged) {
		t.Fatalf("changed identity accepted: %v", err)
	}
	v.err = p115.ErrCredentialRejected
	if err = s.RevalidateBinding(t.Context(), c); !errors.Is(err, p115.ErrCredentialRejected) {
		t.Fatalf("expired cookie accepted: %v", err)
	}
	v.err = nil
	v.identity.ProviderUserID = "456789"
	old.ProviderUserID = stringPointer("456789")
	c, err = s.PrepareBinding(t.Context(), "owner", "a", in)
	if err != nil || c.Different {
		t.Fatal("same identity not recognized")
	}
}

type bindingValidator struct {
	fakeCredentialValidator
	checked  string
	checkErr error
}

// CheckDirectoryByID 记录是否访问了待核实的源目录。
func (v *bindingValidator) CheckDirectoryByID(_ context.Context, _ p115.Credential, id string) error {
	v.checked = id
	return v.checkErr
}

func TestBindingDirectoryRevalidation(t *testing.T) {
	v := &bindingValidator{}
	r := &fakeDirectoryResolver{directory: &p115.Directory{ID: "22", Path: "/parent/media"}}
	s := &Service{validator: v, directoryResolver: r}
	c := BindingCandidate{Role: models.P115AccountRolePlayback, Different: true, TargetParentPath: "/parent/media"}
	cred := p115.Credential{Cookie: "fixture"}
	if id := s.bindingDirectory(t.Context(), c, cred); id == nil || *id != "22" || r.query.RelativePath != "/parent/media" || r.credential.Cookie != cred.Cookie {
		t.Fatal("playback directory not re-resolved")
	}
	r.err = p115.ErrProviderUnavailable
	if s.bindingDirectory(t.Context(), c, cred) != nil {
		t.Fatal("retained failed directory")
	}
	c = BindingCandidate{Role: models.P115AccountRoleSource, Different: true, SourceRootID: "77"}
	if s.bindingDirectory(t.Context(), c, cred) != nil || v.checked != "" {
		t.Fatal("source root reused")
	}
	c.Different = false
	if id := s.bindingDirectory(t.Context(), c, cred); id == nil || *id != "77" || v.checked != "77" {
		t.Fatal("source root not checked")
	}
	v.checkErr = p115.ErrProviderUnavailable
	if s.bindingDirectory(t.Context(), c, cred) != nil {
		t.Fatal("source root retained")
	}
}

// 使用独立连接验证实际事务的提交顺序和条件。
func bindingStoreFixture(t *testing.T) (*Service, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: raw}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	s := newServiceWithDependencies(&gormAccountStore{db: database}, fakeCredentialCipher{})
	return s, mock
}

func TestCommitBindingRejectsStaleAccount(t *testing.T) {
	s, mock := bindingStoreFixture(t)
	c := BindingCandidate{AccountID: "a", ConfigVersion: 1, Role: models.P115AccountRolePlayback, ProviderUserID: "123456", OldProviderUserID: "123456", CookieCiphertext: "encrypted:fixture", AppType: "android", UserAgent: "ua"}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*FROM "p115_accounts".*FOR UPDATE`).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "config_version", "provider_user_id"}).AddRow("a", "playback", 2, "123456"))
	mock.ExpectRollback()
	if _, err := s.CommitBinding(t.Context(), c); !errors.Is(err, ErrCredentialChanged) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCommitBindingRetainsIntentOnRestoreFailure(t *testing.T) {
	for name, cause := range map[string]error{"store": errors.New("fixture unavailable"), "revoked": gorm.ErrRecordNotFound, "version": ErrRuntimeStateChanged} {
		t.Run(name, func(t *testing.T) {
			s, mock := bindingStoreFixture(t)
			v := &bindingValidator{}
			v.identity.ProviderUserID = "111122"
			s.validator = v
			c, err := s.PrepareBinding(t.Context(), "", "", CreateAccountInput{Role: models.P115AccountRoleSource, Alias: "source", Cookie: "UID=111122_A1_1700000000", UserAgent: "ua", EmbyPathPrefix: "/storage", SourceRootID: "77"})
			if err != nil {
				t.Fatal(err)
			}
			mock.ExpectBegin()
			mock.ExpectExec(`INSERT INTO "p115_accounts"`).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT .*FROM "p115_accounts".*FOR UPDATE`).WillReturnError(cause)
			mock.ExpectRollback()
			got, err := s.CommitBinding(t.Context(), c)
			if errors.Is(cause, gorm.ErrRecordNotFound) || errors.Is(cause, ErrRuntimeStateChanged) {
				if got != nil || !errors.Is(err, ErrRuntimeStateChanged) {
					t.Fatalf("stale account should fail, err=%v", err)
				}
			} else if err != nil || got == nil || got.Enabled || !got.EnableRequested || got.LastSucceededAt == nil || got.LastValidatedAt == nil || v.checked != "77" {
				t.Fatalf("expected saved disabled binding, err=%v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// 异号替换时目录不可用，旧 ID 必须清空，路径、容量和主动停用意愿仍在。
func TestCommitBindingSwapKeepsConfiguration(t *testing.T) {
	s, mock := bindingStoreFixture(t)
	s.directoryResolver = &fakeDirectoryResolver{err: p115.ErrProviderUnavailable}
	c := BindingCandidate{AccountID: "a", OwnerID: "u", ConfigVersion: 1, Role: models.P115AccountRolePlayback, Different: true, ProviderUserID: "555555", OldProviderUserID: "123456", CookieCiphertext: "encrypted:fixture", AppType: "android", UserAgent: "ua", TargetParentPath: "/original"}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*FROM "p115_accounts".*FOR UPDATE`).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "owner_user_id", "config_version", "cookie_ciphertext", "target_parent_id", "target_parent_path", "max_concurrent_streams", "enable_requested"}).AddRow("a", "playback", "u", 1, "encrypted:UID=123456_A1_1700000000", "11", "/original", 3, false))
	mock.ExpectExec(`UPDATE "p115_accounts".*"target_parent_id"=.*WHERE`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	got, err := s.CommitBinding(t.Context(), c)
	if err != nil || got.Enabled || got.EnableRequested || got.TargetParentID != nil || stringValue(got.TargetParentPath) != "/original" || got.MaxConcurrentStreams == nil || *got.MaxConcurrentStreams != 3 || got.ConfigVersion != 2 {
		t.Fatalf("incorrect saved configuration: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
