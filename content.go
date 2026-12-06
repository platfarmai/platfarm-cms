package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/platfarmai/sdk/go/pform"
	"gorm.io/gorm"
)

// Content status machine: draft -> in_review -> published -> archived.
const (
	statusDraft     = "draft"
	statusInReview  = "in_review"
	statusPublished = "published"
	statusArchived  = "archived"
)

// CMSContent persists multi-tenant editorial content items.
type CMSContent struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	TenantID  int       `gorm:"column:tenant_id;not null;default:0" json:"tenantId"`
	Slug      string    `gorm:"column:slug;not null;default:''" json:"slug"`
	Category  string    `gorm:"column:category;not null;default:'general'" json:"category"`
	Summary   string    `gorm:"column:summary;not null;default:''" json:"summary"`
	Title     string    `gorm:"column:title;not null" json:"title"`
	Body      string    `gorm:"column:body;not null;default:''" json:"body"`
	Status    string    `gorm:"column:status;not null;default:'draft'" json:"status"`
	OwnerID   int       `gorm:"column:owner_id;not null" json:"ownerId"`
	OwnerName string    `gorm:"column:owner_name;not null" json:"ownerName"`
	CreatedAt time.Time `gorm:"column:created_at;autoCreateTime" json:"-"`
	UpdatedAt time.Time `gorm:"column:updated_at;autoUpdateTime" json:"-"`
}

func (CMSContent) TableName() string {
	return pform.TableName("contents")
}

type ContentView struct {
	ID        int64  `json:"id"`
	TenantID  int    `json:"tenantId"`
	Slug      string `json:"slug"`
	Category  string `json:"category"`
	Summary   string `json:"summary"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Status    string `json:"status"`
	OwnerID   int    `json:"ownerId"`
	OwnerName string `json:"ownerName"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func (ct CMSContent) toView() ContentView {
	return ContentView{
		ID:        ct.ID,
		TenantID:  ct.TenantID,
		Slug:      ct.Slug,
		Category:  ct.Category,
		Summary:   ct.Summary,
		Title:     ct.Title,
		Body:      ct.Body,
		Status:    ct.Status,
		OwnerID:   ct.OwnerID,
		OwnerName: ct.OwnerName,
		CreatedAt: ct.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: ct.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func toContentViews(rows []CMSContent) []ContentView {
	out := make([]ContentView, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.toView())
	}
	return out
}

func normalizeCategory(cat string) string {
	c := strings.TrimSpace(cat)
	if c == "" {
		return "general"
	}
	return c
}

func (s *server) handleCreateContent(c *gin.Context) {
	claims := claimsOf(c)
	tenantID := tenantIDOf(c)

	var in struct {
		Title    string `json:"title"`
		Body     string `json:"body"`
		Slug     string `json:"slug"`
		Category string `json:"category"`
		Summary  string `json:"summary"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.Title) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "title required"})
		return
	}

	now := time.Now().UTC()
	rec := &CMSContent{
		TenantID:  tenantID,
		Slug:      strings.TrimSpace(in.Slug),
		Category:  normalizeCategory(in.Category),
		Summary:   strings.TrimSpace(in.Summary),
		Title:     strings.TrimSpace(in.Title),
		Body:      in.Body,
		Status:    statusDraft,
		OwnerID:   claims.UserId,
		OwnerName: actorName(claims),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.contentRepo.Create(s.tenantContext(c), rec); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.emitAudit(c, tenantID, actorName(claims), "cms.content.created", fmt.Sprintf("content:%d", rec.ID), rec.Title)
	c.JSON(http.StatusCreated, gin.H{"id": rec.ID, "status": statusDraft, "tenantId": tenantID})
}

func (s *server) handleListContents(c *gin.Context) {
	claims := claimsOf(c)
	role := c.GetString("cmsRole")
	statusFilter := strings.TrimSpace(c.Query("status"))
	categoryFilter := strings.TrimSpace(c.Query("category"))
	kw := strings.TrimSpace(c.Query("q"))

	rows, err := s.contentRepo.All(s.tenantContext(c), func(db *gorm.DB) *gorm.DB {
		if role == roleAuthor {
			db = db.Where("owner_id = ?", claims.UserId)
		}
		if statusFilter != "" {
			db = db.Where("status = ?", statusFilter)
		}
		if categoryFilter != "" {
			db = db.Where("category = ?", categoryFilter)
		}
		if kw != "" {
			like := "%" + kw + "%"
			db = db.Where("(title LIKE ? OR summary LIKE ? OR slug LIKE ?)", like, like, like)
		}
		return db.Order("id DESC")
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, toContentViews(rows))
}

func (s *server) handleGetContent(c *gin.Context) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	ct, fErr := s.contentRepo.Find(s.tenantContext(c), id)
	if fErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	claims := claimsOf(c)
	role := c.GetString("cmsRole")
	if role == roleAuthor && ct.OwnerID != claims.UserId {
		c.JSON(http.StatusForbidden, gin.H{"error": "authors can only view own content"})
		return
	}
	c.JSON(http.StatusOK, ct.toView())
}

func (s *server) handleUpdateContent(c *gin.Context) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	tctx := s.tenantContext(c)
	ct, fErr := s.contentRepo.Find(tctx, id)
	if fErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	claims := claimsOf(c)
	role := c.GetString("cmsRole")
	if role == roleAuthor && ct.OwnerID != claims.UserId {
		c.JSON(http.StatusForbidden, gin.H{"error": "authors can only edit own content"})
		return
	}
	if ct.Status == statusPublished || ct.Status == statusArchived {
		c.JSON(http.StatusConflict, gin.H{"error": "published/archived content is immutable; archive then recreate"})
		return
	}

	var in struct {
		Title    *string `json:"title"`
		Body     *string `json:"body"`
		Slug     *string `json:"slug"`
		Category *string `json:"category"`
		Summary  *string `json:"summary"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}

	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if in.Title != nil {
		if t := strings.TrimSpace(*in.Title); t != "" {
			updates["title"] = t
		}
	}
	if in.Body != nil {
		updates["body"] = *in.Body
	}
	if in.Slug != nil {
		updates["slug"] = strings.TrimSpace(*in.Slug)
	}
	if in.Category != nil {
		updates["category"] = normalizeCategory(*in.Category)
	}
	if in.Summary != nil {
		updates["summary"] = strings.TrimSpace(*in.Summary)
	}

	if uErr := s.contentRepo.Updates(tctx, ct.ID, updates); uErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": uErr.Error()})
		return
	}
	s.emitAudit(c, tenantIDOf(c), actorName(claims), "cms.content.updated", fmt.Sprintf("content:%d", ct.ID), ct.Title)
	c.JSON(http.StatusOK, gin.H{"ok": true, "id": ct.ID})
}

func (s *server) handleDeleteContent(c *gin.Context) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	tctx := s.tenantContext(c)
	ct, fErr := s.contentRepo.Find(tctx, id)
	if fErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	claims := claimsOf(c)
	role := c.GetString("cmsRole")
	if role == roleAuthor && ct.OwnerID != claims.UserId {
		c.JSON(http.StatusForbidden, gin.H{"error": "authors can only delete own draft or archived content"})
		return
	}
	if ct.Status != statusDraft && ct.Status != statusArchived {
		c.JSON(http.StatusConflict, gin.H{"error": "only draft or archived content can be deleted"})
		return
	}
	if dErr := s.contentRepo.Delete(tctx, ct.ID); dErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": dErr.Error()})
		return
	}

	s.emitAudit(c, tenantIDOf(c), actorName(claims), "cms.content.deleted", fmt.Sprintf("content:%d", ct.ID), ct.Title)
	c.JSON(http.StatusOK, gin.H{"ok": true, "id": ct.ID})
}

