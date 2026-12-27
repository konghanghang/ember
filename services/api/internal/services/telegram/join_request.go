package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 申请单不使用群内 pending 状态，旧版超时任务也不能对申请人执行踢出。
const (
	joinSource     = "join_request"
	joinDelivering = "join_delivering"
	joinPending    = "join_pending"
	joinConfirm    = "join_confirm"
	joinApproving  = "join_approving"
	joinApproved   = "join_approved"
	joinJoined     = "join_joined"
	joinDeclining  = "join_declining"
	joinDeclined   = "join_declined"
	joinReview     = "join_review"
	joinSuperseded = "join_superseded"
	joinLeft       = "join_left"
	joinPaused     = "join_paused"
)

var (
	ErrJoinRequestDisabled = errors.New("本群未开启入群申请验证")
	ErrJoinRequestUnknown  = errors.New("申请结果待管理员核对，请勿重复提交")
)

type CreateJoinRequestInput struct {
	ChatID              int64  `json:"chatId" binding:"lt=0"`
	TelegramUserID      int64  `json:"telegramUserId" binding:"gt=0"`
	TelegramUsername    string `json:"telegramUsername"`
	TelegramDisplayName string `json:"telegramDisplayName"`
	UpdateID            int64  `json:"updateId" binding:"gt=0"`
	RequestedAt         int64  `json:"requestedAt" binding:"gt=0"`
	IsPremium           bool   `json:"isPremium"`
}

type JoinDeliveryInput struct {
	ID               string `json:"id" binding:"required,max=32"`
	TelegramUserID   int64  `json:"telegramUserId" binding:"gt=0"`
	Delivered        *bool  `json:"delivered" binding:"required"`
	PrivateMessageID int64  `json:"privateMessageId"`
}

type JoinConfirmInput struct {
	ID               string `json:"id" binding:"required,max=32"`
	TelegramUserID   int64  `json:"telegramUserId" binding:"gt=0"`
	PrivateMessageID int64  `json:"privateMessageId" binding:"gt=0"`
}

type JoinMemberInput struct {
	ChatID          int64 `json:"chatId" binding:"lt=0"`
	TelegramUserID  int64 `json:"telegramUserId" binding:"gt=0"`
	UpdateID        int64 `json:"updateId" binding:"gt=0"`
	EventAt         int64 `json:"eventAt" binding:"gt=0"`
	Joined          *bool `json:"joined" binding:"required"`
	ViaJoinRequest  bool  `json:"viaJoinRequest"`
	ActorIsBot      bool  `json:"actorIsBot"`
	ActorTelegramID int64 `json:"actorTelegramId"`
}

type JoinCheckInput struct {
	VerificationID string `json:"verificationId" binding:"required,max=32"`
	ChatID         int64  `json:"chatId" binding:"lt=0"`
	TelegramUserID int64  `json:"telegramUserId" binding:"gt=0"`
	Action         string `json:"action" binding:"oneof=approve decline"`
}

type JoinRequestResult struct {
	Allowed          bool   `json:"allowed,omitempty"`
	ID               string `json:"id,omitempty"`
	Status           string `json:"status"`
	Token            string `json:"token,omitempty"`
	TimeoutSeconds   int    `json:"timeoutSeconds,omitempty"`
	RequireInitData  bool   `json:"requireInitData"`
	Duplicate        bool   `json:"duplicate,omitempty"`
	SkipVerification bool   `json:"skipVerification"`
	Welcome          bool   `json:"welcome"`
}

func (s *GroupModerationService) joinEnabled(chat int64) bool {
	if s.config == nil || s.config.GetString("telegram_group_verify_enabled") != "true" {
		return false
	}
	target, err := strconv.ParseInt(strings.TrimSpace(s.config.GetString("TELEGRAM_GROUP_CHAT_ID")), 10, 64)
	return err == nil && target == chat && chat < 0
}

// 同群同人的并发首单尚无行可锁，事务锁同时保护旧批次失效和新批次创建。
func lockLatestJoin(tx *gorm.DB, chat, user int64) (models.TelegramGroupVerification, error) {
	var v models.TelegramGroupVerification
	key := fmt.Sprintf("join:%d:%d", chat, user)
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", key).Error; err != nil {
		return v, err
	}
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("source = ? AND chat_id = ? AND telegram_user_id = ?", joinSource, chat, user).Order("requested_at DESC, request_update_id DESC").Limit(1).Find(&v).Error
	return v, err
}

