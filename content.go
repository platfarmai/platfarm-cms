package main

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// Content status machine: draft → in_review → published → archived.
const (
	statusDraft     = "draft"
	statusInReview  = "in_review"
	statusPublished = "published"
	statusArchived  = "archived"
)

type content struct {
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Status    string `json:"status"`
	OwnerID   int    `json:"ownerId"`
	OwnerName string `json:"ownerName"`
	UpdatedAt string `json:"updatedAt"`
}

func (s *server) handleCreateContent(c *gin.Context) {
	claims := claimsOf(c)
	var in struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if c.BindJSON(&in) != nil || in.Title == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "title required"})
		return
	}
	var id int
	err := s.db.QueryRow(c.Request.Context(),
		`INSERT INTO contents (title, body, status, owner_id, owner_name)
		 VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		in.Title, in.Body, statusDraft, claims.UserId, claims.Username).Scan(&id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id, "status": statusDraft})
}

func (s *server) handleListContents(c *gin.Context) {
	claims := claimsOf(c)
	role, _ := c.Get("cmsRole")
	roleStr := role.(string)

	q := `SELECT id, title, body, status, owner_id, owner_name, updated_at FROM contents`
	args := []any{}
	// authors only see their own; editors/admins see all
	if roleStr == roleAuthor {
		q += ` WHERE owner_id=$1`
		args = append(args, claims.UserId)
	}
	q += ` ORDER BY id DESC`

	rows, err := s.db.Query(c.Request.Context(), q, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	out := scanContents(rows)
	c.JSON(http.StatusOK, out)
}

func (s *server) handleGetContent(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	ct, err := s.loadContent(c, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	claims := claimsOf(c)
	role := c.GetString("cmsRole")
	if role == roleAuthor && ct.OwnerID != claims.UserId {
		c.JSON(http.StatusForbidden, gin.H{"error": "authors can only view own content"})
		return
	}
	c.JSON(http.StatusOK, ct)
}

func (s *server) handleUpdateContent(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	ct, err := s.loadContent(c, id)
	if err != nil {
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
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if c.BindJSON(&in) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return
	}
	if in.Title == "" {
		in.Title = ct.Title
	}
	_, err = s.db.Exec(c.Request.Context(),
		`UPDATE contents SET title=$1, body=$2, updated_at=now() WHERE id=$3`, in.Title, in.Body, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// handleTransition drives the state machine. Matrix:
//   submit  (draft → in_review)     : owner or editor/admin
//   publish (in_review → published) : editor/admin only
//   archive (published → archived)  : editor/admin only
func (s *server) handleTransition(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	action := c.Param("action")
	ct, err := s.loadContent(c, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	claims := claimsOf(c)
	role := c.GetString("cmsRole")

	var next string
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
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "action must be submit|publish|archive"})
		return
	}
	_, err = s.db.Exec(c.Request.Context(),
		`UPDATE contents SET status=$1, updated_at=now() WHERE id=$2`, next, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "status": next})
}

func (s *server) handlePublicList(c *gin.Context) {
	rows, err := s.db.Query(c.Request.Context(),
		`SELECT id, title, body, status, owner_id, owner_name, updated_at
		 FROM contents WHERE status=$1 ORDER BY id DESC`, statusPublished)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	c.JSON(http.StatusOK, scanContents(rows))
}

func (s *server) handlePublicGet(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	ct, err := s.loadContent(c, id)
	if err != nil || ct.Status != statusPublished {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, ct)
}

func (s *server) loadContent(c *gin.Context, id int) (content, error) {
	var ct content
	var ts time.Time
	err := s.db.QueryRow(c.Request.Context(),
		`SELECT id, title, body, status, owner_id, owner_name, updated_at FROM contents WHERE id=$1`, id).
		Scan(&ct.ID, &ct.Title, &ct.Body, &ct.Status, &ct.OwnerID, &ct.OwnerName, &ts)
	ct.UpdatedAt = ts.Format(time.RFC3339)
	return ct, err
}

type scannable interface {
	Next() bool
	Scan(dest ...any) error
}

func scanContents(rows scannable) []content {
	out := []content{}
	for rows.Next() {
		var ct content
		var ts time.Time
		if rows.Scan(&ct.ID, &ct.Title, &ct.Body, &ct.Status, &ct.OwnerID, &ct.OwnerName, &ts) != nil {
			continue
		}
		ct.UpdatedAt = ts.Format(time.RFC3339)
		out = append(out, ct)
	}
	return out
}
