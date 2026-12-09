package playbackgateway

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/konghang/ember/backend/internal/services/embytoken"
)

// TestGatewayAcceptsUnquotedAndEmptyApplicationToken verifies that protected
// routes accept unquoted/empty embedded Token values emitted by real Emby
// clients while still rejecting conflicting or single/percent-quoted tokens.
func TestGatewayAcceptsUnquotedAndEmptyApplicationToken(t *testing.T) {
	tests := []struct {
		name        string
		authHeader  string
		directToken string
		wantStatus  int
		wantReason  string
	}{
		{
			name:       "unquoted embedded token only",
			authHeader: `MediaBrowser Token=` + fixtureAccessToken + `, Client="SenPlayer", Device="iPhone", DeviceId="dev-1", Version="6.2.0"`,
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "unquoted embedded token matches direct token",
			authHeader:  `MediaBrowser Token=` + fixtureAccessToken + `, Client="SenPlayer"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "empty unquoted token before comma with direct token",
			authHeader:  `MediaBrowser Token=, Client="SenPlayer", Device="iPhone"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "empty unquoted token at end with direct token",
			authHeader:  `MediaBrowser Client="SenPlayer", Token=`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "unquoted embedded token conflicts with direct token",
			authHeader:  `MediaBrowser Token=other-token, Client="SenPlayer"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_ambiguous",
		},
		{
			name:        "single quoted token still rejected",
			authHeader:  `Emby Token='` + fixtureAccessToken + `'`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_invalid",
		},
		{
			name:        "percent encoded quote token still rejected",
			authHeader:  `Emby Token=%22` + fixtureAccessToken + `%22`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_invalid",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			store := &fakeTokenService{principal: fixturePrincipal()}
			gateway := newTestGateway(t, "http://upstream.invalid", store, &logs)
			upstreamCalls := 0
			gateway.proxy.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				upstreamCalls++
				return &http.Response{
					StatusCode: http.StatusNoContent,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    request,
				}, nil
			})

			request := httptest.NewRequest(http.MethodGet, "/emby/System/Info", nil)
			request.Header.Set(embyAuthorizationHeader, test.authHeader)
			if test.directToken != "" {
				request.Header.Set(accessTokenHeader, test.directToken)
			}
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status=%d, want %d; logs=%s", response.Code, test.wantStatus, logs.String())
			}
			_, resolved := store.snapshot()
			if test.wantStatus == http.StatusNoContent {
				if upstreamCalls != 1 || len(resolved) != 1 || resolved[0] != fixtureAccessToken {
					t.Fatalf("upstreamCalls=%d resolved=%v, want 1 call with fixture token", upstreamCalls, resolved)
				}
			} else {
				if upstreamCalls != 0 || len(resolved) != 0 {
					t.Fatalf("rejected request reached upstream=%d resolved=%d", upstreamCalls, len(resolved))
				}
				if test.wantReason != "" && !strings.Contains(logs.String(), test.wantReason) {
					t.Fatalf("logs=%q, want %s", logs.String(), test.wantReason)
				}
			}
			assertSecretsAbsent(t, logs.String(), fixtureAccessToken, "other-token")
		})
	}
}

// TestGatewayAcceptsConsistentDualApplicationHeaders verifies that clients
// sending both Authorization and X-Emby-Authorization are accepted when their
// embedded tokens agree (or are absent), while conflicting or malformed
// multi-header combinations remain fail-closed.
func TestGatewayAcceptsConsistentDualApplicationHeaders(t *testing.T) {
	tests := []struct {
		name       string
		headers    http.Header
		wantStatus int
		wantReason string
	}{
		{
			name: "matching embedded tokens across Authorization and X-Emby-Authorization",
			headers: http.Header{
				accessTokenHeader:           {fixtureAccessToken},
				standardAuthorizationHeader: {`Emby Client="Infuse", Token="` + fixtureAccessToken + `"`},
				embyAuthorizationHeader:     {`MediaBrowser Client="Infuse", Token="` + fixtureAccessToken + `"`},
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "both application headers omit token while X-Emby-Token supplies identity",
			headers: http.Header{
				accessTokenHeader:           {fixtureAccessToken},
				standardAuthorizationHeader: {`Emby Client="Infuse", Device="iPhone"`},
				embyAuthorizationHeader:     {`MediaBrowser Client="Infuse", Device="iPhone"`},
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "conflicting embedded tokens across dual headers rejected",
			headers: http.Header{
				accessTokenHeader:           {fixtureAccessToken},
				standardAuthorizationHeader: {`Emby Client="Infuse", Token="` + fixtureAccessToken + `"`},
				embyAuthorizationHeader:     {`MediaBrowser Client="Infuse", Token="other-token"`},
			},
			wantStatus: http.StatusUnauthorized,
			wantReason: "reasonCode=token_ambiguous",
		},
		{
			name: "one valid and one malformed application header rejected",
			headers: http.Header{
				accessTokenHeader:           {fixtureAccessToken},
				standardAuthorizationHeader: {`Emby Client="Infuse", Token="` + fixtureAccessToken + `"`},
				embyAuthorizationHeader:     {`MediaBrowser Client="unterminated`},
			},
			wantStatus: http.StatusUnauthorized,
			wantReason: "reasonCode=token_invalid",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			store := &fakeTokenService{principal: fixturePrincipal()}
			gateway := newTestGateway(t, "http://upstream.invalid", store, &logs)
			upstreamCalls := 0
			gateway.proxy.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				upstreamCalls++
				return &http.Response{
					StatusCode: http.StatusNoContent,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    request,
				}, nil
			})

			request := httptest.NewRequest(http.MethodGet, "/emby/Users/u1/Items/Resume", nil)
			request.Header = test.headers.Clone()
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status=%d, want %d; logs=%s", response.Code, test.wantStatus, logs.String())
			}
			_, resolved := store.snapshot()
			if test.wantStatus == http.StatusNoContent {
				if upstreamCalls != 1 || len(resolved) != 1 || resolved[0] != fixtureAccessToken {
					t.Fatalf("upstreamCalls=%d resolved=%v", upstreamCalls, resolved)
				}
			} else {
				if upstreamCalls != 0 || len(resolved) != 0 {
					t.Fatalf("rejected request reached upstream=%d resolved=%d", upstreamCalls, len(resolved))
				}
				if test.wantReason != "" && !strings.Contains(logs.String(), test.wantReason) {
					t.Fatalf("logs=%q, want %s", logs.String(), test.wantReason)
				}
			}
			assertSecretsAbsent(t, logs.String(), fixtureAccessToken, "other-token")
		})
	}
}

