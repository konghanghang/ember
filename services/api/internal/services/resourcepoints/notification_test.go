package resourcepoints

import (
	"testing"
	"time"
)

func TestReminderWindowUsesCalendarDays(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 7, 9, 0, 0, 0, loc)
	end := now.AddDate(0, 0, 1)
	for _, tc := range []struct {
		expiry time.Time
		want   bool
	}{{now, false}, {end, true}, {end.Add(time.Second), false}} {
		if inReminderWindow(now, tc.expiry, 1) != tc.want {
			t.Fatalf("unexpected reminder eligibility for %v", tc.expiry)
		}
	}
}
