package main

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// CMS roles (vocabulary declared in service.yaml — specs/003 + 004).
const (
	roleAdmin  = "admin"
	roleEditor = "editor"
	roleAuthor = "author"
)

// getRole returns the CMS role for a platform user. Thin accessor: today reads
// the local cms_members table; later swaps to svc-grants with zero call-site change.
func (s *server) getRole(ctx context.Context, userID int) (string, error) {
	var role string
	err := s.db.QueryRow(ctx, `SELECT role FROM cms_members WHERE user_id=$1`, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// ensureMember bootstraps platform admins as CMS admin on first visit, then
// returns the CMS role. Non-members get "".
func (s *server) ensureMember(ctx context.Context, claims *Claims) (string, error) {
	role, err := s.getRole(ctx, claims.UserId)
	if err != nil {
		return "", err
	}
	if role != "" {
		return role, nil
	}
	if claims.Role != "admin" { // platform coarse role — bootstrap rule from service.yaml
		return "", nil
	}
	_, err = s.db.Exec(ctx,
		`INSERT INTO cms_members (user_id, username, role) VALUES ($1,$2,$3)
		 ON CONFLICT (user_id) DO NOTHING`, claims.UserId, claims.Username, roleAdmin)
	if err != nil {
		return "", err
	}
	return roleAdmin, nil
}

func (s *server) requireCMSRole(allowed ...string) gin.HandlerFunc {
	set := map[string]bool{}
	for _, r := range allowed {
		set[r] = true
	}
	return func(c *gin.Context) {
		claims := claimsOf(c)
		role, err := s.ensureMember(c.Request.Context(), claims)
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
	rows, err := s.db.Query(c.Request.Context(),
		`SELECT user_id, username, role, created_at FROM cms_members ORDER BY user_id`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	type member struct {
		UserID   int    `json:"userId"`
		Username string `json:"username"`
		Role     string `json:"role"`
		Created  string `json:"createdAt"`
	}
	var out []member
	for rows.Next() {
		var m member
		var ts interface{ Format(string) string }
		if err := rows.Scan(&m.UserID, &m.Username, &m.Role, &ts); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		m.Created = ts.Format("2006-01-02T15:04:05Z")
		out = append(out, m)
	}
	if out == nil {
		out = []member{}
	}
	c.JSON(http.StatusOK, out)
}

func (s *server) handleInviteMember(c *gin.Context) {
	var in struct {
		UserID   int    `json:"userId"`
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if c.BindJSON(&in) != nil || in.UserID == 0 || in.Username == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId, username, role required"})
		return
	}
	if in.Role != roleAdmin && in.Role != roleEditor && in.Role != roleAuthor {
		c.JSON(http.StatusBadRequest, gin.H{"error": "role must be admin|editor|author"})
		return
	}
	_, err := s.db.Exec(c.Request.Context(),
		`INSERT INTO cms_members (user_id, username, role) VALUES ($1,$2,$3)
		 ON CONFLICT (user_id) DO UPDATE SET role=$3, username=$2`, in.UserID, in.Username, in.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *server) handleMe(c *gin.Context) {
	claims := claimsOf(c)
	role, err := s.ensureMember(c.Request.Context(), claims)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"userId": claims.UserId, "username": claims.Username,
		"platformRole": claims.Role, "cmsRole": role,
	})
}
