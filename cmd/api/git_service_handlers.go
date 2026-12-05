package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"procloud.io/procloud/pkg/protocol"
)

func (s *Server) registerGitServiceRoutes() {
	// Service Status & Engine Bridge
	s.mux.HandleFunc("GET /api/v1/git/status", s.authRequired(s.handleGetGitServiceStatus))
	s.mux.HandleFunc("POST /api/v1/git/progit-oss/launch", s.writeRequired(s.handleLaunchProGitIntegration))

	// Repositories CRUD & Operations
	s.mux.HandleFunc("GET /api/v1/git/repos", s.authRequired(s.handleListGitRepos))
	s.mux.HandleFunc("POST /api/v1/git/repos", s.writeRequired(s.handleCreateGitRepo))
	s.mux.HandleFunc("GET /api/v1/git/repos/{id}", s.authRequired(s.handleGetGitRepo))
	s.mux.HandleFunc("PUT /api/v1/git/repos/{id}", s.writeRequired(s.handleUpdateGitRepo))
	s.mux.HandleFunc("DELETE /api/v1/git/repos/{id}", s.writeRequired(s.handleDeleteGitRepo))

	// Branches, Commits, Tree, Blob, Online Commit Editor
	s.mux.HandleFunc("GET /api/v1/git/repos/{id}/branches", s.authRequired(s.handleListGitBranches))
	s.mux.HandleFunc("POST /api/v1/git/repos/{id}/branches", s.writeRequired(s.handleCreateGitBranch))
	s.mux.HandleFunc("DELETE /api/v1/git/repos/{id}/branches/{branch...}", s.writeRequired(s.handleDeleteGitBranch))
	s.mux.HandleFunc("GET /api/v1/git/repos/{id}/commits", s.authRequired(s.handleListGitCommits))
	s.mux.HandleFunc("GET /api/v1/git/repos/{id}/tree", s.authRequired(s.handleGetGitTree))
	s.mux.HandleFunc("GET /api/v1/git/repos/{id}/blob", s.authRequired(s.handleGetGitBlob))
	s.mux.HandleFunc("POST /api/v1/git/repos/{id}/files", s.writeRequired(s.handleCommitGitFile))

	// Webhooks & CI/CD Build-and-Deploy Trigger
	s.mux.HandleFunc("GET /api/v1/git/repos/{id}/webhooks", s.authRequired(s.handleListGitWebhooks))
	s.mux.HandleFunc("POST /api/v1/git/repos/{id}/webhooks", s.writeRequired(s.handleCreateGitWebhook))
	s.mux.HandleFunc("POST /api/v1/git/repos/{id}/webhooks/{wid}/test", s.writeRequired(s.handleTestGitWebhook))
	s.mux.HandleFunc("DELETE /api/v1/git/repos/{id}/webhooks/{wid}", s.writeRequired(s.handleDeleteGitWebhook))
	s.mux.HandleFunc("POST /api/v1/git/repos/{id}/deploy", s.writeRequired(s.handleDeployGitRepo))

	// Personal Access Tokens (for Smart HTTP CLI clone/push)
	s.mux.HandleFunc("GET /api/v1/git/tokens", s.authRequired(s.handleListGitTokens))
	s.mux.HandleFunc("POST /api/v1/git/tokens", s.writeRequired(s.handleCreateGitToken))
	s.mux.HandleFunc("DELETE /api/v1/git/tokens/{id}", s.writeRequired(s.handleDeleteGitToken))

	// Git Smart HTTP Protocol (/git/{owner}/{repo}.git/...)
	s.mux.HandleFunc("/git/", s.gitSvc.ServeSmartHTTP)
}

func (s *Server) resolveTenantID(r *http.Request, requestedTenant string) string {
	claims := getClaims(r)
	if claims != nil && claims.Role != protocol.RoleSuperAdmin {
		if claims.TenantID != "" {
			return claims.TenantID
		}
	}
	if strings.TrimSpace(requestedTenant) != "" {
		return strings.TrimSpace(requestedTenant)
	}
	if claims != nil && claims.TenantID != "" {
		return claims.TenantID
	}
	return "tnt-default"
}

