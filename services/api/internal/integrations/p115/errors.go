package p115

import (
	"errors"
	"fmt"
)

// DownloadURLPolicyReason identifies which non-secret URL boundary rejected a
// Provider download target.
type DownloadURLPolicyReason string

const (
	DownloadURLPolicySchemeNotHTTPS DownloadURLPolicyReason = "scheme_not_https"
	DownloadURLPolicyUserinfo       DownloadURLPolicyReason = "userinfo_present"
	DownloadURLPolicyExplicitPort   DownloadURLPolicyReason = "explicit_port"
	DownloadURLPolicyFragment       DownloadURLPolicyReason = "fragment_present"
	DownloadURLPolicyIPLiteral      DownloadURLPolicyReason = "ip_literal"
	DownloadURLPolicyHostNotAllowed DownloadURLPolicyReason = "host_not_allowed"
)

// DownloadURLPolicyError retains only sanitized scheme/hostname evidence while
// preserving errors.Is(err, ErrDownloadURLNotAllowed).
type DownloadURLPolicyError struct {
	Reason DownloadURLPolicyReason
	Scheme string
	Host   string
}

// RapidUploadProtocolPhase identifies a fixed internal upload stage without
// exposing Provider response content.
type RapidUploadProtocolPhase string

const (
	RapidUploadPhasePayloadBuild     RapidUploadProtocolPhase = "payload_build"
	RapidUploadPhaseRequestBuild     RapidUploadProtocolPhase = "request_build"
	RapidUploadPhaseResponseRead     RapidUploadProtocolPhase = "response_read"
	RapidUploadPhaseResponseTooLarge RapidUploadProtocolPhase = "response_too_large"
	RapidUploadPhaseResponseDecrypt  RapidUploadProtocolPhase = "response_decrypt"
	RapidUploadPhaseResponseMap      RapidUploadProtocolPhase = "response_map"
)

// RapidUploadDecryptPhase identifies a bounded upload response decoder stage.
type RapidUploadDecryptPhase string

const (
	RapidUploadDecryptPhaseAES RapidUploadDecryptPhase = "aes"
	RapidUploadDecryptPhaseLZ4 RapidUploadDecryptPhase = "lz4"
)

// RapidUploadProtocolError carries only bounded response metadata for the
// one-shot checker while preserving ErrProviderProtocol.
type RapidUploadProtocolError struct {
	Phase        RapidUploadProtocolPhase
	DecryptPhase RapidUploadDecryptPhase
	ContentType  string
	BodyShape    string
	BodyBytes    int
}

// Error intentionally omits phase metadata and Provider response content.
func (err *RapidUploadProtocolError) Error() string {
	return ErrProviderProtocol.Error()
}

// Unwrap preserves errors.Is(err, ErrProviderProtocol).
func (err *RapidUploadProtocolError) Unwrap() error {
	return ErrProviderProtocol
}

// Error 使用通用消息，拒绝主机名仅通过专用诊断字段提供。
func (err *DownloadURLPolicyError) Error() string {
	return ErrDownloadURLNotAllowed.Error()
}

// Unwrap preserves the existing stable sentinel contract.
func (err *DownloadURLPolicyError) Unwrap() error {
	return ErrDownloadURLNotAllowed
}

var (
	// ErrFileUnavailable describes one unusable file, never account health.
	ErrFileUnavailable         = errors.New("p115 file unavailable")
	ErrCredentialRejected      = errors.New("p115 credential rejected")
	ErrDownloadURLExpired      = errors.New("p115 download URL expired")
	ErrDownloadURLIncompatible = errors.New("p115 download URL header mode incompatible")
	ErrDownloadURLNotAllowed   = errors.New("p115 download URL host not allowed")
	ErrDirectoryAmbiguous      = errors.New("p115 directory path is ambiguous")
	ErrDirectoryNotFound       = errors.New("p115 directory not found")
	ErrInvalidRequest          = errors.New("p115 provider request invalid")
	ErrProviderRejected        = errors.New("p115 provider rejected request")
	ErrProviderUnavailable     = errors.New("p115 provider unavailable")
	ErrProviderRateLimited     = errors.New("p115 provider rate limited")
	// ErrProxyConfigUnavailable 表示 115 出口代理配置读取、解密或解析失败；
	// 它属于本地配置故障，不得回写 115 账号运行期健康。
	ErrProxyConfigUnavailable = errors.New("p115 proxy config unavailable")
	// ErrProviderRiskControl is reserved until a verified 115 structured
	// risk-control code exists. Bare HTTP 403 must not produce it.
	ErrProviderRiskControl = errors.New("p115 provider risk control")
	// ErrDataPlaneQueueLimited is a local MaxWait reject and is not upstream 429.
	ErrDataPlaneQueueLimited = errors.New("p115 data-plane queue limited")
	// ErrDataPlaneBusy 表示后台预热请求在本地令牌不足或有人排队时主动让路；它属于本地限流，不是 115 故障。
	ErrDataPlaneBusy           = fmt.Errorf("%w: background request yielded", ErrDataPlaneQueueLimited)
	ErrProviderProtocol        = errors.New("p115 provider protocol error")
	ErrSourceDirectoryTimeout  = errors.New("p115 source directory resolve budget exceeded")
	ErrSourceRangeTimeout      = errors.New("p115 source range read budget exceeded")
	ErrSourceDirectoryTooLarge = errors.New("p115 source directory exceeds resolve limit")
	ErrSourceFileAmbiguous     = errors.New("p115 source file match is ambiguous")
	ErrSourceFileNotFound      = errors.New("p115 source file not found")
	ErrTargetFileAmbiguous     = errors.New("p115 target file match is ambiguous")
	ErrTargetFileNotVisible    = errors.New("p115 target file not visible before timeout")
)
