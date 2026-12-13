package account

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

func TestEmbyCompensationEnqueueRejectsInvalidInputBeforeDB(t *testing.T) {
	tests := []struct {
		name    string
		op      models.FailedEmbyAsyncOp
		wantErr string
	}{
		{
			name: "empty origin",
			op: models.FailedEmbyAsyncOp{
				Origin:     " ",
				EmbyUserID: "emby_user_1",
				Action:     models.FailedEmbyActionUnban,
			},
			wantErr: "origin",
		},
		{
			name: "unknown origin",
			op: models.FailedEmbyAsyncOp{
				Origin:     models.FailedEmbyAsyncOpOrigin("manual_unban"),
				EmbyUserID: "emby_user_1",
				Action:     models.FailedEmbyActionUnban,
			},
			wantErr: "origin",
		},
		{
			name: "empty emby user id",
			op: models.FailedEmbyAsyncOp{
				Origin:     models.FailedEmbyOriginPaymentUnban,
				EmbyUserID: " ",
				Action:     models.FailedEmbyActionUnban,
			},
			wantErr: "embyUserId",
		},
		{
			name: "empty action",
			op: models.FailedEmbyAsyncOp{
				Origin:     models.FailedEmbyOriginPaymentUnban,
				EmbyUserID: "emby_user_1",
				Action:     " ",
			},
			wantErr: "action",
		},
		{
			name: "unknown action",
			op: models.FailedEmbyAsyncOp{
				Origin:     models.FailedEmbyOriginPaymentUnban,
				EmbyUserID: "emby_user_1",
				Action:     models.FailedEmbyAsyncOpAction("enable"),
			},
			wantErr: "action",
		},
	}

	compensation := NewEmbyCompensation(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := compensation.Enqueue(context.Background(), tt.op)
			if err == nil {
				t.Fatalf("expected validation error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error to mention %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestEmbyCompensationEnqueueAppliesDefaultBackoff(t *testing.T) {
	now := time.Date(2026, 6, 16, 12, 0, 0, 0, time.UTC)
	var captured models.FailedEmbyAsyncOp

	compensation := NewEmbyCompensation(nil)
	compensation.now = func() time.Time { return now }
	compensation.createOp = func(_ context.Context, op models.FailedEmbyAsyncOp) error {
		captured = op
		return nil
	}

	err := compensation.Enqueue(context.Background(), models.FailedEmbyAsyncOp{
		Origin:      models.FailedEmbyOriginPaymentUnban,
		OriginRefID: "payment_1",
		EmbyUserID:  "emby_user_1",
		Action:      models.FailedEmbyActionUnban,
	})
	if err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}

	wantNextAttemptAt := now.Add(30 * time.Second)
	if !captured.NextAttemptAt.Equal(wantNextAttemptAt) {
		t.Fatalf("NextAttemptAt mismatch: want %s got %s", wantNextAttemptAt, captured.NextAttemptAt)
	}
}

func TestEmbyCompensationMarkFailureAppliesBackoffAndTruncatesError(t *testing.T) {
	now := time.Date(2026, 6, 16, 13, 0, 0, 0, time.UTC)
	longErr := strings.Repeat("x", maxLastErrorLength+20)
	var capturedID string
	var capturedUpdates map[string]interface{}

	compensation := NewEmbyCompensation(nil)
	compensation.now = func() time.Time { return now }
	compensation.updateOpFailure = func(_ context.Context, id string, updates map[string]interface{}) error {
		capturedID = id
		capturedUpdates = updates
		return nil
	}

	compensation.markFailure(context.Background(), models.FailedEmbyAsyncOp{
		ID:          "op_1",
		Origin:      models.FailedEmbyOriginPaymentUnban,
		OriginRefID: "payment_1",
		EmbyUserID:  "emby_user_1",
		Action:      models.FailedEmbyActionUnban,
		Retries:     1,
	}, errors.New(longErr))

	if capturedID != "op_1" {
		t.Fatalf("expected op id op_1, got %q", capturedID)
	}
	if capturedUpdates["retries"] != 2 {
		t.Fatalf("expected retries=2, got %#v", capturedUpdates["retries"])
	}
	wantNextAttemptAt := now.Add(2 * time.Minute)
	if got, ok := capturedUpdates["next_attempt_at"].(time.Time); !ok || !got.Equal(wantNextAttemptAt) {
		t.Fatalf("next_attempt_at mismatch: want %s got %#v", wantNextAttemptAt, capturedUpdates["next_attempt_at"])
	}
	lastError, ok := capturedUpdates["last_error"].(string)
	if !ok {
		t.Fatalf("expected last_error string, got %#v", capturedUpdates["last_error"])
	}
	if len(lastError) != maxLastErrorLength {
		t.Fatalf("expected last_error length %d, got %d", maxLastErrorLength, len(lastError))
	}
	if got, ok := capturedUpdates["updated_at"].(time.Time); !ok || !got.Equal(now) {
		t.Fatalf("updated_at mismatch: want %s got %#v", now, capturedUpdates["updated_at"])
	}
}

// TestEmbyCompensationNotifiesAdminOnceWhenRetriesExceedLimit 保护超限告警只在越过上限的那一次发出，且不携带原始错误。
func TestEmbyCompensationNotifiesAdminOnceWhenRetriesExceedLimit(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 6, 18, 13, 0, 0, 0, time.UTC)
	queuedAt := time.Date(2026, 6, 16, 5, 30, 0, 0, time.UTC)

	for _, tc := range []struct {
		name       string
		retries    int
		wantNotify bool
	}{
		{name: "below limit", retries: maxRetries - 1, wantNotify: false},
		{name: "crossing limit", retries: maxRetries, wantNotify: true},
		{name: "already over limit", retries: maxRetries + 1, wantNotify: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var alerts []notifierint.EmbyCompensationAlertNotification
			compensation := NewEmbyCompensation(nil)
			compensation.now = func() time.Time { return now }
			compensation.location = func() *time.Location { return loc }
			compensation.updateOpFailure = func(context.Context, string, map[string]interface{}) error { return nil }
			ctx, cancel := context.WithCancel(logging.WithNewTraceID(context.Background()))
			defer cancel()
			compensation.notifyExhausted = func(got context.Context, data notifierint.EmbyCompensationAlertNotification) {
				if logging.TraceID(got) != logging.TraceID(ctx) || got.Done() != nil {
					t.Fatalf("alert traceId=%q, want detached traceId=%q", logging.TraceID(got), logging.TraceID(ctx))
				}
				alerts = append(alerts, data)
			}

			compensation.markFailure(ctx, models.FailedEmbyAsyncOp{
				ID:          "op_1",
				Origin:      models.FailedEmbyOriginRegisterCleanup,
				OriginRefID: "emby_user_1",
				EmbyUserID:  "emby_user_1",
				Action:      models.FailedEmbyActionDelete,
				Payload:     registerCleanupPayload("alice"),
				Retries:     tc.retries,
				CreatedAt:   queuedAt,
			}, errors.New("emby response body: secret detail"))

			if !tc.wantNotify {
				if len(alerts) != 0 {
					t.Fatalf("expected no alert, got %+v", alerts)
				}
				return
			}
			want := notifierint.EmbyCompensationAlertNotification{
				Action:     "delete",
				EmbyUserID: "emby_user_1",
				Username:   "alice",
				Retries:    maxRetries + 1,
				QueuedAt:   "2026-06-16 13:30:00",
			}
			if len(alerts) != 1 || alerts[0] != want {
				t.Fatalf("alerts = %+v, want %+v", alerts, want)
			}
		})
	}
}

