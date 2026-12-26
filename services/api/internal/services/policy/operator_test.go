package policy

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func TestOperatorRetryRechecksTargetAfterPolicyLock(t *testing.T) {
	store, mock, cleanup := newPolicySQLMockDB(t, 1)
	defer cleanup()
	locker := newOrderedPolicyLocker()
	svc := newTestSerializedPolicyService(store, nil, locker)
	actor := permission.WithOperator(context.Background(), "operator", "")
	mock.ExpectQuery(`SELECT .*users`).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "is_operator"}).AddRow("member", "user", true))
	// 排队期间目标已被任命，锁内读到的新身份必须在任何外部操作前生效。
	result := make(chan error, 1)
	go func() { result <- svc.ApplyEffectiveUserPolicy(actor, "member", "admin_user_policy_sync_retry") }()
	locker.releaseNext()
	if err := <-result; !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatalf("expected target protection after policy lock, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOperatorRetryRequiresFailedTask(t *testing.T) {
	store, mock, cleanup := newPolicySQLMockDB(t, 2)
	defer cleanup()
	service := newTestSerializedPolicyService(store, nil, nil)
	ctx := permission.WithOperator(context.Background(), "operator", "")
	mock.ExpectQuery(`SELECT .*users`).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "emby_id"}).AddRow("member", "user", "bound"))
	mock.ExpectQuery(`SELECT count.*emby_policy_sync_tasks.*batch_id IS NULL`).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	if err := service.RetryUserPolicySyncFailure(ctx, "member"); !errors.Is(err, ErrNoFailedPolicyTask) {
		t.Fatalf("expected missing failure, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOperatorRestoresManualAccessWithoutChangingEntitlements(t *testing.T) {
	store, mock, cleanup := newPolicySQLMockDB(t, 2)
	defer cleanup()
	svc := newTestSerializedPolicyService(store, nil, nil)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*users.*FOR UPDATE`).WithArgs("target", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "emby_access_disabled", "resource_access_granted"}).AddRow("target", "user", true, false))
	mock.ExpectExec(`UPDATE "users" SET "emby_access_disabled"=\$1,"updated_at"=\$2 WHERE id = \$3`).WithArgs(false, sqlmock.AnyArg(), "target").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	ctx := audit.Begin(context.Background(), "web", "UpdateAdminUserEmbyAccess", "users", "target")
	ctx = permission.WithOperator(ctx, "operator", "reviewed")
	if err := svc.UpdateUserEmbyAccessWithContext(ctx, "target", false, "operator"); err != nil {
		t.Fatal(err)
	}
	if entry := audit.Entry(ctx); entry.Reason != "reviewed" || !entry.BeforeData["value"] || entry.AfterData["value"] {
		t.Fatal("wrong state change audit")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOperatorEmbyAccessRequiresReasonAndOrdinaryTarget(t *testing.T) {
	store, mock, cleanup := newPolicySQLMockDB(t, 2)
	defer cleanup()
	service := newTestSerializedPolicyService(store, nil, nil)
	for _, disabled := range []bool{false, true} {
		ctx := permission.WithOperator(context.Background(), "operator", "  ")
		if err := service.UpdateUserEmbyAccessWithContext(ctx, "target", disabled, "operator"); !errors.Is(err, permission.ErrReasonRequired) {
			t.Fatalf("reason: %v", err)
		}
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT .*users.*FOR UPDATE`).WithArgs("target", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "is_operator"}).AddRow("target", "user", true))
		mock.ExpectRollback()
		ctx = permission.WithOperator(context.Background(), "operator", "appeal")
		if err := service.UpdateUserEmbyAccessWithContext(ctx, "target", disabled, "operator"); !errors.Is(err, permission.ErrProtectedTarget) {
			t.Fatalf("protection: %v", err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
