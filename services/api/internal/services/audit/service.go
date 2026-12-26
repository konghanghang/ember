package audit

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
)

type entryKey struct{}
type Record struct {
	models.AdminOperationLog
	telegramID int64
	committed  bool
}

func Begin(ctx context.Context, source, action, targetType, targetID string) context.Context {
	e := &Record{AdminOperationLog: models.AdminOperationLog{Source: source, Action: action, TargetType: targetType, TargetID: targetID, TraceID: logging.TraceID(ctx)}}
	return context.WithValue(ctx, entryKey{}, e)
}

func Entry(ctx context.Context) *Record {
	e, _ := ctx.Value(entryKey{}).(*Record)
	return e
}

func Bot(ctx context.Context, telegramID int64) {
	if e := Entry(ctx); e != nil {
		e.telegramID = telegramID
	}
}

var sensitive = regexp.MustCompile(`(?i)(?:password|token|cookie|bearer|secret|密码|验证码|密钥|sk_live|sk_test)\s*.*|\S+@\S+|[0-9][0-9.:-]{5,}|[a-zA-Z0-9_./+=-]{24,}`)

func Reason(ctx context.Context, reason string) {
	if e := Entry(ctx); e != nil {
		value := []rune(sensitive.ReplaceAllString(strings.TrimSpace(reason), "***"))
		e.Reason = string(value[:min(len(value), 256)])
	}
}

func Change(ctx context.Context, reason string, before, after bool) {
	Reason(ctx, reason)
	if e := Entry(ctx); e != nil {
		e.BeforeData = map[string]bool{"value": before}
		e.AfterData = map[string]bool{"value": after}
	}
}

// Commit 与任免共用事务。事务最终回滚时由请求出口单独记录失败。
func Commit(ctx context.Context, tx *gorm.DB, before, after bool) error {
	e := Entry(ctx)
	if e == nil {
		return errors.New("缺少操作审计上下文")
	}
	Change(ctx, "", before, after)
	e.Result = "success"
	if err := tx.Create(&e.AdminOperationLog).Error; err != nil {
		return err
	}
	e.committed = true
	return nil
}

// Save 不依赖客户端连接存活，避免中途断开导致已执行的操作丢失审计。
func Save(ctx context.Context, status int) {
	e := Entry(ctx)
	if e == nil || db.DB == nil {
		return
	}
	if e.committed && status < 400 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	store := db.DB.WithContext(ctx)
	if e.Source == "bot" {
		if e.telegramID <= 0 {
			return
		}
		e.OperatorID = "tg:" + permission.MaskTelegramID(e.telegramID)
		e.OperatorRole = "telegram"
		var actor models.User
		if store.Select("id", "username", "role", "is_operator").Where("telegram_id = ?", e.telegramID).Take(&actor).Error == nil {
			e.OperatorID = actor.ID
			e.OperatorName = actor.Username
			e.OperatorRole = actor.Role
			if actor.IsOperator {
				e.OperatorRole = "operator"
			}
		}
	}
	e.ID = 0
	switch {
	case status == 403:
		e.Result = "denied"
		e.ErrorMessage = "无权执行此操作"
	case status >= 400:
		e.Result = "failed"
		e.ErrorMessage = "操作未完成"
	case status == 202:
		e.Result = "accepted"
	case e.Result == "":
		e.Result = "success"
	}
	if status >= 400 {
		e.AfterData = nil
	}
	if err := store.Create(&e.AdminOperationLog).Error; err != nil {
		logging.InfoCtx(ctx, "[Audit] 审计写入失败 action=%s result=%s errorType=%T", e.Action, e.Result, err)
	}
}

func Target(ctx context.Context, kind, id, name string) {
	if e := Entry(ctx); e != nil {
		e.TargetType = kind
		e.TargetID = id
		e.TargetName = name
	}
}

// Async 在启动任务前复制审计身份，异步回调不再访问请求中可变的审计状态。
func Async(ctx context.Context, action string) func(bool) {
	entry := Entry(ctx)
	if entry == nil {
		return func(bool) {}
	}
	child := *entry
	child.Action = action
	child.committed = false
	child.Result = ""
	childCtx := context.WithValue(context.WithoutCancel(ctx), entryKey{}, &child)
	return func(ok bool) {
		if ok {
			Save(childCtx, 200)
		} else {
			Save(childCtx, 502)
		}
	}
}
