package playbackgateway

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
)

const (
	localMediaPrefixEnv = "PLAYBACK_GATEWAY_LOCAL_MEDIA_PREFIX"
	localMediaRootEnv   = "PLAYBACK_GATEWAY_LOCAL_MEDIA_ROOT"
)

var (
	ErrRuntimeLocalMediaConfigInvalid   = fmt.Errorf("%w: local media configuration invalid", ErrRuntimeConfig)
	ErrRuntimeLocalMediaRootUnavailable = fmt.Errorf("%w: local media root unavailable", ErrRuntimeConfig)
)

// localMediaConfig 保存本地媒体源的部署路径；两项都为空表示关闭。
type localMediaConfig struct {
	prefix string
	root   string
}

// enabled 判断部署是否启用了本地媒体源。
func (config localMediaConfig) enabled() bool {
	return config.prefix != "" || config.root != ""
}

// loadLocalMediaConfig 读取并校验本地媒体源环境变量。
// 两项都为空时关闭；只配置一项或任一路径不规范时返回配置错误，使 Gateway 拒绝启动。
func loadLocalMediaConfig(getenv func(string) string) (localMediaConfig, error) {
	config := localMediaConfig{prefix: getenv(localMediaPrefixEnv), root: getenv(localMediaRootEnv)}
	if !config.enabled() {
		return localMediaConfig{}, nil
	}
	if !validLocalMediaRootPath(config.prefix) || !validLocalMediaRootPath(config.root) {
		return localMediaConfig{}, ErrRuntimeLocalMediaConfigInvalid
	}
	return config, nil
}

// validLocalMediaRootPath 只接受规范、非根目录的绝对 POSIX 路径。
func validLocalMediaRootPath(value string) bool {
	return validExactNonEmpty(value) && validLocalMediaPathText(value) &&
		path.IsAbs(value) && value != "/" && path.Clean(value) == value
}

// validLocalMediaPathText 拒绝反斜杠与控制字符，避免歧义路径和日志注入。
func validLocalMediaPathText(value string) bool {
	for _, char := range value {
		if char == '\\' || char < 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

// localMediaSource 只读提供本地根目录内、与 Emby 播放路径前缀对应的媒体文件。
// 所有打开都经过 os.Root，越出根目录的路径以及越界或绝对路径的符号链接由标准库拒绝。
type localMediaSource struct {
	prefix string
	root   *os.Root
}

// openLocalMediaSource 按配置打开本地根目录；未启用时返回 nil。
func openLocalMediaSource(config localMediaConfig) (*localMediaSource, error) {
	if !config.enabled() {
		return nil, nil
	}
	root, err := os.OpenRoot(config.root)
	if err != nil {
		return nil, ErrRuntimeLocalMediaRootUnavailable
	}
	info, err := root.Stat(".")
	if err != nil || !info.IsDir() {
		_ = root.Close()
		return nil, ErrRuntimeLocalMediaRootUnavailable
	}
	return &localMediaSource{prefix: config.prefix, root: root}, nil
}

// enabled 判断本地媒体源是否可用。
func (source *localMediaSource) enabled() bool {
	return source != nil && source.root != nil
}

// Close 释放根目录句柄；未启用时无操作。
func (source *localMediaSource) Close() error {
	if !source.enabled() {
		return nil
	}
	return source.root.Close()
}

// open 把已核验的 Emby MediaSource Path 映射到本地根目录并只读打开。
// expectedSize 为正数时必须与本地文件大小相等，否则视为不同版本；
// 未命中时返回固定原因码，调用方据此回退 Emby。
func (source *localMediaSource) open(mediaPath string, expectedSize int64) (*os.File, fs.FileInfo, string) {
	if !source.enabled() {
		return nil, nil, "local_disabled"
	}
	relative, reason := source.relativePath(mediaPath)
	if reason != "" {
		return nil, nil, reason
	}
	// 先按路径检查类型，避免以阻塞方式打开 FIFO 等特殊文件。
	info, err := source.root.Stat(relative)
	if err != nil {
		return nil, nil, localMediaOpenReason(err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, "local_not_regular"
	}
	file, err := source.root.OpenFile(relative, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, localMediaOpenReason(err)
	}
	// 以已打开句柄复核，防止检查与打开之间文件被替换为非普通文件。
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, "local_not_regular"
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		_ = file.Close()
		return nil, nil, "local_size_mismatch"
	}
	return file, info, ""
}

// relativePath 校验媒体路径文本与前缀边界，返回根目录内的相对路径。
func (source *localMediaSource) relativePath(mediaPath string) (string, string) {
	if mediaPath == "" || !validLocalMediaPathText(mediaPath) || !path.IsAbs(mediaPath) || path.Clean(mediaPath) != mediaPath {
		return "", "local_path_invalid"
	}
	relative, found := strings.CutPrefix(mediaPath, source.prefix+"/")
	if !found {
		return "", "local_not_mapped"
	}
	if !fs.ValidPath(relative) || relative == "." {
		return "", "local_path_invalid"
	}
	return relative, ""
}

// localMediaOpenReason 把打开失败归入固定原因码；越界错误由 os.Root 产生且未导出，统一归为打开失败。
func localMediaOpenReason(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return "local_missing"
	}
	return "local_open_failed"
}

// localMediaContentType 按已核验容器返回固定 Content-Type，不嗅探文件内容。
func localMediaContentType(container string) string {
	switch strings.ToLower(container) {
	case "mkv":
		return "video/x-matroska"
	case "mp4", "m4v":
		return "video/mp4"
	case "ts":
		return "video/mp2t"
	case "webm":
		return "video/webm"
	case "mov":
		return "video/quicktime"
	case "avi":
		return "video/x-msvideo"
	default:
		return "application/octet-stream"
	}
}
