package user

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	dbpkg "github.com/konghang/ember/backend/internal/db"
	embytokenpkg "github.com/konghang/ember/backend/internal/services/embytoken"
	entitlementpkg "github.com/konghang/ember/backend/internal/services/entitlement"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
)

// TestAdminGroupOnlyEditDoesNotTouchEntitlements 确认管理员换组只保存所属分组，不重算期限或调用 Policy。
func TestAdminGroupOnlyEditDoesNotTouchEntitlements(t *testing.T) {
	for _, tc := range []struct {
		name  string
		group any
	}{{name: "explicit group", group: "DEFAULT"}, {name: "default fallback"}} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, cleanup := newUserSQLMockDB(t)
			defer cleanup()
			dbpkg.DB = database
			expiry := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
			target := "SYSTEM"
			mock.ExpectBegin()
			expectAdminGroupUserLock(mock, tc.group, expiry)
			mock.ExpectQuery(`SELECT .*plan_groups`).WithArgs(target, 1).
				WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow(target))
			mock.ExpectExec(regexp.QuoteMeta(`UPDATE "users" SET "plan_group"=$1,"updated_at"=$2 WHERE id = $3`)).
				WithArgs(target, sqlmock.AnyArg(), "admin_1").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			expectAdminGroupUserView(mock, target, expiry, "admin@example.com", false)
			service := &UserService{applyPolicy: func(context.Context, string, string) error {
				t.Fatal("administrator group edit must not synchronize Emby Policy")
				return nil
			}}

			view, err := service.UpdateUserByAdminWithContext(context.Background(), "admin_1", &AdminUpdateUserRequest{PlanGroup: &target}, "operator_1")

			if err != nil {
				t.Fatalf("UpdateUserByAdminWithContext(): %v", err)
			}
			if view.Role != "admin" || view.PlanGroup == nil || *view.PlanGroup != target || view.ExpiresAt == nil || !view.ExpiresAt.Equal(expiry) || view.IsActive || view.ResourceAccessGranted {
				t.Fatalf("administrator state changed unexpectedly: role=%s group=%v expiry=%v active=%t access=%t", view.Role, view.PlanGroup, view.ExpiresAt, view.IsActive, view.ResourceAccessGranted)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("sql expectations: %v", err)
			}
		})
	}
}

