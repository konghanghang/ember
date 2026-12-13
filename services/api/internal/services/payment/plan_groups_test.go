package payment

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestUpdatePlanGroupSwitchesDefaultWithoutExpiringSnapshotOrders(t *testing.T) {
	origBegin := beginPlanGroupTx
	origCommit := commitPlanGroupTx
	origRollback := rollbackPlanGroupTx
	origGetByKeyForUpdate := paymentGetPlanGroupByKeyForUpdate
	origSave := paymentSavePlanGroup
	origUnsetOthers := paymentUnsetOtherPlanGroupDefaults
	origSetDefault := paymentSetPlanGroupDefault
	origExpireFollowing := paymentExpirePendingPaymentsForUsersFollowingDefault
	defer func() {
		beginPlanGroupTx = origBegin
		commitPlanGroupTx = origCommit
		rollbackPlanGroupTx = origRollback
		paymentGetPlanGroupByKeyForUpdate = origGetByKeyForUpdate
		paymentSavePlanGroup = origSave
		paymentUnsetOtherPlanGroupDefaults = origUnsetOthers
		paymentSetPlanGroupDefault = origSetDefault
		paymentExpirePendingPaymentsForUsersFollowingDefault = origExpireFollowing
	}()

	beginPlanGroupTx = func() (*gorm.DB, error) { return nil, nil }
	commitPlanGroupTx = func(tx *gorm.DB) error { return nil }
	rollbackPlanGroupTx = func(tx *gorm.DB) {}
	paymentGetPlanGroupByKeyForUpdate = func(tx *gorm.DB, key string) (*models.PlanGroup, error) {
		return &models.PlanGroup{Key: "VIP_B", Name: "VIP B", IsDefault: false}, nil
	}

	saved := false
	unsetOthersCalled := 0
	setDefaultCalled := 0
	expireCalled := 0

	paymentSavePlanGroup = func(tx *gorm.DB, group *models.PlanGroup) error {
		saved = true
		if group.Name != "升级组" {
			t.Fatalf("expected group name to be updated, got %q", group.Name)
		}
		return nil
	}
	paymentUnsetOtherPlanGroupDefaults = func(tx *gorm.DB, key string) error {
		unsetOthersCalled++
		if key != "VIP_B" {
			t.Fatalf("expected key VIP_B, got %s", key)
		}
		return nil
	}
	paymentSetPlanGroupDefault = func(tx *gorm.DB, key string, isDefault bool) error {
		setDefaultCalled++
		if key != "VIP_B" || !isDefault {
			t.Fatalf("unexpected default update: key=%s isDefault=%t", key, isDefault)
		}
		return nil
	}
	paymentExpirePendingPaymentsForUsersFollowingDefault = func(tx *gorm.DB) (int64, error) {
		expireCalled++
		return 2, nil
	}

	service := &PaymentService{}
	name := "升级组"
	isDefault := true
	updated, err := service.UpdatePlanGroup(context.Background(), "vip_b", &UpdatePlanGroupRequest{
		Name:      &name,
		IsDefault: &isDefault,
	})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if !saved {
		t.Fatalf("expected group to be saved")
	}
	if unsetOthersCalled != 1 || setDefaultCalled != 1 {
		t.Fatalf("expected default switch updates once, got unset=%d set=%d", unsetOthersCalled, setDefaultCalled)
	}
	if expireCalled != 0 {
		t.Fatalf("default group changes must not expire snapshot orders, got %d", expireCalled)
	}
	if updated == nil || !updated.IsDefault {
		t.Fatalf("expected updated group to be default")
	}
}

