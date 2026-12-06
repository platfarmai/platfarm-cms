// svc-cms — PlatFarm multi-tenant content management & editorial workflow plugin (v0.2.0).
// Editorial roles (admin / editor / author) live here (L3); platform auth supplies RS256 identity & tenantId.
package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/platfarmai/sdk/go/pfauth"
	"github.com/platfarmai/sdk/go/pfclient"
	"github.com/platfarmai/sdk/go/pfinertia"
	"github.com/platfarmai/sdk/go/pform"
	"gorm.io/gorm"
)

const (
	mount         = "/api/cms"
	consolePrefix = mount + "/console"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var draining atomic.Bool

type server struct {
	db          *gorm.DB
	memberRepo  *pform.TenantRepo[CMSMember]
	contentRepo *pform.TenantRepo[CMSContent]
	pfc         *pfclient.Client
	hasUpstream bool
	inertia     *pfinertia.Engine
}

func main() {
	if strings.TrimSpace(os.Getenv("PF_ACCEPT_SERVICE_TOKENS")) == "" {
		_ = os.Setenv("PF_ACCEPT_SERVICE_TOKENS", "*")
	}
	pfauth.Load()

	dsn := pform.MustEnvDSN("CMS_DATABASE_URL")
	db := openDBWithRetry(dsn)
	if err := initCMSDB(db); err != nil {
		log.Fatalf("init cms db: %v", err)
	}

	pfc := pfclient.FromEnv()

	gin.SetMode(gin.ReleaseMode)
	srv := &http.Server{Addr: ":8080", Handler: newRouter(db, pfc)}
	go func() {
		log.Println("svc-cms listening on :8080")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	draining.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func openDBWithRetry(dsn string) *gorm.DB {
	var lastErr error
	for i := 0; i < 20; i++ {
		db, err := pform.Open(dsn)
		if err == nil {
			return db
		}
		lastErr = err
		log.Printf("waiting for database (%d/20): %v", i+1, err)
		time.Sleep(1500 * time.Millisecond)
	}
	log.Fatalf("database unreachable: %v", lastErr)
	return nil
}

func initCMSDB(db *gorm.DB) error {
	if err := upgradeLegacyPostgresSchema(db); err != nil {
		return err
	}
	return pform.MigrateSQL(db, migrationsFS, "migrations")
}

// upgradeLegacyPostgresSchema safely upgrades pre-v0.2.0 PostgreSQL tables that lacked
// tenant_id / id / slug / category / summary before MigrateSQL creates tenant-scoped indexes.
// On SQLite (:memory: unit tests), this function is a clean no-op.
func upgradeLegacyPostgresSchema(db *gorm.DB) error {
	if db == nil || db.Dialector == nil || db.Dialector.Name() != "postgres" {
		return nil
	}

	contentsTbl := pform.TableName("contents")
	var contentsReg *string
	if err := db.Raw("SELECT to_regclass(?)", contentsTbl).Scan(&contentsReg).Error; err == nil && contentsReg != nil && *contentsReg != "" {
		alterContents := []string{
			fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN IF NOT EXISTS tenant_id INT NOT NULL DEFAULT 0`, contentsTbl),
			fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN IF NOT EXISTS slug TEXT NOT NULL DEFAULT ''`, contentsTbl),
			fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT 'general'`, contentsTbl),
			fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT ''`, contentsTbl),
		}
		for _, stmt := range alterContents {
			if err := db.Exec(stmt).Error; err != nil {
				return fmt.Errorf("upgrade legacy contents schema: %w", err)
			}
		}
	}

	membersTbl := pform.TableName("cms_members")
	var membersReg *string
	if err := db.Raw("SELECT to_regclass(?)", membersTbl).Scan(&membersReg).Error; err == nil && membersReg != nil && *membersReg != "" {
		if err := db.Exec(fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN IF NOT EXISTS tenant_id INT NOT NULL DEFAULT 0`, membersTbl)).Error; err != nil {
			return fmt.Errorf("upgrade legacy cms_members tenant_id: %w", err)
		}
		var hasID int64
		_ = db.Raw(
			`SELECT COUNT(1) FROM information_schema.columns WHERE table_schema = COALESCE(current_schema(), 'public') AND table_name = ? AND column_name = 'id'`,
			membersTbl,
		).Scan(&hasID).Error
		if hasID == 0 {
			_ = db.Exec(fmt.Sprintf(`ALTER TABLE "%s" DROP CONSTRAINT IF EXISTS "%s_pkey"`, membersTbl, membersTbl)).Error
			if err := db.Exec(fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN id BIGSERIAL PRIMARY KEY`, membersTbl)).Error; err != nil {
				return fmt.Errorf("upgrade legacy cms_members id pk: %w", err)
			}
		}
		_ = db.Exec(fmt.Sprintf(`CREATE UNIQUE INDEX IF NOT EXISTS idx_%s_tenant_user_uniq ON "%s" (tenant_id, user_id)`, membersTbl, membersTbl)).Error
	}

	return nil
}

