package playbackgateway

import (
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	publicUsersPath                 = "/emby/Users/Public"
	embyAuthorizationHeader         = "X-Emby-Authorization"
	mediaBrowserAuthorizationHeader = "X-MediaBrowser-Authorization"
	mediaBrowserTokenHeader         = "X-MediaBrowser-Token"
	standardAuthorizationHeader     = "Authorization"
	embyAuthorizationScheme         = "Emby "
	mediaBrowserAuthorizationScheme = "MediaBrowser "
	maxApplicationAuthorizationSize = 8 * 1024
	maxApplicationUserIDSize        = 50
	maxApplicationClientSize        = 128
	maxApplicationDeviceSize        = 128
	maxApplicationDeviceIDSize      = 256
	maxApplicationVersionSize       = 64
	maxApplicationLanguageSize      = 64
)

type applicationAuthorizationHeader uint8

const (
	applicationHeaderStandard applicationAuthorizationHeader = iota + 1
	applicationHeaderEmby
	applicationHeaderMediaBrowser
)

type accessTokenCandidates struct {
	value   string
	present bool
}

type applicationMetadataCarrier uint8

const (
	applicationMetadataNone applicationMetadataCarrier = iota
	applicationMetadataHeader
	applicationMetadataQuery
	applicationMetadataAmbiguous
)

// extractApplicationMetadata accepts exactly one supported application Header
// and returns only non-authoritative audit metadata.
func extractApplicationMetadata(header http.Header) (AuthenticationMetadata, bool) {
	return extractApplicationHeaderMetadata(header, false)
}

// extractApplicationHeaderMetadata shares the strict application grammar while
// allowing public bootstrap requests to carry an already mapped embedded Token.
func extractApplicationHeaderMetadata(header http.Header, allowNonEmptyToken bool) (AuthenticationMetadata, bool) {
	rawValue, headerKind, ok := singleApplicationAuthorization(header)
	if !ok {
		return AuthenticationMetadata{}, false
	}
	var fields map[string]string
	if allowNonEmptyToken {
		fields, ok = parseApplicationAuthorizationWithAccessToken(rawValue, headerKind)
	} else {
		fields, ok = parseApplicationAuthorization(rawValue, headerKind)
	}
	if !ok || fields["Client"] == "" || fields["Device"] == "" || fields["DeviceId"] == "" || fields["Version"] == "" {
		return AuthenticationMetadata{}, false
	}
	return AuthenticationMetadata{DeviceID: fields["DeviceId"], ClientName: fields["Client"]}, true
}

// extractAuthenticationApplicationMetadata observes one unambiguous request
// metadata carrier as an optional audit fallback. Failure must never reject a
// login; Emby's successful response supplies the authoritative identity.
func extractAuthenticationApplicationMetadata(request *http.Request) (AuthenticationMetadata, applicationMetadataCarrier, bool) {
	return extractRequestApplicationMetadata(request, false)
}

// extractRequestApplicationMetadata accepts header and/or query carriers
// without normalizing the request forwarded upstream. When both carriers are
// present, matching metadata or a single valid carrier is used; conflicting
// valid carriers or dual invalid carriers report ambiguity.
func extractRequestApplicationMetadata(request *http.Request, allowNonEmptyHeaderToken bool) (AuthenticationMetadata, applicationMetadataCarrier, bool) {
	if request == nil {
		return AuthenticationMetadata{}, applicationMetadataNone, false
	}
	headerPresent := applicationAuthorizationHeaderCount(request.Header) > 0
	queryMetadata, queryPresent, queryOK := extractApplicationQueryMetadata(request.URL)
	if headerPresent && queryPresent {
		headerMetadata, headerOK := extractApplicationHeaderMetadata(request.Header, allowNonEmptyHeaderToken)
		switch {
		case headerOK && queryOK:
			if headerMetadata == queryMetadata {
				return headerMetadata, applicationMetadataHeader, true
			}
			return AuthenticationMetadata{}, applicationMetadataAmbiguous, false
		case headerOK:
			return headerMetadata, applicationMetadataHeader, true
		case queryOK:
			return queryMetadata, applicationMetadataQuery, true
		default:
			return AuthenticationMetadata{}, applicationMetadataAmbiguous, false
		}
	}
	if headerPresent {
		metadata, ok := extractApplicationHeaderMetadata(request.Header, allowNonEmptyHeaderToken)
		return metadata, applicationMetadataHeader, ok
	}
	if queryPresent {
		return queryMetadata, applicationMetadataQuery, queryOK
	}
	return AuthenticationMetadata{}, applicationMetadataNone, false
}