func TestDeletePlanGroupRejectsReferencedGroup(t *testing.T) {
	origBegin := beginPlanGroupTx
	origCommit := commitPlanGroupTx
	origRollback := rollbackPlanGroupTx
	origGetByKeyForUpdate := paymentGetPlanGroupByKeyForUpdate
	origCountPlans := paymentCountPlansByGroup
	origCountUsers := paymentCountUsersByGroup
	origCountRedemptionCodes := paymentCountRedemptionCodesByRegistrationPlanGroup
	origDelete := paymentDeletePlanGroup
	defer func() {
		beginPlanGroupTx = origBegin
		commitPlanGroupTx = origCommit
		rollbackPlanGroupTx = origRollback
		paymentGetPlanGroupByKeyForUpdate = origGetByKeyForUpdate
		paymentCountPlansByGroup = origCountPlans
		paymentCountUsersByGroup = origCountUsers
		paymentCountRedemptionCodesByRegistrationPlanGroup = origCountRedemptionCodes
		paymentDeletePlanGroup = origDelete
	}()

	beginPlanGroupTx = func() (*gorm.DB, error) { return nil, nil }
	commitPlanGroupTx = func(tx *gorm.DB) error { return nil }
	rollbackPlanGroupTx = func(tx *gorm.DB) {}
	paymentGetPlanGroupByKeyForUpdate = func(tx *gorm.DB, key string) (*models.PlanGroup, error) {
		return &models.PlanGroup{Key: "VIP_B", Name: "VIP B", IsDefault: false}, nil
	}
	paymentCountPlansByGroup = func(tx *gorm.DB, key string) (int64, error) {
		return 1, nil
	}
	paymentCountUsersByGroup = func(tx *gorm.DB, key string) (int64, error) {
		return 0, nil
	}
	paymentCountRedemptionCodesByRegistrationPlanGroup = func(tx *gorm.DB, key string) (int64, error) {
		return 0, nil
	}

	deleteCalled := false
	paymentDeletePlanGroup = func(tx *gorm.DB, key string) error {
		deleteCalled = true
		return nil
	}

	service := &PaymentService{}
	err := service.DeletePlanGroup("vip_b")
	if !errors.Is(err, ErrPlanGroupDeleteBlocked) {
		t.Fatalf("expected ErrPlanGroupDeleteBlocked, got %v", err)
	}
	if deleteCalled {
		t.Fatalf("expected referenced group delete to stop before delete call")
	}
}

func TestDeletePlanGroupRejectsRedemptionCodeReference(t *testing.T) {
	origBegin := beginPlanGroupTx
	origCommit := commitPlanGroupTx
	origRollback := rollbackPlanGroupTx
	origGetByKeyForUpdate := paymentGetPlanGroupByKeyForUpdate
	origCountPlans := paymentCountPlansByGroup
	origCountUsers := paymentCountUsersByGroup
	origCountRedemptionCodes := paymentCountRedemptionCodesByRegistrationPlanGroup
	origDelete := paymentDeletePlanGroup
	defer func() {
		beginPlanGroupTx = origBegin
		commitPlanGroupTx = origCommit
		rollbackPlanGroupTx = origRollback
		paymentGetPlanGroupByKeyForUpdate = origGetByKeyForUpdate
		paymentCountPlansByGroup = origCountPlans
		paymentCountUsersByGroup = origCountUsers
		paymentCountRedemptionCodesByRegistrationPlanGroup = origCountRedemptionCodes
		paymentDeletePlanGroup = origDelete
	}()

	beginPlanGroupTx = func() (*gorm.DB, error) { return nil, nil }
	commitPlanGroupTx = func(tx *gorm.DB) error { return nil }
	rollbackPlanGroupTx = func(tx *gorm.DB) {}
	paymentGetPlanGroupByKeyForUpdate = func(tx *gorm.DB, key string) (*models.PlanGroup, error) {
		return &models.PlanGroup{Key: "VIP_B", Name: "VIP B", IsDefault: false}, nil
	}
	paymentCountPlansByGroup = func(tx *gorm.DB, key string) (int64, error) {
		return 0, nil
	}
	paymentCountUsersByGroup = func(tx *gorm.DB, key string) (int64, error) {
		return 0, nil
	}
	paymentCountRedemptionCodesByRegistrationPlanGroup = func(tx *gorm.DB, key string) (int64, error) {
		return 1, nil
	}

	deleteCalled := false
	paymentDeletePlanGroup = func(tx *gorm.DB, key string) error {
		deleteCalled = true
		return nil
	}

	service := &PaymentService{}
	err := service.DeletePlanGroup("vip_b")
	if !errors.Is(err, ErrPlanGroupDeleteBlocked) {
		t.Fatalf("expected ErrPlanGroupDeleteBlocked, got %v", err)
	}
	if deleteCalled {
		t.Fatalf("expected redemption-code-referenced group delete to stop before delete call")
	}
}

