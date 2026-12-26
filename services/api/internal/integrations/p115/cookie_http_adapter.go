package p115

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/konghang/ember/backend/internal/common/upstream"
	"github.com/konghang/ember/backend/internal/integrations/p115/p115cipher"
	"github.com/konghang/ember/backend/internal/logging"
)

const (
	cookieUploadInfoURL          = "https://proapi.115.com/app/uploadinfo"
	cookieSHASearchURL           = "https://webapi.115.com/files/shasearch"
	cookieUploadInitURL          = "https://uplb.115.com/4.0/initupload.php"
	cookieUploadAppVersion       = "36.2.28"
	maxCookieResponseBody        = 256 * 1024
	maxUploadUserKeyLength       = 4 * 1024
	maxDownloadURLLength         = 16 * 1024
	maxDownloadUserAgentLength   = 1024
	targetSearchLimit            = 100
	targetVisibilityPollInterval = 500 * time.Millisecond
	targetVisibilityTimeout      = 10 * time.Second
	sourceResolvePageSize        = 200
	sourceResolveMaxEntries      = 10_000
	maxSourcePathLength          = 4 * 1024
	maxSourcePathSegmentLength   = 1024
	maxSourceRangeBytes          = 1024 * 1024
)

var defaultTargetVisibilityPollBackoff = []time.Duration{
	150 * time.Millisecond,
	300 * time.Millisecond,
	500 * time.Millisecond,
}

// CookieHTTPAdapter implements the Cookie/Web data-plane operations whose
// request and response contracts are fixed by fake HTTP tests.
type CookieHTTPAdapter struct {
	client                  httpDoer
	uploadInfoEndpoint      *url.URL
	shaSearchEndpoint       *url.URL
	sourcePathIDEndpoint    *url.URL
	sourceListEndpoint      *url.URL
	targetSearchEndpoint    *url.URL
	uploadInitEndpoint      *url.URL
	downloadEndpoint        *url.URL
	deleteEndpoint          *url.URL
	deleteLocks             *keyedSerialLocks
	downloadEncrypt         func([]byte) (string, error)
	downloadDecrypt         func(string) ([]byte, error)
	downloadHostAllowed     func(string) bool
	now                     func() time.Time
	wait                    func(context.Context, time.Duration) error
	targetPollInterval      time.Duration
	targetPollBackoff       []time.Duration
	targetVisibilityTimeout time.Duration
	sourceResolvePageSize   int
	sourceResolveMaxEntries int
	sourceFlights           sourceDirectoryFlights
	uploadInfoCache         uploadInfoCache
	sourceDownloadCache     sourceDownloadURLCache
	sourceReadTimeout       func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	limiter                 *accountRateLimiter
}

// NewCookieHTTPAdapter builds the production adapter without performing a network call.
func NewCookieHTTPAdapter() *CookieHTTPAdapter {
	adapter, err := newCookieHTTPAdapter(newCookieHTTPClient(), cookieUploadInfoURL, cookieSHASearchURL, cookieUploadInitURL)
	if err != nil {
		panic("invalid fixed 115 Cookie HTTP endpoint: " + err.Error())
	}
	attachDataPlaneLimiter(adapter)
	return adapter
}

// newCookieHTTPAdapter injects test-owned endpoints while enforcing the same absolute-URL boundary as production.
func newCookieHTTPAdapter(client httpDoer, uploadInfoEndpoint, shaSearchEndpoint, uploadInitEndpoint string) (*CookieHTTPAdapter, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: http client is nil", ErrProviderUnavailable)
	}
	uploadInfoURL, err := parseCookieHTTPEndpoint(uploadInfoEndpoint)
	if err != nil {
		return nil, err
	}
	shaSearchURL, err := parseCookieHTTPEndpoint(shaSearchEndpoint)
	if err != nil {
		return nil, err
	}
	uploadInitURL, err := parseCookieHTTPEndpoint(uploadInitEndpoint)
	if err != nil {
		return nil, err
	}
	targetSearchURL := *shaSearchURL
	targetSearchURL.Path = "/files/search"
	targetSearchURL.RawPath = ""
	sourceListURL := *shaSearchURL
	sourceListURL.Path = "/files"
	sourceListURL.RawPath = ""
	sourcePathIDURL := *shaSearchURL
	sourcePathIDURL.Path = "/files/get_path_id"
	sourcePathIDURL.RawPath = ""
	downloadURL := *uploadInfoURL
	downloadURL.Path = "/app/chrome/downurl"
	downloadURL.RawPath = ""
	deleteURL := *shaSearchURL
	deleteURL.Path = "/rb/delete"
	deleteURL.RawPath = ""
	return &CookieHTTPAdapter{
		client:                  client,
		uploadInfoEndpoint:      uploadInfoURL,
		shaSearchEndpoint:       shaSearchURL,
		sourcePathIDEndpoint:    &sourcePathIDURL,
		sourceListEndpoint:      &sourceListURL,
		targetSearchEndpoint:    &targetSearchURL,
		uploadInitEndpoint:      uploadInitURL,
		downloadEndpoint:        &downloadURL,
		deleteEndpoint:          &deleteURL,
		deleteLocks:             sharedCookieDeleteLocks,
		downloadEncrypt:         p115cipher.RSAEncrypt,
		downloadDecrypt:         p115cipher.RSADecrypt,
		downloadHostAllowed:     isAllowed115DownloadHost,
		now:                     time.Now,
		wait:                    waitForCookieTargetPoll,
		targetPollInterval:      targetVisibilityPollInterval,
		targetPollBackoff:       defaultTargetVisibilityPollBackoff,
		targetVisibilityTimeout: targetVisibilityTimeout,
		sourceResolvePageSize:   sourceResolvePageSize,
		sourceResolveMaxEntries: sourceResolveMaxEntries,
	}, nil
}

// GetUploadInfo returns the account-bound upload user key only when the
// response user ID matches the exact UID in the supplied Cookie.
func (a *CookieHTTPAdapter) GetUploadInfo(ctx context.Context, credential Credential) (UploadInfo, error) {
	providerUserID, err := validateCookieHTTPCredential(credential)
	if err != nil {
		return UploadInfo{}, err
	}

	var response struct {
		providerErrorCodes
		State   *bool      `json:"state"`
		UserID  jsonUint64 `json:"user_id"`
		UserKey *string    `json:"userkey"`
	}
	if err := a.getJSON(ctx, a.uploadInfoEndpoint, nil, credential, &response); err != nil {
		return UploadInfo{}, err
	}
	if response.State == nil {
		return UploadInfo{}, protocolError("upload info state missing")
	}
	if !*response.State {
		return UploadInfo{}, response.rejection(cookieGET)
	}
	if !response.UserID.set || response.UserID.value == 0 || response.UserKey == nil {
		return UploadInfo{}, protocolError("upload info fields missing")
	}
	userKey := *response.UserKey
	if userKey == "" || userKey != strings.TrimSpace(userKey) || len(userKey) > maxUploadUserKeyLength || strings.ContainsAny(userKey, "\r\n") {
		return UploadInfo{}, protocolError("upload user key invalid")
	}
	responseUserID := strconv.FormatUint(response.UserID.value, 10)
	if responseUserID != providerUserID {
		return UploadInfo{}, ErrCredentialRejected
	}
	return UploadInfo{UserID: responseUserID, UserKey: userKey}, nil
}