// TestEmbyCompensationEnqueueRegisterCleanupRecordsUsername 保护注册清理任务带上用户名，供超限告警展示。
func TestEmbyCompensationEnqueueRegisterCleanupRecordsUsername(t *testing.T) {
	var created models.FailedEmbyAsyncOp
	compensation := NewEmbyCompensation(nil)
	compensation.createOp = func(_ context.Context, op models.FailedEmbyAsyncOp) error {
		created = op
		return nil
	}

	if err := compensation.EnqueueRegisterCleanup(context.Background(), "emby_user_1", " alice "); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if created.Origin != models.FailedEmbyOriginRegisterCleanup || created.Action != models.FailedEmbyActionDelete ||
		created.OriginRefID != "emby_user_1" || created.EmbyUserID != "emby_user_1" {
		t.Fatalf("unexpected op: %+v", created)
	}
	if got := payloadUsername(created.Payload); got != "alice" {
		t.Fatalf("payload username = %q, want alice", got)
	}
	if got := payloadUsername(nil); got != "" {
		t.Fatalf("nil payload username = %q, want empty", got)
	}
}

// TestEmbyCompensationCancellationPersistsFinishedOpOnly 保护中断时已执行条目正常回写，未执行条目不被改动。
func TestEmbyCompensationCancellationPersistsFinishedOpOnly(t *testing.T) {
	for _, execErr := range []error{nil, errors.New("emby unavailable")} {
		ctx, cancel := context.WithCancel(context.Background())
		executed, deleted, failed := 0, 0, 0
		c := &EmbyCompensation{
			now: time.Now,
			executeOp: func(context.Context, models.FailedEmbyAsyncOp) error {
				executed++
				cancel()
				return execErr
			},
			deleteOp: func(writeCtx context.Context, _ string) error {
				deleted++
				return writeCtx.Err()
			},
			updateOpFailure: func(writeCtx context.Context, _ string, _ map[string]interface{}) error {
				failed++
				return writeCtx.Err()
			},
		}
		result, err := c.processOps(ctx, []models.FailedEmbyAsyncOp{{ID: "a"}, {ID: "b"}})
		if !errors.Is(err, context.Canceled) || executed != 1 || deleted+failed != 1 {
			t.Fatalf("execErr=%v err=%v executed=%d deleted=%d failed=%d", execErr, err, executed, deleted, failed)
		}
		if execErr == nil && result.Processed != 1 || execErr != nil && result.Failed != 1 {
			t.Fatalf("execErr=%v result=%+v", execErr, result)
		}
	}
}
