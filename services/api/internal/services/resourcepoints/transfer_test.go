package resourcepoints

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestTransferSelection(t *testing.T) {
	row := models.ResourceSubmission{
		Status: "pending",
		Items: []models.SubmissionItem{
			{ID: "1", Name: "movie", Size: 123},
			{ID: "2", Name: "series", IsDir: true},
			{ID: "3", Name: "bonus", Size: 30},
		},
	}
	for _, ids := range [][]string{nil, {"1", "1"}, {"2", "outside"}} {
		if _, err := transferSelection(&row, ids); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid selection: %v", ids)
		}
	}
	items, err := transferSelection(&row, []string{"2", "1"})
	if err != nil || len(items) != 2 || items[0].Name != "series" || !items[0].IsDir || items[1].Size != 123 {
		t.Fatalf("selection lost metadata: %v", err)
	}
	live := []p115.ShareItem{items[1], items[0], {ID: "4", Name: "new"}}
	if !matchesSelection(items, live) {
		t.Fatal("unselected new files should not be sent")
	}
	if matchesSelection(items, live[:1]) {
		t.Fatal("accepted missing directory")
	}
	live[0].Size++
	if matchesSelection(items, live) {
		t.Fatal("accepted replaced file")
	}
	row.Status = "transfer_failed"
	row.FailedIDs = []string{"2", "3"}
	row.ReceivedIDs = []string{"1"}
	for _, ids := range [][]string{{"2"}, {"1", "2"}, {"2", "2"}} {
		if _, err := transferSelection(&row, ids); err == nil {
			t.Fatal("retry must match only failed IDs")
		}
	}
	if _, err := transferSelection(&row, []string{"3", "2"}); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"needs_review", "awaiting_import", "transferring", "rejected", "approved"} {
		row.Status = state
		if _, err := transferSelection(&row, []string{"2", "3"}); !errors.Is(err, ErrConflict) {
			t.Fatalf("unavailable state %s", state)
		}
	}
}

type transferProbe struct {
	items    []p115.ShareItem
	received []p115.ShareItem
}

func (p *transferProbe) List(context.Context, p115.Share) ([]p115.ShareItem, error) {
	return p.items, nil
}

func (p *transferProbe) Receive(ctx context.Context, _ p115.Credential, _ p115.Share, _ string, items []p115.ShareItem, guard func(context.Context) error) error {
	if err := guard(ctx); err != nil {
		return err
	}
	p.received = items
	return p115.ErrShareUncertain
}

// 匿名查询可能跨越撤权或投稿删除，外部写入前须确认尝试仍有效。
func TestReceiveSelectedFinalCheck(t *testing.T) {
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	provider := &transferProbe{items: []p115.ShareItem{{ID: "1", Name: "A"}, {ID: "2", Name: "B"}}}
	s := New(db, "", nil, provider, func(context.Context) (string, p115.Credential, error) { return "source", p115.Credential{}, nil })
	s.settings = func(context.Context) (config.ResourceSubmissionSettings, error) {
		return config.ResourceSubmissionSettings{ReceiveDir: "/incoming"}, nil
	}
	a := models.ResourceTransferAttempt{ID: "attempt", AccountID: "source", Directory: "/incoming", SubmissionID: "submission", ActorID: "reviewer"}
	for _, tc := range []struct {
		active, authorized bool
		want               string
	}{
		{false, true, "transfer_failed"},
		{true, false, "transfer_failed"},
		{true, true, "needs_review"},
	} {
		rows := sqlmock.NewRows([]string{"id", "role", "is_active", "is_operator"})
		if tc.active {
			rows.AddRow(a.ActorID, "user", true, tc.authorized)
		}
		mock.ExpectQuery("SELECT .*users.*resource_submissions.*attempt_id").WillReturnRows(rows)
		result, reason, _ := s.receiveSelected(t.Context(), &a, "owner", p115.Share{}, p115.Credential{}, provider.items[:1])
		if result != tc.want || reason == "" {
			t.Fatalf("unexpected outcome: %s", result)
		}
		if tc.active && tc.authorized {
			if !slices.Equal(provider.received, provider.items[:1]) {
				t.Fatal("received unselected entries")
			}
		} else if len(provider.received) > 0 {
			t.Fatal("receiving with stale attempt or revoked operator")
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileDoesNotReplayReceivedItems(t *testing.T) {
	row := models.ResourceSubmission{Status: "needs_review", AttemptID: "latest", SelectedIDs: []string{"1", "2", "3"}, ReceivedIDs: []string{"1"}}
	attempt := models.ResourceTransferAttempt{ID: "latest", Status: "needs_review", ItemIDs: []string{"2", "3"}}
	r := ReconcileInput{AttemptID: "latest", Evidence: "已核对接收记录", ReceivedIDs: []string{"2"}, FailedIDs: []string{"3"}}
	for _, bad := range []ReconcileInput{
		{AttemptID: "old", Evidence: r.Evidence, ReceivedIDs: r.ReceivedIDs, FailedIDs: r.FailedIDs},
		{AttemptID: "latest", Evidence: r.Evidence, ReceivedIDs: []string{"1", "2"}},
		{AttemptID: "latest", Evidence: r.Evidence, ReceivedIDs: []string{"2"}, FailedIDs: []string{"2"}},
		{AttemptID: "latest", Evidence: r.Evidence, ReceivedIDs: []string{"3"}},
		{AttemptID: "latest", Evidence: " ", ReceivedIDs: r.ReceivedIDs, FailedIDs: r.FailedIDs},
	} {
		if err := reconcileAttempt(&row, &attempt, "reviewer", bad); err == nil {
			t.Fatal("accepted stale or incomplete result")
		}
	}
	if err := reconcileAttempt(&row, &attempt, "reviewer", r); err != nil {
		t.Fatal(err)
	}
	if row.Status != "transfer_failed" || !slices.Equal(row.ReceivedIDs, []string{"1", "2"}) || !slices.Equal(row.FailedIDs, []string{"3"}) || attempt.ReconciledBy != "reviewer" || !slices.Equal(attempt.ReceivedIDs, []string{"2"}) {
		t.Fatal("partial receipt corrupted history")
	}
	if err := reconcileAttempt(&row, &attempt, "reviewer", r); !errors.Is(err, ErrConflict) {
		t.Fatal("replayed receipt")
	}
	next := models.ResourceTransferAttempt{ID: "retry", Status: "transferring", ItemIDs: []string{"3"}}
	row.AttemptID = next.ID
	row.Status = "transferring"
	applyTransferResult(&row, &next, next.ItemIDs, nil, "")
	if row.Status != "awaiting_import" || len(row.FailedIDs) != 0 || !slices.Equal(row.ReceivedIDs, row.SelectedIDs) {
		t.Fatal("retry did not preserve earlier receipts")
	}
}

func TestReviewText(t *testing.T) {
	for _, note := range []string{"https://example.org/file", "115cdn.com/s/sample", "提取码：demo", "cookie: abc", "Authorization: Bearer example", "password=example", "x\x00y", strings.Repeat("字", 501), "  "} {
		if validReviewNote(note) {
			t.Fatal("accepted sensitive, missing or oversized reason")
		}
	}
	if !validReviewNote("  已有同版本，文件名 video.mkv  ") || !safeReviewText("") {
		t.Fatal("safe text rejected")
	}
}
