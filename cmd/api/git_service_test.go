package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

func TestProGitGitServiceAPISmartHTTPAndDeploy(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_progit_svc.db")
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	repoStore := sqlite.NewRepository(db)
	mockRuntime := podman.NewMockRuntime()
	server := NewServer(db, repoStore, mockRuntime)
	ctx := context.Background()

	// Create admin + viewer + second org user
	admin, err := server.authSvc.CreateUserWithOrg(ctx, "gitadmin", "gitadmin@procloud.local", "AdminPass123!", protocol.RoleSuperAdmin, "tnt-default", "Git Admin")
	if err != nil {
		t.Fatalf("CreateUserWithOrg admin: %v", err)
	}
	adminToken, _, _ := server.authSvc.Login(ctx, admin.Username, "AdminPass123!")

	viewer, err := server.authSvc.CreateUserWithOrg(ctx, "gitviewer", "gitviewer@procloud.local", "ViewerPass123!", protocol.RoleViewer, "tnt-default", "Git Viewer")
	if err != nil {
		t.Fatalf("CreateUserWithOrg viewer: %v", err)
	}
	viewerToken, _, _ := server.authSvc.Login(ctx, viewer.Username, "ViewerPass123!")

	httpSrv := httptest.NewServer(server)
	defer httpSrv.Close()

	// 1. Check GET /api/v1/git/status
	reqStatus, _ := http.NewRequest("GET", httpSrv.URL+"/api/v1/git/status", nil)
	reqStatus.Header.Set("Authorization", "Bearer "+adminToken)
	respStatus, err := http.DefaultClient.Do(reqStatus)
	if err != nil || respStatus.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/git/status failed: %v", err)
	}
	respStatus.Body.Close()

	// 2. RBAC: Viewer cannot create a Git repository (403)
	createBody, _ := json.Marshal(protocol.CreateGitRepoRequest{
		Name:     "blocked-repo",
		Template: "node",
	})
	reqViewerCreate, _ := http.NewRequest("POST", httpSrv.URL+"/api/v1/git/repos", bytes.NewReader(createBody))
	reqViewerCreate.Header.Set("Authorization", "Bearer "+viewerToken)
	reqViewerCreate.Header.Set("Content-Type", "application/json")
	respViewerCreate, err := http.DefaultClient.Do(reqViewerCreate)
	if err != nil || respViewerCreate.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer repo create, got %d", respViewerCreate.StatusCode)
	}
	respViewerCreate.Body.Close()

	// 3. Create Git repository as admin with Node.js starter template & tags
	createReqBody, _ := json.Marshal(protocol.CreateGitRepoRequest{
		Owner:       "default-org",
		Name:        "orders-service",
		Description: "Orders API managed by ProGit",
		Visibility:  "private",
		Template:    "node",
		AutoDeploy:  true,
		Labels:      map[string]string{"tier": "backend", "team": "commerce"},
	})
	reqCreate, _ := http.NewRequest("POST", httpSrv.URL+"/api/v1/git/repos", bytes.NewReader(createReqBody))
	reqCreate.Header.Set("Authorization", "Bearer "+adminToken)
	reqCreate.Header.Set("Content-Type", "application/json")
	respCreate, err := http.DefaultClient.Do(reqCreate)
	if err != nil || respCreate.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/git/repos failed: status=%d err=%v", respCreate.StatusCode, err)
	}
	var createdRepo protocol.GitRepository
	_ = json.NewDecoder(respCreate.Body).Decode(&createdRepo)
	respCreate.Body.Close()

	if createdRepo.FullName != "default-org/orders-service" || !strings.HasSuffix(createdRepo.CloneURL, "/git/default-org/orders-service.git") {
		t.Fatalf("unexpected createdRepo: %+v", createdRepo)
	}

	// 4. Generate Personal Access Token
	tokBody, _ := json.Marshal(protocol.CreateGitTokenRequest{Name: "laptop-cli", Scopes: "repo:write"})
	reqTok, _ := http.NewRequest("POST", httpSrv.URL+"/api/v1/git/tokens", bytes.NewReader(tokBody))
	reqTok.Header.Set("Authorization", "Bearer "+adminToken)
	reqTok.Header.Set("Content-Type", "application/json")
	respTok, err := http.DefaultClient.Do(reqTok)
	if err != nil || respTok.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/git/tokens failed: %d", respTok.StatusCode)
	}
	var tokResp struct {
		RawToken string `json:"raw_token"`
	}
	_ = json.NewDecoder(respTok.Body).Decode(&tokResp)
	respTok.Body.Close()
	if !strings.HasPrefix(tokResp.RawToken, "pgt_") {
		t.Fatalf("expected pgt_ raw_token, got %q", tokResp.RawToken)
	}

	// 5. Real `git clone` & `git push` over Smart HTTP using the PAT token
	parsed, _ := url.Parse(createdRepo.CloneURL)
	parsed.User = url.UserPassword("gitadmin", tokResp.RawToken)
	cloneDir := filepath.Join(tmpDir, "work-orders")
	if out, err := exec.Command("git", "clone", parsed.String(), cloneDir).CombinedOutput(); err != nil {
		t.Fatalf("git clone failed: %v\n%s", err, string(out))
	}

	if err := os.WriteFile(filepath.Join(cloneDir, "VERSION"), []byte("1.2.0\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	for _, args := range [][]string{
		{"config", "user.name", "Git Admin"},
		{"config", "user.email", "gitadmin@procloud.local"},
		{"add", "VERSION"},
		{"commit", "-m", "chore: bump version to 1.2.0"},
		{"push", "origin", "main"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = cloneDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	// 6. Verify blob via REST API
	reqBlob, _ := http.NewRequest("GET", httpSrv.URL+"/api/v1/git/repos/"+createdRepo.ID+"/blob?ref=main&path=VERSION", nil)
	reqBlob.Header.Set("Authorization", "Bearer "+adminToken)
	respBlob, err := http.DefaultClient.Do(reqBlob)
	if err != nil || respBlob.StatusCode != http.StatusOK {
		t.Fatalf("GET blob failed: %d", respBlob.StatusCode)
	}
	var blobResp map[string]string
	_ = json.NewDecoder(respBlob.Body).Decode(&blobResp)
	respBlob.Body.Close()
	if strings.TrimSpace(blobResp["content"]) != "1.2.0" {
		t.Fatalf("expected VERSION content '1.2.0', got %q", blobResp["content"])
	}

	// 7. Trigger 1-Click Build & Deploy from ProGit repository
	deployBody, _ := json.Marshal(map[string]string{"branch": "main", "target_type": "container"})
	reqDeploy, _ := http.NewRequest("POST", httpSrv.URL+"/api/v1/git/repos/"+createdRepo.ID+"/deploy", bytes.NewReader(deployBody))
	reqDeploy.Header.Set("Authorization", "Bearer "+adminToken)
	reqDeploy.Header.Set("Content-Type", "application/json")
	respDeploy, err := http.DefaultClient.Do(reqDeploy)
	if err != nil || respDeploy.StatusCode != http.StatusOK {
		t.Fatalf("POST /deploy failed: status=%d err=%v", respDeploy.StatusCode, err)
	}
	var wfRun protocol.WorkflowRun
	_ = json.NewDecoder(respDeploy.Body).Decode(&wfRun)
	respDeploy.Body.Close()

	if wfRun.Status != "SUCCESS" {
		t.Fatalf("expected Build & Deploy from ProGit repo to succeed, got status=%s err=%s logs=%s", wfRun.Status, wfRun.ErrorMessage, wfRun.BuildLogs)
	}
	if !strings.Contains(wfRun.Containerfile, "node:22-alpine") {
		t.Errorf("expected workflow to use repository Containerfile, got %s", wfRun.Containerfile)
	}

	// Allow async push automation to finish before TempDir cleanup
	time.Sleep(150 * time.Millisecond)
}