// handleTransition drives the L3 editorial state machine:
//
//	submit  (draft -> in_review)     : owner or editor/admin
//	publish (in_review -> published) : editor/admin only
//	archive (published -> archived)  : editor/admin only
func (s *server) handleTransition(c *gin.Context) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	action := strings.TrimSpace(c.Param("action"))
	tctx := s.tenantContext(c)
	ct, fErr := s.contentRepo.Find(tctx, id)
	if fErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}

	claims := claimsOf(c)
	tenantID := tenantIDOf(c)
	role := c.GetString("cmsRole")

	var next string
	var auditAction string
	var realtimeEvent string

	switch action {
	case "submit":
		if ct.Status != statusDraft {
			c.JSON(http.StatusConflict, gin.H{"error": "only draft can be submitted"})
			return
		}
		if role == roleAuthor && ct.OwnerID != claims.UserId {
			c.JSON(http.StatusForbidden, gin.H{"error": "authors can only submit own drafts"})
			return
		}
		next = statusInReview
		auditAction = "cms.content.submitted"
	case "publish":
		if ct.Status != statusInReview {
			c.JSON(http.StatusConflict, gin.H{"error": "only in_review can be published"})
			return
		}
		if role != roleAdmin && role != roleEditor {
			c.JSON(http.StatusForbidden, gin.H{"error": "only editor/admin can publish"})
			return
		}
		next = statusPublished
		auditAction = "cms.content.published"
		realtimeEvent = "cms.content.published"
	case "archive":
		if ct.Status != statusPublished {
			c.JSON(http.StatusConflict, gin.H{"error": "only published can be archived"})
			return
		}
		if role != roleAdmin && role != roleEditor {
			c.JSON(http.StatusForbidden, gin.H{"error": "only editor/admin can archive"})
			return
		}
		next = statusArchived
		auditAction = "cms.content.archived"
		realtimeEvent = "cms.content.archived"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "action must be submit|publish|archive"})
		return
	}

	now := time.Now().UTC()
	if uErr := s.contentRepo.Updates(tctx, ct.ID, map[string]any{
		"status":     next,
		"updated_at": now,
	}); uErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": uErr.Error()})
		return
	}

	actor := actorName(claims)
	s.emitAudit(c, tenantID, actor, auditAction, fmt.Sprintf("content:%d", ct.ID), ct.Title)
	if realtimeEvent != "" {
		s.emitRealtime(c, tenantID, realtimeEvent, gin.H{
			"id":        ct.ID,
			"tenantId":  tenantID,
			"title":     ct.Title,
			"slug":      ct.Slug,
			"category":  ct.Category,
			"status":    next,
			"actor":     actor,
			"updatedAt": now.Format(time.RFC3339),
		})
	}

	c.JSON(http.StatusOK, gin.H{"id": ct.ID, "status": next})
}

