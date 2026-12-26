package notifier

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	logpkg "github.com/konghang/ember/backend/internal/logging"
)

func TestResourcePointNotificationContracts(t *testing.T) {
	ctx := logpkg.WithTraceID(t.Context(), "abc123")
	var endpoint, body string
	n := newCapturingNotifier(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Internal-Secret") != "test-secret" || r.Header.Get("X-Request-Id") != "abc123" {
			t.Fatal("missing Bot transport contract")
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		endpoint, body = r.URL.Path, string(b)
		return okResponse(`{"ok":true,"sent":true}`), nil
	})
	input := ResourceSubmissionNotification{TelegramID: 123, SubmissionID: "fixture", Title: "示例", Status: "approved", AwardedPoints: 10, Balance: 10, ReviewNote: "仅供审核"}
	if err := n.NotifyResourceSubmission(ctx, input); err != nil || endpoint != "/notify/resource-submission" || body != `{"telegramId":123,"submissionId":"fixture","title":"示例","status":"approved","awardedPoints":10,"balance":10}` {
		t.Fatalf("base award payload mismatch: %v", err)
	}
	input.BonusPoints, input.AwardedPoints, input.Balance = 5, 15, 15
	if err := n.NotifyResourceSubmission(ctx, input); err != nil || !strings.Contains(body, `"bonusPoints":5`) || strings.Contains(body, "reviewNote") {
		t.Fatalf("wrong award breakdown: %v", err)
	}
	input.Status, input.ReviewNote = "rejected", "重复资源"
	if err := n.NotifyResourceSubmission(ctx, input); err != nil || !strings.Contains(body, `"reviewNote":"重复资源"`) || strings.Contains(body, "bonusPoints") || !strings.Contains(body, `"awardedPoints":0`) {
		t.Fatalf("wrong rejection: %v", err)
	}
	if err := n.NotifyHiddenLibraryExpiry(ctx, HiddenLibraryExpiryNotification{TelegramID: 123, GrantID: "grant", LibraryName: "测试库", ExpiresAt: "2030-02-01T15:22:33+08:00"}); err != nil || endpoint != "/notify/hidden-library-expiry" || body != `{"telegramId":123,"grantId":"grant","libraryName":"测试库","expiresAt":"2030-02-01T15:22:33+08:00"}` {
		t.Fatalf("wrong expiry: %v", err)
	}
}

func TestResourcePointNotificationFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"network", 0, ""}, {"bad gateway", 502, "private-provider-detail"}, {"replay redirect", 307, ""},
		{"invalid", 200, "not-json"}, {"skipped", 200, `{"ok":true,"sent":false,"error":"private-provider-detail"}`},
		{"refused", 200, `{"ok":false,"sent":true}`}, {"no receipt", 200, `{"ok":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			n := newCapturingNotifier(func(r *http.Request) (*http.Response, error) {
				calls++
				if tc.status == 0 {
					return nil, errors.New("private-provider-detail")
				}
				resp := okResponse(tc.body)
				resp.StatusCode = tc.status
				if tc.status == 307 {
					resp.Header.Set("Location", "https://other.example.org/notify")
				}
				return resp, nil
			})
			err := n.NotifyHiddenLibraryExpiry(t.Context(), HiddenLibraryExpiryNotification{TelegramID: 123, GrantID: "g", LibraryName: "测试库", ExpiresAt: "2030-02-01T15:22:33+08:00"})
			if err == nil || calls != 1 || strings.Contains(err.Error(), "private-provider-detail") {
				t.Fatalf("bad failure result calls=%d", calls)
			}
		})
	}
}

func TestResourcePointNotifierRejectsInvalidInput(t *testing.T) {
	n := newCapturingNotifier(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected transmission"); return nil, nil })
	if n.NotifyResourceSubmission(t.Context(), ResourceSubmissionNotification{Status: "pending"}) == nil {
		t.Fatal("non-final review sent")
	}
	if n.NotifyHiddenLibraryExpiry(t.Context(), HiddenLibraryExpiryNotification{TelegramID: 123, GrantID: "g", LibraryName: "库", ExpiresAt: "2030-01-01"}) == nil {
		t.Fatal("timezone missing")
	}
	n.botURL = ""
	if n.NotifyResourceSubmission(t.Context(), ResourceSubmissionNotification{TelegramID: 123, SubmissionID: "s", Title: "示例", Status: "approved", AwardedPoints: 10, Balance: 10}) == nil {
		t.Fatal("missing Bot reported as delivered")
	}
}