// invalidApplicationMetadataLogCode maps the non-sensitive carrier kind to a
// stable rejection code without exposing any Header or query value.
func invalidApplicationMetadataLogCode(carrier applicationMetadataCarrier) string {
	switch carrier {
	case applicationMetadataQuery:
		return "application_query_invalid"
	case applicationMetadataAmbiguous:
		return "application_metadata_ambiguous"
	default:
		return "application_header_invalid"
	}
}

// extractApplicationQueryMetadata validates the four required X-Emby query
// fields emitted before Web login. It preserves the original query for the
// upstream and returns only bounded non-authoritative audit metadata.
func extractApplicationQueryMetadata(requestURL *url.URL) (AuthenticationMetadata, bool, bool) {
	if requestURL == nil {
		return AuthenticationMetadata{}, false, false
	}
	fields := make(map[string]string, 5)
	present := false
	for key, values := range requestURL.Query() {
		canonicalKey, limit, supported := applicationMetadataQueryField(key)
		if !supported {
			if strings.HasPrefix(strings.ToLower(key), "x-emby-") {
				if _, tokenKey := canonicalTokenQueryKey(key); !tokenKey {
					return AuthenticationMetadata{}, true, false
				}
			}
			continue
		}
		present = true
		if _, duplicate := fields[canonicalKey]; duplicate || len(values) != 1 || !validApplicationQueryValue(values[0], limit) {
			return AuthenticationMetadata{}, true, false
		}
		fields[canonicalKey] = values[0]
	}
	if !present || fields["Client"] == "" || fields["Device"] == "" || fields["DeviceId"] == "" || fields["Version"] == "" {
		return AuthenticationMetadata{}, present, false
	}
	return AuthenticationMetadata{DeviceID: fields["DeviceId"], ClientName: fields["Client"]}, true, true
}

// applicationMetadataQueryField maps only the fixed target Web query schema to
// the existing application field limits.
func applicationMetadataQueryField(key string) (string, int, bool) {
	switch strings.ToLower(key) {
	case "x-emby-client":
		return "Client", maxApplicationClientSize, true
	case "x-emby-device-name":
		return "Device", maxApplicationDeviceSize, true
	case "x-emby-device-id":
		return "DeviceId", maxApplicationDeviceIDSize, true
	case "x-emby-client-version":
		return "Version", maxApplicationVersionSize, true
	case "x-emby-language":
		return "Language", maxApplicationLanguageSize, true
	default:
		return "", 0, false
	}
}

// validApplicationQueryValue applies UTF-8, control-character, whitespace and
// byte-length bounds without normalizing the value forwarded to Emby.
func validApplicationQueryValue(value string, limit int) bool {
	if value == "" || limit <= 0 || len(value) > limit || !utf8.ValidString(value) || strings.TrimSpace(value) != value {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return false
		}
	}
	return true
}

// applicationAuthorizationHeaderCount reports carrier presence without
// reading or logging any Header value.
func applicationAuthorizationHeaderCount(header http.Header) int {
	return len(header.Values(standardAuthorizationHeader)) + len(header.Values(embyAuthorizationHeader)) +
		len(header.Values(mediaBrowserAuthorizationHeader))
}

