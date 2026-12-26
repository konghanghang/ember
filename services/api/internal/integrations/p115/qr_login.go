package p115

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const qrLoginHost = "https://qrcodeapi.115.com"

// QRChallenge 仅在服务端加密保存，页面只能取得发起当次的图片。
type QRChallenge struct {
	Device string `json:"device"`
	PNG    []byte `json:"-"`
	UID    string `json:"uid"`
	Sign   string `json:"sign"`
	Time   int64  `json:"time"`
}

func (QRChallenge) String() string   { return "[115 登录会话]" }
func (QRChallenge) GoString() string { return "[115 登录会话]" }

type QRLoginClient struct{ client httpDoer }

func NewQRLoginClient() *QRLoginClient {
	return &QRLoginClient{client: newCookieHTTPClient()}
}

// QRDevice 同时定义账号页可选身份和协议适配，仅公开设备标识与显示名。
type QRDevice struct {
	Value     string `json:"value"`
	Label     string `json:"label"`
	app       string
	userAgent string
}

// 第一项为默认设备。iPhone 和 iPad 共用登录端点，通过请求头区分，回执仍需匹配选中身份。
var qrDevices = []QRDevice{
	{Value: "web", Label: "Web"},
	{Value: "android", Label: "Android"},
	{Value: "ios", Label: "iOS", app: "ios", userAgent: "UPhone/1.0.0"},
	{Value: "ipad", Label: "iPad", app: "ios", userAgent: "UPad/1.0.0"},
	{Value: "os_windows", Label: "Windows"},
	{Value: "os_mac", Label: "macOS"},
	{Value: "os_linux", Label: "Linux"},
	{Value: "tv", Label: "Android TV"},
	{Value: "apple_tv", Label: "Apple TV"},
	{Value: "harmony", Label: "HarmonyOS"},
}

func QRDevices() []QRDevice { return slices.Clone(qrDevices) }

func qrDevice(value string) QRDevice {
	for _, device := range qrDevices {
		if device.Value == value {
			if device.app == "" {
				device.app = value
			}
			return device
		}
	}
	return QRDevice{}
}

func SupportsQRDevice(value string) bool { return qrDevice(value).Value != "" }

func (q QRChallenge) valid() bool {
	return SupportsQRDevice(q.Device) && q.Time > 0 &&
		strings.TrimSpace(q.UID) != "" && strings.TrimSpace(q.Sign) != "" && len(q.UID) <= 256 && len(q.Sign) <= 512 &&
		strings.IndexFunc(q.UID+q.Sign, unicode.IsControl) < 0
}

// Start 从固定站点申请挑战和二维码，不请求上游响应中携带的链接。
func (c *QRLoginClient) Start(ctx context.Context, device string) (QRChallenge, error) {
	if !SupportsQRDevice(device) {
		return QRChallenge{}, ErrInvalidRequest
	}
	// 挑战和图片统一使用 Web 入口，用户在 App 确认后才使用目标设备。
	const base = "/api/1.0/web/1.0/"
	var token struct {
		UID  string     `json:"uid"`
		Sign string     `json:"sign"`
		Time jsonUint64 `json:"time"`
	}
	if err := c.readData(ctx, http.MethodGet, base+"token/", nil, "", &token); err != nil {
		return QRChallenge{}, err
	}
	q := QRChallenge{Device: device, UID: token.UID, Sign: token.Sign, Time: int64(token.Time.value)}
	if !q.valid() {
		return QRChallenge{}, ErrProviderProtocol
	}
	raw, err := c.request(ctx, http.MethodGet, base+"qrcode", url.Values{"uid": {q.UID}}, "")
	if err != nil {
		return QRChallenge{}, err
	}

	// 解码前限制像素数，重新编码只保留图像，不向页面透传上游附加数据。
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 1024 || cfg.Height > 1024 {
		return QRChallenge{}, ErrProviderProtocol
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return QRChallenge{}, ErrProviderProtocol
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return QRChallenge{}, ErrProviderProtocol
	}
	q.PNG = out.Bytes()
	return q, nil
}

