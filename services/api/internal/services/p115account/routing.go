package p115account

import (
	"context"
	"errors"
	"strings"
	"time"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

// PlaybackRoute is the non-secret account selection used before Redis
// admission. Cookie ciphertext is deliberately absent from this boundary.
type PlaybackRoute struct {
	RequesterUserID                string
	SeatRole                       string
	SeatID                         string
	UserStreamLimit                int
	PlaybackMode                   models.P115PlaybackMode
	AccountID                      string
	OwnerUserID                    string
	ProviderUserID                 string
	TargetParentID                 string
	TargetParentPath               string
	ConfiguredMaxConcurrentStreams int
	EffectiveMaxConcurrentStreams  int
	SimultaneousStreamLimit        int
	TransferHourlyLimit            int
	TransferDailyLimit             int
	Status                         models.P115AccountStatus
	CooldownUntil                  *time.Time
	ConfigVersion                  int64
}

// ResolvePlaybackRoute reads the current plan and one exact playback account
// without loading or decrypting credential fields.
func (s *Service) ResolvePlaybackRoute(ctx context.Context, ownerUserID string, now time.Time) (PlaybackRoute, error) {
	ownerUserID = strings.TrimSpace(ownerUserID)
	if ownerUserID == "" {
		return PlaybackRoute{}, ErrOwnerUserIDRequired
	}
	account, policy, err := s.store.ResolvePlaybackRouteMetadata(ctx, ownerUserID)
	route := PlaybackRoute{
		RequesterUserID: ownerUserID, SeatRole: policy.seat.role(), SeatID: policy.seat.SeatID,
		PlaybackMode: policy.PlaybackMode, SimultaneousStreamLimit: policy.SimultaneousStreamLimit,
		TransferHourlyLimit: policy.TransferHourlyLimit, TransferDailyLimit: policy.TransferDailyLimit,
	}
	if err != nil {
		if route.SeatRole != "" && errors.Is(err, ErrAccountNotFound) {
			return route, ErrAccountUnavailable
		}
		if policy.PlaybackMode == models.P115PlaybackModePersonal && errors.Is(err, ErrAccountNotFound) {
			return route, ErrPersonalAccountMissing
		}
		logSystemRouteUnavailable(ctx, ownerUserID, policy, err)
		return route, err
	}
	if err := validatePlaybackRouteAccount(account, policy, ownerUserID, now); err != nil {
		logSystemRouteUnavailable(ctx, ownerUserID, policy, err)
		return route, err
	}

	configured := *account.MaxConcurrentStreams
	effective := configured
	if route.SeatRole != "" {
		route.UserStreamLimit = policy.seat.limit(configured, policy.SimultaneousStreamLimit)
	} else if policy.PlaybackMode == models.P115PlaybackModePersonal {
		effective = HostStreamLimit(configured, 0, policy.SimultaneousStreamLimit)
	}
	owner := ""
	if account.OwnerUserID != nil {
		owner = *account.OwnerUserID
	}
	route.AccountID, route.OwnerUserID = account.ID, owner
	route.ProviderUserID = strings.TrimSpace(*account.ProviderUserID)
	route.TargetParentID = strings.TrimSpace(*account.TargetParentID)
	route.TargetParentPath = strings.TrimSpace(*account.TargetParentPath)
	route.ConfiguredMaxConcurrentStreams, route.EffectiveMaxConcurrentStreams = configured, effective
	route.Status, route.CooldownUntil, route.ConfigVersion = account.Status, account.CooldownUntil, account.ConfigVersion
	return route, nil
}

// RevalidatePlaybackRoute 在复用缓存、转存和签发前核验当前身份及实际账号。
func (s *Service) RevalidatePlaybackRoute(ctx context.Context, route PlaybackRoute) error {
	return s.store.CheckPlaybackRoute(ctx, route)
}

// AcquirePlaybackRoute locks and loads the exact account generation selected
// before Redis admission, including at most one expired-cooldown probe lease.
func (s *Service) AcquirePlaybackRoute(ctx context.Context, route PlaybackRoute) (ActiveAccountCredential, error) {
	now := s.now().UTC()
	account, err := s.store.AcquirePlaybackRoute(ctx, route, now, now.Add(runtimeProbeLease))
	if err != nil {
		return ActiveAccountCredential{}, err
	}
	if err := validateAcquiredPlaybackRoute(account, route); err != nil {
		return ActiveAccountCredential{}, err
	}
	ciphertext, appType, userAgent, err := requiredCredentialFields(account)
	if err != nil {
		return ActiveAccountCredential{}, err
	}
	cookie, err := s.cipher.Decrypt(ciphertext)
	if err != nil {
		return ActiveAccountCredential{}, err
	}
	return ActiveAccountCredential{
		Role: models.P115AccountRolePlayback, ProviderUserID: route.ProviderUserID, TargetParentID: route.TargetParentID,
		Credential:           p115integration.Credential{AccountID: account.ID, Cookie: cookie, AppType: appType, UserAgent: userAgent},
		runtimeRef:           runtimeRefForAccount(account, ciphertext),
		DownloadCacheVersion: downloadCacheVersion(account),
	}, nil
}

// logSystemRouteUnavailable 记录 system 分组无法使用绑定账号的原因，便于区分未绑定与账号不可用。
func logSystemRouteUnavailable(ctx context.Context, ownerUserID string, policy PersonalPlanPolicy, err error) {
	if policy.seat.role() != "" || policy.PlaybackMode != models.P115PlaybackModeSystem {
		return
	}
	var reason string
	switch {
	case errors.Is(err, ErrAccountCoolingDown):
		reason = "cooling_down"
	case !errors.Is(err, ErrAccountUnavailable):
		return
	case policy.PlaybackAccountID == "":
		reason = "unbound"
	default:
		reason = "account_unavailable"
	}
	logging.InfoCtx(ctx, "[P115Account] system 路由不可用 userId=%s planGroup=%s accountId=%s reason=%s",
		ownerUserID, policy.PlanGroupKey, policy.PlaybackAccountID, reason)
}

func validatePlaybackRouteAccount(account *models.P115Account, policy PersonalPlanPolicy, ownerUserID string, now time.Time) error {
	mode := policy.PlaybackMode
	if account == nil || account.Role != models.P115AccountRolePlayback || !account.Enabled ||
		account.ProviderUserID == nil || strings.TrimSpace(*account.ProviderUserID) == "" ||
		account.TargetParentID == nil || strings.TrimSpace(*account.TargetParentID) == "" ||
		account.TargetParentPath == nil || strings.TrimSpace(*account.TargetParentPath) == "" ||
		account.MaxConcurrentStreams == nil || *account.MaxConcurrentStreams < 1 {
		return ErrAccountUnavailable
	}
	if policy.seat.role() != "" {
		if account.OwnerUserID == nil || *account.OwnerUserID != policy.seat.HostUserID || !policy.seat.allowed(ownerUserID, *account.MaxConcurrentStreams, account.CleanupCapacityGB != nil) {
			return ErrAccountUnavailable
		}
	} else if mode == models.P115PlaybackModePersonal {
		if account.OwnerUserID == nil || *account.OwnerUserID != ownerUserID {
			return ErrAccountUnavailable
		}
	} else if mode == models.P115PlaybackModeSystem {
		if account.OwnerUserID != nil || policy.PlaybackAccountID == "" || account.ID != policy.PlaybackAccountID {
			return ErrAccountUnavailable
		}
	} else {
		return ErrPersonalPlanPolicyUnavailable
	}
	switch account.Status {
	case models.P115AccountStatusActive:
		return nil
	case models.P115AccountStatusCoolingDown:
		if account.CooldownUntil != nil && !account.CooldownUntil.After(now) {
			return nil
		}
		return ErrAccountCoolingDown
	default:
		return ErrAccountUnavailable
	}
}

func validateAcquiredPlaybackRoute(account *models.P115Account, route PlaybackRoute) error {
	if account == nil || account.ConfigVersion != route.ConfigVersion || account.ID != route.AccountID || account.Role != models.P115AccountRolePlayback || !account.Enabled ||
		account.ProviderUserID == nil || strings.TrimSpace(*account.ProviderUserID) != route.ProviderUserID ||
		account.TargetParentID == nil || strings.TrimSpace(*account.TargetParentID) != route.TargetParentID ||
		account.TargetParentPath == nil || strings.TrimSpace(*account.TargetParentPath) != route.TargetParentPath ||
		account.MaxConcurrentStreams == nil || *account.MaxConcurrentStreams != route.ConfiguredMaxConcurrentStreams {
		return ErrRuntimeStateChanged
	}
	if route.OwnerUserID == "" {
		if account.OwnerUserID != nil {
			return ErrRuntimeStateChanged
		}
	} else if account.OwnerUserID == nil || *account.OwnerUserID != route.OwnerUserID {
		return ErrRuntimeStateChanged
	}
	if account.Status != models.P115AccountStatusActive && account.Status != models.P115AccountStatusCoolingDown {
		return ErrRuntimeStateChanged
	}
	return nil
}

// downloadCacheVersion prevents a cached URL from standing in for a cooldown
// probe or recovery from a recorded Provider error. It carries no credentials.
func downloadCacheVersion(account *models.P115Account) int64 {
	if account == nil || !account.Enabled || account.Status != models.P115AccountStatusActive ||
		account.CooldownUntil != nil || account.LastErrorCode != nil || account.LastErrorMessage != nil || account.ConfigVersion <= 0 {
		return 0
	}
	return account.ConfigVersion
}
