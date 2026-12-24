package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	logpkg "github.com/konghang/ember/backend/internal/logging"
)

// NotifyRanking 仅在 Bot 返回服务端错误时重试，网关超时和未收到响应时不补投。
func (n *BotNotifier) NotifyRanking(ctx context.Context, data RankingNotification) {
	ctx, traceID := logpkg.EnsureTraceID(ctx)
	for attempt := 1; attempt <= 3; attempt++ {
		if attempt > 1 {
			time.Sleep(10 * time.Second)
		}
		status := n.sendRanking(ctx, traceID, data, attempt)
		if status < 500 || status >= 600 || status == http.StatusGatewayTimeout {
			return
		}
	}
}

// 每次尝试独立关闭响应体并记录结果，同一榜单沿用批次和链路标识。
func (n *BotNotifier) sendRanking(ctx context.Context, traceID string, data RankingNotification, attempt int) (status int) {
	requestID := fmt.Sprintf("bot-notify-%d", n.requestSeq.Add(1))
	started := time.Now()
	outcome, reason := "unconfirmed", "invalid_payload"
	payloadSize := 0
	defer func() {
		// 不输出 URL、异常原文或响应体，避免通知配置与 Telegram Token 泄露。
		logpkg.InfoCtx(ctx, "[BotNotifier] endpoint=/notify/ranking event=notify.ranking batchId=%q period=%q requestId=%s outcome=%s reason=%s status=%d payloadSize=%d latency=%s attempt=%d",
			data.BatchID, data.Period, requestID, outcome, reason, status, payloadSize, time.Since(started), attempt)
	}()
	if !n.IsConfigured() {
		outcome, reason = "skipped", "bot_not_configured"
		return
	}
	n.mu.RLock()
	botURL := n.botURL
	n.mu.RUnlock()
	body, err := json.Marshal(data)
	if err != nil {
		return
	}
	payloadSize = len(body)
	reason = "invalid_request"
	req, err := http.NewRequest(http.MethodPost, botURL+"/notify/ranking", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Secret", n.secret)
	req.Header.Set("X-Request-Id", traceID)
	reason = "request_error"
	resp, err := n.client.Do(req)
	if err != nil {
		if os.IsTimeout(err) {
			reason = "timeout"
		}
		return
	}
	defer resp.Body.Close()
	status = resp.StatusCode
	reason = "http_error"
	if status != http.StatusOK {
		return
	}
	var result struct {
		OK     bool   `json:"ok"`
		Sent   *bool  `json:"sent"`
		Reason string `json:"reason"`
	}
	reason = "invalid_response"
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil {
		if os.IsTimeout(err) {
			reason = "timeout"
		}
		return
	}
	if !result.OK || result.Sent == nil {
		return
	}
	if *result.Sent {
		outcome, reason = "sent", ""
	} else if result.Reason == "chat_not_configured" {
		outcome, reason = "skipped", "chat_not_configured"
	}
	return status
}
