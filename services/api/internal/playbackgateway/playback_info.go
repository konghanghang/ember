package playbackgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/konghang/ember/backend/internal/services/directplay"
	"github.com/konghang/ember/backend/internal/services/embytoken"
)

const (
	defaultPlaybackInfoRequestMaxSize  = int64(1 << 20)
	defaultPlaybackInfoResponseMaxSize = int64(2 << 20)
	maxPlaybackInfoMediaSources        = 64
	maxPlaybackInfoWarmSources         = 2
)

// directPlaySourceWarmer 是 DirectPlay 可选的只读预热能力；未实现时 PlaybackInfo 行为不变。
type directPlaySourceWarmer interface {
	WarmSource(context.Context, directplay.SourceWarmRequest) bool
}

type playbackInfoRequestPayload struct {
	UserID string `json:"UserId"`
}

type playbackInfoResponsePayload struct {
	MediaSources  []playbackInfoMediaSource `json:"MediaSources"`
	PlaySessionID string                    `json:"PlaySessionId"`
	ErrorCode     string                    `json:"ErrorCode"`
}

type playbackInfoMediaSource struct {
	ID                   string `json:"Id"`
	ItemID               string `json:"ItemId"`
	Path                 string `json:"Path"`
	Container            string `json:"Container"`
	DirectStreamURL      string `json:"DirectStreamUrl"`
	AddAPIKeyToDirectURL bool   `json:"AddApiKeyToDirectStreamUrl"`
	Size                 *int64 `json:"Size"`
	IsRemote             bool   `json:"IsRemote"`
	SupportsDirectPlay   bool   `json:"SupportsDirectPlay"`
	SupportsDirectStream bool   `json:"SupportsDirectStream"`
	SupportsTranscoding  bool   `json:"SupportsTranscoding"`
}

type playbackInfoMediaSourceObservation struct {
	MediaSourceID        string
	MediaPath            string
	PathPresent          bool
	PathTruncated        bool
	Size                 int64
	SizePresent          bool
	SupportsDirectPlay   bool
	SupportsDirectStream bool
	ProofAccepted        bool
	ProofRejectReason    string
}

// preparePlaybackInfoRequest records only bounded request metadata in context.
// Invalid or mismatched requests remain transparent but become proof-ineligible.
func (gateway *Gateway) preparePlaybackInfoRequest(request *http.Request, principal embytoken.Principal) (string, bool, playbackTransferIntent) {
	itemID := playbackInfoItemID(request.URL)
	if itemID == "" || principal.MappingID == "" || principal.User.ID == "" || principal.User.EmbyID == "" {
		return itemID, false, playbackTransferIntent{}
	}
	switch request.Method {
	case http.MethodGet:
		gateway.logPlaybackInfoRequest(request, principal, itemID, "client", "not_applicable", nil)
		gateway.logRequestParamsDebug(request, "playback_info", nil)
		userID, ok := singleBoundedQueryValue(request.URL.Query(), "UserId", maxApplicationUserIDSize)
		return itemID, ok && userID == principal.User.EmbyID, playbackTransferIntent{}
	case http.MethodPost:
		eligible, intent := gateway.inspectPlaybackInfoPostRequest(request, principal, itemID)
		return itemID, eligible, intent
	default:
		return itemID, false, playbackTransferIntent{}
	}
}

