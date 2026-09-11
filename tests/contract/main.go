// Contract tests for svc-cms (specs/004):
// 401 without token / admin bootstrap / author cannot publish → 403 / admin can publish.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
)

func gateway() string {
	if v := os.Getenv("GATEWAY_URL"); v != "" {
		return v
	}
	return "http://gateway:8000"
}

var client = &http.Client{Timeout: 8 * time.Second}

func request(method, path, token string, body any) (int, map[string]any) {
	var buf *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		buf = bytes.NewReader(raw)
	} else {
		buf = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, gateway()+path, buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("request error:", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func login(user, pass string) string {
	status, out := request("POST", "/auth/login", "", map[string]string{"Username": user, "Password": pass})
	if status != 200 {
		fmt.Printf("FAIL: login %s → %d\n", user, status)
		os.Exit(1)
	}
	return out["accessToken"].(string)
}

func main() {
	var failures []string

	if status, _ := request("GET", "/api/cms/me", "", nil); status != 401 {
		failures = append(failures, fmt.Sprintf("no token should 401, got %d", status))
	}

	adminTok := login("admin", "admin123")
	aliceTok := login("alice", "user123")

	status, me := request("GET", "/api/cms/me", adminTok, nil)
	if status != 200 || me["cmsRole"] != "admin" {
		failures = append(failures, fmt.Sprintf("admin bootstrap expected cmsRole=admin, got %v (%d)", me["cmsRole"], status))
	}

	status, _ = request("POST", "/api/cms/members", adminTok, map[string]any{
		"userId": 2, "username": "alice", "role": "author",
	})
	if status != 200 {
		failures = append(failures, fmt.Sprintf("invite alice as author should 200, got %d", status))
	}

	status, created := request("POST", "/api/cms/contents", aliceTok, map[string]string{
		"title": "Hello CMS", "body": "draft body",
	})
	if status != 201 {
		failures = append(failures, fmt.Sprintf("author create should 201, got %d", status))
	}
	id := int(created["id"].(float64))

	status, _ = request("POST", fmt.Sprintf("/api/cms/contents/%d/submit", id), aliceTok, nil)
	if status != 200 {
		failures = append(failures, fmt.Sprintf("author submit should 200, got %d", status))
	}

	// KEY assertion: author cannot publish
	status, _ = request("POST", fmt.Sprintf("/api/cms/contents/%d/publish", id), aliceTok, nil)
	if status != 403 {
		failures = append(failures, fmt.Sprintf("author publish should 403, got %d", status))
	}

	status, pub := request("POST", fmt.Sprintf("/api/cms/contents/%d/publish", id), adminTok, nil)
	if status != 200 || pub["status"] != "published" {
		failures = append(failures, fmt.Sprintf("admin publish should 200/published, got %d %v", status, pub))
	}

	status, _ = request("GET", "/api/cms/public/contents", "", nil)
	if status != 200 {
		failures = append(failures, fmt.Sprintf("public list should 200, got %d", status))
	}

	if len(failures) > 0 {
		fmt.Println("FAIL:")
		for _, f := range failures {
			fmt.Println("  -", f)
		}
		os.Exit(1)
	}
	fmt.Println("PASS: svc-cms contract tests (401/bootstrap/author-403/admin-publish)")
}
