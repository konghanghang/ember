package playbackgateway

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

const fixtureLocalMediaPrefix = "/mnt/cloud/archive"

// TestLoadLocalMediaConfigRequiresBothValidPaths 锁定本地源配置的关闭、启用和拒绝启动三种结果。
func TestLoadLocalMediaConfigRequiresBothValidPaths(t *testing.T) {
	cases := []struct {
		name    string
		prefix  string
		root    string
		enabled bool
		wantErr bool
	}{
		{name: "disabled", enabled: false},
		{name: "enabled", prefix: "/mnt/cloud/archive", root: "/media/local", enabled: true},
		{name: "prefix only", prefix: "/mnt/cloud/archive", wantErr: true},
		{name: "root only", root: "/media/local", wantErr: true},
		{name: "relative prefix", prefix: "mnt/cloud", root: "/media/local", wantErr: true},
		{name: "filesystem root prefix", prefix: "/", root: "/media/local", wantErr: true},
		{name: "filesystem root", prefix: "/mnt/cloud", root: "/", wantErr: true},
		{name: "unclean prefix", prefix: "/mnt/cloud/../archive", root: "/media/local", wantErr: true},
		{name: "trailing slash", prefix: "/mnt/cloud/", root: "/media/local", wantErr: true},
		{name: "backslash", prefix: `/mnt\cloud`, root: "/media/local", wantErr: true},
		{name: "control character", prefix: "/mnt/cloud", root: "/media/\nlocal", wantErr: true},
		{name: "surrounding space", prefix: " /mnt/cloud", root: "/media/local", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{
				localMediaPrefixEnv: tc.prefix,
				localMediaRootEnv:   tc.root,
			}
			config, err := loadLocalMediaConfig(func(key string) string { return env[key] })
			if tc.wantErr {
				if !errors.Is(err, ErrRuntimeLocalMediaConfigInvalid) || !errors.Is(err, ErrRuntimeConfig) {
					t.Fatalf("err = %v, want local media config error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if config.enabled() != tc.enabled || (tc.enabled && (config.prefix != tc.prefix || config.root != tc.root)) {
				t.Fatalf("config = %+v", config)
			}
		})
	}
}

// TestOpenLocalMediaSourceRejectsNonDirectoryRoot 确认根目录不可用时启动失败而不是静默关闭。
func TestOpenLocalMediaSourceRejectsNonDirectoryRoot(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	writeLocalFixture(t, file, "x")
	for _, root := range []string{file, filepath.Join(dir, "missing")} {
		if _, err := openLocalMediaSource(localMediaConfig{prefix: fixtureLocalMediaPrefix, root: root}); !errors.Is(err, ErrRuntimeLocalMediaRootUnavailable) {
			t.Fatalf("root %q err = %v", root, err)
		}
	}
	source, err := openLocalMediaSource(localMediaConfig{})
	if err != nil || source != nil {
		t.Fatalf("disabled source = %v, %v", source, err)
	}
}

// TestLocalMediaSourceOpenSafety 覆盖前缀边界、路径注入、越界符号链接和非普通文件。
func TestLocalMediaSourceOpenSafety(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "Movies"), filepath.Join(root, "Shows", "Season 1"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeLocalFixture(t, filepath.Join(root, "Movies", "film.mkv"), "film-bytes")
	writeLocalFixture(t, filepath.Join(root, "Shows", "Season 1", "ep.mkv"), "episode")
	writeLocalFixture(t, filepath.Join(outside, "secret.mkv"), "outside-secret")
	mustSymlink(t, "film.mkv", filepath.Join(root, "Movies", "inner-link.mkv"))
	mustSymlink(t, "../../outside/secret.mkv", filepath.Join(root, "Movies", "escape-file.mkv"))
	mustSymlink(t, filepath.Join(outside, "secret.mkv"), filepath.Join(root, "Movies", "absolute-link.mkv"))
	mustSymlink(t, "../outside", filepath.Join(root, "escape-dir"))
	writeLocalFixture(t, filepath.Join(outside, "dir-secret.mkv"), "dir-secret")
	if err := syscall.Mkfifo(filepath.Join(root, "Movies", "pipe.mkv"), 0o644); err != nil {
		t.Fatal(err)
	}

	source := newTestLocalMediaSource(t, root)
	cases := []struct {
		name   string
		path   string
		reason string
		body   string
	}{
		{name: "movie", path: fixtureLocalMediaPrefix + "/Movies/film.mkv", body: "film-bytes"},
		{name: "nested episode", path: fixtureLocalMediaPrefix + "/Shows/Season 1/ep.mkv", body: "episode"},
		{name: "relative link inside root", path: fixtureLocalMediaPrefix + "/Movies/inner-link.mkv", body: "film-bytes"},
		{name: "other prefix", path: "/mnt/other/Movies/film.mkv", reason: "local_not_mapped"},
		{name: "string prefix only", path: fixtureLocalMediaPrefix + "2/Movies/film.mkv", reason: "local_not_mapped"},
		{name: "prefix itself", path: fixtureLocalMediaPrefix, reason: "local_not_mapped"},
		{name: "relative path", path: "Movies/film.mkv", reason: "local_path_invalid"},
		{name: "dot dot", path: fixtureLocalMediaPrefix + "/../archive/Movies/film.mkv", reason: "local_path_invalid"},
		{name: "double slash", path: fixtureLocalMediaPrefix + "//Movies/film.mkv", reason: "local_path_invalid"},
		{name: "backslash", path: fixtureLocalMediaPrefix + `/Movies\film.mkv`, reason: "local_path_invalid"},
		{name: "control character", path: fixtureLocalMediaPrefix + "/Movies/film\x00.mkv", reason: "local_path_invalid"},
		{name: "missing", path: fixtureLocalMediaPrefix + "/Movies/missing.mkv", reason: "local_missing"},
		{name: "directory", path: fixtureLocalMediaPrefix + "/Movies", reason: "local_not_regular"},
		{name: "fifo", path: fixtureLocalMediaPrefix + "/Movies/pipe.mkv", reason: "local_not_regular"},
		{name: "relative escape file", path: fixtureLocalMediaPrefix + "/Movies/escape-file.mkv", reason: "local_open_failed"},
		{name: "absolute link", path: fixtureLocalMediaPrefix + "/Movies/absolute-link.mkv", reason: "local_open_failed"},
		{name: "escape directory", path: fixtureLocalMediaPrefix + "/escape-dir/dir-secret.mkv", reason: "local_open_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, info, reason := source.open(tc.path, 0)
			if tc.reason != "" {
				if file != nil || reason != tc.reason {
					closeLocalFixture(file)
					t.Fatalf("open(%q) = file %v reason %q, want %q", tc.path, file != nil, reason, tc.reason)
				}
				return
			}
			defer closeLocalFixture(file)
			if file == nil || reason != "" || info.Size() != int64(len(tc.body)) {
				t.Fatalf("open(%q) = file %v reason %q", tc.path, file != nil, reason)
			}
			content := make([]byte, len(tc.body))
			if _, err := file.ReadAt(content, 0); err != nil || string(content) != tc.body {
				t.Fatalf("content = %q, %v", content, err)
			}
		})
	}
}

