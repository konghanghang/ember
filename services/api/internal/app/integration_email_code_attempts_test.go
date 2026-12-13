package app

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	emailpkg "github.com/konghang/ember/backend/internal/services/email"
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

// TestIntegrationEmailCodeCleanupKeepsRateLimitWindow 保护清理任务不删除仍在 24 小时限额窗口内的发送记录。
func TestIntegrationEmailCodeCleanupKeepsRateLimitWindow(t *testing.T) {
	h := newIntegrationHarness(t)
	now := time.Now().UTC()
	rows := []models.EmailVerification{
		{Email: "recent-expired@example.com", Code: "111111", Type: models.VerificationTypeRegister, IP: "198.51.100.2", ExpiresAt: now.Add(-50 * time.Minute), CreatedAt: now.Add(-time.Hour)},
		{Email: "old-expired@example.com", Code: "222222", Type: models.VerificationTypeRegister, IP: "198.51.100.2", ExpiresAt: now.Add(-24 * time.Hour), CreatedAt: now.Add(-25 * time.Hour)},
		{Email: "still-valid@example.com", Code: "333333", Type: models.VerificationTypeRegister, IP: "198.51.100.2", ExpiresAt: now.Add(10 * time.Minute), CreatedAt: now},
	}
	if err := h.database.Create(&rows).Error; err != nil {
		t.Fatalf("seed codes: %v", err)
	}

	deleted, err := emailpkg.NewEmailService().CleanupExpired()
	if err != nil {
		t.Fatalf("CleanupExpired(): %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	var remaining []string
	if err := h.database.Model(&models.EmailVerification{}).Order("email").Pluck("email", &remaining).Error; err != nil {
		t.Fatalf("load remaining: %v", err)
	}
	if len(remaining) != 2 || remaining[0] != "recent-expired@example.com" || remaining[1] != "still-valid@example.com" {
		t.Fatalf("remaining = %v, want recent-expired and still-valid", remaining)
	}
}
