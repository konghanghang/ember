package p115account

import (
	"time"

	"github.com/konghang/ember/backend/internal/security/secretbox"
	"testing"
)

func TestManualAccountConfirmationScope(t *testing.T) {
	box, err := secretbox.NewDerived("test-key", "test")
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{cipher: box}
	now := time.Now()
	c := BindingCandidate{Different: true, OwnerID: "u", AccountID: "a", ConfigVersion: 2, ProviderUserID: "new"}
	req := ManualProof{Session: "auth"}
	change := s.checkChange(c, req, now)
	if change == nil || change.Confirmation == "" {
		t.Fatal("expected confirmation")
	}
	req.Confirmation = change.Confirmation
	if s.checkChange(c, req, now) != nil {
		t.Fatal("same request rejected")
	}
	if s.checkChange(c, ManualProof{Session: "other", Confirmation: req.Confirmation}, now) == nil || s.checkChange(c, req, now.Add(5*time.Minute)) == nil {
		t.Fatal("proof escaped session or deadline")
	}
	c.ConfigVersion++
	if s.checkChange(c, req, now) == nil {
		t.Fatal("stale proof accepted")
	}
	c.ConfigVersion--
	c.ProviderUserID = "other"
	if s.checkChange(c, req, now) == nil {
		t.Fatal("different account accepted")
	}
}
