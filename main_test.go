package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/platfarmai/sdk/go/pfauth"
	"github.com/platfarmai/sdk/go/pfclient"
	"github.com/platfarmai/sdk/go/pform"
)

func setupTestEnv(t *testing.T) (*gin.Engine, *rsa.PrivateKey, *mockUpstream) {
	t.Helper()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPath := filepath.Join(t.TempDir(), "jwt.pub")
	if err := os.WriteFile(pubPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JWT_PUBLIC_KEY_FILE", pubPath)
	t.Setenv("PF_ACCEPT_SERVICE_TOKENS", "*")
	pfauth.Load()

	db, err := pform.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite memory db: %v", err)
	}
	if err := initCMSDB(db); err != nil {
		t.Fatalf("migrate sqlite memory db: %v", err)
	}

	up := newMockUpstream(t)
	pfc := pfclient.New(pfclient.Config{
		GatewayURL:  up.srv.URL,
		StaticToken: "mock-cms-service-token",
	})

	gin.SetMode(gin.TestMode)
	draining.Store(false)
	return newRouter(db, pfc), priv, up
}

type mockUpstream struct {
	srv            *httptest.Server
	mu             sync.Mutex
	auditEvents    []pfclient.AuditEvent
	realtimeEvents []pfclient.RealtimePushRequest
}

