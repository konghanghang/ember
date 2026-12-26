package playbacksource

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	redis "github.com/redis/go-redis/v9"
)

const (
	// SourceP115Transfer 表示本次会话经 115 首次秒传/转存获得直链。
	SourceP115Transfer = "p115_transfer"
	// SourceP115Reuse 表示本次会话复用播放账号已有 115 文件或短期直链缓存。
	SourceP115Reuse = "p115_reuse"
	// SourceLocal 表示由 Gateway 本地媒体源硬盘直出。
	SourceLocal = "local"
	// SourceEmbySTRM 表示回退或直连 Emby 的 STRM 条目。
	SourceEmbySTRM = "emby_strm"
	// SourceEmbyDirect 表示回退或直连 Emby 原服的普通媒体条目。
	SourceEmbyDirect = "emby_direct"
)

const (
	redisKeyPrefix      = "ember:playback_source:v1:"
	defaultTTL          = 10 * time.Minute
	redisCommandTimeout = 500 * time.Millisecond
)

// Key 唯一标识一个活跃播放会话对应的用户、设备与媒体条目。
type Key struct {
	EmbyUserID string
	DeviceID   string
	ItemID     string
}

// normalized 返回裁剪空白后的规范键，缺 EmbyUserID 或 ItemID 时视为无效。
func (k Key) normalized() (Key, bool) {
	out := Key{
		EmbyUserID: strings.TrimSpace(k.EmbyUserID),
		DeviceID:   strings.TrimSpace(k.DeviceID),
		ItemID:     strings.TrimSpace(k.ItemID),
	}
	if out.EmbyUserID == "" || out.ItemID == "" {
		return Key{}, false
	}
	return out, true
}

func (k Key) redisKey() string {
	return redisKeyPrefix + k.EmbyUserID + ":" + k.DeviceID + ":" + k.ItemID
}

// Record 保存网关在视频决策时写入的播放来源摘要，供管理后台「正在播放」展示。
type Record struct {
	AccountRef    string `json:"-"`
	Source        string `json:"source"`
	AccountOwner  string `json:"accountOwner,omitempty"`
	CacheHit      bool   `json:"cacheHit,omitempty"`
	UpdatedAtUnix int64  `json:"updatedAtUnix,omitempty"`
}

// redisRecord 仅在网关侧比较账号及凭证版本摘要，API 批量读取不携带该字段。
type redisRecord struct {
	Record
	AccountRef string `json:"accountRef,omitempty"`
}

// Store 抽象播放来源的短生命周期读写接口，Gateway 负责写入/续期/清理，API 负责批量读取。
type Store interface {
	Record(ctx context.Context, key Key, record Record) error
	Refresh(ctx context.Context, key Key) error
	Delete(ctx context.Context, key Key) error
	BatchGet(ctx context.Context, keys []Key) (map[Key]Record, error)
}

// NoopStore 在未配置 Redis 或测试未注入存储时使用，保持播放与会话查询完全可用。
type NoopStore struct{}

func (NoopStore) Record(context.Context, Key, Record) error { return nil }
func (NoopStore) Refresh(context.Context, Key) error        { return nil }
func (NoopStore) Delete(context.Context, Key) error         { return nil }
func (NoopStore) BatchGet(context.Context, []Key) (map[Key]Record, error) {
	return map[Key]Record{}, nil
}

// RedisStore 基于 Redis 维护跨容器共享的播放来源标记，所有操作带短超时并允许上层 fail-open。
type RedisStore struct {
	client *redis.Client
	ttl    time.Duration
	now    func() time.Time
}

// NewRedisStore 构造绑定既有 Redis 客户端的播放来源存储。
func NewRedisStore(client *redis.Client) *RedisStore {
	if client == nil {
		return nil
	}
	return &RedisStore{
		client: client,
		ttl:    defaultTTL,
		now:    time.Now,
	}
}

