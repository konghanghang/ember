package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	neturl "net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/common/upstream"
	"github.com/konghang/ember/backend/internal/db"
	logpkg "github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/security/secretbox"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const smtpTimeout = 10 * time.Second

type ConfigValueType string
type ConfigEmptyValueMode string
type ConfigRiskLevel string

const (
	ConfigValueString   ConfigValueType = "string"
	ConfigValueSecret   ConfigValueType = "secret"
	ConfigValueBoolean  ConfigValueType = "boolean"
	ConfigValueInteger  ConfigValueType = "integer"
	ConfigValueURL      ConfigValueType = "url"
	ConfigValueEnum     ConfigValueType = "enum"
	ConfigValueJSONList ConfigValueType = "json_list"
)

const (
	ConfigEmptyValueNotAllowed ConfigEmptyValueMode = "not_allowed"
	ConfigEmptyValueDisable    ConfigEmptyValueMode = "disable"
	ConfigEmptyValueFallback   ConfigEmptyValueMode = "fallback"
	ConfigEmptyValueInherit    ConfigEmptyValueMode = "inherit"
)

const (
	ConfigRiskNone     ConfigRiskLevel = "none"
	ConfigRiskInfo     ConfigRiskLevel = "info"
	ConfigRiskWarning  ConfigRiskLevel = "warning"
	ConfigRiskCritical ConfigRiskLevel = "critical"
)

const (
	ConfigGroupBusiness     = "business"
	ConfigGroupMedia        = "media"
	ConfigGroupEmail        = "email"
	ConfigGroupPayment      = "payment"
	ConfigGroupNotification = "notification"
	ConfigGroupSchedule     = "schedule"
	ConfigGroupDeployment   = "deployment"
)

const (
	ConfigSourceDatabase = "database"
	ConfigSourceEnv      = "env"
	ConfigSourceDefault  = "default"
	ConfigSourceUnset    = "unset"
)

const defaultCronTimezone = "Asia/Shanghai"
const defaultTelegramUpdateMode = "webhook"

const (
	PlaybackGatewayURLKey        = "PLAYBACK_GATEWAY_URL"
	PlaybackGatewayWebEnabledKey = "PLAYBACK_GATEWAY_WEB_ENABLED"
	LogLevelKey                  = "LOG_LEVEL"
)

type configValidationError struct {
	cause error
}

func (e *configValidationError) Error() string {
	if e == nil || e.cause == nil {
		return ErrConfigValidation.Error()
	}
	return e.cause.Error()
}

func (e *configValidationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

func (e *configValidationError) Is(target error) bool {
	return target == ErrConfigValidation
}

func wrapConfigValidationError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrConfigValidation) {
		return err
	}
	return &configValidationError{cause: err}
}

const defaultTelegramWelcomeMessageTemplate = `👋 欢迎 <b>{names}</b> 加入！

📢 入库通知群组：{notifyGroupLink}
⏳ 本消息将在 30 秒后自动删除`

const defaultConsoleAccountLinks = `[
  {
    "key": "notify-channel",
    "title": "通知频道",
    "description": "获取最新入库通知与系统动态",
    "url": "https://t.me/NextNewEP",
    "icon": "notify",
    "sortOrder": 10
  },
  {
    "key": "community-group",
    "title": "交流群组",
    "description": "加入社区讨论、反馈问题和求助",
    "url": "https://t.me/NextNewEP_emby_chat",
    "icon": "group",
    "sortOrder": 20
  },
  {
    "key": "wiki",
    "title": "使用 Wiki",
    "description": "查看常见问题、设备配置和使用说明",
    "url": "https://github.com/konghang/ember/wiki",
    "icon": "wiki",
    "sortOrder": 30
  }
]`

var telegramWelcomeMessagePlaceholderPattern = regexp.MustCompile(`\{[a-zA-Z][a-zA-Z0-9]*\}`)
var hostnameLabelPattern = regexp.MustCompile(`^[a-zA-Z0-9-]+$`)
var consoleAccountLinkIcons = map[string]struct{}{
	"notify": {},
	"group":  {},
	"wiki":   {},
}

type ConsoleAccountLink struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Icon        string `json:"icon"`
	SortOrder   int    `json:"sortOrder"`
}

type ConfigOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type ConfigDefinition struct {
	Key                string
	Group              string
	GroupLabel         string
	Label              string
	Description        string
	Type               ConfigValueType
	DefaultValue       string
	Placeholder        string
	Multiline          bool
	Editable           bool
	Sensitive          bool
	RestartRequired    bool
	AllowEmpty         bool
	EmptyValueMode     ConfigEmptyValueMode
	EmptyValueHint     string
	ReadOnlyHint       string
	MissingValueHint   string
	MissingValueLevel  ConfigRiskLevel
	EnvKey             string
	DisableEnvFallback bool
	MinValue           *int
	MaxValue           *int
	Options            []ConfigOption
	Validate           func(string) error
	Normalize          func(string) (string, error)
}

type ConfigItem struct {
	Key               string               `json:"key"`
	Group             string               `json:"group"`
	GroupLabel        string               `json:"groupLabel"`
	Label             string               `json:"label"`
	Description       string               `json:"description"`
	Type              ConfigValueType      `json:"type"`
	Placeholder       string               `json:"placeholder,omitempty"`
	Multiline         bool                 `json:"multiline"`
	Editable          bool                 `json:"editable"`
	Sensitive         bool                 `json:"sensitive"`
	RestartRequired   bool                 `json:"restartRequired"`
	AllowEmpty        bool                 `json:"allowEmpty"`
	EmptyValueMode    ConfigEmptyValueMode `json:"emptyValueMode"`
	EmptyValueHint    string               `json:"emptyValueHint,omitempty"`
	ReadOnlyHint      string               `json:"readOnlyHint,omitempty"`
	MissingValueHint  string               `json:"missingValueHint,omitempty"`
	MissingValueLevel ConfigRiskLevel      `json:"missingValueLevel"`
	FallbackHint      string               `json:"fallbackHint,omitempty"`
	MinValue          *int                 `json:"minValue,omitempty"`
	MaxValue          *int                 `json:"maxValue,omitempty"`
	Options           []ConfigOption       `json:"options,omitempty"`
	Source            string               `json:"source"`
	HasValue          bool                 `json:"hasValue"`
	MaskedValue       *string              `json:"maskedValue,omitempty"`
	Value             *string              `json:"value,omitempty"`
	Error             string               `json:"error,omitempty"`
}

type UpdateConfigRequest struct {
	Value *string `json:"value"`
}

