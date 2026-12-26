package p115

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	shareEndpoint   = "https://webapi.115.com"
	sharePageSize   = 32
	sharePageLimit  = 8
	shareMaxEntries = sharePageSize * sharePageLimit
)

// ErrShareUncertain 表示接收结果不明，须先核对，不能直接重发。
var ErrShareUncertain = errors.New("115 分享接收结果待核对")

type ShareClient struct {
	adapter   *CookieHTTPAdapter
	anonymous *accountRateLimiter
}

func NewShareClient() *ShareClient {
	return &ShareClient{adapter: NewCookieHTTPAdapter(), anonymous: newAccountRateLimiter(DataPlaneLimitConfig{RPS: 2, Burst: 4, MaxWait: time.Second})}
}

type sharePage struct {
	Count jsonUint64 `json:"count"`
	List  []struct {
		FileID     jsonUint64 `json:"fid"`
		CategoryID jsonUint64 `json:"cid"`
		Name       string     `json:"n"`
		Size       jsonUint64 `json:"s"`
	} `json:"list"`
}

// List 仅匿名查询顶层；分页不稳定时拒绝整份快照，避免误选。
func (c *ShareClient) List(ctx context.Context, share Share) ([]ShareItem, error) {
	if !share.valid() {
		return nil, ErrInvalidRequest
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	items := make([]ShareItem, 0, sharePageSize)
	seen := map[string]bool{}
	total := -1
	for page := 0; page < sharePageLimit; page++ {
		data, err := c.readSharePage(ctx, share, len(items))
		if err != nil {
			return nil, err
		}
		if data.Count.value > shareMaxEntries {
			return nil, ErrSourceDirectoryTooLarge
		}
		count := int(data.Count.value)
		if !data.Count.set || (total >= 0 && total != count) || len(data.List) == 0 || len(data.List) > sharePageSize || len(items)+len(data.List) > count {
			return nil, protocolError("share page inconsistent")
		}
		total = count
		for _, row := range data.List {
			id := row.FileID
			isDir := !id.set
			if isDir {
				id = row.CategoryID
			}
			if !id.set || id.value == 0 || (!isDir && !row.Size.set) || row.Size.value > math.MaxInt64 || !validShareName(row.Name) {
				return nil, protocolError("share entry invalid")
			}
			key := strconv.FormatUint(id.value, 10)
			if seen[key] {
				return nil, protocolError("duplicate share entry")
			}
			seen[key] = true
			items = append(items, ShareItem{ID: key, Name: row.Name, IsDir: isDir, Size: int64(row.Size.value)})
		}
		if len(items) == total {
			return items, nil
		}
	}
	return nil, ErrSourceDirectoryTooLarge
}

func validShareName(name string) bool {
	return len(name) <= maxSourcePathSegmentLength && strings.TrimSpace(name) != "" && strings.IndexFunc(name, unicode.IsControl) < 0
}

func (c *ShareClient) readSharePage(ctx context.Context, share Share, offset int) (sharePage, error) {
	var response struct {
		State *bool     `json:"state"`
		Data  sharePage `json:"data"`
	}
	if err := ctx.Err(); err != nil {
		return sharePage{}, err
	}
	if err := c.anonymous.Wait(ctx, "share"); err != nil {
		return sharePage{}, err
	}
	params := url.Values{"share_code": {share.Code}, "receive_code": {share.Password}, "cid": {"0"}, "limit": {strconv.Itoa(sharePageSize)}, "offset": {strconv.Itoa(offset)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shareEndpoint+"/share/snap?"+params.Encode(), nil)
	if err != nil {
		return sharePage{}, ErrInvalidRequest
	}
	if err := c.shareJSON(req, &response); err != nil {
		return sharePage{}, err
	}
	if response.State == nil {
		return sharePage{}, protocolError("share state missing")
	}
	if !*response.State {
		return sharePage{}, ErrProviderRejected
	}
	return response.Data, nil
}

// Receive 由投稿服务先核实顶层选择；目标目录仅根据源账号配置非创建式解析。
func (c *ShareClient) Receive(ctx context.Context, cred Credential, share Share, dir string, items []ShareItem, guard func(context.Context) error) error {
	if !share.valid() || ValidateShareDirectory(dir) != nil || len(items) == 0 || len(items) > shareMaxEntries {
		return ErrInvalidRequest
	}
	if _, err := validateCookieHTTPCredential(cred); err != nil {
		return err
	}
	ids := make([]string, 0, len(items))
	names := map[string]bool{}
	selected := map[string]bool{}
	for _, item := range items {
		id, err := normalizeOptionalProviderID(item.ID)
		if err != nil || id != item.ID || id == "" || id == "0" || selected[id] || !validShareName(item.Name) {
			return ErrInvalidRequest
		}
		selected[id] = true
		names[item.Name] = true
		ids = append(ids, id)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	target, err := c.adapter.resolveSourceParentDirectory(ctx, cred, "0", strings.TrimPrefix(dir, "/"))
	if err != nil {
		return err
	}
	existing, err := c.adapter.listSourceDirectory(ctx, cred, target)
	if err != nil {
		return err
	}
	for _, child := range existing {
		if names[child.Name] {
			return ErrTargetFileAmbiguous
		}
	}
	return c.receiveOnce(ctx, cred, share, target, ids, guard)
}

func (c *ShareClient) receiveOnce(ctx context.Context, cred Credential, share Share, target string, ids []string, guard func(context.Context) error) error {
	if err := c.adapter.waitDataPlane(ctx, cred); err != nil {
		return err
	}
	params := url.Values{"share_code": {share.Code}, "receive_code": {share.Password}, "file_id": {strings.Join(ids, ",")}, "cid": {target}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, shareEndpoint+"/share/receive", strings.NewReader(params.Encode()))
	if err != nil {
		return ErrInvalidRequest
	}
	req.GetBody = nil
	req.Header.Set("Cookie", cred.Cookie)
	req.Header.Set("User-Agent", cred.UserAgent)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var response struct {
		State *bool `json:"state"`
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// 目录读取和限流可能跨越撤权，发送前最后复核一次写入条件。
	if guard == nil {
		return ErrInvalidRequest
	}
	if err := guard(ctx); err != nil {
		return err
	}
	err = c.shareJSON(req, &response)
	if errors.Is(err, ErrProxyConfigUnavailable) {
		return err
	}
	// 上游尚无多项原子接收的实机证据，整体回执不能证明每一项成功或失败。
	if err != nil || response.State == nil || len(ids) > 1 {
		return ErrShareUncertain
	}
	if !*response.State {
		return ErrProviderRejected
	}
	return nil
}

// shareJSON 对外仅返回受控错误，阻断 URL 中的提取码及上游原文进入日志。
func (c *ShareClient) shareJSON(req *http.Request, target any) error {
	resp, err := c.adapter.client.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		if errors.Is(err, ErrProxyConfigUnavailable) {
			return ErrProxyConfigUnavailable
		}
		return ErrProviderUnavailable
	}
	defer closeResponseBody(resp.Body)
	if err := mapCookieAPIStatus(resp.StatusCode); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return ErrProviderProtocol
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCookieResponseBody+1))
	if err != nil {
		return ErrProviderUnavailable
	}
	if len(data) > maxCookieResponseBody || json.Unmarshal(data, target) != nil {
		return ErrProviderProtocol
	}
	return nil
}
