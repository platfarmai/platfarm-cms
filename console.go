package main

import (
	"embed"
	"io/fs"

	"github.com/gin-gonic/gin"
	"github.com/platfarmai/sdk/go/pfinertia"
	"github.com/platfarmai/sdk/go/pform"
	"gorm.io/gorm"
)

// web/dist is produced by the Vite build stage and embedded into the Go binary.
// Served behind the gateway at /api/cms/console (see plugin.yaml admin_ui).
//
//go:embed all:web/dist
var distFS embed.FS

func (s *server) newInertiaEngine() *pfinertia.Engine {
	subFS, err := fs.Sub(distFS, "web/dist")
	if err != nil {
		panic(err)
	}
	engine := pfinertia.New(pfinertia.Config{
		RootTitle: "多租户内容编审与发布工作台 · svc-cms",
		BasePath:  consolePrefix,
		DistFS:    subFS,
		EntryName: "src/main.js",
		HeadHTML:  pfinertia.DefaultPFUIHead,
	})

	engine.ShareFunc(func(c *gin.Context) map[string]any {
		claims, authErr := identity(c)
		if authErr != nil || claims == nil {
			return map[string]any{
				"auth": map[string]any{
					"authenticated": false,
				},
			}
		}
		tenantID := resolveTenantID(c, claims)
		cmsRole, _ := s.ensureMember(requestContextWithTrace(c), tenantID, claims)
		return map[string]any{
			"auth": map[string]any{
				"authenticated": true,
				"userId":        claims.UserId,
				"username":      actorName(claims),
				"platformRole":  claims.Role,
				"cmsRole":       cmsRole,
				"tenantId":      tenantID,
			},
		}
	})

	return engine
}

func (s *server) mountConsole(r *gin.Engine) {
	s.inertia.MountConsole(r, func(c *gin.Context) {
		claims, authErr := identity(c)
		authenticated := authErr == nil && claims != nil
		var tenantID int
		var cmsRole string
		if authenticated {
			tenantID = resolveTenantID(c, claims)
			cmsRole, _ = s.ensureMember(requestContextWithTrace(c), tenantID, claims)
		}

		s.inertia.Render(c, "Console/Index", pfinertia.Props{
			"contents": pfinertia.LazyOnVisit(func(ctx *gin.Context) (any, error) {
				if !authenticated || cmsRole == "" {
					return []ContentView{}, nil
				}
				tctx := pform.WithTenantID(requestContextWithTrace(ctx), tenantID)
				rows, err := s.contentRepo.All(tctx, func(db *gorm.DB) *gorm.DB {
					if cmsRole == roleAuthor {
						db = db.Where("owner_id = ?", claims.UserId)
					}
					return db.Order("id DESC")
				})
				if err != nil {
					return nil, err
				}
				return toContentViews(rows), nil
			}),
			"members": pfinertia.LazyOnVisit(func(ctx *gin.Context) (any, error) {
				if !authenticated || cmsRole != roleAdmin {
					return []MemberView{}, nil
				}
				tctx := pform.WithTenantID(requestContextWithTrace(ctx), tenantID)
				rows, err := s.memberRepo.All(tctx, func(db *gorm.DB) *gorm.DB {
					return db.Order("user_id ASC")
				})
				if err != nil {
					return nil, err
				}
				out := make([]MemberView, 0, len(rows))
				for _, m := range rows {
					out = append(out, m.toView())
				}
				return out, nil
			}),
			"mcpTools": []map[string]any{
				{
					"name":             "cms.list_contents",
					"route":            "GET /api/cms/contents",
					"scope":            "read",
					"approvalRequired": false,
					"desc":             "查询当前租户 CMS 内容列表（含草稿、待审与已发布文章）",
				},
				{
					"name":             "cms.create_draft",
					"route":            "POST /api/cms/contents",
					"scope":            "write",
					"approvalRequired": false,
					"desc":             "在 CMS 中创建新的文章草稿（默认 draft 状态，安全不直接对外公开）",
				},
				{
					"name":             "cms.publish_content",
					"route":            "POST /api/cms/publish",
					"scope":            "write",
					"approvalRequired": true,
					"desc":             "将待审核文章正式对外发布上线（对外公开操作，触发人工审批闸门）",
				},
			},
		})
	})
}