// SearchBySHA1 uses a directory-scoped Web search when ParentID is present;
// otherwise it queries the legacy global single-result endpoint. Both paths
// return only a candidate that matches size and non-directory type.
func (a *CookieHTTPAdapter) SearchBySHA1(ctx context.Context, credential Credential, query FileQuery) ([]File, error) {
	if _, err := validateCookieHTTPCredential(credential); err != nil {
		return nil, err
	}
	expectedSHA1, err := normalizeSHA1(query.SHA1)
	if err != nil || query.Size < 0 {
		return nil, ErrInvalidRequest
	}
	expectedParentID, err := normalizeOptionalProviderID(query.ParentID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	if expectedParentID != "" {
		file, err := a.findTargetFileOnce(ctx, credential, FileQuery{
			SHA1:     expectedSHA1,
			Size:     query.Size,
			ParentID: expectedParentID,
		})
		if err != nil {
			return nil, err
		}
		if file == nil {
			return []File{}, nil
		}
		return []File{*file}, nil
	}

	var response struct {
		providerErrorCodes
		State *bool           `json:"state"`
		Error string          `json:"error"`
		Data  json.RawMessage `json:"data"`
	}
	params := url.Values{"sha1": {expectedSHA1}}
	if err := a.getJSON(ctx, a.shaSearchEndpoint, params, credential, &response); err != nil {
		return nil, err
	}
	if response.State == nil {
		return nil, protocolError("SHA1 search state missing")
	}
	if !*response.State {
		if strings.TrimSpace(response.Error) == "文件错误" {
			return []File{}, nil
		}
		return nil, response.rejection(cookieGET)
	}

	file, err := decodeSHASearchFile(response.Data)
	if err != nil {
		return nil, err
	}
	if file.IsDirectory || file.SHA1 != expectedSHA1 || file.Size != query.Size ||
		(expectedParentID != "" && file.ParentID != expectedParentID) {
		return []File{}, nil
	}
	return []File{file}, nil
}

// ResolveFileByPath resolves the parent directory below one explicit root in a
// single Provider call, sharing in-flight directory reads with sibling files.
// Each caller independently requires a unique file in the completed snapshot.
func (a *CookieHTTPAdapter) ResolveFileByPath(
	ctx context.Context,
	credential Credential,
	query FilePathQuery,
) (*File, error) {
	if _, err := validateCookieHTTPCredential(credential); err != nil {
		return nil, err
	}
	normalized, err := normalizeFilePathQuery(query)
	if err != nil {
		return nil, err
	}

	parentPath := strings.Join(normalized.Segments[:len(normalized.Segments)-1], "/")
	entries, err := a.sourceFlights.do(ctx, sourceDirectoryKey(credential, normalized.RootID, parentPath), func(sharedCtx context.Context) ([]sourceListEntry, error) {
		parentID := normalized.RootID
		if parentPath != "" {
			var resolveErr error
			parentID, resolveErr = a.resolveSourceParentDirectory(sharedCtx, credential, normalized.RootID, parentPath)
			if resolveErr != nil {
				return nil, resolveErr
			}
		}
		return a.listSourceDirectory(sharedCtx, credential, parentID)
	})
	if err != nil {
		return nil, err
	}
	fileName := normalized.Segments[len(normalized.Segments)-1]
	matches := make([]sourceListEntry, 0, 1)
	for _, entry := range entries {
		if entry.Name == fileName && !entry.IsDirectory {
			matches = append(matches, entry)
		}
	}
	if len(matches) == 0 {
		return nil, ErrSourceFileNotFound
	}
	if len(matches) != 1 {
		return nil, ErrSourceFileAmbiguous
	}
	if matches[0].invalid != nil {
		return nil, matches[0].invalid
	}
	file := matches[0].File
	return &file, nil
}

// resolveSourceParentDirectory maps one validated relative directory path to a
// Provider directory ID without allowing playback to create missing folders.
func (a *CookieHTTPAdapter) resolveSourceParentDirectory(
	ctx context.Context,
	credential Credential,
	rootID, relativePath string,
) (string, error) {
	started := time.Now()
	defer func() {
		if timing, ok := ctx.Value(sourceReadTimingKey{}).(*sourceReadTiming); ok {
			timing.parent += time.Since(started)
		}
	}()
	params := url.Values{
		"is_create": {"0"},
		"parent_id": {rootID},
		"path":      {relativePath},
	}
	var response struct {
		providerErrorCodes
		State *bool      `json:"state"`
		ID    jsonUint64 `json:"id"`
		Data  *struct {
			FileID jsonUint64 `json:"file_id"`
		} `json:"data"`
	}
	if err := a.getJSON(ctx, a.sourcePathIDEndpoint, params, credential, &response); err != nil {
		return "", err
	}
	if response.State == nil {
		return "", protocolError("source path response state missing")
	}
	if !*response.State {
		return "", response.rejection(cookieGET)
	}
	nestedID := jsonUint64{}
	if response.Data != nil {
		nestedID = response.Data.FileID
	}
	if response.ID.set && nestedID.set && response.ID.value != nestedID.value {
		return "", protocolError("source path response id conflict")
	}
	directoryID := response.ID
	if !directoryID.set {
		directoryID = nestedID
	}
	if !directoryID.set {
		return "", protocolError("source path response id missing")
	}
	if directoryID.value == 0 {
		return "", ErrSourceFileNotFound
	}
	return strconv.FormatUint(directoryID.value, 10), nil
}

// CheckDirectoryByID 只读第一页确认源根目录可访问，无需遍历大型媒体库。
func (a *CookieHTTPAdapter) CheckDirectoryByID(ctx context.Context, credential Credential, id string) error {
	if _, err := validateCookieHTTPCredential(credential); err != nil {
		return err
	}
	parentID, err := normalizeOptionalProviderID(id)
	if err != nil || parentID == "" {
		return ErrInvalidRequest
	}
	data, _, err := a.sourceDirectoryPage(ctx, credential, parentID, 1, 0, math.MaxInt)
	if errors.Is(err, ErrSourceFileNotFound) {
		return protocolError("directory listing cid mismatch")
	}
	if err != nil {
		return err
	}
	for _, raw := range data {
		child, err := decodeSourceListEntry(raw)
		if err != nil {
			return err
		}
		if child.ParentID != parentID {
			return protocolError("directory listing parent mismatch")
		}
	}
	return nil
}

// ResolveDirectoryByPath traverses a root-relative path and accepts exactly
// one directory at every segment, returning its stable ID and canonical path.
func (a *CookieHTTPAdapter) ResolveDirectoryByPath(
	ctx context.Context,
	credential Credential,
	query DirectoryPathQuery,
) (*Directory, error) {
	return a.resolveDirectory(ctx, credential, query, false)
}

// CreateDirectoryByPath 仅供已确认创建的调用方使用，已存在时不重复写入。
func (a *CookieHTTPAdapter) CreateDirectoryByPath(ctx context.Context, credential Credential, query DirectoryPathQuery) (*Directory, error) {
	return a.resolveDirectory(ctx, credential, query, true)
}

// createDirectoryLeaf 创建后从根重新核实完整路径，避免使用上游改名或父目录变更后的结果。
func (a *CookieHTTPAdapter) createDirectoryLeaf(ctx context.Context, credential Credential, query DirectoryPathQuery, parentID, name string) (*Directory, error) {
	endpoint := *a.sourceListEndpoint
	endpoint.Path = "/files/add"
	form := url.Values{"pid": {parentID}, "cname": {name}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, protocolError("directory request build failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var result struct {
		providerErrorCodes
		State *bool      `json:"state"`
		CID   jsonUint64 `json:"cid"`
	}
	if err := a.doCookieJSON(req, credential, &result, "create_directory", cookieWrite); err != nil {
		return nil, err
	}
	if result.State == nil {
		return nil, protocolError("directory create state missing")
	}
	if !*result.State {
		return nil, result.rejection(cookieWrite)
	}
	dir, err := a.ResolveDirectoryByPath(ctx, credential, query)
	if errors.Is(err, ErrDirectoryNotFound) {
		return nil, protocolError("created directory not visible")
	}
	if err != nil {
		return nil, err
	}
	if dir.ParentID != parentID || (result.CID.set && strconv.FormatUint(result.CID.value, 10) != dir.ID) {
		return nil, protocolError("created directory mismatch")
	}
	return dir, nil
}

// resolveDirectory 逐级核实唯一父目录，只有最后一级允许创建。
func (a *CookieHTTPAdapter) resolveDirectory(ctx context.Context, credential Credential, query DirectoryPathQuery, create bool) (*Directory, error) {
	if _, err := validateCookieHTTPCredential(credential); err != nil {
		return nil, err
	}
	normalized, err := normalizeDirectoryPathQuery(query)
	if err != nil {
		return nil, err
	}

	parentID := normalized.RootID
	for index, segment := range normalized.Segments {
		entries, err := a.listSourceDirectory(ctx, credential, parentID)
		if err != nil {
			if errors.Is(err, ErrSourceFileNotFound) {
				return nil, protocolError("directory listing cid mismatch")
			}
			return nil, err
		}
		matches := make([]sourceListEntry, 0, 1)
		for _, entry := range entries {
			if entry.IsDirectory && entry.Name == segment {
				matches = append(matches, entry)
			}
		}
		if len(matches) == 0 {
			if create && index == len(normalized.Segments)-1 {
				return a.createDirectoryLeaf(ctx, credential, query, parentID, segment)
			}
			return nil, ErrDirectoryNotFound
		}
		if len(matches) != 1 {
			return nil, ErrDirectoryAmbiguous
		}
		match := matches[0]
		if index == len(normalized.Segments)-1 {
			return &Directory{
				ID: match.ID, ParentID: match.ParentID, Name: match.Name, Path: normalized.Path,
			}, nil
		}
		parentID = match.ID
	}
	return nil, ErrDirectoryNotFound
}

// FindTargetFile polls the playback account's target directory until exactly
// one file matches SHA1, size, non-directory type, and parent ID.
func (a *CookieHTTPAdapter) FindTargetFile(ctx context.Context, credential Credential, query FileQuery) (*File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	expectedSHA1, err := normalizeSHA1(query.SHA1)
	if err != nil || query.Size < 0 {
		return nil, ErrInvalidRequest
	}
	expectedParentID, err := normalizeOptionalProviderID(query.ParentID)
	if err != nil || expectedParentID == "" {
		return nil, ErrInvalidRequest
	}
	if _, err := validateCookieHTTPCredential(credential); err != nil {
		return nil, err
	}

	deadline := a.now().Add(a.targetVisibilityTimeout)
	for attempt := 0; ; attempt++ {
		file, err := a.findTargetFileOnce(ctx, credential, FileQuery{
			SHA1:     expectedSHA1,
			Size:     query.Size,
			ParentID: expectedParentID,
		})
		if err != nil || file != nil {
			return file, err
		}
		remaining := deadline.Sub(a.now())
		if remaining <= 0 {
			return nil, ErrTargetFileNotVisible
		}
		waitDuration := a.nextTargetPollInterval(attempt)
		if remaining < waitDuration {
			waitDuration = remaining
		}
		if err := a.wait(ctx, waitDuration); err != nil {
			return nil, err
		}
	}
}

// nextTargetPollInterval 返回第 attempt 次未命中后的轮询等待间隔。
// 配置了退避序列时按序列等待并封顶在最后一个值；序列为空时使用固定间隔 targetPollInterval。
func (a *CookieHTTPAdapter) nextTargetPollInterval(attempt int) time.Duration {
	if len(a.targetPollBackoff) == 0 {
		return a.targetPollInterval
	}
	if attempt < len(a.targetPollBackoff) {
		return a.targetPollBackoff[attempt]
	}
	return a.targetPollBackoff[len(a.targetPollBackoff)-1]
}

// findTargetFileOnce performs one first-page target search and fails closed on multiple exact matches.
func (a *CookieHTTPAdapter) findTargetFileOnce(ctx context.Context, credential Credential, query FileQuery) (*File, error) {
	params := url.Values{
		"aid":          {"1"},
		"cid":          {query.ParentID},
		"fc":           {"2"},
		"limit":        {strconv.Itoa(targetSearchLimit)},
		"offset":       {"0"},
		"search_value": {query.SHA1},
		"show_dir":     {"0"},
		"type":         {"99"},
	}
	var response struct {
		providerErrorCodes
		State *bool           `json:"state"`
		Data  json.RawMessage `json:"data"`
	}
	if err := a.getJSON(ctx, a.targetSearchEndpoint, params, credential, &response); err != nil {
		return nil, err
	}
	if response.State == nil {
		return nil, protocolError("target search state missing")
	}
	if !*response.State {
		return nil, response.rejection(cookieGET)
	}
	if len(response.Data) == 0 || string(response.Data) == "null" {
		return nil, protocolError("target search data missing")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(response.Data, &items); err != nil {
		return nil, protocolError("target search data invalid")
	}

	var match *File
	for _, item := range items {
		file, err := decodeTargetSearchFile(item)
		if err != nil {
			return nil, err
		}
		if file.IsDirectory || file.SHA1 != query.SHA1 || file.Size != query.Size || file.ParentID != query.ParentID {
			continue
		}
		if match != nil {
			return nil, ErrTargetFileAmbiguous
		}
		matched := file
		match = &matched
	}
	return match, nil
}

// InitRapidUpload builds the encrypted Cookie upload request and maps the
// provider's direct status response into Ember-owned state semantics.
// UploadInfo 按凭证指纹在进程内缓存；鉴权/协议异常时失效缓存，
// 仅在请求未发出或被鉴权拒绝时用刷新后的 UploadInfo 重试一次，避免重复提交已发出的秒传写入。
func (a *CookieHTTPAdapter) InitRapidUpload(ctx context.Context, credential Credential, request RapidUploadRequest) (RapidUploadResult, error) {
	normalized, err := normalizeRapidUploadRequest(request)
	if err != nil {
		return RapidUploadResult{}, err
	}
	if _, err := validateCookieHTTPCredential(credential); err != nil {
		return RapidUploadResult{}, err
	}
	cacheKey := uploadInfoCacheKey(credential)
	uploadInfo, fromCache, err := a.uploadInfoCache.getOrFetch(ctx, cacheKey, a.now, func(fetchCtx context.Context) (UploadInfo, error) {
		return a.GetUploadInfo(fetchCtx, credential)
	})
	if err != nil {
		return RapidUploadResult{}, err
	}
	result, err := a.initRapidUploadWithCache(ctx, credential, normalized, uploadInfo, cacheKey)
	if err == nil || !fromCache || !shouldRetryRapidUploadWithRefresh(err) {
		return result, err
	}
	refreshed, err := a.GetUploadInfo(ctx, credential)
	if err != nil {
		return RapidUploadResult{}, err
	}
	a.uploadInfoCache.put(cacheKey, refreshed, a.now())
	return a.initRapidUploadWithCache(ctx, credential, normalized, refreshed, cacheKey)
}

// initRapidUploadWithCache 发送一次秒传请求，并在结果表明 UploadInfo 可能陈旧时失效缓存。
func (a *CookieHTTPAdapter) initRapidUploadWithCache(
	ctx context.Context,
	credential Credential,
	normalized normalizedRapidUploadRequest,
	uploadInfo UploadInfo,
	cacheKey [sha256.Size]byte,
) (RapidUploadResult, error) {
	result, err := a.initRapidUploadOnce(ctx, credential, normalized, uploadInfo)
	if err != nil {
		if shouldInvalidateUploadInfoError(err) {
			a.uploadInfoCache.invalidate(cacheKey)
		}
		return RapidUploadResult{}, err
	}
	if result.Status == RapidUploadProviderRejected {
		a.uploadInfoCache.invalidate(cacheKey)
	}
	return result, nil
}

// shouldInvalidateUploadInfoError 判断秒传失败是否可能由缓存的旧 UploadInfo 引起。
func shouldInvalidateUploadInfoError(err error) bool {
	var upload *RapidUploadProtocolError
	return errors.Is(err, ErrCredentialRejected) || errors.Is(err, ErrProviderProtocol) || errors.As(err, &upload)
}

// shouldRetryRapidUploadWithRefresh 只允许请求未发出（载荷/请求构建失败）或被鉴权拒绝时重试；
// 请求已发出后的响应阶段协议错误可能对应 115 已保留文件，重发会造成重复写入。
func shouldRetryRapidUploadWithRefresh(err error) bool {
	if errors.Is(err, ErrCredentialRejected) {
		return true
	}
	var protocolErr *RapidUploadProtocolError
	if !errors.As(err, &protocolErr) {
		return false
	}
	return protocolErr.Phase == RapidUploadPhasePayloadBuild || protocolErr.Phase == RapidUploadPhaseRequestBuild
}

// initRapidUploadOnce 使用已获取的 UploadInfo 发送单次加密秒传请求并记录观测指标。
func (a *CookieHTTPAdapter) initRapidUploadOnce(ctx context.Context, credential Credential, normalized normalizedRapidUploadRequest, uploadInfo UploadInfo) (uploadResult RapidUploadResult, resultErr error) {
	// Upload-info owns its own trace; only the actual upload request and
	// response belong to this observation, avoiding nested HTTP timings.
	ctx, observation := observeOperation(ctx, "rapid_upload")
	defer func() { resultErr = observation.finish(ctx, resultErr) }()
	timestamp := a.now().UTC().Unix()
	encrypted, err := p115cipher.BuildUploadRequest(p115cipher.UploadPayload{
		UserKey:    uploadInfo.UserKey,
		UserID:     uploadInfo.UserID,
		FileID:     normalized.SHA1,
		FileName:   normalized.FileName,
		Target:     "U_1_" + normalized.TargetParentID,
		FileSize:   normalized.Size,
		PreID:      normalized.PreID,
		SignKey:    normalized.SignKey,
		SignValue:  normalized.SignValue,
		TopUpload:  "true",
		AppVersion: cookieUploadAppVersion,
	}, timestamp)
	if err != nil {
		return RapidUploadResult{}, rapidUploadProtocolError(RapidUploadPhasePayloadBuild, nil, nil)
	}

	requestURL := *a.uploadInitEndpoint
	requestURL.RawQuery = url.Values{"k_ec": {encrypted.KEc}}.Encode()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL.String(), bytes.NewReader(encrypted.Data))
	if err != nil {
		return RapidUploadResult{}, rapidUploadProtocolError(RapidUploadPhaseRequestBuild, nil, nil)
	}
	httpRequest.Header.Set("Accept", "*/*")
	httpRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpRequest.Header.Set("Cookie", credential.Cookie)
	httpRequest.Header.Set("User-Agent", cookieUploadUserAgent(cookieUploadAppVersion))

	if err := a.waitDataPlane(ctx, credential); err != nil {
		return RapidUploadResult{}, err
	}
	response, err := observation.do(a.client, httpRequest)
	if err != nil {
		return RapidUploadResult{}, err
	}
	defer closeResponseBody(response.Body)
	if err := mapCookieAPIStatus(response.StatusCode); err != nil {
		return RapidUploadResult{}, err
	}
	ciphertext, err := io.ReadAll(io.LimitReader(response.Body, maxCookieResponseBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return RapidUploadResult{}, ctx.Err()
		}
		return RapidUploadResult{}, rapidUploadProtocolError(RapidUploadPhaseResponseRead, response, nil)
	}
	if len(ciphertext) > maxCookieResponseBody {
		return RapidUploadResult{}, rapidUploadProtocolError(RapidUploadPhaseResponseTooLarge, response, ciphertext)
	}
	plaintext, err := p115cipher.DecryptResponse(ciphertext)
	if err != nil {
		evidence := rapidUploadProtocolError(RapidUploadPhaseResponseDecrypt, response, ciphertext)
		var decryptErr *p115cipher.ResponseDecryptError
		if errors.As(err, &decryptErr) {
			switch decryptErr.Phase {
			case p115cipher.ResponseDecryptPhaseAES:
				evidence.DecryptPhase = RapidUploadDecryptPhaseAES
			case p115cipher.ResponseDecryptPhaseLZ4:
				evidence.DecryptPhase = RapidUploadDecryptPhaseLZ4
			}
		}
		return RapidUploadResult{}, evidence
	}
	result, err := mapRapidUploadResponse(plaintext, normalized.Size)
	if err != nil {
		if errors.Is(err, ErrProviderProtocol) {
			return RapidUploadResult{}, rapidUploadProtocolError(RapidUploadPhaseResponseMap, response, nil)
		}
		return RapidUploadResult{}, err
	}
	return result, nil
}

// GetDownloadURL signs one file URL with the actual playback client User-Agent
// and returns only an HTTPS 115-owned URL with complete t/c/f semantics.
func (a *CookieHTTPAdapter) GetDownloadURL(ctx context.Context, credential Credential, request DownloadURLRequest) (result DownloadURLResult, resultErr error) {
	ctx, observation := observeOperation(ctx, "download_url")
	defer func() {
		if resultErr == nil && ctx.Err() != nil {
			result, resultErr = DownloadURLResult{}, ctx.Err()
		}
		resultErr = observation.finish(ctx, resultErr)
	}()
	if err := ctx.Err(); err != nil {
		return DownloadURLResult{}, err
	}
	providerUserID, err := validateCookieHTTPCredential(credential)
	if err != nil {
		return DownloadURLResult{}, err
	}
	pickCode := strings.TrimSpace(request.PickCode)
	userAgent := request.UserAgent
	if !isValidDownloadPickCode(pickCode) || userAgent == "" || userAgent != strings.TrimSpace(userAgent) ||
		len(userAgent) > maxDownloadUserAgentLength || strings.ContainsAny(userAgent, "\r\n") {
		return DownloadURLResult{}, ErrInvalidRequest
	}
	if err := a.waitDataPlane(ctx, credential); err != nil {
		return DownloadURLResult{}, err
	}
	userID, err := strconv.ParseUint(providerUserID, 10, 64)
	if err != nil || userID == 0 {
		return DownloadURLResult{}, ErrCredentialRejected
	}
	payload, err := json.Marshal(struct {
		PickCode string `json:"pickcode"`
		UserID   uint64 `json:"user_id"`
	}{PickCode: pickCode, UserID: userID})
	if err != nil {
		return DownloadURLResult{}, protocolError("download payload build failed")
	}
	encrypted, err := a.downloadEncrypt(payload)
	if err != nil {
		return DownloadURLResult{}, protocolError("download payload encrypt failed")
	}

	form := url.Values{"data": {encrypted}}.Encode()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, a.downloadEndpoint.String(), strings.NewReader(form))
	if err != nil {
		return DownloadURLResult{}, protocolError("download request build failed")
	}
	httpRequest.Header.Set("Accept", "*/*")
	httpRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpRequest.Header.Set("Cookie", credential.Cookie)
	httpRequest.Header.Set("User-Agent", userAgent)

	response, err := observation.do(a.client, httpRequest)
	if err != nil {
		return DownloadURLResult{}, err
	}
	defer closeResponseBody(response.Body)
	if err := mapCookieAPIStatus(response.StatusCode); err != nil {
		return DownloadURLResult{}, err
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxCookieResponseBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return DownloadURLResult{}, ctx.Err()
		}
		return DownloadURLResult{}, &operationFailure{cause: ErrProviderUnavailable, stage: observation.stage, reason: "response_read_failed", status: response.StatusCode}
	}
	if len(body) > maxCookieResponseBody {
		return DownloadURLResult{}, protocolError("download response too large")
	}
	var outer struct {
		providerErrorCodes
		State *bool           `json:"state"`
		Data  json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &outer); err != nil {
		return DownloadURLResult{}, protocolError("download response JSON invalid")
	}
	if outer.State == nil {
		return DownloadURLResult{}, protocolError("download response state missing")
	}
	if !*outer.State {
		return DownloadURLResult{}, outer.rejection(chromeDownload)
	}
	var encryptedData *string
	if json.Unmarshal(outer.Data, &encryptedData) != nil || encryptedData == nil || strings.TrimSpace(*encryptedData) == "" {
		return DownloadURLResult{}, protocolError("download response data missing")
	}
	plaintext, err := a.downloadDecrypt(*encryptedData)
	if err != nil {
		return DownloadURLResult{}, protocolError("download response decrypt failed")
	}
	rawURL, err := decodeChromeDownloadURL(plaintext, pickCode)
	if err != nil {
		return DownloadURLResult{}, err
	}
	return parseDownloadURL(rawURL, a.now().UTC(), a.downloadHostAllowed)
}

