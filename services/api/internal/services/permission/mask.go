package permission

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// MaskIP 只保留 IPv4 前三段或 IPv6 前三组，移除端口和作用域。
func MaskIP(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	addr, err := netip.ParseAddr(value)
	if err != nil {
		endpoint, err := netip.ParseAddrPort(value)
		if err != nil {
			return "***"
		}
		addr = endpoint.Addr()
	}
	addr = addr.Unmap()
	if addr.Is4() {
		b := addr.As4()
		return fmt.Sprintf("%d.%d.%d.***", b[0], b[1], b[2])
	}
	b := addr.As16()
	return fmt.Sprintf("%x:%x:%x:***", int(b[0])<<8|int(b[1]), int(b[2])<<8|int(b[3]), int(b[4])<<8|int(b[5]))
}

func MaskTelegramID(id int64) string {
	s := strconv.FormatInt(id, 10)
	if len(s) <= 6 {
		return "***"
	}
	return s[:3] + "***" + s[len(s)-3:]
}

func MaskEmail(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	local, domain, ok := strings.Cut(value, "@")
	if !ok || local == "" || domain == "" || strings.Contains(domain, "@") {
		return "***"
	}
	return string([]rune(local)[0]) + "***@" + domain
}
