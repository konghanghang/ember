package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
)

func TestJoinRequestInvalidEventsRejectedBeforeService(t *testing.T) {
	h := &TelegramModerationHandler{}
	for _, tc := range []struct {
		handle gin.HandlerFunc
		body   string
	}{
		{h.InternalCreateJoinRequest, `{"chatId":-100,"telegramUserId":42,"requestedAt":100}`},
		{h.InternalDeliverJoinRequest, `{"id":"one","telegramUserId":42}`},
		{h.InternalConfirmJoinRequest, `{"id":"one","telegramUserId":42}`},
		{h.InternalObserveJoinMember, `{"chatId":-100,"telegramUserId":42,"eventAt":100,"updateId":20}`},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		tc.handle(c)
		if w.Code != 400 {
			t.Fatalf("incomplete event status=%d", w.Code)
		}
	}
}

func TestJoinRequestHTTPResult(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{nil, 200},
		{telegrampkg.ErrGroupVerificationNotFound, 404},
		{telegrampkg.ErrGroupVerificationExpired, 410},
		{telegrampkg.ErrGroupVerificationCompleted, 409},
		{telegrampkg.ErrGroupVerificationUserMismatch, 403},
		{telegrampkg.ErrJoinRequestDisabled, 403},
		{telegrampkg.ErrJoinRequestUnknown, 502},
		{fmt.Errorf("storage"), 500},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(`{"id":"one"}`))
		handleJoinRequest(c, func(_ context.Context, in map[string]string) (*telegrampkg.JoinRequestResult, error) {
			if in["id"] != "one" {
				t.Fatal("missing verification identifier")
			}
			if tc.err != nil {
				return nil, fmt.Errorf("private-detail: %w", tc.err)
			}
			return &telegrampkg.JoinRequestResult{Status: "join_confirm"}, nil
		})
		var out struct {
			Data  *telegrampkg.JoinRequestResult
			Error string
		}
		if w.Code != tc.want || json.Unmarshal(w.Body.Bytes(), &out) != nil || strings.Contains(w.Body.String(), "private-detail") {
			t.Fatalf("invalid response status=%d want=%d", w.Code, tc.want)
		}
		if tc.err == nil && (out.Data == nil || out.Data.Status != "join_confirm") || tc.err != nil && out.Error == "" {
			t.Fatalf("invalid result envelope for %d", tc.want)
		}
	}
}