func TestPlanGroupManagedPolicyTaskQueryExcludesAdminsAndProtectionFailures(t *testing.T) {
	database, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  "host=127.0.0.1 user=test dbname=test sslmode=disable",
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
	})
	if err != nil {
		t.Fatalf("open dry-run database: %v", err)
	}

	var count int64
	stmt := planGroupManagedPolicyTaskQuery(database, "VIP_A").
		Where("tasks.status = ?", "failed").
		Count(&count).Statement
	sql := strings.Join(strings.Fields(stmt.SQL.String()), " ")

	assertSQLContains(t, sql, "JOIN users ON users.id = tasks.user_id")
	assertSQLContains(t, sql, "tasks.plan_group_key =")
	assertSQLContains(t, sql, "users.role =")
	assertSQLContains(t, sql, "NOT (tasks.status =")
	assertSQLContains(t, sql, "COALESCE(tasks.last_error, '') LIKE")
	if len(stmt.Vars) != 5 || stmt.Vars[0] != "VIP_A" || stmt.Vars[1] != "user" || stmt.Vars[2] != "failed" || stmt.Vars[4] != "failed" {
		t.Fatalf("unexpected query vars: %+v", stmt.Vars)
	}
	pattern, ok := stmt.Vars[3].(string)
	if !ok || !strings.Contains(pattern, "There must be at least one user in the system with administrative access") {
		t.Fatalf("expected admin protection pattern, got %+v", stmt.Vars[3])
	}
}

func TestPlanGroupManagedUsersQueryUsesEffectivePlanGroupAndBoundUsers(t *testing.T) {
	database, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  "host=127.0.0.1 user=test dbname=test sslmode=disable",
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
	})
	if err != nil {
		t.Fatalf("open dry-run database: %v", err)
	}

	var count int64
	stmt := planGroupManagedUsersQuery(database, "VIP_A").
		Where(`users."applied_media_library_template_version" < COALESCE(explicit_pg.media_library_template_version, default_pg.media_library_template_version)`).
		Count(&count).Statement
	sql := strings.Join(strings.Fields(stmt.SQL.String()), " ")

	assertSQLContains(t, sql, `LEFT JOIN plan_groups explicit_pg ON explicit_pg.key = users."plan_group"`)
	assertSQLContains(t, sql, `LEFT JOIN plan_groups default_pg ON default_pg."is_default" =`)
	assertSQLContains(t, sql, `COALESCE(users."emby_id", '') <> ''`)
	assertSQLContains(t, sql, `COALESCE(users."plan_group", default_pg.key) =`)
	assertSQLContains(t, sql, `users."applied_media_library_template_version" < COALESCE(explicit_pg.media_library_template_version, default_pg.media_library_template_version)`)
	if len(stmt.Vars) != 3 || stmt.Vars[0] != true || stmt.Vars[1] != "user" || stmt.Vars[2] != "VIP_A" {
		t.Fatalf("unexpected query vars: %+v", stmt.Vars)
	}
}

