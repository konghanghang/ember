package resourcepoints

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

type Query struct {
	Page     int    `form:"page" binding:"omitempty,min=1,max=1000000"`
	PageSize int    `form:"pageSize" binding:"omitempty,min=1,max=100"`
	Status   string `form:"status" binding:"max=32"`
	Keyword  string `form:"keyword" binding:"max=200"`
}

type Page struct {
	BusinessTimezone string  `json:"businessTimezone"`
	Data             []*View `json:"data"`
	Total            int64   `json:"total"`
	Page             int     `json:"page"`
	PageSize         int     `json:"pageSize"`
	TotalPages       int     `json:"totalPages"`
	UserID           string  `json:"userId,omitempty"`
	Remaining        int     `json:"remaining"`
	DailyLimit       int     `json:"dailyLimit"`
	BasePoints       int     `json:"basePoints"`
	Enabled          bool    `json:"enabled"`
}

type View struct {
	BonusLimit    *int                    `json:"bonusLimit,omitempty"`
	BonusPoints   int                     `json:"bonusPoints,omitempty"`
	AwardedPoints int                     `json:"awardedPoints,omitempty"`
	ID            string                  `json:"id"`
	UserID        string                  `json:"userId"`
	Username      string                  `json:"username,omitempty"`
	Title         string                  `json:"title"`
	MediaType     string                  `json:"mediaType"`
	TmdbID        *int64                  `json:"tmdbId,omitempty"`
	Source        string                  `json:"source"`
	Status        string                  `json:"status"`
	BasePoints    int                     `json:"basePoints"`
	ReviewNote    string                  `json:"reviewNote,omitempty"`
	Note          string                  `json:"note,omitempty"`
	CreatedAt     time.Time               `json:"createdAt"`
	UpdatedAt     time.Time               `json:"updatedAt"`
	CanReview     bool                    `json:"canReview"`
	DuplicateTmdb bool                    `json:"duplicateTmdb,omitempty"`
	ShareURL      string                  `json:"shareUrl,omitempty"`
	Password      string                  `json:"password,omitempty"`
	Items         []models.SubmissionItem `json:"items,omitempty"`
	AttemptID     string                  `json:"attemptId,omitempty"`
	SelectedIDs   []string                `json:"selectedIds,omitempty"`
	ReceivedIDs   []string                `json:"receivedIds,omitempty"`
	FailedIDs     []string                `json:"failedIds,omitempty"`
	TransferError string                  `json:"transferError,omitempty"`
}

