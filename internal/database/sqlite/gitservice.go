package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"procloud.io/procloud/pkg/protocol"
)

// -------------------------------------------------------------
// ProGit Git Service Repository Operations
// -------------------------------------------------------------

func (r *Repository) CreateGitRepo(ctx context.Context, repo *protocol.GitRepository) error {
	labelsBytes, _ := json.Marshal(repo.Labels)
	if len(labelsBytes) == 0 {
		labelsBytes = []byte("{}")
	}
	autoDeploy := 0
	if repo.AutoDeploy {
		autoDeploy = 1
	}
	synced := 0
	if repo.SyncedWithProGit {
		synced = 1
	}
	query := `
		INSERT INTO git_repositories (
			id, tenant_id, owner, name, full_name, description, visibility,
			default_branch, storage_path, labels_json, auto_deploy, synced_progit_oss,
			created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	_, err := r.db.sqlDB.ExecContext(ctx, query,
		repo.ID, repo.TenantID, repo.Owner, repo.Name, repo.FullName, repo.Description, repo.Visibility,
		repo.DefaultBranch, repo.StoragePath, string(labelsBytes), autoDeploy, synced,
		repo.CreatedBy, repo.CreatedAt, repo.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed inserting git_repository: %w", err)
	}
	return nil
}

func scanGitRepo(scanner interface{ Scan(...any) error }) (*protocol.GitRepository, error) {
	repo := &protocol.GitRepository{}
	var labelsJSON string
	var autoDeploy, synced int
	err := scanner.Scan(
		&repo.ID, &repo.TenantID, &repo.Owner, &repo.Name, &repo.FullName,
		&repo.Description, &repo.Visibility, &repo.DefaultBranch, &repo.StoragePath,
		&labelsJSON, &autoDeploy, &synced, &repo.CreatedBy, &repo.CreatedAt, &repo.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	repo.AutoDeploy = autoDeploy == 1
	repo.SyncedWithProGit = synced == 1
	repo.Labels = make(map[string]string)
	if labelsJSON != "" {
		_ = json.Unmarshal([]byte(labelsJSON), &repo.Labels)
	}
	return repo, nil
}

func (r *Repository) GetGitRepoByID(ctx context.Context, id string) (*protocol.GitRepository, error) {
	row := r.db.sqlDB.QueryRowContext(ctx, `
		SELECT id, tenant_id, owner, name, full_name, description, visibility,
		       default_branch, storage_path, labels_json, auto_deploy, synced_progit_oss,
		       created_by, created_at, updated_at
		FROM git_repositories WHERE id = ?
	`, id)
	repo, err := scanGitRepo(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("git repository %s not found", id)
		}
		return nil, fmt.Errorf("querying git repository: %w", err)
	}
	return repo, nil
}

func (r *Repository) GetGitRepoByFullName(ctx context.Context, owner, name string) (*protocol.GitRepository, error) {
	row := r.db.sqlDB.QueryRowContext(ctx, `
		SELECT id, tenant_id, owner, name, full_name, description, visibility,
		       default_branch, storage_path, labels_json, auto_deploy, synced_progit_oss,
		       created_by, created_at, updated_at
		FROM git_repositories WHERE lower(owner) = lower(?) AND lower(name) = lower(?)
	`, owner, name)
	repo, err := scanGitRepo(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("git repository %s/%s not found", owner, name)
		}
		return nil, fmt.Errorf("querying git repository by full name: %w", err)
	}
	return repo, nil
}

func (r *Repository) ListGitRepos(ctx context.Context, tenantID string) ([]*protocol.GitRepository, error) {
	rows, err := r.db.sqlDB.QueryContext(ctx, `
		SELECT id, tenant_id, owner, name, full_name, description, visibility,
		       default_branch, storage_path, labels_json, auto_deploy, synced_progit_oss,
		       created_by, created_at, updated_at
		FROM git_repositories
		WHERE (? = '' OR tenant_id = ? OR visibility = 'public')
		ORDER BY updated_at DESC, created_at DESC
	`, tenantID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("querying git repositories: %w", err)
	}
	defer rows.Close()

	var repos []*protocol.GitRepository
	for rows.Next() {
		repo, err := scanGitRepo(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning git repository: %w", err)
		}
		repos = append(repos, repo)
	}
	return repos, nil
}

func (r *Repository) UpdateGitRepo(ctx context.Context, repo *protocol.GitRepository) error {
	labelsBytes, _ := json.Marshal(repo.Labels)
	if len(labelsBytes) == 0 {
		labelsBytes = []byte("{}")
	}
	autoDeploy := 0
	if repo.AutoDeploy {
		autoDeploy = 1
	}
	synced := 0
	if repo.SyncedWithProGit {
		synced = 1
	}
	repo.UpdatedAt = time.Now()
	_, err := r.db.sqlDB.ExecContext(ctx, `
		UPDATE git_repositories
		SET description = ?, visibility = ?, default_branch = ?, labels_json = ?,
		    auto_deploy = ?, synced_progit_oss = ?, updated_at = ?
		WHERE id = ?
	`, repo.Description, repo.Visibility, repo.DefaultBranch, string(labelsBytes),
		autoDeploy, synced, repo.UpdatedAt, repo.ID,
	)
	return err
}

func (r *Repository) DeleteGitRepo(ctx context.Context, id string) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `DELETE FROM git_repositories WHERE id = ?`, id)
	return err
}

// -------------------------------------------------------------
// ProGit Webhooks
// -------------------------------------------------------------

func (r *Repository) CreateGitWebhook(ctx context.Context, hook *protocol.GitWebhook) error {
	active := 0
	if hook.Active {
		active = 1
	}
	_, err := r.db.sqlDB.ExecContext(ctx, `
		INSERT INTO git_webhooks (id, repo_id, url, secret, events, active, last_status, last_triggered_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, hook.ID, hook.RepoID, hook.URL, hook.Secret, hook.Events, active, hook.LastStatus, hook.LastTriggeredAt, hook.CreatedAt)
	return err
}

