package resourcepoints

import (
	"context"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

type GrantQuery struct {
	Query
	Username  string `form:"username" binding:"max=200"`
	LibraryID string `form:"libraryId" binding:"max=100"`
}

type GrantView struct {
	models.UserHiddenLibraryGrant
	Username    string `json:"username"`
	LibraryName string `json:"libraryName"`
	SyncStatus  string `json:"syncStatus"`
}

type GrantPage struct {
	Data             []GrantView `json:"data"`
	Total            int64       `json:"total"`
	Page             int         `json:"page"`
	PageSize         int         `json:"pageSize"`
	TotalPages       int         `json:"totalPages"`
	BusinessTimezone string      `json:"businessTimezone"`
}

// Grants 展示当前授权和最新策略同步状态，包含并入批次的任务。
func (s *Service) Grants(ctx context.Context, q GrantQuery) (GrantPage, error) {
	page := GrantPage{Data: []GrantView{}, Page: max(q.Page, 1), PageSize: q.PageSize, BusinessTimezone: s.loc.String()}
	if page.PageSize <= 0 {
		page.PageSize = 10
	}
	db := s.db.WithContext(ctx).Table("user_hidden_library_grants g").
		Joins("JOIN hidden_library_configs c ON g.library_id=c.library_id").
		Joins("JOIN users u ON u.id=g.user_id")
	if q.LibraryID != "" {
		db = db.Where("g.library_id=?", q.LibraryID)
	}
	if k := strings.TrimSpace(q.Username); k != "" {
		db = db.Where("u.username ILIKE ?", "%"+k+"%")
	}
	now := time.Now()
	switch q.Status {
	case "active":
		db = db.Where("g.status='active' AND g.expires_at>?", now)
	case "expired":
		db = db.Where("g.status='expired' OR (g.status='active' AND g.expires_at<=?)", now)
	case "revoked":
		db = db.Where("g.status='revoked'")
	case "":
	default:
		return page, ErrInvalid
	}
	if err := db.Count(&page.Total).Error; err != nil {
		return page, err
	}
	page.TotalPages = int((page.Total + int64(page.PageSize) - 1) / int64(page.PageSize))
	err := db.Select(`g.*,u.username,c.library_name, COALESCE((SELECT status FROM emby_policy_sync_tasks t WHERE t.user_id=g.user_id ORDER BY CASE WHEN t.status IN ('pending','processing') THEN 0 ELSE 1 END, t.created_at DESC,t.id DESC LIMIT 1),'unknown') AS sync_status`).
		Order("g.updated_at DESC,g.id DESC").Offset((page.Page - 1) * page.PageSize).Limit(page.PageSize).Scan(&page.Data).Error
	for i := range page.Data {
		g := &page.Data[i]
		if g.Status == "active" && !g.ExpiresAt.After(now) {
			g.Status = "expired"
			g.SyncStatus = "awaiting_expiry"
		}
	}
	return page, err
}
