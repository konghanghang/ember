package subscription

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	moviepilotint "github.com/konghang/ember/backend/internal/integrations/moviepilot"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func TestOperatorCannotReviewOwnRequest(t *testing.T) {
	conn, mock, closeDB := newPendingRejectSQLMockDB(t)
	defer closeDB()
	withPendingRejectTestDB(t, conn)
	svc := &SubscriptionService{}
	ctx := permission.WithOperator(context.Background(), "user_1", "")
	for _, action := range []func() error{
		func() error { return svc.ApproveSubscription(ctx, "sub_1") },
		func() error { return svc.RejectSubscription(ctx, "sub_1", "reason") },
		func() error { return svc.RedispatchSubscription(ctx, "sub_1") },
		func() error { return svc.MarkSubscriptionIngestedAsAdmin(ctx, "sub_1") },
		func() error {
			_, err := svc.ManualDispatchSubscription(ctx, "sub_1", ManualDispatchRequest{})
			return err
		},
	} {
		mock.ExpectQuery(`SELECT .* FROM "subscriptions"`).WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "status"}).AddRow("sub_1", "user_1", models.SubscriptionPending))
		if err := action(); !errors.Is(err, permission.ErrProtectedTarget) {
			t.Fatalf("expected refusal before side effects: %v", err)
		}
	}
	restore := setPendingRejectClock(t, time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC))
	defer restore()
	mock.ExpectBegin()
	expectPendingRejectRow(mock, "pending_1", 2002, "2002", "sub_1")
	expectSubscriptionRow(mock, "sub_1", models.SubscriptionPending, nil)
	mock.ExpectRollback()
	if _, err := svc.CompletePendingReject(ctx, "pending_1", 2002, "2002", "reason"); !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type operatorMoviePilot struct {
	stubSubscriptionMoviePilotClient
}

func (s *operatorMoviePilot) SearchMediaCandidates(moviepilotint.SearchMediaRequest) (*moviepilotint.SearchMediaResponse, error) {
	return &moviepilotint.SearchMediaResponse{Candidates: []moviepilotint.SearchCandidate{{ID: "c", Payload: map[string]any{"key": "server"}}}}, nil
}

func TestOperatorOnlyDispatchesServerCandidate(t *testing.T) {
	defer (&stubFetchSubscriptionByID{subs: map[string]models.Subscription{"sub": {ID: "sub", UserID: "other", Status: models.SubscriptionApproved, Type: models.MediaMovie, TmdbID: "42"}}}).install()()
	defer (&stubPersistMpError{waitCalls: 1}).install()()
	ctx := permission.WithOperator(context.Background(), "operator", "")
	mp := &operatorMoviePilot{}
	dispatched := 0
	mp.dispatchFn = func(req moviepilotint.DownloadCandidateRequest) (*moviepilotint.DownloadCandidateResponse, error) {
		if req.CandidatePayload["key"] != "server" {
			t.Fatal("accepted payload from client")
		}
		dispatched++
		return &moviepilotint.DownloadCandidateResponse{Accepted: true}, nil
	}
	svc := &SubscriptionService{moviepilot: mp}
	resp, err := svc.ManualSearchSubscription(ctx, "sub", ManualSearchRequest{})
	if err != nil || resp.Candidates[0].Payload != nil {
		t.Fatal("operator must not receive raw payload", err)
	}
	req := ManualDispatchRequest{Candidate: &resp.Candidates[0], CandidatePayload: map[string]any{"key": "client"}}
	if _, err := svc.ManualDispatchSubscription(ctx, "sub", req); err != nil {
		t.Fatal(err)
	}
	req.Candidate.ID = "unknown"
	if _, err := svc.ManualDispatchSubscription(ctx, "sub", req); !errors.Is(err, ErrSubscriptionManualCandidate) || dispatched != 1 {
		t.Fatal(err, dispatched)
	}
}
