package audit

import (
	"context"
	"errors"
	"time"

	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/models"
)

type Filter struct {
	Page     int    `form:"page" binding:"omitempty,min=1,max=1000000"`
	PageSize int    `form:"pageSize" binding:"omitempty,min=1,max=100"`
	From     string `form:"from"`
	To       string `form:"to"`
	Operator string `form:"operator"`
	Target   string `form:"target"`
	Action   string `form:"action"`
	Result   string `form:"result"`
}

var ErrDate = errors.New("日期范围无效")

func (f Filter) bounds(loc *time.Location) (start, end time.Time, err error) {
	if f.From != "" {
		start, err = time.ParseInLocation(time.DateOnly, f.From, loc)
		if err != nil {
			return start, end, ErrDate
		}
	}
	if f.To != "" {
		end, err = time.ParseInLocation(time.DateOnly, f.To, loc)
		end = end.AddDate(0, 0, 1)
		if err != nil || !end.After(start) {
			return start, end, ErrDate
		}
	}
	return
}

func List(ctx context.Context, f Filter) ([]models.AdminOperationLog, int64, error) {
	loc := config.LoadConfiguredTimezone()
	start, end, err := f.bounds(loc)
	if err != nil {
		return nil, 0, err
	}
	q := db.DB.WithContext(ctx).Model(&models.AdminOperationLog{})
	if !start.IsZero() {
		q = q.Where("created_at >= ?", start)
	}
	if !end.IsZero() {
		q = q.Where("created_at < ?", end)
	}
	if f.Operator != "" {
		q = q.Where("operator_id = ? OR operator_name ILIKE ?", f.Operator, "%"+f.Operator+"%")
	}
	if f.Target != "" {
		q = q.Where("target_id = ? OR target_name ILIKE ? OR jsonb_exists(issue_details->'codeIds', ?)", f.Target, "%"+f.Target+"%", f.Target)
	}
	// 单张动作名是批量动作名的前缀，选中完整动作时区分两者。
	if f.Action == "CreateRedemptionCode" || f.Action == "CreateRedemptionCodesBatch" {
		q = q.Where("action = ?", f.Action)
	} else if f.Action != "" {
		q = q.Where("action ILIKE ?", "%"+f.Action+"%")
	}
	if f.Result != "" {
		q = q.Where("result = ?", f.Result)
	}
	var total int64
	if err = q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if f.PageSize == 0 {
		f.PageSize = 20
	}
	rows := []models.AdminOperationLog{}
	err = q.Order("created_at DESC, id DESC").Offset((max(f.Page, 1) - 1) * f.PageSize).Limit(f.PageSize).Find(&rows).Error
	for i := range rows {
		rows[i].CreatedAt = rows[i].CreatedAt.In(loc)
		if details := rows[i].IssueDetails; details != nil && details.ExpiresAt != nil {
			deadline := details.ExpiresAt.In(loc)
			details.ExpiresAt = &deadline
		}
	}
	return rows, total, err
}
