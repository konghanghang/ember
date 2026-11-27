package p115

import (
	"crypto/sha256"
	"fmt"
	"sync"
	"time"
)

const (
	sourceDownloadURLSafetyMargin  = 30 * time.Second
	sourceDownloadURLMaxTTL        = 5 * time.Minute
	sourceDownloadURLCacheCapacity = 512
)

type cachedSourceDownloadURL struct {
	result    DownloadURLResult
	createdAt time.Time
	expiresAt time.Time
}

// sourceDownloadURLCache 仅在同进程 HashFileRange 源站 Range 读取间短期复用签名下载链接，
// 避免同一次冷转存中 preID 与 challenge 连续两次调用 GetDownloadURL。
type sourceDownloadURLCache struct {
	mu       sync.Mutex
	entries  map[[sha256.Size]byte]cachedSourceDownloadURL
	capacity int
}

// sourceDownloadURLCacheKey 按源账号凭证、pickcode 与 User-Agent 隔离缓存键，不保留明文 Cookie。
func sourceDownloadURLCacheKey(credential Credential, pickCode, userAgent string) [sha256.Size]byte {
	hash := sha256.New()
	for _, value := range []string{
		credential.AccountID,
		credential.Cookie,
		credential.AppType,
		credential.UserAgent,
		pickCode,
		userAgent,
	} {
		_, _ = fmt.Fprintf(hash, "%d:%s", len(value), value)
	}
	var key [sha256.Size]byte
	copy(key[:], hash.Sum(nil))
	return key
}

// get 返回仍在安全余量内的缓存下载链接；已过期或时钟回拨时立即清理并返回未命中。
func (c *sourceDownloadURLCache) get(key [sha256.Size]byte, now time.Time) (DownloadURLResult, bool) {
	currentNow := now.UTC()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return DownloadURLResult{}, false
	}
	if currentNow.Before(entry.createdAt) ||
		!currentNow.Before(entry.expiresAt) ||
		!currentNow.Add(sourceDownloadURLSafetyMargin).Before(entry.result.ExpiresAt) {
		delete(c.entries, key)
		return DownloadURLResult{}, false
	}
	return entry.result, true
}

// put 按 URL 自带过期时间减去安全余量并封顶于短期上限写入缓存；已临近过期的链接不缓存。
func (c *sourceDownloadURLCache) put(key [sha256.Size]byte, result DownloadURLResult, now time.Time) {
	currentNow := now.UTC()
	deadline := result.ExpiresAt.Add(-sourceDownloadURLSafetyMargin)
	if maxDeadline := currentNow.Add(sourceDownloadURLMaxTTL); deadline.After(maxDeadline) {
		deadline = maxDeadline
	}
	if !deadline.After(currentNow) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	capacity := c.capacity
	if capacity <= 0 {
		capacity = sourceDownloadURLCacheCapacity
	}
	if c.entries == nil {
		c.entries = make(map[[sha256.Size]byte]cachedSourceDownloadURL)
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= capacity {
		c.evictLocked(currentNow, capacity)
	}
	c.entries[key] = cachedSourceDownloadURL{
		result:    result,
		createdAt: currentNow,
		expiresAt: deadline,
	}
}

// invalidate 清理指定源文件的缓存下载链接，用于 CDN 拒绝或过期后的重签回退。
func (c *sourceDownloadURLCache) invalidate(key [sha256.Size]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (c *sourceDownloadURLCache) evictLocked(currentNow time.Time, capacity int) {
	for k, entry := range c.entries {
		if currentNow.Before(entry.createdAt) || !currentNow.Before(entry.expiresAt) {
			delete(c.entries, k)
		}
	}
	for len(c.entries) >= capacity {
		var oldestKey [sha256.Size]byte
		var oldestTime time.Time
		first := true
		for k, entry := range c.entries {
			if first || entry.createdAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = entry.createdAt
				first = false
			}
		}
		delete(c.entries, oldestKey)
	}
}
