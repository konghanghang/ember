package email

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// maxVerificationFailedAttempts 为单个验证码允许的输错次数，达到后作废。
const maxVerificationFailedAttempts = 5

func lockVerificationRateLimitScope(tx *gorm.DB, scope string) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", scope).Error
}

func validateVerificationRateLimits(emailCount, ipCount int64, dailyLimit, ipDailyLimit int) error {
	if emailCount >= int64(dailyLimit) {
		return ErrEmailCodeRateLimit
	}
	if ipCount >= int64(ipDailyLimit) {
		return ErrEmailCodeIPRateLimit
	}
	return nil
}

func normalizeVerificationEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// extractEmailDomainForLog 仅用于日志：从已规范化的邮箱中安全提取 @ 后域名。
// 输入异常时返回 "unknown"，不要让日志格式化失败掩盖真实拦截原因。
func extractEmailDomainForLog(normalizedEmail string) string {
	at := strings.LastIndex(normalizedEmail, "@")
	if at <= 0 || at >= len(normalizedEmail)-1 {
		return "unknown"
	}
	return normalizedEmail[at+1:]
}

// evaluateVerificationCode 纯函数：判断已锁定的 verification 记录是否能与提交的 code 匹配
func evaluateVerificationCode(verification *models.EmailVerification, code string) error {
	if verification == nil {
		return ErrEmailCodeInvalid
	}
	if verification.IsExpired() {
		return ErrEmailCodeInvalid
	}
	if verification.FailedAttempts >= maxVerificationFailedAttempts {
		return ErrEmailCodeInvalid
	}
	if verification.Code != code {
		return ErrEmailCodeInvalid
	}
	return nil
}

func (s *EmailService) findLatestVerification(tx *gorm.DB, email, codeType string, lock bool) (*models.EmailVerification, error) {
	normalizedEmail := normalizeVerificationEmail(email)
	query := tx.Where("lower(email) = ? AND \"type\" = ?", normalizedEmail, codeType).
		Order("\"created_at\" DESC")
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}

	var verification models.EmailVerification
	if err := query.First(&verification).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrEmailCodeInvalid
		}
		return nil, err
	}
	return &verification, nil
}