// HashFileRange gives signed-URL preparation and the bounded CDN read separate
// deadlines; only SHA1 and byte count leave the provider boundary.
// 同一源文件的连续 Range 读取（如 preID 与 challenge）在安全余量内复用源下载链接，
// 命中缓存但遇 CDN 401/403/410 时自动失效并重签一次。
func (a *CookieHTTPAdapter) HashFileRange(
	ctx context.Context,
	credential Credential,
	request FileRangeRequest,
) (result FileRangeHash, resultErr error) {
	if err := ctx.Err(); err != nil {
		return FileRangeHash{}, err
	}
	if _, err := validateCookieHTTPCredential(credential); err != nil {
		return FileRangeHash{}, err
	}
	expectedBytes, err := validateFileRangeRequest(request)
	if err != nil {
		return FileRangeHash{}, err
	}
	rangeUserAgent := credential.UserAgent
	if request.UserAgent != "" {
		rangeUserAgent = request.UserAgent
	}
	started := time.Now()
	var downloadDuration, rangeDuration time.Duration
	sourceDownloadCacheHit := false
	defer func() {
		logging.DebugCtx(ctx, "[P115] code=source_range_completed sourceDownloadMs=%d rangeReadMs=%d durationMs=%d success=%t sourceDownloadCacheHit=%t",
			downloadDuration.Milliseconds(), rangeDuration.Milliseconds(), time.Since(started).Milliseconds(), resultErr == nil, sourceDownloadCacheHit)
	}()

	phaseLimit := sourceRangePhaseTimeout
	pickCode := strings.TrimSpace(request.File.PickCode)
	cacheKey := sourceDownloadURLCacheKey(credential, pickCode, rangeUserAgent)
	download, fromCache := a.sourceDownloadCache.get(cacheKey, a.now())
	sourceDownloadCacheHit = fromCache
	if !fromCache {
		var err error
		download, err = a.fetchSourceDownloadURL(ctx, credential, pickCode, rangeUserAgent, phaseLimit, &downloadDuration)
		if err != nil {
			return FileRangeHash{}, err
		}
		a.sourceDownloadCache.put(cacheKey, download, a.now())
	}

	var statusCode int
	result, statusCode, resultErr = a.executeSourceRangeRead(ctx, credential, request, download, rangeUserAgent, expectedBytes, phaseLimit, &rangeDuration)
	if resultErr == nil {
		return result, nil
	}
	if isSourceDownloadRetryStatus(statusCode) || errors.Is(resultErr, ErrDownloadURLExpired) {
		a.sourceDownloadCache.invalidate(cacheKey)
		if fromCache {
			refreshed, refreshErr := a.fetchSourceDownloadURL(ctx, credential, pickCode, rangeUserAgent, phaseLimit, &downloadDuration)
			if refreshErr != nil {
				resultErr = refreshErr
				return FileRangeHash{}, resultErr
			}
			a.sourceDownloadCache.put(cacheKey, refreshed, a.now())
			result, statusCode, resultErr = a.executeSourceRangeRead(ctx, credential, request, refreshed, rangeUserAgent, expectedBytes, phaseLimit, &rangeDuration)
			if resultErr != nil {
				if isSourceDownloadRetryStatus(statusCode) {
					a.sourceDownloadCache.invalidate(cacheKey)
				}
				return FileRangeHash{}, resultErr
			}
			return result, nil
		}
	}
	return FileRangeHash{}, resultErr
}

