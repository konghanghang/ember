package playbackgateway

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/services/directplay"
	"github.com/konghang/ember/backend/internal/services/embytoken"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
)

const maxVideoStreamFileNameBytes = 1024

// DirectPlayService is the narrow acceleration boundary used by the Gateway.
// Any returned error affects only optional 115 acceleration and must not decide
// whether a valid Principal may use normal Emby playback.
type DirectPlayService interface {
	ResolveMediaPath(context.Context, directplay.MediaPathResolveRequest) (directplay.RedirectCandidate, error)
}

// PlaybackSessionService updates only Redis leases after Emby accepted a
// previously authenticated Playing/Progress/Stopped event.
type PlaybackSessionService interface {
	HandlePlaybackSessionEvent(context.Context, directplay.PlaybackSessionEvent) (directplay.PlaybackSessionEventResult, error)
}

type videoPathInfo struct {
	ItemID         string
	StreamFileName string
}

type videoRequestInfo struct {
	ItemID         string
	MediaSourceID  string
	PlaySessionID  string
	Container      string
	Accelerated    bool
	OriginalStream bool
	FallbackStage  string
	FallbackReason string
}

type videoDecision struct {
	RequestID          string
	SessionRef         string
	FallbackStartedAt  time.Time
	Decision           string
	Stage              string
	ReasonCode         string
	FallbackSource     string
	FallbackTarget     string
	Method             string
	UserID             string
	MappingID          string
	DeviceID           string
	ClientName         string
	ItemID             string
	MediaSourceID      string
	PlaySessionID      string
	TaskID             string
	Preexisting        bool
	StatusCode         int
	UpstreamStatus     int
	ProxyErrorCode     string
	ProviderOperation  string
	TransferTrigger    string
	ProviderFailure    directplay.FailureContext
	AccountRole        string
	MediaPath          string
	EmbyPathPrefix     string
	SourceRootID       string
	MappedRelativePath string
	LocalReason        string
	LocalSizeVerified  bool
	LocalResult        string
	Routing            directplay.RoutingDiagnostics
	Timing             directplay.TimingDiagnostics
	StartedAt          time.Time
}