func newMockUpstream(t *testing.T) *mockUpstream {
	t.Helper()
	m := &mockUpstream{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/audit/events":
			var ev pfclient.AuditEvent
			_ = json.NewDecoder(r.Body).Decode(&ev)
			m.mu.Lock()
			m.auditEvents = append(m.auditEvents, ev)
			m.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/realtime/publish":
			var ev pfclient.RealtimePushRequest
			_ = json.NewDecoder(r.Body).Decode(&ev)
			m.mu.Lock()
			m.realtimeEvents = append(m.realtimeEvents, ev)
			m.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func mintAccessToken(t *testing.T, priv *rsa.PrivateKey, userID int, username, role string, tenantID int) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss":       "pf-auth",
		"aud":       "platfarm",
		"tokenType": "access",
		"userId":    userID,
		"username":  username,
		"role":      role,
		"tenantId":  tenantID,
		"exp":       time.Now().Add(time.Hour).Unix(),
	})
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func mintServiceToken(t *testing.T, priv *rsa.PrivateKey, svc string, scopes []string, tenantID int) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss":       "pf-auth",
		"aud":       "platfarm",
		"tokenType": "service",
		"svc":       svc,
		"scopes":    scopes,
		"tenantId":  tenantID,
		"exp":       time.Now().Add(5 * time.Minute).Unix(),
	})
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func doJSONReq(t *testing.T, r http.Handler, method, path, token string, body any, extraHeaders ...map[string]string) (*httptest.ResponseRecorder, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for _, hdrs := range extraHeaders {
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w, w.Body.Bytes()
}

func TestAuthAndPlatformAdminBootstrap(t *testing.T) {
	r, priv, _ := setupTestEnv(t)

	// Health & readiness probes
	if w, _ := doJSONReq(t, r, http.MethodGet, "/healthz", "", nil); w.Code != http.StatusOK {
		t.Fatalf("expected /healthz 200, got %d", w.Code)
	}
	if w, _ := doJSONReq(t, r, http.MethodGet, "/readyz", "", nil); w.Code != http.StatusOK {
		t.Fatalf("expected /readyz 200, got %d", w.Code)
	}
	draining.Store(true)
	if w, _ := doJSONReq(t, r, http.MethodGet, "/readyz", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected /readyz 503 when draining, got %d", w.Code)
	}
	draining.Store(false)

	// Unauthenticated & tampered tokens -> 401
	if w, _ := doJSONReq(t, r, http.MethodGet, "/api/cms/me", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", w.Code)
	}
	if w, _ := doJSONReq(t, r, http.MethodGet, "/api/cms/me", "invalid.jwt.token", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for tampered token, got %d", w.Code)
	}

	// Platform admin bootstraps to cmsRole=admin
	adminTok := mintAccessToken(t, priv, 1, "admin", "admin", 0)
	w, raw := doJSONReq(t, r, http.MethodGet, "/api/cms/me", adminTok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin /me, got %d: %s", w.Code, string(raw))
	}
	var me map[string]any
	if err := json.Unmarshal(raw, &me); err != nil {
		t.Fatal(err)
	}
	if me["service"] != "svc-cms" || me["cmsRole"] != "admin" || int(me["tenantId"].(float64)) != 0 {
		t.Fatalf("unexpected /me payload: %+v", me)
	}

	// Uninvited regular user gets empty cmsRole on /me and 403 on /contents
	bobTok := mintAccessToken(t, priv, 99, "bob", "user", 0)
	w, raw = doJSONReq(t, r, http.MethodGet, "/api/cms/me", bobTok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for bob /me, got %d", w.Code)
	}
	_ = json.Unmarshal(raw, &me)
	if me["cmsRole"] != "" {
		t.Fatalf("expected empty cmsRole for uninvited user, got %v", me["cmsRole"])
	}
	if w, _ := doJSONReq(t, r, http.MethodGet, "/api/cms/contents", bobTok, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for uninvited user on /contents, got %d", w.Code)
	}
}

func TestEditorialRoleMatrixAndPublicFeed(t *testing.T) {
	r, priv, up := setupTestEnv(t)

	adminTok := mintAccessToken(t, priv, 1, "admin", "admin", 0)
	aliceTok := mintAccessToken(t, priv, 2, "alice", "user", 0)
	editorTok := mintAccessToken(t, priv, 3, "ed", "user", 0)

	// Bootstrap admin & invite alice (author) + ed (editor)
	_, _ = doJSONReq(t, r, http.MethodGet, "/api/cms/me", adminTok, nil)
	if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/members", adminTok, map[string]any{
		"userId": 2, "username": "alice", "role": "author",
	}); w.Code != http.StatusOK {
		t.Fatalf("invite alice failed: %d", w.Code)
	}
	if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/members", adminTok, map[string]any{
		"userId": 3, "username": "ed", "role": "editor",
	}); w.Code != http.StatusOK {
		t.Fatalf("invite ed failed: %d", w.Code)
	}

	// Author creates draft #1 and draft #2
	w, raw := doJSONReq(t, r, http.MethodPost, "/api/cms/contents", aliceTok, map[string]any{
		"title":    "Hello PlatFarm CMS",
		"slug":     "hello-platfarm-cms",
		"category": "news",
		"summary":  "Initial draft",
		"body":     "Draft markdown body",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("author create draft failed: %d %s", w.Code, string(raw))
	}
	var created map[string]any
	_ = json.Unmarshal(raw, &created)
	id1 := int(created["id"].(float64))
	if created["status"] != "draft" {
		t.Fatalf("expected status=draft, got %v", created["status"])
	}

	w, raw = doJSONReq(t, r, http.MethodPost, "/api/cms/contents", aliceTok, map[string]any{
		"title": "Private Draft Never Published",
		"body":  "Internal notes",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("author create second draft failed: %d", w.Code)
	}
	_ = json.Unmarshal(raw, &created)
	id2 := int(created["id"].(float64))

	// Author edits draft #1
	if w, _ := doJSONReq(t, r, http.MethodPatch, fmt.Sprintf("/api/cms/contents/%d", id1), aliceTok, map[string]any{
		"title": "Hello PlatFarm CMS v0.2",
		"body":  "Updated markdown body",
	}); w.Code != http.StatusOK {
		t.Fatalf("author edit draft failed: %d", w.Code)
	}

	// Unpublished drafts NEVER appear in public endpoints
	w, raw = doJSONReq(t, r, http.MethodGet, "/api/cms/public/contents", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("public list failed: %d", w.Code)
	}
	var pubList []ContentView
	_ = json.Unmarshal(raw, &pubList)
	if len(pubList) != 0 {
		t.Fatalf("unpublished drafts leaked to public list: %+v", pubList)
	}
	if w, _ := doJSONReq(t, r, http.MethodGet, fmt.Sprintf("/api/cms/public/contents/%d", id1), "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unpublished draft on public get, got %d", w.Code)
	}

	// Author submits draft #1 -> in_review
	if w, _ := doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/cms/contents/%d/submit", id1), aliceTok, nil); w.Code != http.StatusOK {
		t.Fatalf("author submit failed: %d", w.Code)
	}

	// Author CANNOT publish (both /:id/publish and /publish shortcut -> 403)
	if w, _ := doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/cms/contents/%d/publish", id1), aliceTok, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when author calls /:id/publish, got %d", w.Code)
	}
	if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/publish", aliceTok, map[string]any{"id": id1}); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when author calls /publish, got %d", w.Code)
	}

	// Editor publishes #1 -> 200 published
	w, raw = doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/cms/contents/%d/publish", id1), editorTok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("editor publish failed: %d %s", w.Code, string(raw))
	}

	// Public list now contains ONLY published #1 (draft #2 remains hidden)
	w, raw = doJSONReq(t, r, http.MethodGet, "/api/cms/public/contents?tenantId=0", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("public list with tenantId=0 failed: %d", w.Code)
	}
	_ = json.Unmarshal(raw, &pubList)
	if len(pubList) != 1 || int(pubList[0].ID) != id1 || pubList[0].Title != "Hello PlatFarm CMS v0.2" {
		t.Fatalf("expected exactly published content #%d, got %+v", id1, pubList)
	}
	if w, _ := doJSONReq(t, r, http.MethodGet, fmt.Sprintf("/api/cms/public/contents/%d", id2), "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("draft #%d must return 404 on public get, got %d", id2, w.Code)
	}

	// Editor archives #1 -> disappears from public feed, then can be deleted
	if w, _ := doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/cms/contents/%d/archive", id1), editorTok, nil); w.Code != http.StatusOK {
		t.Fatalf("editor archive failed: %d", w.Code)
	}
	w, raw = doJSONReq(t, r, http.MethodGet, "/api/cms/public/contents", "", nil)
	_ = json.Unmarshal(raw, &pubList)
	if len(pubList) != 0 {
		t.Fatalf("archived content should not appear in public list, got %+v", pubList)
	}
	if w, _ := doJSONReq(t, r, http.MethodDelete, fmt.Sprintf("/api/cms/contents/%d", id1), editorTok, nil); w.Code != http.StatusOK {
		t.Fatalf("delete archived content failed: %d", w.Code)
	}

	// Service token automation (MCP shortcut POST /api/cms/publish)
	svcReadTok := mintServiceToken(t, priv, "svc-mesh", []string{"svc-cms:read"}, 0)
	if w, _ := doJSONReq(t, r, http.MethodGet, "/api/cms/contents", svcReadTok, nil); w.Code != http.StatusOK {
		t.Fatalf("service read token should list contents (200), got %d", w.Code)
	}
	if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/publish", svcReadTok, map[string]any{"id": id2}); w.Code != http.StatusForbidden {
		t.Fatalf("service read-only token must be rejected on publish (403), got %d", w.Code)
	}
	svcWriteTok := mintServiceToken(t, priv, "svc-mesh", []string{"svc-cms:write"}, 0)
	if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/publish", svcWriteTok, map[string]any{"id": id2}); w.Code != http.StatusOK {
		t.Fatalf("service write token should publish via /api/cms/publish (200), got %d", w.Code)
	}

	// Verify AuditRecord & RealtimePush events were emitted
	up.mu.Lock()
	auditCount := len(up.auditEvents)
	rtCount := len(up.realtimeEvents)
	up.mu.Unlock()
	if auditCount == 0 {
		t.Fatalf("expected AuditRecord events to be emitted")
	}
	if rtCount < 3 {
		t.Fatalf("expected at least 3 RealtimePush events (2 publishes + 1 archive), got %d", rtCount)
	}
}

