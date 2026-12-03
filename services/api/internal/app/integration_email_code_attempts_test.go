package app

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

// seedResetCode 写入一条有效的重置验证码。
func seedResetCode(t *testing.T, h *integrationHarness, email string) models.EmailVerification {
	t.Helper()
	row := models.EmailVerification{Email: email, Code: "123456", Type: models.VerificationTypeReset, IP: "198.51.100.1", ExpiresAt: time.Now().UTC().Add(10 * time.Minute)}
	if err := h.database.Create(&row).Error; err != nil {
		t.Fatalf("seed code: %v", err)
	}
	return row
}

// resetWithCode 经真实路由提交验证码重置请求。
func resetWithCode(h *integrationHarness, email, code string) int {
	body := fmt.Sprintf(`{"email":%q,"code":%q,"newPassword":"new-password"}`, email, code)
	return h.performAuthenticatedRequest(http.MethodPost, "/api/v1/forgot-password/reset", []byte(body), "").Code
}

// TestIntegrationResetCodeExhaustsAfterConcurrentFailures 保护并发输错不丢计数，作废后正确验证码也不可用且记录保留。
func TestIntegrationResetCodeExhaustsAfterConcurrentFailures(t *testing.T) {
	h := newIntegrationHarness(t)
	email := h.adminUser.Email
	row := seedResetCode(t, h, email)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resetWithCode(h, email, "000000")
		}()
	}
	wg.Wait()

	if code := resetWithCode(h, email, "123456"); code == http.StatusOK {
		t.Fatal("exhausted code must be rejected")
	}
	var stored models.EmailVerification
	if err := h.database.First(&stored, "id = ?", row.ID).Error; err != nil {
		t.Fatalf("exhausted row must be kept: %v", err)
	}
	if stored.FailedAttempts != 5 {
		t.Fatalf("failed_attempts=%d, want 5", stored.FailedAttempts)
	}
}

// TestIntegrationResetCodeStillWorksBelowLimit 保护未达上限时正确验证码可用且只能使用一次。
func TestIntegrationResetCodeStillWorksBelowLimit(t *testing.T) {
	h := newIntegrationHarness(t)
	email := h.adminUser.Email
	seedResetCode(t, h, email)
	for i := 0; i < 4; i++ {
		resetWithCode(h, email, "000000")
	}
	if code := resetWithCode(h, email, "123456"); code != http.StatusOK {
		t.Fatalf("status=%d, want 200", code)
	}
	if code := resetWithCode(h, email, "123456"); code == http.StatusOK {
		t.Fatal("consumed code must not be reusable")
	}
}
