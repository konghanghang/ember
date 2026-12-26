package resourcepoints

import (
	"github.com/konghang/ember/backend/internal/models"
	"testing"
	"time"
)

func TestGrantPeriod(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 5, 11, 0, 0, 0, loc)
	for _, tc := range []struct {
		status         string
		days, expected int
	}{
		{"active", 2, 32}, {"expired", -1, 30}, {"revoked", 8, 30}, {"active", -3, 30},
	} {
		g := models.UserHiddenLibraryGrant{Status: tc.status, ExpiresAt: now.AddDate(0, 0, tc.days).UTC()}
		got := grantExpiry(g, now.UTC(), 30, loc)
		if !got.Equal(now.AddDate(0, 0, tc.expected)) {
			t.Fatalf("wrong business duration for %s", tc.status)
		}
	}
}