// TestGatewayAuthenticationAcceptsDualMetadataCarriers verifies that login
// requests carrying both an application header and query metadata use the
// consistent or valid carrier without emitting false ambiguity diagnostics,
// while conflicting valid carriers still report ambiguity.
func TestGatewayAuthenticationAcceptsDualMetadataCarriers(t *testing.T) {
	matchingQuery := func() url.Values {
		return url.Values{
			"X-Emby-Client":         {"Infuse"},
			"X-Emby-Device-Name":    {"iPhone"},
			"X-Emby-Device-Id":      {"device-1"},
			"X-Emby-Client-Version": {"8.0"},
		}
	}
	hillsStyleQuery := func() url.Values {
		values := matchingQuery()
		values.Set("X-Emby-Authorization", fixtureApplicationAuthorization)
		return values
	}
	conflictingQuery := func() url.Values {
		values := matchingQuery()
		values.Set("X-Emby-Device-Id", "different-device")
		return values
	}

	tests := []struct {
		name          string
		query         url.Values
		header        string
		wantAmbiguous bool
		wantDeviceID  string
		wantClient    string
	}{
		{
			name:          "header and matching query",
			query:         matchingQuery(),
			header:        fixtureApplicationAuthorization,
			wantAmbiguous: false,
			wantDeviceID:  "device-1",
			wantClient:    "Infuse",
		},
		{
			name:          "header and query with X-Emby-Authorization query param",
			query:         hillsStyleQuery(),
			header:        fixtureApplicationAuthorization,
			wantAmbiguous: false,
			wantDeviceID:  "device-1",
			wantClient:    "Infuse",
		},
		{
			name:          "header and conflicting query metadata",
			query:         conflictingQuery(),
			header:        fixtureApplicationAuthorization,
			wantAmbiguous: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			store := &fakeTokenService{}
			gateway := newTestGateway(t, "http://upstream.invalid", store, &logs)
			gateway.proxy.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				body := `{"User":{"Id":"emby-user-1"},"ServerId":"server-1","AccessToken":"` + fixtureAccessToken + `"}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    request,
				}, nil
			})

			request := httptest.NewRequest(http.MethodPost, authenticationPath+"?"+test.query.Encode(), strings.NewReader(`{"Username":"user","Pw":"pass"}`))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(embyAuthorizationHeader, test.header)
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("status=%d, want 200", response.Code)
			}
			hasAmbiguous := strings.Contains(logs.String(), "reasonCode=application_metadata_ambiguous")
			if hasAmbiguous != test.wantAmbiguous {
				t.Fatalf("hasAmbiguous=%t, want %t; logs=%s", hasAmbiguous, test.wantAmbiguous, logs.String())
			}
			recorded, _ := store.snapshot()
			if len(recorded) != 1 {
				t.Fatalf("recorded=%d, want 1", len(recorded))
			}
			if !test.wantAmbiguous && (recorded[0].DeviceID != test.wantDeviceID || recorded[0].ClientName != test.wantClient) {
				t.Fatalf("metadata=(%q,%q), want (%q,%q)", recorded[0].DeviceID, recorded[0].ClientName, test.wantDeviceID, test.wantClient)
			}
		})
	}
}

// TestGatewayLogsStructuredReasonCodeForTokenAndMappingErrors verifies that
// token resolution rejections and authentication mapping failures emit stable
// non-sensitive reasonCode labels alongside code and errorType.
func TestGatewayLogsStructuredReasonCodeForTokenAndMappingErrors(t *testing.T) {
	resolveTests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantReason string
	}{
		{name: "token not found", err: embytoken.ErrTokenNotFound, wantStatus: http.StatusUnauthorized, wantCode: "code=token_rejected", wantReason: "reasonCode=token_not_found"},
		{name: "token revoked", err: embytoken.ErrTokenRevoked, wantStatus: http.StatusUnauthorized, wantCode: "code=token_rejected", wantReason: "reasonCode=token_revoked"},
		{name: "user expired", err: embytoken.ErrUserExpired, wantStatus: http.StatusForbidden, wantCode: "code=user_rejected", wantReason: "reasonCode=user_expired"},
		{name: "user unavailable", err: embytoken.ErrUserUnavailable, wantStatus: http.StatusForbidden, wantCode: "code=user_rejected", wantReason: "reasonCode=user_unavailable"},
		{name: "store unavailable", err: embytoken.ErrStoreUnavailable, wantStatus: http.StatusServiceUnavailable, wantCode: "code=token_store_unavailable", wantReason: "reasonCode=store_unavailable"},
	}
	for _, test := range resolveTests {
		t.Run("resolve/"+test.name, func(t *testing.T) {
			var logs bytes.Buffer
			store := &fakeTokenService{resolveErr: test.err}
			gateway := newTestGateway(t, "http://upstream.invalid", store, &logs)

			request := httptest.NewRequest(http.MethodGet, "/emby/System/Info", nil)
			request.Header.Set(accessTokenHeader, fixtureAccessToken)
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status=%d, want %d", response.Code, test.wantStatus)
			}
			if !strings.Contains(logs.String(), test.wantCode) || !strings.Contains(logs.String(), test.wantReason) {
				t.Fatalf("logs=%q, want %s and %s", logs.String(), test.wantCode, test.wantReason)
			}
		})
	}

	mappingTests := []struct {
		name       string
		err        error
		wantReason string
	}{
		{name: "user not found", err: embytoken.ErrUserNotFound, wantReason: "reasonCode=user_not_found"},
		{name: "user unavailable", err: embytoken.ErrUserUnavailable, wantReason: "reasonCode=user_unavailable"},
		{name: "server mismatch", err: embytoken.ErrServerMismatch, wantReason: "reasonCode=server_mismatch"},
	}
	for _, test := range mappingTests {
		t.Run("mapping/"+test.name, func(t *testing.T) {
			var logs bytes.Buffer
			store := &fakeTokenService{recordErr: test.err}
			gateway := newTestGateway(t, "http://upstream.invalid", store, &logs)
			gateway.proxy.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				body := `{"User":{"Id":"emby-user-1"},"ServerId":"server-1","AccessToken":"` + fixtureAccessToken + `"}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(body)),
					Request:    request,
				}, nil
			})

			request := httptest.NewRequest(http.MethodPost, authenticationPath, strings.NewReader(`{"Username":"user","Pw":"pass"}`))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(embyAuthorizationHeader, fixtureApplicationAuthorization)
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("status=%d, want 200", response.Code)
			}
			if !strings.Contains(logs.String(), "code=authentication_mapping_failed") || !strings.Contains(logs.String(), test.wantReason) {
				t.Fatalf("logs=%q, want authentication_mapping_failed and %s", logs.String(), test.wantReason)
			}
		})
	}
}