// fetchSourceDownloadURL 在独立阶段超时预算内获取源文件签名下载链接并累加耗时。
func (a *CookieHTTPAdapter) fetchSourceDownloadURL(
	ctx context.Context,
	credential Credential,
	pickCode, userAgent string,
	phaseLimit time.Duration,
	downloadDuration *time.Duration,
) (DownloadURLResult, error) {
	downloadCtx, cancelDownload := a.sourcePhaseContext(ctx, phaseLimit)
	defer cancelDownload()
	downloadStarted := time.Now()
	download, err := a.GetDownloadURL(downloadCtx, credential, DownloadURLRequest{
		PickCode:  pickCode,
		UserAgent: userAgent,
	})
	*downloadDuration += time.Since(downloadStarted)
	err = sourceRangeStageResult(ctx, downloadCtx, err)
	if err != nil {
		return DownloadURLResult{}, err
	}
	return download, nil
}

// executeSourceRangeRead 在独立阶段超时预算内执行单次 CDN Range 读取并累加耗时。
func (a *CookieHTTPAdapter) executeSourceRangeRead(
	ctx context.Context,
	credential Credential,
	request FileRangeRequest,
	download DownloadURLResult,
	userAgent string,
	expectedBytes int64,
	phaseLimit time.Duration,
	rangeDuration *time.Duration,
) (FileRangeHash, int, error) {
	rangeCtx, cancelRange := a.sourcePhaseContext(ctx, phaseLimit)
	defer cancelRange()
	rangeStarted := time.Now()
	result, statusCode, err := a.readFileRange(rangeCtx, credential, request, download, userAgent, expectedBytes)
	*rangeDuration += time.Since(rangeStarted)
	err = sourceRangeStageResult(ctx, rangeCtx, err)
	return result, statusCode, err
}

// isSourceDownloadRetryStatus 判断 CDN 响应状态码是否表明缓存签名链接已失效。
func isSourceDownloadRetryStatus(statusCode int) bool {
	return statusCode == http.StatusForbidden || statusCode == http.StatusUnauthorized || statusCode == http.StatusGone
}

// readFileRange observes only the CDN request and validates exact status,
// encoding, range and length before hashing, including cancellation during body reads.
func (a *CookieHTTPAdapter) readFileRange(ctx context.Context, credential Credential, request FileRangeRequest, download DownloadURLResult, userAgent string, expectedBytes int64) (result FileRangeHash, statusCode int, resultErr error) {
	ctx, observation := observeOperation(ctx, "source_range")
	defer func() { resultErr = observation.finish(ctx, resultErr) }()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, download.URL, nil)
	if err != nil {
		return FileRangeHash{}, 0, protocolError("range request build failed")
	}
	httpRequest.Header.Set("Accept", "*/*")
	httpRequest.Header.Set("Accept-Encoding", "identity")
	httpRequest.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", request.Range.Start, request.Range.End))
	httpRequest.Header.Set("User-Agent", userAgent)
	switch download.HeaderMode {
	case DownloadHeadersNone, DownloadHeadersSameUserAgent:
	case DownloadHeadersSameUserAgentAndCookie:
		httpRequest.Header.Set("Cookie", credential.Cookie)
	default:
		return FileRangeHash{}, 0, ErrDownloadURLIncompatible
	}

	response, err := observation.do(a.client, httpRequest)
	if err != nil {
		if ctx.Err() != nil {
			return FileRangeHash{}, 0, ctx.Err()
		}
		return FileRangeHash{}, 0, err
	}
	defer closeResponseBody(response.Body)
	statusCode = response.StatusCode
	if response.StatusCode != http.StatusPartialContent {
		if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
			return FileRangeHash{}, statusCode, protocolError("range response status invalid")
		}
		return FileRangeHash{}, statusCode, fmt.Errorf("%w: %v", ErrProviderUnavailable, upstream.SafeUpstreamHTTPError("p115", response.StatusCode))
	}
	if encoding := strings.TrimSpace(response.Header.Get("Content-Encoding")); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return FileRangeHash{}, statusCode, protocolError("range response encoding invalid")
	}
	if err := validateRangeResponseHeaders(response, request.Range, request.File.Size, expectedBytes); err != nil {
		return FileRangeHash{}, statusCode, err
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, expectedBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return FileRangeHash{}, statusCode, ctx.Err()
		}
		return FileRangeHash{}, statusCode, &operationFailure{cause: ErrProviderUnavailable, stage: observation.stage, reason: "response_read_failed", status: statusCode}
	}
	if int64(len(body)) != expectedBytes {
		return FileRangeHash{}, statusCode, protocolError("range response length invalid")
	}
	hash := sha1.Sum(body)
	return FileRangeHash{SHA1: strings.ToUpper(hex.EncodeToString(hash[:])), BytesRead: expectedBytes}, statusCode, nil
}

