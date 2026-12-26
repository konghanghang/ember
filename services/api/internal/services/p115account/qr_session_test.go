package p115account

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/security/secretbox"
	"github.com/redis/go-redis/v9"
)

type qrSessionFixture struct {
	q                        *QRBinding
	server                   *miniredis.Miniredis
	scope                    QRScope
	status                   string
	version                  int64
	different                bool
	revalidateErr            error
	polls, finishes, commits atomic.Int32
	started, resume          chan struct{}
}

func newQRSessionFixture(t *testing.T) *qrSessionFixture {
	t.Helper()
	s := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: s.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	box, err := secretbox.NewDerived("fixture", "qr-session")
	if err != nil {
		t.Fatal(err)
	}
	f := &qrSessionFixture{server: s, scope: QRScope{UserID: "owner", Session: "private-login-id"}, status: "confirmed"}
	f.q = &QRBinding{client: client, box: box, login: f, accounts: f}
	return f
}

func (f *qrSessionFixture) Start(_ context.Context, device string) (p115.QRChallenge, error) {
	return p115.QRChallenge{Device: device, UID: "private-challenge", Sign: "private-sign", Time: 123, PNG: []byte("fixture-image")}, nil
}

func (f *qrSessionFixture) Poll(ctx context.Context, q p115.QRChallenge) (string, error) {
	f.polls.Add(1)
	if q.UID != "private-challenge" || q.Sign != "private-sign" || q.Time != 123 {
		return "", errors.New("lost challenge")
	}
	if f.started != nil {
		select {
		case f.started <- struct{}{}:
		default:
		}
		select {
		case <-f.resume:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return f.status, nil
}

func (f *qrSessionFixture) Finish(_ context.Context, q p115.QRChallenge) (string, error) {
	f.finishes.Add(1)
	return "UID=987654_F1; CID=private-cookie; SEID=fixture", nil
}

func (f *qrSessionFixture) BindingVersion(_ context.Context, owner, id string) (int64, error) {
	if owner != "owner" {
		return 0, ErrAccountNotFound
	}
	return f.version, nil
}

func (f *qrSessionFixture) PrepareBinding(_ context.Context, owner, id string, in CreateAccountInput) (BindingCandidate, error) {
	if owner != "owner" || !strings.Contains(in.Cookie, "private-cookie") {
		return BindingCandidate{}, errors.New("bad candidate")
	}
	return BindingCandidate{
		AccountID: id, ConfigVersion: f.version, OwnerID: owner, Different: f.different,
		Previous: "****3456", Next: "****7654", Role: models.P115AccountRolePlayback,
		CookieCiphertext: "private-candidate", ProviderUserID: "987654",
	}, nil
}

func (f *qrSessionFixture) RevalidateBinding(_ context.Context, c BindingCandidate) error {
	if c.CookieCiphertext != "private-candidate" || c.OwnerID != f.scope.UserID {
		return errors.New("candidate changed")
	}
	return f.revalidateErr
}

func (f *qrSessionFixture) CommitBinding(_ context.Context, c BindingCandidate) (*models.P115Account, error) {
	f.commits.Add(1)
	return &models.P115Account{ID: "account", ConfigVersion: f.version + 1}, nil
}

func (f *qrSessionFixture) start(t *testing.T, id string) string {
	t.Helper()
	r, err := f.q.Start(t.Context(), f.scope, id, "android", CreateAccountInput{Role: models.P115AccountRolePlayback})
	if err != nil || r.SessionID == "" || r.Status != "waiting" || !r.ExpiresAt.After(time.Now()) || string(r.PNG) != "fixture-image" {
		t.Fatalf("start status %s: %v", r.Status, err)
	}
	f.server.FastForward(2 * time.Second)
	return r.SessionID
}

func (f *qrSessionFixture) step(t *testing.T, id, action, want string) QRResult {
	t.Helper()
	r, err := f.q.Step(t.Context(), f.scope, id, action)
	if err != nil || r.Status != want {
		t.Fatalf("%s got %s want %s: %v", action, r.Status, want, err)
	}
	raw, err := json.Marshal(r)
	if err != nil || len(r.PNG) > 0 || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "UID=") || strings.Contains(string(raw), "987654") {
		t.Fatal("QR status leaked login data")
	}
	for _, key := range f.server.Keys() {
		value, _ := f.server.Get(key)
		if strings.Contains(key+value, "private-") || strings.Contains(value, "UID=") {
			t.Fatal("Redis exposed login secrets")
		}
	}
	if want == "completed" || want == "cancelled" || want == "expired" || want == "failed" {
		state, sealed, err := f.q.read(t.Context(), f.scope.key())
		if err != nil || sealed == "" || state.Result.Status != want || state.Challenge.UID != "" ||
			state.Challenge.Sign != "" || state.Candidate.CookieCiphertext != "" || state.Candidate.ProviderUserID != "" ||
			state.Result.Previous != "" || state.Result.Next != "" || state.Input.Cookie != "" {
			t.Fatal("terminal state retained sensitive data")
		}
	}
	f.server.FastForward(2 * time.Second)
	return r
}

func TestQRSessionOwnerAndConfirmation(t *testing.T) {
	f := newQRSessionFixture(t)
	f.version, f.different = 4, true
	id := f.start(t, "existing")
	for _, scope := range []QRScope{{UserID: "other", Session: f.scope.Session}, {UserID: f.scope.UserID, Session: "other-login"}, {UserID: f.scope.UserID, Session: f.scope.Session, Admin: true}} {
		r, err := f.q.Step(t.Context(), scope, id, "poll")
		if (err == nil && r.Status != "expired") || f.polls.Load() != 0 {
			t.Fatal("foreign scope accessed session")
		}
	}
	f.status = "scanned"
	f.step(t, id, "poll", "scanned")
	if f.finishes.Load() != 0 {
		t.Fatal("scanned without consent")
	}
	f.status = "confirmed"
	r := f.step(t, id, "poll", "confirm_change")
	if r.Previous != "****3456" || r.Next != "****7654" || f.commits.Load() != 0 {
		t.Fatal("change did not wait for confirmation")
	}
	foreign := f.scope
	foreign.Session = "other-login"
	if _, err := f.q.Step(t.Context(), foreign, id, "confirm"); !errors.Is(err, ErrQRExpired) || f.commits.Load() != 0 {
		t.Fatal("foreign login confirmed change")
	}
	f.step(t, id, "confirm", "completed")
	for _, action := range []string{"confirm", "poll"} {
		if r, err := f.q.Step(t.Context(), f.scope, id, action); err != nil || !r.Replay {
			t.Fatal("terminal replay reported as new write")
		}
	}
	if f.commits.Load() != 1 || f.finishes.Load() != 1 {
		t.Fatal("replayed binding")
	}
}

func TestQRSessionRevalidationFailure(t *testing.T) {
	f := newQRSessionFixture(t)
	f.version, f.different = 1, true
	id := f.start(t, "existing")
	f.step(t, id, "poll", "confirm_change")
	f.revalidateErr = p115.ErrCredentialRejected
	_, err := f.q.Step(t.Context(), f.scope, id, "confirm")
	if !errors.Is(err, p115.ErrCredentialRejected) || f.commits.Load() != 0 {
		t.Fatal("failed revalidation committed")
	}
}

func TestQRSessionPollDeduplicatesRequests(t *testing.T) {
	f := newQRSessionFixture(t)
	id := f.start(t, "")
	f.status = "waiting"
	for range 3 {
		res, err := f.q.Step(t.Context(), f.scope, id, "poll")
		if err != nil || res.Status != "waiting" {
			t.Fatalf("poll status %s: %v", res.Status, err)
		}
	}
	if f.polls.Load() != 1 || f.finishes.Load() != 0 {
		t.Fatal("did not coalesce polls")
	}
	f.server.FastForward(2 * time.Second)
	f.status = "confirmed"
	f.step(t, id, "poll", "completed")
	if f.polls.Load() != 2 || f.commits.Load() != 1 {
		t.Fatal("fresh poll did not commit")
	}
}

func TestQRSessionRefreshAndExpiry(t *testing.T) {
	f := newQRSessionFixture(t)
	old := f.start(t, "")
	fresh := f.start(t, "")
	if old == fresh {
		t.Fatal("reused session")
	}
	_, _ = f.q.Step(t.Context(), f.scope, old, "poll")
	if f.finishes.Load() != 0 || f.commits.Load() != 0 {
		t.Fatal("refreshed challenge was usable")
	}
	f.step(t, fresh, "poll", "completed")
	if f.commits.Load() != 1 {
		t.Fatal("fresh challenge did not commit")
	}
	id := f.start(t, "")
	f.server.FastForward(time.Hour)
	_, _ = f.q.Step(t.Context(), f.scope, id, "poll")
	if f.commits.Load() != 1 || f.finishes.Load() != 1 {
		t.Fatal("expired session committed")
	}
}

func TestQRSessionUpstreamTerminalState(t *testing.T) {
	for _, status := range []string{"expired", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			f := newQRSessionFixture(t)
			id := f.start(t, "")
			f.status = status
			f.step(t, id, "poll", status)
			f.status = "confirmed"
			_, _ = f.q.Step(t.Context(), f.scope, id, "poll")
			if f.commits.Load() != 0 || f.finishes.Load() != 0 {
				t.Fatal("terminal challenge revived")
			}
		})
	}
}

