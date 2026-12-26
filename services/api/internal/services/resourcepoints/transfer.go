package resourcepoints

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	transferStaleAfter = 2 * time.Minute
	transferInterval   = 2 * time.Second
	uncertainMessage   = "接收结果不明，请核对接收回执或整理记录"
)

type ExpectedReview struct {
	Status    string `json:"expectedStatus"`
	AttemptID string `json:"expectedAttemptId"`
}

// ReviewResult 仅返回本次写入的状态，禁止用旧权限再次解密分享。
type ReviewResult struct {
	ID            string   `json:"id"`
	Status        string   `json:"status"`
	AttemptID     string   `json:"attemptId,omitempty"`
	ReceivedIDs   []string `json:"receivedIds,omitempty"`
	FailedIDs     []string `json:"failedIds,omitempty"`
	TransferError string   `json:"transferError,omitempty"`
}

func resultOf(row *models.ResourceSubmission) ReviewResult {
	return ReviewResult{ID: row.ID, Status: row.Status, AttemptID: row.AttemptID, ReceivedIDs: row.ReceivedIDs, FailedIDs: row.FailedIDs, TransferError: row.TransferError}
}

type ReconcileInput struct {
	AttemptID   string   `json:"attemptId"`
	ReceivedIDs []string `json:"receivedIds"`
	FailedIDs   []string `json:"failedIds"`
	Evidence    string   `json:"evidence"`
}