// TestAdminGroupEditWithProfileChanges 确认换组可合并资料编辑，并沿用显式状态赋值的登录撤销规则。
func TestAdminGroupEditWithProfileChanges(t *testing.T) {
	database, mock, cleanup := newUserSQLMockDB(t)
	defer cleanup()
	dbpkg.DB = database
	expiry := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
	target, email, active := "SYSTEM", "updated@example.com", true
	mock.ExpectBegin()
	expectAdminGroupUserLock(mock, "DEFAULT", expiry)
	mock.ExpectQuery(`SELECT .*plan_groups`).WithArgs(target, 1).
		WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow(target))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "users" SET "email"=$1,"is_active"=$2,"plan_group"=$3,"updated_at"=$4 WHERE id = $5`)).
		WithArgs(email, active, target, sqlmock.AnyArg(), "admin_1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	expectAdminGroupUserView(mock, target, expiry, email, active)
	revoked := 0
	service := &UserService{
		applyPolicy: func(context.Context, string, string) error {
			t.Fatal("administrator must not synchronize Policy")
			return nil
		},
		revokeUserTokens: func(_ context.Context, id string, reason embytokenpkg.RevokeReason, actor string) (int64, error) {
			if id != "admin_1" || reason != embytokenpkg.RevokeReasonSecurityRevoke || actor != "operator_1" {
				t.Fatalf("unexpected revoke context: %s %s %s", id, reason, actor)
			}
			revoked++
			return 1, nil
		},
	}

	view, err := service.UpdateUserByAdminWithContext(context.Background(), "admin_1", &AdminUpdateUserRequest{PlanGroup: &target, Email: &email, IsActive: &active}, "operator_1")

	if err != nil || view == nil || view.Email != email || !view.IsActive || view.ResourceAccessGranted || view.ExpiresAt == nil || !view.ExpiresAt.Equal(expiry) || revoked != 1 {
		t.Fatalf("profile update err=%v view=%+v revoke calls=%d", err, view, revoked)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestAdminGroupEditRejectsInvalidTargets 确认非法或不存在的分组在保存前整笔回滚。
func TestAdminGroupEditRejectsInvalidTargets(t *testing.T) {
	for _, tc := range []struct {
		group   string
		missing bool
		want    error
	}{{group: " ", want: paymentpkg.ErrPlanGroupInvalid}, {group: "MISSING", missing: true, want: paymentpkg.ErrPlanGroupNotFound}} {
		t.Run(tc.group, func(t *testing.T) {
			database, mock, cleanup := newUserSQLMockDB(t)
			defer cleanup()
			dbpkg.DB = database
			mock.ExpectBegin()
			expectAdminGroupUserLock(mock, "DEFAULT", time.Date(2099, 1, 2, 0, 0, 0, 0, time.UTC))
			if tc.missing {
				mock.ExpectQuery(`SELECT .*plan_groups`).WithArgs(tc.group, 1).WillReturnRows(sqlmock.NewRows([]string{"key"}))
			}
			mock.ExpectRollback()

			_, err := (&UserService{}).UpdateUserByAdminWithContext(context.Background(), "admin_1", &AdminUpdateUserRequest{PlanGroup: &tc.group}, "operator_1")

			if !errors.Is(err, tc.want) {
				t.Fatalf("error=%v, want %v", err, tc.want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestAdminGroupEditKeepsExpiryMutationsForbidden 确认管理员不能通过组合字段修改或清空期限。
func TestAdminGroupEditKeepsExpiryMutationsForbidden(t *testing.T) {
	target, deadline, days := "SYSTEM", "2099-02-03T04:05:06+08:00", 30
	for _, tc := range []struct {
		name string
		req  AdminUpdateUserRequest
	}{
		{name: "set expiry", req: AdminUpdateUserRequest{ExpiresAt: &deadline}},
		{name: "clear expiry", req: AdminUpdateUserRequest{ClearExpiresAt: true}},
		{name: "extend expiry", req: AdminUpdateUserRequest{ExtendDays: &days, OperationID: "fixture"}},
		{name: "group and expiry", req: AdminUpdateUserRequest{PlanGroup: &target, ExpiresAt: &deadline}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, cleanup := newUserSQLMockDB(t)
			defer cleanup()
			dbpkg.DB = database
			if tc.req.ExtendDays != nil {
				mock.ExpectQuery(`SELECT .*settings`).WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).AddRow("CRON_TIMEZONE", "Asia/Shanghai"))
			}
			mock.ExpectBegin()
			expectAdminGroupUserLock(mock, "DEFAULT", time.Date(2099, 1, 2, 0, 0, 0, 0, time.UTC))
			if tc.req.PlanGroup != nil {
				mock.ExpectQuery(`SELECT .*plan_groups`).WithArgs(target, 1).WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow(target))
			}
			mock.ExpectRollback()

			_, err := (&UserService{}).UpdateUserByAdminWithContext(context.Background(), "admin_1", &tc.req, "operator_1")

			if !errors.Is(err, ErrRequestInvalid) {
				t.Fatalf("error=%v, want ErrRequestInvalid", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestUserGroupEditStillUsesEntitlementTransfer 确认普通用户换组继续保留已持有目标组的冲突校验。
func TestUserGroupEditStillUsesEntitlementTransfer(t *testing.T) {
	database, mock, cleanup := newUserSQLMockDB(t)
	defer cleanup()
	dbpkg.DB = database
	target := "SYSTEM"
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*users.*FOR UPDATE`).WithArgs("user_1", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "plan_group"}).AddRow("user_1", "user", "DEFAULT"))
	for i := 0; i < 2; i++ {
		mock.ExpectQuery(`SELECT .*plan_groups`).WithArgs(target, 1).WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow(target))
	}
	mock.ExpectQuery(`SELECT .*user_entitlements`).WithArgs("user_1").WillReturnRows(sqlmock.NewRows([]string{"plan_group", "validity_type"}).AddRow("DEFAULT", "permanent").AddRow(target, "permanent"))
	mock.ExpectRollback()

	_, err := (&UserService{}).UpdateUserByAdminWithContext(context.Background(), "user_1", &AdminUpdateUserRequest{PlanGroup: &target}, "operator_1")

	if !errors.Is(err, entitlementpkg.ErrTransferTargetExists) {
		t.Fatalf("error=%v, want ErrTransferTargetExists", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// expectAdminGroupUserLock 返回带原有期限和关闭标记的管理员，并要求持有用户行锁。
func expectAdminGroupUserLock(mock sqlmock.Sqlmock, group any, expiry time.Time) {
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "users" WHERE id = $1 ORDER BY "users"."id" LIMIT $2 FOR UPDATE`)).
		WithArgs("admin_1", 1).WillReturnRows(sqlmock.NewRows([]string{
		"id", "username", "role", "email", "emby_id", "plan_group", "expires_at", "is_active", "resource_access_granted",
	}).AddRow("admin_1", "fixtureadmin", "admin", "admin@example.com", "emby_admin_1", group, expiry, false, false))
}

// expectAdminGroupUserView 模拟提交后现有详情读取，不引入额外数据存储依赖。
func expectAdminGroupUserView(mock sqlmock.Sqlmock, group string, expiry time.Time, email string, active bool) {
	mock.ExpectQuery(`SELECT .*plan_groups`).WithArgs(true, 1).
		WillReturnRows(sqlmock.NewRows([]string{"key", "is_default"}).AddRow("DEFAULT", true))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT users.*,`)).WillReturnRows(sqlmock.NewRows([]string{
		"id", "username", "role", "email", "emby_id", "plan_group", "expires_at", "is_active", "resource_access_granted",
	}).AddRow("admin_1", "fixtureadmin", "admin", email, "emby_admin_1", group, expiry, active, false))
}
