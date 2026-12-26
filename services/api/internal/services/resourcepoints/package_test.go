package resourcepoints

import (
	"slices"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

func TestPackageCatalogCoverage(t *testing.T) {
	now := time.Now()
	later := now.Add(time.Hour)
	earlier := now.Add(-time.Hour)
	card := func(ids ...string) Card {
		c := Card{}
		c.Enabled = true
		for _, id := range ids {
			c.Members = append(c.Members, models.HiddenLibraryMember{LibraryID: id})
		}
		return c
	}
	p := Catalog{DurationDays: 30, Data: []Card{card("a", "b"), card("a"), card("b"), card("c"), card("a", "b", "c")}}
	p.Data[2].Enabled = false
	p.Data[2].Status, p.Data[2].ExpiresAt = "active", &later
	p.Data[3].Status, p.Data[3].ExpiresAt = "active", &earlier
	p.applyCoverage(map[string]bool{"a": true}, now, now.Location())
	if !slices.Equal(p.Data[0].OwnedLibraryIDs, []string{"a", "b"}) || p.Data[0].Included || !p.Data[1].Included {
		t.Fatal("only full base coverage blocks a package")
	}
	if p.Data[3].Status != "expired" || !slices.Equal(p.Data[4].OwnedLibraryIDs, []string{"a", "b"}) {
		t.Fatal("expired access incorrectly counted")
	}
	if !p.Data[2].ProjectedExpiresAt.Equal(later.AddDate(0, 0, 30)) || !p.Data[3].ProjectedExpiresAt.Equal(now.AddDate(0, 0, 30)) {
		t.Fatal("incorrect renewal preview")
	}
}