type ConfigGroupTestDetail struct {
	Target  string `json:"target"`
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type ConfigGroupTestResult struct {
	Success bool                    `json:"success"`
	Message string                  `json:"message"`
	Details []ConfigGroupTestDetail `json:"details"`
}

type ConfigService struct {
	encryptionKey      string
	loadSettingRecords func([]string) (map[string]models.Setting, error)
	applyRuntimeConfig func(context.Context, ConfigItem)
}

func NewConfigService() *ConfigService {
	return &ConfigService{
		encryptionKey:      strings.TrimSpace(os.Getenv("CONFIG_ENCRYPTION_KEY")),
		applyRuntimeConfig: applyGoRuntimeConfig,
	}
}

// applyGoRuntimeConfig updates only process-local Go runtime state after a
// setting has been committed. Gateway independently refreshes the same value.
func applyGoRuntimeConfig(ctx context.Context, item ConfigItem) {
	if item.Key != LogLevelKey || item.Value == nil {
		return
	}
	if err := logpkg.ApplyLevel(ctx, *item.Value); err != nil {
		logpkg.InfoCtx(ctx, "[Logging] level=info code=log_level_apply_failed processRole=api errorType=%T", err)
	}
}

func (s *ConfigService) GetString(key string) string {
	value, _, err := s.ResolveString(key)
	if err != nil {
		return ""
	}
	return value
}

func (s *ConfigService) GetRegistrationMode() string {
	value := s.GetString("registration_mode")
	if value == "" {
		return "open"
	}
	return value
}

func (s *ConfigService) GetDefaultTrialDays() int {
	value := s.GetString("default_trial_days")
	if value == "" {
		return 7
	}
	days, err := strconv.Atoi(value)
	if err != nil || days < 0 {
		return 7
	}
	return days
}

func (s *ConfigService) IsEmailVerificationEnabled() bool {
	return s.GetString("email_verification") == "true"
}

func (s *ConfigService) IsTurnstileLoginEnabled() bool {
	return s.GetString("turnstile_login_enabled") == "true"
}

// IsTelegramLoginEnabled 返回管理员是否开启了 Telegram Login Widget 登录开关。
func (s *ConfigService) IsTelegramLoginEnabled() bool {
	return s.GetString("TELEGRAM_LOGIN_ENABLED") == "true"
}

// GetTelegramBotUsername 返回已规范化的 Telegram Bot 用户名（不含 @）。
func (s *ConfigService) GetTelegramBotUsername() string {
	return strings.TrimSpace(s.GetString("TELEGRAM_BOT_USERNAME"))
}

// IsTelegramLoginReady 返回 Telegram 一键登录是否满足对外开放的全部前置条件。
func (s *ConfigService) IsTelegramLoginReady() bool {
	return s.IsTelegramLoginEnabled() &&
		s.GetTelegramBotUsername() != "" &&
		strings.TrimSpace(s.GetString("TELEGRAM_BOT_TOKEN")) != ""
}

// IsTelegramMiniAppEnabled 返回是否启用 Telegram Mini App 开关。
func (s *ConfigService) IsTelegramMiniAppEnabled() bool {
	return s.GetString("TELEGRAM_MINI_APP_ENABLED") == "true"
}

// GetTelegramMiniAppURL 返回已规范化的 Telegram Mini App HTTPS 根地址（无末尾斜杠）。
func (s *ConfigService) GetTelegramMiniAppURL() string {
	normalized, err := normalizeTelegramMiniAppURL(s.GetString("TELEGRAM_MINI_APP_URL"))
	if err != nil {
		return ""
	}
	return normalized
}

// IsTelegramMiniAppReady 返回 Telegram Mini App 是否满足启用、HTTPS 地址与 Bot Token 全部前提。
func (s *ConfigService) IsTelegramMiniAppReady() bool {
	return s.IsTelegramMiniAppEnabled() &&
		s.GetTelegramMiniAppURL() != "" &&
		strings.TrimSpace(s.GetString("TELEGRAM_BOT_TOKEN")) != ""
}

// IsTelegramExpiryReminderEnabled 返回是否启用限时权益到期私聊预警。
func (s *ConfigService) IsTelegramExpiryReminderEnabled() bool {
	return s.GetString("TELEGRAM_EXPIRY_REMINDER_ENABLED") == "true"
}

// GetTelegramExpiryReminderDays 返回到期提前预警天数档位（降序去重，无效时回退 [3, 1]）。
func (s *ConfigService) GetTelegramExpiryReminderDays() []int {
	days, err := ParseTelegramExpiryReminderDays(s.GetString("TELEGRAM_EXPIRY_REMINDER_DAYS"))
	if err != nil || len(days) == 0 {
		return []int{3, 1}
	}
	return days
}

// IsTelegramRetentionReminderEnabled 返回是否启用观看保号临检私聊预警。
func (s *ConfigService) IsTelegramRetentionReminderEnabled() bool {
	return s.GetString("TELEGRAM_RETENTION_REMINDER_ENABLED") == "true"
}

// IsTelegramGroupVerifyEnabled 返回是否启用 Telegram 群入群网页验证。
func (s *ConfigService) IsTelegramGroupVerifyEnabled() bool {
	return s.GetString("telegram_group_verify_enabled") == "true"
}

// GetTelegramGroupVerifyTimeoutSeconds 返回入群验证超时时长（秒，范围 30-600，默认 120）。
func (s *ConfigService) GetTelegramGroupVerifyTimeoutSeconds() int {
	raw := strings.TrimSpace(s.GetString("telegram_group_verify_timeout_seconds"))
	n, err := strconv.Atoi(raw)
	if err != nil || n < 30 || n > 600 {
		return 120
	}
	return n
}

// GetTelegramGroupVerifyTimeoutAction 返回入群验证超时动作（kick 或 ban，默认 kick）。
func (s *ConfigService) GetTelegramGroupVerifyTimeoutAction() string {
	val := strings.ToLower(strings.TrimSpace(s.GetString("telegram_group_verify_timeout_action")))
	if val == "ban" {
		return "ban"
	}
	return "kick"
}

// GetTelegramGroupVerifyBanSeconds 返回超时封禁时长（秒，0 表示永久封禁）。
func (s *ConfigService) GetTelegramGroupVerifyBanSeconds() int {
	raw := strings.TrimSpace(s.GetString("telegram_group_verify_ban_seconds"))
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// GetTelegramRetentionReminderLeadDays 返回保号临检提前预警天数（1..30，默认 3）。
func (s *ConfigService) GetTelegramRetentionReminderLeadDays() int {
	raw := strings.TrimSpace(s.GetString("TELEGRAM_RETENTION_REMINDER_LEAD_DAYS"))
	days, err := strconv.Atoi(raw)
	if err != nil || days < 1 || days > 30 {
		return 3
	}
	return days
}

// PlaybackGatewayWebEnabled reads the database-backed Web Surface switch
// through the short runtime cache so bursts of Web assets do not query the
// database per request. The separate Gateway observes updates within the
// bounded cache freshness window.
func (s *ConfigService) PlaybackGatewayWebEnabled(ctx context.Context) (bool, error) {
	def, ok := getConfigDefinitionMap()[PlaybackGatewayWebEnabledKey]
	if !ok {
		return false, ErrConfigNotFound
	}
	settingsMap, err := s.loadGatewayRuntimeSetting(ctx, def.Key)
	if err != nil {
		return false, err
	}
	value, _, _, err := s.resolveRawValue(def, settingsMap)
	if err != nil {
		return false, err
	}
	normalized, err := normalizeBoolean(value)
	if err != nil {
		return false, wrapConfigValidationError(err)
	}
	return normalized == "true", nil
}

// LogLevel reads the database-only API/Gateway log level through the short
// runtime cache. The Python Bot intentionally keeps its environment
// configuration.
func (s *ConfigService) LogLevel(ctx context.Context) (string, error) {
	def, ok := getConfigDefinitionMap()[LogLevelKey]
	if !ok {
		return "", ErrConfigNotFound
	}
	settingsMap, err := s.loadGatewayRuntimeSetting(ctx, def.Key)
	if err != nil {
		return "", err
	}
	value, _, _, err := s.resolveRawValue(def, settingsMap)
	if err != nil {
		return "", err
	}
	normalized, err := normalizeLogLevel(value)
	if err != nil {
		return "", wrapConfigValidationError(err)
	}
	return normalized, nil
}

func (s *ConfigService) GetTurnstileSiteKey() string {
	return strings.TrimSpace(s.GetString("turnstile_site_key"))
}

func (s *ConfigService) GetTurnstileExpectedHostname() string {
	return strings.TrimSpace(s.GetString("turnstile_expected_hostname"))
}

func (s *ConfigService) GetStripeAllowedPaymentMethods() ([]string, error) {
	return NormalizeStripeAllowedPaymentMethods(s.GetString("stripe_allowed_payment_methods"))
}

func (s *ConfigService) GetConsoleAccountLinks() ([]ConsoleAccountLink, error) {
	links, err := parseConsoleAccountLinks(s.GetString("console_account_links"))
	if err == nil {
		return links, nil
	}

	// 手工写坏数据库配置时，用户侧回退到内置默认值，避免整个账号面板失效。
	return parseConsoleAccountLinks(defaultConsoleAccountLinks)
}

func (s *ConfigService) ResolveString(key string) (string, string, error) {
	def, ok := getConfigDefinitionMap()[key]
	if !ok {
		return "", ConfigSourceUnset, ErrConfigNotFound
	}

	value, source, hasValue, err := s.resolveRawValue(def, nil)
	if err != nil {
		return "", source, err
	}
	if !hasValue {
		return "", source, nil
	}
	return value, source, nil
}

func (s *ConfigService) List() ([]ConfigItem, error) {
	definitions := getConfigDefinitions()
	settingsMap, err := s.loadSettings(definitions)
	if err != nil {
		return nil, err
	}

	items := make([]ConfigItem, 0, len(definitions))
	for _, def := range definitions {
		item, resolveErr := s.resolveDefinition(def, settingsMap)
		if resolveErr != nil {
			return nil, resolveErr
		}
		items = append(items, item)
	}

	return items, nil
}

func (s *ConfigService) Get(key string) (*ConfigItem, error) {
	def, ok := getConfigDefinitionMap()[key]
	if !ok {
		return nil, ErrConfigNotFound
	}

	item, err := s.resolveDefinition(def, nil)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *ConfigService) Update(ctx context.Context, key string, req UpdateConfigRequest, updatedByUserID string) (*ConfigItem, error) {
	def, ok := getConfigDefinitionMap()[key]
	if !ok {
		return nil, ErrConfigNotFound
	}
	if !def.Editable {
		return nil, ErrConfigNotEditable
	}

	if req.Value == nil {
		return nil, ErrConfigValueRequired
	}

	value := *req.Value
	if def.Normalize != nil {
		normalized, err := def.Normalize(value)
		if err != nil {
			return nil, wrapConfigValidationError(err)
		}
		value = normalized
	}

	if def.Validate != nil {
		if err := def.Validate(value); err != nil {
			return nil, wrapConfigValidationError(err)
		}
	}

	if key == "telegram_group_verify_enabled" && value == "true" {
		if err := s.validateTelegramGroupVerifyPrerequisites(); err != nil {
			return nil, wrapConfigValidationError(err)
		}
	}

	setting := models.Setting{
		Key:             key,
		Value:           value,
		IsEncrypted:     false,
		UpdatedByUserID: nil,
	}

	if updatedByUserID != "" {
		setting.UpdatedByUserID = &updatedByUserID
	}

	if def.Sensitive {
		if s.encryptionKey == "" {
			return nil, ErrConfigEncryptionKeyMissing
		}
		encrypted, err := s.encrypt(value)
		if err != nil {
			return nil, err
		}
		setting.Value = encrypted
		setting.IsEncrypted = true
	}

	if err := db.DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "key"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"value":              setting.Value,
			"is_encrypted":       setting.IsEncrypted,
			"updated_by_user_id": setting.UpdatedByUserID,
			"updated_at":         gorm.Expr("CURRENT_TIMESTAMP"),
		}),
	}).Create(&setting).Error; err != nil {
		return nil, err
	}
	InvalidateCachedSetting(key)
	item, err := s.Get(key)
	if err != nil {
		return nil, err
	}
	if s.applyRuntimeConfig != nil {
		s.applyRuntimeConfig(ctx, *item)
	}
	return item, nil
}

func (s *ConfigService) TestGroup(group string) (*ConfigGroupTestResult, error) {
	switch group {
	case ConfigGroupMedia:
		return s.testMediaGroup(), nil
	case ConfigGroupEmail:
		return s.testEmailGroup(), nil
	default:
		return nil, ErrConfigGroupUnsupported
	}
}

func (s *ConfigService) testMediaGroup() *ConfigGroupTestResult {
	result := &ConfigGroupTestResult{
		Details: make([]ConfigGroupTestDetail, 0, 2),
	}

	if err := s.testEmbyConnection(); err != nil {
		result.Details = append(result.Details, ConfigGroupTestDetail{
			Target:  "emby",
			Success: false,
			Message: err.Error(),
		})
	} else {
		result.Details = append(result.Details, ConfigGroupTestDetail{
			Target:  "emby",
			Success: true,
			Message: "连接成功",
		})
	}

	moviePilotURL := strings.TrimSpace(s.GetString("MOVIEPILOT_URL"))
	moviePilotAPIKey := strings.TrimSpace(s.GetString("MOVIEPILOT_API_KEY"))
	if moviePilotURL != "" || moviePilotAPIKey != "" {
		if s.MoviePilotNeedsAPIKeyMigration() {
			result.Details = append(result.Details, ConfigGroupTestDetail{
				Target:  "moviepilot",
				Success: false,
				Message: "检测到旧版 MoviePilot 用户名/密码配置，请迁移到 MOVIEPILOT_API_KEY",
			})
		} else if err := s.testMoviePilotConnection(); err != nil {
			result.Details = append(result.Details, ConfigGroupTestDetail{
				Target:  "moviepilot",
				Success: false,
				Message: err.Error(),
			})
		} else {
			result.Details = append(result.Details, ConfigGroupTestDetail{
				Target:  "moviepilot",
				Success: true,
				Message: "连接成功",
			})
		}
	} else {
		result.Details = append(result.Details, ConfigGroupTestDetail{
			Target:  "moviepilot",
			Success: true,
			Message: "未配置，已跳过",
		})
	}

	result.Success = true
	result.Message = "媒体配置检查通过"
	for _, detail := range result.Details {
		if !detail.Success {
			result.Success = false
			result.Message = "媒体配置检查失败"
			break
		}
	}

	return result
}

func (s *ConfigService) testEmbyConnection() error {
	baseURL := strings.TrimRight(strings.TrimSpace(s.GetString("EMBY_URL")), "/")
	apiKey := strings.TrimSpace(s.GetString("EMBY_API_KEY"))
	if baseURL == "" || apiKey == "" {
		return errors.New("Emby 配置未设置（EMBY_URL 或 EMBY_API_KEY）")
	}

	// 用 X-Emby-Token 头携带 api_key，避免 *url.Error 在网络失败时把含密钥的 URL 写进 err
	req, err := http.NewRequest(http.MethodGet, baseURL+"/emby/Users", nil)
	if err != nil {
		return upstream.SafeUpstreamError(err, "emby")
	}
	req.Header.Set("X-Emby-Token", apiKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return upstream.SafeUpstreamError(err, "emby")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return upstream.SafeUpstreamHTTPError("emby", resp.StatusCode)
	}

	return nil
}

func (s *ConfigService) testMoviePilotConnection() error {
	baseURL := strings.TrimRight(strings.TrimSpace(s.GetString("MOVIEPILOT_URL")), "/")
	apiKey := strings.TrimSpace(s.GetString("MOVIEPILOT_API_KEY"))
	if baseURL != "" && apiKey == "" && s.MoviePilotNeedsAPIKeyMigration() {
		return errors.New("检测到旧版 MoviePilot 用户名/密码配置，请迁移到 MOVIEPILOT_API_KEY")
	}
	if baseURL == "" || apiKey == "" {
		return errors.New("MoviePilot 配置未设置（MOVIEPILOT_URL 或 MOVIEPILOT_API_KEY）")
	}

	req, err := http.NewRequest(http.MethodGet, baseURL+"/api/v1/site/", nil)
	if err != nil {
		return upstream.SafeUpstreamError(err, "moviepilot")
	}
	req.Header.Set("X-API-KEY", apiKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return upstream.SafeUpstreamError(err, "moviepilot")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return upstream.SafeUpstreamHTTPError("moviepilot", resp.StatusCode)
	}

	return nil
}

