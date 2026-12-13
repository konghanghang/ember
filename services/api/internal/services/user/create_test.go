package user

import (
	"context"

	"errors"
	"strings"
	"testing"
	"time"

	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

func TestCreateUserByAdmin(t *testing.T) {
	notFoundUserByName := func(string) (*models.User, error) { return nil, gorm.ErrRecordNotFound }
	notFoundUserByEmail := func(string) (*models.User, error) { return nil, gorm.ErrRecordNotFound }
	getPlanGroup := func(key string) (*models.PlanGroup, error) {
		return &models.PlanGroup{Key: key, Name: "VIP A"}, nil
	}

	t.Run("rejects invalid never expire payload", func(t *testing.T) {
		expiresAt := time.Now().UTC().Format(time.RFC3339)
		service := &UserService{
			findUserByUsername: notFoundUserByName,
			findUserByEmail:    notFoundUserByEmail,
			getPlanGroupByKey:  getPlanGroup,
		}

		_, err := service.CreateUserByAdmin(context.Background(), &AdminCreateUserRequest{
			Username:    "ember",
			Email:       "ember@example.com",
			Password:    "secret123",
			PlanGroup:   "VIP_A",
			NeverExpire: true,
			ExpiresAt:   &expiresAt,
		})
		if err == nil || err.Error() != "neverExpire=true 时不能再传 expiresAt" {
			t.Fatalf("expected neverExpire validation error, got %v", err)
		}
	})

	t.Run("rejects duplicate username before emby create", func(t *testing.T) {
		client := &stubUserEmbyClient{}
		service := &UserService{
			findUserByUsername: func(username string) (*models.User, error) {
				return &models.User{ID: "user_1", Username: username}, nil
			},
			findUserByEmail:   notFoundUserByEmail,
			getPlanGroupByKey: getPlanGroup,
			newEmbyClient:     func() embyClient { return client },
		}

		_, err := service.CreateUserByAdmin(context.Background(), &AdminCreateUserRequest{
			Username:    "ember",
			Email:       "ember@example.com",
			Password:    "secret123",
			PlanGroup:   "VIP_A",
			NeverExpire: true,
		})
		if err == nil || err.Error() != "用户名已存在" {
			t.Fatalf("expected duplicate username error, got %v", err)
		}
		if client.lastCreateName != "" {
			t.Fatalf("expected emby create not to be called")
		}
	})

	t.Run("success creates emby user and persists explicit plan group", func(t *testing.T) {
		client := &stubUserEmbyClient{
			createUserResp: newTestEmbyUser("emby_1", "ember"),
		}
		expiresAt := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		var createdUser *models.User
		service := &UserService{
			findUserByUsername: notFoundUserByName,
			findUserByEmail:    notFoundUserByEmail,
			getPlanGroupByKey:  getPlanGroup,
			newEmbyClient:      func() embyClient { return client },
			createUser: func(_ context.Context, user *models.User) error {
				createdCopy := *user
				createdUser = &createdCopy
				return nil
			},
		}

		resp, err := service.CreateUserByAdmin(context.Background(), &AdminCreateUserRequest{
			Username:    "ember",
			Email:       "ember@example.com",
			Password:    "secret123",
			PlanGroup:   "vip_a",
			NeverExpire: false,
			ExpiresAt:   &expiresAt,
		})
		if err != nil {
			t.Fatalf("expected success, got %v", err)
		}
		if client.lastCreateName != "ember" || client.lastCreatePwd != "secret123" {
			t.Fatalf("unexpected emby create payload: %q %q", client.lastCreateName, client.lastCreatePwd)
		}
		if createdUser == nil {
			t.Fatalf("expected createUser to be called")
		}
		if createdUser.Role != "user" || createdUser.EmbyID != "emby_1" || createdUser.PlanGroup == nil || *createdUser.PlanGroup != "VIP_A" {
			t.Fatalf("unexpected persisted user: %+v", createdUser)
		}
		if createdUser.ExpiresAt == nil || createdUser.ExpiresAt.UTC().Format(time.RFC3339) != expiresAt {
			t.Fatalf("unexpected expiresAt: %+v", createdUser.ExpiresAt)
		}
		if !createdUser.CheckPassword("secret123") {
			t.Fatalf("expected password hash to be persisted")
		}
		if resp.EffectivePlanGroup != "VIP_A" || resp.EffectivePlanGroupName != "VIP A" || resp.PlanGroupName == nil || *resp.PlanGroupName != "VIP A" {
			t.Fatalf("unexpected response payload: %+v", resp)
		}
	})

	t.Run("emby create failure with leftover account triggers cleanup", func(t *testing.T) {
		client := &stubUserEmbyClient{
			createUserErr: &embyint.OrphanedUserError{EmbyUserID: "emby_orphan", Err: errors.New("设置 Emby 用户密码失败")},
		}
		persisted := false
		service := &UserService{
			findUserByUsername: notFoundUserByName,
			findUserByEmail:    notFoundUserByEmail,
			getPlanGroupByKey:  getPlanGroup,
			newEmbyClient:      func() embyClient { return client },
			createUser: func(_ context.Context, user *models.User) error {
				persisted = true
				return nil
			},
		}

		_, err := service.CreateUserByAdmin(context.Background(), &AdminCreateUserRequest{
			Username:    "ember",
			Email:       "ember@example.com",
			Password:    "secret123",
			PlanGroup:   "VIP_A",
			NeverExpire: true,
		})
		if err == nil || !strings.Contains(err.Error(), "创建 Emby 用户失败") {
			t.Fatalf("expected emby create error, got %v", err)
		}
		if persisted {
			t.Fatalf("expected local user not to be persisted")
		}
		if client.lastDeleteUserID != "emby_orphan" {
			t.Fatalf("expected leftover emby user cleanup, got %q", client.lastDeleteUserID)
		}
	})

	t.Run("persistence failure deletes created emby user", func(t *testing.T) {
		client := &stubUserEmbyClient{
			createUserResp: newTestEmbyUser("emby_2", "ember"),
		}
		service := &UserService{
			findUserByUsername: notFoundUserByName,
			findUserByEmail:    notFoundUserByEmail,
			getPlanGroupByKey:  getPlanGroup,
			newEmbyClient:      func() embyClient { return client },
			createUser: func(_ context.Context, user *models.User) error {
				return errors.New("boom")
			},
		}

		_, err := service.CreateUserByAdmin(context.Background(), &AdminCreateUserRequest{
			Username:    "ember",
			Email:       "ember@example.com",
			Password:    "secret123",
			PlanGroup:   "VIP_A",
			NeverExpire: true,
		})
		if err == nil || err.Error() != "创建用户失败" {
			t.Fatalf("expected create failure, got %v", err)
		}
		if client.lastDeleteUserID != "emby_2" {
			t.Fatalf("expected emby rollback delete, got %q", client.lastDeleteUserID)
		}
	})

	t.Run("success triggers default view order hook after policy sync", func(t *testing.T) {
		client := &stubUserEmbyClient{createUserResp: newTestEmbyUser("emby_3", "ember")}
		var steps []string
		var hooked *models.User
		service := &UserService{
			findUserByUsername: notFoundUserByName,
			findUserByEmail:    notFoundUserByEmail,
			getPlanGroupByKey:  getPlanGroup,
			newEmbyClient:      func() embyClient { return client },
			createUser: func(_ context.Context, user *models.User) error {
				user.ID = "user_3"
				return nil
			},
			findUserByID: func(string) (*models.User, error) { return &models.User{ID: "user_3"}, nil },
			applyPolicy: func(context.Context, string, string) error {
				steps = append(steps, "policy")
				return nil
			},
			applyDefaultViewOrder: func(_ context.Context, user *models.User) {
				steps = append(steps, "view_order")
				hooked = user
			},
		}

		resp, err := service.CreateUserByAdmin(context.Background(), &AdminCreateUserRequest{
			Username:    "ember",
			Email:       "ember@example.com",
			Password:    "secret123",
			PlanGroup:   "VIP_A",
			NeverExpire: true,
		})
		if err != nil || resp == nil {
			t.Fatalf("expected success, got %v", err)
		}
		if len(steps) != 2 || steps[0] != "policy" || steps[1] != "view_order" {
			t.Fatalf("default view order must run after policy sync, got %v", steps)
		}
		if hooked == nil || hooked.ID != "user_3" || hooked.EmbyID != "emby_3" || hooked.PlanGroup == nil || *hooked.PlanGroup != "VIP_A" {
			t.Fatalf("unexpected hooked user: %+v", hooked)
		}
		if client.lastDeleteUserID != "" {
			t.Fatalf("successful creation must not roll back emby user")
		}
	})

	t.Run("persistence failure does not trigger default view order hook", func(t *testing.T) {
		client := &stubUserEmbyClient{createUserResp: newTestEmbyUser("emby_4", "ember")}
		hooked := false
		service := &UserService{
			findUserByUsername:    notFoundUserByName,
			findUserByEmail:       notFoundUserByEmail,
			getPlanGroupByKey:     getPlanGroup,
			newEmbyClient:         func() embyClient { return client },
			createUser:            func(context.Context, *models.User) error { return errors.New("boom") },
			applyDefaultViewOrder: func(context.Context, *models.User) { hooked = true },
		}

		if _, err := service.CreateUserByAdmin(context.Background(), &AdminCreateUserRequest{
			Username:    "ember",
			Email:       "ember@example.com",
			Password:    "secret123",
			PlanGroup:   "VIP_A",
			NeverExpire: true,
		}); err == nil {
			t.Fatalf("expected create failure")
		}
		if hooked {
			t.Fatalf("failed creation must not write default view order")
		}
	})
}

func newTestEmbyUser(id, name string) *embyint.EmbyUser {
	return &embyint.EmbyUser{
		ID:   id,
		Name: name,
	}
}
