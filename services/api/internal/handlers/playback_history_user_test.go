package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	playbackpkg "github.com/konghang/ember/backend/internal/services/playback"
)

func TestGetCurrentUserPlaybackHistoryForcesCurrentUserAndTrimsFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var captured playbackpkg.PlaybackHistoryRequest
	handler := &PlaybackHistoryHandler{
		query: func(_ context.Context, req playbackpkg.PlaybackHistoryRequest) (*playbackpkg.PlaybackHistoryResponse, error) {
			captured = req
			return &playbackpkg.PlaybackHistoryResponse{
				Data: []playbackpkg.PlaybackHistoryItem{{
					UserID:                "emby-u1",
					Username:              "alice",
					ItemName:              "Dune",
					ItemType:              "Movie",
					PlayedAt:              time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC),
					DeviceName:            "iPhone",
					ClientName:            "Infuse",
					PlayDuration:          3600,
					PlayDurationFormatted: "1小时",
				}},
				Total:    41,
				Page:     3,
				PageSize: 20,
			}, nil
		},
	}

	target := "/api/v1/profile/playback-history?userId=u-2&username=bob&keyword=Dune&startDate=2026-12-01&endDate=2026-12-08&page=3&pageSize=20"
	ctx, recorder := newTestConfigContext(http.MethodGet, target, nil)
	ctx.Set("userID", "u-1")
	handler.GetCurrentUserPlaybackHistory(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	want := playbackpkg.PlaybackHistoryRequest{UserID: "u-1", Keyword: "Dune", StartDate: "2026-12-01", EndDate: "2026-12-08", Page: 3, PageSize: 20}
	if captured != want {
		t.Fatalf("request must be pinned to current user:\nwant %+v\ngot  %+v", want, captured)
	}

	body := recorder.Body.String()
	for _, forbidden := range []string{"emby-u1", "alice", "\"userId\"", "\"username\""} {
		if strings.Contains(body, forbidden) {
			t.Errorf("user history leaks %q: %s", forbidden, body)
		}
	}
	var decoded struct {
		Data     []map[string]any `json:"data"`
		Total    int64            `json:"total"`
		Page     int              `json:"page"`
		PageSize int              `json:"pageSize"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Total != 41 || decoded.Page != 3 || decoded.PageSize != 20 || len(decoded.Data) != 1 {
		t.Fatalf("pagination not preserved: %+v", decoded)
	}
	item := decoded.Data[0]
	for _, key := range []string{"itemName", "itemType", "playedAt", "deviceName", "clientName", "playDuration", "playDurationFormatted"} {
		if _, ok := item[key]; !ok {
			t.Errorf("missing field %q in %v", key, item)
		}
	}
}

func TestGetCurrentUserPlaybackHistoryMapsErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		err  error
		code int
	}{
		{playbackpkg.ErrPlaybackHistoryInvalidDate, http.StatusBadRequest},
		{playbackpkg.ErrPlaybackHistoryInvalidKeyword, http.StatusBadRequest},
		{playbackpkg.ErrPlaybackHistoryQueryFailed, http.StatusServiceUnavailable},
		{fmt.Errorf("boom"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		handler := &PlaybackHistoryHandler{
			query: func(context.Context, playbackpkg.PlaybackHistoryRequest) (*playbackpkg.PlaybackHistoryResponse, error) {
				return nil, tc.err
			},
		}
		ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/profile/playback-history", nil)
		ctx.Set("userID", "u-1")
		handler.GetCurrentUserPlaybackHistory(ctx)
		if recorder.Code != tc.code {
			t.Errorf("%v: want %d, got %d", tc.err, tc.code, recorder.Code)
		}
	}
}

func TestGetCurrentUserPlaybackHistoryRequiresLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &PlaybackHistoryHandler{
		query: func(context.Context, playbackpkg.PlaybackHistoryRequest) (*playbackpkg.PlaybackHistoryResponse, error) {
			t.Fatal("must not query without login")
			return nil, nil
		},
	}
	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/profile/playback-history", nil)
	handler.GetCurrentUserPlaybackHistory(ctx)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recorder.Code)
	}
}