func (s *ConfigService) MoviePilotNeedsAPIKeyMigration() bool {
	baseURL := strings.TrimSpace(s.GetString("MOVIEPILOT_URL"))
	apiKey := strings.TrimSpace(s.GetString("MOVIEPILOT_API_KEY"))
	if baseURL == "" || apiKey != "" {
		return false
	}
	return s.hasLegacyMoviePilotCredentials()
}

func (s *ConfigService) hasLegacyMoviePilotCredentials() bool {
	if strings.TrimSpace(os.Getenv("MOVIEPILOT_USERNAME")) != "" || strings.TrimSpace(os.Getenv("MOVIEPILOT_PASSWORD")) != "" {
		return true
	}
	if db.DB == nil {
		return false
	}

	var count int64
	err := db.DB.Model(&models.Setting{}).
		Where(`key IN ? AND COALESCE(value, '') <> ''`, []string{"MOVIEPILOT_USERNAME", "MOVIEPILOT_PASSWORD"}).
		Count(&count).Error
	if err != nil {
		return false
	}
	return count > 0
}

func (s *ConfigService) testEmailGroup() *ConfigGroupTestResult {
	result := &ConfigGroupTestResult{
		Details: make([]ConfigGroupTestDetail, 0, 1),
	}

	host := strings.TrimSpace(s.GetString("SMTP_HOST"))
	port := strings.TrimSpace(s.GetString("SMTP_PORT"))
	if port == "" {
		port = "587"
	}

	if err := TestSMTPDial(host, port); err != nil {
		result.Success = false
		result.Message = "邮件配置检查失败"
		result.Details = append(result.Details, ConfigGroupTestDetail{
			Target:  "smtp",
			Success: false,
			Message: err.Error(),
		})
		return result
	}

	result.Success = true
	result.Message = "邮件配置检查通过"
	result.Details = append(result.Details, ConfigGroupTestDetail{
		Target:  "smtp",
		Success: true,
		Message: "连接成功",
	})

	return result
}

func (s *ConfigService) resolveDefinition(def ConfigDefinition, settingsMap map[string]models.Setting) (ConfigItem, error) {
	item := ConfigItem{
		Key:               def.Key,
		Group:             def.Group,
		GroupLabel:        def.GroupLabel,
		Label:             def.Label,
		Description:       def.Description,
		Type:              def.Type,
		Placeholder:       def.Placeholder,
		Multiline:         def.Multiline,
		Editable:          def.Editable,
		Sensitive:         def.Sensitive,
		RestartRequired:   def.RestartRequired,
		AllowEmpty:        def.AllowEmpty,
		EmptyValueMode:    normalizeEmptyValueMode(def),
		EmptyValueHint:    def.EmptyValueHint,
		ReadOnlyHint:      def.ReadOnlyHint,
		MissingValueHint:  def.MissingValueHint,
		MissingValueLevel: normalizeRiskLevel(def.MissingValueLevel),
		FallbackHint:      buildFallbackHint(def),
		MinValue:          def.MinValue,
		MaxValue:          def.MaxValue,
		Options:           def.Options,
		Source:            ConfigSourceUnset,
	}
	s.applyConditionalMissingState(&item, def, settingsMap)

	value, source, hasValue, err := s.resolveRawValue(def, settingsMap)
	if err != nil {
		item.Source = source
		item.Error = err.Error()
		return item, nil
	}
	if source == ConfigSourceUnset {
		item.Source = source
		item.HasValue = false
		return item, nil
	}
	item.HasValue = hasValue
	return s.applyResolvedValue(item, def, value, source), nil
}

func (s *ConfigService) applyConditionalMissingState(item *ConfigItem, def ConfigDefinition, settingsMap map[string]models.Setting) {
	switch def.Key {
	case "TELEGRAM_WEBHOOK_SECRET", "WEBHOOK_URL":
		if s.resolveTelegramUpdateMode(settingsMap) == "polling" {
			item.MissingValueLevel = ConfigRiskNone
			item.MissingValueHint = "当前 TELEGRAM_UPDATE_MODE=polling，此项可留空；如切回 webhook 模式需补齐。"
		}
	}
}

func (s *ConfigService) resolveTelegramUpdateMode(settingsMap map[string]models.Setting) string {
	def, ok := getConfigDefinitionMap()["TELEGRAM_UPDATE_MODE"]
	if !ok {
		return defaultTelegramUpdateMode
	}

	value, _, hasValue, err := s.resolveRawValue(def, settingsMap)
	if err != nil || !hasValue {
		return defaultTelegramUpdateMode
	}

	switch strings.ToLower(strings.TrimSpace(value)) {
	case "polling":
		return "polling"
	default:
		return defaultTelegramUpdateMode
	}
}

func (s *ConfigService) applyResolvedValue(item ConfigItem, def ConfigDefinition, raw string, source string) ConfigItem {
	item.Source = source
	item.HasValue = raw != ""
	if def.Sensitive {
		if item.HasValue {
			masked := maskSensitiveValue(raw)
			item.MaskedValue = &masked
		}
		return item
	}
	value := raw
	item.Value = &value
	return item
}

func maskSensitiveValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "••••"
	}

	runes := []rune(trimmed)
	if len(runes) <= 4 {
		return "••••"
	}
	return "••••" + string(runes[len(runes)-4:])
}

func (s *ConfigService) resolveRawValue(def ConfigDefinition, settingsMap map[string]models.Setting) (string, string, bool, error) {
	providedSettingsMap := settingsMap != nil
	if settingsMap == nil {
		loadedSettings, err := s.loadSettings([]ConfigDefinition{def})
		if err != nil {
			return "", ConfigSourceUnset, false, err
		}
		settingsMap = loadedSettings
	}

	if stored, ok := settingsMap[def.Key]; ok && s.shouldUseDatabaseValue(def, stored) {
		resolved, err := s.decodeStoredValue(def, stored)
		if err != nil {
			return "", ConfigSourceDatabase, false, err
		}
		return resolved, ConfigSourceDatabase, resolved != "", nil
	}

	allowEnvFallback := !def.DisableEnvFallback || (!providedSettingsMap && db.DB == nil)
	if def.EnvKey != "" && allowEnvFallback {
		if envValue, ok := s.resolveEnvValue(def); ok {
			return envValue, ConfigSourceEnv, envValue != "", nil
		}
	}

	if def.DefaultValue != "" || def.AllowEmpty {
		return def.DefaultValue, ConfigSourceDefault, def.DefaultValue != "", nil
	}

	return "", ConfigSourceUnset, false, nil
}

func (s *ConfigService) decodeStoredValue(def ConfigDefinition, setting models.Setting) (string, error) {
	if !def.Sensitive {
		return setting.Value, nil
	}
	if !setting.IsEncrypted {
		return setting.Value, nil
	}
	if s.encryptionKey == "" {
		return "", ErrConfigEncryptionKeyMissing
	}
	return s.decrypt(setting.Value)
}

func (s *ConfigService) shouldUseDatabaseValue(def ConfigDefinition, setting models.Setting) bool {
	if def.AllowEmpty {
		return true
	}
	if def.Sensitive {
		return strings.TrimSpace(setting.Value) != ""
	}
	return strings.TrimSpace(setting.Value) != ""
}

func (s *ConfigService) resolveEnvValue(def ConfigDefinition) (string, bool) {
	raw := os.Getenv(def.EnvKey)
	if raw == "" {
		return "", false
	}
	if def.Sensitive {
		return raw, true
	}
	if def.Normalize == nil {
		return raw, true
	}
	normalized, err := def.Normalize(raw)
	if err != nil {
		return raw, true
	}
	return normalized, true
}

func normalizeEmptyValueMode(def ConfigDefinition) ConfigEmptyValueMode {
	if !def.AllowEmpty {
		return ConfigEmptyValueNotAllowed
	}
	if def.EmptyValueMode == "" {
		return ConfigEmptyValueFallback
	}
	return def.EmptyValueMode
}

func normalizeRiskLevel(level ConfigRiskLevel) ConfigRiskLevel {
	if level == "" {
		return ConfigRiskNone
	}
	return level
}

func buildFallbackHint(def ConfigDefinition) string {
	sources := make([]string, 0, 2)
	if def.EnvKey != "" && !def.DisableEnvFallback {
		sources = append(sources, "环境变量")
	}
	if def.DefaultValue != "" {
		sources = append(sources, "默认值")
	} else if def.AllowEmpty {
		sources = append(sources, "系统默认空值")
	}

	if len(sources) == 0 {
		return "移除数据库覆盖值后将回到未设置状态。"
	}

	if len(sources) == 1 {
		switch sources[0] {
		case "环境变量":
			return "移除数据库覆盖值后将回退到环境变量；若环境变量缺失则回到未设置状态。"
		case "默认值":
			return "移除数据库覆盖值后将回退到默认值。"
		case "系统默认空值":
			return "移除数据库覆盖值后将回退到系统默认空值。"
		}
	}

	return fmt.Sprintf("移除数据库覆盖值后将按顺序回退到%s。", strings.Join(sources, "、"))
}

func (s *ConfigService) loadSettings(definitions []ConfigDefinition) (map[string]models.Setting, error) {
	keys := make([]string, 0, len(definitions))
	for _, def := range definitions {
		keys = append(keys, def.Key)
	}

	if len(keys) == 0 {
		return map[string]models.Setting{}, nil
	}

	return globalSettingsCacheStore.loadMany(keys, s.loadSettingsFromStore)
}

func (s *ConfigService) loadSettingsFromStore(keys []string) (map[string]models.Setting, error) {
	return s.loadSettingsFromStoreContext(context.Background(), keys)
}

func (s *ConfigService) loadSettingsFromStoreContext(ctx context.Context, keys []string) (map[string]models.Setting, error) {
	if s != nil && s.loadSettingRecords != nil {
		return s.loadSettingRecords(keys)
	}
	if db.DB == nil {
		return map[string]models.Setting{}, nil
	}

	if ctx == nil {
		ctx = context.Background()
	}
	var settings []models.Setting
	if err := db.DB.WithContext(ctx).Where("key IN ?", keys).Find(&settings).Error; err != nil {
		return nil, err
	}

	result := make(map[string]models.Setting, len(settings))
	for _, setting := range settings {
		result[setting.Key] = setting
	}
	return result, nil
}

// loadGatewayRuntimeSetting keeps one positive or negative cache entry per
// fixed runtime key. The shared store coalesces concurrent refreshes and backs
// off storage failures for the same TTL. Per-request cancellation and deadlines
// do not poison unrelated callers; each waiting request keeps its own context.
func (s *ConfigService) loadGatewayRuntimeSetting(ctx context.Context, key string) (map[string]models.Setting, error) {
	return globalSettingsCacheStore.loadManyWithTTL(
		ctx,
		[]string{key},
		gatewayRuntimeSettingCacheTTL,
		func(keys []string) (map[string]models.Setting, error) {
			return s.loadSettingsFromStoreContext(ctx, keys)
		},
	)
}

func (s *ConfigService) encrypt(plain string) (string, error) {
	box, err := secretbox.New(s.encryptionKey)
	if err != nil {
		if errors.Is(err, secretbox.ErrKeyMissing) {
			return "", ErrConfigEncryptionKeyMissing
		}
		return "", err
	}
	return box.Encrypt(plain)
}

