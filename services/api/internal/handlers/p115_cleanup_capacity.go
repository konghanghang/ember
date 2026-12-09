package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

const maxCleanupCapacityRequestBody = 1024

// cleanupCapacityRequest 要求显式提供 cleanupCapacityGb；null 表示清除上限。
type cleanupCapacityRequest struct {
	CleanupCapacityGB json.RawMessage `json:"cleanupCapacityGb"`
}

// bindCleanupCapacity 解析容量上限请求；字段缺失、未知字段或非整数时写出 400 并返回 false。
func bindCleanupCapacity(c *gin.Context) (*int, bool) {
	capacity, err := decodeCleanupCapacity(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return nil, false
	}
	return capacity, true
}

func decodeCleanupCapacity(body io.Reader) (*int, error) {
	decoder := json.NewDecoder(io.LimitReader(body, maxCleanupCapacityRequestBody+1))
	decoder.DisallowUnknownFields()
	var req cleanupCapacityRequest
	if err := decoder.Decode(&req); err != nil {
		return nil, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("request body must contain exactly one JSON object")
	}
	raw := bytes.TrimSpace(req.CleanupCapacityGB)
	if len(raw) == 0 {
		return nil, errors.New("cleanupCapacityGb is required")
	}
	if bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	var value int
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return &value, nil
}

// UpdateCleanupCapacity 设置管理员 playback 账号的容量上限（仅管理员 JWT）。
// PUT /api/v1/admin/p115-accounts/:id/cleanup-capacity
func (h *P115AccountHandler) UpdateCleanupCapacity(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	capacity, ok := bindCleanupCapacity(c)
	if !ok {
		return
	}
	account, err := h.service.SetCleanupCapacity(c.Request.Context(), c.Param("id"), capacity)
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, account)
}

// UpdateCleanupCapacity 设置当前用户个人 playback 账号的容量上限。
// PUT /api/v1/user/p115-account/cleanup-capacity
func (h *P115UserAccountHandler) UpdateCleanupCapacity(c *gin.Context) {
	userID, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	capacity, ok := bindCleanupCapacity(c)
	if !ok {
		return
	}
	account, err := h.service.SetPersonalCleanupCapacity(c.Request.Context(), userID, capacity)
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, account)
}