func TestMultiTenantIsolation(t *testing.T) {
	r, priv, _ := setupTestEnv(t)

	admin10 := mintAccessToken(t, priv, 101, "admin_t10", "admin", 10)
	admin20 := mintAccessToken(t, priv, 201, "admin_t20", "admin", 20)
	editor20 := mintAccessToken(t, priv, 202, "editor_t20", "user", 20)

	// Bootstrap Tenant 10 & Tenant 20 admins and invite member in each
	_, _ = doJSONReq(t, r, http.MethodGet, "/api/cms/me", admin10, nil)
	_, _ = doJSONReq(t, r, http.MethodGet, "/api/cms/me", admin20, nil)

	if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/members", admin10, map[string]any{
		"userId": 102, "username": "writer_t10", "role": "author",
	}); w.Code != http.StatusOK {
		t.Fatalf("tenant 10 invite failed: %d", w.Code)
	}
	if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/members", admin20, map[string]any{
		"userId": 202, "username": "editor_t20", "role": "editor",
	}); w.Code != http.StatusOK {
		t.Fatalf("tenant 20 invite failed: %d", w.Code)
	}

	// Tenant 10 creates content (in_review)
	w, raw := doJSONReq(t, r, http.MethodPost, "/api/cms/contents", admin10, map[string]any{
		"title": "Tenant 10 Confidential Roadmap",
		"body":  "Strictly isolated to tenant 10",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("tenant 10 create failed: %d", w.Code)
	}
	var c10 map[string]any
	_ = json.Unmarshal(raw, &c10)
	t10ContentID := int(c10["id"].(float64))
	_, _ = doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/cms/contents/%d/submit", t10ContentID), admin10, nil)

	// Tenant 20 admin & editor CANNOT see, edit, publish, or delete Tenant 10's content (even if passing ?tenantId=10)
	for _, callerTok := range []string{admin20, editor20} {
		w, raw = doJSONReq(t, r, http.MethodGet, "/api/cms/contents?tenantId=10", callerTok, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("tenant 20 list failed: %d", w.Code)
		}
		var list []ContentView
		_ = json.Unmarshal(raw, &list)
		if len(list) != 0 {
			t.Fatalf("cross-tenant content leak to tenant 20: %+v", list)
		}

		if w, _ := doJSONReq(t, r, http.MethodGet, fmt.Sprintf("/api/cms/contents/%d", t10ContentID), callerTok, nil); w.Code != http.StatusNotFound {
			t.Fatalf("tenant 20 must get 404 on tenant 10 content get, got %d", w.Code)
		}
		if w, _ := doJSONReq(t, r, http.MethodPatch, fmt.Sprintf("/api/cms/contents/%d", t10ContentID), callerTok, map[string]any{"title": "Hacked"}); w.Code != http.StatusNotFound {
			t.Fatalf("tenant 20 must get 404 on tenant 10 content patch, got %d", w.Code)
		}
		if w, _ := doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/cms/contents/%d/publish", t10ContentID), callerTok, nil); w.Code != http.StatusNotFound {
			t.Fatalf("tenant 20 must get 404 on tenant 10 /:id/publish, got %d", w.Code)
		}
		if w, _ := doJSONReq(t, r, http.MethodPost, "/api/cms/publish", callerTok, map[string]any{"id": t10ContentID}); w.Code != http.StatusNotFound {
			t.Fatalf("tenant 20 must get 404 on tenant 10 /publish, got %d", w.Code)
		}
		if w, _ := doJSONReq(t, r, http.MethodDelete, fmt.Sprintf("/api/cms/contents/%d", t10ContentID), callerTok, nil); w.Code != http.StatusNotFound {
			t.Fatalf("tenant 20 must get 404 on tenant 10 content delete, got %d", w.Code)
		}
	}

	// Tenant 20 admin CANNOT see or delete Tenant 10's members
	w, raw = doJSONReq(t, r, http.MethodGet, "/api/cms/members", admin20, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("tenant 20 list members failed: %d", w.Code)
	}
	var m20 []MemberView
	_ = json.Unmarshal(raw, &m20)
	for _, m := range m20 {
		if m.TenantID != 20 || m.UserID == 101 || m.UserID == 102 {
			t.Fatalf("cross-tenant member leak to tenant 20: %+v", m)
		}
	}
	if w, _ := doJSONReq(t, r, http.MethodDelete, "/api/cms/members/102", admin20, nil); w.Code != http.StatusNotFound {
		t.Fatalf("tenant 20 admin deleting tenant 10 member must return 404, got %d", w.Code)
	}

	// Publish Tenant 10's article and verify unparameterized /public/contents defaults strictly to tenant_id=0!
	if w, _ := doJSONReq(t, r, http.MethodPost, fmt.Sprintf("/api/cms/contents/%d/publish", t10ContentID), admin10, nil); w.Code != http.StatusOK {
		t.Fatalf("tenant 10 publish failed: %d", w.Code)
	}
	wPubDefault, rawPubDefault := doJSONReq(t, r, http.MethodGet, "/api/cms/public/contents", "", nil)
	if wPubDefault.Code != http.StatusOK {
		t.Fatalf("public list without tenantId failed: %d", wPubDefault.Code)
	}
	var defaultFeed []ContentView
	_ = json.Unmarshal(rawPubDefault, &defaultFeed)
	if len(defaultFeed) != 0 {
		t.Fatalf("public list without ?tenantId= MUST default to tenant_id=0 and NOT leak tenant 10 articles: %+v", defaultFeed)
	}
	if wGetDef, _ := doJSONReq(t, r, http.MethodGet, fmt.Sprintf("/api/cms/public/contents/%d", t10ContentID), "", nil); wGetDef.Code != http.StatusNotFound {
		t.Fatalf("public get without ?tenantId= MUST return 404 for tenant 10 article, got %d", wGetDef.Code)
	}
	// Explicit ?tenantId=10 returns Tenant 10's published article
	wPub10, rawPub10 := doJSONReq(t, r, http.MethodGet, "/api/cms/public/contents?tenantId=10", "", nil)
	if wPub10.Code != http.StatusOK {
		t.Fatalf("public list ?tenantId=10 failed: %d", wPub10.Code)
	}
	var feed10 []ContentView
	_ = json.Unmarshal(rawPub10, &feed10)
	if len(feed10) != 1 || int(feed10[0].ID) != t10ContentID {
		t.Fatalf("expected tenant 10 published article with ?tenantId=10, got %+v", feed10)
	}
}

