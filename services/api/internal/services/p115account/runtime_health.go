package p115account

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

const (
	runtimeProviderCooldown    = time.Minute
	defaultRateLimitCooldown   = 15 * time.Second
	defaultRiskControlCooldown = 30 * time.Second
)

// runtimeSuccessInterval bounds observation writes without delaying failures or recovery.
const runtimeSuccessInterval = time.Minute

// RuntimeHealthOutcome is the bounded account-wide result that DirectPlay may
// report. Provider errors and response bodies never cross this boundary.
type RuntimeHealthOutcome string

const (
	RuntimeHealthSucceeded           RuntimeHealthOutcome = "succeeded"
	RuntimeHealthCredentialRejected  RuntimeHealthOutcome = "credential_rejected"
	RuntimeHealthProviderUnavailable RuntimeHealthOutcome = "provider_unavailable"
	RuntimeHealthProviderRateLimited RuntimeHealthOutcome = "provider_rate_limited"
	RuntimeHealthProviderRiskControl RuntimeHealthOutcome = "provider_risk_control"
	RuntimeHealthProviderProtocol    RuntimeHealthOutcome = "provider_protocol"
)

type runtimeCredentialRef struct {
	accountID             string
	expectedCiphertext    string
	expectedUpdatedAt     time.Time
	expectedConfigVersion int64
	lastHealthySuccess    time.Time
	// 以下为状态变化告警所需的读取时快照。
	previousStatus models.P115AccountStatus
	ownerUserID    string
	alias          string
}

// runtimeRefForAccount captures CAS guards and the last clean success from the
// credential read. A later control write, error or probe requires a fresh sample.
func runtimeRefForAccount(account *models.P115Account, ciphertext string) runtimeCredentialRef {
	ref := runtimeCredentialRef{accountID: account.ID, expectedCiphertext: ciphertext,
		expectedUpdatedAt: account.UpdatedAt, expectedConfigVersion: account.ConfigVersion,
		previousStatus: account.Status, alias: account.Alias}
	if account.OwnerUserID != nil {
		ref.ownerUserID = *account.OwnerUserID
	}
	if account.Status == models.P115AccountStatusActive && account.CooldownUntil == nil &&
		account.LastErrorCode == nil && account.LastErrorMessage == nil && account.LastSucceededAt != nil &&
		account.LastSucceededAt.Equal(account.UpdatedAt) {
		ref.lastHealthySuccess = *account.LastSucceededAt
	}
	return ref
}

type runtimeHealthMutation struct {
	Status        models.P115AccountStatus
	Disable       bool
	Succeeded     bool
	CooldownUntil *time.Time
	Code          string
	Message       string
	At            time.Time
}

// ReportRuntimeHealth persists one account-wide playback result only when the
// same credential generation is still current. Stale requests cannot override
// a Cookie replacement, validation, manual toggle, or newer persisted outcome.
// Recent clean successes are sampled from the acquired snapshot without SQL;
// failures and recovery always attempt CAS, and nil does not imply a new write.
func (s *Service) ReportRuntimeHealth(
	ctx context.Context,
	account ActiveAccountCredential,
	outcome RuntimeHealthOutcome,
) error {
	ref := account.runtimeRef
	if ref.accountID == "" || ref.expectedCiphertext == "" || ref.expectedUpdatedAt.IsZero() {
		return ErrRuntimeStateChanged
	}
	now := s.now().UTC()
	if outcome == RuntimeHealthSucceeded && !ref.lastHealthySuccess.IsZero() &&
		!now.Before(ref.lastHealthySuccess) && now.Sub(ref.lastHealthySuccess) < runtimeSuccessInterval {
		return nil
	}
	mutation, err := buildRuntimeHealthMutation(outcome, now)
	if err != nil {
		return err
	}
	if err := s.store.CompleteRuntimeHealth(ctx, ref, mutation); err != nil {
		return err
	}
	logging.InfoCtx(ctx, "[P115Account] 运行期健康已更新 accountId=%s role=%s outcome=%s status=%s",
		ref.accountID, account.Role, outcome, mutation.Status)
	s.emitStatusAlert(ctx, account, mutation)
	return nil
}

// buildRuntimeHealthMutation maps the bounded outcome to one fixed persisted
// state without accepting Provider text or caller-supplied error codes.
func buildRuntimeHealthMutation(outcome RuntimeHealthOutcome, now time.Time) (runtimeHealthMutation, error) {
	mutation := runtimeHealthMutation{At: now}
	switch outcome {
	case RuntimeHealthSucceeded:
		mutation.Status = models.P115AccountStatusActive
		mutation.Succeeded = true
	case RuntimeHealthCredentialRejected:
		mutation.Status = models.P115AccountStatusExpired
		mutation.Disable = true
		mutation.Code = validationCodeRejected
		mutation.Message = "115 Cookie 已失效"
	case RuntimeHealthProviderUnavailable:
		mutation.Status = models.P115AccountStatusCoolingDown
		cooldownUntil := now.Add(runtimeProviderCooldown)
		mutation.CooldownUntil = &cooldownUntil
		mutation.Code = validationCodeUnavailable
		mutation.Message = "115 服务暂不可用"
	case RuntimeHealthProviderRateLimited:
		mutation.Status = models.P115AccountStatusCoolingDown
		cooldownUntil := now.Add(rateLimitCooldown())
		mutation.CooldownUntil = &cooldownUntil
		mutation.Code = validationCodeRateLimited
		mutation.Message = "115 接口限流"
	case RuntimeHealthProviderRiskControl:
		mutation.Status = models.P115AccountStatusCoolingDown
		cooldownUntil := now.Add(riskControlCooldown())
		mutation.CooldownUntil = &cooldownUntil
		mutation.Code = validationCodeRiskControl
		mutation.Message = "115 账号风控"
	case RuntimeHealthProviderProtocol:
		mutation.Status = models.P115AccountStatusError
		mutation.Code = validationCodeProtocol
		mutation.Message = "115 响应格式不兼容"
	default:
		return runtimeHealthMutation{}, ErrRuntimeHealthOutcomeInvalid
	}
	return mutation, nil
}

// rateLimitCooldown is the brief shared pause after a 115 429.
func rateLimitCooldown() time.Duration {
	return durationFromEnv("P115_RATE_LIMIT_COOLDOWN", defaultRateLimitCooldown)
}

// riskControlCooldown is the brief shared pause after a verified
// provider_risk_control outcome. Bare HTTP 403 is not a trigger;
// the sentinel stays reserved until a structured 115 code is confirmed.
func riskControlCooldown() time.Duration {
	return durationFromEnv("P115_RISK_CONTROL_COOLDOWN", defaultRiskControlCooldown)
}

// durationFromEnv reads a positive duration override; invalid values keep the
// conservative default instead of disabling cooling.
func durationFromEnv(name string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}