// inspectPlaybackInfoPostRequest restores the exact body after reading a
// bounded copy. Proof eligibility retains its UserId contract while tolerating
// empty bodies or valid JSON objects sent with missing/non-JSON Content-Type
// (such as Emby Theater); raw bytes forwarded to Emby are never modified.
func (gateway *Gateway) inspectPlaybackInfoPostRequest(request *http.Request, principal embytoken.Principal, itemID string) (bool, playbackTransferIntent) {
	state := "missing"
	var observed []byte
	var rawBody []byte
	defer func() {
		gateway.logPlaybackInfoRequest(request, principal, itemID, "client", state, observed)
		gateway.logRequestParamsDebug(request, "playback_info", rawBody)
	}()
	if request.Body == nil {
		return false, playbackTransferIntent{}
	}
	originalBody := request.Body
	prefix, readErr := io.ReadAll(io.LimitReader(originalBody, gateway.maxPlaybackInfoRequestBytes+1))
	request.Body = &replayedBody{Reader: io.MultiReader(bytes.NewReader(prefix), originalBody), closer: originalBody}
	if readErr != nil || int64(len(prefix)) > gateway.maxPlaybackInfoRequestBytes {
		state = "read_error_or_too_large"
		return false, playbackTransferIntent{}
	}
	rawBody = prefix

	mediaType, _, ctErr := mime.ParseMediaType(request.Header.Get("Content-Type"))
	isJSONContentType := ctErr == nil && mediaType == "application/json"
	trimmed := bytes.TrimSpace(prefix)

	// 部分客户端（如 Emby Theater）发送 POST PlaybackInfo 时仅用 query 传参、body 为空且未声明 application/json。
	// 空正文时退回校验 query UserId，允许记录播放证明。
	if len(trimmed) == 0 {
		state = "empty"
		if !queryKeyExistsFold(request.URL.Query(), "UserId") {
			return true, playbackTransferIntent{}
		}
		userID, ok := singleBoundedQueryValue(request.URL.Query(), "UserId", maxApplicationUserIDSize)
		return ok && userID == principal.User.EmbyID, playbackTransferIntent{}
	}

	if !isJSONContentType && !bytes.HasPrefix(trimmed, []byte("{")) {
		state = "unsupported_content_type"
		return false, playbackTransferIntent{}
	}

	var payload playbackInfoRequestPayload
	if err := json.Unmarshal(prefix, &payload); err != nil {
		if isJSONContentType {
			state, observed = "json", prefix
		} else {
			state = "unsupported_content_type"
		}
		return false, playbackTransferIntent{}
	}
	state, observed = "json", prefix

	eligible := payload.UserID == "" || payload.UserID == principal.User.EmbyID
	if eligible && payload.UserID == "" && queryKeyExistsFold(request.URL.Query(), "UserId") {
		userID, ok := singleBoundedQueryValue(request.URL.Query(), "UserId", maxApplicationUserIDSize)
		eligible = ok && userID == principal.User.EmbyID
	}
	if !eligible || queryKeyExistsFold(request.URL.Query(), "IsPlayback") || queryKeyExistsFold(request.URL.Query(), "MediaSourceId") {
		// The fixed POST contract uses body fields; unknown query/body binding
		// precedence must not grant permission to create a new 115 file.
		return eligible, playbackTransferIntent{}
	}
	return eligible, parsePlaybackTransferIntent(prefix)
}