// DeleteFile serializes destructive requests by normalized Provider UID and
// deletes exactly one caller-verified file ID.
func (a *CookieHTTPAdapter) DeleteFile(ctx context.Context, credential Credential, fileID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	numericFileID, err := strconv.ParseUint(strings.TrimSpace(fileID), 10, 64)
	if err != nil || numericFileID == 0 {
		return ErrInvalidRequest
	}
	providerUserID, err := validateCookieHTTPCredential(credential)
	if err != nil {
		return err
	}
	release, err := a.deleteLocks.acquire(ctx, providerUserID)
	if err != nil {
		return err
	}
	defer release()

	form := url.Values{"fid": {strconv.FormatUint(numericFileID, 10)}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.deleteEndpoint.String(), strings.NewReader(form))
	if err != nil {
		return protocolError("delete request build failed")
	}
	request.Header.Set("Accept", "*/*")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Cookie", credential.Cookie)
	request.Header.Set("User-Agent", credential.UserAgent)

	if err := a.waitDataPlane(ctx, credential); err != nil {
		return err
	}
	response, err := a.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrProviderUnavailable, upstream.SafeUpstreamError(err, "p115"))
	}
	defer closeResponseBody(response.Body)
	if err := mapCookieAPIStatus(response.StatusCode); err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxCookieResponseBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &operationFailure{cause: ErrProviderUnavailable, stage: "delete_file", reason: "response_read_failed", status: response.StatusCode}
	}
	if len(body) > maxCookieResponseBody {
		return protocolError("delete response too large")
	}
	var result struct {
		providerErrorCodes
		State *bool `json:"state"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return protocolError("delete response JSON invalid")
	}
	if result.State == nil {
		return protocolError("delete response state missing")
	}
	if !*result.State {
		return result.rejection(cookieWrite)
	}
	return nil
}

// getJSON sends a credential-bound GET and maps transport, HTTP, size, and JSON failures without response leakage.
func (a *CookieHTTPAdapter) getJSON(
	ctx context.Context,
	endpoint *url.URL,
	params url.Values,
	credential Credential,
	target any,
) error {
	requestURL := *endpoint
	if params != nil {
		requestURL.RawQuery = params.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL.String(), nil)
	if err != nil {
		return protocolError("request build failed")
	}
	return a.doCookieJSON(request, credential, target, cookieGETStage(endpoint.Path), cookieGET)
}

// doCookieJSON 统一处理目录读写的账号限速、请求观测和安全错误映射。
func (a *CookieHTTPAdapter) doCookieJSON(request *http.Request, credential Credential, target any, stage string, scope rejectionScope) (resultErr error) {
	ctx, observation := observeOperation(request.Context(), stage)
	defer func() { resultErr = observation.finish(ctx, resultErr) }()
	if err := a.waitDataPlane(ctx, credential); err != nil {
		return err
	}
	request.Header.Set("Accept", "*/*")
	request.Header.Set("Cookie", credential.Cookie)
	request.Header.Set("User-Agent", credential.UserAgent)

	response, err := observation.do(a.client, request.WithContext(ctx))
	if err != nil {
		return err
	}
	defer closeResponseBody(response.Body)
	if err := mapCookieAPIStatus(response.StatusCode); err != nil {
		return err
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxCookieResponseBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &operationFailure{cause: ErrProviderUnavailable, stage: observation.stage, reason: "response_read_failed", status: response.StatusCode}
	}
	if len(body) > maxCookieResponseBody {
		return protocolError("response too large")
	}
	if err := json.Unmarshal(body, target); err != nil {
		// 拒绝响应可能以 false 等占位符替代成功字段，不能据此推断协议损坏。
		var rejected struct {
			providerErrorCodes
			State *bool `json:"state"`
		}
		if json.Unmarshal(body, &rejected) == nil && rejected.State != nil && !*rejected.State {
			return rejected.rejection(scope)
		}
		return protocolError("response JSON invalid")
	}
	return nil
}

// listSourceDirectory reads a stable, bounded snapshot of one directory so
// path resolution can detect duplicate names instead of accepting a first hit.
func (a *CookieHTTPAdapter) listSourceDirectory(
	ctx context.Context,
	credential Credential,
	parentID string,
) ([]sourceListEntry, error) {
	started := time.Now()
	timing, _ := ctx.Value(sourceReadTimingKey{}).(*sourceReadTiming)
	defer func() {
		if timing != nil {
			timing.listing += time.Since(started)
		}
	}()
	pageSize := a.sourceResolvePageSize
	if pageSize <= 0 || pageSize > sourceResolvePageSize {
		pageSize = sourceResolvePageSize
	}
	maxEntries := a.sourceResolveMaxEntries
	if maxEntries <= 0 || maxEntries > sourceResolveMaxEntries {
		maxEntries = sourceResolveMaxEntries
	}

	entries := make([]sourceListEntry, 0)
	expectedCount := -1
	for offset := 0; ; {
		if timing != nil {
			timing.pages++
		}
		response, count, err := a.sourceDirectoryPage(ctx, credential, parentID, pageSize, offset, maxEntries)
		if err != nil {
			return nil, err
		}
		if expectedCount < 0 {
			expectedCount = count
		} else if expectedCount != count {
			return nil, protocolError("source list count changed")
		}
		for _, raw := range response {
			entry, err := decodeSourceListEntry(raw)
			if err != nil {
				return nil, err
			}
			if entry.ParentID != parentID {
				return nil, protocolError("source list parent mismatch")
			}
			entries = append(entries, entry)
		}
		offset += len(response)
		if offset >= count {
			return entries, nil
		}
	}
}

// sourceDirectoryPage 校验分页和实际目录，防止上游回落到根目录。
func (a *CookieHTTPAdapter) sourceDirectoryPage(ctx context.Context, credential Credential, parentID string, pageSize, offset, maxEntries int) ([]json.RawMessage, int, error) {
	var response struct {
		providerErrorCodes
		State  *bool             `json:"state"`
		CID    jsonUint64        `json:"cid"`
		Count  jsonUint64        `json:"count"`
		Offset jsonUint64        `json:"offset"`
		Data   []json.RawMessage `json:"data"`
	}
	params := url.Values{
		"aid":           {"1"},
		"asc":           {"1"},
		"cid":           {parentID},
		"count_folders": {"1"},
		"cur":           {"1"},
		"fc_mix":        {"1"},
		"limit":         {strconv.Itoa(pageSize)},
		"o":             {"file_name"},
		"offset":        {strconv.Itoa(offset)},
		"show_dir":      {"1"},
	}
	if err := a.getJSON(ctx, a.sourceListEndpoint, params, credential, &response); err != nil {
		return nil, 0, err
	}
	if response.State == nil {
		return nil, 0, protocolError("source list response state missing")
	}
	if !*response.State {
		return nil, 0, response.rejection(cookieGET)
	}
	if !response.CID.set || !response.Count.set || !response.Offset.set || response.Data == nil ||
		response.Count.value > math.MaxInt || response.Offset.value > math.MaxInt {
		return nil, 0, protocolError("source list response fields missing")
	}
	if strconv.FormatUint(response.CID.value, 10) != parentID {
		return nil, 0, ErrSourceFileNotFound
	}
	count := int(response.Count.value)
	if count > maxEntries {
		return nil, 0, ErrSourceDirectoryTooLarge
	}
	if int(response.Offset.value) != offset || offset > count || offset+len(response.Data) > count {
		return nil, 0, protocolError("source list pagination invalid")
	}
	if len(response.Data) == 0 && offset < count {
		return nil, 0, protocolError("source list page empty")
	}
	return response.Data, count, nil
}

// sourceListEntry is one listed child. invalid is set only for a file whose
// identity fields failed validation: the listing stays usable for siblings,
// and only selecting that exact file fails closed.
type sourceListEntry struct {
	File
	invalid error
}

// decodeSourceListEntry maps the pinned web /files short fields without
// accepting aliases from unrelated Provider endpoints. Structural failures
// (JSON, name, directory shape) still reject the whole listing.
func decodeSourceListEntry(data json.RawMessage) (sourceListEntry, error) {
	var payload struct {
		FileID     jsonUint64 `json:"fid"`
		CategoryID jsonUint64 `json:"cid"`
		ParentID   jsonUint64 `json:"pid"`
		Name       *string    `json:"n"`
		PickCode   *string    `json:"pc"`
		SHA1       *string    `json:"sha"`
		Size       jsonUint64 `json:"s"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return sourceListEntry{}, protocolError("source list item invalid")
	}
	if payload.Name == nil || !payload.CategoryID.set {
		return sourceListEntry{}, protocolError("source list fields missing")
	}
	name := *payload.Name
	if strings.TrimSpace(name) == "" || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\r\n") {
		return sourceListEntry{}, protocolError("source list name invalid")
	}
	if !payload.FileID.set {
		if payload.CategoryID.value == 0 || !payload.ParentID.set {
			return sourceListEntry{}, protocolError("source directory fields missing")
		}
		return sourceListEntry{File: File{
			ID:          strconv.FormatUint(payload.CategoryID.value, 10),
			ParentID:    strconv.FormatUint(payload.ParentID.value, 10),
			Name:        name,
			IsDirectory: true,
		}}, nil
	}
	// Keep name and parent so path matching and the listing parent check still
	// apply; identity failures surface only if this file is selected.
	invalidFile := func(reason string) (sourceListEntry, error) {
		return sourceListEntry{
			File:    File{ParentID: strconv.FormatUint(payload.CategoryID.value, 10), Name: name},
			invalid: protocolError(reason),
		}, nil
	}
	if payload.FileID.value == 0 || payload.PickCode == nil || payload.SHA1 == nil || !payload.Size.set ||
		payload.Size.value > math.MaxInt64 {
		return invalidFile("source file fields missing")
	}
	pickCode := strings.TrimSpace(*payload.PickCode)
	if !isValidDownloadPickCode(pickCode) {
		return invalidFile("source file pickcode invalid")
	}
	normalizedSHA1, err := normalizeSHA1(*payload.SHA1)
	if err != nil {
		return invalidFile("source file hash invalid")
	}
	return sourceListEntry{File: File{
		ID:          strconv.FormatUint(payload.FileID.value, 10),
		PickCode:    pickCode,
		ParentID:    strconv.FormatUint(payload.CategoryID.value, 10),
		Name:        name,
		SHA1:        normalizedSHA1,
		Size:        int64(payload.Size.value),
		IsDirectory: false,
	}}, nil
}

type normalizedFilePathQuery struct {
	RootID   string
	Segments []string
}

type normalizedDirectoryPathQuery struct {
	RootID   string
	Segments []string
	Path     string
}

// normalizeFilePathQuery fixes the first path format to slash-separated,
// relative segments so a mapping cannot escape its configured Provider root.
func normalizeFilePathQuery(query FilePathQuery) (normalizedFilePathQuery, error) {
	rootID, err := normalizeOptionalProviderID(query.RootID)
	if err != nil || rootID == "" {
		return normalizedFilePathQuery{}, ErrInvalidRequest
	}
	pathValue := query.RelativePath
	if pathValue == "" || pathValue != strings.TrimSpace(pathValue) || !utf8.ValidString(pathValue) ||
		len(pathValue) > maxSourcePathLength || strings.HasPrefix(pathValue, "/") || strings.HasSuffix(pathValue, "/") ||
		strings.ContainsAny(pathValue, "\\\x00\r\n") {
		return normalizedFilePathQuery{}, ErrInvalidRequest
	}
	segments := strings.Split(pathValue, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || strings.TrimSpace(segment) == "" ||
			len(segment) > maxSourcePathSegmentLength {
			return normalizedFilePathQuery{}, ErrInvalidRequest
		}
	}
	return normalizedFilePathQuery{RootID: rootID, Segments: segments}, nil
}