func (s *ConfigService) decrypt(encoded string) (string, error) {
	box, err := secretbox.New(s.encryptionKey)
	if err != nil {
		if errors.Is(err, secretbox.ErrKeyMissing) {
			return "", ErrConfigEncryptionKeyMissing
		}
		return "", errors.New("配置解密失败")
	}
	plain, err := box.Decrypt(encoded)
	if err != nil {
		return "", errors.New("配置解密失败")
	}
	return plain, nil
}

func intPtr(v int) *int {
	return &v
}

func getConfigDefinitions() []ConfigDefinition {
	return []ConfigDefinition{
		{
			Key:          "registration_mode",
			Group:        ConfigGroupBusiness,
			GroupLabel:   "基础业务",
			Label:        "注册模式",
			Description:  "控制新用户是开放注册还是仅限邀请码注册",
			Type:         ConfigValueEnum,
			DefaultValue: "open",
			Editable:     true,
			Options: []ConfigOption{
				{Label: "开放注册", Value: "open"},
				{Label: "邀请码注册", Value: "invite"},
			},
			Validate: validateEnum("open", "invite"),
		},
		{
			Key:          "default_trial_days",
			Group:        ConfigGroupBusiness,
			GroupLabel:   "基础业务",
			Label:        "默认试用天数",
			Description:  "开放注册时，新用户默认获得的试用天数；0 表示无试用",
			Type:         ConfigValueInteger,
			DefaultValue: "7",
			Editable:     true,
			MinValue:     intPtr(0),
			MaxValue:     intPtr(3650),
			Validate:     validateIntRange(0, 3650),
		},
		{
			Key:            "notify_group_link",
			Group:          ConfigGroupNotification,
			GroupLabel:     "通知与 Bot",
			Label:          "通知群组链接",
			Description:    "Telegram 欢迎消息中展示的群组链接",
			Type:           ConfigValueURL,
			DefaultValue:   "",
			Placeholder:    "https://t.me/your_notify_group",
			Editable:       true,
			AllowEmpty:     true,
			EmptyValueMode: ConfigEmptyValueDisable,
			EmptyValueHint: "保存为空值后将关闭欢迎消息中的群组链接展示。",
			Validate: func(value string) error {
				if strings.TrimSpace(value) == "" {
					return nil
				}
				return validateURL(value)
			},
			Normalize: normalizeTrimmedURLAllowEmpty,
		},
		{
			Key:          "console_account_links",
			Group:        ConfigGroupBusiness,
			GroupLabel:   "基础业务",
			Label:        "控制台账号资源入口",
			Description:  "账号面板、概览页和账号中心展示的外部资源入口，使用 JSON 数组配置",
			Type:         ConfigValueString,
			DefaultValue: defaultConsoleAccountLinks,
			Placeholder: `[
  {
    "key": "notify-channel",
    "title": "通知频道",
    "description": "获取最新入库通知与系统动态",
    "url": "https://t.me/your_channel",
    "icon": "notify",
    "sortOrder": 10
  }
]`,
			Editable:       true,
			Multiline:      true,
			AllowEmpty:     true,
			EmptyValueMode: ConfigEmptyValueDisable,
			EmptyValueHint: "保存为空值后将隐藏账号面板和账号中心中的资源入口。",
			Validate:       validateConsoleAccountLinks,
			Normalize:      normalizeConsoleAccountLinks,
		},
		{
			Key:            "telegram_welcome_message_template",
			Group:          ConfigGroupNotification,
			GroupLabel:     "通知与 Bot",
			Label:          "Telegram 欢迎语模板",
			Description:    "Telegram 入群欢迎语模板，支持 {names} 和 {notifyGroupLink} 占位符",
			Type:           ConfigValueString,
			DefaultValue:   defaultTelegramWelcomeMessageTemplate,
			Editable:       true,
			Multiline:      true,
			AllowEmpty:     true,
			EmptyValueMode: ConfigEmptyValueDisable,
			EmptyValueHint: "保存为空值后将关闭入群欢迎消息发送。",
			Validate:       validateTelegramWelcomeMessageTemplate,
			Normalize:      normalizeTelegramWelcomeMessageTemplate,
		},
		{
			Key:                "telegram_group_verify_enabled",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "入群网页验证开关",
			Description:        "开启后新成员加入目标群会先禁言，需通过网页 Cloudflare Turnstile 验证后解禁并发送欢迎语",
			Type:               ConfigValueBoolean,
			DefaultValue:       "false",
			Editable:           true,
			Validate:           validateBoolean,
			Normalize:          normalizeBoolean,
		},
		{
			Key:                "telegram_group_verify_timeout_seconds",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "入群验证超时（秒）",
			Description:        "新成员完成网页验证的最长等待时间（30–600 秒）",
			Type:               ConfigValueInteger,
			DefaultValue:       "120",
			Editable:           true,
			Validate:           validateIntRange(30, 600),
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "telegram_group_verify_timeout_action",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "验证超时处理方式",
			Description:        "未在超时时间内完成验证时的群组处置动作",
			Type:               ConfigValueEnum,
			DefaultValue:       "kick",
			Editable:           true,
			Options: []ConfigOption{
				{Label: "仅移出（允许重新加群）", Value: "kick"},
				{Label: "封禁（加入群黑名单）", Value: "ban"},
			},
			Validate:  validateEnum("kick", "ban"),
			Normalize: normalizeLowerTrimmedString,
		},
		{
			Key:                "telegram_group_verify_ban_seconds",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "验证超时封禁时长（秒）",
			Description:        "仅在超时处理方式为封禁时生效；0 表示永久封禁",
			Type:               ConfigValueInteger,
			DefaultValue:       "0",
			Editable:           true,
			Validate:           validateIntRange(0, 31536000),
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "telegram_group_verify_skip_premium",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "Premium 用户免验证",
			Description:        "开启后 Telegram Premium 用户入群直接放行并发送欢迎语",
			Type:               ConfigValueBoolean,
			DefaultValue:       "false",
			Editable:           true,
			Validate:           validateBoolean,
			Normalize:          normalizeBoolean,
		},
		{
			Key:          "email_verification",
			Group:        ConfigGroupBusiness,
			GroupLabel:   "基础业务",
			Label:        "邮箱验证",
			Description:  "控制注册时是否要求邮箱验证码；实际生效还依赖 SMTP 配置完整",
			Type:         ConfigValueBoolean,
			DefaultValue: "false",
			Editable:     true,
			Validate:     validateBoolean,
			Normalize:    normalizeBoolean,
		},
		{
			Key:            "registration_allowed_email_domains",
			Group:          ConfigGroupBusiness,
			GroupLabel:     "基础业务",
			Label:          "注册邮箱域名白名单",
			Description:    "每行一个允许注册的邮箱域名（精确匹配，不做后缀匹配）；留空表示不限制",
			Type:           ConfigValueString,
			DefaultValue:   "",
			Placeholder:    "gmail.com\noutlook.com",
			Editable:       true,
			Multiline:      true,
			AllowEmpty:     true,
			EmptyValueMode: ConfigEmptyValueDisable,
			EmptyValueHint: "保存为空值后将不再限制注册邮箱域名。",
			Validate:       validateRegistrationEmailDomains,
			Normalize:      normalizeRegistrationEmailDomains,
		},
		{
			Key:                "turnstile_login_enabled",
			DisableEnvFallback: true,
			Group:              ConfigGroupBusiness,
			GroupLabel:         "基础业务",
			Label:              "登录 Turnstile 校验开关",
			Description:        "控制登录流程是否启用 Turnstile 人机校验（启用前需配置 Site Key 与 TURNSTILE_SECRET_KEY）",
			Type:               ConfigValueBoolean,
			DefaultValue:       "false",
			Editable:           true,
			Validate:           validateBoolean,
			Normalize:          normalizeBoolean,
		},
		{
			Key:                "turnstile_site_key",
			DisableEnvFallback: true,
			Group:              ConfigGroupBusiness,
			GroupLabel:         "基础业务",
			Label:              "Turnstile Site Key",
			Description:        "登录页渲染 Turnstile 组件使用的公开 Site Key",
			Type:               ConfigValueString,
			DefaultValue:       "",
			Placeholder:        "0x4AAAA...",
			Editable:           true,
			AllowEmpty:         true,
			EmptyValueMode:     ConfigEmptyValueDisable,
			EmptyValueHint:     "保存为空值后登录页将无法渲染 Turnstile，启用登录校验前请先配置。",
			Validate:           validateTurnstileSiteKeyAllowEmpty,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "turnstile_expected_hostname",
			DisableEnvFallback: true,
			Group:              ConfigGroupBusiness,
			GroupLabel:         "基础业务",
			Label:              "Turnstile 预期主机名",
			Description:        "可选。设置后会要求 Turnstile 校验结果中的 hostname 与该值一致。",
			Type:               ConfigValueString,
			DefaultValue:       "",
			Placeholder:        "ember.example.com",
			Editable:           true,
			AllowEmpty:         true,
			EmptyValueMode:     ConfigEmptyValueDisable,
			EmptyValueHint:     "保存为空值后不校验 hostname。",
			Validate:           validateHostnameAllowEmpty,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key: submissionEnabledKey, DisableEnvFallback: true,
			Group: ConfigGroupBusiness, GroupLabel: "基础业务", Label: "开放资源投稿与隐藏库兑换",
			Description: "关闭后暂停新投稿、兑换和续期，保留已有投稿审核及隐藏库授权和到期回收",
			Type:        ConfigValueBoolean, DefaultValue: "true", Editable: true, Validate: validateBoolean, Normalize: normalizeBoolean,
		},
		{
			Key: submissionDailyLimitKey, DisableEnvFallback: true,
			Group: ConfigGroupBusiness, GroupLabel: "基础业务", Label: "每日投稿上限",
			Description: "每人每个业务日可提交的数量，网页与 Telegram 共用",
			Type:        ConfigValueInteger, DefaultValue: "5", Editable: true, MinValue: intPtr(1), MaxValue: intPtr(50), Validate: validateIntRange(1, 50),
		},
		{
			Key: submissionPointsKey, DisableEnvFallback: true,
			Group: ConfigGroupBusiness, GroupLabel: "基础业务", Label: "投稿基础积分",
			Description: "受理时确定每条投稿的基础分，修改只影响新投稿",
			Type:        ConfigValueInteger, DefaultValue: "10", Editable: true, MinValue: intPtr(1), MaxValue: intPtr(10000), Validate: validateIntRange(1, 10000),
		},
		{
			Key: submissionBonusLimitKey, DisableEnvFallback: true,
			Group: ConfigGroupBusiness, GroupLabel: "基础业务", Label: "投稿额外奖励上限",
			Description: "确认入库时每条投稿可追加的最高积分，设为 0 时只发基础分",
			Type:        ConfigValueInteger, DefaultValue: "100", Editable: true, MinValue: intPtr(0), MaxValue: intPtr(10000), Validate: validateIntRange(0, 10000),
		},
		{
			Key: submissionDirKey, DisableEnvFallback: true,
			Group: ConfigGroupBusiness, GroupLabel: "基础业务", Label: "115 投稿接收目录",
			Description: "填写源账号下已有的绝对目录，须与整理工具监听目录一致",
			Type:        ConfigValueString, DefaultValue: "/最近接收", Editable: true, Validate: validateSubmissionDir,
		},
		{
			Key: hiddenLibraryDurationKey, DisableEnvFallback: true,
			Group: ConfigGroupBusiness, GroupLabel: "基础业务", Label: "隐藏库兑换有效天数",
			Description: "每次兑换或续期增加的天数，修改不影响已生效的授权",
			Type:        ConfigValueInteger, DefaultValue: "30", Editable: true, MinValue: intPtr(1), MaxValue: intPtr(365), Validate: validateIntRange(1, 365),
		},
		{
			Key: hiddenLibraryRemindKey, DisableEnvFallback: true,
			Group: ConfigGroupBusiness, GroupLabel: "基础业务", Label: "隐藏库到期提前提醒天数",
			Description: "设为 0 关闭临期提醒，不影响到期回收",
			Type:        ConfigValueInteger, DefaultValue: "3", Editable: true, MinValue: intPtr(0), MaxValue: intPtr(15), Validate: validateIntRange(0, 15),
		},
		{
			Key:            "stripe_allowed_payment_methods",
			Group:          ConfigGroupPayment,
			GroupLabel:     "支付",
			Label:          "Stripe 支付方式",
			Description:    "非空时仅允许选中的支付方式",
			Type:           ConfigValueJSONList,
			DefaultValue:   "",
			Editable:       true,
			AllowEmpty:     true,
			EmptyValueMode: ConfigEmptyValueInherit,
			EmptyValueHint: "保存为空值后将跟随 Stripe Dashboard 中启用的支付方式。",
			Options: []ConfigOption{
				{Label: "信用卡", Value: "card"},
				{Label: "支付宝", Value: "alipay"},
				{Label: "微信支付", Value: "wechat_pay"},
			},
			Validate: func(value string) error {
				_, err := NormalizeStripeAllowedPaymentMethods(value)
				return err
			},
			Normalize: normalizeStripePaymentMethods,
		},
		{
			Key:                "EMBY_URL",
			EnvKey:             "EMBY_URL",
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "Emby 服务地址",
			Description:        "后端访问 Emby API 的基础地址",
			Type:               ConfigValueURL,
			Editable:           true,
			Placeholder:        "https://your-emby-server.com",
			Validate:           validateURL,
			Normalize:          normalizeTrimmedURL,
		},
		{
			Key:                "EMBY_API_KEY",
			EnvKey:             "EMBY_API_KEY",
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "Emby API Key",
			Description:        "用于访问 Emby API 的鉴权密钥",
			Type:               ConfigValueSecret,
			Editable:           true,
			Sensitive:          true,
			Validate:           validateNonEmpty("Emby API Key 不能为空"),
		},
		{
			Key:            "NEXT_PUBLIC_EMBY_URL",
			Group:          ConfigGroupMedia,
			GroupLabel:     "媒体集成",
			Label:          "前端 Emby 地址",
			Description:    "用户在控制台看到并跳转到 Emby 时使用的前端地址；沿用历史键名，不再作为环境变量使用",
			Type:           ConfigValueURL,
			Editable:       true,
			Placeholder:    "https://your-public-emby.com",
			AllowEmpty:     true,
			EmptyValueMode: ConfigEmptyValueFallback,
			EmptyValueHint: "保存为空值后将回退到 Emby 服务地址。",
			Normalize:      normalizeTrimmedURLAllowEmpty,
		},
		{
			Key:                PlaybackGatewayURLKey,
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "Playback Gateway 地址",
			Description:        "用户在概览页看到的 Gateway 入口地址；配置后主推 Gateway 入口，留空时仅展示默认 Emby 入口",
			Type:               ConfigValueURL,
			Editable:           true,
			Placeholder:        "https://gateway.your-emby.com",
			AllowEmpty:         true,
			EmptyValueMode:     ConfigEmptyValueDisable,
			EmptyValueHint:     "留空后概览页仅展示默认 Emby 入口。",
			Normalize:          normalizeTrimmedURLAllowEmpty,
		},
		{
			Key:                PlaybackGatewayWebEnabledKey,
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "Gateway Emby 网页访问",
			Description:        "控制是否允许通过 Playback Gateway 打开 Emby 网页端；不影响 Infuse 等客户端 API 和播放请求",
			Type:               ConfigValueBoolean,
			DefaultValue:       "true",
			Editable:           true,
			Validate:           validateBoolean,
			Normalize:          normalizeBoolean,
		},
		{
			Key:                P115TransferTriggerModeKey,
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "115 首次转存策略",
			Description:        "兼容模式下，视频预读也可能触发转存",
			Type:               ConfigValueEnum,
			DefaultValue:       TransferTriggerModeStrict,
			Editable:           true,
			Options: []ConfigOption{
				{Label: "严格模式", Value: TransferTriggerModeStrict},
				{Label: "兼容模式", Value: TransferTriggerModeCompatible},
			},
			Validate:  validateEnum(TransferTriggerModeStrict, TransferTriggerModeCompatible),
			Normalize: normalizeP115TransferTriggerMode,
		},
		{
			Key: "P115_COMPAT_USER_HOURLY_LIMIT", DisableEnvFallback: true,
			Group: ConfigGroupMedia, GroupLabel: "媒体集成", Label: "兼容转存每用户小时上限",
			Description: "缺少明确起播或匹配播放事件的兼容转存子限额，仍受套餐总配额约束",
			Type:        ConfigValueInteger, DefaultValue: "1", Editable: true, MinValue: intPtr(1), MaxValue: intPtr(100), Validate: validateIntRange(1, 100),
		},
		{
			Key: "P115_COMPAT_USER_DAILY_LIMIT", DisableEnvFallback: true,
			Group: ConfigGroupMedia, GroupLabel: "媒体集成", Label: "兼容转存每用户每日上限",
			Type: ConfigValueInteger, DefaultValue: "3", Editable: true, MinValue: intPtr(1), MaxValue: intPtr(1000), Validate: validateIntRange(1, 1000),
		},
		{
			Key: "P115_COMPAT_ACCOUNT_HOURLY_LIMIT", DisableEnvFallback: true,
			Group: ConfigGroupMedia, GroupLabel: "媒体集成", Label: "兼容转存每播放账号小时上限",
			Type: ConfigValueInteger, DefaultValue: "10", Editable: true, MinValue: intPtr(1), MaxValue: intPtr(100), Validate: validateIntRange(1, 100),
		},
		{
			Key: "P115_COMPAT_ACCOUNT_DAILY_LIMIT", DisableEnvFallback: true,
			Group: ConfigGroupMedia, GroupLabel: "媒体集成", Label: "兼容转存每播放账号每日上限",
			Type: ConfigValueInteger, DefaultValue: "30", Editable: true, MinValue: intPtr(1), MaxValue: intPtr(1000), Validate: validateIntRange(1, 1000),
		},
		{
			Key:                P115ProxyURLKey,
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "115 出口代理地址",
			Description:        "仅作用于 115 接口与直链连接池，不影响 Emby 转发；支持 http/https/socks5/socks5h，留空则直连",
			Placeholder:        "例如 http://127.0.0.1:7890 或 socks5h://127.0.0.1:1080",
			Type:               ConfigValueSecret,
			AllowEmpty:         true,
			EmptyValueHint:     "当前未配置代理，115 请求直连",
			Editable:           true,
			Sensitive:          true,
			Normalize:          normalizeP115ProxyURL,
		},
		{
			Key:                "TMDB_API_KEY",
			EnvKey:             "TMDB_API_KEY",
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "TMDB API Key",
			Description:        "用于 TMDB 搜索和追剧日历的接口密钥",
			Type:               ConfigValueSecret,
			Editable:           true,
			Sensitive:          true,
			Validate:           validateNonEmpty("TMDB API Key 不能为空"),
		},
		{
			Key:                "MOVIEPILOT_URL",
			EnvKey:             "MOVIEPILOT_URL",
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "MoviePilot 地址",
			Description:        "管理员审批订阅后调用的 MoviePilot API 地址",
			Type:               ConfigValueURL,
			Editable:           true,
			Placeholder:        "http://your-moviepilot-server:3001",
			Validate:           validateURL,
			Normalize:          normalizeTrimmedURL,
		},
		{
			Key:                "MOVIEPILOT_API_KEY",
			EnvKey:             "MOVIEPILOT_API_KEY",
			DisableEnvFallback: true,
			Group:              ConfigGroupMedia,
			GroupLabel:         "媒体集成",
			Label:              "MoviePilot API Key",
			Description:        "用于调用 MoviePilot API 的 X-API-KEY",
			Type:               ConfigValueSecret,
			Editable:           true,
			Sensitive:          true,
			Validate:           validateNonEmpty("MoviePilot API Key 不能为空"),
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "SMTP_HOST",
			EnvKey:             "SMTP_HOST",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "SMTP 主机",
			Description:        "邮件服务器主机地址",
			Type:               ConfigValueString,
			Editable:           true,
			Placeholder:        "smtp.example.com",
			Validate:           validateNonEmpty("SMTP 主机不能为空"),
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "SMTP_PORT",
			EnvKey:             "SMTP_PORT",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "SMTP 端口",
			Description:        "邮件服务器端口，默认 587",
			Type:               ConfigValueInteger,
			DefaultValue:       "587",
			Editable:           true,
			MinValue:           intPtr(1),
			MaxValue:           intPtr(65535),
			Validate:           validateIntRange(1, 65535),
		},
		{
			Key:                "SMTP_USERNAME",
			EnvKey:             "SMTP_USERNAME",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "SMTP 用户名",
			Description:        "邮件服务器登录用户名",
			Type:               ConfigValueString,
			Editable:           true,
			Sensitive:          true,
			Validate:           validateNonEmpty("SMTP 用户名不能为空"),
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "SMTP_PASSWORD",
			EnvKey:             "SMTP_PASSWORD",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "SMTP 密码",
			Description:        "邮件服务器登录密码",
			Type:               ConfigValueSecret,
			Editable:           true,
			Sensitive:          true,
			Validate:           validateNonEmpty("SMTP 密码不能为空"),
		},
		{
			Key:                "SMTP_FROM",
			EnvKey:             "SMTP_FROM",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "发件人",
			Description:        "支持显示名的发件人地址",
			Type:               ConfigValueString,
			Editable:           true,
			Placeholder:        "Ember <no-reply@example.com>",
			AllowEmpty:         true,
			EmptyValueMode:     ConfigEmptyValueFallback,
			EmptyValueHint:     "保存为空值后将回退到 SMTP 用户名。",
			Validate:           validateMailAddressAllowEmpty,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "EMAIL_CODE_EXPIRY_MINUTES",
			EnvKey:             "EMAIL_CODE_EXPIRY_MINUTES",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "验证码有效期",
			Description:        "邮箱验证码有效时间，单位分钟",
			Type:               ConfigValueInteger,
			DefaultValue:       "10",
			Editable:           true,
			MinValue:           intPtr(1),
			MaxValue:           intPtr(1440),
			Validate:           validateIntRange(1, 1440),
		},
		{
			Key:                "EMAIL_CODE_DAILY_LIMIT",
			EnvKey:             "EMAIL_CODE_DAILY_LIMIT",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "单邮箱日发送上限",
			Description:        "同一邮箱 24 小时内最多发送验证码次数",
			Type:               ConfigValueInteger,
			DefaultValue:       "5",
			Editable:           true,
			MinValue:           intPtr(1),
			MaxValue:           intPtr(1000),
			Validate:           validateIntRange(1, 1000),
		},
		{
			Key:                "EMAIL_CODE_IP_DAILY_LIMIT",
			EnvKey:             "EMAIL_CODE_IP_DAILY_LIMIT",
			DisableEnvFallback: true,
			Group:              ConfigGroupEmail,
			GroupLabel:         "邮件服务",
			Label:              "单 IP 日发送上限",
			Description:        "同一 IP 24 小时内最多发送验证码次数",
			Type:               ConfigValueInteger,
			DefaultValue:       "15",
			Editable:           true,
			MinValue:           intPtr(1),
			MaxValue:           intPtr(5000),
			Validate:           validateIntRange(1, 5000),
		},
		{
			Key:                "BOT_NOTIFY_URL",
			EnvKey:             "BOT_NOTIFY_URL",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "Bot 通知地址",
			Description:        "API fire-and-forget 推送到 Bot 的地址",
			Type:               ConfigValueURL,
			Editable:           true,
			RestartRequired:    true,
			AllowEmpty:         true,
			EmptyValueMode:     ConfigEmptyValueDisable,
			EmptyValueHint:     "保存为空值并重启 API 后，将关闭 API 到 Bot 的 fire-and-forget 推送。",
			Placeholder:        "http://localhost:8000",
			Validate: func(value string) error {
				if strings.TrimSpace(value) == "" {
					return nil
				}
				return validateURL(value)
			},
			Normalize: normalizeTrimmedURLAllowEmpty,
		},
		{
			Key:                "CRON_ENABLED",
			EnvKey:             "CRON_ENABLED",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "Cron 总开关",
			Description:        "API 内置 cron 总开关，关闭时排行榜定时生成也停用",
			Type:               ConfigValueBoolean,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "true",
			Validate:           validateBoolean,
			Normalize:          normalizeBoolean,
		},
		{
			Key:                "CRON_SCHEDULE",
			EnvKey:             "CRON_SCHEDULE",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "过期检查计划",
			Description:        "用户过期检查的 cron 表达式",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "0 2 * * *",
			Validate:           validateCronExpression,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "WATCH_RETENTION_SCHEDULE",
			EnvKey:             "WATCH_RETENTION_SCHEDULE",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "观看保号检查计划",
			Description:        "观看保号考核 cron 表达式，按全局业务时区执行",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "0 2 * * *",
			Validate:           validateWatchRetentionCron,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "CRON_TIMEZONE",
			EnvKey:             "CRON_TIMEZONE",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "全局业务时区",
			Description:        "统一用于调度、日期边界、排行榜、播放记录和用户可见时间的 IANA 时区",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       defaultCronTimezone,
			Validate:           validateTimezone,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "RANKING_CRON_ENABLED",
			EnvKey:             "RANKING_CRON_ENABLED",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "排行榜 cron 开关",
			Description:        "需同时开启 Cron 总开关，生成快照后按通知配置推送",
			Type:               ConfigValueBoolean,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "false",
			Validate:           validateBoolean,
			Normalize:          normalizeBoolean,
		},
		{
			Key:                "RANKING_DAILY_SCHEDULE",
			EnvKey:             "RANKING_DAILY_SCHEDULE",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "日榜计划",
			Description:        "按全局业务时区执行，默认每天 20:00，统计当天执行时已有数据",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "0 20 * * *",
			Validate:           validateCronExpression,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "RANKING_WEEKLY_SCHEDULE",
			EnvKey:             "RANKING_WEEKLY_SCHEDULE",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "周榜计划",
			Description:        "按全局业务时区执行，默认周日 20:30，统计本周执行时已有数据",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "30 20 * * 0",
			Validate:           validateCronExpression,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "TV_CALENDAR_STARTUP_SYNC_ENABLED",
			EnvKey:             "TV_CALENDAR_STARTUP_SYNC_ENABLED",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "追剧日历启动补偿同步开关",
			Description:        "控制 API 启动后是否自动执行一次追剧日历补偿同步",
			Type:               ConfigValueBoolean,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "true",
			Validate:           validateBoolean,
			Normalize:          normalizeBoolean,
		},
		{
			Key:                "TV_CALENDAR_SYNC_SCHEDULE",
			EnvKey:             "TV_CALENDAR_SYNC_SCHEDULE",
			DisableEnvFallback: true,
			Group:              ConfigGroupSchedule,
			GroupLabel:         "任务调度",
			Label:              "追剧日历同步计划",
			Description:        "追剧日历自动同步的 cron 表达式",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    true,
			DefaultValue:       "0 */12 * * *",
			Validate:           validateCronExpression,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:                "STRIPE_SECRET_KEY",
			EnvKey:             "STRIPE_SECRET_KEY",
			DisableEnvFallback: true,
			Group:              ConfigGroupPayment,
			GroupLabel:         "支付",
			Label:              "Stripe Secret Key",
			Description:        "Stripe 服务端密钥",
			Type:               ConfigValueSecret,
			Editable:           true,
			Sensitive:          true,
			Validate:           validateNonEmpty("Stripe Secret Key 不能为空"),
		},
		{
			Key:               "STRIPE_WEBHOOK_SECRET",
			EnvKey:            "STRIPE_WEBHOOK_SECRET",
			Group:             ConfigGroupPayment,
			GroupLabel:        "支付",
			Label:             "Stripe Webhook Secret",
			Description:       "Stripe Webhook 签名密钥",
			Type:              ConfigValueSecret,
			Editable:          false,
			Sensitive:         true,
			RestartRequired:   true,
			ReadOnlyHint:      "该密钥用于校验 Stripe 回调签名，只能通过部署环境注入，避免后台误改后导致回调验签失效。",
			MissingValueHint:  "未设置时 Stripe Webhook 回调无法完成签名校验，支付状态同步会失败。",
			MissingValueLevel: ConfigRiskCritical,
		},
		{
			Key:                "STRIPE_SUCCESS_URL",
			EnvKey:             "STRIPE_SUCCESS_URL",
			DisableEnvFallback: true,
			Group:              ConfigGroupPayment,
			GroupLabel:         "支付",
			Label:              "支付成功跳转地址",
			Description:        "Stripe Checkout 支付成功后的跳转地址",
			Type:               ConfigValueURL,
			Editable:           true,
			Validate:           validateURL,
			Normalize:          normalizeTrimmedURL,
		},
		{
			Key:                "STRIPE_CANCEL_URL",
			EnvKey:             "STRIPE_CANCEL_URL",
			DisableEnvFallback: true,
			Group:              ConfigGroupPayment,
			GroupLabel:         "支付",
			Label:              "支付取消跳转地址",
			Description:        "Stripe Checkout 支付取消后的跳转地址",
			Type:               ConfigValueURL,
			Editable:           true,
			Validate:           validateURL,
			Normalize:          normalizeTrimmedURL,
		},
		{
			Key:                LogLevelKey,
			DisableEnvFallback: true,
			Group:              ConfigGroupDeployment,
			GroupLabel:         "部署与密钥",
			Label:              "API / Gateway 日志级别",
			Description:        "控制 API 与 Playback Gateway 的应用日志详细程度；Gateway 最多 60 秒同步，不影响 Python Bot、Nginx 和数据库原生日志",
			Type:               ConfigValueEnum,
			DefaultValue:       "info",
			Editable:           true,
			Options: []ConfigOption{
				{Label: "信息", Value: "info"},
				{Label: "调试", Value: "debug"},
			},
			Validate:  validateEnum("info", "debug"),
			Normalize: normalizeLogLevel,
		},
		{
			Key:             "DATABASE_URL",
			EnvKey:          "DATABASE_URL",
			Group:           ConfigGroupDeployment,
			GroupLabel:      "部署与密钥",
			Label:           "数据库连接串",
			Description:     "部署期数据库连接配置",
			Type:            ConfigValueSecret,
			Editable:        false,
			Sensitive:       true,
			RestartRequired: true,
		},
		{
			Key:             "JWT_SECRET",
			EnvKey:          "JWT_SECRET",
			Group:           ConfigGroupDeployment,
			GroupLabel:      "部署与密钥",
			Label:           "JWT 密钥",
			Description:     "JWT 签名密钥",
			Type:            ConfigValueSecret,
			Editable:        false,
			Sensitive:       true,
			RestartRequired: true,
		},
		{
			Key:             "INTERNAL_API_SECRET",
			EnvKey:          "INTERNAL_API_SECRET",
			Group:           ConfigGroupDeployment,
			GroupLabel:      "部署与密钥",
			Label:           "内部服务密钥",
			Description:     "API 与 Bot 内部通信鉴权密钥",
			Type:            ConfigValueSecret,
			Editable:        false,
			Sensitive:       true,
			RestartRequired: true,
		},
		{
			Key:                "external_api_key_hash",
			DisableEnvFallback: true,
			Group:              ConfigGroupDeployment,
			GroupLabel:         "部署与密钥",
			Label:              "Admin API Key",
			Description:        "外部自动化调用管理员接口使用的 API Key hash",
			Type:               ConfigValueSecret,
			Editable:           false,
			Sensitive:          true,
			AllowEmpty:         true,
			EmptyValueMode:     ConfigEmptyValueDisable,
			EmptyValueHint:     "未配置时外部 Admin API Key 调用不可用。",
			ReadOnlyHint:       "该项由专用生成和禁用接口管理，后台不会展示明文或允许手填 hash。",
			MissingValueLevel:  ConfigRiskNone,
			RestartRequired:    false,
		},
		{
			Key:             "ADMIN_USERNAME",
			EnvKey:          "ADMIN_USERNAME",
			Group:           ConfigGroupDeployment,
			GroupLabel:      "部署与密钥",
			Label:           "默认管理员用户名",
			Description:     "仅首次部署时用于初始化管理员账号",
			Type:            ConfigValueString,
			Editable:        false,
			RestartRequired: true,
		},
		{
			Key:             "ADMIN_PASSWORD",
			EnvKey:          "ADMIN_PASSWORD",
			Group:           ConfigGroupDeployment,
			GroupLabel:      "部署与密钥",
			Label:           "默认管理员密码",
			Description:     "仅首次部署时用于初始化管理员账号",
			Type:            ConfigValueSecret,
			Editable:        false,
			Sensitive:       true,
			RestartRequired: true,
		},
		{
			Key:               "TELEGRAM_BOT_TOKEN",
			EnvKey:            "TELEGRAM_BOT_TOKEN",
			Group:             ConfigGroupDeployment,
			GroupLabel:        "部署与密钥",
			Label:             "Telegram Bot Token",
			Description:       "Telegram Bot 令牌",
			Type:              ConfigValueSecret,
			Editable:          false,
			Sensitive:         true,
			RestartRequired:   true,
			ReadOnlyHint:      "Bot 启动时必须从部署环境读取该令牌；修改后需要重启 Bot，不应在后台在线编辑。",
			MissingValueHint:  "未设置时 Telegram Bot 无法启动，也无法接收或发送通知。",
			MissingValueLevel: ConfigRiskCritical,
		},
		{
			Key:               "TELEGRAM_UPDATE_MODE",
			EnvKey:            "TELEGRAM_UPDATE_MODE",
			Group:             ConfigGroupDeployment,
			GroupLabel:        "部署与密钥",
			Label:             "Telegram 更新模式",
			Description:       "控制 Bot 通过 webhook 还是 polling 接收 Telegram 更新",
			Type:              ConfigValueEnum,
			Editable:          false,
			RestartRequired:   true,
			DefaultValue:      defaultTelegramUpdateMode,
			ReadOnlyHint:      "该项决定 Bot 的 Telegram 接入方式，只能通过部署环境管理；切换后需要重启 Bot。",
			MissingValueLevel: ConfigRiskNone,
			Options: []ConfigOption{
				{Label: "Webhook", Value: "webhook"},
				{Label: "Polling", Value: "polling"},
			},
			Validate: validateEnum("webhook", "polling"),
		},
		{
			Key:                "TELEGRAM_ADMIN_CHAT_ID",
			EnvKey:             "TELEGRAM_ADMIN_CHAT_ID",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "Telegram 管理员 Chat ID",
			Description:        "Bot 发送管理员通知时使用的对象",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    false,
			Validate:           validateTelegramPositiveChatID,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:             "telegram_approval_admin_ids",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram 审批人员 ID",
			Description:     "接收并操作订阅审批私聊消息的 Telegram user_id 列表，多个 ID 用英文逗号分隔；为空时回退 Telegram 管理员 Chat ID",
			Type:            ConfigValueString,
			DefaultValue:    "",
			Placeholder:     "123456789,987654321",
			Editable:        true,
			RestartRequired: false,
			AllowEmpty:      true,
			EmptyValueMode:  ConfigEmptyValueFallback,
			EmptyValueHint:  "保存为空值后订阅审批通知将回退发送给 Telegram 管理员 Chat ID。",
			Validate:        validateTelegramApprovalAdminIDs,
			Normalize:       normalizeTelegramApprovalAdminIDs,
		},
		{
			Key:                "TELEGRAM_GROUP_CHAT_ID",
			EnvKey:             "TELEGRAM_GROUP_CHAT_ID",
			DisableEnvFallback: true,
			Group:              ConfigGroupNotification,
			GroupLabel:         "通知与 Bot",
			Label:              "Telegram 群组 Chat ID",
			Description:        "排行榜等群推送使用的目标群组",
			Type:               ConfigValueString,
			Editable:           true,
			RestartRequired:    false,
			AllowEmpty:         true,
			EmptyValueMode:     ConfigEmptyValueFallback,
			EmptyValueHint:     "保存为空值后排行榜通知将回退到管理员 Chat ID。",
			Placeholder:        "-1001234567890",
			Validate:           validateTelegramSignedChatIDAllowEmpty,
			Normalize:          normalizeTrimmedString,
		},
		{
			Key:             "TELEGRAM_BOT_USERNAME",
			EnvKey:          "TELEGRAM_BOT_USERNAME",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram Bot 用户名",
			Description:     "用于生成 Web 端一键绑定跳转链接与 Telegram 一键登录（不含 @），留空时仅展示手动 /bind 验证码并隐藏 Telegram 登录",
			Type:            ConfigValueString,
			DefaultValue:    "",
			Placeholder:     "my_ember_bot",
			Editable:        true,
			RestartRequired: false,
			AllowEmpty:      true,
			Validate:        validateTelegramBotUsernameAllowEmpty,
			Normalize:       normalizeTelegramBotUsername,
		},
		{
			Key:             "TELEGRAM_LOGIN_ENABLED",
			EnvKey:          "TELEGRAM_LOGIN_ENABLED",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram 一键登录开关",
			Description:     "控制 Web 登录页是否启用 Telegram Login Widget 一键登录（启用前需配置 TELEGRAM_BOT_USERNAME、TELEGRAM_BOT_TOKEN，并在 @BotFather 执行 /setdomain 绑定站点 HTTPS 域名）",
			Type:            ConfigValueBoolean,
			DefaultValue:    "false",
			Editable:        true,
			RestartRequired: false,
			Validate:        validateBoolean,
			Normalize:       normalizeBoolean,
		},
		{
			Key:             "TELEGRAM_MINI_APP_ENABLED",
			EnvKey:          "TELEGRAM_MINI_APP_ENABLED",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram Mini App 开关",
			Description:     "启用后在 Bot 主菜单、提醒卡片与左下角菜单按钮挂载小程序入口，并开放 WebApp 免密登录与顺手绑定（关闭时自动恢复左下角 / 命令按钮）",
			Type:            ConfigValueBoolean,
			DefaultValue:    "false",
			Editable:        true,
			RestartRequired: false,
			Validate:        validateBoolean,
			Normalize:       normalizeBoolean,
		},
		{
			Key:             "TELEGRAM_MINI_APP_URL",
			EnvKey:          "TELEGRAM_MINI_APP_URL",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram Mini App 地址",
			Description:     "Ember Web 公开 HTTPS 根地址（如 https://ember.example.com），用于 Bot 生成小程序入口与续费直达按钮",
			Type:            ConfigValueString,
			DefaultValue:    "",
			Placeholder:     "https://ember.example.com",
			Editable:        true,
			RestartRequired: false,
			AllowEmpty:      true,
			Validate:        validateTelegramMiniAppURLAllowEmpty,
			Normalize:       normalizeTelegramMiniAppURL,
		},
		{
			Key:             "TELEGRAM_EXPIRY_REMINDER_ENABLED",
			EnvKey:          "TELEGRAM_EXPIRY_REMINDER_ENABLED",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram 到期预警开关",
			Description:     "控制是否向已绑定 Telegram 的用户发送限时权益到期前私聊提醒（默认关闭）",
			Type:            ConfigValueBoolean,
			DefaultValue:    "false",
			Editable:        true,
			RestartRequired: false,
			Validate:        validateBoolean,
			Normalize:       normalizeBoolean,
		},
		{
			Key:             "TELEGRAM_EXPIRY_REMINDER_DAYS",
			EnvKey:          "TELEGRAM_EXPIRY_REMINDER_DAYS",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram 到期预警提前天数",
			Description:     "逗号分隔的正整数（1..365），例如 3,1 表示到期前 3 天和 1 天各提醒一次",
			Type:            ConfigValueString,
			DefaultValue:    "3,1",
			Placeholder:     "3,1",
			Editable:        true,
			RestartRequired: false,
			Validate:        validateTelegramExpiryReminderDays,
			Normalize:       normalizeTelegramExpiryReminderDays,
		},
		{
			Key:             "TELEGRAM_RETENTION_REMINDER_ENABLED",
			EnvKey:          "TELEGRAM_RETENTION_REMINDER_ENABLED",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram 保号临检提醒开关",
			Description:     "控制是否在保号考核临近且尚未达标时向已绑定 Telegram 的用户发送私聊提醒（默认关闭）",
			Type:            ConfigValueBoolean,
			DefaultValue:    "false",
			Editable:        true,
			RestartRequired: false,
			Validate:        validateBoolean,
			Normalize:       normalizeBoolean,
		},
		{
			Key:             "TELEGRAM_RETENTION_REMINDER_LEAD_DAYS",
			EnvKey:          "TELEGRAM_RETENTION_REMINDER_LEAD_DAYS",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram 保号临检提前天数",
			Description:     "距离首次或下次保号检查前 N 天（1..30）触发未达标私聊提醒",
			Type:            ConfigValueInteger,
			DefaultValue:    "3",
			MinValue:        intPtr(1),
			MaxValue:        intPtr(30),
			Editable:        true,
			RestartRequired: false,
			Validate:        validateIntRange(1, 30),
		},
		{
			Key:             "TELEGRAM_REMINDER_SCHEDULE",
			EnvKey:          "TELEGRAM_REMINDER_SCHEDULE",
			Group:           ConfigGroupNotification,
			GroupLabel:      "通知与 Bot",
			Label:           "Telegram 主动预警计划",
			Description:     "到期预警与保号临检私聊提醒的 cron 表达式（按 CRON_TIMEZONE 执行，默认每天 19:30，修改后需重启 API）",
			Type:            ConfigValueString,
			DefaultValue:    "30 19 * * *",
			Placeholder:     "30 19 * * *",
			Editable:        true,
			RestartRequired: true,
			Validate:        validateCronExpression,
			Normalize:       normalizeTrimmedString,
		},
		{
			Key:               "TELEGRAM_WEBHOOK_SECRET",
			EnvKey:            "TELEGRAM_WEBHOOK_SECRET",
			Group:             ConfigGroupDeployment,
			GroupLabel:        "部署与密钥",
			Label:             "Telegram Webhook Secret",
			Description:       "Telegram Webhook 校验密钥",
			Type:              ConfigValueSecret,
			Editable:          false,
			Sensitive:         true,
			RestartRequired:   true,
			ReadOnlyHint:      "该密钥必须与 Telegram 注册的 Webhook 配置保持一致，只能通过部署环境管理。",
			MissingValueHint:  "未设置时 Telegram Webhook 请求无法做额外校验，Bot Webhook 安全边界不完整。",
			MissingValueLevel: ConfigRiskCritical,
		},
		{
			Key:               "WEBHOOK_URL",
			EnvKey:            "WEBHOOK_URL",
			Group:             ConfigGroupDeployment,
			GroupLabel:        "部署与密钥",
			Label:             "Webhook URL",
			Description:       "Telegram Webhook 公网地址",
			Type:              ConfigValueSecret,
			Editable:          false,
			Sensitive:         true,
			RestartRequired:   true,
			ReadOnlyHint:      "Webhook 公网地址取决于部署拓扑和反向代理，只能在部署环境维护，修改后需要重新注册 Telegram Webhook。",
			MissingValueHint:  "未设置时 Telegram Webhook 模式无法正常接入公网请求。",
			MissingValueLevel: ConfigRiskCritical,
		},
		{
			Key:             "PORT",
			EnvKey:          "PORT",
			Group:           ConfigGroupDeployment,
			GroupLabel:      "部署与密钥",
			Label:           "API 端口",
			Description:     "API 服务监听端口",
			Type:            ConfigValueInteger,
			Editable:        false,
			RestartRequired: true,
			DefaultValue:    "8080",
			MinValue:        intPtr(1),
			MaxValue:        intPtr(65535),
		},
	}
}