func TestBuildPlansWithGroupNameSelectIncludesDisplayJoin(t *testing.T) {
	database, err := gorm.Open(postgres.New(postgres.Config{
		DSN:                  "host=127.0.0.1 user=test dbname=test sslmode=disable",
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
	})
	if err != nil {
		t.Fatalf("open dry-run database: %v", err)
	}

	var plans []PlanView
	stmt := buildPlansWithGroupNameSelect(database.Model(&models.Plan{})).
		Where(`plans."is_active" = ?`, true).
		Find(&plans).Statement
	sql := strings.Join(strings.Fields(stmt.SQL.String()), " ")

	assertSQLContains(t, sql, `plans.*, plan_groups.name AS "planGroupName"`)
	assertSQLContains(t, sql, `LEFT JOIN plan_groups ON plan_groups.key = plans."plan_group"`)
	assertSQLContains(t, sql, `plans."is_active" =`)
	if len(stmt.Vars) != 1 || stmt.Vars[0] != true {
		t.Fatalf("expected active filter var, got %+v", stmt.Vars)
	}
}

func TestBuildPlanGroupViewKeepsPersistentFields(t *testing.T) {
	group := models.PlanGroup{
		Key:                               "VIP_A",
		Name:                              "VIP A",
		IsDefault:                         true,
		SubscriptionAutoApproveDailyLimit: 2,
	}

	view := buildPlanGroupView(group)
	if view.Key != "VIP_A" || view.Name != "VIP A" || !view.IsDefault {
		t.Fatalf("expected plan group fields to be preserved, got %+v", view)
	}
	if view.SubscriptionAutoApproveDailyLimit != 2 {
		t.Fatalf("expected auto-approve limit to be preserved, got %+v", view)
	}
	if view.PlanCount != 0 || view.UserCount != 0 || view.PolicySyncStatus != "" {
		t.Fatalf("expected aggregate fields to start empty, got %+v", view)
	}
}

func TestCreatePlanGroupRejectsNegativeAutoApproveLimit(t *testing.T) {
	service := &PaymentService{}
	_, err := service.CreatePlanGroup(context.Background(), &CreatePlanGroupRequest{
		Key:                               "VIP_A",
		Name:                              "VIP A",
		SubscriptionAutoApproveDailyLimit: -1,
	})
	if !errors.Is(err, ErrPlanGroupSubscriptionAutoApproveDailyLimitInvalid) {
		t.Fatalf("expected ErrPlanGroupSubscriptionAutoApproveDailyLimitInvalid, got %v", err)
	}
}

func TestCreatePlanGroupRejectsInvalidP115Policy(t *testing.T) {
	tests := []struct {
		name string
		req  CreatePlanGroupRequest
		err  error
	}{
		{name: "mode", req: CreatePlanGroupRequest{Key: "VIP_A", Name: "VIP A", P115PlaybackMode: strPtr("shared")}, err: ErrPlanGroupP115PlaybackModeInvalid},
		{name: "hourly zero", req: CreatePlanGroupRequest{Key: "VIP_A", Name: "VIP A", P115PlaybackMode: strPtr("personal"), P115TransferHourlyLimit: planGroupIntPtr(0), P115TransferDailyLimit: planGroupIntPtr(10)}, err: ErrPlanGroupP115TransferHourlyLimitInvalid},
		{name: "hourly high", req: CreatePlanGroupRequest{Key: "VIP_A", Name: "VIP A", P115PlaybackMode: strPtr("personal"), P115TransferHourlyLimit: planGroupIntPtr(101), P115TransferDailyLimit: planGroupIntPtr(10)}, err: ErrPlanGroupP115TransferHourlyLimitInvalid},
		{name: "daily zero", req: CreatePlanGroupRequest{Key: "VIP_A", Name: "VIP A", P115PlaybackMode: strPtr("personal"), P115TransferHourlyLimit: planGroupIntPtr(5), P115TransferDailyLimit: planGroupIntPtr(0)}, err: ErrPlanGroupP115TransferDailyLimitInvalid},
		{name: "daily high", req: CreatePlanGroupRequest{Key: "VIP_A", Name: "VIP A", P115PlaybackMode: strPtr("personal"), P115TransferHourlyLimit: planGroupIntPtr(5), P115TransferDailyLimit: planGroupIntPtr(1001)}, err: ErrPlanGroupP115TransferDailyLimitInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &PaymentService{}
			_, err := service.CreatePlanGroup(context.Background(), &tt.req)
			if !errors.Is(err, tt.err) {
				t.Fatalf("CreatePlanGroup() error = %v, want %v", err, tt.err)
			}
		})
	}
}

