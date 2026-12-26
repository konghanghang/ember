package telegram

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
)

const pendingRejectTTL = 5 * time.Minute

// EnqueuePendingReject 创建一条待确认拒绝记录
func EnqueuePendingReject(ctx context.Context, chatID int64, adminUserID, subscriptionID string, messageID *int64, hasPhoto bool, originalText string) error {
	// 入队前阻止本人创建拒绝上下文，完成时仍须在订阅事务内重验。
	if actor, _ := permission.Operator(ctx); actor != "" {
		var sub models.Subscription
		if err := db.DB.WithContext(ctx).Select("user_id").Where("id = ?", subscriptionID).First(&sub).Error; err != nil {
			return err
		}
		if actor == sub.UserID {
			return permission.ErrProtectedTarget
		}
	}
	now := time.Now().UTC()
	record := &models.BotPendingRejectRequest{
		ChatID:         chatID,
		AdminUserID:    adminUserID,
		SubscriptionID: subscriptionID,
		MessageID:      messageID,
		HasPhoto:       hasPhoto,
		OriginalText:   originalText,
		ExpiresAt:      now.Add(pendingRejectTTL),
	}
	if err := db.DB.WithContext(ctx).Create(record).Error; err != nil {
		return err
	}
	logging.InfoCtx(ctx, "[PendingReject] 入队成功 chatId=%d adminUserId=%s subscriptionId=%s", chatID, adminUserID, subscriptionID)
	return nil
}

// PopPendingReject 原子性地取出并删除指定操作者最新未过期的拒绝待确认记录
func PopPendingReject(ctx context.Context, chatID int64, adminUserID string) (*models.BotPendingRejectRequest, error) {
	adminUserID = strings.TrimSpace(adminUserID)
	if adminUserID == "" {
		return nil, nil
	}

	var record models.BotPendingRejectRequest
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.
			Where(`"chat_id" = ? AND "admin_user_id" = ? AND "expires_at" > ?`, chatID, adminUserID, time.Now().UTC()).
			Order(`"created_at" DESC`).
			First(&record).Error
		if err != nil {
			return err
		}
		return tx.Delete(&record).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}

// PeekPendingReject 非破坏性读取指定操作者最新未过期的拒绝待确认记录。
func PeekPendingReject(ctx context.Context, chatID int64, adminUserID string) (*models.BotPendingRejectRequest, error) {
	adminUserID = strings.TrimSpace(adminUserID)
	if adminUserID == "" {
		return nil, nil
	}

	var record models.BotPendingRejectRequest
	err := db.DB.WithContext(ctx).
		Where(`"chat_id" = ? AND "admin_user_id" = ? AND "expires_at" > ?`, chatID, adminUserID, time.Now().UTC()).
		Order(`"created_at" DESC`).
		First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}

// CleanupExpiredPendingRejects 清理过期的待确认拒绝记录
func CleanupExpiredPendingRejects(ctx context.Context) (int64, error) {
	result := db.DB.WithContext(ctx).
		Where(`"expires_at" < ?`, time.Now().UTC()).
		Delete(&models.BotPendingRejectRequest{})
	return result.RowsAffected, result.Error
}
