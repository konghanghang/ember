package playback

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestOperatorHistoryExactUser(t *testing.T) {
	mock := newRankingStoreMock(t)
	svc := &PlaybackHistoryService{}
	if _, err := svc.GetPlaybackHistory(context.Background(), PlaybackHistoryRequest{Operator: true, Keyword: "abc", Username: " "}); !errors.Is(err, ErrPlaybackHistoryInvalidUserID) {
		t.Fatalf("scope: %v", err)
	}
	mock.ExpectQuery("SELECT .*LOWER\\(username\\) = LOWER").WithArgs("a_b").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	result, err := svc.GetPlaybackHistory(context.Background(), PlaybackHistoryRequest{Operator: true, Username: "a_b"})
	if err != nil || result.Total != 0 {
		t.Fatalf("empty lookup: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
