package app

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/konghang/ember/backend/internal/common"
	configpkg "github.com/konghang/ember/backend/internal/config"
	dbpkg "github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/handlers"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const integrationDatabaseURLEnv = "EMBER_INTEGRATION_DATABASE_URL"

// integrationHarness 提供 API 进程内集成测试的最小基座：
// - 独立 schema 隔离
// - 启动期 migration / VerifySchema / Bootstrap
// - 真实 router + JWT 鉴权
//
// 约束：只用于仓内集成测试，不触发真实外部链路；未来需要 Emby / MoviePilot /
// Telegram 时，在用例内通过 settings 指向 httptest fake server。
type integrationHarness struct {
	qr          *handlers.P115QRHandler
	submissions *handlers.ResourceSubmissionHandler
	router      *gin.Engine
	database    *gorm.DB
	adminToken  string
	adminUser   models.User
	schemaName  string
}

func newIntegrationHarness(t *testing.T) *integrationHarness {
	return newIntegrationHarnessWithP115Validator(t, p115integration.NewCookieCredentialValidator())
}

// newIntegrationHarnessWithP115Validator keeps external 115 traffic behind a test-owned fake.
func newIntegrationHarnessWithP115Validator(t *testing.T, validator p115integration.CredentialValidator) *integrationHarness {
	t.Helper()

	baseDSN := strings.TrimSpace(os.Getenv(integrationDatabaseURLEnv))
	if baseDSN == "" {
		t.Skipf("未设置 %s，跳过 API 集成测试骨架；请提供指向隔离 PostgreSQL 的连接串", integrationDatabaseURLEnv)
	}

	t.Setenv("EMBER_MIGRATIONS_DIR", integrationMigrationsDir(t))
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("CONFIG_ENCRYPTION_KEY", strings.Repeat("k", 32))
	if err := common.InitJWT(); err != nil {
		t.Fatalf("InitJWT(): %v", err)
	}

	adminDB := openIntegrationDatabase(t, baseDSN, "")
	schemaName := integrationSchemaName(t.Name())
	if err := adminDB.Exec(fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS "%s"`, schemaName)).Error; err != nil {
		t.Fatalf("create schema %s: %v", schemaName, err)
	}

	// 迁移只能解析本用例的对象，防止重复 DROP INDEX 回退命中 public 下的同名索引。
	appDB := openIntegrationDatabase(t, baseDSN, schemaName)
	appSQLDB, err := appDB.DB()
	if err != nil {
		t.Fatalf("appDB.DB(): %v", err)
	}
	appSQLDB.SetMaxOpenConns(4)
	appSQLDB.SetMaxIdleConns(4)

	previousDB := dbpkg.DB
	dbpkg.DB = appDB
	t.Cleanup(func() {
		dbpkg.DB = previousDB

		if sqlDB, err := appDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
		if err := adminDB.Exec(fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schemaName)).Error; err != nil {
			t.Fatalf("drop schema %s: %v", schemaName, err)
		}
		if sqlDB, err := adminDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	if err := dbpkg.Migrate(); err != nil {
		t.Fatalf("Migrate(): %v", err)
	}
	if err := dbpkg.VerifySchema(); err != nil {
		t.Fatalf("VerifySchema(): %v", err)
	}
	dbpkg.Bootstrap()

	adminUser := seedIntegrationAdminUser(t, appDB)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery())
	handlers, err := newAppHandlersWithP115Validator(validator)
	if err != nil {
		t.Fatalf("newAppHandlers(): %v", err)
	}
	handlers.submissions.Service.WithNotifier(nil)
	// 扫码成功路径须由用例显式注入模拟上游，禁止集成测试访问真实登录站点。
	handlers.p115QR.Service = &p115account.QRBinding{}
	t.Cleanup(func() { handlers.closer.Close() })
	registerRoutes(router, handlers)

	return &integrationHarness{
		qr:          handlers.p115QR,
		submissions: handlers.submissions,
		router:      router,
		database:    appDB,
		adminToken:  integrationAdminToken(t, adminUser),
		adminUser:   adminUser,
		schemaName:  schemaName,
	}
}

func (h *integrationHarness) performAdminRequest(method, target string, body []byte) *httptest.ResponseRecorder {
	return h.performAuthenticatedRequest(method, target, body, h.adminToken)
}

func (h *integrationHarness) performAuthenticatedRequest(method, target string, body []byte, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	h.router.ServeHTTP(recorder, req)
	return recorder
}

func (h *integrationHarness) performUserRequest(t *testing.T, user models.User, method, target string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	return h.performAuthenticatedRequest(method, target, body, integrationAdminToken(t, user))
}

func (h *integrationHarness) setSetting(t *testing.T, key, value string) {
	t.Helper()
	record := models.Setting{
		Key:   strings.TrimSpace(key),
		Value: value,
	}
	if err := h.database.Save(&record).Error; err != nil {
		t.Fatalf("set setting %s: %v", key, err)
	}
	configpkg.InvalidateCachedSetting(record.Key)
}

func (h *integrationHarness) seedUser(t *testing.T, user models.User) models.User {
	t.Helper()

	if strings.TrimSpace(user.Role) == "" {
		user.Role = "user"
	}
	if !user.IsActive {
		user.IsActive = true
	}
	if strings.TrimSpace(user.Password) == "" {
		if err := user.SetPassword("integration-secret"); err != nil {
			t.Fatalf("SetPassword(): %v", err)
		}
	}
	if user.Role == "user" {
		if user.PlanGroup == nil {
			var group models.PlanGroup
			if err := h.database.Where("is_default = ?", true).First(&group).Error; err != nil {
				t.Fatal(err)
			}
			user.PlanGroup = &group.Key
		}
		user.ResourceAccessGranted = user.ExpiresAt == nil || user.ExpiresAt.After(time.Now())
	}
	if err := h.database.Create(&user).Error; err != nil {
		t.Fatalf("create user %s: %v", user.Username, err)
	}
	if user.Role == "user" {
		validity := "duration"
		if user.ExpiresAt == nil {
			validity = "permanent"
		}
		if err := h.database.Create(&models.UserEntitlement{UserID: user.ID, PlanGroup: *user.PlanGroup, ValidityType: validity, ExpiresAt: user.ExpiresAt}).Error; err != nil {
			t.Fatal(err)
		}
	}

	return user
}

func (h *integrationHarness) seedPlanGroup(t *testing.T, group models.PlanGroup) models.PlanGroup {
	t.Helper()

	if strings.TrimSpace(group.Key) == "" {
		t.Fatal("plan group key is required")
	}
	if strings.TrimSpace(group.Name) == "" {
		group.Name = group.Key
	}
	if group.MediaLibraryTemplateVersion == 0 {
		group.MediaLibraryTemplateVersion = 1
	}
	if err := h.database.Create(&group).Error; err != nil {
		t.Fatalf("create plan group %s: %v", group.Key, err)
	}
	return group
}

func (h *integrationHarness) seedPlanGroupTemplate(t *testing.T, template models.PlanGroupEmbyPolicyTemplate) {
	t.Helper()

	if strings.TrimSpace(template.PlanGroupKey) == "" {
		t.Fatal("plan group template key is required")
	}
	if err := h.database.Create(&template).Error; err != nil {
		t.Fatalf("create plan group template %s: %v", template.PlanGroupKey, err)
	}
}

func (h *integrationHarness) seedPlanGroupLibraries(t *testing.T, libraries ...models.PlanGroupMediaLibrary) {
	t.Helper()

	for _, library := range libraries {
		if strings.TrimSpace(library.PlanGroupKey) == "" || strings.TrimSpace(library.LibraryID) == "" {
			t.Fatalf("plan group library requires planGroupKey and libraryID: %+v", library)
		}
		if err := h.database.Create(&library).Error; err != nil {
			t.Fatalf("create plan group library %s/%s: %v", library.PlanGroupKey, library.LibraryID, err)
		}
	}
}

func openIntegrationDatabase(t *testing.T, dsn string, searchPath string) *gorm.DB {
	t.Helper()

	dialector := integrationDatabaseDialector(t, dsn, searchPath)
	database, err := gorm.Open(dialector, &gorm.Config{
		DisableAutomaticPing: true,
		NowFunc: func() time.Time {
			return time.Now().UTC()
		},
	})
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	return database
}

func integrationDatabaseDialector(t *testing.T, dsn string, searchPath string) gorm.Dialector {
	t.Helper()

	if strings.TrimSpace(searchPath) == "" {
		return postgres.Open(dsn)
	}

	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse integration database dsn with pgx: %v", err)
	}
	cfg.RuntimeParams["search_path"] = searchPath
	return postgres.New(postgres.Config{
		Conn: stdlib.OpenDB(*cfg),
	})
}

func seedIntegrationAdminUser(t *testing.T, database *gorm.DB) models.User {
	t.Helper()

	admin := models.User{
		Username: "itest_admin",
		Role:     "admin",
		Email:    "itest-admin@example.com",
		IsActive: true,
	}
	if err := admin.SetPassword("integration-secret"); err != nil {
		t.Fatalf("SetPassword(): %v", err)
	}
	if err := database.Create(&admin).Error; err != nil {
		t.Fatalf("create admin user: %v", err)
	}
	return admin
}

func integrationAdminToken(t *testing.T, admin models.User) string {
	t.Helper()

	token, err := common.GenerateToken(
		admin.ID,
		admin.Username,
		admin.Role,
		common.ComputePasswordSignature(admin.Password),
		3600,
	)
	if err != nil {
		t.Fatalf("GenerateToken(): %v", err)
	}
	return token
}

func integrationMigrationsDir(t *testing.T) string {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed")
	}
	dir := filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "infrastructure", "database")
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("resolve migrations dir: %v", err)
	}
	return abs
}

func integrationSchemaName(testName string) string {
	sanitized := strings.ToLower(testName)
	replacer := strings.NewReplacer("/", "_", " ", "_", "-", "_", ".", "_")
	sanitized = replacer.Replace(sanitized)
	if len(sanitized) > 16 {
		sanitized = sanitized[:16]
	}
	return fmt.Sprintf("itest_%d_%s", time.Now().UnixNano(), sanitized)
}