// extractProtectedRequestAccessToken resolves every supported Header and query
// carrier to one opaque Token. Multiple carriers are valid only when all
// values are identical, preventing Gateway/Emby identity selection drift.
func extractProtectedRequestAccessToken(request *http.Request) (string, string, bool) {
	if request == nil {
		return "", "token_invalid", false
	}
	candidates, reasonCode := protectedHeaderAccessTokenCandidates(request.Header)
	if reasonCode != "" {
		return "", reasonCode, false
	}
	if request.URL != nil {
		queryCandidates, queryReasonCode := protectedQueryAccessTokenCandidates(request.URL.Query())
		if queryReasonCode != "" {
			return "", queryReasonCode, false
		}
		if queryCandidates.present && !candidates.add(queryCandidates.value) {
			return "", "token_ambiguous", false
		}
	}
	return candidates.result()
}

// extractProtectedAccessToken applies the Header-only subset used by focused
// unit tests and by callers that have no URL query.
func extractProtectedAccessToken(header http.Header) (string, string, bool) {
	candidates, reasonCode := protectedHeaderAccessTokenCandidates(header)
	if reasonCode != "" {
		return "", reasonCode, false
	}
	return candidates.result()
}

// protectedHeaderAccessTokenCandidates collects the two direct Token headers
// and one strict application authorization header without source precedence.
func protectedHeaderAccessTokenCandidates(header http.Header) (accessTokenCandidates, string) {
	var candidates accessTokenCandidates
	for _, headerName := range []string{accessTokenHeader, mediaBrowserTokenHeader} {
		values := header.Values(headerName)
		switch {
		case len(values) > 1:
			return accessTokenCandidates{}, "token_ambiguous"
		case len(values) == 1 && values[0] == "":
			return accessTokenCandidates{}, "token_invalid"
		case len(values) == 1 && !candidates.add(values[0]):
			return accessTokenCandidates{}, "token_ambiguous"
		}
	}
	embeddedToken, embeddedPresent, reasonCode := protectedApplicationAccessToken(header)
	if reasonCode != "" {
		return accessTokenCandidates{}, reasonCode
	}
	if embeddedPresent && !candidates.add(embeddedToken) {
		return accessTokenCandidates{}, "token_ambiguous"
	}
	return candidates, ""
}

// protectedQueryAccessTokenCandidates accepts the exact compatibility aliases
// case-insensitively while treating repeated logical sources as ambiguous.
func protectedQueryAccessTokenCandidates(values url.Values) (accessTokenCandidates, string) {
	var candidates accessTokenCandidates
	seen := make(map[string]struct{}, 4)
	for key, items := range values {
		canonicalKey, supported := canonicalTokenQueryKey(key)
		if !supported {
			continue
		}
		if _, duplicate := seen[canonicalKey]; duplicate {
			return accessTokenCandidates{}, "token_ambiguous"
		}
		seen[canonicalKey] = struct{}{}
		if len(items) != 1 {
			return accessTokenCandidates{}, "token_ambiguous"
		}
		if items[0] == "" {
			return accessTokenCandidates{}, "token_invalid"
		}
		if !candidates.add(items[0]) {
			return accessTokenCandidates{}, "token_ambiguous"
		}
	}
	return candidates, ""
}

// canonicalTokenQueryKey returns only fixed labels and never a Token value.
func canonicalTokenQueryKey(key string) (string, bool) {
	switch strings.ToLower(key) {
	case "api_key":
		return "api_key", true
	case "x-emby-token":
		return "x-emby-token", true
	case "x-mediabrowser-token":
		return "x-mediabrowser-token", true
	case "accesstoken":
		return "accesstoken", true
	default:
		return "", false
	}
}

// add merges a non-empty candidate without allowing conflicting identities.
func (candidates *accessTokenCandidates) add(value string) bool {
	if value == "" {
		return false
	}
	if !candidates.present {
		candidates.value = value
		candidates.present = true
		return true
	}
	return candidates.value == value
}