// TestLocalMediaSourceOpenChecksKnownSize 确认已知 Size 必须一致，未知 Size 仍允许命中。
func TestLocalMediaSourceOpenChecksKnownSize(t *testing.T) {
	root := t.TempDir()
	writeLocalFixture(t, filepath.Join(root, "film.mkv"), "0123456789")
	source := newTestLocalMediaSource(t, root)
	for _, tc := range []struct {
		size   int64
		reason string
	}{
		{size: 10},
		{size: 0},
		{size: -1},
		{size: 11, reason: "local_size_mismatch"},
	} {
		file, _, reason := source.open(fixtureLocalMediaPrefix+"/film.mkv", tc.size)
		closeLocalFixture(file)
		if reason != tc.reason || (tc.reason == "") != (file != nil) {
			t.Fatalf("size %d: file %v reason %q, want %q", tc.size, file != nil, reason, tc.reason)
		}
	}
}

// TestNilLocalMediaSourceIsDisabled 确认未配置时组件不访问任何文件。
func TestNilLocalMediaSourceIsDisabled(t *testing.T) {
	var source *localMediaSource
	if file, _, reason := source.open(fixtureLocalMediaPrefix+"/film.mkv", 0); file != nil || reason != "local_disabled" {
		t.Fatalf("disabled open = %v %q", file != nil, reason)
	}
	if source.enabled() {
		t.Fatal("nil source reports enabled")
	}
	if err := source.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
}

// TestLocalMediaContentType 确认 Content-Type 只按已核验容器映射，不嗅探文件内容。
func TestLocalMediaContentType(t *testing.T) {
	for container, want := range map[string]string{
		"mkv": "video/x-matroska", "MP4": "video/mp4", "m4v": "video/mp4", "ts": "video/mp2t",
		"webm": "video/webm", "mov": "video/quicktime", "avi": "video/x-msvideo",
		"": "application/octet-stream", "unknown": "application/octet-stream",
	} {
		if got := localMediaContentType(container); got != want {
			t.Fatalf("container %q = %q, want %q", container, got, want)
		}
	}
}

func newTestLocalMediaSource(t *testing.T, root string) *localMediaSource {
	t.Helper()
	source, err := openLocalMediaSource(localMediaConfig{prefix: fixtureLocalMediaPrefix, root: root})
	if err != nil || source == nil {
		t.Fatalf("openLocalMediaSource() = %v, %v", source, err)
	}
	t.Cleanup(func() { _ = source.Close() })
	return source
}

func writeLocalFixture(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func closeLocalFixture(file *os.File) {
	if file != nil {
		_ = file.Close()
	}
}
