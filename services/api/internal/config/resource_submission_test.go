package config

import (
	"errors"
	"testing"

	"github.com/konghang/ember/backend/internal/models"
)

// 只在记录缺失时回落到默认值，避免脏配置把投稿转发到意外目录。
func TestResourceSubmissionRuntimeSettings(t *testing.T) {
	resetSettingsCacheForTest()
	t.Cleanup(resetSettingsCacheForTest)
	t.Setenv("RESOURCE_SUBMISSION_ENABLED", "false")
	t.Setenv("RESOURCE_SUBMISSION_BONUS_LIMIT", "500")
	t.Setenv("RESOURCE_SUBMISSION_RECEIVE_DIR", "/env")
	settings := map[string]models.Setting{}
	loads := 0
	svc := &ConfigService{loadSettingRecords: func(keys []string) (map[string]models.Setting, error) {
		loads++
		if len(keys) != 5 {
			t.Fatalf("unexpected settings request %v", keys)
		}
		return settings, nil
	}}
	for range 2 {
		got, err := svc.ResourceSubmission(t.Context())
		if err != nil || !got.Enabled || got.DailyLimit != 5 || got.BasePoints != 10 || got.BonusLimit != 100 || got.ReceiveDir != "/最近接收" {
			t.Fatalf("incorrect defaults: %+v err=%v", got, err)
		}
	}
	if loads != 1 {
		t.Fatalf("expected cached defaults, got %d reads", loads)
	}
	for k, v := range map[string]string{
		"RESOURCE_SUBMISSION_ENABLED":        "false",
		"RESOURCE_SUBMISSION_DAILY_LIMIT":    "21",
		"RESOURCE_SUBMISSION_DEFAULT_POINTS": "99",
		"RESOURCE_SUBMISSION_BONUS_LIMIT":    "0",
		"RESOURCE_SUBMISSION_RECEIVE_DIR":    "/投稿/精选",
	} {
		settings[k] = models.Setting{Key: k, Value: v}
		InvalidateCachedSetting(k)
	}
	got, err := svc.ResourceSubmission(t.Context())
	if err != nil || got.Enabled || got.DailyLimit != 21 || got.BasePoints != 99 || got.BonusLimit != 0 || got.ReceiveDir != "/投稿/精选" {
		t.Fatalf("wrong persisted values: %+v err=%v", got, err)
	}
	resetSettingsCacheForTest()
	settings["RESOURCE_SUBMISSION_RECEIVE_DIR"] = models.Setting{Key: "RESOURCE_SUBMISSION_RECEIVE_DIR", Value: ""}
	if _, err := svc.ResourceSubmission(t.Context()); !errors.Is(err, ErrConfigValidation) {
		t.Fatalf("expected invalid stored dir, got %v", err)
	}
	resetSettingsCacheForTest()
	failure := errors.New("unavailable")
	svc.loadSettingRecords = func([]string) (map[string]models.Setting, error) { return nil, failure }
	if _, err := svc.ResourceSubmission(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("expected storage error, got %v", err)
	}
}

// 隐藏库只与投稿共享开关，关闭兑换后仍需读取期限和提醒配置。
func TestHiddenLibrarySettings(t *testing.T) {
	resetSettingsCacheForTest()
	t.Cleanup(resetSettingsCacheForTest)
	t.Setenv("HIDDEN_LIBRARY_DURATION_DAYS", "15")
	t.Setenv("HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS", "5")
	settings := map[string]models.Setting{}
	loads := 0
	svc := &ConfigService{loadSettingRecords: func(keys []string) (map[string]models.Setting, error) {
		loads++
		return settings, nil
	}}
	for range 2 {
		got, err := svc.HiddenLibrary(t.Context())
		if err != nil || got != (HiddenLibrarySettings{Enabled: true, DurationDays: 30, RemindDays: 3}) {
			t.Fatalf("unexpected defaults: %+v err=%v", got, err)
		}
	}
	if loads != 1 {
		t.Fatalf("expected cached defaults, got %d reads", loads)
	}
	for k, v := range map[string]string{"RESOURCE_SUBMISSION_ENABLED": "false", "HIDDEN_LIBRARY_DURATION_DAYS": "45", "HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS": "0"} {
		settings[k] = models.Setting{Key: k, Value: v}
		InvalidateCachedSetting(k)
	}
	got, err := svc.HiddenLibrary(t.Context())
	if err != nil || got.Enabled || got.DurationDays != 45 || got.RemindDays != 0 {
		t.Fatalf("unexpected persisted settings %+v err=%v", got, err)
	}
	settings[hiddenLibraryDurationKey] = models.Setting{Key: hiddenLibraryDurationKey, Value: "0"}
	InvalidateCachedSetting(hiddenLibraryDurationKey)
	if _, err := svc.HiddenLibrary(t.Context()); !errors.Is(err, ErrConfigValidation) {
		t.Fatalf("invalid duration error=%v", err)
	}
	submission, err := svc.ResourceSubmission(t.Context())
	if err != nil || submission.Enabled {
		t.Fatalf("hidden library settings affected submission: %+v err=%v", submission, err)
	}
}

// 投稿配置只允许设置中心管理，空目录或路径穿越不能写入。
func TestResourceSubmissionDefinitions(t *testing.T) {
	for _, tc := range []struct {
		key, initial   string
		valid, invalid []string
	}{
		{"RESOURCE_SUBMISSION_ENABLED", "true", []string{"false"}, []string{"", "yes"}},
		{"RESOURCE_SUBMISSION_DAILY_LIMIT", "5", []string{"1", "50"}, []string{"0", "51"}},
		{"RESOURCE_SUBMISSION_DEFAULT_POINTS", "10", []string{"1", "10000"}, []string{"0", "10001"}},
		{"RESOURCE_SUBMISSION_BONUS_LIMIT", "100", []string{"0", "10000"}, []string{"", "-1", "10001", "3.5"}},
		{"HIDDEN_LIBRARY_DURATION_DAYS", "30", []string{"1", "365"}, []string{"", "0", "366", "1.5"}},
		{"HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS", "3", []string{"0", "15"}, []string{"", "-1", "16", "1.5"}},
		{"RESOURCE_SUBMISSION_RECEIVE_DIR", "/最近接收", []string{"/投稿/待整理"}, []string{"", "/", "投稿", "/投稿/../其他", "/./接收", "/投稿//目录", "/投稿\\其他"}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			d, ok := getConfigDefinitionMap()[tc.key]
			if !ok || !IsSubmissionSetting(tc.key) || d.Group != ConfigGroupBusiness || d.DefaultValue != tc.initial || !d.Editable || !d.DisableEnvFallback || d.EnvKey != "" || d.Validate == nil {
				t.Fatal("missing or incorrect resource submission settings")
			}
			for _, raw := range append(tc.valid, tc.initial) {
				if err := d.Validate(raw); err != nil {
					t.Fatalf("unexpected validation error: %v", err)
				}
			}
			for _, raw := range tc.invalid {
				if _, err := NewConfigService().Update(t.Context(), tc.key, UpdateConfigRequest{Value: &raw}, ""); !errors.Is(err, ErrConfigValidation) {
					t.Fatalf("invalid value accepted for %s: %v", tc.key, err)
				}
			}
		})
	}
}