// SendVerificationCode 发送验证码
// ip 参数由 handler 层通过 c.ClientIP() 传入
// codeType 取值：models.VerificationTypeRegister 或 models.VerificationTypeReset
//
// 反账号枚举约束：reset 路径无论邮箱是否已注册都先消耗同一套 IP / email 限流配额，
// 未注册邮箱仍写入限流计数行（不发送邮件）并返回 ErrEmailNotRegistered，由 handler 收口
// 为统一 200 响应；攻击者无法借限流差异（200 vs 429）或响应体差异枚举注册状态。
//
// 注册邮箱域名白名单：仅在 register 分支生效；若白名单非空且邮箱域名不在白名单内，
// 在“邮箱已注册”判断、advisory lock、限流统计、SMTP 调用之前直接返回
// ErrEmailDomainNotAllowed，不消耗任何配额，不写库。reset 路径不做域名门控，
// 否则会破坏反账号枚举语义。
func (s *EmailService) SendVerificationCode(ctx context.Context, email, ip, codeType string) error {
	s.refreshConfig()
	if !s.IsConfigured() {
		return ErrEmailNotConfigured
	}
	normalizedEmail := normalizeVerificationEmail(email)

	if codeType == models.VerificationTypeRegister {
		if err := s.configReader.IsRegistrationEmailAllowed(email); err != nil {
			domain := extractEmailDomainForLog(normalizedEmail)
			logging.InfoCtx(ctx, "[Email] 注册验证码因域名白名单拦截 ip=%s domain=%s scenario=%s reason=%v",
				ip, domain, codeType, err)
			return ErrEmailDomainNotAllowed
		}
	}

	var existingUserCount int64
	db.DB.Model(&models.User{}).Where("lower(email) = ?", normalizedEmail).Count(&existingUserCount)

	// 注册场景：邮箱已存在直接拒绝（业务约束，前端注册页可见）。reset 不在此处提前返回。
	if codeType == models.VerificationTypeRegister && existingUserCount > 0 {
		return ErrEmailAlreadyRegistered
	}

	code := generateVerificationCode()

	verification := models.EmailVerification{
		Email:     normalizedEmail,
		Code:      code,
		Type:      codeType,
		IP:        ip,
		ExpiresAt: time.Now().UTC().Add(time.Duration(s.expiryMinutes) * time.Minute),
	}

	tx := db.DB.Begin()
	if tx.Error != nil {
		logging.InfoCtx(ctx, "发送验证码开启事务失败 [%s]: %v", normalizedEmail, tx.Error)
		return ErrEmailSendFailed
	}

	if err := lockVerificationRateLimitScope(tx, fmt.Sprintf("email-verification:%s:%s", normalizedEmail, codeType)); err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "发送验证码锁定邮箱限流失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailSendFailed
	}
	if err := lockVerificationRateLimitScope(tx, fmt.Sprintf("email-verification-ip:%s:%s", ip, codeType)); err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "发送验证码锁定 IP 限流失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailSendFailed
	}

	since := time.Now().UTC().Add(-24 * time.Hour)

	var emailCount int64
	if err := tx.Model(&models.EmailVerification{}).
		Where("lower(email) = ? AND \"type\" = ? AND \"created_at\" > ?", normalizedEmail, codeType, since).
		Count(&emailCount).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "发送验证码统计邮箱次数失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailSendFailed
	}

	var ipCount int64
	if err := tx.Model(&models.EmailVerification{}).
		Where("ip = ? AND \"type\" = ? AND \"created_at\" > ?", ip, codeType, since).
		Count(&ipCount).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "发送验证码统计 IP 次数失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailSendFailed
	}
	if err := validateVerificationRateLimits(emailCount, ipCount, s.dailyLimit, s.ipDailyLimit); err != nil {
		tx.Rollback()
		return err
	}

	// 重置 + 邮箱未注册：写入限流计数行（与已注册路径计数一致），不发送邮件，
	// 返回 ErrEmailNotRegistered；handler 层将其与限流 / 发送失败一起折叠为 200 + 统一文案。
	if codeType == models.VerificationTypeReset && existingUserCount == 0 {
		if err := tx.Create(&verification).Error; err != nil {
			tx.Rollback()
			logging.InfoCtx(ctx, "[Email] 记录未注册重置请求失败 ip=%s err=%v", ip, err)
			return ErrEmailSendFailed
		}
		if err := tx.Commit().Error; err != nil {
			logging.InfoCtx(ctx, "发送验证码提交事务失败 [%s]: %v", normalizedEmail, err)
			return ErrEmailSendFailed
		}
		return ErrEmailNotRegistered
	}

	subject := "Ember 注册验证码"
	action := "注册"
	if codeType == models.VerificationTypeReset {
		subject = "Ember 密码重置验证码"
		action = "密码重置"
	}
	body := fmt.Sprintf("你的 Ember %s验证码是：%s\n有效期 %d 分钟，请勿泄露给他人。", action, code, s.expiryMinutes)

	if err := tx.Create(&verification).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "发送验证码保存记录失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailSendFailed
	}

	if err := s.sendEmail(ctx, normalizedEmail, subject, body); err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "发送验证码邮件失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailSendFailed
	}

	if err := tx.Commit().Error; err != nil {
		logging.InfoCtx(ctx, "发送验证码提交事务失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailSendFailed
	}

	return nil
}

// VerifyCode 先按 CheckCode 校验并计数，再在事务中 SELECT ... FOR UPDATE 锁行 → 校验有效性 → 立即 DELETE。
// 校验通过即消费，同一码不可重放用于注册或密码重置。
func (s *EmailService) VerifyCode(ctx context.Context, email, code, codeType string) error {
	if err := s.CheckCode(ctx, email, code, codeType); err != nil {
		return err
	}
	return db.DB.Transaction(func(tx *gorm.DB) error {
		return s.ConsumeCodeTx(ctx, tx, email, code, codeType)
	})
}

