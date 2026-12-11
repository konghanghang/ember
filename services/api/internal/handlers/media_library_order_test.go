package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
)

func TestHandlePolicyErrorMapsViewOrderErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"mismatch", policypkg.ErrViewOrderMismatch, http.StatusBadRequest},
		{"unavailable", fmt.Errorf("%w: connection refused", policypkg.ErrViewOrderUnavailable), http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			handlePolicyError(c, tc.err)
			if w.Code != tc.code {
				t.Fatalf("want %d, got %d", tc.code, w.Code)
			}
			if tc.name == "unavailable" && w.Body.String() != `{"error":"媒体库顺序暂时不可用，请稍后重试"}` {
				t.Fatalf("upstream detail must not leak: %s", w.Body.String())
			}
		})
	}
}
