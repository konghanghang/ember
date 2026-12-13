package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/models"
)

func buildSignedWebAppInitData(botToken string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	dataCheckString := strings.Join(parts, "\n")

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	secretMAC.Write([]byte(botToken))
	secretKey := secretMAC.Sum(nil)

	checkMAC := hmac.New(sha256.New, secretKey)
	checkMAC.Write([]byte(dataCheckString))
	sig := hex.EncodeToString(checkMAC.Sum(nil))

	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	q.Set("hash", sig)
	return q.Encode()
}

func TestVerifyTelegramWebAppInitData(t *testing.T) {
	now := time.Unix(1760000100, 0)
	botToken := "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"

	validInitData := buildSignedWebAppInitData(botToken, map[string]string{
		"auth_date": strconv.FormatInt(now.Unix()-30, 10),
		"query_id":  "AAHdF6IQAAAAAN0XohDhrOrc",
		"user":      `{"id":949616049,"first_name":"Ember","username":"ember_user"}`,
	})

	t.Run("valid signature returns parsed user", func(t *testing.T) {
		u, err := VerifyTelegramWebAppInitData(validInitData, botToken, now)
		if err != nil {
			t.Fatalf("expected valid initData, got err=%v", err)
		}
		if u.ID != 949616049 || u.Username != "ember_user" {
			t.Fatalf("unexpected parsed user: %+v", u)
		}
	})

	t.Run("tampered user payload fails verification", func(t *testing.T) {
		tampered := strings.Replace(validInitData, "949616049", "949616048", 1)
		if _, err := VerifyTelegramWebAppInitData(tampered, botToken, now); !errors.Is(err, ErrTelegramAuthInvalid) {
			t.Fatalf("expected ErrTelegramAuthInvalid, got %v", err)
		}
	})

	t.Run("expired auth_date fails verification", func(t *testing.T) {
		expired := buildSignedWebAppInitData(botToken, map[string]string{
			"auth_date": strconv.FormatInt(now.Unix()-600, 10),
			"user":      `{"id":949616049,"first_name":"Ember"}`,
		})
		if _, err := VerifyTelegramWebAppInitData(expired, botToken, now); !errors.Is(err, ErrTelegramAuthInvalid) {
			t.Fatalf("expected ErrTelegramAuthInvalid, got %v", err)
		}
	})

	t.Run("wrong bot token fails verification", func(t *testing.T) {
		if _, err := VerifyTelegramWebAppInitData(validInitData, "999999:wrong-token", now); !errors.Is(err, ErrTelegramAuthInvalid) {
			t.Fatalf("expected ErrTelegramAuthInvalid, got %v", err)
		}
	})
}

func TestAuthServiceLoginWithTelegramWebApp(t *testing.T) {
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")

	now := time.Unix(1760000100, 0)
	botToken := "123456:webapp-secret-token"
	validInitData := buildSignedWebAppInitData(botToken, map[string]string{
		"auth_date": strconv.FormatInt(now.Unix()-20, 10),
		"user":      `{"id":10086,"first_name":"Alice","username":"alice"}`,
	})

	newService := func(cfg map[string]string, findFn func(int64) (*models.User, error)) *AuthService {
		return NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader:         mapAuthConfigReader(cfg),
			FindUserByTelegramID: findFn,
			Now:                  func() time.Time { return now },
		})
	}

	t.Run("disabled switch returns ErrTelegramMiniAppDisabled", func(t *testing.T) {
		svc := newService(map[string]string{
			"TELEGRAM_MINI_APP_ENABLED": "false",
			"TELEGRAM_BOT_TOKEN":        botToken,
		}, nil)
		if _, err := svc.LoginWithTelegramWebApp(context.Background(), validInitData); !errors.Is(err, ErrTelegramMiniAppDisabled) {
			t.Fatalf("expected ErrTelegramMiniAppDisabled, got %v", err)
		}
	})

	t.Run("unbound user returns ErrTelegramAccountNotBound", func(t *testing.T) {
		svc := newService(map[string]string{
			"TELEGRAM_MINI_APP_ENABLED": "true",
			"TELEGRAM_BOT_TOKEN":        botToken,
		}, func(id int64) (*models.User, error) {
			return nil, ErrTelegramAccountNotBound
		})
		if _, err := svc.LoginWithTelegramWebApp(context.Background(), validInitData); !errors.Is(err, ErrTelegramAccountNotBound) {
			t.Fatalf("expected ErrTelegramAccountNotBound, got %v", err)
		}
	})

	t.Run("inactive user rejected", func(t *testing.T) {
		tgID := int64(10086)
		svc := newService(map[string]string{
			"TELEGRAM_MINI_APP_ENABLED": "true",
			"TELEGRAM_BOT_TOKEN":        botToken,
		}, func(id int64) (*models.User, error) {
			return &models.User{ID: "u-1", Username: "alice", Role: "user", IsActive: false, TelegramID: &tgID}, nil
		})
		if _, err := svc.LoginWithTelegramWebApp(context.Background(), validInitData); !errors.Is(err, ErrAuthInvalidCredentials) {
			t.Fatalf("expected ErrAuthInvalidCredentials, got %v", err)
		}
	})

	t.Run("bound active user receives valid JWT", func(t *testing.T) {
		tgID := int64(10086)
		svc := newService(map[string]string{
			"TELEGRAM_MINI_APP_ENABLED": "true",
			"TELEGRAM_BOT_TOKEN":        botToken,
		}, func(id int64) (*models.User, error) {
			return &models.User{
				ID:                    "u-1",
				Username:              "alice",
				Role:                  "user",
				Password:              "hashed-pwd",
				IsActive:              true,
				PasswordResetRequired: true,
				TelegramID:            &tgID,
			}, nil
		})
		resp, err := svc.LoginWithTelegramWebApp(context.Background(), validInitData)
		if err != nil {
			t.Fatalf("expected success, got err=%v", err)
		}
		if resp.Token == "" || !resp.PasswordResetRequired || resp.User.ID != "u-1" {
			t.Fatalf("unexpected login response: %+v", resp)
		}
		claims, err := common.ParseToken(resp.Token)
		if err != nil || claims == nil || claims.UserID != "u-1" || claims.PwdSig != common.ComputePasswordSignature("hashed-pwd") {
			t.Fatalf("invalid JWT claims: claims=%+v err=%v", claims, err)
		}
	})
}
