package telegram

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/models"
)

func TestOperatorBanViewProtectsLinkedOperators(t *testing.T) {
	db, mock, cleanup := openModerationMockDB(t)
	defer cleanup()
	svc := &GroupModerationService{db: db}
	mock.ExpectQuery("SELECT .*telegram_id.*users.*telegram_id IN").WillReturnRows(sqlmock.NewRows([]string{"telegram_id"}).AddRow(123456789))
	id := int64(123456789)
	bans, err := svc.OperatorBanViews([]models.TelegramGroupBan{{Status: "active", TelegramUserID: id, OperatorTelegramID: &id, ChatID: -id, OperatorName: "123456789", UnbannedBy: "123456789", TelegramDisplayName: "123456789"}, {Status: "active", TelegramUserID: 987654321}})
	if err != nil || bans[0].CanUnban || !bans[1].CanUnban {
		t.Fatalf("invalid protection: %v", err)
	}
	verifications := OperatorVerificationViews([]models.TelegramGroupVerification{{TelegramUserID: id, ResolvedByTelegramID: &id, ChatID: -id, TelegramDisplayName: "123456789"}})
	for _, v := range []any{verifications, bans} {
		raw, err := json.Marshal(v)
		if err != nil || strings.Contains(string(raw), "123456789") || !strings.Contains(string(raw), "123***789") {
			t.Fatal("unmasked telegram identity")
		}
	}
}