// Poll 只读取本人在官方客户端操作后的状态，不发起扫码或授权。
func (c *QRLoginClient) Poll(ctx context.Context, q QRChallenge) (string, error) {
	if !q.valid() {
		return "", ErrInvalidRequest
	}
	var result struct {
		Status *int `json:"status"`
	}
	params := url.Values{"uid": {q.UID}, "time": {strconv.FormatInt(q.Time, 10)}, "sign": {q.Sign}}
	if err := c.readData(ctx, http.MethodGet, "/get/status/", params, "", &result); err != nil {
		return "", err
	}
	if result.Status == nil {
		return "", ErrProviderProtocol
	}
	switch *result.Status {
	case 0:
		return "waiting", nil
	case 1:
		return "scanned", nil
	case 2:
		return "confirmed", nil
	case -1:
		return "expired", nil
	case -2:
		return "cancelled", nil
	default:
		return "", ErrProviderProtocol
	}
}

// Finish 由已确认会话的唯一处理者领取候选凭证，持久化前还需 ValidateCredential。
func (c *QRLoginClient) Finish(ctx context.Context, q QRChallenge) (string, error) {
	if !q.valid() {
		return "", ErrInvalidRequest
	}
	var result struct {
		Cookie map[string]string `json:"cookie"`
		UserID jsonUint64        `json:"user_id"`
	}
	profile := qrDevice(q.Device)
	if err := c.readData(ctx, http.MethodPost, "/app/1.0/"+profile.app+"/1.0/login/qrcode/", url.Values{"account": {q.UID}}, profile.userAgent, &result); err != nil {
		return "", err
	}
	var parts []string
	for _, name := range []string{"UID", "CID", "SEID", "KID"} {
		value := result.Cookie[name]
		if name == "KID" && value == "" {
			continue
		}
		cookie := http.Cookie{Name: name, Value: value}
		if value == "" || cookie.Valid() != nil || strings.ContainsAny(value, ", ") {
			return "", ErrCredentialRejected
		}
		parts = append(parts, cookie.String())
	}
	header := strings.Join(parts, "; ")
	userID, device, err := ParsePersonalCookie(header)
	if err != nil || device != q.Device || (result.UserID.set && userID != strconv.FormatUint(result.UserID.value, 10)) {
		return "", ErrCredentialRejected
	}
	return header, nil
}

func (c *QRLoginClient) readData(ctx context.Context, method, path string, params url.Values, userAgent string, target any) error {
	raw, err := c.request(ctx, method, path, params, userAgent)
	if err != nil {
		return err
	}
	var envelope struct {
		State json.RawMessage `json:"state"`
		Data  json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return ErrProviderProtocol
	}
	switch string(envelope.State) {
	case "true", "1":
	case "false", "0":
		return ErrProviderRejected
	default:
		return ErrProviderProtocol
	}
	if json.Unmarshal(envelope.Data, target) != nil {
		return ErrProviderProtocol
	}
	return nil
}

// request 只允许固定域名，丢弃包含登录参数的 HTTP 原始错误。
func (c *QRLoginClient) request(ctx context.Context, method, path string, params url.Values, userAgent string) ([]byte, error) {
	endpoint := qrLoginHost + path
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(params.Encode())
	} else if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	req.Header.Set("Cache-Control", "no-store")
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.GetBody = nil
	}
	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrProxyConfigUnavailable) {
			return nil, ErrProxyConfigUnavailable
		}
		return nil, ErrProviderUnavailable
	}
	defer closeResponseBody(resp.Body)
	if err := mapCookieAPIStatus(resp.StatusCode); err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, ErrProviderProtocol
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCookieResponseBody+1))
	if err != nil {
		return nil, ErrProviderUnavailable
	}
	if len(raw) > maxCookieResponseBody {
		return nil, ErrProviderProtocol
	}
	return raw, nil
}
