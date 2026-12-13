package handlers

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/middleware"
)

func TestMediaHandlerLogUsesResponseTraceID(t *testing.T) {
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)

	handler := &MediaHandler{isEmbyConfigured: func() bool { return false }}
	router := gin.New()
	router.GET("/emby/config", middleware.TraceID(), handler.GetEmbyConfig)
	req := httptest.NewRequest(http.MethodGet, "/emby/config", nil)
	req.Header.Set(middleware.TraceIDHeader, "client-supplied")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	id := rec.Header().Get(middleware.TraceIDHeader)
	if rec.Code != http.StatusOK || id == "" || id == "client-supplied" {
		t.Fatalf("status=%d traceId=%q", rec.Code, id)
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "[Media] GetEmbyConfig") && strings.HasSuffix(line, " traceId="+id) {
			return
		}
	}
	t.Fatalf("missing handler log for traceId=%q", id)
}