var configDefinitionMap = buildConfigDefinitionMap()

func buildConfigDefinitionMap() map[string]ConfigDefinition {
	definitions := getConfigDefinitions()
	result := make(map[string]ConfigDefinition, len(definitions))
	for _, def := range definitions {
		result[def.Key] = def
	}
	return result
}

func getConfigDefinitionMap() map[string]ConfigDefinition {
	return configDefinitionMap
}

func validateEnum(allowed ...string) func(string) error {
	return func(value string) error {
		if !slices.Contains(allowed, value) {
			return fmt.Errorf("无效的值，必须为 %s", strings.Join(allowed, " / "))
		}
		return nil
	}
}

func validateBoolean(value string) error {
	if value != "true" && value != "false" {
		return errors.New("无效的布尔值，必须为 true 或 false")
	}
	return nil
}

func normalizeBoolean(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if err := validateBoolean(normalized); err != nil {
		return "", err
	}
	return normalized, nil
}

func validateIntRange(min int, max int) func(string) error {
	return func(value string) error {
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return errors.New("请输入有效的整数")
		}
		if n < min || n > max {
			return fmt.Errorf("数值必须在 %d 到 %d 之间", min, max)
		}
		return nil
	}
}

func validateNonEmpty(message string) func(string) error {
	return func(value string) error {
		if strings.TrimSpace(value) == "" {
			return errors.New(message)
		}
		return nil
	}
}

