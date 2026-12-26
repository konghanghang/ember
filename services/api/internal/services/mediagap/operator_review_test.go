package mediagap

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func TestOperatorGapReviewSingleRestore(t *testing.T) {
	ctx := permission.WithOperator(context.Background(), "u", "")
	mock := newGapSQLMock(t)
	now := time.Now()
	defer swapLoadGapByIDFunc(models.MediaGap{ID: "a", TmdbID: "7", Season: 2, Status: "REQUESTED", Category: "NUMBERING", UpdatedAt: now})()
	svc := &Service{}
	if _, err := svc.ReviewGap(ctx, "a", "CONFIRM", now); !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatalf("confirm: %v", err)
	}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .*media_gaps.* AND id = .* ORDER BY id ASC FOR UPDATE").WithArgs("7", 2, "NUMBERING", "MISSING", "SEARCHED", "REQUESTED", "DISPATCH_FAILED", "a").WillReturnRows(sqlmock.NewRows([]string{"id", "updated_at"}).AddRow("a", now))
	mock.ExpectExec("UPDATE .*media_gaps.* WHERE id IN").WithArgs("MIDDLE", "TAIL", "", "RESTORE", sqlmock.AnyArg(), "a").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	n, err := svc.ReviewGap(ctx, "a", "RESTORE", now)
	if err != nil || n != 1 {
		t.Fatalf("restore: n=%d err=%v", n, err)
	}
}