// result maps an empty candidate set to the fixed missing-token rejection.
func (candidates accessTokenCandidates) result() (string, string, bool) {
	if !candidates.present {
		return "", "token_missing", false
	}
	return candidates.value, "", true
}

type applicationAuthorizationEntry struct {
	value string
	kind  applicationAuthorizationHeader
}

// allApplicationAuthorizations collects every supported application
// authorization header in fixed order without dropping duplicates.
func allApplicationAuthorizations(header http.Header) []applicationAuthorizationEntry {
	standardValues := header.Values(standardAuthorizationHeader)
	embyValues := header.Values(embyAuthorizationHeader)
	mediaBrowserValues := header.Values(mediaBrowserAuthorizationHeader)
	total := len(standardValues) + len(embyValues) + len(mediaBrowserValues)
	if total == 0 {
		return nil
	}
	entries := make([]applicationAuthorizationEntry, 0, total)
	for _, value := range standardValues {
		entries = append(entries, applicationAuthorizationEntry{value: value, kind: applicationHeaderStandard})
	}
	for _, value := range embyValues {
		entries = append(entries, applicationAuthorizationEntry{value: value, kind: applicationHeaderEmby})
	}
	for _, value := range mediaBrowserValues {
		entries = append(entries, applicationAuthorizationEntry{value: value, kind: applicationHeaderMediaBrowser})
	}
	return entries
}

// protectedApplicationAccessToken reads identity independently of optional
// audit metadata. Empty or missing Token fields do not compete with a direct
// Token. Multiple application headers are accepted only when every header is
// syntactically valid and all non-empty embedded tokens agree; conflicting
// tokens or malformed grammar fail closed.
func protectedApplicationAccessToken(header http.Header) (string, bool, string) {
	entries := allApplicationAuthorizations(header)
	if len(entries) == 0 {
		return "", false, ""
	}
	var candidates accessTokenCandidates
	for _, entry := range entries {
		if entry.value == "" {
			return "", false, "token_invalid"
		}
		fields, failure := parseApplicationAuthorizationFields(entry.value, entry.kind, true, true)
		if failure != nil {
			return "", false, "token_invalid"
		}
		if token := fields["Token"]; token != "" {
			if !candidates.add(token) {
				return "", false, "token_ambiguous"
			}
		}
	}
	return candidates.value, candidates.present, ""
}

// singleApplicationAuthorization prevents duplicate or conflicting header
// names from creating parser differences between the gateway and Emby.
func singleApplicationAuthorization(header http.Header) (string, applicationAuthorizationHeader, bool) {
	standardValues := header.Values(standardAuthorizationHeader)
	embyValues := header.Values(embyAuthorizationHeader)
	mediaBrowserValues := header.Values(mediaBrowserAuthorizationHeader)
	if len(standardValues)+len(embyValues)+len(mediaBrowserValues) != 1 {
		return "", 0, false
	}
	if len(standardValues) == 1 {
		return standardValues[0], applicationHeaderStandard, standardValues[0] != ""
	}
	if len(embyValues) == 1 {
		return embyValues[0], applicationHeaderEmby, embyValues[0] != ""
	}
	return mediaBrowserValues[0], applicationHeaderMediaBrowser, mediaBrowserValues[0] != ""
}

// parseApplicationAuthorization parses bounded Emby application parameters.
// It supports commas inside quoted values but rejects unknown/duplicate fields,
// control characters and all escapes except quoted quote/backslash. Metadata
// also accepts the unquoted token form of HTTP authentication parameters.
func parseApplicationAuthorization(value string, headerKind applicationAuthorizationHeader) (map[string]string, bool) {
	return parseApplicationAuthorizationWithTokenPolicy(value, headerKind, false)
}

// parseApplicationAuthorizationWithAccessToken accepts a bounded non-empty
// Token for protected authentication and diagnostics. Callers must never log
// the returned map or any value from it.
func parseApplicationAuthorizationWithAccessToken(value string, headerKind applicationAuthorizationHeader) (map[string]string, bool) {
	return parseApplicationAuthorizationWithTokenPolicy(value, headerKind, true)
}