// TestGatewayAcceptsCommaJoinedApplicationSchemes verifies that a single
// application authorization header containing comma-joined MediaBrowser/Emby
// segments is accepted while duplicate tokens, unknown schemes and malformed
// segments remain fail-closed.
func TestGatewayAcceptsCommaJoinedApplicationSchemes(t *testing.T) {
	tests := []struct {
		name        string
		authHeader  string
		directToken string
		wantStatus  int
		wantReason  string
	}{
		{
			name:        "MediaBrowser token joined with Emby metadata",
			authHeader:  `MediaBrowser Token="` + fixtureAccessToken + `", Emby UserId="u1", Client="App", Device="Phone", DeviceId="dev-1", Version="1.0"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:       "MediaBrowser token joined with Emby metadata without direct token",
			authHeader: `MediaBrowser Token="` + fixtureAccessToken + `", Emby UserId="u1", Client="App", Device="Phone", DeviceId="dev-1", Version="1.0"`,
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "Emby metadata joined with MediaBrowser token",
			authHeader: `Emby UserId="u1", Client="App", Device="Phone", DeviceId="dev-1", Version="1.0", MediaBrowser Token="` + fixtureAccessToken + `"`,
			wantStatus: http.StatusNoContent,
		},
		{
			name:        "duplicate token across comma-joined segments rejected",
			authHeader:  `MediaBrowser Token="` + fixtureAccessToken + `", Emby Token="other-token", Client="App"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_invalid",
		},
		{
			name:        "unknown scheme after comma rejected",
			authHeader:  `MediaBrowser Token="` + fixtureAccessToken + `", Bearer UserId="u1"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_invalid",
		},
		{
			name:        "trailing bare scheme after comma rejected",
			authHeader:  `MediaBrowser Token="` + fixtureAccessToken + `", Emby `,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_invalid",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			store := &fakeTokenService{principal: fixturePrincipal()}
			gateway := newTestGateway(t, "http://upstream.invalid", store, &logs)
			upstreamCalls := 0
			gateway.proxy.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				upstreamCalls++
				return &http.Response{
					StatusCode: http.StatusNoContent,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    request,
				}, nil
			})

			request := httptest.NewRequest(http.MethodGet, "/emby/Users/u1/Items", nil)
			request.Header.Set(embyAuthorizationHeader, test.authHeader)
			if test.directToken != "" {
				request.Header.Set(accessTokenHeader, test.directToken)
			}
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status=%d, want %d; logs=%s", response.Code, test.wantStatus, logs.String())
			}
			_, resolved := store.snapshot()
			if test.wantStatus == http.StatusNoContent {
				if upstreamCalls != 1 || len(resolved) != 1 || resolved[0] != fixtureAccessToken {
					t.Fatalf("upstreamCalls=%d resolved=%v", upstreamCalls, resolved)
				}
			} else {
				if upstreamCalls != 0 || len(resolved) != 0 {
					t.Fatalf("rejected request reached upstream=%d resolved=%d", upstreamCalls, len(resolved))
				}
				if test.wantReason != "" && !strings.Contains(logs.String(), test.wantReason) {
					t.Fatalf("logs=%q, want %s", logs.String(), test.wantReason)
				}
			}
			assertSecretsAbsent(t, logs.String(), fixtureAccessToken, "other-token")
		})
	}
}

// TestGatewayAcceptsEscapedCommaApplicationSeparator verifies that clients
// such as VidHub emitting backslash-escaped commas ("\,") between application
// authorization parameters are accepted while conflicting tokens, trailing
// separators and stray backslashes remain fail-closed.
func TestGatewayAcceptsEscapedCommaApplicationSeparator(t *testing.T) {
	tests := []struct {
		name        string
		authHeader  string
		directToken string
		wantStatus  int
		wantReason  string
	}{
		{
			name:        "vidhub escaped comma fields with direct token",
			authHeader:  `Emby UserId="emby-user-1"\, Client="VidHub"\, Device="iPhone"\, DeviceId="dev-1"\, Version="3.0.4"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "escaped comma fields with matching embedded token",
			authHeader:  `Emby UserId="emby-user-1"\, Client="VidHub"\, Token="` + fixtureAccessToken + `"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "escaped comma fields with conflicting embedded token rejected",
			authHeader:  `Emby UserId="emby-user-1"\, Client="VidHub"\, Token="other-token"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_ambiguous",
		},
		{
			name:        "trailing escaped comma rejected",
			authHeader:  `Emby Client="VidHub"\,`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_invalid",
		},
		{
			name:        "stray backslash separator rejected",
			authHeader:  `Emby Client="VidHub"\ Device="iPhone"`,
			directToken: fixtureAccessToken,
			wantStatus:  http.StatusUnauthorized,
			wantReason:  "reasonCode=token_invalid",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			store := &fakeTokenService{principal: fixturePrincipal()}
			gateway := newTestGateway(t, "http://upstream.invalid", store, &logs)
			upstreamCalls := 0
			gateway.proxy.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				upstreamCalls++
				return &http.Response{
					StatusCode: http.StatusNoContent,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    request,
				}, nil
			})

			request := httptest.NewRequest(http.MethodGet, "/emby/Items/1031627/Images/Logo", nil)
			request.Header.Set(embyAuthorizationHeader, test.authHeader)
			if test.directToken != "" {
				request.Header.Set(accessTokenHeader, test.directToken)
			}
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status=%d, want %d; logs=%s", response.Code, test.wantStatus, logs.String())
			}
			_, resolved := store.snapshot()
			if test.wantStatus == http.StatusNoContent {
				if upstreamCalls != 1 || len(resolved) != 1 || resolved[0] != fixtureAccessToken {
					t.Fatalf("upstreamCalls=%d resolved=%v", upstreamCalls, resolved)
				}
			} else {
				if upstreamCalls != 0 || len(resolved) != 0 {
					t.Fatalf("rejected request reached upstream=%d resolved=%d", upstreamCalls, len(resolved))
				}
				if test.wantReason != "" && !strings.Contains(logs.String(), test.wantReason) {
					t.Fatalf("logs=%q, want %s", logs.String(), test.wantReason)
				}
			}
			assertSecretsAbsent(t, logs.String(), fixtureAccessToken, "other-token")
		})
	}

	metadata, ok := extractApplicationMetadata(http.Header{
		embyAuthorizationHeader: {`Emby UserId="emby-user-1"\, Client="VidHub"\, Device="iPhone"\, DeviceId="dev-1"\, Version="3.0.4"`},
	})
	if !ok || metadata.ClientName != "VidHub" || metadata.DeviceID != "dev-1" {
		t.Fatalf("metadata=%+v ok=%v, want VidHub/dev-1", metadata, ok)
	}
}