func (s *Server) authorizeGitRepoAccess(r *http.Request, repo *protocol.GitRepository) bool {
	claims := getClaims(r)
	if claims == nil || claims.Role == protocol.RoleSuperAdmin {
		return true
	}
	if repo.Visibility == "public" {
		return true
	}
	return claims.TenantID == "" || repo.TenantID == claims.TenantID
}

func (s *Server) enrichRepoURLs(r *http.Request, repo *protocol.GitRepository) {
	if repo == nil {
		return
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost:8080"
	}
	hostname := strings.Split(host, ":")[0]
	repo.CloneURL = fmt.Sprintf("%s://%s/git/%s/%s.git", scheme, host, repo.Owner, repo.Name)
	repo.SSHURL = fmt.Sprintf("ssh://git@%s:2222/%s/%s.git", hostname, repo.Owner, repo.Name)
}

func (s *Server) handleGetGitServiceStatus(w http.ResponseWriter, r *http.Request) {
	ossStatus := "not_deployed"
	ossInstalled := false
	if inspect, err := s.runtime.InspectContainer(r.Context(), "procloud-progit-oss"); err == nil && inspect != nil {
		ossInstalled = true
		if inspect.Running || strings.ToLower(inspect.Status) == "running" {
			ossStatus = "running"
		} else {
			ossStatus = "stopped"
		}
	}

	tenantFilter := ""
	if claims := getClaims(r); claims != nil && claims.Role != protocol.RoleSuperAdmin {
		tenantFilter = claims.TenantID
	}
	repos, _ := s.gitSvc.ListRepos(r.Context(), tenantFilter)
	totalCommits := 0
	totalBranches := 0
	autoDeployCount := 0
	for _, rp := range repos {
		totalCommits += rp.CommitCount
		totalBranches += rp.BranchCount
		if rp.AutoDeploy {
			autoDeployCount++
		}
	}

	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost:8080"
	}
	hostname := strings.Split(host, ":")[0]

	respondJSON(w, http.StatusOK, map[string]any{
		"service":           "ProGit Git Service",
		"engine_mode":       "native-progit",
		"engine_status":     "online",
		"smart_http_base":   fmt.Sprintf("%s://%s/git", scheme, host),
		"webhook_ingest":    fmt.Sprintf("%s://%s/api/v1/webhooks/progit", scheme, host),
		"storage_dir":       s.gitSvc.DataDir(),
		"repo_count":        len(repos),
		"total_commits":     totalCommits,
		"total_branches":    totalBranches,
		"auto_deploy_repos": autoDeployCount,
		"progit_oss": map[string]any{
			"installed":      ossInstalled,
			"status":         ossStatus,
			"container_name": "procloud-progit-oss",
			"image":          "ghcr.io/sanjeevsenapati/progit:latest",
			"repository_url": "https://github.com/sanjeevsenapati/progit/",
			"endpoint":       fmt.Sprintf("http://%s:3000", hostname),
			"https_endpoint": fmt.Sprintf("https://%s:3443", hostname),
			"ssh_endpoint":   fmt.Sprintf("ssh://%s:2222", hostname),
		},
	})
}