// normalizeDirectoryPathQuery accepts one optional leading slash for admin UX
// while rejecting root, empty, escaping, or ambiguous path forms.
func normalizeDirectoryPathQuery(query DirectoryPathQuery) (normalizedDirectoryPathQuery, error) {
	rootID, err := normalizeOptionalProviderID(query.RootID)
	if err != nil || rootID == "" {
		return normalizedDirectoryPathQuery{}, ErrInvalidRequest
	}
	pathValue := query.RelativePath
	if pathValue == "" || pathValue != strings.TrimSpace(pathValue) || !utf8.ValidString(pathValue) ||
		len(pathValue) > maxSourcePathLength || strings.HasSuffix(pathValue, "/") ||
		strings.ContainsAny(pathValue, "\\\x00\r\n") {
		return normalizedDirectoryPathQuery{}, ErrInvalidRequest
	}
	pathValue = strings.TrimPrefix(pathValue, "/")
	if pathValue == "" || strings.HasPrefix(pathValue, "/") {
		return normalizedDirectoryPathQuery{}, ErrInvalidRequest
	}
	segments := strings.Split(pathValue, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || strings.TrimSpace(segment) == "" ||
			len(segment) > maxSourcePathSegmentLength {
			return normalizedDirectoryPathQuery{}, ErrInvalidRequest
		}
	}
	return normalizedDirectoryPathQuery{
		RootID: rootID, Segments: segments, Path: "/" + strings.Join(segments, "/"),
	}, nil
}

// validateFileRangeRequest accepts only a non-directory file and one inclusive
// range inside both the file size and Ember's fixed one-megabyte safety cap.
func validateFileRangeRequest(request FileRangeRequest) (int64, error) {
	if request.File.IsDirectory || !isValidDownloadPickCode(strings.TrimSpace(request.File.PickCode)) || request.File.Size <= 0 ||
		request.Range.Start < 0 || request.Range.End < request.Range.Start || request.Range.End >= request.File.Size ||
		(request.UserAgent != "" && (request.UserAgent != strings.TrimSpace(request.UserAgent) ||
			len(request.UserAgent) > maxDownloadUserAgentLength || strings.ContainsAny(request.UserAgent, "\r\n"))) {
		return 0, ErrInvalidRequest
	}
	length := request.Range.End - request.Range.Start + 1
	if length <= 0 || length > maxSourceRangeBytes {
		return 0, ErrInvalidRequest
	}
	return length, nil
}

// validateRangeResponseHeaders prevents a Provider or intermediary from
// ignoring the request and streaming more source bytes than the challenge.
func validateRangeResponseHeaders(response *http.Response, byteRange ByteRange, fileSize, expectedBytes int64) error {
	contentRanges := response.Header.Values("Content-Range")
	if len(contentRanges) != 1 {
		return protocolError("range response content-range missing")
	}
	value := strings.TrimSpace(contentRanges[0])
	if !strings.HasPrefix(value, "bytes ") {
		return protocolError("range response content-range invalid")
	}
	rangeAndSize := strings.TrimPrefix(value, "bytes ")
	rangeValue, sizeValue, found := strings.Cut(rangeAndSize, "/")
	if !found || strings.Contains(sizeValue, "/") {
		return protocolError("range response content-range invalid")
	}
	startValue, endValue, found := strings.Cut(rangeValue, "-")
	if !found || strings.Contains(endValue, "-") {
		return protocolError("range response content-range invalid")
	}
	start, startErr := strconv.ParseInt(startValue, 10, 64)
	end, endErr := strconv.ParseInt(endValue, 10, 64)
	total, totalErr := strconv.ParseInt(sizeValue, 10, 64)
	if startErr != nil || endErr != nil || totalErr != nil || start != byteRange.Start || end != byteRange.End || total != fileSize {
		return protocolError("range response content-range mismatch")
	}
	if response.ContentLength != expectedBytes {
		return protocolError("range response content-length mismatch")
	}
	return nil
}

// decodeSHASearchFile converts the legacy single-result object into Provider-neutral file identity.
func decodeSHASearchFile(data json.RawMessage) (File, error) {
	if len(data) == 0 || string(data) == "null" {
		return File{}, protocolError("SHA1 search data missing")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return File{}, protocolError("SHA1 search data invalid")
	}
	_, hasFileID := fields["file_id"]
	_, hasCategoryID := fields["category_id"]
	if !hasFileID && !hasCategoryID {
		return decodeWebSHASearchFile(data)
	}

	var payload struct {
		FileID     jsonUint64 `json:"file_id"`
		ParentID   jsonUint64 `json:"parent_id"`
		CategoryID jsonUint64 `json:"category_id"`
		FileName   *string    `json:"file_name"`
		PickCode   *string    `json:"pick_code"`
		SHA1       *string    `json:"sha1"`
		FileSHA1   *string    `json:"file_sha1"`
		FileSize   jsonUint64 `json:"file_size"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return File{}, protocolError("SHA1 search data invalid")
	}
	parentID, err := chooseProviderID(payload.ParentID, payload.CategoryID)
	if err != nil {
		return File{}, err
	}
	sha1Value, err := chooseProviderSHA1(payload.SHA1, payload.FileSHA1)
	if err != nil {
		return File{}, err
	}
	if !payload.FileID.set || payload.FileID.value == 0 || !parentID.set ||
		payload.FileName == nil || payload.PickCode == nil || sha1Value == nil || !payload.FileSize.set ||
		payload.FileSize.value > math.MaxInt64 {
		return File{}, protocolError("SHA1 search fields missing")
	}
	name := *payload.FileName
	pickCode := strings.TrimSpace(*payload.PickCode)
	if strings.TrimSpace(name) == "" || pickCode == "" || strings.ContainsAny(name+pickCode, "\r\n") {
		return File{}, protocolError("SHA1 search fields invalid")
	}

	rawSHA1 := strings.TrimSpace(*sha1Value)
	isDirectory := rawSHA1 == ""
	normalizedSHA1 := ""
	if !isDirectory {
		var err error
		normalizedSHA1, err = normalizeSHA1(rawSHA1)
		if err != nil {
			return File{}, protocolError("SHA1 search hash invalid")
		}
	}
	return File{
		ID:          strconv.FormatUint(payload.FileID.value, 10),
		PickCode:    pickCode,
		ParentID:    strconv.FormatUint(parentID.value, 10),
		Name:        name,
		SHA1:        normalizedSHA1,
		Size:        int64(payload.FileSize.value),
		IsDirectory: isDirectory,
	}, nil
}

// decodeWebSHASearchFile maps the short Web fields used by the pinned
// fs_shasearch normalizer into a complete Provider-neutral file identity.
func decodeWebSHASearchFile(data json.RawMessage) (File, error) {
	var payload struct {
		FileID       jsonUint64 `json:"fid"`
		ParentID     jsonUint64 `json:"cid"`
		Name         *string    `json:"n"`
		FallbackName *string    `json:"fn"`
		LongName     *string    `json:"file_name"`
		PickCode     *string    `json:"pc"`
		SHA1         *string    `json:"sha"`
		FallbackSHA1 *string    `json:"sha1"`
		Size         jsonUint64 `json:"s"`
		FallbackSize jsonUint64 `json:"fs"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return File{}, protocolError("SHA1 search data invalid")
	}
	name := firstProviderString(payload.Name, payload.FallbackName, payload.LongName)
	sha1Value := firstProviderString(payload.SHA1, payload.FallbackSHA1)
	size := firstProviderUint64(payload.Size, payload.FallbackSize)
	if !payload.FileID.set || payload.FileID.value == 0 || !payload.ParentID.set ||
		name == nil || payload.PickCode == nil || sha1Value == nil || !size.set || size.value > math.MaxInt64 {
		return File{}, protocolError("SHA1 search fields missing")
	}
	fileName := *name
	pickCode := strings.TrimSpace(*payload.PickCode)
	if strings.TrimSpace(fileName) == "" || pickCode == "" || strings.ContainsAny(fileName+pickCode, "\r\n") {
		return File{}, protocolError("SHA1 search fields invalid")
	}
	rawSHA1 := strings.TrimSpace(*sha1Value)
	isDirectory := rawSHA1 == ""
	normalizedSHA1 := ""
	if !isDirectory {
		var err error
		normalizedSHA1, err = normalizeSHA1(rawSHA1)
		if err != nil {
			return File{}, protocolError("SHA1 search hash invalid")
		}
	}
	return File{
		ID:          strconv.FormatUint(payload.FileID.value, 10),
		PickCode:    pickCode,
		ParentID:    strconv.FormatUint(payload.ParentID.value, 10),
		Name:        fileName,
		SHA1:        normalizedSHA1,
		Size:        int64(size.value),
		IsDirectory: isDirectory,
	}, nil
}

