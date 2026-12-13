package tvcalendar

import (
	"bytes"
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupCorrectionFlush(t *testing.T) (sqlmock.Sqlmock, *bytes.Buffer) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	oldDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = oldDB })

	var output bytes.Buffer
	oldOutput := log.Writer()
	t.Cleanup(func() { log.SetOutput(oldOutput) })
	log.SetOutput(&output)
	return mock, &output
}

func TestCorrectionFlushUsesIndependentTracePerBatch(t *testing.T) {
	mock, output := setupCorrectionFlush(t)
	ctx := logging.WithTraceID(context.Background(), "parent")
	d := &correctionDebouncer{}
	for range 2 {
		d.pending = map[string]readyCorrection{"one": {TmdbID: "1", Season: 1, Episode: 1}}
		mock.ExpectExec("UPDATE .*tv_calendar_items").WillReturnError(errors.New("write failed"))
		d.flush(ctx)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	ids := regexp.MustCompile(`correctionDebouncer .*traceId=([a-f0-9]{16})`).FindAllStringSubmatch(output.String(), -1)
	if len(ids) != 4 || ids[0][1] != ids[1][1] || ids[2][1] != ids[3][1] || ids[0][1] == ids[2][1] {
		t.Fatalf("expected per-batch trace IDs for failures and summaries, got %s", output.String())
	}
}

func TestCorrectionFlushPanicLinksBatchToWorker(t *testing.T) {
	_, output := setupCorrectionFlush(t)
	var batchID string
	if err := db.DB.Callback().Update().Before("gorm:update").Register("test:panic", func(tx *gorm.DB) {
		batchID = logging.TraceID(tx.Statement.Context)
		panic("flush failed")
	}); err != nil {
		t.Fatal(err)
	}
	d := &correctionDebouncer{pending: map[string]readyCorrection{"one": {TmdbID: "1"}}}
	defer func() {
		if got := recover(); got != "flush failed" {
			t.Fatalf("panic=%v", got)
		}
		if batchID == "" || batchID == "worker" || !strings.Contains(output.String(), "workerTraceId=worker traceId="+batchID) {
			t.Fatalf("missing batch and worker association: %s", output.String())
		}
	}()
	d.flush(logging.WithTraceID(t.Context(), "worker"))
}
