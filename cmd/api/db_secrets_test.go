package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

func TestAutoStoreDatabasePasswordsInSecrets(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test_db_secrets.db")
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockRuntime := podman.NewMockRuntime()

	// Pre-existing standalone Redis container (not created via API)
	ctx := context.Background()
	_, err = mockRuntime.RunContainer(ctx, podman.RunOptions{
		Name:   "redis-cache-legacy",
		Image:  "docker.io/redis/redis-stack:latest",
		Env:    map[string]string{"REDIS_ARGS": "--requirepass legacyredis99"},
		Detach: true,
	})
	if err != nil {
		t.Fatalf("RunContainer pre-existing: %v", err)
	}

	// Pre-existing DBaaS cluster row in SQLite without its Podman secret
	_ = repo.CreateTenant(ctx, &protocol.Tenant{
		ID:        "tnt-default",
		Name:      "Default Organization",
		Slug:      "default-org",
		Plan:      "enterprise",
		Status:    "active",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	})
	_ = repo.CreateDBCluster(ctx, &protocol.DBCluster{
		ID:           "db-preexisting-1",
		TenantID:     "tnt-default",
		Name:         "legacy-pg",
		Engine:       "postgresql",
		Version:      "16-alpine",
		Topology:     "single",
		NodeCount:    1,
		Status:       "running",
		DatabaseName: "appdb",
		Username:     "postgres",
		SecretName:   "dbaas-legacy-pg-postgresql",
		NetworkName:  "procloud-db-net",
		Port:         5432,
		CreatedBy:    "admin",
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	})

	server := NewServer(db, repo, mockRuntime)
	admin, _ := server.authSvc.CreateUserWithOrg(ctx, "secadmin", "secadmin@procloud.local", "AdminPass123!", protocol.RoleSuperAdmin, "tnt-default", "Sec Admin")
	token, _, _ := server.authSvc.Login(ctx, admin.Username, "AdminPass123!")

	// 1. Listing secrets triggers sync for pre-existing DBaaS cluster & standalone DB container
	reqList := httptest.NewRequest("GET", "/api/v1/podman/secrets", nil)
	reqList.Header.Set("Authorization", "Bearer "+token)
	recList := httptest.NewRecorder()
	server.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/podman/secrets returned %d: %s", recList.Code, recList.Body.String())
	}

	var secrets []podman.SecretSummary
	if err := json.Unmarshal(recList.Body.Bytes(), &secrets); err != nil {
		t.Fatalf("decode secrets: %v", err)
	}
	byName := make(map[string]podman.SecretSummary)
	for _, s := range secrets {
		byName[s.Name] = s
	}

	if _, ok := byName["dbaas-legacy-pg-postgresql"]; !ok {
		t.Fatalf("expected pre-existing DBaaS cluster secret dbaas-legacy-pg-postgresql in %v", secrets)
	}
	if _, ok := byName["db-redis-cache-legacy-redis"]; !ok {
		t.Fatalf("expected pre-existing container secret db-redis-cache-legacy-redis in %v", secrets)
	}

	redisSec, err := mockRuntime.InspectSecret(ctx, "db-redis-cache-legacy-redis", true)
	if err != nil || redisSec.SecretData != "legacyredis99" {
		t.Fatalf("expected redis password legacyredis99, got err=%v sec=%+v", err, redisSec)
	}

	// 2. Launching a PostgreSQL container via POST /api/v1/containers auto-creates its Secret
	body, _ := json.Marshal(podman.RunOptions{
		Name:  "app-pg-db",
		Image: "docker.io/library/postgres:16-alpine",
		Env:   map[string]string{"POSTGRES_USER": "app", "POSTGRES_PASSWORD": "AppPgPassword!42"},
	})
	reqRun := httptest.NewRequest("POST", "/api/v1/containers", bytes.NewReader(body))
	reqRun.Header.Set("Authorization", "Bearer "+token)
	reqRun.Header.Set("Content-Type", "application/json")
	recRun := httptest.NewRecorder()
	server.ServeHTTP(recRun, reqRun)
	if recRun.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/containers returned %d: %s", recRun.Code, recRun.Body.String())
	}

	var runResp map[string]string
	_ = json.Unmarshal(recRun.Body.Bytes(), &runResp)
	if runResp["secret_name"] != "db-app-pg-db-postgresql" {
		t.Fatalf("expected secret_name db-app-pg-db-postgresql, got %+v", runResp)
	}
	pgSec, err := mockRuntime.InspectSecret(ctx, "db-app-pg-db-postgresql", true)
	if err != nil || pgSec.SecretData != "AppPgPassword!42" {
		t.Fatalf("expected AppPgPassword!42 in Podman secret, got err=%v sec=%+v", err, pgSec)
	}

	// 3. Deleting a standalone container secret should prevent immediate re-creation on list refresh
	reqDel := httptest.NewRequest("DELETE", "/api/v1/podman/secrets/db-app-pg-db-postgresql", nil)
	reqDel.Header.Set("Authorization", "Bearer "+token)
	recDel := httptest.NewRecorder()
	server.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE secret returned %d: %s", recDel.Code, recDel.Body.String())
	}

	reqList2 := httptest.NewRequest("GET", "/api/v1/podman/secrets", nil)
	reqList2.Header.Set("Authorization", "Bearer "+token)
	recList2 := httptest.NewRecorder()
	server.ServeHTTP(recList2, reqList2)
	var secrets2 []podman.SecretSummary
	_ = json.Unmarshal(recList2.Body.Bytes(), &secrets2)
	for _, s := range secrets2 {
		if s.Name == "db-app-pg-db-postgresql" {
			t.Fatalf("deleted standalone auto-secret should not be re-created on refresh")
		}
	}
}
