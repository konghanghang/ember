package emby

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// ErrEmbyUserConfigurationMissing 表示 UserDto 未返回 Configuration，不能据此整体回写用户配置。
var ErrEmbyUserConfigurationMissing = errors.New("Emby 用户配置缺失")

// GetUserConfigurationRaw 读取 Emby 用户完整 UserConfiguration，保留全部字段供整体回写。
func (s *EmbyService) GetUserConfigurationRaw(embyUserID string) (map[string]any, error) {
	embyUserID = strings.TrimSpace(embyUserID)
	if embyUserID == "" {
		return nil, errors.New("embyUserId 不能为空")
	}
	body, err := s.getWithAPIKey("/emby/Users/"+url.PathEscape(embyUserID), nil)
	if err != nil {
		return nil, err
	}
	var user struct {
		Configuration map[string]any `json:"Configuration"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		return nil, fmt.Errorf("解析 Emby 用户配置失败: %w", err)
	}
	if user.Configuration == nil {
		return nil, ErrEmbyUserConfigurationMissing
	}
	return user.Configuration, nil
}

// SetUserConfigurationRaw 以完整 UserConfiguration 覆盖写入；调用方必须基于 GetUserConfigurationRaw 的结果修改。
func (s *EmbyService) SetUserConfigurationRaw(embyUserID string, configuration map[string]any) error {
	if err := s.ensureConfigured(); err != nil {
		return err
	}
	embyUserID = strings.TrimSpace(embyUserID)
	if embyUserID == "" {
		return errors.New("embyUserId 不能为空")
	}
	payload, err := json.Marshal(configuration)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/emby/Users/%s/Configuration", strings.TrimRight(s.baseURL, "/"), url.PathEscape(embyUserID))
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Emby-Token", s.apiKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接到 Emby 服务器：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		body, _ := io.ReadAll(resp.Body)
		return &embyHTTPStatusError{StatusCode: resp.StatusCode, Body: sanitizeEmbyErrorBody(body)}
	}
	return nil
}
