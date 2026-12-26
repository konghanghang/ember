package mediagap

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	moviepilotint "github.com/konghang/ember/backend/internal/integrations/moviepilot"
	"github.com/konghang/ember/backend/internal/models"
)

func TestOperatorGapCandidateUsesSavedPayload(t *testing.T) {
	gap := models.MediaGap{ID: "gap", Status: models.MediaGapStatusSearched, SearchSnapshot: `{"candidates":[{"id":"fixture","payload":{"private":"saved"}}]}`, DispatchSnapshot: `{"candidate":{"payload":{"private":"old"}}}`}
	dto := toDTO(gap)
	dto.RedactOperatorSnapshots()
	id := dto.SearchSnapshot.Candidates[0].ID
	raw, _ := json.Marshal(dto)
	if id == "" || strings.Contains(string(raw), "private") {
		t.Fatal("exposed upstream payload")
	}
	defer swapLoadGapByIDFunc(gap)()
	svc := &Service{acquireDispatchLock: fakeDispatchLock}
	req := DispatchRequest{Operator: true, Candidate: SearchCandidate{ID: "other", Payload: map[string]any{"private": "injected"}}}
	if _, err := svc.DispatchGap(context.Background(), gap.ID, req); !errors.Is(err, ErrMediaGapCandidate) {
		t.Fatal("accepted unrelated candidate")
	}
	req.Candidate.ID = id
	mock := newGapSQLMock(t)
	mock.ExpectExec(`UPDATE "media_gaps" SET .* WHERE .*id = .* AND status = .* AND dispatch_snapshot = .* AND updated_at = .*`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE "media_gaps" SET .* WHERE id = .* AND status = .* AND dispatch_snapshot = .*`).WillReturnResult(sqlmock.NewResult(0, 1))
	svc.moviepilot = &stubGapMoviePilotClient{dispatchFn: func(r moviepilotint.GapDispatchRequest) (*moviepilotint.GapDispatchResponse, error) {
		if r.CandidatePayload["private"] != "saved" {
			t.Fatal("untrusted payload")
		}
		return &moviepilotint.GapDispatchResponse{}, nil
	}}
	if _, err := svc.DispatchGap(context.Background(), gap.ID, req); err != nil {
		t.Fatal(err)
	}
}