func (s *Server) handleListGitRepos(w http.ResponseWriter, r *http.Request) {
	tenantID := r.URL.Query().Get("tenant_id")
	if claims := getClaims(r); claims != nil && claims.Role != protocol.RoleSuperAdmin && claims.TenantID != "" {
		tenantID = claims.TenantID
	}
	repos, err := s.gitSvc.ListRepos(r.Context(), tenantID)
	if err != nil {
		http.Error(w, "failed listing git repositories: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if repos == nil {
		repos = []*protocol.GitRepository{}
	}
	for _, rp := range repos {
		s.enrichRepoURLs(r, rp)
	}
	respondJSON(w, http.StatusOK, repos)
}

func (s *Server) handleCreateGitRepo(w http.ResponseWriter, r *http.Request) {
	var req protocol.CreateGitRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json payload: "+err.Error(), http.StatusBadRequest)
		return
	}

	claims := getClaims(r)
	actor := "admin"
	if claims != nil && claims.Username != "" {
		actor = claims.Username
	}
	req.TenantID = s.resolveTenantID(r, req.TenantID)

	if strings.TrimSpace(req.Owner) == "" {
		if org, err := s.tenantSvc.GetOrganization(r.Context(), req.TenantID); err == nil && org != nil && org.Slug != "" {
			req.Owner = org.Slug
		} else {
			req.Owner = actor
		}
	}

	repo, err := s.gitSvc.CreateRepo(r.Context(), req, actor)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.enrichRepoURLs(r, repo)
	s.auditSvc.Log(r.Context(), actor, "GIT_REPO_CREATE", "Repository", repo.FullName, r.RemoteAddr,
		fmt.Sprintf("Created ProGit repository %s (visibility=%s, template=%s, auto_deploy=%v)", repo.FullName, repo.Visibility, req.Template, repo.AutoDeploy))

	respondJSON(w, http.StatusCreated, repo)
}

func (s *Server) handleGetGitRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	repo, err := s.gitSvc.GetRepo(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !s.authorizeGitRepoAccess(r, repo) {
		http.Error(w, "forbidden: repository belongs to another organization", http.StatusForbidden)
		return
	}
	s.enrichRepoURLs(r, repo)
	respondJSON(w, http.StatusOK, repo)
}

func (s *Server) handleUpdateGitRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.gitSvc.GetRepo(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !s.authorizeGitRepoAccess(r, existing) {
		http.Error(w, "forbidden: repository belongs to another organization", http.StatusForbidden)
		return
	}

	var req protocol.UpdateGitRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid payload: "+err.Error(), http.StatusBadRequest)
		return
	}
	updated, err := s.gitSvc.UpdateRepo(r.Context(), id, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.enrichRepoURLs(r, updated)

	actor := "admin"
	if claims := getClaims(r); claims != nil && claims.Username != "" {
		actor = claims.Username
	}
	s.auditSvc.Log(r.Context(), actor, "GIT_REPO_UPDATE", "Repository", updated.FullName, r.RemoteAddr, "Updated ProGit repository settings")
	respondJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteGitRepo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.gitSvc.GetRepo(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if !s.authorizeGitRepoAccess(r, existing) {
		http.Error(w, "forbidden: repository belongs to another organization", http.StatusForbidden)
		return
	}

	if err := s.gitSvc.DeleteRepo(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	actor := "admin"
	if claims := getClaims(r); claims != nil && claims.Username != "" {
		actor = claims.Username
	}
	s.auditSvc.Log(r.Context(), actor, "GIT_REPO_DELETE", "Repository", existing.FullName, r.RemoteAddr, fmt.Sprintf("Deleted ProGit repository %s", existing.FullName))
	respondJSON(w, http.StatusOK, map[string]string{"status": "deleted", "id": id, "full_name": existing.FullName})
}

func (s *Server) getAuthorizedRepo(w http.ResponseWriter, r *http.Request) (*protocol.GitRepository, bool) {
	id := r.PathValue("id")
	repo, err := s.gitSvc.GetRepo(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return nil, false
	}
	if !s.authorizeGitRepoAccess(r, repo) {
		http.Error(w, "forbidden: repository belongs to another organization", http.StatusForbidden)
		return nil, false
	}
	return repo, true
}

func (s *Server) handleListGitBranches(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	branches, err := s.gitSvc.ListBranches(r.Context(), repo)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if branches == nil {
		branches = []*protocol.GitBranchInfo{}
	}
	respondJSON(w, http.StatusOK, branches)
}

func (s *Server) handleCreateGitBranch(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	var req protocol.GitBranchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	br, err := s.gitSvc.CreateBranch(r.Context(), repo, req.Name, req.FromRef)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	actor := "admin"
	if claims := getClaims(r); claims != nil && claims.Username != "" {
		actor = claims.Username
	}
	s.auditSvc.Log(r.Context(), actor, "GIT_BRANCH_CREATE", "Repository", repo.FullName, r.RemoteAddr, fmt.Sprintf("Created branch %s", br.Name))
	respondJSON(w, http.StatusCreated, br)
}

func (s *Server) handleDeleteGitBranch(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	branch := r.PathValue("branch")
	if err := s.gitSvc.DeleteBranch(r.Context(), repo, branch); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "deleted", "branch": branch})
}

