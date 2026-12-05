package gitservice

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"procloud.io/procloud/internal/repository"
	"procloud.io/procloud/pkg/protocol"
)

var gitSeq uint64
var validSlugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
var validBranchRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9./_-]{0,127}$`)

func sanitizeBranch(v string) (string, error) {
	v = strings.TrimSpace(v)
	if !validBranchRe.MatchString(v) || strings.Contains(v, "..") || strings.Contains(v, "//") || strings.HasSuffix(v, "/") || strings.HasSuffix(v, ".lock") {
		return "", fmt.Errorf("invalid branch name %q", v)
	}
	return v, nil
}

func genGitID(prefix string) string {
	seq := atomic.AddUint64(&gitSeq, 1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), seq)
}

// PushCallback is invoked whenever code is pushed or committed to a ProGit repository.
type PushCallback func(ctx context.Context, repo *protocol.GitRepository, branch, commitSHA, pusher string)

// BasicCredentialVerifier validates a ProCloud username & password for Git Smart HTTP Basic Auth.
type BasicCredentialVerifier func(ctx context.Context, username, password string) (string, bool)

// Service implements ProCloud's integrated ProGit Git-as-a-Service engine.
type Service struct {
	store          repository.GitRepositoryStore
	dataDir        string
	onPush         PushCallback
	verifyBasic    BasicCredentialVerifier
	mu             sync.RWMutex
	httpClient     *http.Client
	progitOSSURL   string
}

// NewService constructs a ProGit Git Service backed by SQLite metadata and on-disk bare Git repositories.
func NewService(store repository.GitRepositoryStore, dataDir string) *Service {
	if dataDir == "" {
		dataDir = filepath.Join(".", "data", "progit-repos")
	}
	absDir, err := filepath.Abs(dataDir)
	if err == nil {
		dataDir = absDir
	}
	_ = os.MkdirAll(dataDir, 0755)

	ossURL := strings.TrimSpace(os.Getenv("PROGIT_SERVER_URL"))
	if ossURL == "" {
		ossURL = "http://localhost:3000"
	}

	return &Service{
		store:        store,
		dataDir:      dataDir,
		progitOSSURL: strings.TrimSuffix(ossURL, "/"),
		httpClient:   &http.Client{Timeout: 5 * time.Second},
	}
}

// DataDir returns the root directory storing bare Git repositories.
func (s *Service) DataDir() string {
	return s.dataDir
}

// SetPushCallback registers a hook invoked on git push or UI commit events.
func (s *Service) SetPushCallback(cb PushCallback) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onPush = cb
}

// SetBasicCredentialVerifier sets a verifier for standard username/password Basic Auth over Git Smart HTTP.
func (s *Service) SetBasicCredentialVerifier(fn BasicCredentialVerifier) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifyBasic = fn
}

func sanitizeSlug(v string) (string, error) {
	v = strings.TrimSpace(v)
	v = strings.TrimSuffix(v, ".git")
	if !validSlugRe.MatchString(v) || strings.Contains(v, "..") {
		return "", fmt.Errorf("invalid identifier %q: use alphanumeric characters, '-', '_', or '.'", v)
	}
	return v, nil
}

func (s *Service) bareRepoPath(owner, name string) string {
	return filepath.Join(s.dataDir, strings.ToLower(owner), strings.ToLower(name)+".git")
}

func runGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	fullArgs := append([]string{"-c", "maintenance.autoDetach=false", "-c", "gc.autoDetach=false"}, args...)
	cmd := exec.CommandContext(cctx, "git", fullArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(out))
		}
		return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return out, nil
}

// -------------------------------------------------------------
// Repository CRUD & Starter Templates
// -------------------------------------------------------------

func (s *Service) CreateRepo(ctx context.Context, req protocol.CreateGitRepoRequest, actor string) (*protocol.GitRepository, error) {
	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = actor
	}
	if owner == "" {
		owner = "default-org"
	}
	ownerClean, err := sanitizeSlug(owner)
	if err != nil {
		return nil, fmt.Errorf("invalid owner: %w", err)
	}
	nameClean, err := sanitizeSlug(req.Name)
	if err != nil {
		return nil, fmt.Errorf("invalid repository name: %w", err)
	}

	vis := strings.ToLower(strings.TrimSpace(req.Visibility))
	if vis == "" {
		vis = "private"
	}
	if vis != "public" && vis != "private" && vis != "internal" {
		return nil, fmt.Errorf("invalid visibility %q (must be public, private, or internal)", vis)
	}

	defBranch, err := sanitizeBranch(req.DefaultBranch)
	if strings.TrimSpace(req.DefaultBranch) == "" {
		defBranch = "main"
		err = nil
	}
	if err != nil {
		return nil, err
	}

	tenantID := strings.TrimSpace(req.TenantID)
	if tenantID == "" {
		tenantID = "tnt-default"
	}

	if existing, err := s.store.GetGitRepoByFullName(ctx, ownerClean, nameClean); err == nil && existing != nil {
		return nil, fmt.Errorf("repository %s/%s already exists", ownerClean, nameClean)
	}

	repoPath := s.bareRepoPath(ownerClean, nameClean)
	if err := os.MkdirAll(filepath.Dir(repoPath), 0755); err != nil {
		return nil, fmt.Errorf("failed creating repo parent dir: %w", err)
	}

	importURL := strings.TrimSpace(req.ImportURL)
	if importURL != "" {
		lowerURL := strings.ToLower(importURL)
		if !strings.HasPrefix(lowerURL, "https://") && !strings.HasPrefix(lowerURL, "http://") {
			return nil, fmt.Errorf("invalid import_url %q: must start with http:// or https://", importURL)
		}
		if _, err := runGit(ctx, "", "clone", "--bare", importURL, repoPath); err != nil {
			_ = os.RemoveAll(repoPath)
			return nil, fmt.Errorf("failed importing git repository from %s: %w", importURL, err)
		}
		if headRef, err := runGit(ctx, repoPath, "symbolic-ref", "--short", "HEAD"); err == nil {
			if b := strings.TrimSpace(string(headRef)); b != "" {
				defBranch = b
			}
		}
	} else {
		if _, err := runGit(ctx, "", "init", "--bare", "--initial-branch="+defBranch, repoPath); err != nil {
			// Fallback for older git without --initial-branch
			if _, err2 := runGit(ctx, "", "init", "--bare", repoPath); err2 != nil {
				return nil, fmt.Errorf("failed initializing bare repository: %w", err)
			}
			_, _ = runGit(ctx, repoPath, "symbolic-ref", "HEAD", "refs/heads/"+defBranch)
		}
	}
	_, _ = runGit(ctx, repoPath, "config", "http.receivepack", "true")

	now := time.Now()
	labels := req.Labels
	if labels == nil {
		labels = make(map[string]string)
	}
	repo := &protocol.GitRepository{
		ID:            genGitID("repo"),
		TenantID:      tenantID,
		Owner:         ownerClean,
		Name:          nameClean,
		FullName:      fmt.Sprintf("%s/%s", ownerClean, nameClean),
		Description:   strings.TrimSpace(req.Description),
		Visibility:    vis,
		DefaultBranch: defBranch,
		StoragePath:   repoPath,
		Labels:        labels,
		AutoDeploy:    req.AutoDeploy,
		CreatedBy:     actor,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	tmpl := strings.ToLower(strings.TrimSpace(req.Template))
	if importURL == "" && (req.InitReadme || (tmpl != "" && tmpl != "empty")) {
		if err := s.seedStarterFiles(ctx, repo, tmpl, actor); err != nil {
			_ = os.RemoveAll(repoPath)
			return nil, fmt.Errorf("failed seeding starter files: %w", err)
		}
	}

	if err := s.store.CreateGitRepo(ctx, repo); err != nil {
		_ = os.RemoveAll(repoPath)
		return nil, err
	}

	s.populateLiveStats(ctx, repo)
	return repo, nil
}

func (s *Service) seedStarterFiles(ctx context.Context, repo *protocol.GitRepository, tmpl, actor string) error {
	workDir, err := os.MkdirTemp("", "progit-seed-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)

	if _, err := runGit(ctx, "", "init", workDir); err != nil {
		return err
	}
	_, _ = runGit(ctx, workDir, "checkout", "-b", repo.DefaultBranch)
	author := actor
	if author == "" {
		author = "ProCloud"
	}
	_, _ = runGit(ctx, workDir, "config", "user.name", author)
	_, _ = runGit(ctx, workDir, "config", "user.email", author+"@procloud.local")

	files := starterTemplateFiles(repo.Name, repo.Description, tmpl)
	for relPath, content := range files {
		target := filepath.Join(workDir, filepath.Clean(relPath))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(content), 0644); err != nil {
			return err
		}
	}

	if _, err := runGit(ctx, workDir, "add", "-A"); err != nil {
		return err
	}
	msg := "Initial commit via ProGit Git Service"
	if tmpl != "" && tmpl != "empty" {
		msg = fmt.Sprintf("Initial commit: %s starter repository", tmpl)
	}
	if _, err := runGit(ctx, workDir, "commit", "-m", msg); err != nil {
		return err
	}
	if _, err := runGit(ctx, workDir, "push", repo.StoragePath, "HEAD:refs/heads/"+repo.DefaultBranch); err != nil {
		return err
	}
	_, _ = runGit(ctx, repo.StoragePath, "symbolic-ref", "HEAD", "refs/heads/"+repo.DefaultBranch)
	return nil
}

func (s *Service) GetRepo(ctx context.Context, id string) (*protocol.GitRepository, error) {
	repo, err := s.store.GetGitRepoByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.populateLiveStats(ctx, repo)
	return repo, nil
}

func (s *Service) GetRepoByFullName(ctx context.Context, owner, name string) (*protocol.GitRepository, error) {
	repo, err := s.store.GetGitRepoByFullName(ctx, owner, name)
	if err != nil {
		return nil, err
	}
	s.populateLiveStats(ctx, repo)
	return repo, nil
}

func (s *Service) ListRepos(ctx context.Context, tenantID string) ([]*protocol.GitRepository, error) {
	repos, err := s.store.ListGitRepos(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		s.populateLiveStats(ctx, repo)
	}
	return repos, nil
}

func (s *Service) UpdateRepo(ctx context.Context, id string, req protocol.UpdateGitRepoRequest) (*protocol.GitRepository, error) {
	repo, err := s.store.GetGitRepoByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if req.Description != nil {
		repo.Description = strings.TrimSpace(*req.Description)
	}
	if req.Visibility != nil {
		v := strings.ToLower(strings.TrimSpace(*req.Visibility))
		if v != "public" && v != "private" && v != "internal" {
			return nil, fmt.Errorf("invalid visibility %q", v)
		}
		repo.Visibility = v
	}
	if req.DefaultBranch != nil && strings.TrimSpace(*req.DefaultBranch) != "" {
		repo.DefaultBranch = strings.TrimSpace(*req.DefaultBranch)
		_, _ = runGit(ctx, repo.StoragePath, "symbolic-ref", "HEAD", "refs/heads/"+repo.DefaultBranch)
	}
	if req.AutoDeploy != nil {
		repo.AutoDeploy = *req.AutoDeploy
	}
	if req.Labels != nil {
		repo.Labels = req.Labels
	}
	if err := s.store.UpdateGitRepo(ctx, repo); err != nil {
		return nil, err
	}
	s.populateLiveStats(ctx, repo)
	return repo, nil
}

func (s *Service) DeleteRepo(ctx context.Context, id string) error {
	repo, err := s.store.GetGitRepoByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteGitRepo(ctx, id); err != nil {
		return err
	}
	if repo.StoragePath != "" && strings.HasPrefix(repo.StoragePath, s.dataDir) {
		_ = os.RemoveAll(repo.StoragePath)
	}
	return nil
}

// ResolveBareRepoByURL checks whether gitURL references a hosted ProCloud ProGit repository
// and returns its local bare path + repository metadata for zero-config internal clones.
func (s *Service) ResolveBareRepoByURL(ctx context.Context, gitURL string) (string, *protocol.GitRepository, bool) {
	trimmed := strings.TrimSpace(gitURL)
	if trimmed == "" {
		return "", nil, false
	}

	var pathPart string
	if strings.HasPrefix(trimmed, "progit://") {
		pathPart = strings.TrimPrefix(trimmed, "progit://")
	} else if idx := strings.Index(trimmed, "/git/"); idx != -1 {
		pathPart = trimmed[idx+len("/git/"):]
	} else {
		return "", nil, false
	}

	pathPart = strings.Trim(pathPart, "/")
	pathPart = strings.TrimSuffix(pathPart, ".git")
	segs := strings.Split(pathPart, "/")
	if len(segs) < 2 {
		return "", nil, false
	}
	owner, name := segs[0], segs[1]
	repo, err := s.store.GetGitRepoByFullName(ctx, owner, name)
	if err != nil || repo == nil || repo.StoragePath == "" {
		return "", nil, false
	}
	if _, err := os.Stat(repo.StoragePath); err != nil {
		return "", nil, false
	}
	return repo.StoragePath, repo, true
}

func (s *Service) populateLiveStats(ctx context.Context, repo *protocol.GitRepository) {
	if repo == nil {
		return
	}
	repo.CloneURL = fmt.Sprintf("/git/%s/%s.git", repo.Owner, repo.Name)
	if branches, err := s.ListBranches(ctx, repo); err == nil {
		repo.BranchCount = len(branches)
	}
	if out, err := runGit(ctx, repo.StoragePath, "rev-list", "--count", "--all"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil {
			repo.CommitCount = n
		}
	}
	if repo.StoragePath != "" {
		repo.SizeKB = dirSizeKB(repo.StoragePath)
	}
}

func dirSizeKB(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	kb := total / 1024
	if kb == 0 && total > 0 {
		kb = 1
	}
	return kb
}

// -------------------------------------------------------------
// Git Branches, Commits, Tree & File Editing
// -------------------------------------------------------------

func (s *Service) ListBranches(ctx context.Context, repo *protocol.GitRepository) ([]*protocol.GitBranchInfo, error) {
	out, err := runGit(ctx, repo.StoragePath, "for-each-ref", "--format=%(refname:short)|%(objectname:short)", "refs/heads/")
	if err != nil {
		return []*protocol.GitBranchInfo{}, nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var branches []*protocol.GitBranchInfo
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		bName := parts[0]
		sha := ""
		if len(parts) > 1 {
			sha = parts[1]
		}
		branches = append(branches, &protocol.GitBranchInfo{
			Name:      bName,
			CommitSHA: sha,
			IsDefault: bName == repo.DefaultBranch,
		})
	}
	return branches, nil
}

func (s *Service) CreateBranch(ctx context.Context, repo *protocol.GitRepository, name, fromRef string) (*protocol.GitBranchInfo, error) {
	var err error
	name, err = sanitizeBranch(name)
	if err != nil {
		return nil, err
	}
	if fromRef == "" {
		fromRef = repo.DefaultBranch
	}
	if _, err := runGit(ctx, repo.StoragePath, "branch", name, fromRef); err != nil {
		return nil, err
	}
	shaOut, _ := runGit(ctx, repo.StoragePath, "rev-parse", "--short", "refs/heads/"+name)
	return &protocol.GitBranchInfo{
		Name:      name,
		CommitSHA: strings.TrimSpace(string(shaOut)),
		IsDefault: name == repo.DefaultBranch,
	}, nil
}

func (s *Service) DeleteBranch(ctx context.Context, repo *protocol.GitRepository, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || name == repo.DefaultBranch {
		return fmt.Errorf("cannot delete default branch %q", repo.DefaultBranch)
	}
	_, err := runGit(ctx, repo.StoragePath, "branch", "-D", name)
	return err
}

func (s *Service) ListCommits(ctx context.Context, repo *protocol.GitRepository, ref string, limit int) ([]*protocol.GitCommitInfo, error) {
	if ref == "" {
		ref = repo.DefaultBranch
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	out, err := runGit(ctx, repo.StoragePath, "log", ref, fmt.Sprintf("-n%d", limit), "--format=%H|%h|%an|%ae|%ct|%s")
	if err != nil {
		return []*protocol.GitCommitInfo{}, nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var commits []*protocol.GitCommitInfo
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 6)
		if len(parts) < 6 {
			continue
		}
		sec, _ := strconv.ParseInt(parts[4], 10, 64)
		commits = append(commits, &protocol.GitCommitInfo{
			SHA:       parts[0],
			ShortSHA:  parts[1],
			Author:    parts[2],
			Email:     parts[3],
			Timestamp: time.Unix(sec, 0),
			Message:   parts[5],
		})
	}
	return commits, nil
}

func (s *Service) GetTree(ctx context.Context, repo *protocol.GitRepository, ref, subPath string) ([]*protocol.GitTreeEntry, error) {
	if ref == "" {
		ref = repo.DefaultBranch
	}
	cleanSub := strings.Trim(path.Clean("/"+subPath), "/")
	target := ref
	if cleanSub != "" {
		target = fmt.Sprintf("%s:%s", ref, cleanSub)
	}
	out, err := runGit(ctx, repo.StoragePath, "ls-tree", "-l", target)
	if err != nil {
		return []*protocol.GitTreeEntry{}, nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var entries []*protocol.GitTreeEntry
	for _, line := range lines {
		if line == "" {
			continue
		}
		// format: <mode> <type> <sha> <size>\t<name>
		tabParts := strings.SplitN(line, "\t", 2)
		if len(tabParts) != 2 {
			continue
		}
		fields := strings.Fields(tabParts[0])
		if len(fields) < 4 {
			continue
		}
		entryName := tabParts[1]
		entryPath := entryName
		if cleanSub != "" {
			entryPath = cleanSub + "/" + entryName
		}
		var sz int64
		if fields[3] != "-" {
			sz, _ = strconv.ParseInt(fields[3], 10, 64)
		}
		entries = append(entries, &protocol.GitTreeEntry{
			Mode: fields[0],
			Type: fields[1],
			SHA:  fields[2],
			Name: entryName,
			Path: entryPath,
			Size: sz,
		})
	}
	return entries, nil
}

func (s *Service) GetBlob(ctx context.Context, repo *protocol.GitRepository, ref, filePath string) (string, error) {
	if ref == "" {
		ref = repo.DefaultBranch
	}
	cleanPath := strings.TrimPrefix(path.Clean("/"+filePath), "/")
	if cleanPath == "" {
		return "", fmt.Errorf("file path is required")
	}
	out, err := runGit(ctx, repo.StoragePath, "cat-file", "-p", fmt.Sprintf("%s:%s", ref, cleanPath))
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func (s *Service) CommitFile(ctx context.Context, repo *protocol.GitRepository, req protocol.GitFileCommitRequest, actor string) (string, error) {
	cleanRel := strings.TrimPrefix(path.Clean("/"+req.Path), "/")
	if cleanRel == "" || strings.HasPrefix(cleanRel, "..") {
		return "", fmt.Errorf("invalid file path %q", req.Path)
	}
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = repo.DefaultBranch
	}

	workDir, err := os.MkdirTemp("", "progit-edit-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(workDir)

	// Clone existing branch if non-empty, else fresh init
	if _, err := runGit(ctx, "", "clone", "--branch", branch, "--single-branch", repo.StoragePath, workDir); err != nil {
		if _, err2 := runGit(ctx, "", "init", workDir); err2 != nil {
			return "", err2
		}
		_, _ = runGit(ctx, workDir, "checkout", "-b", branch)
	}

	authorName := req.AuthorName
	if authorName == "" {
		authorName = actor
	}
	if authorName == "" {
		authorName = "ProCloud"
	}
	authorEmail := req.AuthorEmail
	if authorEmail == "" {
		authorEmail = authorName + "@procloud.local"
	}
	_, _ = runGit(ctx, workDir, "config", "user.name", authorName)
	_, _ = runGit(ctx, workDir, "config", "user.email", authorEmail)

	target := filepath.Join(workDir, filepath.FromSlash(cleanRel))
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return "", err
	}
	if err := os.WriteFile(target, []byte(req.Content), 0644); err != nil {
		return "", err
	}

	if _, err := runGit(ctx, workDir, "add", cleanRel); err != nil {
		return "", err
	}
	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		msg = fmt.Sprintf("Update %s via ProCloud Git Service", cleanRel)
	}
	if _, err := runGit(ctx, workDir, "commit", "--allow-empty", "-m", msg); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, workDir, "push", repo.StoragePath, "HEAD:refs/heads/"+branch); err != nil {
		return "", err
	}

	shaBytes, _ := runGit(ctx, workDir, "rev-parse", "HEAD")
	commitSHA := strings.TrimSpace(string(shaBytes))
	_ = s.store.UpdateGitRepo(ctx, repo)

	s.NotifyPush(ctx, repo, branch, commitSHA, authorName)
	return commitSHA, nil
}

// -------------------------------------------------------------
// Webhooks & Push Notifications
// -------------------------------------------------------------

func (s *Service) CreateWebhook(ctx context.Context, repoID string, req protocol.CreateGitWebhookRequest) (*protocol.GitWebhook, error) {
	if strings.TrimSpace(req.URL) == "" {
		return nil, fmt.Errorf("webhook URL is required")
	}
	events := strings.TrimSpace(req.Events)
	if events == "" {
		events = "push"
	}
	active := true
	if req.Active != nil {
		active = *req.Active
	}
	hook := &protocol.GitWebhook{
		ID:        genGitID("ghk"),
		RepoID:    repoID,
		URL:       strings.TrimSpace(req.URL),
		Secret:    strings.TrimSpace(req.Secret),
		Events:    events,
		Active:    active,
		CreatedAt: time.Now(),
	}
	if err := s.store.CreateGitWebhook(ctx, hook); err != nil {
		return nil, err
	}
	return hook, nil
}

func (s *Service) ListWebhooks(ctx context.Context, repoID string) ([]*protocol.GitWebhook, error) {
	return s.store.ListGitWebhooks(ctx, repoID)
}

func (s *Service) DeleteWebhook(ctx context.Context, wid string) error {
	return s.store.DeleteGitWebhook(ctx, wid)
}

func (s *Service) TestWebhook(ctx context.Context, repo *protocol.GitRepository, wid string) (int, error) {
	hook, err := s.store.GetGitWebhook(ctx, wid)
	if err != nil {
		return 0, err
	}
	status := s.deliverWebhook(ctx, hook, repo, repo.DefaultBranch, "test-ping", "procloud-test")
	return status, nil
}

func (s *Service) NotifyPush(ctx context.Context, repo *protocol.GitRepository, branch, commitSHA, pusher string) {
	// Dispatch registered webhooks asynchronously
	hooks, err := s.store.ListGitWebhooks(ctx, repo.ID)
	if err == nil {
		for _, hook := range hooks {
			if !hook.Active {
				continue
			}
			go s.deliverWebhook(context.Background(), hook, repo, branch, commitSHA, pusher)
		}
	}

	s.mu.RLock()
	cb := s.onPush
	s.mu.RUnlock()
	if cb != nil {
		go cb(context.Background(), repo, branch, commitSHA, pusher)
	}
}

func (s *Service) deliverWebhook(ctx context.Context, hook *protocol.GitWebhook, repo *protocol.GitRepository, branch, commitSHA, pusher string) int {
	payload := map[string]any{
		"ref":   "refs/heads/" + branch,
		"after": commitSHA,
		"repository": map[string]any{
			"id":             repo.ID,
			"name":           repo.Name,
			"full_name":      repo.FullName,
			"clone_url":      repo.CloneURL,
			"default_branch": repo.DefaultBranch,
		},
		"pusher": map[string]string{
			"name":  pusher,
			"email": pusher + "@procloud.local",
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		_ = s.store.UpdateGitWebhookDelivery(ctx, hook.ID, 500, time.Now())
		return 500
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Progit-Event", "push")
	if hook.Secret != "" {
		req.Header.Set("X-Progit-Token", hook.Secret)
	}
	resp, err := s.httpClient.Do(req)
	status := 502
	if err == nil {
		status = resp.StatusCode
		_ = resp.Body.Close()
	}
	_ = s.store.UpdateGitWebhookDelivery(ctx, hook.ID, status, time.Now())
	return status
}

// -------------------------------------------------------------
// Personal Access Tokens
// -------------------------------------------------------------

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Service) CreateToken(ctx context.Context, userID, username string, req protocol.CreateGitTokenRequest) (*protocol.GitToken, string, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, "", fmt.Errorf("token name is required")
	}
	buf := make([]byte, 20)
	_, _ = rand.Read(buf)
	rawToken := "pgt_" + hex.EncodeToString(buf)
	scopes := strings.TrimSpace(req.Scopes)
	if scopes == "" {
		scopes = "repo:write"
	}
	tok := &protocol.GitToken{
		ID:          genGitID("gtok"),
		UserID:      userID,
		Username:    username,
		Name:        strings.TrimSpace(req.Name),
		TokenPrefix: rawToken[:12],
		TokenHash:   hashToken(rawToken),
		Scopes:      scopes,
		CreatedAt:   time.Now(),
	}
	if err := s.store.CreateGitToken(ctx, tok); err != nil {
		return nil, "", err
	}
	return tok, rawToken, nil
}

func (s *Service) ListTokens(ctx context.Context, userID string) ([]*protocol.GitToken, error) {
	return s.store.ListGitTokensByUser(ctx, userID)
}

func (s *Service) DeleteToken(ctx context.Context, id string) error {
	return s.store.DeleteGitToken(ctx, id)
}

// -------------------------------------------------------------
// Git Smart HTTP Protocol Engine (/git/{owner}/{repo}.git/...)
// -------------------------------------------------------------

func packetWrite(str string) []byte {
	length := len(str) + 4
	s := strconv.FormatInt(int64(length), 16)
	if len(s)%4 != 0 {
		s = strings.Repeat("0", 4-len(s)%4) + s
	}
	return []byte(s + str)
}

func (s *Service) authenticateGitHTTP(r *http.Request) (string, bool) {
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, "Basic ") {
		return "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(authHeader, "Basic "))
	if err != nil {
		return "", false
	}
	pair := strings.SplitN(string(decoded), ":", 2)
	if len(pair) != 2 {
		return "", false
	}
	user, pass := pair[0], pair[1]

	// 1. Check Personal Access Token (pass or user)
	for _, candidate := range []string{pass, user} {
		if strings.HasPrefix(candidate, "pgt_") {
			if tok, err := s.store.GetGitTokenByHash(r.Context(), hashToken(candidate)); err == nil && tok != nil {
				_ = s.store.UpdateGitTokenLastUsed(r.Context(), tok.ID, time.Now())
				return tok.Username, true
			}
		}
	}

	// 2. Fallback to ProCloud User password verification
	s.mu.RLock()
	verifier := s.verifyBasic
	s.mu.RUnlock()
	if verifier != nil {
		if username, ok := verifier(r.Context(), user, pass); ok {
			return username, true
		}
	}
	return "", false
}

// ServeSmartHTTP handles standard `git clone`, `git fetch`, and `git push` over HTTP.
func (s *Service) ServeSmartHTTP(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/git/")
	parts := strings.SplitN(trimmed, "/", 3)
	if len(parts) < 3 {
		http.NotFound(w, r)
		return
	}
	owner := parts[0]
	repoPart := strings.TrimSuffix(parts[1], ".git")
	action := parts[2]

	repo, err := s.store.GetGitRepoByFullName(r.Context(), owner, repoPart)
	if err != nil || repo == nil {
		http.NotFound(w, r)
		return
	}

	isPush := action == "git-receive-pack" || r.URL.Query().Get("service") == "git-receive-pack"
	authUser, authed := s.authenticateGitHTTP(r)

	if isPush && !authed {
		w.Header().Set("WWW-Authenticate", `Basic realm="ProGit Service"`)
		http.Error(w, "Authentication required to push", http.StatusUnauthorized)
		return
	}
	if !isPush && repo.Visibility != "public" && !authed {
		w.Header().Set("WWW-Authenticate", `Basic realm="ProGit Service"`)
		http.Error(w, "Authentication required for private repository", http.StatusUnauthorized)
		return
	}

	switch action {
	case "info/refs":
		service := r.URL.Query().Get("service")
		if service != "git-upload-pack" && service != "git-receive-pack" {
			http.Error(w, "unsupported git service", http.StatusBadRequest)
			return
		}
		serviceClean := strings.TrimPrefix(service, "git-")
		cmd := exec.CommandContext(r.Context(), "git", "-c", "maintenance.autoDetach=false", "-c", "gc.autoDetach=false",
			serviceClean, "--stateless-rpc", "--advertise-refs", ".")
		cmd.Dir = repo.StoragePath
		out, err := cmd.Output()
		if err != nil {
			http.Error(w, "failed advertising git refs: "+err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", fmt.Sprintf("application/x-git-%s-advertisement", serviceClean))
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(packetWrite(fmt.Sprintf("# service=%s\n", service)))
		_, _ = w.Write([]byte("0000"))
		_, _ = w.Write(out)

	case "git-upload-pack", "git-receive-pack":
		defer r.Body.Close()
		var reqBody io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, "invalid gzip body", http.StatusBadRequest)
				return
			}
			defer gz.Close()
			reqBody = gz
		}

		subcmd := strings.TrimPrefix(action, "git-")
		w.Header().Set("Content-Type", fmt.Sprintf("application/x-git-%s-result", subcmd))
		w.Header().Set("Cache-Control", "no-cache")

		cmd := exec.CommandContext(r.Context(), "git", "-c", "maintenance.autoDetach=false", "-c", "gc.autoDetach=false",
			subcmd, "--stateless-rpc", repo.StoragePath)
		cmd.Dir = repo.StoragePath
		cmd.Stdin = reqBody
		cmd.Stdout = w
		if err := cmd.Run(); err != nil {
			return
		}

		if subcmd == "receive-pack" {
			shaBytes, _ := runGit(r.Context(), repo.StoragePath, "rev-parse", "refs/heads/"+repo.DefaultBranch)
			commitSHA := strings.TrimSpace(string(shaBytes))
			_ = s.store.UpdateGitRepo(r.Context(), repo)
			pusher := authUser
			if pusher == "" {
				pusher = "git-user"
			}
			s.NotifyPush(r.Context(), repo, repo.DefaultBranch, commitSHA, pusher)
		}

	case "HEAD":
		w.Header().Set("Content-Type", "text/plain")
		http.ServeFile(w, r, filepath.Join(repo.StoragePath, "HEAD"))

	default:
		http.NotFound(w, r)
	}
}

// -------------------------------------------------------------
// Starter Templates (Container-Ready for ProCloud Build & Deploy)
// -------------------------------------------------------------

func starterTemplateFiles(repoName, desc, tmpl string) map[string]string {
	if desc == "" {
		desc = fmt.Sprintf("ProGit repository hosted in ProCloud Git Service.")
	}
	readme := fmt.Sprintf("# %s\n\n%s\n\nHosted by **ProCloud Git Service (ProGit)**.\n", repoName, desc)
	files := map[string]string{
		"README.md":  readme,
		".gitignore": "bin/\ndist/\nnode_modules/\n__pycache__/\n*.log\n",
	}

	switch tmpl {
	case "node":
		files["package.json"] = fmt.Sprintf("{\n  \"name\": \"%s\",\n  \"version\": \"1.0.0\",\n  \"main\": \"server.js\",\n  \"scripts\": { \"start\": \"node server.js\" }\n}\n", repoName)
		files["server.js"] = fmt.Sprintf("const http = require('http');\nconst server = http.createServer((req, res) => {\n  res.writeHead(200, {'Content-Type': 'application/json'});\n  res.end(JSON.stringify({ service: '%s', status: 'running', source: 'ProGit' }));\n});\nserver.listen(8080, () => console.log('%s listening on 8080'));\n", repoName, repoName)
		files["Containerfile"] = "FROM docker.io/library/node:22-alpine\nWORKDIR /app\nCOPY . .\nEXPOSE 8080\nCMD [\"node\", \"server.js\"]\n"
	case "python":
		files["app.py"] = fmt.Sprintf("from http.server import HTTPServer, BaseHTTPRequestHandler\nimport json\n\nclass Handler(BaseHTTPRequestHandler):\n    def do_GET(self):\n        self.send_response(200)\n        self.send_header('Content-Type', 'application/json')\n        self.end_headers()\n        self.wfile.write(json.dumps({'service': '%s', 'runtime': 'python', 'vcs': 'progit'}).encode())\n\nHTTPServer(('0.0.0.0', 8080), Handler).serve_forever()\n", repoName)
		files["Containerfile"] = "FROM docker.io/library/python:3.11-alpine\nWORKDIR /app\nCOPY . .\nEXPOSE 8080\nCMD [\"python\", \"app.py\"]\n"
	case "go":
		files["main.go"] = fmt.Sprintf("package main\n\nimport (\n\t\"fmt\"\n\t\"net/http\"\n)\n\nfunc main() {\n\thttp.HandleFunc(\"/\", func(w http.ResponseWriter, r *http.Request) {\n\t\tfmt.Fprintf(w, \"Hello from %s hosted on ProCloud ProGit!\\n\")\n\t})\n\thttp.ListenAndServe(\":8080\", nil)\n}\n", repoName)
		files["Containerfile"] = "FROM docker.io/library/golang:alpine AS build\nWORKDIR /src\nCOPY . .\nRUN go build -o /app/server main.go\nFROM docker.io/library/alpine:latest\nCOPY --from=build /app/server /server\nEXPOSE 8080\nCMD [\"/server\"]\n"
	case "nginx":
		files["index.html"] = fmt.Sprintf("<!DOCTYPE html><html><head><title>%s</title></head><body><h1>%s</h1><p>Deployed from ProCloud Git Service (ProGit)</p></body></html>\n", repoName, repoName)
		files["Containerfile"] = "FROM docker.io/library/nginx:alpine\nCOPY index.html /usr/share/nginx/html/index.html\nEXPOSE 80\n"
	}
	return files
}