// serveVideo chooses exactly one of reject, redirect or transparent Emby
// fallback after ServeHTTP has already resolved a fresh local Principal.
func (gateway *Gateway) serveVideo(
	writer http.ResponseWriter,
	request *http.Request,
	principal embytoken.Principal,
	accessToken string,
	startedAt time.Time,
) {
	gateway.logRequestParamsDebug(request, "video", nil)
	fallbackRequest := request
	fallbackSource := onDemandFallbackSourceClient
	playbackInfoResolved := false
	resolvedMediaPath := ""
	if itemID, mediaSourceID, eligible := onDemandPlaybackInfoCandidate(request, principal); eligible {
		clientRequest := request
		resolveStarted := time.Now()
		gateway.debugf("[PlaybackGateway] level=debug code=playback_info_started requestId=%s itemId=%q", diagnosticRequestID(request.Context()), itemID)
		resolved, reasonCode := gateway.resolvePlaybackInfoOnDemand(request, principal, accessToken, itemID, mediaSourceID)
		gateway.debugf("[PlaybackGateway] level=debug code=playback_info_finished requestId=%s itemId=%q reasonCode=%q durationMs=%d", diagnosticRequestID(request.Context()), itemID, reasonCode, time.Since(resolveStarted).Milliseconds())
		if reasonCode == "" {
			resolvedMediaPath = resolved.MediaSource.MediaPath
			request, playbackInfoResolved = augmentVideoRequestWithPlaybackInfo(request, resolved)
			// Only the observed plain-stream contract repairs Emby's fallback
			// URL. New stream-first shapes must retain the exact client request.
			if playbackInfoResolved && strings.EqualFold(videoPath(clientRequest.URL).StreamFileName, "stream") {
				fallbackRequest, fallbackSource = buildOnDemandEmbyFallbackRequest(
					clientRequest,
					request,
					resolved,
					accessToken,
				)
			}
		} else if reasonCode != "upstream_status" {
			gateway.logger.Printf(
				"[PlaybackGateway] code=playback_info_resolve_failed reasonCode=%s mappingId=%s itemId=%s",
				reasonCode,
				principal.MappingID,
				itemID,
			)
		}
	}
	var containerRecovered bool
	if !playbackInfoResolved {
		request, containerRecovered = gateway.recoverMissingStreamContainer(request, principal)
		fallbackRequest = request
		if containerRecovered {
			fallbackSource = onDemandFallbackSourceContainer
		}
	}
	info := inspectVideoRequest(request)
	if containerRecovered {
		info.Accelerated = false
		info.FallbackStage = "route"
		info.FallbackReason = "container_recovered"
	}
	decision := newVideoDecision(request, info, &principal, startedAt)
	contextSource := "unavailable"
	if info.PlaySessionID != "" {
		contextSource = "client"
	}
	if playbackInfoResolved {
		contextSource = "supplemented"
	}
	gateway.debugf("[PlaybackGateway] level=debug code=video_context_resolved requestId=%s itemRef=%s sessionRef=%s itemId=%q playbackContext=%s", decision.RequestID, diagnosticItemRef(principal, info.ItemID), decision.SessionRef, info.ItemID, contextSource)
	decision.MediaPath = resolvedMediaPath
	if !info.Accelerated {
		decision.Stage = info.FallbackStage
		decision.ReasonCode = info.FallbackReason
		gateway.proxyVideoFallback(writer, fallbackRequest, decision, principal, fallbackSource)
		return
	}

	proof, proofReason := gateway.lookupPlaybackProof(principal, info.ItemID, info.MediaSourceID, info.PlaySessionID)
	if !playbackInfoResolved && (gateway.directPlayService != nil || gateway.localMedia.enabled()) &&
		(proofReason == "playback_proof_expired" || proofReason == "playback_proof_missing") {
		if refreshed, reason, attempted := gateway.revalidatePlaybackProof(request, principal, accessToken, info); attempted {
			if reason == "" {
				proof, proofReason = refreshed, ""
			} else {
				gateway.debugf("[PlaybackGateway] level=debug code=playback_info_revalidation_failed requestId=%s itemRef=%s sessionRef=%s reasonCode=%s",
					decision.RequestID, diagnosticItemRef(principal, info.ItemID), decision.SessionRef, reason)
			}
		}
	}
	if proofReason != "" {
		decision.Stage = "proof"
		decision.ReasonCode = proofReason
		gateway.proxyVideoFallback(writer, fallbackRequest, decision, principal, fallbackSource)
		return
	}
	if info.OriginalStream && !originalStreamProofMatchesRequest(request, proof, info.Container) {
		decision.Stage = "eligibility"
		decision.ReasonCode = "media_not_direct_play"
		gateway.proxyVideoFallback(writer, fallbackRequest, decision, principal, fallbackSource)
		return
	}
	if proof.Container != "" && info.Container != "" && !strings.EqualFold(proof.Container, info.Container) {
		decision.Stage = "eligibility"
		decision.ReasonCode = "media_not_direct_play"
		gateway.proxyVideoFallback(writer, fallbackRequest, decision, principal, fallbackSource)
		return
	}
	if gateway.directPlayService == nil {
		decision.Stage = "eligibility"
		decision.ReasonCode = "direct_play_disabled"
		gateway.serveLocalOrFallback(writer, request, fallbackRequest, decision, principal, fallbackSource, proof)
		return
	}

	decision.MediaPath = proof.Path
	if info.OriginalStream {
		// This branch only accepts the fixed mp4/mkv names, so the diagnostic
		// codes stay bounded while preserving the existing MP4 log contract.
		gateway.debugf("[PlaybackGateway] level=debug code=video_original_%s_accepted requestId=%s sessionRef=%s evidence=local_%s_proof", info.Container, decision.RequestID, decision.SessionRef, info.Container)
	}
	leaseSessionID := info.PlaySessionID
	if proof.intentOriginSession != "" {
		// The internal PlaybackInfo session authorizes the media proof, but
		// clients report events using their original session. Reserve under
		// that verified identity so events work beyond the proof/intent TTL.
		leaseSessionID = proof.intentOriginSession
		decision.PlaySessionID = leaseSessionID
		decision.SessionRef = diagnosticSessionRef(principal, leaseSessionID)
		gateway.debugf("[PlaybackGateway] code=playback_lease_session_bound requestId=%s sessionRef=%s proofSessionRef=%s reasonCode=verified_client_session",
			decision.RequestID, decision.SessionRef, diagnosticSessionRef(principal, proof.PlaySessionID))
	}
	directContext := request.Context()
	if gateway.isDebugEnabled() {
		directContext = directplay.WithStepObserver(directContext, func(step, phase string, elapsedMs int64) {
			gateway.debugf("[PlaybackGateway] level=debug code=direct_play_step requestId=%s sessionRef=%s step=%s phase=%s durationMs=%d", decision.RequestID, decision.SessionRef, step, phase, elapsedMs)
		})
	}
	candidate, err := gateway.directPlayService.ResolveMediaPath(directContext, directplay.MediaPathResolveRequest{
		Path: proof.Path, ClientUserAgent: request.UserAgent(), Method: request.Method,
		UserID: principal.User.ID, MappingID: principal.MappingID, DeviceID: principal.DeviceID, PlaySessionID: leaseSessionID,
		AuthorizeTransfer: func() directplay.TransferAuthorization {
			authorization, trigger := gateway.authorizeVideoTransfer(request.Context(), request.Method, proof, principal)
			decision.TransferTrigger = trigger
			return authorization
		},
	})
	decision.Routing = candidate.Routing
	decision.Timing = candidate.Timing
	if candidate.PathMapping.OriginalPath != "" {
		decision.MediaPath = candidate.PathMapping.OriginalPath
	}
	decision.EmbyPathPrefix = candidate.PathMapping.EmbyPathPrefix
	decision.SourceRootID = candidate.PathMapping.SourceRootID
	decision.MappedRelativePath = candidate.PathMapping.RelativePath
	if status, reasonCode, terminated := directPlayRequestTermination(request, err); terminated {
		decision.Decision = "reject"
		decision.Stage = "direct_play"
		decision.ReasonCode = reasonCode
		decision.StatusCode = status
		writer.WriteHeader(status)
		gateway.logVideoDecision(decision)
		return
	}
	if err != nil {
		failureContext := directplay.InspectFailure(err)
		decision.ProviderOperation = failureContext.ProviderOperation
		decision.ProviderFailure = failureContext
		decision.AccountRole = failureContext.AccountRole
		decision.Stage = "direct_play"
		decision.ReasonCode = directPlayReasonCode(err)
		gateway.serveLocalOrFallback(writer, request, fallbackRequest, decision, principal, fallbackSource, proof)
		return
	}
	if !validRedirectCandidate(candidate) {
		decision.Stage = "direct_play"
		decision.ReasonCode = "provider_protocol"
		gateway.serveLocalOrFallback(writer, request, fallbackRequest, decision, principal, fallbackSource, proof)
		return
	}

	decision.Decision = "redirect"
	decision.Stage = "direct_play"
	decision.ReasonCode = "direct_play_ready"
	decision.TaskID = candidate.TaskID
	decision.Preexisting = candidate.Preexisting
	if candidate.Preexisting && decision.TransferTrigger == "" {
		decision.TransferTrigger = "existing_target"
	}
	decision.StatusCode = http.StatusFound
	gateway.proofs.rememberPlaybackSession(proof, principal)
	sourceType := playbacksource.SourceP115Transfer
	if candidate.Preexisting {
		sourceType = playbacksource.SourceP115Reuse
	}
	gateway.recordPlaybackSource(request.Context(), principal, proof.ItemID, playbacksource.Record{
		Source:       sourceType,
		AccountOwner: candidate.Routing.PlaybackAccountOwner,
		AccountRef:   candidate.PlaybackAccountRef,
		CacheHit:     candidate.DownloadCacheHit(),
	})
	writer.Header().Set("Location", candidate.URL)
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(http.StatusFound)
	gateway.logVideoDecision(decision)
}