// CheckCode 校验验证码但不消费，输错时在独立事务内累计失败次数。
// 调用方必须在开启业务事务之前调用，否则失败计数会与业务事务争用行锁和连接。
// 计数写入失败时按无效处理，不放行。
func (s *EmailService) CheckCode(ctx context.Context, email, code, codeType string) error {
	normalizedEmail := normalizeVerificationEmail(email)
	var verdict error
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		verification, err := s.findLatestVerification(tx, normalizedEmail, codeType, true)
		if err != nil {
			return err
		}
		verdict = evaluateVerificationCode(verification, code)
		if verdict == nil || verification.IsExpired() || verification.FailedAttempts >= maxVerificationFailedAttempts {
			return nil
		}
		attempts := verification.FailedAttempts + 1
		if attempts == maxVerificationFailedAttempts {
			logging.InfoCtx(ctx, "[Email] 验证码输错达到上限已作废 id=%s type=%s attempts=%d", verification.ID, codeType, attempts)
		}
		return tx.Model(&models.EmailVerification{}).
			Where("id = ?", verification.ID).
			Update("failed_attempts", attempts).Error
	})
	if err != nil {
		if !errors.Is(err, ErrEmailCodeInvalid) {
			logging.InfoCtx(ctx, "[Email] 校验验证码事务失败 type=%s err=%v", codeType, err)
		}
		return ErrEmailCodeInvalid
	}
	return verdict
}

// ConsumeCodeTx 在调用方事务内复核并消费验证码；不计失败次数，调用方须先执行 CheckCode。
func (s *EmailService) ConsumeCodeTx(ctx context.Context, tx *gorm.DB, email, code, codeType string) error {
	normalizedEmail := normalizeVerificationEmail(email)
	verification, err := s.findLatestVerification(tx, normalizedEmail, codeType, true)
	if err != nil {
		if errors.Is(err, ErrEmailCodeInvalid) {
			return ErrEmailCodeInvalid
		}
		logging.InfoCtx(ctx, "[Email] 校验验证码查询失败 [%s]: %v", normalizedEmail, err)
		return ErrEmailCodeInvalid
	}
	if err := evaluateVerificationCode(verification, code); err != nil {
		return err
	}
	if err := tx.Where("id = ?", verification.ID).Delete(&models.EmailVerification{}).Error; err != nil {
		logging.InfoCtx(ctx, "[Email] 校验验证码消费失败 [%s id=%s]: %v", normalizedEmail, verification.ID, err)
		return ErrEmailCodeInvalid
	}
	return nil
}

// CleanupExpired 清理过期验证码（供 cron 调用）。
// 发送限额按最近 24 小时内的记录计数，因此只删除已过期且创建超过 24 小时的行。
func (s *EmailService) CleanupExpired() (int64, error) {
	now := time.Now().UTC()
	result := db.DB.Where("\"expires_at\" < ? AND \"created_at\" <= ?", now, now.Add(-24*time.Hour)).
		Delete(&models.EmailVerification{})
	return result.RowsAffected, result.Error
}

