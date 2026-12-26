package notifier

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// ResourceSubmissionNotification 只承载面向投稿人的结论，不传分享凭据和管理端审核备注。
type ResourceSubmissionNotification struct {
	TelegramID    int64  `json:"telegramId"`
	SubmissionID  string `json:"submissionId"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	AwardedPoints int    `json:"awardedPoints"`
	BonusPoints   int    `json:"bonusPoints,omitempty"`
	Balance       int64  `json:"balance"`
	ReviewNote    string `json:"reviewNote,omitempty"`
}

type HiddenLibraryExpiryNotification struct {
	TelegramID  int64  `json:"telegramId"`
	GrantID     string `json:"grantId"`
	LibraryName string `json:"libraryName"`
	ExpiresAt   string `json:"expiresAt"`
}

// NotifyResourceSubmission 仅通过时展示实际积分，仅驳回时展示用户可见的原因。
func (n *BotNotifier) NotifyResourceSubmission(ctx context.Context, data ResourceSubmissionNotification) error {
	if data.TelegramID <= 0 || strings.TrimSpace(data.SubmissionID) == "" || strings.TrimSpace(data.Title) == "" {
		return errors.New("invalid_submission_notification")
	}
	switch data.Status {
	case "approved":
		data.ReviewNote = ""
	case "rejected":
		data.AwardedPoints, data.BonusPoints = 0, 0
	default:
		return errors.New("invalid_submission_status")
	}
	return n.notifyResourcePoints(ctx, "/notify/resource-submission", data)
}

func (n *BotNotifier) NotifyHiddenLibraryExpiry(ctx context.Context, data HiddenLibraryExpiryNotification) error {
	if _, err := time.Parse(time.RFC3339, data.ExpiresAt); err != nil || data.TelegramID <= 0 || strings.TrimSpace(data.GrantID) == "" || strings.TrimSpace(data.LibraryName) == "" {
		return errors.New("invalid_library_expiry_notification")
	}
	return n.notifyResourcePoints(ctx, "/notify/hidden-library-expiry", data)
}

// 私聊仅接受明确投递成功的回执。拒绝跳转，避免凭证外发或重放，错误不透传 Bot 响应和请求参数。
func (n *BotNotifier) notifyResourcePoints(ctx context.Context, path string, data any) error {
	if n == nil || n.client == nil || n.secret == "" || !n.IsConfigured() {
		return errors.New("bot_not_configured")
	}
	client := *n.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var receipt ReminderDeliveryResult
	if err := n.postAndDecodeWithClient(ctx, &client, path, data, &receipt); err != nil {
		return errors.New("bot_notification_failed")
	}
	if !receipt.OK || !receipt.Sent {
		return errors.New("bot_notification_not_sent")
	}
	return nil
}