// Telegram 长期无更新后序号可能重置，仅在同一秒内按更新 ID 排序。
func olderJoinEvent(v models.TelegramGroupVerification, at time.Time, id int64) bool {
	if v.MemberEventAt != nil && (at.Before(*v.MemberEventAt) || (at.Equal(*v.MemberEventAt) && v.MemberUpdateID != nil && id <= *v.MemberUpdateID)) {
		return true
	}
	return v.RequestedAt != nil && (at.Before(*v.RequestedAt) || (at.Equal(*v.RequestedAt) && v.RequestUpdateID != nil && id <= *v.RequestUpdateID))
}

// 迟到的申请不得作废已开始的直接入群验证。同秒事件按 Telegram 的更新编号排序。
func hasNewerDirect(tx *gorm.DB, chat, user int64, at time.Time, updateID int64) (bool, error) {
	var newer models.TelegramGroupVerification
	result := tx.Select("id").Where("source = ? AND chat_id = ? AND telegram_user_id = ?", "direct", chat, user).
		Where("(member_event_at, member_update_id) >= (?, ?)", at, updateID).Limit(1).Find(&newer)
	return newer.ID != "", result.Error
}

// 新申请或已批准的成员事件证明先前的入群已结束，避免旧单超时误踢新成员。
func retireDirectVerification(tx *gorm.DB, chat, user int64, at time.Time, updateID int64) error {
	return tx.Model(&models.TelegramGroupVerification{}).
		Where("source = ? AND chat_id = ? AND telegram_user_id = ? AND status = ?", "direct", chat, user, models.TelegramGroupVerifyStatusPending).
		Where("(member_event_at, member_update_id) < (?, ?) OR (member_event_at IS NULL AND created_at < ?)", at, updateID, at).
		Updates(map[string]any{"status": models.TelegramGroupVerifyStatusLeft, "resolved_at": at}).Error
}

func (s *GroupModerationService) CreateJoinRequest(ctx context.Context, in CreateJoinRequestInput) (*JoinRequestResult, error) {
	if !s.joinEnabled(in.ChatID) {
		return nil, ErrJoinRequestDisabled
	}
	now := s.nowFn().UTC()
	at := time.Unix(in.RequestedAt, 0).UTC()
	out := &JoinRequestResult{}
	premium := in.IsPremium && s.config.GetString("telegram_group_verify_skip_premium") == "true"
	var v models.TelegramGroupVerification
	err := s.getDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		prev, err := lockLatestJoin(tx, in.ChatID, in.TelegramUserID)
		if err != nil {
			return err
		}
		newer, err := hasNewerDirect(tx, in.ChatID, in.TelegramUserID, at, in.UpdateID)
		if err != nil {
			return err
		}
		if newer || olderJoinEvent(prev, at, in.UpdateID) {
			out.Duplicate = true
			out.Status = prev.Status
			return nil
		}
		if err := retireDirectVerification(tx, in.ChatID, in.TelegramUserID, at, in.UpdateID); err != nil {
			return err
		}
		if prev.ID != "" && prev.Status != joinJoined && prev.Status != joinLeft && prev.Status != joinDeclined && prev.Status != joinSuperseded {
			if err := tx.Model(&prev).Updates(map[string]any{"status": joinSuperseded, "resolved_at": now}).Error; err != nil {
				return err
			}
		}
		token, err := generateVerifyToken()
		if err != nil {
			return err
		}
		v = models.TelegramGroupVerification{Source: joinSource, ChatID: in.ChatID, TelegramUserID: in.TelegramUserID,
			TelegramUsername: strings.TrimSpace(in.TelegramUsername), TelegramDisplayName: strings.TrimSpace(in.TelegramDisplayName),
			RequestUpdateID: &in.UpdateID, RequestedAt: &at, TokenHash: hashVerifyToken(token), Status: joinDelivering, ExpiresAt: at.Add(5 * time.Minute)}
		if !v.ExpiresAt.After(now) {
			v.Status = joinReview
		} else if !premium {
			out.Token = token
			out.RequireInitData = s.config.IsTelegramMiniAppReady()
			out.TimeoutSeconds = s.config.GetTelegramGroupVerifyTimeoutSeconds()
		}
		if err := tx.Create(&v).Error; err != nil {
			return err
		}
		out.ID, out.Status = v.ID, v.Status
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !out.Duplicate {
		logging.InfoCtx(ctx, "[GroupVerify] 收到入群申请 verificationId=%s status=%s premiumExempt=%t", v.ID, v.Status, premium)
	}
	if premium && out.Status == joinDelivering && !out.Duplicate {
		return s.decideJoin(ctx, v, true)
	}
	return out, nil
}

