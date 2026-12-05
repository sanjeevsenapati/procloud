package gitservice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/protocol"
)

func setupTestGitService(t *testing.T) (*Service, *sqlite.DB, func()) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_git.db")
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	repoStore := sqlite.NewRepository(db)
	// Ensure default tenant & user exist
	ctx := context.Background()
	_ = repoStore.CreateTenant(ctx, &protocol.Tenant{
		ID:        "tnt-default",
		Name:      "Default Organization",
		Slug:      "default-org",
		Plan:      "enterprise",
		Status:    "active",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	})
	_ = repoStore.CreateUser(ctx, &protocol.User{
		ID:           "usr-admin",
		Username:     "admin",
		Email:        "admin@procloud.local",
		PasswordHash: "hash",
		Role:         protocol.RoleSuperAdmin,
		TenantID:     "tnt-default",
		Status:       "active",
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	})

	svc := NewService(repoStore, filepath.Join(tmpDir, "git-repos"))
	return svc, db, func() { _ = db.Close() }
}

func TestGitServiceRepoLifecycleAndBrowsing(t *testing.T) {
	svc, _, cleanup := setupTestGitService(t)
	defer cleanup()
	ctx := context.Background()

	// 1. Create repository with Node.js starter template
	repo, err := svc.CreateRepo(ctx, protocol.CreateGitRepoRequest{
		TenantID:    "tnt-default",
		Owner:       "default-org",
		Name:        "billing-api",
		Description: "Billing service microservice",
		Visibility:  "private",
		Template:    "node",
		AutoDeploy:  true,
		Labels:      map[string]string{"team": "platform", "env": "prod"},
	}, "admin")
	if err != nil {
		t.Fatalf("CreateRepo failed: %v", err)
	}
	if repo.CommitCount != 1 || repo.BranchCount != 1 {
		t.Errorf("expected 1 commit and 1 branch, got commits=%d branches=%d", repo.CommitCount, repo.BranchCount)
	}

	// 2. Browse Tree & Blob
	entries, err := svc.GetTree(ctx, repo, "main", "")
	if err != nil || len(entries) < 4 {
		t.Fatalf("GetTree expected >=4 files, got %d (err=%v)", len(entries), err)
	}
	content, err := svc.GetBlob(ctx, repo, "main", "Containerfile")
	if err != nil || !strings.Contains(content, "node:22-alpine") {
		t.Fatalf("GetBlob(Containerfile) unexpected: %q (err=%v)", content, err)
	}

	// 3. Commit a file via Service (Web IDE Commit)
	sha, err := svc.CommitFile(ctx, repo, protocol.GitFileCommitRequest{
		Branch:  "main",
		Path:    "docs/ARCHITECTURE.md",
		Content: "# Billing API Architecture\nManaged by ProGit.\n",
		Message: "docs: add architecture guide",
	}, "admin")
	if err != nil || sha == "" {
		t.Fatalf("CommitFile failed: %v", err)
	}

	commits, err := svc.ListCommits(ctx, repo, "main", 10)
	if err != nil || len(commits) != 2 {
		t.Fatalf("expected 2 commits, got %d (err=%v)", len(commits), err)
	}

	// 4. Branch creation and protection of default branch
	if _, err := svc.CreateBranch(ctx, repo, "feature/oauth", "main"); err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	if err := svc.DeleteBranch(ctx, repo, "main"); err == nil {
		t.Fatalf("expected deleting default branch 'main' to fail")
	}
	if err := svc.DeleteBranch(ctx, repo, "feature/oauth"); err != nil {
		t.Fatalf("DeleteBranch failed: %v", err)
	}
}