func TestUpdatePlanGroupRejectsInvalidP115PolicyBeforeOpeningTransaction(t *testing.T) {
	service := &PaymentService{}
	tests := []struct {
		name string
		req  UpdatePlanGroupRequest
		err  error
	}{
		{name: "mode", req: UpdatePlanGroupRequest{P115PlaybackMode: strPtr("shared")}, err: ErrPlanGroupP115PlaybackModeInvalid},
		{name: "hourly", req: UpdatePlanGroupRequest{P115TransferHourlyLimit: planGroupIntPtr(0)}, err: ErrPlanGroupP115TransferHourlyLimitInvalid},
		{name: "daily", req: UpdatePlanGroupRequest{P115TransferDailyLimit: planGroupIntPtr(1001)}, err: ErrPlanGroupP115TransferDailyLimitInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := service.UpdatePlanGroup(context.Background(), "VIP_A", &tt.req)
			if !errors.Is(err, tt.err) {
				t.Fatalf("UpdatePlanGroup() error = %v, want %v", err, tt.err)
			}
		})
	}
}

func planGroupIntPtr(value int) *int {
	return &value
}

func TestBuildPlanGroupViewKeepsP115Policy(t *testing.T) {
	group := models.PlanGroup{
		Key:                     "VIP_A",
		Name:                    "VIP A",
		P115PlaybackMode:        models.P115PlaybackModeSystem,
		P115TransferHourlyLimit: 7,
		P115TransferDailyLimit:  3,
	}

	view := buildPlanGroupView(group)
	if view.P115PlaybackMode != models.P115PlaybackModeSystem || view.P115TransferHourlyLimit != 7 || view.P115TransferDailyLimit != 3 {
		t.Fatalf("buildPlanGroupView() lost P115 policy: %+v", view)
	}
}

func TestUpdatePlanGroupRejectsNegativeAutoApproveLimit(t *testing.T) {
	origBegin := beginPlanGroupTx
	origCommit := commitPlanGroupTx
	origRollback := rollbackPlanGroupTx
	origGetByKeyForUpdate := paymentGetPlanGroupByKeyForUpdate
	defer func() {
		beginPlanGroupTx = origBegin
		commitPlanGroupTx = origCommit
		rollbackPlanGroupTx = origRollback
		paymentGetPlanGroupByKeyForUpdate = origGetByKeyForUpdate
	}()

	beginPlanGroupTx = func() (*gorm.DB, error) { return nil, nil }
	commitPlanGroupTx = func(tx *gorm.DB) error { return nil }
	rollbackPlanGroupTx = func(tx *gorm.DB) {}
	paymentGetPlanGroupByKeyForUpdate = func(tx *gorm.DB, key string) (*models.PlanGroup, error) {
		return &models.PlanGroup{Key: "VIP_A", Name: "VIP A"}, nil
	}

	service := &PaymentService{}
	limit := -1
	_, err := service.UpdatePlanGroup(context.Background(), "VIP_A", &UpdatePlanGroupRequest{
		SubscriptionAutoApproveDailyLimit: &limit,
	})
	if !errors.Is(err, ErrPlanGroupSubscriptionAutoApproveDailyLimitInvalid) {
		t.Fatalf("expected ErrPlanGroupSubscriptionAutoApproveDailyLimitInvalid, got %v", err)
	}
}

