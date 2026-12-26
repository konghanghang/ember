package p115seatnotice

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
)

func TestPrivateSeatRecipients(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: raw}), &gorm.Config{
		DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	host, passenger := "host-user", "passenger-user"
	seat := models.P115Seat{ID: "seat", Status: "active", HostUserID: &host, PassengerUserID: &passenger}
	var sent []notifier.P115SeatNotification
	deliver := func(event string) {
		dispatch(context.Background(), database, event, []models.P115Seat{seat}, func(_ context.Context, n notifier.P115SeatNotification) {
			sent = append(sent, n)
		})
	}
	rows := func() *sqlmock.Rows { return sqlmock.NewRows([]string{"recipient", "telegram_id"}) }
	mock.ExpectQuery("INSERT INTO p115_seat_notifications").WillReturnRows(rows().AddRow("host", 123).AddRow("passenger", nil))
	deliver("joined")
	mock.ExpectQuery("INSERT INTO p115_seat_notifications").WillReturnRows(rows())
	deliver("joined")
	if len(sent) != 1 || sent[0].TelegramID != 123 || sent[0].Recipient != "host" || sent[0].Event != "joined" {
		t.Fatal("duplicate or unbound recipient")
	}

	mock.ExpectQuery("p115_seats.*INSERT INTO p115_seat_notifications").WillReturnRows(rows().AddRow("passenger", 456))
	deliver("paused")
	mock.ExpectQuery("p115_seats.*DELETE FROM p115_seat_notifications").WillReturnRows(rows().AddRow("passenger", 456))
	deliver("resumed")
	mock.ExpectQuery("DELETE FROM p115_seat_notifications").WillReturnRows(rows())
	deliver("resumed")
	mock.ExpectQuery("INSERT INTO p115_seat_notifications").WillReturnError(errors.New("dedupe unavailable"))
	deliver("left")
	deliver("invalid")
	if len(sent) != 3 || sent[1].Event != "paused" || sent[2].Event != "resumed" || sent[2].TelegramID != 456 {
		t.Fatal("unexpected pause, resume or failure delivery")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestClosedBatchAndPauseCycles(t *testing.T) {
	ended := time.Now()
	host := "host"
	s := models.P115Seat{ID: "a", HostUserID: &host, EndedAt: &ended}
	other := models.P115Seat{ID: "b", HostUserID: &host, EndedAt: &ended}
	if key("closed", "host", s) != key("closed", "host", other) || key("closed", "passenger", s) == key("closed", "passenger", other) {
		t.Fatal("close batch must notify host once and each passenger separately")
	}
	if key("paused", "host", s) != key("resumed", "host", s) || key("paused", "passenger", s) == key("paused", "host", s) {
		t.Fatal("pause marker must be scoped to each recipient and consumed on recovery")
	}
}

func TestEmptyHostClose(t *testing.T) {
	ended := time.Now()
	seat := closedHost("host-user", ended)
	if seat.HostUserID == nil || *seat.HostUserID != "host-user" || seat.PassengerUserID != nil || seat.EndedAt == nil || !seat.EndedAt.Equal(ended) {
		t.Fatal("empty closure must target only the host")
	}
}