var sensitiveText = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|www\.|115(?:cdn|vod)?\.com|[a-z0-9-]+\.[a-z]{2,}/|\b(?:bearer\s+|(?:cookie|token|authorization|password|receive_code|share_code|uid|cid|seid)\s*[:：=])|(?:提取码|接收码|访问码|密码|密钥|验证码)\s*[:：=]?\s*[a-z0-9])`)

// safeReviewText 阻止分享链接和凭据经标题、备注或核对证据进入明文记录。
func safeReviewText(text string) bool {
	return utf8.ValidString(text) && strings.IndexFunc(text, func(r rune) bool {
		return (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') || unicode.Is(unicode.Cf, r)
	}) < 0 && !sensitiveText.MatchString(text)
}

// validReviewNote 拒绝空白、超长或包含敏感信息的人工说明。
func validReviewNote(note string) bool {
	return strings.TrimSpace(note) != "" && utf8.RuneCountInString(note) <= 500 && safeReviewText(note)
}

// checkReviewer 在执行时重新核对账号身份，避免旧按钮、自审和撤权后操作。
func checkReviewer(tx *gorm.DB, actorID, ownerID string) error {
	var actor models.User
	err := tx.Select("id", "role", "is_operator", "is_active").Where("id = ?", actorID).Take(&actor).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if !canReview(&actor, ownerID) {
		return ErrForbidden
	}
	return nil
}

// lockedSubmission 所有写入统一先锁投稿，再变更关联尝试。
func lockedSubmission(tx *gorm.DB, id string) (*models.ResourceSubmission, error) {
	var row models.ResourceSubmission
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &row, err
}

// reviewTransaction 在同一事务校验操作者和投稿归属，外部请求不进入事务。
func (s *Service) reviewTransaction(ctx context.Context, actorID, id string, expected ExpectedReview, fn func(*gorm.DB, *models.ResourceSubmission) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedSubmission(tx, id)
		if err != nil {
			return err
		}
		if err = checkReviewer(tx.Clauses(clause.Locking{Strength: "SHARE"}), actorID, row.UserID); err != nil {
			return err
		}
		if row.Status != expected.Status || row.AttemptID != expected.AttemptID {
			return ErrConflict
		}
		return fn(tx, row)
	})
}

// Reject 允许驳回未接收、明确失败或尚未确认入库的投稿，不清理网盘。
func (s *Service) Reject(ctx context.Context, actorID, id, note string, expected ExpectedReview) (ReviewResult, error) {
	result := ReviewResult{ID: id, Status: "rejected", AttemptID: expected.AttemptID}
	note = strings.TrimSpace(note)
	if !validReviewNote(note) {
		return ReviewResult{}, ErrInvalid
	}
	var owner, title string
	err := s.reviewTransaction(ctx, actorID, id, expected, func(tx *gorm.DB, row *models.ResourceSubmission) error {
		switch row.Status {
		case "pending", "transfer_failed", "awaiting_import":
			owner, title = row.UserID, row.Title
			audit.Reason(ctx, note)
			return tx.Model(row).Updates(map[string]any{"status": "rejected", "reviewer_id": actorID, "review_note": note}).Error
		default:
			return ErrConflict
		}
	})
	if err == nil {
		s.notifyReview(ctx, owner, notifier.ResourceSubmissionNotification{SubmissionID: id, Status: result.Status, Title: title, ReviewNote: note})
	}
	return result, err
}

// sameSelection 排除重复、漏选和范围外条目，允许顺序不同。
func sameSelection(want, got []string) bool {
	if len(want) != len(got) || len(want) == 0 {
		return false
	}
	remaining := make(map[string]bool, len(want))
	for _, id := range want {
		remaining[id] = true
	}
	for _, id := range got {
		if !remaining[id] {
			return false
		}
		delete(remaining, id)
	}
	return true
}

// transferSelection 首次只接受合法子集，重试必须恰好覆盖所有明确失败项。
func transferSelection(row *models.ResourceSubmission, ids []string) ([]p115.ShareItem, error) {
	switch row.Status {
	case "pending":
	case "transfer_failed":
		if !sameSelection(row.FailedIDs, ids) {
			return nil, ErrConflict
		}
	default:
		return nil, ErrConflict
	}
	if len(ids) == 0 || len(ids) > len(row.Items) {
		return nil, ErrInvalid
	}
	original := make(map[string]models.SubmissionItem, len(row.Items))
	for _, item := range row.Items {
		original[item.ID] = item
	}
	selected := make([]p115.ShareItem, 0, len(ids))
	for _, id := range ids {
		item, ok := original[id]
		if !ok || slices.Contains(row.ReceivedIDs, id) {
			return nil, ErrInvalid
		}
		delete(original, id)
		selected = append(selected, p115.ShareItem{ID: item.ID, Name: item.Name, IsDir: item.IsDir, Size: item.Size})
	}
	return selected, nil
}

// matchesSelection 仅比对本次选中项的源端快照，新增条目不随请求接收。
func matchesSelection(selected, live []p115.ShareItem) bool {
	index := make(map[string]p115.ShareItem, len(live))
	for _, item := range live {
		index[item.ID] = item
	}
	for _, item := range selected {
		if index[item.ID] != item {
			return false
		}
	}
	return true
}

// reserveSource 以账号串行认领，短事务结束后由数据库中的在途记录限制跨实例并发。
func reserveSource(tx *gorm.DB, accountID string) error {
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "submission-transfer:"+accountID).Error; err != nil {
		return err
	}
	var busy bool
	if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM resource_transfer_attempts WHERE account_id = ? AND (status = 'transferring' OR created_at >= ?))", accountID, time.Now().Add(-transferInterval)).Scan(&busy).Error; err != nil {
		return err
	}
	if busy {
		return ErrRateLimit
	}
	return nil
}

// Transfer 先固化选择与接收目标，提交后才允许向 115 发一次接收请求。
func (s *Service) Transfer(ctx context.Context, actorID, id string, ids []string, expected ExpectedReview) (ReviewResult, error) {
	if err := Recover(ctx, s.db); err != nil {
		return ReviewResult{}, err
	}
	cfg, configErr := s.settings(ctx)
	accountID, cred, sourceErr := s.source(ctx)
	attempt := models.ResourceTransferAttempt{
		SubmissionID: id, ActorID: actorID, AccountID: accountID, Directory: cfg.ReceiveDir,
		Status: "transferring", ItemIDs: ids,
	}
	var selected []p115.ShareItem
	var share p115.Share
	var ownerID string
	if err := s.reviewTransaction(ctx, actorID, id, expected, func(tx *gorm.DB, row *models.ResourceSubmission) error {
		var err error
		selected, err = transferSelection(row, ids)
		if err != nil {
			return err
		}
		if configErr != nil || sourceErr != nil || accountID == "" || p115.ValidateShareDirectory(cfg.ReceiveDir) != nil {
			return ErrUnavailable
		}
		ownerID = row.UserID
		share, err = s.decrypt(row)
		if err != nil {
			return ErrUnavailable
		}
		if err = reserveSource(tx, accountID); err != nil {
			return err
		}
		if err = tx.Create(&attempt).Error; err != nil {
			return err
		}
		if row.Status == "pending" {
			row.SelectedIDs = ids
		}
		row.AttemptID, row.Status, row.TransferError = attempt.ID, attempt.Status, ""
		row.FailedIDs = nil
		return tx.Model(row).Select("AttemptID", "Status", "SelectedIDs", "FailedIDs", "TransferError", "UpdatedAt").Updates(row).Error
	}); err != nil {
		return ReviewResult{}, err
	}

	result, reason, denied := s.receiveSelected(ctx, &attempt, ownerID, share, cred, selected)
	// 请求断开也要记录实际结果。若回写中断，恢复扫描会将该尝试转为待核对。
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	summary, err := finishAttempt(saveCtx, s.db, id, attempt.ID, result, reason)
	if err != nil {
		logging.InfoCtx(ctx, "[Submission] 转存结果写入失败 submissionId=%s attemptId=%s status=%s errorType=%T", id, attempt.ID, result, err)
		return ReviewResult{}, err
	}
	if denied {
		return ReviewResult{}, ErrForbidden
	}
	if e := audit.Entry(ctx); e != nil && result != "awaiting_import" {
		e.Result = "failed"
		e.ErrorMessage = reason
	}
	logging.InfoCtx(ctx, "[Submission] 转存完成 submissionId=%s attemptId=%s status=%s count=%d", id, attempt.ID, result, len(ids))
	return summary, nil
}

// receiveSelected 匿名复查顶层条目，外部错误只映射为固定摘要。
func (s *Service) receiveSelected(ctx context.Context, attempt *models.ResourceTransferAttempt, ownerID string, share p115.Share, cred p115.Credential, items []p115.ShareItem) (string, string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	live, err := s.list(ctx, share)
	if err != nil {
		return "transfer_failed", "无法重新验证分享，请稍后重试", false
	}
	if !matchesSelection(items, live) {
		return "transfer_failed", "分享内容已变化，请重新核对", false
	}
	// 目录解析与限速均可能等待，发送接收请求前复核操作者、凭证及目的地。
	guard := func(ctx context.Context) error {
		current := s.db.WithContext(ctx).Where(
			"EXISTS (SELECT 1 FROM resource_submissions WHERE id = ? AND user_id = ? AND attempt_id = ? AND status = ?)",
			attempt.SubmissionID, ownerID, attempt.ID, "transferring",
		)
		if err := checkReviewer(current, attempt.ActorID, ownerID); err != nil {
			return err
		}
		accountID, latest, err := s.source(ctx)
		if err != nil || accountID != attempt.AccountID || latest != cred {
			return ErrUnavailable
		}
		cfg, err := s.settings(ctx)
		if err != nil || cfg.ReceiveDir != attempt.Directory {
			return ErrUnavailable
		}
		return nil
	}
	err = s.client.Receive(ctx, cred, share, attempt.Directory, items, guard)
	switch {
	case errors.Is(err, ErrForbidden):
		return "transfer_failed", "当前操作权限已失效", true
	case err == nil:
		return "awaiting_import", "", false
	case errors.Is(err, p115.ErrShareUncertain):
		return "needs_review", uncertainMessage, false
	default:
		return "transfer_failed", "接收失败，请核对分享及目标目录", false
	}
}

// applyTransferResult 单次尝试只保存自己的结果，投稿累计已核实接收的文件。
func applyTransferResult(row *models.ResourceSubmission, attempt *models.ResourceTransferAttempt, received, failed []string, reason string) {
	switch {
	case len(failed) > 0:
		attempt.Status = "transfer_failed"
	case len(received) == len(attempt.ItemIDs):
		attempt.Status = "awaiting_import"
	default:
		attempt.Status = "needs_review"
	}
	attempt.ReceivedIDs, attempt.FailedIDs, attempt.ErrorMessage = received, failed, reason
	row.Status, row.TransferError = attempt.Status, reason
	row.ReceivedIDs = append(row.ReceivedIDs, received...)
	row.FailedIDs = failed
}

// saveAttempt 将尝试历史与投稿队列状态一起更新，避免创建丢失关联的新记录。
func saveAttempt(tx *gorm.DB, row *models.ResourceSubmission, attempt *models.ResourceTransferAttempt) error {
	if err := tx.Model(attempt).Select("Status", "ErrorMessage", "ReceivedIDs", "FailedIDs", "Evidence", "ReconciledBy", "UpdatedAt").Updates(attempt).Error; err != nil {
		return err
	}
	return tx.Model(row).Select("Status", "ReceivedIDs", "FailedIDs", "TransferError", "UpdatedAt").Updates(row).Error
}

// currentAttempt 只接受当前投稿在指定状态下的最新尝试，防止迟到的回执覆盖人工核对。
func currentAttempt(tx *gorm.DB, row *models.ResourceSubmission, attemptID, status string) (*models.ResourceTransferAttempt, error) {
	if row.Status != status || attemptID == "" || row.AttemptID != attemptID {
		return nil, ErrConflict
	}
	var attempt models.ResourceTransferAttempt
	err := tx.Where("id = ? AND submission_id = ? AND status = ?", attemptID, row.ID, status).Take(&attempt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrConflict
	}
	return &attempt, err
}

// finishAttempt 真实回执与超时恢复共用同一写入条件，提交后不能重复消费。
func finishAttempt(ctx context.Context, database *gorm.DB, id, attemptID, result, reason string) (ReviewResult, error) {
	var summary ReviewResult
	err := database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedSubmission(tx, id)
		if err != nil {
			return err
		}
		attempt, err := currentAttempt(tx, row, attemptID, "transferring")
		if err != nil {
			return err
		}
		var received, failed []string
		switch result {
		case "awaiting_import":
			received = attempt.ItemIDs
		case "transfer_failed":
			failed = attempt.ItemIDs
		}
		applyTransferResult(row, attempt, received, failed, reason)
		summary = resultOf(row)
		return saveAttempt(tx, row, attempt)
	})
	return summary, err
}

// reconcileAttempt 只允许对本次待核对项逐项给出互斥且完整的结论。
func reconcileAttempt(row *models.ResourceSubmission, attempt *models.ResourceTransferAttempt, actorID string, r ReconcileInput) error {
	if row.Status != "needs_review" || attempt.Status != "needs_review" || attempt.ID != r.AttemptID || row.AttemptID != r.AttemptID {
		return ErrConflict
	}
	evidence := strings.TrimSpace(r.Evidence)
	if !validReviewNote(evidence) || !sameSelection(attempt.ItemIDs, slices.Concat(r.ReceivedIDs, r.FailedIDs)) {
		return ErrInvalid
	}
	attempt.ReconciledBy, attempt.Evidence = actorID, evidence
	reason := ""
	if len(r.FailedIDs) > 0 {
		reason = "已核对，存在未接收条目"
	}
	applyTransferResult(row, attempt, r.ReceivedIDs, r.FailedIDs, reason)
	return nil
}

// Reconcile 仅记录人工核对，不触发新的接收或发分操作。
func (s *Service) Reconcile(ctx context.Context, actorID, id string, r ReconcileInput) (ReviewResult, error) {
	var summary ReviewResult
	err := s.reviewTransaction(ctx, actorID, id, ExpectedReview{"needs_review", r.AttemptID}, func(tx *gorm.DB, row *models.ResourceSubmission) error {
		attempt, err := currentAttempt(tx, row, r.AttemptID, "needs_review")
		if err != nil {
			return err
		}
		if err = reconcileAttempt(row, attempt, actorID, r); err != nil {
			return err
		}
		summary = resultOf(row)
		audit.Reason(ctx, attempt.Evidence)
		return saveAttempt(tx, row, attempt)
	})
	return summary, err
}

// Recover 中断或超时后无法排除上游已接收，必须先人工核对，不得重发。
func Recover(ctx context.Context, database *gorm.DB) error {
	var stalled []models.ResourceSubmission
	if err := database.WithContext(ctx).Select("id", "attempt_id").Where("status = ? AND updated_at < ?", "transferring", time.Now().Add(-transferStaleAfter)).Limit(100).Find(&stalled).Error; err != nil {
		return err
	}
	for _, row := range stalled {
		_, err := finishAttempt(ctx, database, row.ID, row.AttemptID, "needs_review", uncertainMessage)
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		logging.InfoCtx(ctx, "[Submission] 转存超时待核对 submissionId=%s attemptId=%s", row.ID, row.AttemptID)
	}
	return nil
}