func validateURL(value string) error {
	parsed, err := neturl.ParseRequestURI(strings.TrimSpace(value))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return errors.New("请输入有效的 URL")
	}
	return nil
}

func normalizeTrimmedURL(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	trimmed = strings.TrimRight(trimmed, "/")
	if err := validateURL(trimmed); err != nil {
		return "", err
	}
	return trimmed, nil
}

func normalizeTrimmedURLAllowEmpty(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	return normalizeTrimmedURL(trimmed)
}

func normalizeTrimmedString(value string) (string, error) {
	return strings.TrimSpace(value), nil
}

func normalizeLowerTrimmedString(value string) (string, error) {
	return strings.ToLower(strings.TrimSpace(value)), nil
}

// validateTelegramGroupVerifyPrerequisites 校验开启入群网页验证前必需的目标群与 Turnstile 配置。
func (s *ConfigService) validateTelegramGroupVerifyPrerequisites() error {
	if strings.TrimSpace(s.GetString("TELEGRAM_GROUP_CHAT_ID")) == "" {
		return errors.New("开启入群网页验证前请先配置 TELEGRAM_GROUP_CHAT_ID")
	}
	if strings.TrimSpace(s.GetString("turnstile_site_key")) == "" {
		return errors.New("开启入群网页验证前请先配置 Turnstile Site Key")
	}
	if strings.TrimSpace(os.Getenv("TURNSTILE_SECRET_KEY")) == "" {
		return errors.New("开启入群网页验证前请先在环境变量中配置 TURNSTILE_SECRET_KEY")
	}
	return nil
}