func (s *Server) handleListGitCommits(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	ref := r.URL.Query().Get("ref")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	commits, err := s.gitSvc.ListCommits(r.Context(), repo, ref, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if commits == nil {
		commits = []*protocol.GitCommitInfo{}
	}
	respondJSON(w, http.StatusOK, commits)
}

func (s *Server) handleGetGitTree(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	ref := r.URL.Query().Get("ref")
	subPath := r.URL.Query().Get("path")
	entries, err := s.gitSvc.GetTree(r.Context(), repo, ref, subPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if entries == nil {
		entries = []*protocol.GitTreeEntry{}
	}
	respondJSON(w, http.StatusOK, entries)
}

func (s *Server) handleGetGitBlob(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	ref := r.URL.Query().Get("ref")
	filePath := r.URL.Query().Get("path")
	content, err := s.gitSvc.GetBlob(r.Context(), repo, ref, filePath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{
		"path":    filePath,
		"ref":     ref,
		"content": content,
	})
}

func (s *Server) handleCommitGitFile(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	var req protocol.GitFileCommitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	actor := "admin"
	if claims := getClaims(r); claims != nil && claims.Username != "" {
		actor = claims.Username
	}
	sha, err := s.gitSvc.CommitFile(r.Context(), repo, req, actor)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.auditSvc.Log(r.Context(), actor, "GIT_COMMIT_CREATE", "Repository", repo.FullName, r.RemoteAddr, fmt.Sprintf("Committed %s (%s)", req.Path, sha))
	respondJSON(w, http.StatusCreated, map[string]any{
		"commit_sha": sha,
		"path":       req.Path,
		"branch":     req.Branch,
	})
}

func (s *Server) handleListGitWebhooks(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	hooks, err := s.gitSvc.ListWebhooks(r.Context(), repo.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if hooks == nil {
		hooks = []*protocol.GitWebhook{}
	}
	respondJSON(w, http.StatusOK, hooks)
}

func (s *Server) handleCreateGitWebhook(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	var req protocol.CreateGitWebhookRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	hook, err := s.gitSvc.CreateWebhook(r.Context(), repo.ID, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	actor := "admin"
	if claims := getClaims(r); claims != nil && claims.Username != "" {
		actor = claims.Username
	}
	s.auditSvc.Log(r.Context(), actor, "GIT_WEBHOOK_CREATE", "Repository", repo.FullName, r.RemoteAddr, fmt.Sprintf("Created webhook -> %s", hook.URL))
	respondJSON(w, http.StatusCreated, hook)
}

func (s *Server) handleTestGitWebhook(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}
	wid := r.PathValue("wid")
	status, err := s.gitSvc.TestWebhook(r.Context(), repo, wid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"webhook_id": wid, "status_code": status})
}

func (s *Server) handleDeleteGitWebhook(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.getAuthorizedRepo(w, r); !ok {
		return
	}
	wid := r.PathValue("wid")
	if err := s.gitSvc.DeleteWebhook(r.Context(), wid); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "deleted", "id": wid})
}