func viewOf(r *models.ResourceSubmission) *View {
	return &View{
		ID: r.ID, UserID: r.UserID, Title: r.Title, MediaType: r.MediaType, TmdbID: r.TmdbID,
		Source: r.Source, Status: r.Status, BasePoints: r.BasePoints, BonusPoints: r.BonusPoints, AwardedPoints: r.AwardedPoints, Note: r.Note, ReviewNote: r.ReviewNote,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

const summaryColumns = "r.id,r.user_id,r.title,r.media_type,r.tmdb_id,r.source,r.status,r.base_points,r.bonus_points,r.awarded_points,r.note,r.review_note,r.created_at,r.updated_at"

type summary struct {
	models.ResourceSubmission
	Username      string
	DuplicateTmdb bool
}

// 只把同类型 TMDB 的历史投稿或已入库求片作为提示，不作为本次入库证据。
func reviewQuery(db *gorm.DB, detail bool) *gorm.DB {
	fields := summaryColumns
	if detail {
		fields = "r.*"
	}
	return db.Table("resource_submissions AS r").Joins("JOIN users u ON u.id=r.user_id").Select(fields + `,
 u.username, (r.tmdb_id IS NOT NULL AND (
 EXISTS(SELECT 1 FROM resource_submissions prev WHERE prev.id<>r.id AND prev.tmdb_id=r.tmdb_id AND prev.media_type=r.media_type AND prev.status<>'rejected')
 OR EXISTS(SELECT 1 FROM subscriptions sub WHERE sub.status='INGESTED' AND sub.tmdb_id=r.tmdb_id::text AND sub.type=upper(r.media_type))
 )) AS duplicate_tmdb`)
}

func (s *Service) List(ctx context.Context, q Query, m Member, actor *models.User) (*Page, error) {
	db := s.db.WithContext(ctx)
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 {
		q.PageSize = 10
	}
	page := &Page{BusinessTimezone: s.loc.String(), Page: q.Page, PageSize: q.PageSize, Data: []*View{}}
	base := db.Table("resource_submissions AS r")
	if actor == nil {
		id, err := memberID(db, m)
		if err != nil {
			return nil, err
		}
		cfg, err := s.settings(ctx)
		if err != nil {
			return nil, ErrUnavailable
		}
		page.UserID = id
		page.Enabled, page.BasePoints, page.DailyLimit = cfg.Enabled, cfg.BasePoints, cfg.DailyLimit
		page.Remaining, err = s.remaining(db, id, cfg.DailyLimit, time.Now())
		if err != nil {
			return nil, err
		}
		base = base.Where("r.user_id=?", id)
	} else {
		if !canReview(actor, "") {
			return nil, ErrForbidden
		}
		if err := Recover(ctx, s.db); err != nil {
			return nil, err
		}
		base = reviewQuery(db, false)
		if k := strings.TrimSpace(q.Keyword); k != "" {
			base = base.Where("r.title ILIKE ? OR u.username ILIKE ?", "%"+k+"%", "%"+k+"%")
		}
	}
	if q.Status != "" {
		base = base.Where("r.status=?", q.Status)
	}
	if err := base.Session(&gorm.Session{}).Select("r.id").Count(&page.Total).Error; err != nil {
		return nil, err
	}
	page.TotalPages = int((page.Total + int64(q.PageSize) - 1) / int64(q.PageSize))
	var rows []summary
	if actor == nil {
		base = base.Select(summaryColumns)
	}
	if err := base.Order("r.created_at DESC,r.id DESC").Limit(q.PageSize).Offset((q.Page - 1) * q.PageSize).Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		row := &rows[i]
		v := viewOf(&row.ResourceSubmission)
		// 会员仅能看驳回原因，不展示内部审核备注。
		if !canReview(actor, row.UserID) && row.Status != "rejected" {
			v.ReviewNote = ""
		}
		v.Username, v.DuplicateTmdb, v.CanReview = row.Username, row.DuplicateTmdb, canReview(actor, row.UserID)
		page.Data = append(page.Data, v)
	}
	return page, nil
}

func (s *Service) Detail(ctx context.Context, actor *models.User, id string) (*View, error) {
	if err := Recover(ctx, s.db); err != nil {
		return nil, err
	}
	var r summary
	err := reviewQuery(s.db.WithContext(ctx), true).Where("r.id=?", id).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !canReview(actor, r.UserID) {
		return nil, ErrForbidden
	}
	if err := checkReviewer(s.db.WithContext(ctx), actor.ID, r.UserID); err != nil {
		return nil, err
	}
	share, err := s.decrypt(&r.ResourceSubmission)
	if err != nil {
		return nil, err
	}
	v := viewOf(&r.ResourceSubmission)
	v.Username, v.CanReview, v.DuplicateTmdb = r.Username, true, r.DuplicateTmdb
	cfg, err := s.settings(ctx)
	if err != nil {
		return nil, ErrUnavailable
	}
	v.BonusLimit = &cfg.BonusLimit
	v.ShareURL, v.Password = "https://115.com/s/"+share.Code, share.Password
	v.Items, v.AttemptID, v.TransferError = r.Items, r.AttemptID, r.TransferError
	v.SelectedIDs, v.ReceivedIDs, v.FailedIDs = r.SelectedIDs, r.ReceivedIDs, r.FailedIDs
	return v, nil
}