func TestInertiaConsoleSSRAndJSON(t *testing.T) {
	r, priv, _ := setupTestEnv(t)
	adminTok := mintAccessToken(t, priv, 1, "admin", "admin", 10)

	// 1. Initial browser visit via same-origin pf_access SSO cookie -> HTML shell with data-page & pf-ui
	req := httptest.NewRequest(http.MethodGet, "/api/cms/console", nil)
	req.AddCookie(&http.Cookie{Name: "pf_access", Value: adminTok})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/cms/console HTML shell, got %d", w.Code)
	}
	bodyStr := w.Body.String()
	if !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("expected text/html content-type, got %s", w.Header().Get("Content-Type"))
	}
	if !strings.Contains(bodyStr, "Console/Index") || !strings.Contains(bodyStr, "/platform/ui/v1/pf-ui.css") {
		t.Fatalf("expected Inertia Console/Index page & pf-ui head in HTML shell, got: %s", bodyStr)
	}

	// 2. X-Inertia JSON visit -> structured Page payload
	req2 := httptest.NewRequest(http.MethodGet, "/api/cms/console", nil)
	req2.AddCookie(&http.Cookie{Name: "pf_access", Value: adminTok})
	req2.Header.Set("X-Inertia", "true")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 on X-Inertia /api/cms/console, got %d: %s", w2.Code, w2.Body.String())
	}
	var page struct {
		Component string         `json:"component"`
		Props     map[string]any `json:"props"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode inertia page json: %v", err)
	}
	if page.Component != "Console/Index" {
		t.Fatalf("expected component Console/Index, got %s", page.Component)
	}
	authMap, _ := page.Props["auth"].(map[string]any)
	if authMap["cmsRole"] != "admin" || int(authMap["tenantId"].(float64)) != 10 {
		t.Fatalf("unexpected Inertia shared auth prop: %+v", authMap)
	}
}
