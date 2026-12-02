package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/models"
	authpkg "github.com/konghang/ember/backend/internal/services/auth"
)

type stubConfigMap map[string]string

func (s stubConfigMap) GetString(key string) string { return s[key] }

func signTelegramPayloadForHandlerTest(id int64, firstName string, authDate int64, botToken string) string {
	dataCheck := fmt.Sprintf("auth_date=%d\nfirst_name=%s\nid=%d", authDate, firstName, id)
	secretKey := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secretKey[:])
	mac.Write([]byte(dataCheck))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestAuthHandlerLoginWithTelegramStatusMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "handler-test-jwt-secret")

	now := time.Unix(1764601000, 0)
	botToken := "123456:HANDLER-TEST-TOKEN"

	runReq := func(svc *authpkg.AuthService, body string) *httptest.ResponseRecorder {
		r := gin.New()
		h := &AuthHandler{authService: svc}
		r.POST("/api/v1/login/telegram", h.LoginWithTelegram)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login/telegram", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	t.Run("400 on invalid json", func(t *testing.T) {
		svc := authpkg.NewAuthServiceWithDeps(authpkg.AuthServiceDeps{
			ConfigReader: stubConfigMap{"TELEGRAM_LOGIN_ENABLED": "true", "TELEGRAM_BOT_TOKEN": botToken},
			Now:          func() time.Time { return now },
		})
		w := runReq(svc, `{}`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("403 when disabled", func(t *testing.T) {
		svc := authpkg.NewAuthServiceWithDeps(authpkg.AuthServiceDeps{
			ConfigReader: stubConfigMap{"TELEGRAM_LOGIN_ENABLED": "false", "TELEGRAM_BOT_TOKEN": botToken},
			Now:          func() time.Time { return now },
		})
		hash := signTelegramPayloadForHandlerTest(1001, "Alice", now.Unix(), botToken)
		payload, _ := json.Marshal(authpkg.TelegramLoginRequest{
			ID: 1001, FirstName: "Alice", AuthDate: now.Unix(), Hash: hash,
		})
		w := runReq(svc, string(payload))
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("401 when not bound", func(t *testing.T) {
		svc := authpkg.NewAuthServiceWithDeps(authpkg.AuthServiceDeps{
			ConfigReader: stubConfigMap{"TELEGRAM_LOGIN_ENABLED": "true", "TELEGRAM_BOT_TOKEN": botToken},
			Now:          func() time.Time { return now },
			FindUserByTelegramID: func(telegramID int64) (*models.User, error) {
				return nil, authpkg.ErrTelegramAccountNotBound
			},
		})
		hash := signTelegramPayloadForHandlerTest(1001, "Alice", now.Unix(), botToken)
		payload, _ := json.Marshal(authpkg.TelegramLoginRequest{
			ID: 1001, FirstName: "Alice", AuthDate: now.Unix(), Hash: hash,
		})
		w := runReq(svc, string(payload))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d body=%s", w.Code, w.Body.String())
		}
	})

	t.Run("200 on success", func(t *testing.T) {
		svc := authpkg.NewAuthServiceWithDeps(authpkg.AuthServiceDeps{
			ConfigReader: stubConfigMap{"TELEGRAM_LOGIN_ENABLED": "true", "TELEGRAM_BOT_TOKEN": botToken},
			Now:          func() time.Time { return now },
			FindUserByTelegramID: func(telegramID int64) (*models.User, error) {
				return &models.User{
					ID:       "u_1",
					Username: "alice",
					Role:     "user",
					IsActive: true,
				}, nil
			},
		})
		hash := signTelegramPayloadForHandlerTest(1001, "Alice", now.Unix(), botToken)
		payload, _ := json.Marshal(authpkg.TelegramLoginRequest{
			ID: 1001, FirstName: "Alice", AuthDate: now.Unix(), Hash: hash,
		})
		w := runReq(svc, string(payload))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
		}
		var resp authpkg.LoginResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to unmarshal response: %v", err)
		}
		if resp.Token == "" || resp.User == nil || resp.User.ID != "u_1" {
			t.Fatalf("unexpected login response: %+v", resp)
		}
	})
}

func TestSettingHandlerGetLoginProtectionConfigTelegramFields(t *testing.T) {
	gin.SetMode(gin.TestMode)

	runGet := func() map[string]any {
		r := gin.New()
		h := &SettingHandler{configService: configpkg.NewConfigService()}
		r.GET("/api/v1/login/protection-config", h.GetLoginProtectionConfig)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/login/protection-config", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("failed to unmarshal response: %v", err)
		}
		return out
	}

	t.Run("disabled by default hides bot username", func(t *testing.T) {
		t.Setenv("TELEGRAM_LOGIN_ENABLED", "false")
		t.Setenv("TELEGRAM_BOT_USERNAME", "ember_demo_bot")
		t.Setenv("TELEGRAM_BOT_TOKEN", "123:token")
		out := runGet()
		if enabled, _ := out["telegramLoginEnabled"].(bool); enabled {
			t.Fatalf("expected telegramLoginEnabled=false, got %+v", out)
		}
		if _, exists := out["telegramBotUsername"]; exists {
			t.Fatalf("expected telegramBotUsername to be omitted when disabled, got %+v", out)
		}
	})

	t.Run("enabled without username stays false", func(t *testing.T) {
		t.Setenv("TELEGRAM_LOGIN_ENABLED", "true")
		t.Setenv("TELEGRAM_BOT_USERNAME", "")
		t.Setenv("TELEGRAM_BOT_TOKEN", "123:token")
		out := runGet()
		if enabled, _ := out["telegramLoginEnabled"].(bool); enabled {
			t.Fatalf("expected telegramLoginEnabled=false without username, got %+v", out)
		}
	})

	t.Run("enabled with username and token exposes bot username", func(t *testing.T) {
		t.Setenv("TELEGRAM_LOGIN_ENABLED", "true")
		t.Setenv("TELEGRAM_BOT_USERNAME", "@ember_demo_bot")
		t.Setenv("TELEGRAM_BOT_TOKEN", "123:token")
		out := runGet()
		if enabled, _ := out["telegramLoginEnabled"].(bool); !enabled {
			t.Fatalf("expected telegramLoginEnabled=true, got %+v", out)
		}
		if username, _ := out["telegramBotUsername"].(string); username != "ember_demo_bot" {
			t.Fatalf("expected telegramBotUsername=ember_demo_bot, got %+v", out)
		}
	})
}