// parseApplicationAuthorizationWithTokenPolicy shares the strict grammar while
// keeping login validation and request diagnostics on separate Token policies.
func parseApplicationAuthorizationWithTokenPolicy(value string, headerKind applicationAuthorizationHeader, allowNonEmptyToken bool) (map[string]string, bool) {
	fields, failure := parseApplicationAuthorizationFields(value, headerKind, allowNonEmptyToken, false)
	return fields, failure == nil
}

// parseApplicationAuthorizationFields shares the bounded field-value lexer.
// Identity-only mode accepts optional/extended metadata without granting it
// authority, and reads Emby/MediaBrowser tokens on any application header.
// Duplicate Token fields and malformed grammar cannot mask an identity conflict.
// Failure describes only fixed labels and a byte offset, never raw field data.
func parseApplicationAuthorizationFields(value string, headerKind applicationAuthorizationHeader, allowNonEmptyToken, identityOnly bool) (map[string]string, *applicationAuthorizationFailure) {
	if len(value) > maxApplicationAuthorizationSize {
		return nil, newApplicationAuthorizationFailure("header_too_long", "", value, -1)
	}
	if !utf8.ValidString(value) {
		return nil, newApplicationAuthorizationFailure("invalid_utf8", "", value, -1)
	}
	if position := strings.IndexAny(value, "\r\n"); position >= 0 {
		return nil, newApplicationAuthorizationFailure("header_line_break", "", value, position)
	}
	position, ok := applicationAuthorizationFieldsStart(value, headerKind)
	if identityOnly {
		// Token identity accepts Emby/MediaBrowser on Authorization,
		// X-Emby-Authorization and X-MediaBrowser-Authorization. Select the
		// grammar supporting both schemes; headerKind-specific combinations
		// apply only to strict metadata parsing, not protected Token admission.
		position, ok = applicationAuthorizationFieldsStart(value, applicationHeaderEmby)
	}
	if !ok {
		return nil, newApplicationAuthorizationFailure("unsupported_scheme", "", value, 0)
	}
	fields := make(map[string]string, 6)
	for {
		position = skipOptionalWhitespace(value, position)
		if len(fields) > 0 {
			position = skipRepeatedApplicationSchemePrefix(value, position)
		}
		if position >= len(value) {
			return nil, newApplicationAuthorizationFailure("expected_field", "", value, position)
		}
		keyStart := position
		for position < len(value) && isApplicationKeyCharacter(value[position]) {
			position++
		}
		key := value[keyStart:position]
		limit, allowEmpty, known := applicationFieldLimit(key, allowNonEmptyToken)
		if identityOnly {
			limit, allowEmpty, known = maxApplicationAuthorizationSize, true, true
			if strings.EqualFold(key, "Token") {
				key = "Token"
			}
		}
		if key == "" || !known {
			return nil, newApplicationAuthorizationFailure("invalid_field", key, value, keyStart)
		}
		if _, duplicate := fields[key]; duplicate && (!identityOnly || key == "Token") {
			return nil, newApplicationAuthorizationFailure("duplicate_field", key, value, keyStart)
		}
		position = skipOptionalWhitespace(value, position)
		if position >= len(value) || value[position] != '=' {
			return nil, newApplicationAuthorizationFailure("expected_equals", key, value, position)
		}
		position++
		position = skipOptionalWhitespace(value, position)
		fieldValue, nextPosition, reasonCode := parseApplicationFieldValue(value, position, key)
		if reasonCode != "" {
			return nil, newApplicationAuthorizationFailure(reasonCode, key, value, nextPosition)
		}
		if (!identityOnly || key == "Token") && !validApplicationFieldValue(fieldValue, limit, allowEmpty) {
			return nil, newApplicationAuthorizationFailure("invalid_value", key, value, position)
		}
		fields[key] = fieldValue
		position = skipOptionalWhitespace(value, nextPosition)
		if position == len(value) {
			break
		}
		// 部分客户端（如 VidHub）会使用 "\," 作为参数分隔符。
		if value[position] == '\\' && position+1 < len(value) && value[position+1] == ',' {
			position += 2
			continue
		}
		if value[position] != ',' {
			return nil, newApplicationAuthorizationFailure("expected_comma", key, value, position)
		}
		position++
	}
	return fields, nil
}