// firstProviderString mirrors the pinned Web normalizer's first non-empty
// alias selection while preserving an explicit empty value for validation.
func firstProviderString(values ...*string) *string {
	for _, value := range values {
		if value != nil && *value != "" {
			return value
		}
	}
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

// firstProviderUint64 mirrors the pinned Web normalizer's first non-zero
// numeric alias selection while preserving an explicit zero for validation.
func firstProviderUint64(values ...jsonUint64) jsonUint64 {
	for _, value := range values {
		if value.set && value.value != 0 {
			return value
		}
	}
	for _, value := range values {
		if value.set {
			return value
		}
	}
	return jsonUint64{}
}

// decodeTargetSearchFile maps the pinned web search short fields into a complete file identity.
func decodeTargetSearchFile(data json.RawMessage) (File, error) {
	var payload struct {
		FileID   jsonUint64 `json:"fid"`
		ParentID jsonUint64 `json:"cid"`
		Name     *string    `json:"n"`
		PickCode *string    `json:"pc"`
		SHA1     *string    `json:"sha"`
		Size     jsonUint64 `json:"s"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return File{}, protocolError("target search item invalid")
	}
	if !payload.FileID.set || payload.FileID.value == 0 || !payload.ParentID.set ||
		payload.Name == nil || payload.PickCode == nil || payload.SHA1 == nil || !payload.Size.set ||
		payload.Size.value > math.MaxInt64 {
		return File{}, protocolError("target search fields missing")
	}
	name := *payload.Name
	pickCode := strings.TrimSpace(*payload.PickCode)
	if strings.TrimSpace(name) == "" || pickCode == "" || strings.ContainsAny(name+pickCode, "\r\n") {
		return File{}, protocolError("target search fields invalid")
	}
	rawSHA1 := strings.TrimSpace(*payload.SHA1)
	isDirectory := rawSHA1 == ""
	normalizedSHA1 := ""
	if !isDirectory {
		var err error
		normalizedSHA1, err = normalizeSHA1(rawSHA1)
		if err != nil {
			return File{}, protocolError("target search hash invalid")
		}
	}
	return File{
		ID:          strconv.FormatUint(payload.FileID.value, 10),
		PickCode:    pickCode,
		ParentID:    strconv.FormatUint(payload.ParentID.value, 10),
		Name:        name,
		SHA1:        normalizedSHA1,
		Size:        int64(payload.Size.value),
		IsDirectory: isDirectory,
	}, nil
}

// chooseProviderID accepts the two parent-ID field names observed in the pinned response normalizer.
func chooseProviderID(parentID, categoryID jsonUint64) (jsonUint64, error) {
	if parentID.set && categoryID.set && parentID.value != categoryID.value {
		return jsonUint64{}, protocolError("SHA1 search parent fields conflict")
	}
	if parentID.set {
		return parentID, nil
	}
	return categoryID, nil
}

// chooseProviderSHA1 accepts the two SHA1 field names observed in the pinned response normalizer.
func chooseProviderSHA1(sha1Value, fileSHA1 *string) (*string, error) {
	if sha1Value != nil && fileSHA1 != nil && !strings.EqualFold(strings.TrimSpace(*sha1Value), strings.TrimSpace(*fileSHA1)) {
		return nil, protocolError("SHA1 search hash fields conflict")
	}
	if sha1Value != nil {
		return sha1Value, nil
	}
	return fileSHA1, nil
}

type normalizedRapidUploadRequest struct {
	FileName       string
	SHA1           string
	Size           int64
	TargetParentID string
	PreID          string
	SignKey        string
	SignValue      string
}

// normalizeRapidUploadRequest validates content identity and challenge fields before upload-info lookup.
func normalizeRapidUploadRequest(request RapidUploadRequest) (normalizedRapidUploadRequest, error) {
	fileName := request.FileName
	if strings.TrimSpace(fileName) == "" || !utf8.ValidString(fileName) || len(fileName) > 1024 || strings.ContainsAny(fileName, "\r\n") {
		return normalizedRapidUploadRequest{}, ErrInvalidRequest
	}
	sha1Value, err := normalizeSHA1(request.SHA1)
	if err != nil || request.Size <= 0 {
		return normalizedRapidUploadRequest{}, ErrInvalidRequest
	}
	targetParentID, err := normalizeOptionalProviderID(request.TargetParentID)
	if err != nil || targetParentID == "" {
		return normalizedRapidUploadRequest{}, ErrInvalidRequest
	}
	preID := ""
	if strings.TrimSpace(request.PreID) != "" {
		preID, err = normalizeSHA1(request.PreID)
		if err != nil {
			return normalizedRapidUploadRequest{}, ErrInvalidRequest
		}
	}
	signKey := request.SignKey
	signValue := strings.TrimSpace(request.SignValue)
	if (signKey == "") != (signValue == "") || len(signKey) > 1024 ||
		signKey != strings.TrimSpace(signKey) || strings.ContainsAny(signKey, "\r\n") || !isASCIIProtocolValue(signKey) {
		return normalizedRapidUploadRequest{}, ErrInvalidRequest
	}
	if signValue != "" {
		signValue, err = normalizeSHA1(signValue)
		if err != nil {
			return normalizedRapidUploadRequest{}, ErrInvalidRequest
		}
	}
	return normalizedRapidUploadRequest{
		FileName:       fileName,
		SHA1:           sha1Value,
		Size:           request.Size,
		TargetParentID: targetParentID,
		PreID:          preID,
		SignKey:        signKey,
		SignValue:      signValue,
	}, nil
}

// mapRapidUploadResponse parses decrypted JSON without retaining provider messages or response bodies.
func mapRapidUploadResponse(plaintext []byte, fileSize int64) (RapidUploadResult, error) {
	var response struct {
		providerErrorCodes
		State      *bool            `json:"state"`
		Status     jsonUint64       `json:"status"`
		StatusCode jsonProviderCode `json:"statuscode"`
		SignKey    *string          `json:"sign_key"`
		SignCheck  *string          `json:"sign_check"`
	}
	if err := json.Unmarshal(plaintext, &response); err != nil {
		return RapidUploadResult{}, protocolError("upload response JSON invalid")
	}
	rejected := response.State != nil && !*response.State
	var errno jsonProviderCode
	if len(response.Errno) != 0 && errno.UnmarshalJSON(response.Errno) != nil && !rejected {
		return RapidUploadResult{}, protocolError("upload response JSON invalid")
	}
	providerCode := response.StatusCode.value
	if providerCode == "" {
		providerCode = errno.value
	}
	if rejected {
		// 秒传 statuscode 属于独立状态机，只有明确拒绝时才读取通用业务码。
		rejection := response.rejection(cookieWrite)
		if !errors.Is(rejection, ErrProviderRejected) {
			return RapidUploadResult{}, rejection
		}
		return RapidUploadResult{Status: RapidUploadProviderRejected, ProviderCode: providerCode, RejectionDetail: InspectFailureDetail(rejection)}, nil
	}
	if !response.Status.set {
		return RapidUploadResult{}, protocolError("upload status missing")
	}

	result := RapidUploadResult{ProviderCode: providerCode}
	switch response.Status.value {
	case 1:
		result.Status = RapidUploadOrdinaryUploadRequired
	case 2:
		result.Status = RapidUploadReused
	case 7:
		if response.SignKey == nil || response.SignCheck == nil {
			return RapidUploadResult{}, protocolError("upload challenge fields missing")
		}
		signKey := *response.SignKey
		if signKey == "" || signKey != strings.TrimSpace(signKey) || len(signKey) > 1024 ||
			strings.ContainsAny(signKey, "\r\n") || !isASCIIProtocolValue(signKey) {
			return RapidUploadResult{}, protocolError("upload challenge key invalid")
		}
		byteRange, err := parseRapidUploadRange(*response.SignCheck, fileSize)
		if err != nil {
			return RapidUploadResult{}, err
		}
		result.Status = RapidUploadRangeChallenge
		result.Challenge = &RapidUploadChallenge{Range: byteRange, SignKey: signKey}
	default:
		result.Status = RapidUploadProviderRejected
	}
	return result, nil
}

// parseRapidUploadRange validates the inclusive sign_check range against the source file size.
func parseRapidUploadRange(value string, fileSize int64) (ByteRange, error) {
	value = strings.TrimSpace(value)
	startValue, endValue, found := strings.Cut(value, "-")
	if !found || strings.Contains(endValue, "-") || startValue == "" || endValue == "" {
		return ByteRange{}, protocolError("upload challenge range invalid")
	}
	start, err := strconv.ParseInt(startValue, 10, 64)
	if err != nil {
		return ByteRange{}, protocolError("upload challenge range invalid")
	}
	end, err := strconv.ParseInt(endValue, 10, 64)
	if err != nil || start < 0 || end < start || end >= fileSize {
		return ByteRange{}, protocolError("upload challenge range invalid")
	}
	return ByteRange{Start: start, End: end}, nil
}

type providerErrorCodes struct {
	Errno json.RawMessage `json:"errno"`
	ErrNo json.RawMessage `json:"errNo"`
	Code  json.RawMessage `json:"code"`
}

type rejectionScope uint8

const (
	cookieGET rejectionScope = iota
	chromeDownload
	cookieWrite
)

// providerRejection 只允许向日志传递固定字段名和短数字错误码。
type providerRejection struct {
	cause       error
	field, code string
}

func (e *providerRejection) Error() string { return e.cause.Error() }
func (e *providerRejection) Unwrap() error { return e.cause }

// rejection 只处理 state=false。冲突或畸形码不得触发冷却、停用或文件失效。
func (codes providerErrorCodes) rejection(scope rejectionScope) error {
	failure := &providerRejection{cause: ErrProviderRejected}
	for _, candidate := range [...]struct {
		field string
		raw   json.RawMessage
	}{{"errno", codes.Errno}, {"errNo", codes.ErrNo}, {"code", codes.Code}} {
		if len(candidate.raw) == 0 || string(candidate.raw) == "null" {
			continue
		}
		value := providerCodeValue(candidate.raw)
		if value == "0" {
			continue
		}
		if value == "" || len(value) > 8 || strings.Trim(value, "0123456789") != "" {
			return ErrProviderRejected
		}
		if failure.code != "" && failure.code != value {
			return ErrProviderRejected
		}
		if failure.code == "" {
			failure.code, failure.field = value, candidate.field
		}
	}
	if failure.code == "" {
		return ErrProviderRejected
	}
	switch failure.code {
	case "590075":
		failure.cause = ErrProviderRateLimited
	case "911":
		failure.cause = ErrProviderRiskControl
	case "99", "990001":
		if scope != cookieWrite && failure.field != "code" {
			failure.cause = ErrCredentialRejected
		}
	case "70005", "231011", "50003", "50015":
		if scope == chromeDownload && failure.field != "code" {
			failure.cause = ErrFileUnavailable
		}
	}
	return failure
}

// providerCodeValue returns a validated code or empty for missing/malformed input.
func providerCodeValue(raw json.RawMessage) string {
	var code jsonProviderCode
	if len(raw) == 0 || json.Unmarshal(raw, &code) != nil {
		return ""
	}
	return code.value
}

// decodeChromeDownloadURL requires one pickcode-bound entry before treating
// false/null/empty URLs as file failures instead of account protocol failures.
func decodeChromeDownloadURL(plaintext []byte, expectedPickCode string) (string, error) {
	var entries map[string]struct {
		PickCode *string         `json:"pick_code"`
		URL      json.RawMessage `json:"url"`
	}
	if err := json.Unmarshal(plaintext, &entries); err != nil {
		return "", protocolError("download data JSON invalid")
	}
	if len(entries) != 1 {
		return "", protocolError("download data entry count invalid")
	}
	for _, entry := range entries {
		if entry.PickCode == nil || *entry.PickCode != expectedPickCode {
			return "", protocolError("download pickcode mismatch")
		}
		raw := bytes.TrimSpace(entry.URL)
		if len(raw) == 0 || bytes.Equal(raw, []byte("false")) || bytes.Equal(raw, []byte("null")) {
			return "", ErrFileUnavailable
		}
		var download struct {
			Value *string `json:"url"`
		}
		if err := json.Unmarshal(raw, &download); err != nil {
			return "", protocolError("download URL object invalid")
		}
		if download.Value == nil || strings.TrimSpace(*download.Value) == "" {
			return "", ErrFileUnavailable
		}
		return *download.Value, nil
	}
	return "", protocolError("download data missing")
}

// parseDownloadURL validates the redirect target and maps provider t/c/f query semantics.
func parseDownloadURL(rawURL string, now time.Time, hostAllowed func(string) bool) (DownloadURLResult, error) {
	if rawURL == "" || rawURL != strings.TrimSpace(rawURL) || len(rawURL) > maxDownloadURLLength {
		return DownloadURLResult{}, protocolError("download URL invalid")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || !parsed.IsAbs() || parsed.Opaque != "" || parsed.Host == "" || parsed.Path == "" {
		return DownloadURLResult{}, protocolError("download URL invalid")
	}
	hostname := strings.ToLower(parsed.Hostname())
	safeScheme := safeDownloadURLScheme(parsed.Scheme)
	safeHostname := safeDownloadURLHostname(hostname)
	if parsed.Scheme != "https" {
		return DownloadURLResult{}, downloadURLPolicyError(DownloadURLPolicySchemeNotHTTPS, safeScheme, safeHostname)
	}
	if parsed.User != nil {
		return DownloadURLResult{}, downloadURLPolicyError(DownloadURLPolicyUserinfo, safeScheme, safeHostname)
	}
	if parsed.Port() != "" {
		return DownloadURLResult{}, downloadURLPolicyError(DownloadURLPolicyExplicitPort, safeScheme, safeHostname)
	}
	if parsed.Fragment != "" {
		return DownloadURLResult{}, downloadURLPolicyError(DownloadURLPolicyFragment, safeScheme, safeHostname)
	}
	if net.ParseIP(hostname) != nil {
		return DownloadURLResult{}, downloadURLPolicyError(DownloadURLPolicyIPLiteral, safeScheme, "")
	}
	if !hostAllowed(hostname) {
		return DownloadURLResult{}, downloadURLPolicyError(DownloadURLPolicyHostNotAllowed, safeScheme, safeHostname)
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return DownloadURLResult{}, protocolError("download URL query invalid")
	}
	expiryValue, err := singleDownloadQueryValue(query, "t")
	if err != nil {
		return DownloadURLResult{}, err
	}
	expiryUnix, err := strconv.ParseInt(expiryValue, 10, 64)
	if err != nil || expiryUnix <= 0 {
		return DownloadURLResult{}, protocolError("download URL expiry invalid")
	}
	expiresAt := time.Unix(expiryUnix, 0).UTC()
	if !expiresAt.After(now) {
		return DownloadURLResult{}, ErrDownloadURLExpired
	}
	concurrencyValue, err := singleDownloadQueryValue(query, "c")
	if err != nil {
		return DownloadURLResult{}, err
	}
	concurrentOpenLimit, err := strconv.ParseInt(concurrencyValue, 10, 64)
	if err != nil {
		return DownloadURLResult{}, protocolError("download URL concurrency invalid")
	}
	if concurrentOpenLimit < 0 {
		return DownloadURLResult{}, ErrFileUnavailable
	}
	flag, err := singleDownloadQueryValue(query, "f")
	if err != nil {
		return DownloadURLResult{}, err
	}
	var headerMode DownloadHeaderMode
	switch flag {
	case "", "0":
		headerMode = DownloadHeadersNone
	case "1":
		headerMode = DownloadHeadersSameUserAgent
	case "3":
		headerMode = DownloadHeadersSameUserAgentAndCookie
	default:
		return DownloadURLResult{}, ErrDownloadURLIncompatible
	}
	return DownloadURLResult{
		URL:                 rawURL,
		ExpiresAt:           expiresAt,
		HeaderMode:          headerMode,
		ConcurrentOpenLimit: concurrentOpenLimit,
	}, nil
}

func downloadURLPolicyError(reason DownloadURLPolicyReason, scheme, host string) error {
	return &DownloadURLPolicyError{Reason: reason, Scheme: scheme, Host: host}
}

func safeDownloadURLScheme(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "http" || value == "https" {
		return value
	}
	return "other"
}

func safeDownloadURLHostname(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || len(value) > 253 {
		return ""
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') ||
			character == '.' || character == '-' {
			continue
		}
		return ""
	}
	return value
}

func singleDownloadQueryValue(query url.Values, key string) (string, error) {
	values, exists := query[key]
	if !exists || len(values) != 1 {
		return "", protocolError("download URL query field invalid")
	}
	return values[0], nil
}

// IsAllowedDownloadHost 为 Gateway 跳转与直链缓存提供统一的 115 域名边界。
func IsAllowedDownloadHost(hostname string) bool {
	return isAllowed115DownloadHost(hostname)
}

// isAllowed115DownloadHost 仅接纳 115 下载根域及带点边界的子域。
func isAllowed115DownloadHost(hostname string) bool {
	return hostname == "115.com" || strings.HasSuffix(hostname, ".115.com") ||
		hostname == "115cdn.net" || strings.HasSuffix(hostname, ".115cdn.net")
}

// isValidDownloadPickCode accepts one lowercase file pickcode and rejects directory-like f prefixes.
func isValidDownloadPickCode(value string) bool {
	if len(value) < 6 || len(value) > 64 || strings.HasPrefix(value, "f") {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if (character < '0' || character > '9') && (character < 'a' || character > 'z') {
			return false
		}
	}
	return true
}

// cookieUploadUserAgent reproduces the pinned upload endpoint's version-bound client identity.
func cookieUploadUserAgent(appVersion string) string {
	return fmt.Sprintf("Mozilla/5.0 115disk/%s 115Browser/%s 115wangpan_android/%s", appVersion, appVersion, appVersion)
}

func isASCIIProtocolValue(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] > 0x7f {
			return false
		}
	}
	return true
}

// validateCookieHTTPCredential rejects malformed Cookies and header injection before any network call.
func validateCookieHTTPCredential(credential Credential) (string, error) {
	providerUserID, err := parseCookieProviderUserID(credential.Cookie)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(credential.UserAgent) == "" || strings.ContainsAny(credential.Cookie+credential.UserAgent, "\r\n") {
		return "", ErrCredentialRejected
	}
	return providerUserID, nil
}

// normalizeSHA1 validates the content identifier and returns the canonical uppercase representation.
func normalizeSHA1(value string) (string, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if len(value) != 40 {
		return "", ErrInvalidRequest
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", ErrInvalidRequest
	}
	return value, nil
}

// normalizeOptionalProviderID canonicalizes a decimal 115 identifier used only for local response filtering.
func normalizeOptionalProviderID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	numericID, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return "", ErrInvalidRequest
	}
	return strconv.FormatUint(numericID, 10), nil
}

// parseCookieHTTPEndpoint accepts only absolute HTTP(S) endpoints without credentials, fragments, or query state.
func parseCookieHTTPEndpoint(value string) (*url.URL, error) {
	parsed, err := url.ParseRequestURI(strings.TrimSpace(value))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
		return nil, protocolError("endpoint invalid")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, protocolError("endpoint scheme invalid")
	}
	return parsed, nil
}

// responseDrainLimit bounds how much of an unread body is discarded so the
// connection can return to the pool; larger leftovers (for example a 200 full
// file answering a Range request) are closed without reuse.
const responseDrainLimit = 64 << 10

// closeResponseBody drains a bounded remainder before closing, letting error
// and early-return paths keep their keep-alive connection.
func closeResponseBody(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, responseDrainLimit))
	_ = body.Close()
}

// cookieHTTPClientTimeout bounds one whole Cookie request including its body.
const cookieHTTPClientTimeout = 10 * time.Second

// newCookieHTTPClient applies the shared timeout and fail-closed redirect
// policy for Cookie endpoints over the process-wide 115 connection pool.
func newCookieHTTPClient() *http.Client {
	return &http.Client{
		Transport: sharedCookieTransport(),
		Timeout:   cookieHTTPClientTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// waitForCookieTargetPoll waits without leaking a timer and returns context cancellation unchanged.
func waitForCookieTargetPoll(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func protocolError(reason string) error {
	return &protocolFailure{reason: reason}
}

func rapidUploadProtocolError(
	phase RapidUploadProtocolPhase,
	response *http.Response,
	body []byte,
) *RapidUploadProtocolError {
	evidence := &RapidUploadProtocolError{Phase: phase}
	if response != nil {
		evidence.ContentType = safeRapidUploadContentType(response.Header.Get("Content-Type"))
	}
	if body != nil {
		evidence.BodyBytes = len(body)
		evidence.BodyShape = safeRapidUploadBodyShape(body)
	}
	return evidence
}

func safeRapidUploadContentType(value string) string {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(value))
	if err != nil {
		return "unknown"
	}
	switch strings.ToLower(mediaType) {
	case "application/json", "application/octet-stream", "text/plain":
		return strings.ToLower(mediaType)
	default:
		return "other"
	}
}

func safeRapidUploadBodyShape(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return "empty"
	}
	switch trimmed[0] {
	case '{':
		return "json_object"
	case '[':
		return "json_array"
	default:
		return "binary"
	}
}

type jsonUint64 struct {
	value uint64
	set   bool
}

// UnmarshalJSON accepts the number-or-decimal-string shape used by legacy 115 identifiers and sizes.
func (value *jsonUint64) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		var decoded string
		if err := json.Unmarshal(data, &decoded); err != nil {
			return err
		}
		raw = strings.TrimSpace(decoded)
	}
	if raw == "" || raw == "null" {
		return fmt.Errorf("integer missing")
	}
	parsed, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return err
	}
	value.value = parsed
	value.set = true
	return nil
}

type jsonProviderCode struct {
	value string
}

// UnmarshalJSON accepts a short number-or-string provider code and rejects message-shaped values.
func (code *jsonProviderCode) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		return nil
	}
	if raw[0] == '"' {
		if err := json.Unmarshal(data, &raw); err != nil {
			return err
		}
		raw = strings.TrimSpace(raw)
	} else {
		if _, err := strconv.ParseInt(raw, 10, 64); err != nil {
			return err
		}
	}
	if raw == "" || len(raw) > 64 || !isSafeProviderCode(raw) {
		return fmt.Errorf("provider code invalid")
	}
	code.value = raw
	return nil
}

func isSafeProviderCode(value string) bool {
	for index := 0; index < len(value); index++ {
		character := value[index]
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '_' || character == '-' || character == '.' {
			continue
		}
		return false
	}
	return true
}