func (s *Server) handleDeployGitRepo(w http.ResponseWriter, r *http.Request) {
	repo, ok := s.getAuthorizedRepo(w, r)
	if !ok {
		return
	}

	var req struct {
		Branch     string `json:"branch"`
		TargetType string `json:"target_type"`
		ImageTag   string `json:"image_tag"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = repo.DefaultBranch
	}
	targetType := strings.TrimSpace(req.TargetType)
	if targetType == "" {
		targetType = "container"
	}
	imageTag := strings.TrimSpace(req.ImageTag)
	if imageTag == "" {
		imageTag = fmt.Sprintf("localhost/%s:latest", strings.ToLower(repo.Name))
	}

	actor := "admin"
	if claims := getClaims(r); claims != nil && claims.Username != "" {
		actor = claims.Username
	}

	wfReq := protocol.WorkflowRunRequest{
		Name:       strings.ToLower(repo.Name),
		TargetType: targetType,
		SourceType: "git",
		GitURL:     fmt.Sprintf("/git/%s/%s.git", repo.Owner, repo.Name),
		GitBranch:  branch,
		ImageTag:   imageTag,
	}

	run, err := s.wfEngine.Execute(r.Context(), wfReq, actor)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditSvc.Log(r.Context(), actor, "GIT_PIPELINE_TRIGGER", "Repository", repo.FullName, r.RemoteAddr,
		fmt.Sprintf("Triggered Build & Deploy workflow '%s' (status: %s) from ProGit repo", run.Name, run.Status))

	respondJSON(w, http.StatusOK, run)
}

func (s *Server) handleListGitTokens(w http.ResponseWriter, r *http.Request) {
	claims := getClaims(r)
	if claims == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	tokens, err := s.gitSvc.ListTokens(r.Context(), claims.UserID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if tokens == nil {
		tokens = []*protocol.GitToken{}
	}
	respondJSON(w, http.StatusOK, tokens)
}

func (s *Server) handleCreateGitToken(w http.ResponseWriter, r *http.Request) {
	claims := getClaims(r)
	if claims == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req protocol.CreateGitTokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	tok, raw, err := s.gitSvc.CreateToken(r.Context(), claims.UserID, claims.Username, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.auditSvc.Log(r.Context(), claims.Username, "GIT_TOKEN_CREATE", "GitToken", tok.ID, r.RemoteAddr, fmt.Sprintf("Generated Git Access Token '%s'", tok.Name))
	respondJSON(w, http.StatusCreated, map[string]any{
		"token":     tok,
		"raw_token": raw,
	})
}

func (s *Server) handleDeleteGitToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.gitSvc.DeleteToken(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	respondJSON(w, http.StatusOK, map[string]string{"status": "revoked", "id": id})
}

func (s *Server) handleGitPushAutomation(ctx context.Context, repo *protocol.GitRepository, branch, commitSHA, pusher string) {
	if repo == nil {
		return
	}
	_, _ = s.jobEngine.Enqueue(ctx, "build_and_deploy", map[string]string{
		"repo":      repo.Name,
		"full_name": repo.FullName,
		"commit":    commitSHA,
		"branch":    branch,
		"clone_url": repo.CloneURL,
	}, fmt.Sprintf("progit-push-%s-%s", repo.Name, commitSHA))

	s.auditSvc.Log(ctx, pusher, "GIT_PUSH", "Repository", repo.FullName, "git-smart-http",
		fmt.Sprintf("Pushed commit %s to branch %s", commitSHA, branch))

	if repo.AutoDeploy {
		wfReq := protocol.WorkflowRunRequest{
			Name:       strings.ToLower(repo.Name),
			TargetType: "container",
			SourceType: "git",
			GitURL:     fmt.Sprintf("/git/%s/%s.git", repo.Owner, repo.Name),
			GitBranch:  branch,
			ImageTag:   fmt.Sprintf("localhost/%s:latest", strings.ToLower(repo.Name)),
		}
		_, _ = s.wfEngine.Execute(ctx, wfReq, pusher)
	}
}