// observePlaybackInfoResponse records proofs from an exact successful response
// while always restoring and returning the original upstream bytes.
func (gateway *Gateway) observePlaybackInfoResponse(response *http.Response, routeContext requestRouteContext) error {
	if !routeContext.playbackInfoEligible || routeContext.principal == nil {
		return nil
	}
	guard := gateway.proofs.BeginClient(routeContext.principal.MappingID, routeContext.playbackInfoItemID)
	if guard == nil {
		gateway.logger.Printf("[PlaybackGateway] code=playback_info_proof_skipped reasonCode=playback_info_busy")
		return nil
	}
	defer gateway.proofs.ReleasePublication(guard)
	replaced := false
	defer func() {
		if !replaced {
			// A resolver may start while this response body is being inspected.
			// Reject it only if this client observation is still authoritative.
			if _, published := gateway.proofs.PublishClient(guard, nil); !published {
				gateway.debugf("[PlaybackGateway] code=playback_info_proof_skipped reasonCode=playback_info_superseded")
			}
		}
	}()
	if response.StatusCode != http.StatusOK {
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || response.Body == nil {
		gateway.logger.Printf("[PlaybackGateway] code=playback_info_response_invalid")
		return nil
	}
	originalBody := response.Body
	prefix, readErr := io.ReadAll(io.LimitReader(originalBody, gateway.maxPlaybackInfoResponseBytes+1))
	response.Body = &replayedBody{Reader: io.MultiReader(bytes.NewReader(prefix), originalBody), closer: originalBody}
	if readErr != nil {
		gateway.logger.Printf("[PlaybackGateway] code=playback_info_response_read_failed errorType=%T", readErr)
		return nil
	}
	if int64(len(prefix)) > gateway.maxPlaybackInfoResponseBytes {
		gateway.logger.Printf("[PlaybackGateway] code=playback_info_response_too_large")
		return nil
	}
	decodedPrefix, decodeErr := decodeResponseSidecar(prefix, response.Header.Get("Content-Encoding"), gateway.maxPlaybackInfoResponseBytes)
	if decodeErr != nil {
		gateway.logger.Printf(
			"[PlaybackGateway] code=playback_info_response_decode_failed contentEncoding=%s reasonCode=%s errorType=%T",
			responseSidecarEncodingCode(response.Header.Get("Content-Encoding")),
			responseSidecarDecodeReasonCode(decodeErr),
			decodeErr,
		)
		return nil
	}
	proofs, intents, rejectedKeys, observations, ok := buildPlaybackEvidence(decodedPrefix, routeContext)
	gateway.logPlaybackInfoMediaSourceObservations(
		routeContext.principal.MappingID,
		routeContext.playbackInfoItemID,
		observations,
	)
	if !ok {
		if len(rejectedKeys) > 0 {
			_, _, published := gateway.proofs.publishClientEvidence(guard, nil, nil, rejectedKeys)
			replaced = true
			if !published {
				gateway.debugf("[PlaybackGateway] code=playback_info_proof_skipped reasonCode=playback_info_superseded")
				return nil
			}
		}
		gateway.logger.Printf("[PlaybackGateway] code=playback_info_response_unusable")
		return nil
	}
	written, retained, published := gateway.proofs.publishClientEvidence(guard, proofs, intents, rejectedKeys)
	replaced = true
	if !published {
		gateway.debugf("[PlaybackGateway] code=playback_info_proof_skipped reasonCode=playback_info_superseded")
		return nil
	}
	if retained > 0 {
		gateway.debugf("[PlaybackGateway] code=playback_transfer_intent_retained itemRef=%s reasonCode=client_playback_requested ttlSeconds=%d", diagnosticItemRef(*routeContext.principal, routeContext.playbackInfoItemID), int(playbackTransferIntentTTL.Seconds()))
	}
	if written == 0 {
		gateway.logger.Printf("[PlaybackGateway] code=playback_info_proof_rejected")
		if retained > 0 {
			gateway.warmPlaybackSources(nil, intents)
		}
		return nil
	}
	if response.Request != nil {
		gateway.debugf("[PlaybackGateway] level=debug code=playback_info_response_observed requestId=%s itemRef=%s sessionRef=%s source=client statusCode=%d proofCount=%d",
			diagnosticRequestID(response.Request.Context()), diagnosticItemRef(*routeContext.principal, routeContext.playbackInfoItemID),
			diagnosticSessionRef(*routeContext.principal, proofs[0].PlaySessionID), response.StatusCode, written)
	}
	gateway.logger.Printf("[PlaybackGateway] code=playback_info_proof_recorded mappingId=%s itemId=%s count=%d",
		routeContext.principal.MappingID, routeContext.playbackInfoItemID, written)
	gateway.warmPlaybackSources(proofs, intents)
	for _, proof := range proofs {
		if proof.transferIntent {
			gateway.debugf("[PlaybackGateway] level=debug code=playback_transfer_intent_recorded message=\"客户端明确起播，授予短期新增转存许可\" itemRef=%s sessionRef=%s reasonCode=client_playback_requested ttlSeconds=%d",
				diagnosticItemRef(*routeContext.principal, proof.ItemID), diagnosticSessionRef(*routeContext.principal, proof.PlaySessionID), int(playbackTransferIntentTTL.Seconds()))
			break
		}
	}
	return nil
}

// warmPlaybackSources 对已写入凭证或已保留显式起播意图的前若干个本地媒体路径投递非阻塞只读预热，
// 让 PlaybackInfo 到视频请求之间的窗口提前完成源文件解析与 preID 读取；
// 两类候选统一按路径去重并受单次上限约束，意图分支仅接受非光盘/非清单本地媒体且不创建播放凭证。
func (gateway *Gateway) warmPlaybackSources(proofs []PlaybackProof, intents []PlaybackProof) {
	warmer, ok := gateway.directPlayService.(directPlaySourceWarmer)
	if !ok {
		return
	}
	seen := make(map[string]struct{}, maxPlaybackInfoWarmSources)
	dispatch := func(candidate PlaybackProof, intentOnly bool) bool {
		if len(seen) >= maxPlaybackInfoWarmSources {
			return false
		}
		if candidate.IsRemote || !strings.HasPrefix(candidate.Path, "/") {
			return true
		}
		if intentOnly && !isWarmableIntentCandidate(candidate) {
			return true
		}
		if _, duplicate := seen[candidate.Path]; duplicate {
			return true
		}
		seen[candidate.Path] = struct{}{}
		accepted := warmer.WarmSource(context.Background(), directplay.SourceWarmRequest{Path: candidate.Path})
		gateway.debugf("[PlaybackGateway] level=debug code=playback_source_warm_requested itemId=%s accepted=%t",
			candidate.ItemID, accepted)
		return true
	}
	for _, proof := range proofs {
		if !dispatch(proof, false) {
			return
		}
	}
	for _, intent := range intents {
		if !dispatch(intent, true) {
			return
		}
	}
}

// isWarmableIntentCandidate 校验显式起播意图候选不属于光盘镜像或流媒体清单，避免扩大直链支持范围。
func isWarmableIntentCandidate(intent PlaybackProof) bool {
	if isUnsupportedWarmMediaType(intent.Container) {
		return false
	}
	ext := strings.TrimPrefix(path.Ext(intent.Path), ".")
	return !isUnsupportedWarmMediaType(ext)
}

func isUnsupportedWarmMediaType(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "iso", "bdmv", "m3u8", "mpd", "m4s":
		return true
	default:
		return false
	}
}