func (r *Repository) GetGitWebhook(ctx context.Context, id string) (*protocol.GitWebhook, error) {
	row := r.db.sqlDB.QueryRowContext(ctx, `
		SELECT id, repo_id, url, secret, events, active, last_status, last_triggered_at, created_at
		FROM git_webhooks WHERE id = ?
	`, id)
	h := &protocol.GitWebhook{}
	var active int
	var lastTrig sql.NullTime
	if err := row.Scan(&h.ID, &h.RepoID, &h.URL, &h.Secret, &h.Events, &active, &h.LastStatus, &lastTrig, &h.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("webhook %s not found", id)
		}
		return nil, err
	}
	h.Active = active == 1
	if lastTrig.Valid {
		t := lastTrig.Time
		h.LastTriggeredAt = &t
	}
	return h, nil
}

func (r *Repository) ListGitWebhooks(ctx context.Context, repoID string) ([]*protocol.GitWebhook, error) {
	rows, err := r.db.sqlDB.QueryContext(ctx, `
		SELECT id, repo_id, url, secret, events, active, last_status, last_triggered_at, created_at
		FROM git_webhooks WHERE repo_id = ? ORDER BY created_at DESC
	`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hooks []*protocol.GitWebhook
	for rows.Next() {
		h := &protocol.GitWebhook{}
		var active int
		var lastTrig sql.NullTime
		if err := rows.Scan(&h.ID, &h.RepoID, &h.URL, &h.Secret, &h.Events, &active, &h.LastStatus, &lastTrig, &h.CreatedAt); err != nil {
			return nil, err
		}
		h.Active = active == 1
		if lastTrig.Valid {
			t := lastTrig.Time
			h.LastTriggeredAt = &t
		}
		hooks = append(hooks, h)
	}
	return hooks, nil
}

func (r *Repository) UpdateGitWebhookDelivery(ctx context.Context, id string, status int, triggeredAt time.Time) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `
		UPDATE git_webhooks SET last_status = ?, last_triggered_at = ? WHERE id = ?
	`, status, triggeredAt, id)
	return err
}

func (r *Repository) DeleteGitWebhook(ctx context.Context, id string) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `DELETE FROM git_webhooks WHERE id = ?`, id)
	return err
}

// -------------------------------------------------------------
// ProGit Personal Access Tokens (PAT)
// -------------------------------------------------------------

func (r *Repository) CreateGitToken(ctx context.Context, token *protocol.GitToken) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `
		INSERT INTO git_tokens (id, user_id, username, name, token_prefix, token_hash, scopes, last_used_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, token.ID, token.UserID, token.Username, token.Name, token.TokenPrefix, token.TokenHash, token.Scopes, token.LastUsedAt, token.CreatedAt)
	return err
}

func (r *Repository) GetGitTokenByHash(ctx context.Context, tokenHash string) (*protocol.GitToken, error) {
	row := r.db.sqlDB.QueryRowContext(ctx, `
		SELECT id, user_id, username, name, token_prefix, token_hash, scopes, last_used_at, created_at
		FROM git_tokens WHERE token_hash = ?
	`, tokenHash)
	t := &protocol.GitToken{}
	var lastUsed sql.NullTime
	if err := row.Scan(&t.ID, &t.UserID, &t.Username, &t.Name, &t.TokenPrefix, &t.TokenHash, &t.Scopes, &lastUsed, &t.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("token not found")
		}
		return nil, err
	}
	if lastUsed.Valid {
		lu := lastUsed.Time
		t.LastUsedAt = &lu
	}
	return t, nil
}

func (r *Repository) ListGitTokensByUser(ctx context.Context, userID string) ([]*protocol.GitToken, error) {
	rows, err := r.db.sqlDB.QueryContext(ctx, `
		SELECT id, user_id, username, name, token_prefix, token_hash, scopes, last_used_at, created_at
		FROM git_tokens WHERE user_id = ? ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tokens []*protocol.GitToken
	for rows.Next() {
		t := &protocol.GitToken{}
		var lastUsed sql.NullTime
		if err := rows.Scan(&t.ID, &t.UserID, &t.Username, &t.Name, &t.TokenPrefix, &t.TokenHash, &t.Scopes, &lastUsed, &t.CreatedAt); err != nil {
			return nil, err
		}
		if lastUsed.Valid {
			lu := lastUsed.Time
			t.LastUsedAt = &lu
		}
		tokens = append(tokens, t)
	}
	return tokens, nil
}

func (r *Repository) UpdateGitTokenLastUsed(ctx context.Context, id string, usedAt time.Time) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `UPDATE git_tokens SET last_used_at = ? WHERE id = ?`, usedAt, id)
	return err
}

func (r *Repository) DeleteGitToken(ctx context.Context, id string) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `DELETE FROM git_tokens WHERE id = ?`, id)
	return err
}