func (s *GroupModerationService) findJoin(ctx context.Context, id string, user int64) (models.TelegramGroupVerification, error) {
	var v models.TelegramGroupVerification
	err := s.getDB().WithContext(ctx).Where("id = ? AND source = ?", id, joinSource).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return v, ErrGroupVerificationNotFound
	}
	if err != nil {
		return v, err
	}
	if user != v.TelegramUserID {
		return v, ErrGroupVerificationUserMismatch
	}
	if !s.joinEnabled(v.ChatID) {
		return v, ErrJoinRequestDisabled
	}
	return v, nil
}

// 私聊成功送达之后才开始业务倒计时。重复回执不能延长有效期。
func (s *GroupModerationService) DeliverJoinRequest(ctx context.Context, in JoinDeliveryInput) (*JoinRequestResult, error) {
	v, err := s.findJoin(ctx, in.ID, in.TelegramUserID)
	if err != nil {
		return nil, err
	}
	if v.Status != joinDelivering {
		return &JoinRequestResult{ID: v.ID, Status: v.Status, Duplicate: true}, nil
	}
	status := joinReview
	changes := map[string]any{}
	if in.Delivered != nil && *in.Delivered && in.PrivateMessageID > 0 {
		status = joinPending
		changes["private_message_id"] = in.PrivateMessageID
		changes["expires_at"] = s.nowFn().UTC().Add(time.Duration(s.config.GetTelegramGroupVerifyTimeoutSeconds()) * time.Second)
	}
	changes["status"] = status
	return s.advanceJoin(ctx, v, changes)
}

func (s *GroupModerationService) ConfirmJoinRequest(ctx context.Context, in JoinConfirmInput) (*JoinRequestResult, error) {
	v, err := s.findJoin(ctx, in.ID, in.TelegramUserID)
	if err != nil {
		return nil, err
	}
	if v.PrivateMessageID == nil || *v.PrivateMessageID != in.PrivateMessageID {
		return nil, ErrGroupVerificationUserMismatch
	}
	if v.Status != joinConfirm {
		return &JoinRequestResult{ID: v.ID, Status: v.Status}, nil
	}
	return s.decideJoin(ctx, v, true)
}

// 所有交互按来源、批次和前态竞争。网页与私聊确认不得越过原申请截止时间。
func (s *GroupModerationService) advanceJoin(ctx context.Context, v models.TelegramGroupVerification, changes map[string]any) (*JoinRequestResult, error) {
	now := s.nowFn().UTC()
	next := changes["status"].(string)
	q := s.getDB().WithContext(ctx).Model(&models.TelegramGroupVerification{}).Where("id = ? AND source = ? AND status = ?", v.ID, joinSource, v.Status)
	switch next {
	case joinApproving, joinConfirm, joinPending:
		if !v.ExpiresAt.After(now) {
			return nil, ErrGroupVerificationExpired
		}
		q = q.Where("expires_at > ?", now)
	case joinDeclining:
		q = q.Where("expires_at <= ?", now)
	case joinDeclined, joinJoined, joinLeft, joinSuperseded:
		changes["resolved_at"] = now
	}
	changes["updated_at"] = now
	result := q.Updates(changes)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, ErrGroupVerificationCompleted
	}
	logging.InfoCtx(ctx, "[GroupVerify] 申请状态变更 verificationId=%s from=%s status=%s", v.ID, v.Status, next)
	return &JoinRequestResult{ID: v.ID, Status: next}, nil
}

