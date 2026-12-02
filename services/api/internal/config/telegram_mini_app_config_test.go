package config

import "testing"

func TestTelegramMiniAppConfigValidation(t *testing.T) {
	if err := validateTelegramMiniAppURLAllowEmpty(""); err != nil {
		t.Fatalf("empty url should be allowed, got %v", err)
	}
	if err := validateTelegramMiniAppURLAllowEmpty("https://ember.example.com/"); err != nil {
		t.Fatalf("valid https url should pass, got %v", err)
	}
	if err := validateTelegramMiniAppURLAllowEmpty("http://ember.example.com"); err == nil {
		t.Fatalf("http url must be rejected")
	}
	if err := validateTelegramMiniAppURLAllowEmpty("not-a-url"); err == nil {
		t.Fatalf("invalid url must be rejected")
	}

	normalized, err := normalizeTelegramMiniAppURL("  https://ember.example.com/// ")
	if err != nil || normalized != "https://ember.example.com" {
		t.Fatalf("unexpected normalized url: %q err=%v", normalized, err)
	}
}