func TestGitServiceSmartHTTPClonePushAndWebhook(t *testing.T) {
	svc, _, cleanup := setupTestGitService(t)
	defer cleanup()
	ctx := context.Background()

	// Webhook receiver + push callback tracker
	var webhookHits atomic.Int32
	var cbHits atomic.Int32
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if r.Header.Get("X-Progit-Token") == "sec-123" && r.Header.Get("X-Progit-Event") == "push" {
			webhookHits.Add(1)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer hookSrv.Close()

	svc.SetPushCallback(func(_ context.Context, r *protocol.GitRepository, branch, sha, pusher string) {
		if r.Name == "smart-http-app" && branch == "main" {
			cbHits.Add(1)
		}
	})

	repo, err := svc.CreateRepo(ctx, protocol.CreateGitRepoRequest{
		TenantID:   "tnt-default",
		Owner:      "default-org",
		Name:       "smart-http-app",
		Visibility: "private",
		Template:   "go",
		AutoDeploy: true,
	}, "admin")
	if err != nil {
		t.Fatalf("CreateRepo: %v", err)
	}

	if _, err := svc.CreateWebhook(ctx, repo.ID, protocol.CreateGitWebhookRequest{
		URL:    hookSrv.URL,
		Secret: "sec-123",
		Events: "push",
	}); err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}

	// Create PAT token for Smart HTTP
	_, rawToken, err := svc.CreateToken(ctx, "usr-admin", "admin", protocol.CreateGitTokenRequest{
		Name:   "ci-token",
		Scopes: "repo:write",
	})
	if err != nil || !strings.HasPrefix(rawToken, "pgt_") {
		t.Fatalf("CreateToken failed: %v", err)
	}

	// Start Smart HTTP Server
	mux := http.NewServeMux()
	mux.HandleFunc("/git/", svc.ServeSmartHTTP)
	gitSrv := httptest.NewServer(mux)
	defer gitSrv.Close()

	parsedURL, _ := url.Parse(gitSrv.URL)
	parsedURL.User = url.UserPassword("admin", rawToken)
	authCloneURL := parsedURL.String() + "/git/default-org/smart-http-app.git"

	// Execute real git clone over Smart HTTP
	cloneDir := filepath.Join(t.TempDir(), "local-clone")
	if out, err := exec.Command("git", "clone", authCloneURL, cloneDir).CombinedOutput(); err != nil {
		t.Fatalf("git clone over Smart HTTP failed: %v\n%s", err, string(out))
	}

	// Commit new file & push back over Smart HTTP
	if err := os.WriteFile(filepath.Join(cloneDir, "hello.txt"), []byte("hello from git push\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	for _, args := range [][]string{
		{"config", "user.name", "Developer"},
		{"config", "user.email", "dev@procloud.local"},
		{"add", "hello.txt"},
		{"commit", "-m", "feat: add hello.txt via Smart HTTP"},
		{"push", "origin", "main"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = cloneDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	// Wait briefly for async webhook & callback
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if webhookHits.Load() >= 1 && cbHits.Load() >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if webhookHits.Load() == 0 {
		t.Errorf("expected webhook to fire on Smart HTTP push")
	}
	if cbHits.Load() == 0 {
		t.Errorf("expected push callback to fire on Smart HTTP push")
	}

	// Verify pushed file appears via GetBlob
	blob, err := svc.GetBlob(ctx, repo, "main", "hello.txt")
	if err != nil || strings.TrimSpace(blob) != "hello from git push" {
		t.Errorf("expected pushed hello.txt content, got %q (err=%v)", blob, err)
	}

	// Verify ImportURL mirrors an HTTP Git repository cleanly
	// Temporarily make source repo public for unauthenticated import test
	pub := "public"
	if _, err := svc.UpdateRepo(ctx, repo.ID, protocol.UpdateGitRepoRequest{Visibility: &pub}); err != nil {
		t.Fatalf("UpdateRepo public: %v", err)
	}
	mirrored, err := svc.CreateRepo(ctx, protocol.CreateGitRepoRequest{
		TenantID:  "tnt-default",
		Owner:     "default-org",
		Name:      "mirrored-app",
		ImportURL: gitSrv.URL + "/git/default-org/smart-http-app.git",
	}, "admin")
	if err != nil {
		t.Fatalf("CreateRepo with ImportURL failed: %v", err)
	}
	mirroredBlob, err := svc.GetBlob(ctx, mirrored, "main", "hello.txt")
	if err != nil || strings.TrimSpace(mirroredBlob) != "hello from git push" {
		t.Errorf("expected mirrored hello.txt content, got %q (err=%v)", mirroredBlob, err)
	}
}
