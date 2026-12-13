package auth

import (
	"context"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

type registrationTraceNotifier chan context.Context

func (registrationTraceNotifier) IsConfigured() bool { return true }

func (n registrationTraceNotifier) NotifyNewRegistration(ctx context.Context, _ notifier.RegistrationNotification) {
	n <- ctx
}

func TestRegistrationNotificationKeepsTraceAfterRequestCancellation(t *testing.T) {
	observed := make(registrationTraceNotifier, 1)
	service := &AuthService{notifier: observed}
	ctx, cancel := context.WithCancel(logging.WithNewTraceID(context.Background()))
	cancel()
	service.notifyNewRegistration(ctx, models.User{Username: "ember"}, "open")

	select {
	case got := <-observed:
		if got.Err() != nil || logging.TraceID(got) != logging.TraceID(ctx) {
			t.Fatalf("registration notification traceId=%q err=%v, want traceId=%q without cancellation", logging.TraceID(got), got.Err(), logging.TraceID(ctx))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("registration notification did not reach notifier")
	}
}
