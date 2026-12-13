package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/services/p115ops"
)

type fakeTransferTaskService struct {
	listQuery    p115ops.TransferTaskQuery
	summaryQuery p115ops.TransferTaskQuery
	err          error
}

func (f *fakeTransferTaskService) List(_ context.Context, query p115ops.TransferTaskQuery) (*p115ops.TransferTaskListResponse, error) {
	f.listQuery = query
	if f.err != nil {
		return nil, f.err
	}
	return &p115ops.TransferTaskListResponse{Data: []p115ops.TransferTaskItem{{ID: "task-1"}}, Total: 1, Page: 2, PageSize: 50}, nil
}

func (f *fakeTransferTaskService) FailureSummary(_ context.Context, query p115ops.TransferTaskQuery) ([]p115ops.FailureCount, error) {
	f.summaryQuery = query
	if f.err != nil {
		return nil, f.err
	}
	return []p115ops.FailureCount{{Code: "preid_failed", Count: 3}}, nil
}

func TestP115TransferTaskHandlerListBindsQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeTransferTaskService{}
	handler := &P115TransferTaskHandler{service: service}

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/admin/p115/transfer-tasks?username=viewer&status=failed&playbackAccountId=pb-1&sourceAccountId=src-1&startDate=2026-12-01&endDate=2026-12-08&page=2&pageSize=50", nil)
	handler.List(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	want := p115ops.TransferTaskQuery{Username: "viewer", Status: "failed", PlaybackAccountID: "pb-1", SourceAccountID: "src-1", StartDate: "2026-12-01", EndDate: "2026-12-08", Page: 2, PageSize: 50}
	if service.listQuery != want {
		t.Fatalf("query not bound:\nwant %+v\ngot  %+v", want, service.listQuery)
	}
	var body p115ops.TransferTaskListResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body.Total != 1 || len(body.Data) != 1 {
		t.Fatalf("unexpected body: %s", recorder.Body.String())
	}
}

func TestP115TransferTaskHandlerFailureSummaryWrapsData(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeTransferTaskService{}
	handler := &P115TransferTaskHandler{service: service}

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/admin/p115/transfer-tasks/failure-summary?username=viewer&playbackAccountId=pb-1", nil)
	handler.FailureSummary(ctx)

	var body struct {
		Data []p115ops.FailureCount `json:"data"`
	}
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &body) != nil || len(body.Data) != 1 || body.Data[0].Count != 3 {
		t.Fatalf("unexpected response %d: %s", recorder.Code, recorder.Body.String())
	}
	if service.summaryQuery.Username != "viewer" || service.summaryQuery.PlaybackAccountID != "pb-1" {
		t.Fatalf("summary query not bound: %+v", service.summaryQuery)
	}
}

func TestP115TransferTaskHandlerMapsErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		err  error
		code int
	}{
		{fmt.Errorf("%w: status", p115ops.ErrTransferTaskQueryInvalid), http.StatusBadRequest},
		{fmt.Errorf("%w: list", p115ops.ErrTransferTaskStoreUnavailable), http.StatusServiceUnavailable},
		{fmt.Errorf("boom"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		handler := &P115TransferTaskHandler{service: &fakeTransferTaskService{err: tc.err}}
		ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/admin/p115/transfer-tasks", nil)
		handler.List(ctx)
		if recorder.Code != tc.code {
			t.Errorf("%v: want %d, got %d", tc.err, tc.code, recorder.Code)
		}
	}
}

func TestP115TransferTaskHandlerRejectsAPIKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &fakeTransferTaskService{}
	handler := &P115TransferTaskHandler{service: service}
	for _, call := range []func(*gin.Context){handler.List, handler.FailureSummary} {
		ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/admin/p115/transfer-tasks", nil)
		ctx.Set("authType", "api_key")
		call(ctx)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("API Key must be rejected, got %d", recorder.Code)
		}
	}
}