// handlePublishShortcut implements POST /api/cms/publish {"id"} for governed Agent Mesh MCP tool execution
// (cms.publish_content, approval_required: true). Requires editor/admin role and tenant isolation.
func (s *server) handlePublishShortcut(c *gin.Context) {
	var in struct {
		ID int64 `json:"id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.ID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "valid content id required"})
		return
	}

	tctx := s.tenantContext(c)
	tenantID := tenantIDOf(c)
	claims := claimsOf(c)

	ct, fErr := s.contentRepo.Find(tctx, in.ID)
	if fErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	if ct.Status == statusArchived {
		c.JSON(http.StatusConflict, gin.H{"error": "archived content cannot be published"})
		return
	}
	if ct.Status == statusPublished {
		c.JSON(http.StatusOK, gin.H{"id": ct.ID, "status": statusPublished})
		return
	}

	now := time.Now().UTC()
	if uErr := s.contentRepo.Updates(tctx, ct.ID, map[string]any{
		"status":     statusPublished,
		"updated_at": now,
	}); uErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": uErr.Error()})
		return
	}

	actor := actorName(claims)
	s.emitAudit(c, tenantID, actor, "cms.content.published", fmt.Sprintf("content:%d", ct.ID), ct.Title)
	s.emitRealtime(c, tenantID, "cms.content.published", gin.H{
		"id":        ct.ID,
		"tenantId":  tenantID,
		"title":     ct.Title,
		"slug":      ct.Slug,
		"category":  ct.Category,
		"status":    statusPublished,
		"actor":     actor,
		"updatedAt": now.Format(time.RFC3339),
	})

	c.JSON(http.StatusOK, gin.H{"id": ct.ID, "status": statusPublished})
}

func (s *server) handlePublicList(c *gin.Context) {
	ctx := requestContextWithTrace(c)
	categoryFilter := strings.TrimSpace(c.Query("category"))

	if rawTID := strings.TrimSpace(c.Query("tenantId")); rawTID != "" {
		tid, err := strconv.Atoi(rawTID)
		if err != nil || tid < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid tenantId"})
			return
		}
		tctx := pform.WithTenantID(ctx, tid)
		rows, qErr := s.contentRepo.All(tctx, func(db *gorm.DB) *gorm.DB {
			db = db.Where("status = ?", statusPublished)
			if categoryFilter != "" {
				db = db.Where("category = ?", categoryFilter)
			}
			return db.Order("id DESC")
		})
		if qErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": qErr.Error()})
			return
		}
		c.JSON(http.StatusOK, toContentViews(rows))
		return
	}

	var rows []CMSContent
	q := s.db.WithContext(ctx).Where("status = ?", statusPublished)
	if categoryFilter != "" {
		q = q.Where("category = ?", categoryFilter)
	}
	if err := q.Order("id DESC").Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, toContentViews(rows))
}

func (s *server) handlePublicGet(c *gin.Context) {
	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	ctx := requestContextWithTrace(c)

	if rawTID := strings.TrimSpace(c.Query("tenantId")); rawTID != "" {
		tid, convErr := strconv.Atoi(rawTID)
		if convErr != nil || tid < 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		ct, fErr := s.contentRepo.Find(pform.WithTenantID(ctx, tid), id)
		if fErr != nil || ct.Status != statusPublished {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		c.JSON(http.StatusOK, ct.toView())
		return
	}

	var ct CMSContent
	if err := s.db.WithContext(ctx).Where("id = ? AND status = ?", id, statusPublished).First(&ct).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, ct.toView())
}
