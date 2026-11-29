package p115

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"time"
)

const (
	uploadInfoCacheTTL      = 20 * time.Minute
	uploadInfoCacheCapacity = 256
)

type cachedUploadInfo struct {
	info      UploadInfo
	createdAt time.Time
	expiresAt time.Time
}

type uploadInfoFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	info    UploadInfo
	err     error
}

// uploadInfoCache 为 InitRapidUpload 提供进程内 UploadInfo 缓存与单飞合并，
// 按凭证指纹隔离不同账号及 Cookie 轮换，不保留明文 Cookie。
type uploadInfoCache struct {
	mu       sync.Mutex
	entries  map[[sha256.Size]byte]cachedUploadInfo
	flights  map[[sha256.Size]byte]*uploadInfoFlight
	ttl      time.Duration
	capacity int
}

// uploadInfoCacheKey 生成按账号与凭证隔离的缓存键，避免明文凭证滞留内存。
func uploadInfoCacheKey(credential Credential) [sha256.Size]byte {
	hash := sha256.New()
	for _, value := range []string{credential.AccountID, credential.Cookie, credential.AppType, credential.UserAgent} {
		_, _ = fmt.Fprintf(hash, "%d:%s", len(value), value)
	}
	var key [sha256.Size]byte
	copy(key[:], hash.Sum(nil))
	return key
}

// getOrFetch 优先返回未过期的缓存 UploadInfo；未命中时通过单飞并发合并拉取。
func (c *uploadInfoCache) getOrFetch(
	ctx context.Context,
	key [sha256.Size]byte,
	now func() time.Time,
	fetch func(context.Context) (UploadInfo, error),
) (UploadInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return UploadInfo{}, false, err
	}
	currentNow := now().UTC()
	c.mu.Lock()
	if entry, ok := c.entries[key]; ok {
		if !currentNow.Before(entry.createdAt) && currentNow.Before(entry.expiresAt) {
			c.mu.Unlock()
			return entry.info, true, nil
		}
		delete(c.entries, key)
	}
	flight := c.flights[key]
	if flight == nil {
		if c.flights == nil {
			c.flights = make(map[[sha256.Size]byte]*uploadInfoFlight)
		}
		// 共享拉取保留首个调用方的 trace 等上下文值，但不继承其取消；全部等待方离开时才取消。
		sharedCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cookieHTTPClientTimeout)
		flight = &uploadInfoFlight{done: make(chan struct{}), cancel: cancel}
		c.flights[key] = flight
		go c.runFlight(sharedCtx, key, flight, now, fetch)
	}
	flight.waiters++
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		flight.waiters--
		if flight.waiters == 0 {
			if c.flights[key] == flight {
				delete(c.flights, key)
			}
			flight.cancel()
		}
	}()

	select {
	case <-ctx.Done():
		return UploadInfo{}, false, ctx.Err()
	case <-flight.done:
		if err := ctx.Err(); err != nil {
			return UploadInfo{}, false, err
		}
		return flight.info, false, flight.err
	}
}

// runFlight 执行单飞拉取并在成功后写入缓存，失败结果不缓存。
func (c *uploadInfoCache) runFlight(
	ctx context.Context,
	key [sha256.Size]byte,
	flight *uploadInfoFlight,
	now func() time.Time,
	fetch func(context.Context) (UploadInfo, error),
) {
	defer flight.cancel()
	info, err := fetch(ctx)
	c.mu.Lock()
	flight.info, flight.err = info, err
	if err == nil {
		c.putLocked(key, info, now().UTC())
	}
	if c.flights[key] == flight {
		delete(c.flights, key)
	}
	close(flight.done)
	c.mu.Unlock()
}

// put 写入一条新的 UploadInfo 缓存记录，用于强制刷新后的回填。
func (c *uploadInfoCache) put(key [sha256.Size]byte, info UploadInfo, currentNow time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(key, info, currentNow.UTC())
}

// invalidate 主动清理指定凭证键的缓存条目。
func (c *uploadInfoCache) invalidate(key [sha256.Size]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (c *uploadInfoCache) putLocked(key [sha256.Size]byte, info UploadInfo, currentNow time.Time) {
	ttl := c.ttl
	if ttl <= 0 {
		ttl = uploadInfoCacheTTL
	}
	capacity := c.capacity
	if capacity <= 0 {
		capacity = uploadInfoCacheCapacity
	}
	if c.entries == nil {
		c.entries = make(map[[sha256.Size]byte]cachedUploadInfo)
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= capacity {
		c.evictLocked(currentNow, capacity)
	}
	c.entries[key] = cachedUploadInfo{
		info:      info,
		createdAt: currentNow,
		expiresAt: currentNow.Add(ttl),
	}
}

func (c *uploadInfoCache) evictLocked(currentNow time.Time, capacity int) {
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
