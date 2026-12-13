package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/models"
)

type mapAuthConfigReader map[string]string

func (m mapAuthConfigReader) GetString(key string) string {
	return m[key]
}

func signTelegramLoginRequest(req *TelegramLoginRequest, botToken string) string {
	secretKey := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secretKey[:])
	mac.Write([]byte(buildTelegramDataCheckString(req)))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyTelegramLoginHash(t *testing.T) {
	botToken := "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11"
	base := &TelegramLoginRequest{
		ID:        987654321,
		FirstName: "Alice",
		LastName:  "Smith",
		Username:  "alice_tg",
		PhotoURL:  "https://t.me/i/userpic/320/alice.jpg",
		AuthDate:  1764600000,
	}
	base.Hash = signTelegramLoginRequest(base, botToken)

	if !VerifyTelegramLoginHash(base, botToken) {
		t.Fatalf("expected valid Telegram signature to pass")
	}

	// 可选字段缺失时仍按实际非空字段验签
	minimal := &TelegramLoginRequest{
		ID:        10001,
		FirstName: "Bob",
		AuthDate:  1764600000,
	}
	minimal.Hash = signTelegramLoginRequest(minimal, botToken)
	if !VerifyTelegramLoginHash(minimal, botToken) {
		t.Fatalf("expected minimal valid Telegram signature to pass")
	}

	// 篡改任意字段均应验签失败
	tamperedCases := []struct {
		name   string
		mutate func(*TelegramLoginRequest)
	}{
		{name: "tamper id", mutate: func(r *TelegramLoginRequest) { r.ID = 987654322 }},
		{name: "tamper firstName", mutate: func(r *TelegramLoginRequest) { r.FirstName = "Mallory" }},
		{name: "tamper lastName", mutate: func(r *TelegramLoginRequest) { r.LastName = "Evil" }},
		{name: "tamper username", mutate: func(r *TelegramLoginRequest) { r.Username = "bob" }},
		{name: "tamper photoUrl", mutate: func(r *TelegramLoginRequest) { r.PhotoURL = "https://evil.test/a.jpg" }},
		{name: "tamper authDate", mutate: func(r *TelegramLoginRequest) { r.AuthDate = 1764600001 }},
		{name: "wrong hash", mutate: func(r *TelegramLoginRequest) { r.Hash = "0000" }},
	}
	for _, tc := range tamperedCases {
		t.Run(tc.name, func(t *testing.T) {
			cloned := *base
			tc.mutate(&cloned)
			if VerifyTelegramLoginHash(&cloned, botToken) {
				t.Fatalf("expected tampered request (%s) to fail verification", tc.name)
			}
		})
	}

	if VerifyTelegramLoginHash(base, "wrong-token") {
		t.Fatalf("expected wrong bot token to fail verification")
	}
}

