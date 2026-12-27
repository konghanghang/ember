package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
	"time"

	logpkg "github.com/konghang/ember/backend/internal/logging"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestP115SeatNotification(t *testing.T) {
	var got string
	notifier := newCapturingNotifier(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/notify/p115-seat" || req.Header.Get("X-Internal-Secret") != "test-secret" {
			t.Fatal("unexpected seat notify request")
		}
		body, _ := io.ReadAll(req.Body)
		got = string(body)
		return okResponse(`{"ok":true,"sent":true}`), nil
	})
	notifier.NotifyP115Seat(context.Background(), P115SeatNotification{
		TelegramID: 123, Event: "joined", Recipient: "passenger",
	})
	if got != `{"telegramId":123,"event":"joined","recipient":"passenger"}` {
		t.Fatal("unexpected seat notify payload")
	}
}

func TestNotifierEventName(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{path: "/notify/subscription", want: "notify.subscription"},
		{path: "notify/payment", want: "notify.payment"},
		{path: "/", want: "unknown"},
	}

	for _, tt := range tests {
		if got := notifierEventName(tt.path); got != tt.want {
			t.Fatalf("notifierEventName(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}

// newCapturingNotifier 返回一个把请求交给 handle 的 BotNotifier，不发出真实请求。
func newCapturingNotifier(handle func(*http.Request) (*http.Response, error)) *BotNotifier {
	return &BotNotifier{
		botURL:          "https://bot.example.com",
		secret:          "test-secret",
		client:          &http.Client{Transport: roundTripFunc(handle)},
		lastRefreshedAt: time.Now().UTC(),
	}
}

func okResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestGroupJoinRequestCallback(t *testing.T) {
	for _, action := range []string{"approve", "decline"} {
		n := newCapturingNotifier(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/internal/group-verify/join-request" || r.Method != "POST" ||
				r.Header.Get("X-Internal-Secret") != "test-secret" || r.Header.Get("X-Request-Id") != "test-trace" {
				t.Fatal("入群审批回调地址或请求头错误")
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload) != 4 ||
				payload["chatId"] != float64(-100) || payload["telegramUserId"] != float64(42) ||
				payload["verificationId"] != "request-one" || payload["action"] != action {
				t.Fatal("入群审批请求未绑定实际群、申请人、验证单与动作")
			}
			return okResponse(`{"ok":true}`), nil
		})
		if err := n.NotifyGroupJoinRequest(logpkg.WithTraceID(t.Context(), "test-trace"), -100, 42, "request-one", action); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGroupJoinRequestFailsClosed(t *testing.T) {
	unused := newCapturingNotifier(func(*http.Request) (*http.Response, error) {
		t.Fatal("无效审批参数不得触发外部请求")
		return nil, nil
	})
	if err := unused.NotifyGroupJoinRequest(t.Context(), -100, 42, "request-one", "ban"); err == nil {
		t.Fatal("审批动作不能扩展为封禁")
	}
	unused.secret = ""
	if err := unused.NotifyGroupJoinRequest(t.Context(), -100, 42, "request-one", "decline"); err == nil {
		t.Fatal("未配置内部密钥时不应发送审批事件")
	}
	for _, status := range []int{200, 307, 502} {
		calls := 0
		n := newCapturingNotifier(func(r *http.Request) (*http.Response, error) {
			calls++
			res := okResponse(`{"ok":false,"error":"private-detail"}`)
			res.StatusCode = status
			res.Header.Set("Location", "/other")
			return res, nil
		})
		err := n.NotifyGroupJoinRequest(t.Context(), -100, 42, "request-one", "approve")
		if err == nil || strings.Contains(err.Error(), "private-detail") || calls != 1 {
			t.Fatalf("回调失败不得重试、跟随重定向或泄露响应，status=%d calls=%d", status, calls)
		}
	}
}

func TestBotNotifierSendsContextTraceIDAndSecretHeader(t *testing.T) {
	var captured []*http.Request
	notifier := newCapturingNotifier(func(req *http.Request) (*http.Response, error) {
		captured = append(captured, req)
		return okResponse(`{"ok":true,"sent":true}`), nil
	})
	ctx := logpkg.WithTraceID(context.Background(), "abc123")

	notifier.post(ctx, "/notify/payment", map[string]any{"paymentId": "pay_123"})
	if err := notifier.postAndDecode(ctx, "/notify/subscription", map[string]any{}, nil); err != nil {
		t.Fatalf("postAndDecode error: %v", err)
	}
	notifier.NotifyRanking(ctx, RankingNotification{BatchID: "batch_fixture", Period: "daily"})

	if len(captured) != 3 {
		t.Fatalf("captured %d requests, want 3", len(captured))
	}
	for _, req := range captured {
		if got := req.Header.Get("X-Internal-Secret"); got != "test-secret" {
			t.Fatalf("%s X-Internal-Secret = %q, want %q", req.URL.Path, got, "test-secret")
		}
		if got := req.Header.Get("X-Request-Id"); got != "abc123" {
			t.Fatalf("%s X-Request-Id = %q, want context traceId abc123", req.URL.Path, got)
		}
	}
}

func TestBotNotifierGeneratesTraceIDWhenContextHasNone(t *testing.T) {
	var headers []string
	notifier := newCapturingNotifier(func(req *http.Request) (*http.Response, error) {
		headers = append(headers, req.Header.Get("X-Request-Id"))
		return okResponse(`{"ok":true,"sent":true}`), nil
	})

	notifier.post(context.Background(), "/notify/payment", map[string]any{})
	_ = notifier.postAndDecode(context.Background(), "/notify/subscription", map[string]any{}, nil)
	notifier.NotifyRanking(context.Background(), RankingNotification{BatchID: "batch_fixture", Period: "daily"})

	if len(headers) != 3 {
		t.Fatalf("captured %d requests, want 3", len(headers))
	}
	for _, header := range headers {
		if len(header) != 16 || !logpkg.ValidTraceID(header) {
			t.Fatalf("X-Request-Id = %q, want generated 16 hex traceId", header)
		}
	}
}

func TestBotNotifierIgnoresContextCancellation(t *testing.T) {
	sent := false
	notifier := newCapturingNotifier(func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		sent = true
		return okResponse("ok"), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	notifier.post(ctx, "/notify/payment", map[string]any{})
	if !sent {
		t.Fatal("通知不应随调用方上下文取消而中断")
	}
}

func TestBotNotifierFailureLogKeepsRequestIDAndAppendsTraceID(t *testing.T) {
	var output bytes.Buffer
	previousOutput, previousFlags := log.Writer(), log.Flags()
	log.SetOutput(&output)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(previousOutput)
		log.SetFlags(previousFlags)
	})
	notifier := newCapturingNotifier(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})

	notifier.post(logpkg.WithTraceID(context.Background(), "abc123"), "/notify/payment", map[string]any{})

	line := strings.TrimSpace(output.String())
	if !strings.Contains(line, "[BotNotifier] 请求失败 endpoint=/notify/payment") ||
		!strings.Contains(line, "requestId=bot-notify-1 ") || !strings.HasSuffix(line, " traceId=abc123") {
		t.Fatalf("failure log=%q", line)
	}
}

func TestNotifyNewSubscriptionWithDeliveriesDecodesResponse(t *testing.T) {
	notifier := &BotNotifier{
		botURL: "https://bot.example.com",
		secret: "test-secret",
		client: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/notify/subscription" {
					t.Fatalf("unexpected path: %s", req.URL.Path)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body: io.NopCloser(strings.NewReader(`{
						"ok": true,
						"deliveries": [
							{"adminTelegramId":1001,"chatId":1001,"messageId":77,"hasPhoto":true,"deliveryStatus":"sent"}
						]
					}`)),
					Header: make(http.Header),
				}, nil
			}),
		},
		lastRefreshedAt: time.Now().UTC(),
	}

	deliveries, err := notifier.NotifyNewSubscriptionWithDeliveries(context.Background(), SubscriptionNotification{ID: "sub_123"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(deliveries) != 1 {
		t.Fatalf("expected 1 delivery, got %d", len(deliveries))
	}
	if deliveries[0].AdminTelegramID != 1001 || deliveries[0].MessageID == nil || *deliveries[0].MessageID != 77 {
		t.Fatalf("unexpected delivery: %+v", deliveries[0])
	}
}

func TestNotifySubscriptionAutoApprovedUsesDedicatedEndpoint(t *testing.T) {
	var capturedPath string
	notifier := &BotNotifier{
		botURL: "https://bot.example.com",
		secret: "test-secret",
		client: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				capturedPath = req.URL.Path
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
					Header:     make(http.Header),
				}, nil
			}),
		},
		lastRefreshedAt: time.Now().UTC(),
	}

	notifier.NotifySubscriptionAutoApproved(context.Background(), SubscriptionAutoApprovedNotification{
		ID:           "sub_auto_1",
		UserName:     "ember",
		Type:         "MOVIE",
		Name:         "Inception",
		TmdbID:       "27205",
		PlanGroupKey: "VIP_A",
		DailyLimit:   2,
	})

	if capturedPath != "/notify/subscription-auto-approved" {
		t.Fatalf("expected dedicated auto-approved endpoint, got %s", capturedPath)
	}
}
