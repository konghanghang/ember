package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/models"
	authpkg "github.com/konghang/ember/backend/internal/services/auth"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
)

func buildTestWebAppInitData(botToken string, authDate int64, userJSON string) string {
	params := map[string]string{
		"auth_date": strconv.FormatInt(authDate, 10),
		"user":      userJSON,
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	checkMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	checkMAC.Write([]byte(strings.Join(parts, "\n")))

	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	q.Set("hash", hex.EncodeToString(checkMAC.Sum(nil)))
	return q.Encode()
}

type mapWebAppConfigReader map[string]string

func (m mapWebAppConfigReader) GetString(key string) string {
	return m[key]
}

func TestAuthHandlerLoginWithTelegramWebApp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")

	now := time.Unix(1760000100, 0)
	botToken := "123456:handler-webapp-token"
	validInitData := buildTestWebAppInitData(botToken, now.Unix()-15, `{"id":20001,"username":"bob"}`)

	post := func(h *AuthHandler, body string) *httptest.ResponseRecorder {
		r := gin.New()
		r.POST("/api/v1/login/telegram-webapp", h.LoginWithTelegramWebApp)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/login/telegram-webapp", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	t.Run("disabled returns 403 with code", func(t *testing.T) {
		svc := authpkg.NewAuthServiceWithDeps(authpkg.AuthServiceDeps{
			ConfigReader: mapWebAppConfigReader{"TELEGRAM_MINI_APP_ENABLED": "false", "TELEGRAM_BOT_TOKEN": botToken},
			Now:          func() time.Time { return now },
		})
		payload, _ := json.Marshal(map[string]string{"initData": validInitData})
		w := post(&AuthHandler{authService: svc}, string(payload))
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d body=%s", w.Code, w.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out["code"] != "telegram_mini_app_disabled" {
			t.Fatalf("unexpected code: %+v", out)
		}
	})

	t.Run("unbound returns 401 with telegram_not_bound", func(t *testing.T) {
		svc := authpkg.NewAuthServiceWithDeps(authpkg.AuthServiceDeps{
			ConfigReader: mapWebAppConfigReader{"TELEGRAM_MINI_APP_ENABLED": "true", "TELEGRAM_BOT_TOKEN": botToken},
			FindUserByTelegramID: func(int64) (*models.User, error) {
				return nil, authpkg.ErrTelegramAccountNotBound
			},
			Now: func() time.Time { return now },
		})
		payload, _ := json.Marshal(map[string]string{"initData": validInitData})
		w := post(&AuthHandler{authService: svc}, string(payload))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d body=%s", w.Code, w.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out["code"] != "telegram_not_bound" {
			t.Fatalf("unexpected code: %+v", out)
		}
	})

	t.Run("bound user returns 200 with token", func(t *testing.T) {
		tgID := int64(20001)
		svc := authpkg.NewAuthServiceWithDeps(authpkg.AuthServiceDeps{
			ConfigReader: mapWebAppConfigReader{"TELEGRAM_MINI_APP_ENABLED": "true", "TELEGRAM_BOT_TOKEN": botToken},
			FindUserByTelegramID: func(int64) (*models.User, error) {
				return &models.User{ID: "u-2", Username: "bob", Role: "user", IsActive: true, TelegramID: &tgID}, nil
			},
			Now: func() time.Time { return now },
		})
		payload, _ := json.Marshal(map[string]string{"initData": validInitData})
		w := post(&AuthHandler{authService: svc}, string(payload))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
		}
	})
}

func TestTelegramHandlerBindByWebApp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Unix(1760000100, 0)
	botToken := "123456:bind-webapp-token"
	validInitData := buildTestWebAppInitData(botToken, now.Unix()-10, `{"id":30001,"username":"carol"}`)

	post := func(h *TelegramHandler, body string) *httptest.ResponseRecorder {
		r := gin.New()
		r.POST("/api/v1/telegram/bind-webapp", func(c *gin.Context) {
			c.Set("userID", "u-3")
			h.BindByWebApp(c)
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/telegram/bind-webapp", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	t.Run("binds successfully", func(t *testing.T) {
		var capturedUserID string
		var capturedTgID int64
		h := &TelegramHandler{
			telegramService: &stubTelegramService{
				bindByWebAppFn: func(userID string, telegramID int64) (*telegrampkg.BindResult, error) {
					capturedUserID = userID
					capturedTgID = telegramID
					return &telegrampkg.BindResult{UserID: userID, Username: "carol"}, nil
				},
			},
			getMiniAppEnabled: func() bool { return true },
			getBotToken:       func() string { return botToken },
			now:               func() time.Time { return now },
		}
		payload, _ := json.Marshal(map[string]string{"initData": validInitData})
		w := post(h, string(payload))
		if w.Code != http.StatusOK || capturedUserID != "u-3" || capturedTgID != 30001 {
			t.Fatalf("unexpected result: code=%d userID=%s tgID=%d body=%s", w.Code, capturedUserID, capturedTgID, w.Body.String())
		}
	})

	t.Run("conflict returns 409", func(t *testing.T) {
		h := &TelegramHandler{
			telegramService: &stubTelegramService{
				bindByWebAppFn: func(userID string, telegramID int64) (*telegrampkg.BindResult, error) {
					return nil, telegrampkg.ErrTelegramAlreadyBound
				},
			},
			getMiniAppEnabled: func() bool { return true },
			getBotToken:       func() string { return botToken },
			now:               func() time.Time { return now },
		}
		payload, _ := json.Marshal(map[string]string{"initData": validInitData})
		w := post(h, string(payload))
		if w.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d body=%s", w.Code, w.Body.String())
		}
	})

	// 已登录接口的 401 会被前端当作会话失效；initData 无效属于请求内容错误。
	t.Run("expired initData returns 400 instead of 401", func(t *testing.T) {
		called := false
		h := &TelegramHandler{
			telegramService: &stubTelegramService{
				bindByWebAppFn: func(userID string, telegramID int64) (*telegrampkg.BindResult, error) {
					called = true
					return nil, nil
				},
			},
			getMiniAppEnabled: func() bool { return true },
			getBotToken:       func() string { return botToken },
			now:               func() time.Time { return now },
		}
		expired := buildTestWebAppInitData(botToken, now.Add(-6*time.Minute).Unix(), `{"id":30001,"username":"carol"}`)
		payload, _ := json.Marshal(map[string]string{"initData": expired})
		w := post(h, string(payload))
		var body map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusBadRequest || body["code"] != "telegram_auth_invalid" || called {
			t.Fatalf("expected 400 telegram_auth_invalid without binding, got %d body=%s called=%t", w.Code, w.Body.String(), called)
		}
	})
}