// 先提交处置权，Telegram 响应与成员事件可乱序到达。未确认的外部操作绝不自动重发。
func (s *GroupModerationService) decideJoin(ctx context.Context, v models.TelegramGroupVerification, approve bool) (*JoinRequestResult, error) {
	action, claim, done := "decline", joinDeclining, joinDeclined
	if approve {
		action, claim, done = "approve", joinApproving, joinApproved
	}
	if !s.joinEnabled(v.ChatID) {
		return nil, ErrJoinRequestDisabled
	}
	if _, err := s.advanceJoin(ctx, v, map[string]any{"status": claim}); err != nil {
		return nil, err
	}
	ctx = context.WithoutCancel(ctx)
	v.Status = claim
	var current models.TelegramGroupVerification
	if err := s.getDB().WithContext(ctx).Where("id = ? AND source = ?", v.ID, joinSource).First(&current).Error; err != nil {
		return nil, err
	}
	if current.Status != claim {
		return &JoinRequestResult{ID: v.ID, Status: current.Status}, nil
	}
	if !s.joinEnabled(v.ChatID) {
		return s.advanceJoin(ctx, v, map[string]any{"status": joinPaused})
	}
	if s.notifier == nil || s.notifier.NotifyGroupJoinRequest(ctx, v.ChatID, v.TelegramUserID, v.ID, action) != nil {
		logging.InfoCtx(ctx, "[GroupVerify] 申请处置结果待核对 verificationId=%s action=%s", v.ID, action)
		done = joinReview
	}
	out, err := s.advanceJoin(ctx, v, map[string]any{"status": done})
	if errors.Is(err, ErrGroupVerificationCompleted) {
		var latest models.TelegramGroupVerification
		if e := s.getDB().Where("id = ?", v.ID).First(&latest).Error; e != nil {
			return nil, e
		}
		return &JoinRequestResult{ID: v.ID, Status: latest.Status}, nil
	}
	if err == nil && done == joinReview {
		return nil, ErrJoinRequestUnknown
	}
	return out, err
}

// ProcessExpiredJoinRequests 只拒绝已投递的到期申请，崩溃时未确认的投递和审批留待人工核对。
func (s *GroupModerationService) ProcessExpiredJoinRequests(ctx context.Context) (int, error) {
	now := s.nowFn().UTC()
	db := s.getDB().WithContext(ctx)
	active := []string{joinDelivering, joinPending, joinConfirm, joinApproving, joinDeclining}
	var chat int64
	if s.config != nil {
		chat, _ = strconv.ParseInt(strings.TrimSpace(s.config.GetString("TELEGRAM_GROUP_CHAT_ID")), 10, 64)
	}
	paused := db.Model(&models.TelegramGroupVerification{}).Where("source = ? AND status IN ?", joinSource, active)
	if s.joinEnabled(chat) {
		paused = paused.Where("chat_id <> ?", chat)
	}
	if err := paused.Update("status", joinPaused).Error; err != nil {
		return 0, err
	}
	if err := db.Model(&models.TelegramGroupVerification{}).Where("source = ? AND ((status = ? AND expires_at <= ?) OR (status IN ? AND updated_at < ?))", joinSource, joinDelivering, now, []string{joinApproving, joinDeclining}, now.Add(-time.Minute)).Update("status", joinReview).Error; err != nil {
		return 0, err
	}
	var rows []models.TelegramGroupVerification
	if err := db.Where("source = ? AND status IN ? AND expires_at <= ?", joinSource, []string{joinPending, joinConfirm}, now).Order("expires_at").Limit(50).Find(&rows).Error; err != nil {
		return 0, err
	}
	n := 0
	for _, v := range rows {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		_, err := s.decideJoin(ctx, v, false)
		if err != nil {
			if !errors.Is(err, ErrGroupVerificationCompleted) {
				logging.InfoCtx(ctx, "[GroupVerify] 超时申请处置未完成 verificationId=%s errorType=%T", v.ID, err)
			}
			continue
		}
		n++
	}
	return n, nil
}

