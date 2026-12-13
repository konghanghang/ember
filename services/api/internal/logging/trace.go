package logging

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"regexp"
	"strings"
)

type traceIDContextKey struct{}

// traceIDPattern 限定可接收的外部 traceId，防止日志注入与超长值。
var traceIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// NewTraceID 生成 16 位小写十六进制的随机 traceId。
func NewTraceID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Sprintf("logging: 生成 traceId 失败: %v", err))
	}
	return hex.EncodeToString(raw[:])
}

// ValidTraceID 判断外部传入的 traceId 是否可以采用。
func ValidTraceID(id string) bool {
	return traceIDPattern.MatchString(id)
}

// WithTraceID 返回携带 traceId 的上下文。
func WithTraceID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, traceIDContextKey{}, id)
}

// TraceID 读取上下文中的 traceId，没有时返回空串。
func TraceID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(traceIDContextKey{}).(string)
	return id
}

// EnsureTraceID 沿用上下文已有的 traceId，没有时生成一个并写入返回的上下文。
func EnsureTraceID(ctx context.Context) (context.Context, string) {
	if id := TraceID(ctx); id != "" {
		return ctx, id
	}
	id := NewTraceID()
	return WithTraceID(ctx, id), id
}

// WithNewTraceID 为一次独立运行（定时任务触发、worker 批次）生成新的 traceId，不沿用上下文已有的值。
func WithNewTraceID(ctx context.Context) context.Context {
	return WithTraceID(ctx, NewTraceID())
}

// InfoCtx 输出始终可见的应用日志，并追加上下文中的 traceId。
func InfoCtx(ctx context.Context, format string, args ...interface{}) {
	log.Print(appendTraceID(fmt.Sprintf(format, args...), TraceID(ctx)))
}

// DebugCtx 仅在 Debug 级别输出诊断日志，并追加上下文中的 traceId。
func DebugCtx(ctx context.Context, format string, args ...interface{}) {
	if DebugEnabled() {
		log.Print(appendTraceID(fmt.Sprintf(format, args...), TraceID(ctx)))
	}
}

// appendTraceID 把 traceId 追加到首行末尾，多行日志按首行检索时仍能命中；没有 traceId 时原样返回。
func appendTraceID(message, id string) string {
	if id == "" {
		return message
	}
	suffix := " traceId=" + id
	if index := strings.IndexByte(message, '\n'); index >= 0 {
		return message[:index] + suffix + message[index:]
	}
	return message + suffix
}