// SendEmailChangeCode 发送邮箱变更验证码到新邮箱（codeType=change_email）。
// 与 SendVerificationCode 的差异：
//   - codeType 固定为 VerificationTypeChangeEmail
//   - 业务前置：新邮箱与当前邮箱相同直接拒绝（不消耗限流配额）
//   - 业务前置：新邮箱命中注册邮箱域名白名单门控时直接拒绝（不消耗限流配额）
//   - 业务前置：新邮箱已被其他用户使用直接拒绝（不消耗限流配额）
//
// 限流配额、advisory lock、SMTP 发送结构与 SendVerificationCode 保持一致。
func (s *EmailService) SendEmailChangeCode(ctx context.Context, currentEmail, newEmail, ip string) error {
	s.refreshConfig()
	if !s.IsConfigured() {
		return ErrEmailNotConfigured
	}

	normalizedNew := normalizeVerificationEmail(newEmail)
	normalizedCurrent := normalizeVerificationEmail(currentEmail)

	if normalizedNew == "" {
		return ErrEmailCodeInvalid
	}

	// 业务前置：与当前邮箱相同 → 拒绝并不消耗配额
	if normalizedNew == normalizedCurrent {
		return ErrEmailUnchanged
	}

	// 业务前置：注册邮箱域名白名单门控；与注册链路共用同一份语义。
	// 顺序刻意放在 DB 占用查询之前，让非白名单邮箱在内存内被挡住，不浪费 DB query。
	if err := s.configReader.IsRegistrationEmailAllowed(newEmail); err != nil {
		logging.InfoCtx(ctx, "[EmailChange] 因域名白名单拦截 ip=%s domain=%s reason=%v",
			ip, extractEmailDomainForLog(normalizedNew), err)
		return ErrEmailDomainNotAllowed
	}

	// 业务前置：新邮箱被其他用户占用 → 拒绝并不消耗配额
	var conflictCount int64
	if err := db.DB.Model(&models.User{}).
		Where("lower(email) = ? AND lower(email) <> ?", normalizedNew, normalizedCurrent).
		Count(&conflictCount).Error; err != nil {
		logging.InfoCtx(ctx, "[EmailChange] 校验新邮箱占用失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}
	if conflictCount > 0 {
		return ErrEmailAlreadyBound
	}

	codeType := models.VerificationTypeChangeEmail
	code := generateVerificationCode()

	verification := models.EmailVerification{
		Email:     normalizedNew,
		Code:      code,
		Type:      codeType,
		IP:        ip,
		ExpiresAt: time.Now().UTC().Add(time.Duration(s.expiryMinutes) * time.Minute),
	}

	tx := db.DB.Begin()
	if tx.Error != nil {
		logging.InfoCtx(ctx, "[EmailChange] 开启事务失败 ip=%s err=%v", ip, tx.Error)
		return ErrEmailSendFailed
	}

	if err := lockVerificationRateLimitScope(tx, fmt.Sprintf("email-verification:%s:%s", normalizedNew, codeType)); err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[EmailChange] 锁定邮箱限流失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}
	if err := lockVerificationRateLimitScope(tx, fmt.Sprintf("email-verification-ip:%s:%s", ip, codeType)); err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[EmailChange] 锁定 IP 限流失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}

	since := time.Now().UTC().Add(-24 * time.Hour)

	var emailCount int64
	if err := tx.Model(&models.EmailVerification{}).
		Where("lower(email) = ? AND \"type\" = ? AND \"created_at\" > ?", normalizedNew, codeType, since).
		Count(&emailCount).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[EmailChange] 统计邮箱次数失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}

	var ipCount int64
	if err := tx.Model(&models.EmailVerification{}).
		Where("ip = ? AND \"type\" = ? AND \"created_at\" > ?", ip, codeType, since).
		Count(&ipCount).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[EmailChange] 统计 IP 次数失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}
	if err := validateVerificationRateLimits(emailCount, ipCount, s.dailyLimit, s.ipDailyLimit); err != nil {
		tx.Rollback()
		return err
	}

	subject := "Ember 邮箱变更验证码"
	body := fmt.Sprintf("你的 Ember 邮箱变更验证码是：%s\n有效期 %d 分钟，请勿泄露给他人。\n如果不是你本人操作，请立即修改密码。", code, s.expiryMinutes)

	if err := tx.Create(&verification).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[EmailChange] 保存验证码记录失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}

	if err := s.sendEmail(ctx, normalizedNew, subject, body); err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[EmailChange] SMTP 发送失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}

	if err := tx.Commit().Error; err != nil {
		logging.InfoCtx(ctx, "[EmailChange] 提交事务失败 ip=%s err=%v", ip, err)
		return ErrEmailSendFailed
	}

	return nil
}

// SendEmailChangeNotification 给旧邮箱发送变更通知，不写 email_verifications 表，
// 不参与限流。失败仅记日志，不抛 panic。
func (s *EmailService) SendEmailChangeNotification(ctx context.Context, oldEmail, newEmail string) error {
	s.refreshConfig()
	if !s.IsConfigured() {
		return ErrEmailNotConfigured
	}

	to := strings.TrimSpace(oldEmail)
	if to == "" {
		return nil
	}

	subject := "Ember 联系邮箱已变更"
	body := fmt.Sprintf(
		"你的 Ember 账号联系邮箱已从 %s 变更为 %s。\n\n如果不是你本人操作，请立即登录控制台修改密码并联系管理员。",
		oldEmail,
		newEmail,
	)

	return s.sendEmail(ctx, to, subject, body)
}

// generateVerificationCode 生成 6 位随机数字验证码
func generateVerificationCode() string {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "000000"
	}
	num := (int(b[0])<<16 | int(b[1])<<8 | int(b[2])) % 1000000
	return fmt.Sprintf("%06d", num)
}
