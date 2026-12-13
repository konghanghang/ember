package handlers

import (
	"context"

	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/models"
	authpkg "github.com/konghang/ember/backend/internal/services/auth"
	emailpkg "github.com/konghang/ember/backend/internal/services/email"
	userpkg "github.com/konghang/ember/backend/internal/services/user"
)

// limitedRequest 以固定来源调用真实 handler。
func limitedRequest(handler gin.HandlerFunc, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.RemoteAddr = "203.0.113.5:1000"
	handler(c)
	return recorder
}

// TestAuthFailureLimiterConcurrentReserve 保护并发请求不能越过上限。
func TestAuthFailureLimiterConcurrentReserve(t *testing.T) {
	limiter := newAuthFailureLimiter("test", 10)
	var allowed int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := limiter.reserve(context.Background(), authFailureIPKey("ip"), "ip"); ok {
				atomic.AddInt32(&allowed, 1)
			}
		}()
	}
	wg.Wait()
	if allowed != 10 {
		t.Fatalf("allowed=%d, want 10", allowed)
	}
}

// TestAuthFailureLimiterWindowReleaseAndCapacity 覆盖窗口到期、名额归还与容量上限。
func TestAuthFailureLimiterWindowReleaseAndCapacity(t *testing.T) {
	now := time.Unix(1000, 0)
	limiter := newAuthFailureLimiter("test", 1)
	limiter.now = func() time.Time { return now }
	limiter.maxKeys = 2
	key := authFailureIPKey("a")
	limiter.reserve(context.Background(), key, "a")
	if wait, ok := limiter.reserve(context.Background(), key, "a"); ok || wait != authFailureWindow {
		t.Fatalf("ok=%t wait=%s", ok, wait)
	}
	limiter.release(key)
	if _, ok := limiter.reserve(context.Background(), key, "a"); !ok {
		t.Fatal("released slot must be reusable")
	}
	now = now.Add(authFailureWindow)
	if _, ok := limiter.reserve(context.Background(), key, "a"); !ok {
		t.Fatal("expired window must reset")
	}
	for _, ip := range []string{"b", "c", "d"} {
		limiter.reserve(context.Background(), authFailureIPKey(ip), ip)
	}
	if len(limiter.entries) > 2 {
		t.Fatalf("entries=%d, want <= 2", len(limiter.entries))
	}
}

// TestLoginFailureLimits 覆盖两个维度的上限、统一 429、成功清零与系统故障不计数。
func TestLoginFailureLimits(t *testing.T) {
	outcome := authpkg.ErrAuthInvalidCredentials
	user := &models.User{ID: "u1", Username: "demo", Role: "admin", IsActive: true}
	handler := &AuthHandler{
		loginIPUserLimiter: newAuthFailureLimiter("login_ip_user", loginIPUserFailureLimit),
		loginIPLimiter:     newAuthFailureLimiter("login_ip", loginIPFailureLimit),
		loginFn: func(context.Context, *authpkg.LoginRequest) (*authpkg.LoginResponse, error) {
			if outcome != nil {
				return nil, outcome
			}
			return &authpkg.LoginResponse{User: user}, nil
		},
	}
	login := func(username string) *httptest.ResponseRecorder {
		return limitedRequest(handler.Login, `{"username":"`+username+`","password":"x"}`)
	}
	repeat := func(username string, times, want int) {
		t.Helper()
		for i := 0; i < times; i++ {
			if got := login(username).Code; got != want {
				t.Fatalf("user=%s attempt=%d status=%d, want %d", username, i+1, got, want)
			}
		}
	}

	repeat("demo", 9, http.StatusUnauthorized)
	outcome = nil
	repeat("demo", 1, http.StatusOK)
	outcome = authpkg.ErrAuthCredentialsUnverified
	repeat("demo", 15, http.StatusUnauthorized)
	outcome = errors.New("internal")
	repeat("demo", 15, http.StatusInternalServerError)
	outcome = authpkg.ErrAuthInvalidCredentials
	repeat("demo", 5, http.StatusUnauthorized)
	repeat("DEMO", 5, http.StatusUnauthorized)

	limited := login("demo")
	retryAfter, _ := strconv.Atoi(limited.Header().Get("Retry-After"))
	if limited.Code != http.StatusTooManyRequests || retryAfter <= 0 || !strings.Contains(limited.Body.String(), authTooManyAttemptsMessage) {
		t.Fatalf("status=%d retryAfter=%d body=%s", limited.Code, retryAfter, limited.Body.String())
	}
	for i := 0; i < 11; i++ {
		repeat("user"+strconv.Itoa(i), 1, http.StatusUnauthorized)
	}
	repeat("another", 1, http.StatusTooManyRequests)
}