// ObserveJoinMember 只消费本次入群的授权。成员事件可能先于批准回执到达。
func (s *GroupModerationService) ObserveJoinMember(ctx context.Context, in JoinMemberInput) (*JoinRequestResult, error) {
	out := &JoinRequestResult{}
	if in.Joined == nil || !s.joinEnabled(in.ChatID) {
		return out, nil
	}
	err := s.getDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		v, err := lockLatestJoin(tx, in.ChatID, in.TelegramUserID)
		if err != nil {
			return err
		}
		at := time.Unix(in.EventAt, 0).UTC()
		now := s.nowFn().UTC()
		if *in.Joined && in.ViaJoinRequest {
			newer, err := hasNewerDirect(tx, in.ChatID, in.TelegramUserID, at, in.UpdateID)
			if err != nil {
				return err
			}
			if newer {
				out.Duplicate, out.SkipVerification = true, true
				return nil
			}
		}
		if v.ID == "" {
			if !*in.Joined || !in.ViaJoinRequest {
				return nil
			}
			// 人工审批可能先于申请事件送达。只记录已确认的成员事件，不签发可用令牌。
			token, err := generateVerifyToken()
			if err != nil {
				return err
			}
			v = models.TelegramGroupVerification{Source: joinSource, ChatID: in.ChatID, TelegramUserID: in.TelegramUserID, RequestedAt: &at,
				RequestUpdateID: &in.UpdateID, MemberUpdateID: &in.UpdateID, MemberEventAt: &at, Status: joinJoined, ResolvedAt: &now, ExpiresAt: now, TokenHash: hashVerifyToken(token)}
			if in.ActorTelegramID > 0 {
				v.ResolvedByTelegramID = &in.ActorTelegramID
			}
			if err := tx.Create(&v).Error; err != nil {
				return err
			}
			out.SkipVerification, out.Welcome, out.Status = true, true, joinJoined
			return retireDirectVerification(tx, in.ChatID, in.TelegramUserID, at, in.UpdateID)
		}
		out.ID, out.Status = v.ID, v.Status
		if olderJoinEvent(v, at, in.UpdateID) {
			out.Duplicate = true
			out.SkipVerification = true
			return nil
		}
		fields := map[string]any{"member_update_id": in.UpdateID, "member_event_at": at, "resolved_at": now}
		switch {
		case !*in.Joined:
			out.Status = joinLeft
		case in.ViaJoinRequest:
			out.Status, out.SkipVerification, out.Welcome = joinJoined, true, true
			if in.ActorTelegramID > 0 {
				fields["resolved_by_telegram_id"] = in.ActorTelegramID
			}
		case in.ActorIsBot && (v.Status == joinApproving || v.Status == joinApproved) && !at.Before(v.UpdatedAt.Truncate(time.Second)) && at.Before(v.UpdatedAt.Add(time.Minute)):
			out.Status, out.SkipVerification, out.Welcome = joinJoined, true, true
		default:
			// 无法确认是申请获批的加入仍按直接入群验证，并使之前的申请令牌失效。
			out.Status = joinSuperseded
		}
		if out.Welcome {
			if err := retireDirectVerification(tx, in.ChatID, in.TelegramUserID, at, in.UpdateID); err != nil {
				return err
			}
		}
		fields["status"] = out.Status
		return tx.Model(&v).Updates(fields).Error
	})
	if err != nil {
		return nil, err
	}
	if out.ID != "" && !out.Duplicate {
		logging.InfoCtx(ctx, "[GroupVerify] 入群申请成员变更 verificationId=%s status=%s welcome=%t", out.ID, out.Status, out.Welcome)
	}
	return out, nil
}

// CheckJoinRequest 在 Bot 发出审批前核对群、申请人和最新批次，不接受已撤销或过时的处置权。
func (s *GroupModerationService) CheckJoinRequest(ctx context.Context, in JoinCheckInput) (*JoinRequestResult, error) {
	if !s.joinEnabled(in.ChatID) {
		return nil, ErrJoinRequestDisabled
	}
	var v models.TelegramGroupVerification
	err := s.getDB().WithContext(ctx).Where("source = ? AND chat_id = ? AND telegram_user_id = ?", joinSource, in.ChatID, in.TelegramUserID).Order("requested_at DESC, request_update_id DESC").First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrGroupVerificationNotFound
	}
	if err != nil {
		return nil, err
	}
	expected := in.Action == "approve" && v.Status == joinApproving || in.Action == "decline" && v.Status == joinDeclining
	return &JoinRequestResult{Allowed: expected && v.ID == in.VerificationID && s.nowFn().UTC().Before(v.UpdatedAt.Add(time.Minute))}, nil
}
