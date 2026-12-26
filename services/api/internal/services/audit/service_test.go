package audit

import (
	"context"
	"testing"
	"time"
)

func TestAuditFiltersAndChange(t *testing.T) {
	loc := time.FixedZone("test", 8*3600)
	f := Filter{From: "2026-12-26", To: "2026-12-26"}
	start, end, err := f.bounds(loc)
	if err != nil || start.Hour() != 0 || end.Sub(start) != 24*time.Hour || end.Day() != 27 {
		t.Fatal(start, end, err)
	}
	f.To = "bad"
	if _, _, err = f.bounds(loc); err == nil {
		t.Fatal("invalid date")
	}
	ctx := Begin(context.Background(), "web", "user.toggle", "user", "id")
	Change(ctx, "test", true, false)
	if e := Entry(ctx); e.Reason != "test" || e.BeforeData["value"] == e.AfterData["value"] {
		t.Fatal(e)
	}
}
