package permission

import "testing"

func TestOperatorMasks(t *testing.T) {
	for value, want := range map[string]string{"": "", "127.0.0.1:321": "127.0.0.***", "[2001:db8:1:2::1]:80": "2001:db8:1:***", "invalid": "***", "::ffff:192.0.2.1": "192.0.2.***"} {
		if got := MaskIP(value); got != want {
			t.Errorf("MaskIP(%q)=%q", value, got)
		}
	}
	if MaskTelegramID(123456789) != "123***789" || MaskTelegramID(12) != "***" {
		t.Error("telegram id exposed")
	}
	if MaskEmail("demo@example.test") != "d***@example.test" || MaskEmail("invalid") != "***" || MaskEmail("") != "" {
		t.Error("email exposed")
	}
}