func TestQRSessionConfigVersionFence(t *testing.T) {
	f := newQRSessionFixture(t)
	f.version = 4
	id := f.start(t, "existing")
	f.version++
	_, _ = f.q.Step(t.Context(), f.scope, id, "poll")
	if f.commits.Load() != 0 {
		t.Fatal("stale challenge overwrote edited account")
	}
	f.step(t, id, "poll", "failed")
}

func TestQRSessionCancelDuringPoll(t *testing.T) {
	f := newQRSessionFixture(t)
	id := f.start(t, "")
	f.started = make(chan struct{}, 1)
	f.resume = make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := make(chan QRResult, 1)
	go func() {
		r, _ := f.q.Step(ctx, f.scope, id, "poll")
		done <- r
	}()
	select {
	case <-f.started:
	case <-ctx.Done():
		t.Fatal("poll never started")
	}
	r, err := f.q.Step(ctx, f.scope, id, "cancel")
	close(f.resume)
	if err != nil || r.Status != "cancelled" {
		t.Fatalf("cancel failed: %s %v", r.Status, err)
	}
	select {
	case late := <-done:
		if late.Status == "completed" || f.commits.Load() != 0 {
			t.Fatal("cancelled request committed after late consent")
		}
	case <-ctx.Done():
		t.Fatal("late poll did not return")
	}
	f.step(t, id, "poll", "cancelled")
}

