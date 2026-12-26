package resourcepoints

import (
	"context"
	"time"

	"github.com/konghang/ember/backend/internal/async"
	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

type Notifier interface {
	NotifyResourceSubmission(context.Context, notifier.ResourceSubmissionNotification) error
	NotifyHiddenLibraryExpiry(context.Context, notifier.HiddenLibraryExpiryNotification) error
}

func (s *Service) WithNotifier(n Notifier) *Service {
	s.notifier = n
	return s
}

// 审核提交后再查当前绑定，通知失败不改变已提交的结果。
func (s *Service) notifyReview(ctx context.Context, userID string, data notifier.ResourceSubmissionNotification) {
	n := s.notifier
	if n == nil {
		return
	}
	async.SafeGoCtx(ctx, "submission.review", func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var u models.User
		if err := s.db.WithContext(ctx).Select("telegram_id").Where("id=? AND is_active", userID).Find(&u).Error; err != nil {
			logging.InfoCtx(ctx, "[Submission] 查询通知绑定失败 submissionId=%s errorType=%T", data.SubmissionID, err)
			return
		}
		if u.TelegramID == nil || *u.TelegramID <= 0 {
			logging.InfoCtx(ctx, "[Submission] 无有效绑定，跳过审核通知 submissionId=%s", data.SubmissionID)
			return
		}
		data.TelegramID = *u.TelegramID
		if err := n.NotifyResourceSubmission(ctx, data); err != nil {
			logging.InfoCtx(ctx, "[Submission] 审核通知失败 submissionId=%s status=%s errorType=%T", data.SubmissionID, data.Status, err)
			return
		}
		logging.InfoCtx(ctx, "[Submission] 审核通知已发送 submissionId=%s status=%s", data.SubmissionID, data.Status)
	})
}

func inReminderWindow(now, expiry time.Time, days int) bool {
	return expiry.After(now) && !expiry.After(now.AddDate(0, 0, days))
}

// RemindHiddenLibraries 按业务日扫描，停售不影响存量授权的提醒。
func RemindHiddenLibraries(ctx context.Context, database *gorm.DB, loc *time.Location, n Notifier) error {
	cfg, err := config.NewConfigService().HiddenLibrary(ctx)
	if err != nil || cfg.RemindDays == 0 || n == nil {
		return err
	}
	db := database.WithContext(ctx)
	now := time.Now().In(loc)
	var rows []models.UserHiddenLibraryGrant
	err = db.Select("id, version, expires_at").Where("status='active' AND expires_at>? AND expires_at<=?", now, now.AddDate(0, 0, cfg.RemindDays)).
		Where("expiry_notified_for IS DISTINCT FROM expires_at").Order("expires_at,id").Find(&rows).Error
	if err != nil {
		return err
	}
	for _, g := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := remindGrant(ctx, db, loc, cfg.RemindDays, g, n); err != nil {
			logging.InfoCtx(ctx, "[HiddenLibrary] 临期提醒失败 grantId=%s version=%d errorType=%T", g.ID, g.Version, err)
		}
	}
	return nil
}

func remindGrant(ctx context.Context, db *gorm.DB, loc *time.Location, days int, g models.UserHiddenLibraryGrant, n Notifier) error {
	// 先领取本期唯一一次发送机会。未绑定用户不占用机会，发送结果不明时不重复打扰。
	res := db.Exec(`UPDATE user_hidden_library_grants g SET expiry_notified_for=g.expires_at
		FROM users u, hidden_library_configs c
		WHERE g.user_id=u.id AND u.is_active AND u.telegram_id>0
		AND c.library_id=g.library_id AND NOT c.unavailable
		AND g.id=? AND g.version=? AND g.status='active' AND g.expires_at=? AND g.expires_at>?
		AND g.expiry_notified_for IS DISTINCT FROM g.expires_at`, g.ID, g.Version, g.ExpiresAt, time.Now())
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		logging.InfoCtx(ctx, "[HiddenLibrary] 无有效绑定或无需提醒 grantId=%s", g.ID)
		return nil
	}
	// 外部调用前重新读取绑定与授权，避免续期、撤销后发送旧期限。
	var recipient struct {
		TelegramID  int64
		LibraryName string
	}
	res = db.Table("user_hidden_library_grants g").Select("u.telegram_id,c.library_name").
		Joins("JOIN users u ON g.user_id=u.id AND u.is_active AND u.telegram_id>0").
		Joins("JOIN hidden_library_configs c ON g.library_id=c.library_id AND NOT c.unavailable").
		Where("g.id=? AND g.version=? AND g.status='active' AND g.expires_at=?", g.ID, g.Version, g.ExpiresAt).Scan(&recipient)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 || !inReminderWindow(time.Now().In(loc), g.ExpiresAt, days) {
		logging.InfoCtx(ctx, "[HiddenLibrary] 领取后授权或绑定已变化，跳过提醒 grantId=%s version=%d", g.ID, g.Version)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	err := n.NotifyHiddenLibraryExpiry(ctx, notifier.HiddenLibraryExpiryNotification{
		TelegramID: recipient.TelegramID, GrantID: g.ID, LibraryName: recipient.LibraryName, ExpiresAt: g.ExpiresAt.In(loc).Format(time.RFC3339),
	})
	if err == nil {
		logging.InfoCtx(ctx, "[HiddenLibrary] 临期提醒已发送 grantId=%s version=%d", g.ID, g.Version)
	}
	return err
}