func TestResolveEffectivePlanGroupKeyReturnsExplicitKeyWhenDBUnavailable(t *testing.T) {
	explicit := " vip-b "

	got, err := ResolveEffectivePlanGroupKey(nil, &explicit)
	if err != nil {
		t.Fatalf("ResolveEffectivePlanGroupKey() error = %v", err)
	}
	if got != "VIP-B" {
		t.Fatalf("ResolveEffectivePlanGroupKey() = %q, want VIP-B", got)
	}
}

func TestResolveEffectivePlanGroupKeyRejectsInvalidExplicitKeyBeforeDB(t *testing.T) {
	explicit := "vip b"

	_, err := ResolveEffectivePlanGroupKey(nil, &explicit)
	if !errors.Is(err, ErrPlanGroupInvalid) {
		t.Fatalf("expected ErrPlanGroupInvalid, got %v", err)
	}
}

func assertSQLContains(t *testing.T, sql string, fragment string) {
	t.Helper()
	if !strings.Contains(sql, fragment) {
		t.Fatalf("expected SQL to contain %q, got %s", fragment, sql)
	}
}

func stubBindableP115PlaybackAccounts(t *testing.T, bindable ...string) *int {
	t.Helper()
	orig := paymentCountBindableP115PlaybackAccount
	t.Cleanup(func() { paymentCountBindableP115PlaybackAccount = orig })
	calls := 0
	paymentCountBindableP115PlaybackAccount = func(_ *gorm.DB, accountID string) (int64, error) {
		calls++
		for _, id := range bindable {
			if id == accountID {
				return 1, nil
			}
		}
		return 0, nil
	}
	return &calls
}

func TestResolveP115PlaybackBinding(t *testing.T) {
	strPtr := func(value string) *string { return &value }
	tests := []struct {
		name      string
		mode      models.P115PlaybackMode
		current   *string
		requested *string
		want      string
		wantErr   error
		wantCheck int
		unbound   bool
	}{
		{name: "personal clears binding", mode: models.P115PlaybackModePersonal, current: strPtr("acc-a"), requested: strPtr("acc-b")},
		{name: "system without account", mode: models.P115PlaybackModeSystem, wantErr: ErrPlanGroupP115PlaybackAccountRequired},
		{name: "system with blank account", mode: models.P115PlaybackModeSystem, current: strPtr("acc-a"), requested: strPtr("  "), wantErr: ErrPlanGroupP115PlaybackAccountRequired},
		{name: "legacy unbound system stays unbound", mode: models.P115PlaybackModeSystem, unbound: true},
		{name: "legacy unbound system can be bound", mode: models.P115PlaybackModeSystem, unbound: true, requested: strPtr("acc-a"), want: "acc-a", wantCheck: 1},
		{name: "new binding is validated", mode: models.P115PlaybackModeSystem, requested: strPtr(" acc-a "), want: "acc-a", wantCheck: 1},
		{name: "rebinding to unusable account", mode: models.P115PlaybackModeSystem, current: strPtr("acc-a"), requested: strPtr("acc-off"), wantErr: ErrPlanGroupP115PlaybackAccountInvalid, wantCheck: 1},
		{name: "unchanged binding skips validation", mode: models.P115PlaybackModeSystem, current: strPtr("acc-off"), requested: strPtr("acc-off"), want: "acc-off"},
		{name: "mode-only update keeps binding", mode: models.P115PlaybackModeSystem, current: strPtr("acc-off"), want: "acc-off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := stubBindableP115PlaybackAccounts(t, "acc-a", "acc-b")
			got, err := resolveP115PlaybackBinding(nil, tt.mode, tt.current, tt.requested, tt.unbound)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if (got == nil) != (tt.want == "") || (got != nil && *got != tt.want) {
				t.Fatalf("binding = %v, want %q", got, tt.want)
			}
			if *calls != tt.wantCheck {
				t.Fatalf("account validation calls = %d, want %d", *calls, tt.wantCheck)
			}
		})
	}
}

