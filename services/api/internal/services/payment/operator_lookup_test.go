package payment

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/db"
)

func TestOperatorPaymentsExactOrderReadOnly(t *testing.T) {
	database, mock, cleanup := newPaymentSQLMockDB(t)
	defer cleanup()
	db.DB = database
	service := &PaymentService{}
	if _, err := service.GetAllPayments(context.Background(), &GetPaymentsRequest{Operator: true, UserID: " ", PlanID: "any"}); !errors.Is(err, ErrOperatorPaymentScope) {
		t.Fatalf("scope: %v", err)
	}
	mock.ExpectQuery("SELECT count.*payments.*WHERE id =").WithArgs("order").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT .id.,.user_id.,.plan_id.,.benefits.,.amount.,.currency.,.days.,.status.,.expires_at.,.paid_at.,.created_at.,.updated_at. FROM .*payments.*WHERE id =").WithArgs("order", 10).WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "plan_id"}).AddRow("order", "u", "p"))
	mock.ExpectQuery("SELECT .*plans").WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow("p", "Plan"))
	mock.ExpectQuery("SELECT .*users").WillReturnRows(sqlmock.NewRows([]string{"id", "username"}).AddRow("u", "User"))
	result, err := service.GetAllPayments(context.Background(), &GetPaymentsRequest{Operator: true, OrderID: "order"})
	if err != nil || len(result.Data) != 1 {
		t.Fatalf("lookup: %v", err)
	}
	item := result.Data[0]
	if item.Username != "User" || item.PlanName != "Plan" || item.StripeSessionID != "" || item.StripePaymentIntentID != "" || item.CheckoutURL != "" || item.ResolutionNote != "" {
		t.Fatal("wrong operator payment projection")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