func normalizeLogLevel(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	switch normalized {
	case "info", "debug":
		return normalized, nil
	default:
		return "", errors.New("日志级别只支持 info 或 debug")
	}
}

func validateTurnstileSiteKeyAllowEmpty(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return errors.New("Turnstile Site Key 不能包含空白字符")
	}
	return nil
}

func validateHostnameAllowEmpty(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if strings.Contains(trimmed, "://") || strings.ContainsAny(trimmed, "/?#") {
		return errors.New("请输入有效的主机名")
	}
	if strings.Contains(trimmed, ":") {
		return errors.New("主机名不支持端口")
	}
	if strings.HasPrefix(trimmed, ".") || strings.HasSuffix(trimmed, ".") || strings.Contains(trimmed, "..") {
		return errors.New("请输入有效的主机名")
	}

	labels := strings.Split(trimmed, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return errors.New("请输入有效的主机名")
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return errors.New("请输入有效的主机名")
		}
		if !hostnameLabelPattern.MatchString(label) {
			return errors.New("请输入有效的主机名")
		}
	}
	return nil
}

func normalizeTrimmedMultilineString(value string) string {
	normalized := strings.ReplaceAll(value, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	return strings.TrimSpace(normalized)
}

func normalizeTelegramWelcomeMessageTemplate(value string) (string, error) {
	return normalizeTrimmedMultilineString(value), nil
}

func validateTelegramWelcomeMessageTemplate(value string) error {
	trimmed := normalizeTrimmedMultilineString(value)
	if trimmed == "" {
		return nil
	}
	if !strings.Contains(trimmed, "{names}") {
		return errors.New("欢迎语模板必须包含 {names} 占位符")
	}

	placeholders := telegramWelcomeMessagePlaceholderPattern.FindAllString(trimmed, -1)
	for _, placeholder := range placeholders {
		if placeholder == "{names}" || placeholder == "{notifyGroupLink}" {
			continue
		}
		return fmt.Errorf("欢迎语模板包含不支持的占位符 %s，仅支持 {names} 和 {notifyGroupLink}", placeholder)
	}

	return nil
}

func validateTelegramPositiveChatID(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return errors.New("Telegram 管理员 Chat ID 不能为空")
	}
	chatID, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || chatID <= 0 {
		return errors.New("Telegram 管理员 Chat ID 无效")
	}
	return nil
}