// logPlaybackInfoMediaSourceObservations records each observed Emby path and
// the exact proof acceptance boundary before any cache write.
func (gateway *Gateway) logPlaybackInfoMediaSourceObservations(
	mappingID string,
	itemID string,
	observations []playbackInfoMediaSourceObservation,
) {
	if gateway == nil || gateway.logger == nil {
		return
	}
	for _, observation := range observations {
		gateway.logger.Printf(
			"[PlaybackGateway] code=playback_info_media_source_observed mappingId=%q itemId=%q mediaSourceId=%q mediaPath=%q pathPresent=%t pathTruncated=%t sizePresent=%t size=%d supportsDirectPlay=%t supportsDirectStream=%t proofAccepted=%t proofRejectReason=%s",
			mappingID,
			itemID,
			observation.MediaSourceID,
			observation.MediaPath,
			observation.PathPresent,
			observation.PathTruncated,
			observation.SizePresent,
			observation.Size,
			observation.SupportsDirectPlay,
			observation.SupportsDirectStream,
			observation.ProofAccepted,
			observation.ProofRejectReason,
		)
	}
}

// buildPlaybackProofs validates the response-level identity once and produces
// one observation per unique MediaSource and one proof per accepted source.
func buildPlaybackProofs(
	body []byte,
	routeContext requestRouteContext,
) ([]PlaybackProof, []playbackInfoMediaSourceObservation, bool) {
	proofs, _, _, observations, _ := buildPlaybackEvidence(body, routeContext)
	return proofs, observations, len(proofs) > 0
}

