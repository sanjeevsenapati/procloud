package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

func TestPullImageStreamProgressAndError(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pull_stream_test.db")
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	srv := NewServer(db, repo, podman.NewMockRuntime())
	defer srv.lbSvc.StopAllProxies()

	ctx := context.Background()
	admin, _ := srv.authSvc.CreateUserWithOrg(ctx, "pulladmin", "pull@procloud.local", "AdminPass123!", protocol.RoleSuperAdmin, "tnt-default", "Pull Admin")
	token, _, _ := srv.authSvc.Login(ctx, admin.Username, "AdminPass123!")

	// 1. Valid pull streams progress + done events
	payload, _ := json.Marshal(map[string]string{"image": "docker.io/library/redis:alpine"})
	req := httptest.NewRequest("POST", "/api/v1/images/pull/stream", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 SSE stream, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "event: progress") || !strings.Contains(body, "event: done") || !strings.Contains(body, `"percent":100`) {
		t.Fatalf("expected progress and done SSE events, got:\n%s", body)
	}

	// 2. Invalid pull streams progress + error event with detailed registry error
	badPayload, _ := json.Marshal(map[string]string{"image": "invalid/missing:nonexistent"})
	badReq := httptest.NewRequest("POST", "/api/v1/images/pull/stream", bytes.NewReader(badPayload))
	badReq.Header.Set("Authorization", "Bearer "+token)
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	srv.ServeHTTP(badRec, badReq)

	badBody := badRec.Body.String()
	if !strings.Contains(badBody, "event: error") || !strings.Contains(badBody, "manifest unknown") {
		t.Fatalf("expected error SSE event with manifest unknown, got:\n%s", badBody)
	}
}
