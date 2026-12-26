package config

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
)

const (
	submissionEnabledKey     = "RESOURCE_SUBMISSION_ENABLED"
	submissionDailyLimitKey  = "RESOURCE_SUBMISSION_DAILY_LIMIT"
	submissionPointsKey      = "RESOURCE_SUBMISSION_DEFAULT_POINTS"
	submissionBonusLimitKey  = "RESOURCE_SUBMISSION_BONUS_LIMIT"
	submissionDirKey         = "RESOURCE_SUBMISSION_RECEIVE_DIR"
	hiddenLibraryDurationKey = "HIDDEN_LIBRARY_DURATION_DAYS"
	hiddenLibraryRemindKey   = "HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS"
)

var submissionKeys = []string{submissionEnabledKey, submissionDailyLimitKey, submissionPointsKey, submissionBonusLimitKey, submissionDirKey}
var hiddenLibraryKeys = []string{submissionEnabledKey, hiddenLibraryDurationKey, hiddenLibraryRemindKey}

// ResourceSubmissionSettings 由投稿服务使用，用户端只能获取额度、开关和基础分。
type ResourceSubmissionSettings struct {
	Enabled    bool
	DailyLimit int
	BasePoints int
	BonusLimit int
	ReceiveDir string
}

// HiddenLibrarySettings 的开关仅限制新兑换和续期，不影响存量授权和到期回收。
type HiddenLibrarySettings struct {
	Enabled      bool
	DurationDays int
	RemindDays   int
}

// IsSubmissionSetting 标识设置中心中仅允许超级管理员本人操作的投稿与隐藏库配置。
func IsSubmissionSetting(key string) bool {
	return slices.Contains(submissionKeys, key) || slices.Contains(hiddenLibraryKeys, key)
}

// validateSubmissionDir 与实际转存使用相同的目录规则。
func validateSubmissionDir(value string) error {
	if p115.ValidateShareDirectory(value) != nil {
		return errors.New("请填写以 / 开头的有效目录，不能使用根目录或相对路径")
	}
	return nil
}

// submissionValues 只读取本次操作所需的设置，已存的非法值不能静默回落到默认值。
func (s *ConfigService) submissionValues(ctx context.Context, keys []string) (map[string]string, error) {
	settings, err := globalSettingsCacheStore.loadManyWithPolicy(ctx, keys, settingsKeyCacheTTL, false, func(keys []string) (map[string]models.Setting, error) {
		return s.loadSettingsFromStoreContext(ctx, keys)
	})
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		def := getConfigDefinitionMap()[key]
		raw := def.DefaultValue
		if stored, ok := settings[key]; ok {
			raw = stored.Value
		}
		if err := def.Validate(raw); err != nil {
			return nil, wrapConfigValidationError(err)
		}
		values[key] = strings.TrimSpace(raw)
	}
	return values, nil
}

// ResourceSubmission 批量读取投稿开关、额度、奖励和转存目录。
func (s *ConfigService) ResourceSubmission(ctx context.Context) (ResourceSubmissionSettings, error) {
	values, err := s.submissionValues(ctx, submissionKeys)
	if err != nil {
		return ResourceSubmissionSettings{}, err
	}
	cfg := ResourceSubmissionSettings{Enabled: values[submissionEnabledKey] == "true", ReceiveDir: values[submissionDirKey]}
	cfg.DailyLimit, _ = strconv.Atoi(values[submissionDailyLimitKey])
	cfg.BasePoints, _ = strconv.Atoi(values[submissionPointsKey])
	cfg.BonusLimit, _ = strconv.Atoi(values[submissionBonusLimitKey])
	return cfg, nil
}

// HiddenLibrary 读取投稿共用开关、单次授权期限与临期提醒窗口。
func (s *ConfigService) HiddenLibrary(ctx context.Context) (HiddenLibrarySettings, error) {
	values, err := s.submissionValues(ctx, hiddenLibraryKeys)
	if err != nil {
		return HiddenLibrarySettings{}, err
	}
	cfg := HiddenLibrarySettings{Enabled: values[submissionEnabledKey] == "true"}
	cfg.DurationDays, _ = strconv.Atoi(values[hiddenLibraryDurationKey])
	cfg.RemindDays, _ = strconv.Atoi(values[hiddenLibraryRemindKey])
	return cfg, nil
}