// skipRepeatedApplicationSchemePrefix skips an Emby or MediaBrowser scheme
// prefix after a comma when clients or proxies fold two authorization headers
// into one (e.g. MediaBrowser Token="...", Emby UserId="..."). It does not
// consume a parameter name followed by '='.
func skipRepeatedApplicationSchemePrefix(value string, position int) int {
	offset, ok := applicationAuthorizationFieldsStart(value[position:], applicationHeaderEmby)
	if !ok {
		return position
	}
	next := skipOptionalWhitespace(value, position+offset)
	if next < len(value) && value[next] == '=' {
		return position
	}
	return next
}

// applicationAuthorizationFieldsStart recognizes the existing scheme/Header
// combinations with HTTP's case-insensitive scheme comparison. The required
// ASCII space and all subsequent bytes, including Token case, stay unchanged.
func applicationAuthorizationFieldsStart(value string, headerKind applicationAuthorizationHeader) (int, bool) {
	switch {
	case (headerKind == applicationHeaderStandard || headerKind == applicationHeaderEmby) && len(value) >= len(embyAuthorizationScheme) && strings.EqualFold(value[:len(embyAuthorizationScheme)], embyAuthorizationScheme):
		return len(embyAuthorizationScheme), true
	case (headerKind == applicationHeaderEmby || headerKind == applicationHeaderMediaBrowser) && len(value) >= len(mediaBrowserAuthorizationScheme) && strings.EqualFold(value[:len(mediaBrowserAuthorizationScheme)], mediaBrowserAuthorizationScheme):
		return len(mediaBrowserAuthorizationScheme), true
	default:
		return 0, false
	}
}

// parseApplicationFieldValue accepts quoted auth-param values, bounded
// unquoted non-identity metadata such as Yamby's unquoted UserId or multi-word
// Device names, and unquoted/empty Token values emitted by real Emby clients.
// Unquoted Token values allow only URL-safe token bytes (A-Za-z0-9._-) so
// quotes, percent-encodings, spaces and delimiters cannot hide another field.
func parseApplicationFieldValue(value string, position int, key string) (string, int, string) {
	if key == "Token" {
		return parseApplicationTokenValue(value, position)
	}
	if position >= len(value) || value[position] == '"' {
		return parseApplicationQuotedValue(value, position)
	}
	start := position
	if !isApplicationUnquotedValueStart(value[position]) {
		return "", position, "expected_value"
	}
	position++
	for position < len(value) && isApplicationUnquotedValueCharacter(value[position]) {
		position++
	}
	trimmedEnd := position
	for trimmedEnd > start && value[trimmedEnd-1] == ' ' {
		trimmedEnd--
	}
	return value[start:trimmedEnd], position, ""
}

// parseApplicationTokenValue accepts quoted tokens, empty unquoted tokens
// (Token=, or Token= at end), and unquoted URL-safe tokens while still
// rejecting single-quoted, percent-encoded or whitespace-delimited values.
func parseApplicationTokenValue(value string, position int) (string, int, string) {
	if position >= len(value) || value[position] == ',' {
		return "", position, ""
	}
	if value[position] == '"' {
		return parseApplicationQuotedValue(value, position)
	}
	if !isApplicationUnquotedTokenCharacter(value[position]) {
		return "", position, "expected_quote"
	}
	start := position
	position++
	for position < len(value) && isApplicationUnquotedTokenCharacter(value[position]) {
		position++
	}
	return value[start:position], position, ""
}

