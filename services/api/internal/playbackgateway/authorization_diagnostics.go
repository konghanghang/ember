package playbackgateway

import "strings"

const maxDiagnosticShapeBytes = 160

// applicationAuthorizationFailure retains only fixed diagnostic labels, a
// zero-based byte offset (-1 means no position) and a secret-free syntax shape.
type applicationAuthorizationFailure struct {
	reasonCode     string
	field          string
	offset         int
	characterClass string
	shape          string
}

// newApplicationAuthorizationFailure removes all caller-controlled text from
// parser failures, including unknown field names that could contain secrets.
func newApplicationAuthorizationFailure(reasonCode, key, value string, offset int) *applicationAuthorizationFailure {
	field := "other"
	switch strings.ToLower(key) {
	case "":
		field = "none"
	case "client":
		field = "client"
	case "device":
		field = "device"
	case "deviceid":
		field = "device_id"
	case "version":
		field = "version"
	case "userid":
		field = "user_id"
	case "token":
		field = "token"
	}
	return &applicationAuthorizationFailure{
		reasonCode:     reasonCode,
		field:          field,
		offset:         offset,
		characterClass: applicationAuthorizationCharacterClass(value, offset),
		shape:          applicationAuthorizationFailureShape(value, offset),
	}
}

// applicationAuthorizationCharacterClass identifies syntax punctuation without
// revealing any letter, digit, Unicode character or raw escaped value.
func applicationAuthorizationCharacterClass(value string, offset int) string {
	if offset < 0 {
		return "unavailable"
	}
	if offset >= len(value) {
		return "end"
	}
	switch value[offset] {
	case '"':
		return "double_quote"
	case '\'':
		return "single_quote"
	case '\\':
		return "backslash"
	case ',':
		return "comma"
	case ';':
		return "semicolon"
	case '=':
		return "equals"
	case '%':
		return "percent"
	case ' ':
		return "space"
	case '\t':
		return "tab"
	}
	if value[offset] < 0x20 || value[offset] == 0x7f {
		return "control"
	}
	return "other"
}

// applicationAuthorizationFailureShape renders a bounded, secret-free syntax
// skeleton with '^' marking the failure offset. Only fixed scheme/key labels,
// placeholders (<q>, <q:empty>, <w>, <utf8>) and structural ASCII punctuation
// are emitted; raw values and unknown field names never enter the output.
func applicationAuthorizationFailureShape(value string, offset int) string {
	if len(value) > maxApplicationAuthorizationSize {
		return "<oversized>"
	}
	if value == "" {
		return ""
	}
	var builder strings.Builder
	i := 0
	keyBoundary := true
	if len(value) >= len(embyAuthorizationScheme) && strings.EqualFold(value[:len(embyAuthorizationScheme)], embyAuthorizationScheme) {
		if offset == 0 {
			builder.WriteByte('^')
		}
		builder.WriteString(embyAuthorizationScheme)
		i = len(embyAuthorizationScheme)
	} else if len(value) >= len(mediaBrowserAuthorizationScheme) && strings.EqualFold(value[:len(mediaBrowserAuthorizationScheme)], mediaBrowserAuthorizationScheme) {
		if offset == 0 {
			builder.WriteByte('^')
		}
		builder.WriteString(mediaBrowserAuthorizationScheme)
		i = len(mediaBrowserAuthorizationScheme)
	}

	truncated := false
	for i < len(value) {
		if builder.Len() >= maxDiagnosticShapeBytes {
			builder.WriteString("...")
			truncated = true
			break
		}
		if offset == i {
			builder.WriteByte('^')
		}
		ch := value[i]
		switch {
		case ch == '"':
			builder.WriteByte('"')
			i++
			hasContent := false
			offsetInside := false
			closed := false
			for i < len(value) {
				if offset == i {
					offsetInside = true
				}
				if value[i] == '"' {
					closed = true
					i++
					break
				}
				hasContent = true
				if value[i] == '\\' && i+1 < len(value) {
					if offset == i+1 {
						offsetInside = true
					}
					i += 2
					continue
				}
				i++
			}
			switch {
			case !hasContent:
				builder.WriteString("<q:empty>")
			case offsetInside:
				builder.WriteString("<q^>")
			default:
				builder.WriteString("<q>")
			}
			if closed {
				builder.WriteByte('"')
			}
			keyBoundary = false
		case isApplicationKeyCharacter(ch):
			start := i
			for i < len(value) && isApplicationKeyCharacter(value[i]) {
				i++
			}
			if offset > start && offset < i {
				builder.WriteString("<w^>")
			} else if canonical, ok := diagnosticCanonicalKey(value[start:i]); ok && keyBoundary && nextNonSpaceByte(value, i) == '=' {
				builder.WriteString(canonical)
			} else {
				builder.WriteString("<w>")
			}
			keyBoundary = false
		case ch >= 0x80:
			start := i
			for i < len(value) && value[i] >= 0x80 {
				i++
			}
			if offset > start && offset < i {
				builder.WriteString("<utf8^>")
			} else {
				builder.WriteString("<utf8>")
			}
			keyBoundary = false
		case ch == ' ':
			builder.WriteByte(' ')
			i++
			keyBoundary = true
		case ch == '\t':
			builder.WriteString("<tab>")
			i++
			keyBoundary = true
		case ch == '\r' || ch == '\n':
			builder.WriteString("<nl>")
			i++
			keyBoundary = false
		case ch < 0x20 || ch == 0x7f:
			builder.WriteString("<ctrl>")
			i++
			keyBoundary = false
		default:
			builder.WriteByte(ch)
			i++
			keyBoundary = ch == ',' || ch == ';'
		}
	}
	if !truncated && offset == len(value) {
		builder.WriteByte('^')
	}
	return builder.String()
}

// diagnosticCanonicalKey returns a fixed allowlisted key label for safe shape
// logging; unknown keys are redacted to <w>.
func diagnosticCanonicalKey(key string) (string, bool) {
	switch strings.ToLower(key) {
	case "userid":
		return "UserId", true
	case "client":
		return "Client", true
	case "device":
		return "Device", true
	case "deviceid":
		return "DeviceId", true
	case "version":
		return "Version", true
	case "token":
		return "Token", true
	case "language":
		return "Language", true
	default:
		return "", false
	}
}

// nextNonSpaceByte returns the next non-space/tab byte at or after position,
// or 0 when reaching end of input.
func nextNonSpaceByte(value string, position int) byte {
	position = skipOptionalWhitespace(value, position)
	if position >= len(value) {
		return 0
	}
	return value[position]
}
