package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
)

// TestNotifyRankingReportsActualOutcome 锁定无需重试的响应及脱敏日志，不以 HTTP 200 推断送达。
func TestNotifyRankingReportsActualOutcome(t *testing.T) {
	for _, tt := range []struct {
		name       string
		period     string
		body       string
		status     int
		err        error
		bodyError  error
		configured bool
		want       string
	}{
		{name: "daily_sent", period: "daily", body: `{"ok":true,"sent":true}`, configured: true, want: "outcome=sent"},
		{name: "weekly_sent", period: "weekly", body: `{"ok":true,"sent":true}`, configured: true, want: "outcome=sent"},
		{name: "no_target", body: `{"ok":true,"sent":false,"reason":"chat_not_configured"}`, configured: true, want: "outcome=skipped reason=chat_not_configured"},
		{name: "bot_not_configured", want: "outcome=skipped reason=bot_not_configured"},
		{name: "legacy_response", body: `{"ok":true}`, configured: true, want: "outcome=unconfirmed reason=invalid_response"},
		{name: "invalid_json", body: `private-response-body`, configured: true, want: "outcome=unconfirmed reason=invalid_response"},
		{name: "missing_ok", body: `{"sent":true}`, configured: true, want: "outcome=unconfirmed reason=invalid_response"},
		{name: "bot_rejected", body: `{"ok":false,"sent":true}`, configured: true, want: "outcome=unconfirmed reason=invalid_response"},
		{name: "unknown_skip_reason", body: `{"ok":true,"sent":false,"reason":"private-response-body"}`, configured: true, want: "outcome=unconfirmed reason=invalid_response"},
		{name: "unauthorized", status: http.StatusUnauthorized, body: `private-response-body`, configured: true, want: "outcome=unconfirmed reason=http_error status=401"},
		{name: "gateway_timeout", status: http.StatusGatewayTimeout, body: `private-response-body`, configured: true, want: "outcome=unconfirmed reason=http_error status=504"},
		{name: "network_error", err: errors.New("private-network-error"), configured: true, want: "outcome=unconfirmed reason=request_error"},
		{name: "timeout", err: context.DeadlineExceeded, configured: true, want: "outcome=unconfirmed reason=timeout"},
		{name: "response_body_timeout", bodyError: context.DeadlineExceeded, configured: true, want: "outcome=unconfirmed reason=timeout"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&output)
			t.Cleanup(func() { log.SetOutput(previous) })
			calls := 0
			period := tt.period
			if period == "" {
				period = "daily"
			}
			client := &BotNotifier{
				secret:          "private-secret",
				lastRefreshedAt: time.Now(),
				client: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
					calls++
					if request.Method != http.MethodPost || request.URL.Path != "/notify/ranking" {
						t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
					}
					if request.Header.Get("X-Internal-Secret") != "private-secret" || request.Header.Get("X-Request-Id") == "" {
						t.Fatal("missing notification authentication or request identity")
					}
					var payload RankingNotification
					if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload.BatchID != "batch_fixture" || payload.Period != period || payload.TotalDuration != 120 {
						t.Fatalf("unexpected ranking payload: %+v err=%v", payload, err)
					}
					if tt.err != nil {
						return nil, tt.err
					}
					status := tt.status
					if status == 0 {
						status = http.StatusOK
					}
					if tt.bodyError != nil {
						return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(iotest.ErrReader(tt.bodyError))}, nil
					}
					return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tt.body))}, nil
				})},
			}
			if tt.configured {
				client.botURL = "https://private-bot.example"
			}
			client.NotifyRanking(context.Background(), RankingNotification{BatchID: "batch_fixture", Period: period, TotalDuration: 120})
			wantCalls := 0
			if tt.configured {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Fatalf("calls=%d want=%d; notification must not retry", calls, wantCalls)
			}
			if !strings.Contains(output.String(), tt.want) {
				t.Fatalf("log=%q want %q", output.String(), tt.want)
			}
			if !strings.Contains(output.String(), `batchId="batch_fixture"`) {
				t.Fatal("notification log cannot be correlated with its saved batch")
			}
			for _, secret := range []string{"private-response-body", "private-network-error", "private-secret", "private-bot.example"} {
				if strings.Contains(output.String(), secret) {
					t.Fatalf("log leaked private fixture %q", secret)
				}
			}
		})
	}
}

// 用虚拟时钟验证重试间隔、上限及同批次请求体复用。
func TestNotifyRankingRetriesServerErrors(t *testing.T) {
	for _, tc := range []struct {
		name, period string
		statuses     []int
	}{
		{"recovered", "daily", []int{502, 200}},
		{"exhausted", "weekly", []int{500, 503, 502}},
		{"stop_on_auth_failure", "daily", []int{502, 401}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				calls := 0
				var firstBody, trace string
				client := newCapturingNotifier(func(req *http.Request) (*http.Response, error) {
					if calls >= len(tc.statuses) {
						t.Fatal("unexpected extra delivery")
					}
					if elapsed := time.Since(start); elapsed != time.Duration(calls)*10*time.Second {
						t.Fatalf("attempt %d at %v", calls+1, elapsed)
					}
					body, err := io.ReadAll(req.Body)
					if err != nil || len(body) == 0 {
						t.Fatalf("missing payload: %v", err)
					}
					if calls == 0 {
						firstBody, trace = string(body), req.Header.Get("X-Request-Id")
					}
					if string(body) != firstBody || trace == "" || req.Header.Get("X-Request-Id") != trace {
						t.Fatal("retry changed payload or trace")
					}
					resp := okResponse(`{"ok":true,"sent":true}`)
					resp.StatusCode = tc.statuses[calls]
					calls++
					return resp, nil
				})
				client.NotifyRanking(context.Background(), RankingNotification{BatchID: "fixture", Period: tc.period})
				if calls != len(tc.statuses) {
					t.Fatalf("got %d attempts, want %d", calls, len(tc.statuses))
				}
			})
		})
	}
}
