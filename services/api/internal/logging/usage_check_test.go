package logging

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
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

// 进程初始化、停机与迁移日志没有请求上下文。注册时传入的任务闭包仍须检查。
var lifecycleLogs = map[string]string{
	"internal/app/cron.go":                          "initCronJobs registerWatchRetentionCron",
	"internal/app/p115_cleanup_cron.go":             "registerP115CleanupCron",
	"internal/app/server.go":                        "Start",
	"internal/app/http_server.go":                   "serveAPI waitForCron",
	"internal/app/process.go":                       "runProcess apiProcessFailure",
	"internal/app/trusted_proxies.go":               "configureTrustedProxies",
	"internal/db/db.go":                             "InitDB VerifySchema seedDefaultAdmin seedDefaultSettings seedDefaultPlanGroups seedDefaultPlanGroupEmbyPolicyTemplates",
	"internal/db/migrate.go":                        "logf",
	"internal/integrations/p115/account_limiter.go": "logOversizedDataPlaneOverride",
	"internal/entrypoint/entrypoint.go":             "logEnvironmentResult",
}

// TestContextFreeLogCalls 禁止业务代码直接使用无上下文日志。
func TestContextFreeLogCalls(t *testing.T) {
	apiRoot := filepath.Join("..", "..")
	var violations []string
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
			if contextFreeLogExempt[directory] {
				return nil
			}
			for _, position := range contextFreeLogCalls(t, path, strings.Fields(lifecycleLogs[filepath.ToSlash(relative)])) {
				violations = append(violations, filepath.ToSlash(relative)+":"+position)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}

	sort.Strings(violations)
	if len(violations) > 0 {
		t.Errorf("以下位置使用了无上下文日志或 context.TODO()，请传递业务上下文：\n%s", strings.Join(violations, "\n"))
	}
}

// contextFreeLogCalls 返回文件中 context.TODO、log.Print / Printf / Println 与 logging.Infof / Debugf 调用的行号。
func contextFreeLogCalls(t *testing.T, path string, exempt []string) []string {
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
		case "context":
			name, functions = "context", map[string]bool{"TODO": true}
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
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		receiver, ok := selector.X.(*ast.Ident)
		if ok && banned[receiver.Name][selector.Sel.Name] && !isLifecycleCall(stack, exempt) {
			positions = append(positions, strconv.Itoa(fileSet.Position(call.Pos()).Line))
		}
		return true
	})
	return positions
}

func isLifecycleCall(stack []ast.Node, exempt []string) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		switch fn := stack[i].(type) {
		case *ast.FuncLit:
			// 进程退出时执行的 defer 仍属于当前生命周期。
			if i >= 2 {
				if _, ok := stack[i-2].(*ast.DeferStmt); ok {
					continue
				}
			}
			return false
		case *ast.FuncDecl:
			return slices.Contains(exempt, fn.Name.Name)
		}
	}
	return false
}