// TestResetCodeFailureLimit 保护验证码错误达到 IP 上限后返回 429，系统故障不计数。
func TestResetCodeFailureLimit(t *testing.T) {
	outcome := errors.New("internal")
	handler := &AuthHandler{
		resetCodeIPLimiter: newAuthFailureLimiter("reset_ip", resetCodeIPFailureLimit),
		resetPasswordFn:    func(context.Context, *userpkg.ResetPasswordByCodeRequest) error { return outcome },
	}
	reset := func() int {
		return limitedRequest(handler.ResetPasswordByCode, `{"email":"demo@example.com","code":"000000","newPassword":"new-password"}`).Code
	}
	for i := 0; i < 15; i++ {
		if got := reset(); got != http.StatusInternalServerError {
			t.Fatalf("status=%d", got)
		}
	}
	outcome = emailpkg.ErrEmailCodeInvalid
	for i := 0; i < resetCodeIPFailureLimit; i++ {
		if got := reset(); got != http.StatusBadRequest {
			t.Fatalf("attempt=%d status=%d", i+1, got)
		}
	}
	if got := reset(); got != http.StatusTooManyRequests {
		t.Fatalf("status=%d, want 429", got)
	}
}

// TestRegisterSuccessLimit 保护同一 IP 的注册成功次数上限：失败不计数，窗口到期后恢复。
func TestRegisterSuccessLimit(t *testing.T) {
	now := time.Unix(1000, 0)
	limiter := newAuthWindowLimiter("register_ip", registerIPSuccessLimit, registerIPSuccessWindow)
	limiter.now = func() time.Time { return now }
	var outcome error
	calls := 0
	handler := &AuthHandler{
		registerIPLimiter: limiter,
		registerFn: func(context.Context, *authpkg.RegisterUserRequest) (*authpkg.RegisterUserResponse, error) {
			calls++
			if outcome != nil {
				return nil, outcome
			}
			return &authpkg.RegisterUserResponse{Token: "t"}, nil
		},
	}
	register := func() *httptest.ResponseRecorder {
		return limitedRequest(handler.RegisterUser, `{"username":"demo","password":"password-1","email":"demo@example.com"}`)
	}

	outcome = userpkg.ErrUsernameLengthInvalid
	for i := 0; i < registerIPSuccessLimit*3; i++ {
		if got := register().Code; got != http.StatusBadRequest {
			t.Fatalf("failed attempt=%d status=%d, want 400", i+1, got)
		}
	}
	outcome = nil
	for i := 0; i < registerIPSuccessLimit; i++ {
		if got := register().Code; got != http.StatusOK {
			t.Fatalf("success attempt=%d status=%d, want 200", i+1, got)
		}
	}
	callsBeforeLimit := calls
	limited := register()
	retryAfter, _ := strconv.Atoi(limited.Header().Get("Retry-After"))
	if limited.Code != http.StatusTooManyRequests || retryAfter <= 0 || !strings.Contains(limited.Body.String(), authTooManyAttemptsMessage) {
		t.Fatalf("status=%d retryAfter=%d body=%s", limited.Code, retryAfter, limited.Body.String())
	}
	if calls != callsBeforeLimit {
		t.Fatal("limited request must not reach registration")
	}

	now = now.Add(authFailureWindow)
	if got := register().Code; got != http.StatusTooManyRequests {
		t.Fatalf("status=%d, registration window must outlast the login failure window", got)
	}
	now = now.Add(registerIPSuccessWindow)
	if got := register().Code; got != http.StatusOK {
		t.Fatalf("status=%d, expired window must allow registration", got)
	}
}
