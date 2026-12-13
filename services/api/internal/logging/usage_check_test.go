package logging

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const loggingImportPath = "github.com/konghang/ember/backend/internal/logging"

// contextFreeLogExempt 是长期不迁移的目录：日志包自身，以及保持原有日志格式的 Playback Gateway。
var contextFreeLogExempt = map[string]bool{
	"internal/logging":         true,
	"internal/playbackgateway": true,
}

// contextFreeLogPending 是尚未迁移到上下文日志接口的目录（相对 services/api）。
// 目录迁移完成后必须从这里删除；不在名单内的目录不允许出现无上下文日志调用。
var contextFreeLogPending = map[string]bool{
	"internal/app":                     true,
	"internal/async":                   true,
	"internal/config":                  true,
	"internal/db":                      true,
	"internal/entrypoint":              true,
	"internal/handlers":                true,
	"internal/integrations/emby":       true,
	"internal/integrations/moviepilot": true,
	"internal/integrations/p115":       true,
	"internal/middleware":              true,
	"internal/services/account":        true,
	"internal/services/auth":           true,
	"internal/services/device":         true,
	"internal/services/directplay":     true,
	"internal/services/email":          true,
	"internal/services/embytoken":      true,
	"internal/services/entitlement":    true,
	"internal/services/media":          true,
	"internal/services/mediagap":       true,
	"internal/services/nowplaying":     true,
	"internal/services/p115account":    true,
	"internal/services/p115alert":      true,
	"internal/services/p115ops":        true,
	"internal/services/payment":        true,
	"internal/services/playback":       true,
	"internal/services/policy":         true,
	"internal/services/redemption":     true,
	"internal/services/subscription":   true,
	"internal/services/system":         true,
	"internal/services/telegram":       true,
	"internal/services/tvcalendar":     true,
	"internal/services/user":           true,
}

// TestContextFreeLogCallsOnlyInPendingDirectories 防止已迁移的目录重新出现不带上下文的日志调用，
// 并要求迁移完成的目录及时移出待迁移名单。
// 检查只识别对 log / logging 包的直接调用，包装函数、点导入和 log.Default() 不在覆盖范围内。
func TestContextFreeLogCallsOnlyInPendingDirectories(t *testing.T) {
	apiRoot := filepath.Join("..", "..")
	found := map[string][]string{}
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(apiRoot, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			relative, err := filepath.Rel(apiRoot, path)
			if err != nil {
				return err
			}
			directory := filepath.ToSlash(filepath.Dir(relative))
			for _, position := range contextFreeLogCalls(t, path) {
				found[directory] = append(found[directory], filepath.ToSlash(relative)+":"+position)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}

	var violations, stale []string
	for directory, positions := range found {
		if !contextFreeLogExempt[directory] && !contextFreeLogPending[directory] {
			violations = append(violations, positions...)
		}
	}
	for directory := range contextFreeLogPending {
		if len(found[directory]) == 0 {
			stale = append(stale, directory)
		}
	}
	sort.Strings(violations)
	sort.Strings(stale)
	if len(violations) > 0 {
		t.Errorf("以下位置使用了不带上下文的日志调用，请改用 logging.InfoCtx / DebugCtx：\n%s", strings.Join(violations, "\n"))
	}
	if len(stale) > 0 {
		t.Errorf("以下目录已没有无上下文日志调用，请从 contextFreeLogPending 删除：\n%s", strings.Join(stale, "\n"))
	}
}

// contextFreeLogCalls 返回文件中 log.Print / Printf / Println 与 logging.Infof / Debugf 调用的行号。
func contextFreeLogCalls(t *testing.T, path string) []string {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	banned := map[string]map[string]bool{}
	for _, spec := range file.Imports {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		var name string
		var functions map[string]bool
		switch importPath {
		case "log":
			name, functions = "log", map[string]bool{"Print": true, "Printf": true, "Println": true}
		case loggingImportPath:
			name, functions = "logging", map[string]bool{"Infof": true, "Debugf": true}
		default:
			continue
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		banned[name] = functions
	}
	if len(banned) == 0 {
		return nil
	}
	var positions []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		receiver, ok := selector.X.(*ast.Ident)
		if ok && banned[receiver.Name][selector.Sel.Name] {
			positions = append(positions, strconv.Itoa(fileSet.Position(call.Pos()).Line))
		}
		return true
	})
	return positions
}