// directPlayRequestTermination prevents an already canceled or expired request
// from starting an Emby fallback after DirectPlay exits.
func directPlayRequestTermination(request *http.Request, directPlayErr error) (int, string, bool) {
	requestErr := error(nil)
	if request != nil {
		requestErr = request.Context().Err()
	}
	switch {
	case errors.Is(requestErr, context.DeadlineExceeded), errors.Is(directPlayErr, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "request_deadline_exceeded", true
	case errors.Is(requestErr, context.Canceled), errors.Is(directPlayErr, context.Canceled):
		return statusClientClosedRequest, "request_canceled", true
	default:
		return 0, "", false
	}
}

// proxyVideoFallback delegates the selected client or PlaybackInfo-authorized
// Emby request to the existing proxy; response/error hooks own the final log.
func (gateway *Gateway) proxyVideoFallback(
	writer http.ResponseWriter,
	request *http.Request,
	decision videoDecision,
	principal embytoken.Principal,
	fallbackSource string,
) {
	decision.Decision = "fallback"
	decision.FallbackTarget = "emby"
	decision.FallbackSource = fallbackSource
	decision.FallbackStartedAt = time.Now()
	if decision.ItemID != "" {
		gateway.recordPlaybackSource(request.Context(), principal, decision.ItemID, playbacksource.Record{
			Source: fallbackPlaybackSourceType(decision.MediaPath),
		})
	}
	gateway.debugf("[PlaybackGateway] level=debug code=video_fallback_started requestId=%s sessionRef=%s reasonCode=%s", decision.RequestID, decision.SessionRef, decision.ReasonCode)
	defer func() {
		gateway.debugf("[PlaybackGateway] level=debug code=video_fallback_completed requestId=%s sessionRef=%s upstreamStatus=%d durationMs=%d", decision.RequestID, decision.SessionRef, decision.UpstreamStatus, time.Since(decision.FallbackStartedAt).Milliseconds())
	}()
	routeContext := requestRouteContext{kind: routeVideo, principal: &principal, videoDecision: &decision}
	ctx := context.WithValue(request.Context(), requestRouteContextKey{}, routeContext)
	gateway.proxy.ServeHTTP(writer, request.WithContext(ctx))
}

// observeVideoFallbackResponse records the upstream status without treating a
// chosen fallback path as proof that the client completed playback.
func (gateway *Gateway) observeVideoFallbackResponse(response *http.Response, routeContext requestRouteContext) {
	if routeContext.videoDecision == nil || response == nil {
		return
	}
	decision := *routeContext.videoDecision
	routeContext.videoDecision.UpstreamStatus = response.StatusCode
	gateway.debugf("[PlaybackGateway] level=debug code=video_fallback_headers requestId=%s sessionRef=%s upstreamStatus=%d durationMs=%d", decision.RequestID, decision.SessionRef, response.StatusCode, time.Since(decision.FallbackStartedAt).Milliseconds())
	decision.StatusCode = response.StatusCode
	decision.UpstreamStatus = response.StatusCode
	gateway.logVideoDecision(decision)
}

// rejectVideo emits one fixed local security response and never calls either
// DirectPlay or Emby, because fallback would bypass Ember's identity gate.
func (gateway *Gateway) rejectVideo(writer http.ResponseWriter, request *http.Request, status int, stage, reasonCode string, startedAt time.Time) {
	decision := newVideoDecision(request, inspectVideoRequest(request), nil, startedAt)
	decision.Decision = "reject"
	decision.Stage = stage
	decision.ReasonCode = reasonCode
	decision.StatusCode = status
	writer.WriteHeader(status)
	gateway.logVideoDecision(decision)
}

// inspectVideoRequest accepts explicit static streams or the observed original
// MP4/MKV shapes; those require additional source checks after proof lookup.
// Anything ambiguous stays playable through Emby but never reaches 115.
func inspectVideoRequest(request *http.Request) videoRequestInfo {
	info := videoRequestInfo{FallbackStage: "route", FallbackReason: "request_not_eligible"}
	if request == nil || request.URL == nil {
		return info
	}
	videoPath := videoPath(request.URL)
	info.ItemID = videoPath.ItemID
	if videoPath.ItemID == "" {
		return info
	}
	container, routeAccelerated := acceleratedStreamContainer(videoPath.StreamFileName, request.URL.Query())
	if !routeAccelerated {
		info.FallbackReason = "route_not_accelerated"
		return info
	}
	mediaSourceID, mediaSourceOK := singleBoundedQueryValue(request.URL.Query(), "MediaSourceId", maxProofMediaSourceIDBytes)
	playSessionID, playSessionOK := singleBoundedQueryValue(request.URL.Query(), "PlaySessionId", maxProofPlaySessionIDBytes)
	staticValue, staticOK := singleBoundedQueryValue(request.URL.Query(), "Static", 5)
	info.MediaSourceID = mediaSourceID
	info.PlaySessionID = playSessionID
	info.Container = container
	if !mediaSourceOK || !playSessionOK {
		return info
	}
	if !staticOK || !strings.EqualFold(staticValue, "true") {
		// Only a completely absent Static can use the observed original contract;
		// false, empty and duplicate values retain their existing fallback.
		if queryKeyExistsFold(request.URL.Query(), "Static") || !originalStreamRequestEligible(request, videoPath.StreamFileName) {
			return info
		}
		info.OriginalStream = true
	}
	info.Accelerated = true
	info.FallbackStage = ""
	info.FallbackReason = ""
	return info
}

// originalStreamRequestEligible limits observed no-Static MP4/MKV routes to identity
// parameters. Unknown or transformation options must retain Emby semantics.
func originalStreamRequestEligible(request *http.Request, fileName string) bool {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return false
	}
	switch strings.ToLower(fileName) {
	case "original.mp4", "original.mkv":
	default:
		return false
	}
	query, err := url.ParseQuery(request.URL.RawQuery)
	if err != nil {
		return false
	}
	for key := range query {
		if _, tokenKey := canonicalTokenQueryKey(key); tokenKey {
			// ServeHTTP already requires unambiguous, matching Token carriers.
			continue
		}
		switch strings.ToLower(key) {
		case "mediasourceid", "playsessionid":
			// inspectVideoRequest already validated uniqueness and bounds.
		case "deviceid":
			if _, ok := singleBoundedQueryValue(query, "DeviceId", maxProofDeviceIDBytes); !ok {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// originalStreamProofMatchesRequest checks local container/path consistency
// after identity and DirectPlay proof validation. The new MKV exception requires
// a known positive Size; neither format creates or extends transfer intent.
func originalStreamProofMatchesRequest(request *http.Request, proof PlaybackProof, container string) bool {
	if proof.IsRemote || !proof.SupportsDirectStream || !strings.EqualFold(proof.Container, container) ||
		!strings.EqualFold(path.Ext(proof.Path), "."+container) || (container == "mkv" && proof.Size <= 0) {
		return false
	}
	query := request.URL.Query()
	if queryKeyExistsFold(query, "DeviceId") {
		deviceID, ok := singleBoundedQueryValue(query, "DeviceId", maxProofDeviceIDBytes)
		return ok && deviceID == proof.DeviceID
	}
	return true
}

// videoPath recognizes the three fixed video shapes case-insensitively at one
// exact depth. Escaped, trailing-slash and subtitle variants remain ordinary.
func videoPath(requestURL *url.URL) videoPathInfo {
	if requestURL == nil || requestURL.EscapedPath() != requestURL.Path {
		return videoPathInfo{}
	}
	segments := strings.Split(requestURL.Path, "/")
	if len(segments) != 5 || segments[0] != "" || !strings.EqualFold(segments[1], "emby") || !strings.EqualFold(segments[2], "Videos") ||
		!validProofValue(segments[3], maxProofItemIDBytes, false) ||
		!validProofValue(segments[4], maxVideoStreamFileNameBytes, false) {
		return videoPathInfo{}
	}
	return videoPathInfo{ItemID: segments[3], StreamFileName: segments[4]}
}

// acceleratedStreamContainer rejects manifest containers while extracting the
// original media container from the fixed stream path variants.
func acceleratedStreamContainer(streamFileName string, query url.Values) (string, bool) {
	var container string
	lowerFileName := strings.ToLower(streamFileName)
	switch {
	case lowerFileName == "stream":
		value, ok := singleBoundedQueryValue(query, "Container", maxProofContainerBytes)
		if !ok {
			return "", false
		}
		container = value
	case strings.HasPrefix(lowerFileName, "stream."):
		container = strings.TrimPrefix(lowerFileName, "stream.")
	default:
		container = strings.TrimPrefix(path.Ext(streamFileName), ".")
	}
	container = strings.ToLower(container)
	if !validProofValue(container, maxProofContainerBytes, false) {
		return "", false
	}
	switch container {
	case "m3u8", "mpd", "m4s":
		return container, false
	default:
		return container, true
	}
}

// singleBoundedQueryValue accepts one case-insensitive logical key while
// rejecting duplicate casing variants before values enter proof or log keys.
func singleBoundedQueryValue(values url.Values, key string, maxBytes int) (string, bool) {
	var items []string
	found := false
	for candidateKey, candidateItems := range values {
		if !strings.EqualFold(candidateKey, key) {
			continue
		}
		if found {
			return "", false
		}
		found = true
		items = candidateItems
	}
	if !found || len(items) != 1 || !validProofValue(items[0], maxBytes, false) {
		return "", false
	}
	return items[0], true
}

// validRedirectCandidate applies a final transport-level sanity check to the
// already policy-validated internal DirectPlay result.
func validRedirectCandidate(candidate directplay.RedirectCandidate) bool {
	if !candidate.ExpiresAt.After(time.Now().UTC()) || candidate.ConcurrentOpenLimit < 0 ||
		candidate.URL == "" || strings.ContainsAny(candidate.URL, "\r\n") {
		return false
	}
	location, err := url.Parse(candidate.URL)
	if err != nil || location.Scheme != "https" || location.Host == "" || location.User != nil || location.Fragment != "" {
		return false
	}
	return p115.IsAllowedDownloadHost(strings.ToLower(location.Hostname()))
}

// directPlayReasonCode maps every public DirectPlay error class to the fixed
// fallback log contract without exposing wrapped Provider error text.
func directPlayReasonCode(err error) string {
	switch {
	case errors.Is(err, directplay.ErrInvalidRequest):
		return "invalid_request"
	case errors.Is(err, directplay.ErrPathNotMapped):
		return "path_not_mapped"
	case errors.Is(err, directplay.ErrAccountUnavailable):
		return "account_unavailable"
	case errors.Is(err, directplay.ErrPersonalAccountMissing):
		return "personal_account_missing"
	case errors.Is(err, directplay.ErrSeatUnavailable):
		return "seat_unavailable"
	case errors.Is(err, directplay.ErrUserConcurrencyExceeded):
		return "user_concurrency_exceeded"
	case errors.Is(err, directplay.ErrAccountConcurrencyExceeded):
		return "account_concurrency_exceeded"
	case errors.Is(err, directplay.ErrRedisUnavailable):
		return "redis_unavailable"
	case errors.Is(err, directplay.ErrHeadLeaseMissing):
		return "head_lease_missing"
	case errors.Is(err, directplay.ErrPlaybackRouteChanged):
		return "playback_route_changed"
	case errors.Is(err, directplay.ErrPlaybackLeaseLost):
		return "playback_lease_lost"
	case errors.Is(err, directplay.ErrPlaybackResolveTimeout):
		return "playback_resolve_timeout"
	case errors.Is(err, directplay.ErrSourceReadTimeout):
		return "source_read_timeout"
	case errors.Is(err, directplay.ErrTransferQuotaExceeded):
		return "transfer_quota_exceeded"
	case errors.Is(err, directplay.ErrCompatibilityQuotaExceeded):
		return "compatibility_quota_exceeded"
	case errors.Is(err, directplay.ErrPlaybackIntentRequired):
		return "playback_intent_required"
	case errors.Is(err, directplay.ErrTransferQuotaCommitFailed):
		return "transfer_quota_commit_failed"
	case errors.Is(err, directplay.ErrAccountsSame):
		return "accounts_same"
	case errors.Is(err, directplay.ErrProviderUnavailable):
		return "provider_unavailable"
	case errors.Is(err, directplay.ErrRapidUploadUnavailable):
		return "rapid_upload_unavailable"
	case errors.Is(err, directplay.ErrTargetUnavailable):
		return "target_unavailable"
	case errors.Is(err, directplay.ErrFileUnavailable):
		return "file_unavailable"
	case errors.Is(err, directplay.ErrDownloadIncompatible):
		return "download_incompatible"
	case errors.Is(err, directplay.ErrStoreUnavailable):
		return "store_unavailable"
	case errors.Is(err, directplay.ErrLockUnavailable):
		return "lock_unavailable"
	default:
		return "provider_protocol"
	}
}

// videoPrincipalRejection maps local identity and user-state failures to fixed
// reject status, stage and reason values.
func videoPrincipalRejection(err error) (int, string, string) {
	switch {
	case errors.Is(err, embytoken.ErrTokenRevoked):
		return http.StatusUnauthorized, "identity", "token_revoked"
	case errors.Is(err, embytoken.ErrIdentityMismatch):
		return http.StatusUnauthorized, "identity", "identity_mismatch"
	case errors.Is(err, embytoken.ErrInvalidInput), errors.Is(err, embytoken.ErrTokenNotFound):
		return http.StatusUnauthorized, "identity", "token_unmapped"
	case errors.Is(err, embytoken.ErrUserExpired):
		return http.StatusForbidden, "user_state", "user_expired"
	case errors.Is(err, embytoken.ErrUserUnavailable):
		return http.StatusForbidden, "user_state", "user_unavailable"
	default:
		return http.StatusServiceUnavailable, "identity", "identity_store_unavailable"
	}
}

// newVideoDecision copies only bounded identifiers into one request-scoped log
// record and carries the original request start for end-to-end decision timing.
func newVideoDecision(request *http.Request, info videoRequestInfo, principal *embytoken.Principal, startedAt time.Time) videoDecision {
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	decision := videoDecision{
		ItemID: info.ItemID, MediaSourceID: info.MediaSourceID, PlaySessionID: info.PlaySessionID,
		StartedAt: startedAt,
	}
	if request != nil {
		decision.Method = request.Method
		decision.RequestID = diagnosticRequestID(request.Context())
	}
	if principal != nil {
		decision.SessionRef = diagnosticSessionRef(*principal, info.PlaySessionID)
		decision.UserID = principal.User.ID
		decision.MappingID = principal.MappingID
		decision.DeviceID = principal.DeviceID
		decision.ClientName = principal.ClientName
	}
	return decision
}

// logVideoDecision writes one outcome-specific request record whose leading
// fields state the human-readable result before the detailed diagnostics.
// Tokens, Cookies, signed URLs, response bodies and raw errors never enter it.
func (gateway *Gateway) logVideoDecision(decision videoDecision) {
	duration := time.Since(decision.StartedAt).Milliseconds()
	if duration < 0 {
		duration = 0
	}
	fields := videoDecisionHeadline(decision)
	fields = appendOptionalLogField(fields, "requestId", decision.RequestID, false)
	fields = appendOptionalLogField(fields, "sessionRef", decision.SessionRef, false)
	fields = appendVideoDecisionContext(fields, decision, duration)
	gateway.logger.Print(strings.Join(fields, " "))
}

// videoDecisionHeadline puts the human and machine-readable outcome before
// request identifiers. Intent policy skips are distinct from Provider errors;
// fallback status and severity still describe the actual upstream response.
func videoDecisionHeadline(decision videoDecision) []string {
	fields := []string{"[PlaybackGateway]"}
	if decision.ProxyErrorCode == "request_canceled" && decision.StatusCode == statusClientClosedRequest {
		return append(fields, "level=info", "code=playback_canceled", "message="+strconv.Quote("播放请求已取消"), "result=canceled", "statusCode=499")
	}
	switch decision.Decision {
	case "redirect":
		targetState := "created"
		if decision.Preexisting {
			targetState = "reused"
		}
		fields = append(fields,
			"level=info", "code=direct_play_redirect", "message="+strconv.Quote("115直链成功"),
			"result=success", "statusCode="+strconv.Itoa(decision.StatusCode), "target=p115",
			"targetState="+targetState,
		)
	case "fallback":
		fallbackResult := requestOutcome(decision.StatusCode)
		message := "Emby已返回回退响应头"
		level := "info"
		if fallbackResult != "success" {
			fallbackResult = "failure"
			message = "Emby回退失败"
			level = "warn"
		}
		code := "playback_fallback"
		directPlayResult := "failure"
		if decision.Stage == "direct_play" {
			code = "direct_play_fallback"
			if decision.ReasonCode == "playback_intent_required" {
				directPlayResult = "skipped"
				message = "无起播许可，跳过新增转存；" + message
			} else {
				message = "115直链失败，" + message
			}
		}
		fields = append(fields, "level="+level, "code="+code, "message="+strconv.Quote(message))
		if decision.Stage == "direct_play" {
			fields = append(fields, "directPlayResult="+directPlayResult)
		}
		fields = append(fields,
			"fallbackResult="+fallbackResult,
			"statusCode="+strconv.Itoa(decision.StatusCode),
		)
	case "local":
		// 响应头发出后的中断不改变状态码，需按传输结果判定失败。
		result := requestOutcome(decision.StatusCode)
		if result != "success" || decision.LocalResult == "interrupted" {
			result = "failure"
		}
		level := "info"
		if result == "failure" {
			level = "warn"
		}
		fields = append(fields,
			"level="+level, "code=local_media_served", "message="+strconv.Quote("本地硬盘播放"),
			"result="+result, "statusCode="+strconv.Itoa(decision.StatusCode), "target=local",
		)
	case "reject":
		fields = append(fields,
			"level=warn", "code=playback_rejected", "message="+strconv.Quote("播放请求已拒绝"),
			"result=rejected", "statusCode="+strconv.Itoa(decision.StatusCode),
		)
	default:
		fields = append(fields,
			"level=warn", "code=playback_decision_unknown", "message="+strconv.Quote("播放决策异常"),
			"result=unknown", "statusCode="+strconv.Itoa(decision.StatusCode),
		)
	}
	return fields
}

// appendVideoDecisionContext 添加决策所需诊断与脱敏拒绝主机名，省略无关的空字段。
func appendVideoDecisionContext(fields []string, decision videoDecision, duration int64) []string {
	fields = append(fields,
		"decision="+decision.Decision,
		"stage="+decision.Stage,
		"reasonCode="+decision.ReasonCode,
	)
	fields = appendOptionalLogField(fields, "fallbackSource", decision.FallbackSource, false)
	fields = appendOptionalLogField(fields, "fallbackTarget", decision.FallbackTarget, false)
	fields = appendOptionalLogField(fields, "providerOperation", decision.ProviderOperation, false)
	fields = appendOptionalLogField(fields, "transferTrigger", decision.TransferTrigger, false)
	fields = appendOptionalLogField(fields, "localReason", decision.LocalReason, false)
	if decision.Decision == "local" {
		fields = append(fields, "sizeVerified="+strconv.FormatBool(decision.LocalSizeVerified))
		fields = appendOptionalLogField(fields, "localResult", decision.LocalResult, false)
	}
	fields = append(fields, decision.ProviderFailure.ProviderDetail.LogFields()...)
	if decision.Decision == "fallback" && decision.UpstreamStatus > 0 {
		fields = append(fields, "fallbackPhase=response_headers")
		if !decision.FallbackStartedAt.IsZero() {
			fields = append(fields, "fallbackHeadersMs="+strconv.FormatInt(time.Since(decision.FallbackStartedAt).Milliseconds(), 10))
		}
	}
	fields = appendOptionalLogField(fields, "accountRole", decision.AccountRole, false)
	fields = appendOptionalLogField(fields, "method", decision.Method, false)
	fields = appendOptionalLogField(fields, "userId", decision.UserID, true)
	fields = appendOptionalLogField(fields, "mappingId", decision.MappingID, true)
	fields = appendOptionalLogField(fields, "deviceId", decision.DeviceID, true)
	fields = appendOptionalLogField(fields, "clientName", decision.ClientName, true)
	fields = appendOptionalLogField(fields, "itemId", decision.ItemID, true)
	fields = appendOptionalLogField(fields, "mediaSourceId", decision.MediaSourceID, true)
	fields = appendOptionalLogField(fields, "taskId", decision.TaskID, true)
	if decision.Decision == "redirect" {
		fields = append(fields, "preexisting="+strconv.FormatBool(decision.Preexisting))
	}
	if decision.UpstreamStatus > 0 {
		fields = append(fields, "upstreamStatus="+strconv.Itoa(decision.UpstreamStatus))
	}
	fields = appendOptionalLogField(fields, "proxyErrorCode", decision.ProxyErrorCode, false)
	fields = appendOptionalLogField(fields, "mediaPath", decision.MediaPath, true)
	fields = appendOptionalLogField(fields, "embyPathPrefix", decision.EmbyPathPrefix, true)
	fields = appendOptionalLogField(fields, "sourceRootId", decision.SourceRootID, true)
	fields = appendOptionalLogField(fields, "mappedRelativePath", decision.MappedRelativePath, true)
	fields = appendRoutingDecisionContext(fields, decision.Routing)
	fields = append(fields, decision.Timing.LogFields()...)
	fields = append(fields, "durationMs="+strconv.FormatInt(duration, 10))
	return fields
}

// appendRoutingDecisionContext exposes only fixed routing labels and aggregate
// counters. Provider identities, session fingerprints and Redis keys never
// cross the DirectPlay-to-Gateway diagnostic boundary.
func appendRoutingDecisionContext(fields []string, routing directplay.RoutingDiagnostics) []string {
	if !routing.Routed {
		return fields
	}
	playbackMode := string(routing.PlaybackMode)
	if playbackMode == "personal" || playbackMode == "system" {
		fields = append(fields, "playbackMode="+playbackMode)
	}
	if routing.PlaybackAccountOwner == "shared" || routing.PlaybackAccountOwner == "current_user" || routing.PlaybackAccountOwner == "seat_host" {
		fields = append(fields, "playbackAccountOwner="+routing.PlaybackAccountOwner)
	}
	if routing.AccountLimitsAvailable {
		fields = append(fields,
			"accountConfiguredStreamLimit="+strconv.Itoa(routing.ConfiguredMaxConcurrentStreams),
			"accountEffectiveStreamLimit="+strconv.Itoa(routing.EffectiveMaxConcurrentStreams),
		)
	}
	inTeam := routing.SeatRole == "host" || routing.SeatRole == "passenger"
	if inTeam {
		fields = append(fields, "seatRole="+routing.SeatRole)
		if routing.UserStreamLimit > 0 {
			fields = append(fields, "userStreamLimit="+strconv.Itoa(routing.UserStreamLimit))
		}
	}
	if playbackMode == "personal" || inTeam {
		fields = append(fields, "simultaneousStreamLimit="+strconv.Itoa(routing.SimultaneousStreamLimit))
	}
	if routing.LeaseUsageAvailable {
		fields = append(fields,
			"accountReservedStreams="+strconv.Itoa(routing.AccountUsage.ReservedStreams),
			"accountActiveStreams="+strconv.Itoa(routing.AccountUsage.ActiveStreams),
			"accountOccupiedStreams="+strconv.Itoa(routing.AccountUsage.OccupiedStreams),
			"userReservedStreams="+strconv.Itoa(routing.UserUsage.ReservedStreams),
			"userActiveStreams="+strconv.Itoa(routing.UserUsage.ActiveStreams),
			"userOccupiedStreams="+strconv.Itoa(routing.UserUsage.OccupiedStreams),
		)
	}
	if routing.TransferChecked && routing.TransferUsageAvailable {
		fields = append(fields,
			"transferHourlyUsed="+strconv.Itoa(routing.TransferUsage.HourlyUsed),
			"transferHourlyLimit="+strconv.Itoa(routing.TransferHourlyLimit),
			"transferDailyUsed="+strconv.Itoa(routing.TransferUsage.DailyUsed),
			"transferDailyLimit="+strconv.Itoa(routing.TransferDailyLimit),
		)
	}
	return fields
}

// appendOptionalLogField omits meaningless empty values while preserving
// quoted output for identifiers and the explicitly authorized media paths.
func appendOptionalLogField(fields []string, key, value string, quoted bool) []string {
	if value == "" {
		return fields
	}
	if quoted {
		value = strconv.Quote(value)
	}
	return append(fields, key+"="+value)
}