func normalizeTelegramApprovalAdminIDs(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}

	parts := strings.Split(trimmed, ",")
	normalized := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	return strings.Join(normalized, ","), nil
}

func validateTelegramApprovalAdminIDs(value string) error {
	normalized, _ := normalizeTelegramApprovalAdminIDs(value)
	if normalized == "" {
		return nil
	}
	for _, part := range strings.Split(normalized, ",") {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return errors.New("Telegram 审批人员 ID 必须是正整数，多个 ID 用英文逗号分隔")
		}
	}
	return nil
}

func validateTelegramSignedChatIDAllowEmpty(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	chatID, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || chatID == 0 {
		return errors.New("Telegram 群组 Chat ID 无效")
	}
	return nil
}

// NormalizeTelegramBotUsername 去除首尾空白和单个前导 @，并校验是否仅包含字母、数字和下划线。
func NormalizeTelegramBotUsername(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	trimmed = strings.TrimPrefix(trimmed, "@")
	if trimmed == "" {
		return "", false
	}
	if len(trimmed) < 3 || len(trimmed) > 64 {
		return "", false
	}
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			continue
		}
		return "", false
	}
	return trimmed, true
}

func normalizeTelegramBotUsername(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	return strings.TrimPrefix(trimmed, "@"), nil
}

func validateTelegramBotUsernameAllowEmpty(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if _, ok := NormalizeTelegramBotUsername(trimmed); !ok {
		return errors.New("Telegram Bot 用户名仅支持 3-64 位字母、数字和下划线")
	}
	return nil
}

func normalizeTelegramMiniAppURL(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func validateTelegramMiniAppURLAllowEmpty(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	parsed, err := neturl.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || strings.TrimSpace(parsed.Host) == "" {
		return errors.New("Telegram Mini App 地址必须为有效的 https:// URL")
	}
	return nil
}

// ParseTelegramExpiryReminderDays 解析并去重降序排列到期预警提前天数（1..365）。
func ParseTelegramExpiryReminderDays(raw string) ([]int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("到期预警提前天数不能为空，须为逗号分隔的正整数（如 3,1）")
	}
	seen := make(map[int]struct{})
	days := make([]int, 0, 4)
	for _, token := range strings.Split(trimmed, ",") {
		part := strings.TrimSpace(token)
		if part == "" {
			return nil, errors.New("到期预警提前天数包含空项，请使用英文逗号分隔正整数（如 3,1）")
		}
		v, err := strconv.Atoi(part)
		if err != nil || v < 1 || v > 365 {
			return nil, errors.New("到期预警提前天数须为 1..365 之间的正整数")
		}
		if _, exists := seen[v]; !exists {
			seen[v] = struct{}{}
			days = append(days, v)
		}
	}
	slices.SortFunc(days, func(a, b int) int { return b - a })
	return days, nil
}

func validateTelegramExpiryReminderDays(value string) error {
	_, err := ParseTelegramExpiryReminderDays(value)
	return err
}

func normalizeTelegramExpiryReminderDays(value string) (string, error) {
	days, err := ParseTelegramExpiryReminderDays(value)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(days))
	for i, d := range days {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ","), nil
}

func validateCronExpression(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return errors.New("cron 表达式不能为空")
	}
	if _, err := cron.ParseStandard(trimmed); err != nil {
		return errors.New("cron 表达式无效")
	}
	return nil
}

func validateTimezone(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return errors.New("时区不能为空")
	}
	if _, err := time.LoadLocation(trimmed); err != nil {
		return errors.New("时区无效")
	}
	return nil
}

func LoadConfiguredTimezone() *time.Location {
	tzName := NewConfigService().GetString("CRON_TIMEZONE")
	if strings.TrimSpace(tzName) == "" {
		tzName = defaultCronTimezone
	}

	tz, err := time.LoadLocation(tzName)
	if err != nil {
		return time.UTC
	}
	return tz
}

func validateMailAddressAllowEmpty(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if _, err := mail.ParseAddress(strings.TrimSpace(value)); err != nil {
		return errors.New("发件人格式无效")
	}
	return nil
}

func validateConsoleAccountLinks(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	_, err := parseConsoleAccountLinks(value)
	return err
}

func normalizeConsoleAccountLinks(value string) (string, error) {
	trimmed := normalizeTrimmedMultilineString(value)
	if trimmed == "" {
		return "", nil
	}

	links, err := parseConsoleAccountLinks(trimmed)
	if err != nil {
		return "", err
	}

	data, err := json.MarshalIndent(links, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func parseConsoleAccountLinks(raw string) ([]ConsoleAccountLink, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []ConsoleAccountLink{}, nil
	}

	var links []ConsoleAccountLink
	if err := json.Unmarshal([]byte(trimmed), &links); err != nil {
		return nil, errors.New("控制台账号资源入口必须是 JSON 数组")
	}

	normalized := make([]ConsoleAccountLink, 0, len(links))
	seenKeys := make(map[string]struct{}, len(links))
	for idx, link := range links {
		link.Key = strings.TrimSpace(link.Key)
		link.Title = strings.TrimSpace(link.Title)
		link.Description = strings.TrimSpace(link.Description)
		link.URL = strings.TrimSpace(link.URL)
		link.Icon = strings.TrimSpace(link.Icon)

		if link.Key == "" {
			return nil, fmt.Errorf("第 %d 个账号资源入口缺少 key", idx+1)
		}
		if _, exists := seenKeys[link.Key]; exists {
			return nil, fmt.Errorf("账号资源入口 key %s 重复", link.Key)
		}
		seenKeys[link.Key] = struct{}{}

		if link.Title == "" {
			return nil, fmt.Errorf("账号资源入口 %s 缺少 title", link.Key)
		}
		if link.Description == "" {
			return nil, fmt.Errorf("账号资源入口 %s 缺少 description", link.Key)
		}
		if link.URL == "" {
			return nil, fmt.Errorf("账号资源入口 %s 缺少 url", link.Key)
		}
		if err := validateURL(link.URL); err != nil {
			return nil, fmt.Errorf("账号资源入口 %s 的 url 无效", link.Key)
		}
		if _, ok := consoleAccountLinkIcons[link.Icon]; !ok {
			return nil, fmt.Errorf("账号资源入口 %s 的 icon 无效，仅支持 notify/group/wiki", link.Key)
		}
		if link.SortOrder <= 0 {
			link.SortOrder = (idx + 1) * 10
		}

		normalized = append(normalized, link)
	}

	slices.SortFunc(normalized, func(a, b ConsoleAccountLink) int {
		if a.SortOrder != b.SortOrder {
			if a.SortOrder < b.SortOrder {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Key, b.Key)
	})

	return normalized, nil
}

func normalizeStripePaymentMethods(value string) (string, error) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return "", nil
	}

	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return "", ErrPaymentMethodSettingInvalid
	}

	normalized, err := NormalizeStripeAllowedPaymentMethods(raw)
	if err != nil {
		return "", err
	}
	if len(normalized) == 0 {
		return "", nil
	}

	data, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func TestSMTPDial(host string, port string) error {
	if strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return errors.New("邮件服务未配置")
	}

	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), smtpTimeout)
	if err != nil {
		return upstream.SafeUpstreamError(err, "smtp")
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(smtpTimeout))
	return nil
}

func TestHTTPReachable(rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("URL 未配置")
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 500 {
		return fmt.Errorf("远端返回状态码 %d", resp.StatusCode)
	}

	return nil
}

// validateWatchRetentionCron preserves the sole global timezone while accepting configurable cron times.
func validateWatchRetentionCron(value string) error {
	_, err := ParseWatchRetentionSchedule(value)
	return err
}

// ParseWatchRetentionSchedule shares the calendar-only contract across settings, cron and first-check dates.
// Interval schedules depend on process start time, so they cannot provide a reproducible first check.
func ParseWatchRetentionSchedule(value string) (cron.Schedule, error) {
	if strings.Contains(value, "TZ=") {
		return nil, errors.New("观看保号计划必须使用全局业务时区")
	}
	schedule, err := cron.ParseStandard(strings.TrimSpace(value))
	if err != nil {
		return nil, errors.New("观看保号 cron 表达式无效")
	}
	if _, calendar := schedule.(*cron.SpecSchedule); !calendar {
		return nil, errors.New("观看保号仅支持日历 cron，不支持 @every 间隔表达式")
	}
	return schedule, nil
}
