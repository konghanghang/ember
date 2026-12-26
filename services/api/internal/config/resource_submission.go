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
	submissionEnabledKey    = "RESOURCE_SUBMISSION_ENABLED"
	submissionDailyLimitKey = "RESOURCE_SUBMISSION_DAILY_LIMIT"
	submissionPointsKey     = "RESOURCE_SUBMISSION_DEFAULT_POINTS"
	submissionBonusLimitKey = "RESOURCE_SUBMISSION_BONUS_LIMIT"
	submissionDirKey        = "RESOURCE_SUBMISSION_RECEIVE_DIR"
)

var submissionKeys = []string{submissionEnabledKey, submissionDailyLimitKey, submissionPointsKey, submissionBonusLimitKey, submissionDirKey}

// ResourceSubmissionSettings 由投稿服务使用，用户端只能获取额度、开关和基础分。
type ResourceSubmissionSettings struct {
	Enabled    bool
	DailyLimit int
	BasePoints int
	BonusLimit int
	ReceiveDir string
}

// IsSubmissionSetting 标识设置中心中仅允许超级管理员本人操作的投稿项。
func IsSubmissionSetting(key string) bool {
	return slices.Contains(submissionKeys, key)
}

// validateSubmissionDir 与实际转存使用相同的目录规则。
func validateSubmissionDir(value string) error {
	if p115.ValidateShareDirectory(value) != nil {
		return errors.New("请填写以 / 开头的有效目录，不能使用根目录或相对路径")
	}
	return nil
}

// ResourceSubmission 批量读取投稿配置，已存的非法值不能静默改用默认目标或额度。
func (s *ConfigService) ResourceSubmission(ctx context.Context) (ResourceSubmissionSettings, error) {
	settings, err := globalSettingsCacheStore.loadManyWithPolicy(ctx, submissionKeys, settingsKeyCacheTTL, false, func(keys []string) (map[string]models.Setting, error) {
		return s.loadSettingsFromStoreContext(ctx, keys)
	})
	if err != nil {
		return ResourceSubmissionSettings{}, err
	}
	var cfg ResourceSubmissionSettings
	for _, key := range submissionKeys {
		def := getConfigDefinitionMap()[key]
		raw := def.DefaultValue
		if stored, ok := settings[key]; ok {
			raw = stored.Value
		}
		if err := def.Validate(raw); err != nil {
			return ResourceSubmissionSettings{}, wrapConfigValidationError(err)
		}
		switch key {
		case submissionEnabledKey:
			cfg.Enabled = raw == "true"
		case submissionDailyLimitKey:
			cfg.DailyLimit, _ = strconv.Atoi(strings.TrimSpace(raw))
		case submissionPointsKey:
			cfg.BasePoints, _ = strconv.Atoi(strings.TrimSpace(raw))
		case submissionBonusLimitKey:
			cfg.BonusLimit, _ = strconv.Atoi(strings.TrimSpace(raw))
		case submissionDirKey:
			cfg.ReceiveDir = raw
		}
	}
	return cfg, nil
}