// buildPlaybackEvidence separates explicit client intent from media capability.
// Unsupported sources can describe intent, but never become playable proofs;
// rejected source keys are also returned to suppress cold revalidation.
func buildPlaybackEvidence(body []byte, routeContext requestRouteContext) ([]PlaybackProof, []PlaybackProof, []playbackProofKey, []playbackInfoMediaSourceObservation, bool) {
	var payload playbackInfoResponsePayload
	if err := json.Unmarshal(body, &payload); err != nil || payload.ErrorCode != "" ||
		!validProofValue(payload.PlaySessionID, maxProofPlaySessionIDBytes, false) ||
		len(payload.MediaSources) == 0 || len(payload.MediaSources) > maxPlaybackInfoMediaSources ||
		routeContext.principal == nil {
		return nil, nil, nil, nil, false
	}
	seen := make(map[string]struct{}, len(payload.MediaSources))
	proofs := make([]PlaybackProof, 0, len(payload.MediaSources))
	var intents []PlaybackProof
	var rejectedKeys []playbackProofKey
	observations := make([]playbackInfoMediaSourceObservation, 0, len(payload.MediaSources))
	principal := routeContext.principal
	for _, source := range payload.MediaSources {
		if !validProofValue(source.ID, maxProofMediaSourceIDBytes, false) {
			continue
		}
		if _, duplicate := seen[source.ID]; duplicate {
			return nil, nil, nil, nil, false
		}
		seen[source.ID] = struct{}{}
		mediaPath, pathTruncated := boundedRequestLogValue(source.Path, maxProofPathBytes)
		observation := playbackInfoMediaSourceObservation{
			MediaSourceID:        source.ID,
			MediaPath:            mediaPath,
			PathPresent:          source.Path != "",
			PathTruncated:        pathTruncated,
			SizePresent:          source.Size != nil,
			SupportsDirectPlay:   source.SupportsDirectPlay,
			SupportsDirectStream: source.SupportsDirectStream,
		}
		if source.Size != nil {
			observation.Size = *source.Size
		}
		// Emby 多版本合并条目的副版本 ItemId 为副版本自身 ID，允许与路径主条目 ID 不同，非空时仅校验有界合法格式。
		if source.ItemID != "" && !validProofValue(source.ItemID, maxProofItemIDBytes, false) {
			observation.ProofRejectReason = "identity_invalid"
			rejectedKeys = append(rejectedKeys, playbackProofKey{principal.MappingID, routeContext.playbackInfoItemID, source.ID, payload.PlaySessionID})
			observations = append(observations, observation)
			continue
		}
		proof := PlaybackProof{
			MappingID: principal.MappingID, ServerID: principal.ServerID,
			UserID: principal.User.ID, EmbyUserID: principal.User.EmbyID,
			DeviceID: principal.DeviceID, ClientName: principal.ClientName,
			ItemID: routeContext.playbackInfoItemID, MediaSourceID: source.ID,
			PlaySessionID: payload.PlaySessionID, Path: source.Path, Size: observation.Size,
			Container: source.Container, IsRemote: source.IsRemote,
			SupportsDirectPlay: source.SupportsDirectPlay, SupportsDirectStream: source.SupportsDirectStream,
			SupportsTranscoding: source.SupportsTranscoding,
		}
		observation.ProofRejectReason = playbackProofRejectionReason(proof)
		proof.transferIntent = routeContext.playbackInfoIntent.requested &&
			(routeContext.playbackInfoIntent.mediaSourceID == source.ID ||
				routeContext.playbackInfoIntent.mediaSourceID == "" && len(payload.MediaSources) == 1)
		if proof.transferIntent && !proof.IsRemote && strings.HasPrefix(proof.Path, "/") &&
			observation.ProofRejectReason == "direct_play_unsupported" {
			intents = append(intents, proof)
		}
		if observation.ProofRejectReason == "" {
			observation.ProofAccepted = true
			observation.ProofRejectReason = "none"
			proofs = append(proofs, proof)
		} else {
			rejectedKeys = append(rejectedKeys, playbackProofKey{principal.MappingID, routeContext.playbackInfoItemID, source.ID, payload.PlaySessionID})
		}
		observations = append(observations, observation)
	}
	return proofs, intents, rejectedKeys, observations, len(proofs) > 0 || len(intents) > 0
}

// playbackInfoItemID matches the fixed case-insensitive PlaybackInfo segments
// with one unescaped, bounded item segment.
func playbackInfoItemID(requestURL *url.URL) string {
	if requestURL == nil || requestURL.EscapedPath() != requestURL.Path {
		return ""
	}
	segments := strings.Split(requestURL.Path, "/")
	if len(segments) != 5 || segments[0] != "" || !strings.EqualFold(segments[1], "emby") || !strings.EqualFold(segments[2], "Items") ||
		!strings.EqualFold(segments[4], "PlaybackInfo") || !validProofValue(segments[3], maxProofItemIDBytes, false) {
		return ""
	}
	return segments[3]
}
