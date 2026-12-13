package handlers

import (
	"context"
	"crypto/sha256"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/logging"
)

const (
	authFailureWindow          = 15 * time.Minute
	authFailureMaxKeys         = 10000
	loginIPUserFailureLimit    = 10
	loginIPFailureLimit        = 30
	resetCodeIPFailureLimit    = 10
	registerIPSuccessWindow    = time.Hour
	registerIPSuccessLimit     = 3
	telegramBindFailureLimit   = 5
	authTooManyAttemptsMessage = "尝试过于频繁，请稍后再试"
)

type authFailureKey [sha256.Size]byte

type authFailureEntry struct {
	count     int
	expiresAt time.Time
	logged    bool
}

// authFailureLimiter 在进程内按固定窗口限制计数，容量有界；重启清零，多副本不共享。
type authFailureLimiter struct {
	name    string
	limit   int
	window  time.Duration
	maxKeys int
	now     func() time.Time
	mu      sync.Mutex
	entries map[authFailureKey]*authFailureEntry
}

// newAuthFailureLimiter 创建指定失败上限的限流器，name 用于日志区分维度。
func newAuthFailureLimiter(name string, limit int) *authFailureLimiter {
	return newAuthWindowLimiter(name, limit, authFailureWindow)
}

// newAuthWindowLimiter 创建指定上限与窗口的限流器。
func newAuthWindowLimiter(name string, limit int, window time.Duration) *authFailureLimiter {
	return &authFailureLimiter{
		name: name, limit: limit, window: window, maxKeys: authFailureMaxKeys,
		now: time.Now, entries: make(map[authFailureKey]*authFailureEntry),
	}
}

// reserve 在校验凭证前占用一次失败名额，防止并发请求越过上限；超限时返回剩余等待时间。
// 校验结果不是凭证错误时，调用方必须 release。
func (l *authFailureLimiter) reserve(ctx context.Context, key authFailureKey, clientIP string) (time.Duration, bool) {
	if l == nil {
		return 0, true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	entry := l.entries[key]
	if entry == nil || !now.Before(entry.expiresAt) {
		delete(l.entries, key)
		l.makeRoom(now)
		entry = &authFailureEntry{expiresAt: now.Add(l.window)}
		l.entries[key] = entry
	}
	if entry.count >= l.limit {
		if !entry.logged {
			entry.logged = true
			logging.InfoCtx(ctx, "[AuthLimit] 失败次数超限 scope=%s clientIP=%s limit=%d", l.name, clientIP, l.limit)
		}
		return entry.expiresAt.Sub(now), false
	}
	entry.count++
	return 0, true
}

// release 归还未产生凭证错误的名额。
func (l *authFailureLimiter) release(key authFailureKey) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.entries[key]
	if entry == nil {
		return
	}
	entry.count--
	if entry.count <= 0 {
		delete(l.entries, key)
	}
}

// clear 清空指定维度的失败计数。
func (l *authFailureLimiter) clear(key authFailureKey) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// makeRoom 达到容量上限时先清过期项，仍无空位则淘汰最早到期的一项。
func (l *authFailureLimiter) makeRoom(now time.Time) {
	if len(l.entries) < l.maxKeys {
		return
	}
	var oldest authFailureKey
	var oldestAt time.Time
	for key, entry := range l.entries {
		if !now.Before(entry.expiresAt) {
			delete(l.entries, key)
			continue
		}
		if oldestAt.IsZero() || entry.expiresAt.Before(oldestAt) {
			oldest, oldestAt = key, entry.expiresAt
		}
	}
	if len(l.entries) >= l.maxKeys {
		delete(l.entries, oldest)
	}
}

// authFailureIPKey 返回 IP 维度的定长键。
func authFailureIPKey(clientIP string) authFailureKey {
	return sha256.Sum256([]byte(clientIP))
}

// authFailureIPUserKey 返回 IP + 用户名维度的定长键，用户名大小写口径与登录查询一致。
func authFailureIPUserKey(clientIP, username string) authFailureKey {
	return sha256.Sum256([]byte(clientIP + "\x00" + strings.ToLower(username)))
}

// authFailureTelegramKey 返回 Telegram 账号维度的定长键。
func authFailureTelegramKey(telegramID int64) authFailureKey {
	return sha256.Sum256([]byte("telegram\x00" + strconv.FormatInt(telegramID, 10)))
}

// respondTooManyAttempts 返回统一的 429 响应，不透露账号是否存在。
func respondTooManyAttempts(c *gin.Context, wait time.Duration) {
	c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	c.JSON(http.StatusTooManyRequests, gin.H{"error": authTooManyAttemptsMessage})
}