func TestQRSessionPersonalInvalidationAcrossLogins(t *testing.T) {
	f := newQRSessionFixture(t)
	id := f.start(t, "")
	old := f.scope
	f.scope.Session = "other-session"
	next := f.start(t, "")
	if _, err := f.q.Step(t.Context(), old, id, "poll"); !errors.Is(err, ErrQRExpired) {
		t.Fatal("old session was not superseded")
	}
	if _, err := f.q.Step(t.Context(), old, next, "poll"); !errors.Is(err, ErrQRExpired) {
		t.Fatal("old login took over new session")
	}
	f.q.InvalidatePersonal(t.Context(), old.UserID)
	if _, err := f.q.Step(t.Context(), f.scope, next, "poll"); !errors.Is(err, ErrQRExpired) || f.finishes.Load() != 0 {
		t.Fatal("personal write did not fence old challenge")
	}
}

func TestQRSessionRedisFailureStopsAuthorization(t *testing.T) {
	f := newQRSessionFixture(t)
	id := f.start(t, "")
	f.server.SetError("ERR unavailable")
	if _, err := f.q.Step(t.Context(), f.scope, id, "poll"); !errors.Is(err, ErrQRUnavailable) {
		t.Fatal("poll did not fail closed")
	}
	if _, err := f.q.Start(t.Context(), f.scope, "", "web", CreateAccountInput{}); !errors.Is(err, ErrQRUnavailable) {
		t.Fatal("start did not fail closed")
	}
	if f.polls.Load() != 0 || f.finishes.Load() != 0 || f.commits.Load() != 0 {
		t.Fatal("redis failure reached provider")
	}
}

func TestQRSessionAcceptsAppleDevices(t *testing.T) {
	f := newQRSessionFixture(t)
	for _, device := range []string{"ios", "ipad"} {
		res, err := f.q.Start(t.Context(), f.scope, "", device, CreateAccountInput{})
		if err != nil || res.Status != "waiting" {
			t.Fatalf("start %s: %v", device, err)
		}
		f.server.FastForward(3 * time.Second)
	}
	if _, err := f.q.Start(t.Context(), f.scope, "", "unsupported", CreateAccountInput{}); !errors.Is(err, p115.ErrInvalidRequest) {
		t.Fatal("unsupported device accepted")
	}
}