func hasUpstreamEnv() bool {
	return strings.TrimSpace(os.Getenv("GATEWAY_URL")) != "" ||
		strings.TrimSpace(os.Getenv("PF_CLIENT_ID")) != "" ||
		strings.TrimSpace(os.Getenv("PF_SERVICE_TOKEN")) != ""
}

func newRouter(db *gorm.DB, pfc *pfclient.Client) *gin.Engine {
	explicitClient := pfc != nil
	if pfc == nil {
		pfc = pfclient.FromEnv()
	}

	s := &server{
		db:          db,
		memberRepo:  pform.NewTenantRepo[CMSMember](db),
		contentRepo: pform.NewTenantRepo[CMSContent](db),
		pfc:         pfc,
		hasUpstream: explicitClient || hasUpstreamEnv(),
	}
	s.inertia = s.newInertiaEngine()

	r := gin.New()
	r.Use(gin.Recovery())

	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	r.GET("/readyz", func(c *gin.Context) {
		if draining.Load() {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "draining"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	// Admin Console (Inertia.js + Vue 3 + pf-ui, same-origin Cookie SSO)
	s.mountConsole(r)

	// Public: published content only
	r.GET(mount+"/public/contents", s.handlePublicList)
	r.GET(mount+"/public/contents/:id", s.handlePublicGet)

	// Authenticated routes
	auth := r.Group(mount, requireAuth)
	auth.GET("/me", s.handleMe)

	auth.GET("/contents", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleListContents)
	auth.POST("/contents", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleCreateContent)
	auth.GET("/contents/:id", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleGetContent)
	auth.PATCH("/contents/:id", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleUpdateContent)
	auth.DELETE("/contents/:id", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleDeleteContent)
	auth.POST("/contents/:id/:action", s.requireCMSRole(roleAdmin, roleEditor, roleAuthor), s.handleTransition)

	// Governed MCP publish shortcut (cms.publish_content -> POST /api/cms/publish {"id"})
	auth.POST("/publish", s.requireCMSRole(roleAdmin, roleEditor), s.handlePublishShortcut)

	auth.GET("/members", s.requireCMSRole(roleAdmin), s.handleListMembers)
	auth.POST("/members", s.requireCMSRole(roleAdmin), s.handleInviteMember)
	auth.DELETE("/members/:userId", s.requireCMSRole(roleAdmin), s.handleDeleteMember)

	return r
}

func (s *server) emitAudit(c *gin.Context, tenantID int, actor, action, target, detail string) {
	if s.pfc == nil || !s.hasUpstream {
		return
	}
	ctx, cancel := context.WithTimeout(requestContextWithTrace(c), 2*time.Second)
	defer cancel()
	_ = s.pfc.AuditRecord(ctx, pfclient.AuditEvent{
		TenantID:  tenantID,
		Service:   "svc-cms",
		Actor:     actor,
		Action:    action,
		Target:    target,
		Detail:    detail,
		IP:        c.ClientIP(),
		RequestID: strings.TrimSpace(c.GetHeader("X-Request-Id")),
	})
}

func (s *server) emitRealtime(c *gin.Context, tenantID int, event string, data any) {
	if s.pfc == nil || !s.hasUpstream {
		return
	}
	ctx, cancel := context.WithTimeout(requestContextWithTrace(c), 2*time.Second)
	defer cancel()
	_ = s.pfc.RealtimePush(ctx, pfclient.RealtimePushRequest{
		TenantID: tenantID,
		Topic:    "cms",
		Event:    event,
		Data:     data,
	})
}