func TestLoginWithTelegramFlows(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-jwt-secret-for-telegram-login")

	now := time.Unix(1764600100, 0)
	botToken := "999999:TEST-BOT-TOKEN"
	makeSignedReq := func(id int64, authDate int64) *TelegramLoginRequest {
		req := &TelegramLoginRequest{
			ID:        id,
			FirstName: "Alice",
			Username:  "alice_tg",
			AuthDate:  authDate,
		}
		req.Hash = signTelegramLoginRequest(req, botToken)
		return req
	}

	t.Run("rejects when feature disabled", func(t *testing.T) {
		svc := NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader: mapAuthConfigReader{
				"TELEGRAM_LOGIN_ENABLED": "false",
				"TELEGRAM_BOT_TOKEN":     botToken,
			},
			Now: func() time.Time { return now },
		})
		_, err := svc.LoginWithTelegram(context.Background(), makeSignedReq(1001, now.Unix()))
		if !errors.Is(err, ErrTelegramLoginDisabled) {
			t.Fatalf("expected ErrTelegramLoginDisabled, got %v", err)
		}
	})

	t.Run("rejects when bot token missing", func(t *testing.T) {
		svc := NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader: mapAuthConfigReader{
				"TELEGRAM_LOGIN_ENABLED": "true",
			},
			Now: func() time.Time { return now },
		})
		_, err := svc.LoginWithTelegram(context.Background(), makeSignedReq(1001, now.Unix()))
		if !errors.Is(err, ErrTelegramLoginDisabled) {
			t.Fatalf("expected ErrTelegramLoginDisabled, got %v", err)
		}
	})

	t.Run("rejects expired auth_date", func(t *testing.T) {
		svc := NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader: mapAuthConfigReader{
				"TELEGRAM_LOGIN_ENABLED": "true",
				"TELEGRAM_BOT_TOKEN":     botToken,
			},
			Now: func() time.Time { return now },
		})
		_, err := svc.LoginWithTelegram(context.Background(), makeSignedReq(1001, now.Add(-6*time.Minute).Unix()))
		if !errors.Is(err, ErrTelegramAuthInvalid) {
			t.Fatalf("expected ErrTelegramAuthInvalid, got %v", err)
		}
	})

	t.Run("rejects future auth_date beyond skew", func(t *testing.T) {
		svc := NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader: mapAuthConfigReader{
				"TELEGRAM_LOGIN_ENABLED": "true",
				"TELEGRAM_BOT_TOKEN":     botToken,
			},
			Now: func() time.Time { return now },
		})
		_, err := svc.LoginWithTelegram(context.Background(), makeSignedReq(1001, now.Add(2*time.Minute).Unix()))
		if !errors.Is(err, ErrTelegramAuthInvalid) {
			t.Fatalf("expected ErrTelegramAuthInvalid, got %v", err)
		}
	})

	t.Run("rejects unbound telegram account", func(t *testing.T) {
		svc := NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader: mapAuthConfigReader{
				"TELEGRAM_LOGIN_ENABLED": "true",
				"TELEGRAM_BOT_TOKEN":     botToken,
			},
			Now: func() time.Time { return now },
			FindUserByTelegramID: func(telegramID int64) (*models.User, error) {
				return nil, ErrTelegramAccountNotBound
			},
		})
		_, err := svc.LoginWithTelegram(context.Background(), makeSignedReq(1001, now.Unix()))
		if !errors.Is(err, ErrTelegramAccountNotBound) {
			t.Fatalf("expected ErrTelegramAccountNotBound, got %v", err)
		}
	})

	t.Run("rejects inactive user", func(t *testing.T) {
		svc := NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader: mapAuthConfigReader{
				"TELEGRAM_LOGIN_ENABLED": "true",
				"TELEGRAM_BOT_TOKEN":     botToken,
			},
			Now: func() time.Time { return now },
			FindUserByTelegramID: func(telegramID int64) (*models.User, error) {
				return &models.User{
					ID:       "user_inactive",
					Username: "alice",
					Role:     "user",
					IsActive: false,
				}, nil
			},
		})
		_, err := svc.LoginWithTelegram(context.Background(), makeSignedReq(1001, now.Unix()))
		if !errors.Is(err, ErrAuthInvalidCredentials) {
			t.Fatalf("expected ErrAuthInvalidCredentials, got %v", err)
		}
	})

	t.Run("issues valid JWT and preserves passwordResetRequired for bound active user", func(t *testing.T) {
		past := now.Add(-24 * time.Hour)
		boundUser := &models.User{
			ID:                    "user_bound",
			Username:              "alice",
			Password:              "hashed-password-123",
			Role:                  "user",
			IsActive:              true,
			PasswordResetRequired: true,
			ExpiresAt:             &past,
		}
		svc := NewAuthServiceWithDeps(AuthServiceDeps{
			ConfigReader: mapAuthConfigReader{
				"TELEGRAM_LOGIN_ENABLED": "true",
				"TELEGRAM_BOT_TOKEN":     botToken,
			},
			Now: func() time.Time { return now },
			FindUserByTelegramID: func(telegramID int64) (*models.User, error) {
				if telegramID != 1001 {
					t.Fatalf("expected telegramID=1001, got %d", telegramID)
				}
				return boundUser, nil
			},
		})

		resp, err := svc.LoginWithTelegram(context.Background(), makeSignedReq(1001, now.Unix()))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Token == "" {
			t.Fatalf("expected non-empty JWT token")
		}
		if !resp.PasswordResetRequired {
			t.Fatalf("expected PasswordResetRequired=true")
		}
		if !resp.IsExpired {
			t.Fatalf("expected IsExpired=true for expired user")
		}
		claims, err := common.ParseToken(resp.Token)
		if err != nil {
			t.Fatalf("expected generated JWT to be parseable, got %v", err)
		}
		if claims.UserID != boundUser.ID || claims.Username != boundUser.Username || claims.Role != boundUser.Role {
			t.Fatalf("unexpected JWT claims: %+v", claims)
		}
		if claims.PwdSig != common.ComputePasswordSignature(boundUser.Password) {
			t.Fatalf("expected JWT password signature to match user password")
		}
	})
}
