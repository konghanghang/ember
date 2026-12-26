package p115

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Share 仅供投稿服务加密保存及调用固定的分享接口。
type Share struct {
	Code     string `json:"code"`
	Password string `json:"password"`
}

type ShareItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

var (
	shareURL      = regexp.MustCompile(`(?i)(?:^|[\s\p{Han}：:，。；【（(<"「])((?:https?://)?(?:www\.)?115(?:cdn|vod)?\.com/s/[^\s\p{Han}，。；：、【】（）<>「」"']+)`)
	shareCode     = regexp.MustCompile(`^[a-zA-Z0-9]{1,128}$`)
	passwordLabel = regexp.MustCompile(`(?:提取码|访问码|接收码|密码)[\s:：]+([a-zA-Z0-9]+)`)
	sharePassword = regexp.MustCompile(`^[a-zA-Z0-9]{0,32}$`)
)

func (s Share) valid() bool {
	return shareCode.MatchString(s.Code) && sharePassword.MatchString(s.Password)
}

// ParseShare 只从单条分享提取标识与提取码，不将原始链接作为请求地址。
func ParseShare(text, password string) (Share, error) {
	matches := shareURL.FindAllStringSubmatch(text, 2)
	if len(matches) != 1 {
		return Share{}, ErrInvalidRequest
	}
	raw := strings.TrimRight(matches[0][1], ".,;!)")
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Port() != "" || !strings.HasPrefix(u.EscapedPath(), "/s/") {
		return Share{}, ErrInvalidRequest
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(params["password"]) > 1 {
		return Share{}, ErrInvalidRequest
	}
	result := Share{Code: strings.TrimSuffix(strings.TrimPrefix(u.EscapedPath(), "/s/"), "/"), Password: strings.TrimSpace(password)}
	keys := []string{params.Get("password")}
	for _, label := range passwordLabel.FindAllStringSubmatch(text, -1) {
		keys = append(keys, label[1])
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		if result.Password != "" && result.Password != key {
			return Share{}, ErrInvalidRequest
		}
		result.Password = key
	}
	if !result.valid() {
		return Share{}, ErrInvalidRequest
	}
	return result, nil
}

// ValidateShareDirectory 限制后台设置与实际接收使用相同的非根绝对目录。
func ValidateShareDirectory(dir string) error {
	if !strings.HasPrefix(dir, "/") || strings.IndexFunc(dir, unicode.IsControl) >= 0 {
		return ErrInvalidRequest
	}
	query, err := normalizeDirectoryPathQuery(DirectoryPathQuery{RootID: "0", RelativePath: dir})
	if err != nil {
		return err
	}
	for _, seg := range query.Segments {
		if strings.TrimSpace(seg) != seg {
			return ErrInvalidRequest
		}
	}
	return nil
}