// 绑定的账号被停用后，只改其他字段仍可保存；切回个人账号时清空绑定。
func TestUpdatePlanGroupKeepsOrClearsP115Binding(t *testing.T) {
	origBegin, origCommit, origRollback := beginPlanGroupTx, commitPlanGroupTx, rollbackPlanGroupTx
	origGet, origSave, origAliases := paymentGetPlanGroupByKeyForUpdate, paymentSavePlanGroup, paymentLoadP115PlaybackAccountAliases
	defer func() {
		beginPlanGroupTx, commitPlanGroupTx, rollbackPlanGroupTx = origBegin, origCommit, origRollback
		paymentGetPlanGroupByKeyForUpdate, paymentSavePlanGroup, paymentLoadP115PlaybackAccountAliases = origGet, origSave, origAliases
	}()
	beginPlanGroupTx = func() (*gorm.DB, error) { return nil, nil }
	commitPlanGroupTx = func(*gorm.DB) error { return nil }
	rollbackPlanGroupTx = func(*gorm.DB) {}
	bound := "acc-off"
	paymentGetPlanGroupByKeyForUpdate = func(*gorm.DB, string) (*models.PlanGroup, error) {
		return &models.PlanGroup{Key: "VIP_A", Name: "VIP A", P115PlaybackMode: models.P115PlaybackModeSystem,
			P115PlaybackAccountID: &bound, P115TransferHourlyLimit: 5, P115TransferDailyLimit: 10}, nil
	}
	var saved models.PlanGroup
	paymentSavePlanGroup = func(_ *gorm.DB, group *models.PlanGroup) error {
		saved = *group
		return nil
	}
	paymentLoadP115PlaybackAccountAliases = func(*gorm.DB, []string) (map[string]string, error) {
		return map[string]string{"acc-off": "停用的账号"}, nil
	}
	calls := stubBindableP115PlaybackAccounts(t)
	service := &PaymentService{}

	name, system := "改名", "system"
	view, err := service.UpdatePlanGroup(context.Background(), "VIP_A", &UpdatePlanGroupRequest{Name: &name, P115PlaybackMode: &system, P115PlaybackAccountID: &bound})
	if err != nil {
		t.Fatalf("update with unchanged disabled binding: %v", err)
	}
	if *calls != 0 || saved.Name != "改名" || saved.P115PlaybackAccountID == nil || *saved.P115PlaybackAccountID != "acc-off" ||
		view.P115PlaybackAccountAlias != "停用的账号" {
		t.Fatalf("calls=%d saved=%+v view=%+v", *calls, saved, view)
	}

	onlyName := "只改名"
	if _, err := service.UpdatePlanGroup(context.Background(), "VIP_A", &UpdatePlanGroupRequest{Name: &onlyName}); err != nil {
		t.Fatalf("update without p115 fields: %v", err)
	}
	if *calls != 0 || saved.P115PlaybackAccountID == nil || *saved.P115PlaybackAccountID != "acc-off" {
		t.Fatalf("update without p115 fields touched binding: calls=%d saved=%+v", *calls, saved)
	}

	personal := "personal"
	view, err = service.UpdatePlanGroup(context.Background(), "VIP_A", &UpdatePlanGroupRequest{P115PlaybackMode: &personal, P115PlaybackAccountID: &bound})
	if err != nil {
		t.Fatalf("switch to personal: %v", err)
	}
	if saved.P115PlaybackMode != models.P115PlaybackModePersonal || saved.P115PlaybackAccountID != nil ||
		view.P115PlaybackAccountID != nil || view.P115PlaybackAccountAlias != "" {
		t.Fatalf("personal mode kept binding: saved=%+v view=%+v", saved, view)
	}
}
