package p115account

import (
	"context"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

type recordingAlertSink struct {
	events  []AccountAlertEvent
	traceID string
}

func (r *recordingAlertSink) AccountStatusChanged(ctx context.Context, event AccountAlertEvent) {
	r.traceID = logging.TraceID(ctx)
	r.events = append(r.events, event)
}

func alertTestAccount(previous models.P115AccountStatus, owner string) ActiveAccountCredential {
	return ActiveAccountCredential{
		Role: models.P115AccountRolePlayback,
		runtimeRef: runtimeCredentialRef{
			accountID: "pb-1", expectedCiphertext: "encrypted:cookie", expectedUpdatedAt: time.Now().UTC(),
			previousStatus: previous, ownerUserID: owner, alias: "播放账号A",
		},
	}
}

func TestReportRuntimeHealthEmitsAlertOnlyWhenEnteringProblemStatus(t *testing.T) {
	now := time.Date(2026, 12, 9, 5, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		previous  models.P115AccountStatus
		outcome   RuntimeHealthOutcome
		wantAlert bool
		wantCode  string
	}{
		{"active to expired", models.P115AccountStatusActive, RuntimeHealthCredentialRejected, true, "credential_rejected"},
		{"active to error", models.P115AccountStatusActive, RuntimeHealthProviderProtocol, true, "provider_protocol_error"},
		{"active to cooling", models.P115AccountStatusActive, RuntimeHealthProviderRateLimited, true, "provider_rate_limited"},
		{"error stays error", models.P115AccountStatusError, RuntimeHealthProviderProtocol, false, ""},
		{"cooling stays cooling", models.P115AccountStatusCoolingDown, RuntimeHealthProviderRateLimited, false, ""},
		{"cooling to expired", models.P115AccountStatusCoolingDown, RuntimeHealthCredentialRejected, true, "credential_rejected"},
		{"recovery is silent", models.P115AccountStatusExpired, RuntimeHealthSucceeded, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := &recordingAlertSink{}
			service := newServiceWithDependencies(&runtimeHealthStore{}, fakeCredentialCipher{})
			service.now = func() time.Time { return now }
			service.SetAlertSink(sink)

			if err := service.ReportRuntimeHealth(logging.WithTraceID(t.Context(), "alert-trigger"), alertTestAccount(tc.previous, "user-9"), tc.outcome); err != nil {
				t.Fatalf("ReportRuntimeHealth error: %v", err)
			}
			if !tc.wantAlert {
				if len(sink.events) != 0 {
					t.Fatalf("unexpected alert: %+v", sink.events)
				}
				return
			}
			if len(sink.events) != 1 {
				t.Fatalf("want exactly one alert, got %+v", sink.events)
			}
			if sink.traceID != "alert-trigger" {
				t.Fatalf("alert traceId=%q", sink.traceID)
			}
			event := sink.events[0]
			want := AccountAlertEvent{
				AccountID: "pb-1", Alias: "播放账号A", Role: models.P115AccountRolePlayback, OwnerUserID: "user-9",
				Status: event.Status, ReasonCode: tc.wantCode, OccurredAt: now,
			}
			if event != want {
				t.Fatalf("event = %+v, want %+v", event, want)
			}
		})
	}
}

func TestReportRuntimeHealthDoesNotAlertWhenWriteLoses(t *testing.T) {
	sink := &recordingAlertSink{}
	service := newServiceWithDependencies(&runtimeHealthStore{mutationErr: ErrRuntimeStateChanged}, fakeCredentialCipher{})
	service.SetAlertSink(sink)

	_ = service.ReportRuntimeHealth(context.Background(), alertTestAccount(models.P115AccountStatusActive, ""), RuntimeHealthCredentialRejected)
	if len(sink.events) != 0 {
		t.Fatalf("losing CAS writer must not alert: %+v", sink.events)
	}
}

func TestReportRuntimeHealthWithoutSinkStillPersists(t *testing.T) {
	store := &runtimeHealthStore{}
	service := newServiceWithDependencies(store, fakeCredentialCipher{})
	if err := service.ReportRuntimeHealth(context.Background(), alertTestAccount(models.P115AccountStatusActive, ""), RuntimeHealthCredentialRejected); err != nil {
		t.Fatalf("ReportRuntimeHealth error: %v", err)
	}
	if store.mutationCalls != 1 {
		t.Fatalf("health write must still happen without alert sink")
	}
}

func TestRuntimeRefCapturesAlertContext(t *testing.T) {
	owner := "user-9"
	ref := runtimeRefForAccount(&models.P115Account{
		ID: "pb-1", Alias: "播放账号A", OwnerUserID: &owner, Status: models.P115AccountStatusCoolingDown, UpdatedAt: time.Now(),
	}, "encrypted:cookie")
	if ref.previousStatus != models.P115AccountStatusCoolingDown || ref.ownerUserID != owner || ref.alias != "播放账号A" {
		t.Fatalf("runtime ref missing alert context: %+v", ref)
	}
}