// NewRedisStoreFromURL 从 REDIS_URL 初始化独立的轻量 Redis 客户端；未配置或非法时返回 NoopStore。
func NewRedisStoreFromURL(rawURL string) (Store, io.Closer) {
	if rawURL == "" || strings.TrimSpace(rawURL) != rawURL {
		return NoopStore{}, nil
	}
	options, err := redis.ParseURL(rawURL)
	if err != nil {
		return NoopStore{}, nil
	}
	options.DialTimeout = redisCommandTimeout
	options.ReadTimeout = redisCommandTimeout
	options.WriteTimeout = redisCommandTimeout
	options.ContextTimeoutEnabled = true
	options.MaxRetries = -1
	client := redis.NewClient(options)
	return NewRedisStore(client), client
}

// Record 写入播放来源并重置 TTL。
// 若同会话已记录为 SourceP115Transfer，后续 Range 命中 SourceP115Reuse 时保留首次转存主标签，
// 仅更新 CacheHit 与时间戳，避免正在播放卡片在起播数秒内从「首次转存」跳变为「复用」。
func (s *RedisStore) Record(ctx context.Context, key Key, record Record) error {
	if s == nil || s.client == nil {
		return nil
	}
	normalized, ok := key.normalized()
	if !ok || strings.TrimSpace(record.Source) == "" {
		return nil
	}
	record.Source = strings.TrimSpace(record.Source)
	record.AccountOwner = strings.TrimSpace(record.AccountOwner)
	record.UpdatedAtUnix = s.now().Unix()

	redisKey := normalized.redisKey()
	if record.Source == SourceP115Reuse {
		raw, err := s.client.Get(ctx, redisKey).Bytes()
		if err == nil {
			var existing redisRecord
			// 上下车或换绑后，即使同设备继续播放同一条目，也不能继承旧来源的转存标记。
			if json.Unmarshal(raw, &existing) == nil && existing.Source == SourceP115Transfer &&
				record.AccountRef != "" && existing.AccountRef == record.AccountRef && record.AccountOwner == existing.AccountOwner {
				record.Source = SourceP115Transfer
			}
		} else if !errors.Is(err, redis.Nil) {
			return err
		}
	}

	payload, err := json.Marshal(redisRecord{Record: record, AccountRef: record.AccountRef})
	if err != nil {
		return err
	}
	return s.client.Set(ctx, redisKey, payload, s.ttl).Err()
}

// Refresh 在 Emby Playing/Progress 事件成功转发后为来源标记续期。
func (s *RedisStore) Refresh(ctx context.Context, key Key) error {
	if s == nil || s.client == nil {
		return nil
	}
	normalized, ok := key.normalized()
	if !ok {
		return nil
	}
	return s.client.Expire(ctx, normalized.redisKey(), s.ttl).Err()
}

// Delete 在 Emby Stopped 事件成功转发后清理来源标记，确保下次起播重新判断首次转存或复用。
func (s *RedisStore) Delete(ctx context.Context, key Key) error {
	if s == nil || s.client == nil {
		return nil
	}
	normalized, ok := key.normalized()
	if !ok {
		return nil
	}
	return s.client.Del(ctx, normalized.redisKey()).Err()
}

// BatchGet 一次 MGET 批量读取多个活跃会话的播放来源标记；坏 JSON 自动忽略。
func (s *RedisStore) BatchGet(ctx context.Context, keys []Key) (map[Key]Record, error) {
	result := make(map[Key]Record)
	if s == nil || s.client == nil || len(keys) == 0 {
		return result, nil
	}

	uniqueKeys := make([]Key, 0, len(keys))
	redisKeys := make([]string, 0, len(keys))
	seen := make(map[Key]struct{}, len(keys))
	for _, key := range keys {
		normalized, ok := key.normalized()
		if !ok {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		uniqueKeys = append(uniqueKeys, normalized)
		redisKeys = append(redisKeys, normalized.redisKey())
	}
	if len(redisKeys) == 0 {
		return result, nil
	}

	values, err := s.client.MGet(ctx, redisKeys...).Result()
	if err != nil {
		return nil, err
	}
	for index, value := range values {
		raw, ok := value.(string)
		if !ok || raw == "" {
			continue
		}
		var record Record
		if err := json.Unmarshal([]byte(raw), &record); err != nil || record.Source == "" {
			continue
		}
		result[uniqueKeys[index]] = record
	}
	return result, nil
}