// isApplicationUnquotedTokenCharacter restricts unquoted Token values to safe
// opaque token bytes without quotes, percent signs, spaces or delimiters.
func isApplicationUnquotedTokenCharacter(character byte) bool {
	return character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' ||
		character >= '0' && character <= '9' || character == '-' || character == '_' || character == '.'
}

// isApplicationUnquotedValueStart restricts the opening byte of unquoted
// metadata to RFC 9110 tchar or UTF-8 non-ASCII bytes, rejecting punctuation
// like '/' at the start of a parameter value.
func isApplicationUnquotedValueStart(character byte) bool {
	return isApplicationParameterTokenCharacter(character) || character >= 0x80
}

// isApplicationUnquotedValueCharacter permits internal spaces, UTF-8 bytes and
// common device-name punctuation inside unquoted non-identity metadata while
// stopping before parameter delimiters (',', '=', ';'), quotes, escapes and controls.
func isApplicationUnquotedValueCharacter(character byte) bool {
	if isApplicationParameterTokenCharacter(character) || character >= 0x80 || character == ' ' {
		return true
	}
	return strings.IndexByte("()/:@[]", character) >= 0
}

// isApplicationParameterTokenCharacter follows RFC 9110 section 5.6.2 tchar;
// delimiters and whitespace cannot hide a subsequent identity parameter.
func isApplicationParameterTokenCharacter(character byte) bool {
	return character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' ||
		character >= '0' && character <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", character) >= 0
}

// parseApplicationQuotedValue returns one decoded quoted-string and the first
// byte after its closing quote. Failure returns the offending byte offset and
// a fixed reason; end-of-input failures use len(value).
func parseApplicationQuotedValue(value string, position int) (string, int, string) {
	if position >= len(value) || value[position] != '"' {
		return "", position, "expected_quote"
	}
	position++
	var builder strings.Builder
	for position < len(value) {
		character := value[position]
		switch {
		case character == '"':
			return builder.String(), position + 1, ""
		case character == '\\':
			position++
			if position >= len(value) || (value[position] != '\\' && value[position] != '"') {
				return "", position, "invalid_escape"
			}
			builder.WriteByte(value[position])
		case character < 0x20 || character == 0x7f:
			return "", position, "control_character"
		default:
			builder.WriteByte(character)
		}
		position++
	}
	return "", position, "unterminated_quote"
}

// validApplicationFieldValue applies field-specific byte bounds and rejects
// surrounding whitespace that would create a second normalized identity.
func validApplicationFieldValue(value string, limit int, allowEmpty bool) bool {
	if value == "" {
		return allowEmpty
	}
	return limit > 0 && len(value) <= limit && strings.TrimSpace(value) == value
}

// applicationFieldLimit keeps the accepted schema immutable and makes empty
// value semantics explicit for UserId and the pre-login Token placeholder.
func applicationFieldLimit(key string, allowNonEmptyToken bool) (limit int, allowEmpty, known bool) {
	switch key {
	case "UserId":
		return maxApplicationUserIDSize, true, true
	case "Client":
		return maxApplicationClientSize, false, true
	case "Device":
		return maxApplicationDeviceSize, false, true
	case "DeviceId":
		return maxApplicationDeviceIDSize, false, true
	case "Version":
		return maxApplicationVersionSize, false, true
	case "Token":
		if allowNonEmptyToken {
			return maxApplicationAuthorizationSize, true, true
		}
		return 0, true, true
	default:
		return 0, false, false
	}
}

// skipOptionalWhitespace accepts only HTTP space and tab between grammar
// tokens; whitespace inside quoted values remains subject to field validation.
func skipOptionalWhitespace(value string, position int) int {
	for position < len(value) && (value[position] == ' ' || value[position] == '\t') {
		position++
	}
	return position
}

// isApplicationKeyCharacter limits field names to the ASCII token subset used
// by the fixed Emby authorization schema.
func isApplicationKeyCharacter(character byte) bool {
	return character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '_' || character == '-'
}
