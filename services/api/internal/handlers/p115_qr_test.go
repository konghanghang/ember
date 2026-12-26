package handlers

import (
	"context"
	p "github.com/konghang/ember/backend/internal/services/p115account"
	"net/http"
	"strings"
	"testing"
)

type qrStub struct{ calls int }

func (f *qrStub) Start(_ context.Context, s p.QRScope, id, device string, in p.CreateAccountInput) (p.QRResult, error) {
	f.calls++
	if s.Admin || s.UserID != "user-1" || device != "web" || in.Cookie != "" {
		return p.QRResult{}, p.ErrQRExpired
	}
	return p.QRResult{Status: "waiting", SessionID: "session", PNG: []byte("png")}, nil
}
func (f *qrStub) Step(_ context.Context, s p.QRScope, id, action string) (p.QRResult, error) {
	return p.QRResult{}, p.ErrQRExpired
}

func TestP115QRPersonalScope(t *testing.T) {
	f := &qrStub{}
	h := P115QRHandler{Service: f}
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"device":"web","role":"source"}`, 400},
		{`{"device":"web","cookie":"invalid"}`, 400},
		{`{"device":"web"}`, 200},
	} {
		c, w := newP115UserContext(http.MethodPost, "/api/v1/user/p115-account/qr/start", []byte(tc.body))
		c.Request.Header.Set("Authorization", "Bearer sample")
		h.StartP115QR(c)
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "Authorization") {
			t.Fatalf("unsafe response %d", w.Code)
		}
	}
	if f.calls != 1 {
		t.Fatal("invalid request reached provider")
	}
}

func (*qrStub) InvalidatePersonal(context.Context, string) {}
