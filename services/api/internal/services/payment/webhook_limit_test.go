package payment

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"testing"
)

// TestHandleWebhookRejectsOversizedBody 保护超限请求在验签和落库前被拒绝，边界大小仍进入验签。
func TestHandleWebhookRejectsOversizedBody(t *testing.T) {
	t.Setenv("STRIPE_WEBHOOK_SECRET", "whsec_limit")
	for size, want := range map[int]error{
		stripeWebhookMaxBodyBytes:     ErrStripeWebhookInvalid,
		stripeWebhookMaxBodyBytes + 1: ErrStripeWebhookTooLarge,
	} {
		req := httptest.NewRequest("POST", "/webhooks/stripe", bytes.NewReader(make([]byte, size)))
		if err := (&PaymentService{}).HandleWebhook(context.Background(), req); !errors.Is(err, want) {
			t.Fatalf("size=%d err=%v, want %v", size, err, want)
		}
	}
}
