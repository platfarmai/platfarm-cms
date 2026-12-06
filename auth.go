package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/platfarmai/sdk/go/pfauth"
	"github.com/platfarmai/sdk/go/pfclient"
	"github.com/platfarmai/sdk/go/pform"
)

// identity verifies Authorization Bearer, same-origin pf_access Cookie SSO,
// or service tokens (with optional X-PF-User-Token OBO delegation).
func identity(c *gin.Context) (*pfauth.Claims, error) {
	authz := strings.TrimSpace(c.GetHeader("Authorization"))
	if authz == "" {
		if ck, err := c.Cookie("pf_access"); err == nil && strings.TrimSpace(ck) != "" {
			authz = "Bearer " + strings.TrimSpace(ck)
		}
	}
	userTok := strings.TrimSpace(c.GetHeader("X-PF-User-Token"))
	userTok = strings.TrimSpace(strings.TrimPrefix(userTok, "Bearer "))
	return pfauth.Identity(authz, userTok)
}

// resolveTenantID strictly binds user access tokens (including tenant admins) to claims.TenantId.
// Non-OBO service tokens may target a specific tenant via ?tenantId= or X-PF-Tenant-Id, defaulting to claims.TenantId (0).
func resolveTenantID(c *gin.Context, claims *pfauth.Claims) int {
	if claims == nil {
		return 0
	}
	if claims.TokenType == "service" {
		if q := strings.TrimSpace(c.Query("tenantId")); q != "" {
			if v, err := strconv.Atoi(q); err == nil && v >= 0 {
				return v
			}
		}
		if hdr := strings.TrimSpace(c.GetHeader("X-PF-Tenant-Id")); hdr != "" {
			if v, err := strconv.Atoi(hdr); err == nil && v >= 0 {
				return v
			}
		}
	}
	if claims.TenantId < 0 {
		return 0
	}
	return claims.TenantId
}

func serviceHasScope(claims *pfauth.Claims, needed string) bool {
	if claims == nil {
		return false
	}
	for _, raw := range claims.Scopes {
		sc := strings.ToLower(strings.TrimSpace(raw))
		switch sc {
		case "*", "svc-cms:*", "svc-cms:admin", "admin":
			return true
		case "svc-cms:" + needed, needed:
			return true
		case "svc-cms:write", "write":
			if needed == "read" || needed == "write" {
				return true
			}
		}
	}
	return false
}

func actorName(claims *pfauth.Claims) string {
	if claims == nil {
		return "anonymous"
	}
	if u := strings.TrimSpace(claims.Username); u != "" {
		return u
	}
	if s := strings.TrimSpace(claims.Svc); s != "" {
		return "svc:" + s
	}
	return "user:" + strconv.Itoa(claims.UserId)
}

func requestContextWithTrace(c *gin.Context) context.Context {
	if c == nil || c.Request == nil {
		return context.Background()
	}
	ctx := c.Request.Context()
	if reqID := strings.TrimSpace(c.GetHeader("X-Request-Id")); reqID != "" {
		ctx = pfclient.WithRequestID(ctx, reqID)
	}
	if hopStr := strings.TrimSpace(c.GetHeader(pfclient.HeaderMeshHop)); hopStr != "" {
		if hop, err := strconv.Atoi(hopStr); err == nil && hop > 0 {
			ctx = pfclient.WithMeshHop(ctx, hop)
		}
	}
	if trace := strings.TrimSpace(c.GetHeader(pfclient.HeaderMeshTrace)); trace != "" {
		ctx = pfclient.WithMeshTrace(ctx, trace)
	}
	return ctx
}

// requireAuth extracts the verified platform identity and binds claims + tenantId onto gin.Context.
func requireAuth(c *gin.Context) {
	claims, err := identity(c)
	if err != nil || claims == nil {
		msg := "authentication required"
		if err != nil {
			msg = err.Error()
		}
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": msg})
		return
	}
	c.Set("claims", claims)
	c.Set("tenantId", resolveTenantID(c, claims))
	c.Next()
}

func claimsOf(c *gin.Context) *pfauth.Claims {
	v, _ := c.Get("claims")
	claims, _ := v.(*pfauth.Claims)
	return claims
}

func tenantIDOf(c *gin.Context) int {
	if v, ok := c.Get("tenantId"); ok {
		if tid, ok := v.(int); ok && tid >= 0 {
			return tid
		}
	}
	return resolveTenantID(c, claimsOf(c))
}

func (s *server) tenantContext(c *gin.Context) context.Context {
	return pform.WithTenantID(requestContextWithTrace(c), tenantIDOf(c))
}
