package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/platfarmai/sdk/go/pfauth"
	"github.com/platfarmai/sdk/go/pform"
	"gorm.io/gorm"
)

// CMS roles (vocabulary declared in plugin.yaml — specs/003 + 004).
const (
	roleAdmin  = "admin"
	roleEditor = "editor"
	roleAuthor = "author"
)

// CMSMember persists tenant-isolated editorial role assignments.
type CMSMember struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	TenantID  int       `gorm:"column:tenant_id;not null;default:0" json:"tenantId"`
	UserID    int       `gorm:"column:user_id;not null" json:"userId"`
	Username  string    `gorm:"column:username;not null" json:"username"`
	Role      string    `gorm:"column:role;not null" json:"role"`
	CreatedAt time.Time `gorm:"column:created_at;autoCreateTime" json:"-"`
}

func (CMSMember) TableName() string {
	return pform.TableName("cms_members")
}

type MemberView struct {
	ID        int64  `json:"id"`
	TenantID  int    `json:"tenantId"`
	UserID    int    `json:"userId"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	CreatedAt string `json:"createdAt"`
}

func (m CMSMember) toView() MemberView {
	return MemberView{
		ID:        m.ID,
		TenantID:  m.TenantID,
		UserID:    m.UserID,
		Username:  m.Username,
		Role:      m.Role,
		CreatedAt: m.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func isValidCMSRole(role string) bool {
	return role == roleAdmin || role == roleEditor || role == roleAuthor
}

// getRole returns the CMS role for a user strictly within tenantID.
func (s *server) getRole(ctx context.Context, tenantID, userID int) (string, error) {
	tctx := pform.WithTenantID(ctx, tenantID)
	rec, err := s.memberRepo.FirstWhere(tctx, "user_id = ?", userID)
	if err != nil {
		if pform.IsNotFound(err) {
			return "", nil
		}
		return "", err
	}
	return rec.Role, nil
}

// ensureMember resolves the caller's CMS role within tenantID:
//   - Non-OBO service tokens map valid scopes (svc-cms:write / svc-cms:read) to editor/admin without polluting cms_members.
//   - Platform admins (claims.Role == "admin") are bootstrapped as CMS admin in their own tenant on first visit.
func (s *server) ensureMember(ctx context.Context, tenantID int, claims *pfauth.Claims) (string, error) {
	if claims == nil {
		return "", nil
	}
	if claims.TokenType == "service" {
		if claims.Role == "admin" || serviceHasScope(claims, "admin") {
			return roleAdmin, nil
		}
		if serviceHasScope(claims, "write") || serviceHasScope(claims, "read") {
			return roleEditor, nil
		}
		return "", nil
	}

	role, err := s.getRole(ctx, tenantID, claims.UserId)
	if err != nil {
		return "", err
	}
	if role != "" {
		return role, nil
	}
	if claims.Role != "admin" {
		return "", nil
	}

	tctx := pform.WithTenantID(ctx, tenantID)
	rec := &CMSMember{
		TenantID: tenantID,
		UserID:   claims.UserId,
		Username: actorName(claims),
		Role:     roleAdmin,
	}
	if cErr := s.memberRepo.Create(tctx, rec); cErr != nil {
		// Handle concurrent bootstrap race idempotently.
		if existing, rErr := s.getRole(ctx, tenantID, claims.UserId); rErr == nil && existing != "" {
			return existing, nil
		}
		return "", cErr
	}
	return roleAdmin, nil
}

func (s *server) requireCMSRole(allowed ...string) gin.HandlerFunc {
	set := make(map[string]bool, len(allowed))
	for _, r := range allowed {
		set[r] = true
	}
	return func(c *gin.Context) {
		claims := claimsOf(c)
		tenantID := tenantIDOf(c)

		if claims.TokenType == "service" {
			method := c.Request.Method
			if method == http.MethodGet || method == http.MethodHead {
				if !serviceHasScope(claims, "read") {
					c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "service token missing svc-cms:read scope"})
					return
				}
			} else {
				if !serviceHasScope(claims, "write") {
					c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "service token missing svc-cms:write scope"})
					return
				}
			}
		}

		role, err := s.ensureMember(requestContextWithTrace(c), tenantID, claims)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if role == "" || !set[role] {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "insufficient CMS role", "role": role})
			return
		}
		c.Set("cmsRole", role)
		c.Next()
	}
}

func (s *server) handleListMembers(c *gin.Context) {
	rows, err := s.memberRepo.All(s.tenantContext(c), func(db *gorm.DB) *gorm.DB {
		return db.Order("user_id ASC")
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	out := make([]MemberView, 0, len(rows))
	for _, m := range rows {
		out = append(out, m.toView())
	}
	c.JSON(http.StatusOK, out)
}

func (s *server) handleInviteMember(c *gin.Context) {
	var in struct {
		UserID   int    `json:"userId"`
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.UserID <= 0 || strings.TrimSpace(in.Username) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId, username, role required"})
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	in.Role = strings.ToLower(strings.TrimSpace(in.Role))
	if !isValidCMSRole(in.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "role must be admin|editor|author"})
		return
	}

	tctx := s.tenantContext(c)
	tenantID := tenantIDOf(c)
	existing, err := s.memberRepo.FirstWhere(tctx, "user_id = ?", in.UserID)
	if err != nil && !pform.IsNotFound(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if existing != nil {
		if uErr := s.memberRepo.Updates(tctx, existing.ID, map[string]any{
			"username": in.Username,
			"role":     in.Role,
		}); uErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": uErr.Error()})
			return
		}
	} else {
		rec := &CMSMember{
			TenantID: tenantID,
			UserID:   in.UserID,
			Username: in.Username,
			Role:     in.Role,
		}
		if cErr := s.memberRepo.Create(tctx, rec); cErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": cErr.Error()})
			return
		}
	}

	claims := claimsOf(c)
	s.emitAudit(c, tenantID, actorName(claims), "cms.member.upserted", fmt.Sprintf("user:%d", in.UserID), fmt.Sprintf("username=%s role=%s", in.Username, in.Role))
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *server) handleDeleteMember(c *gin.Context) {
	targetUserID, err := strconv.Atoi(strings.TrimSpace(c.Param("userId")))
	if err != nil || targetUserID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "valid userId required"})
		return
	}

	tctx := s.tenantContext(c)
	tenantID := tenantIDOf(c)
	existing, fErr := s.memberRepo.FirstWhere(tctx, "user_id = ?", targetUserID)
	if fErr != nil {
		if pform.IsNotFound(fErr) {
			c.JSON(http.StatusNotFound, gin.H{"error": "member not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": fErr.Error()})
		return
	}
	if dErr := s.memberRepo.Delete(tctx, existing.ID); dErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": dErr.Error()})
		return
	}

	claims := claimsOf(c)
	s.emitAudit(c, tenantID, actorName(claims), "cms.member.deleted", fmt.Sprintf("user:%d", targetUserID), existing.Username)
	c.JSON(http.StatusOK, gin.H{"ok": true, "userId": targetUserID})
}

func (s *server) handleMe(c *gin.Context) {
	claims := claimsOf(c)
	tenantID := tenantIDOf(c)
	role, err := s.ensureMember(requestContextWithTrace(c), tenantID, claims)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"service":      "svc-cms",
		"userId":       claims.UserId,
		"username":     actorName(claims),
		"platformRole": claims.Role,
		"cmsRole":      role,
		"tenantId":     tenantID,
	})
}
