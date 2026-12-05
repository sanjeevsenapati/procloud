package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

func TestDBaaSAPIMultiEngineAndRBAC(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test_dbaas_api.db")
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	repo := sqlite.NewRepository(db)
	mockRuntime := podman.NewMockRuntime()
	server := NewServer(db, repo, mockRuntime)
	ctx := context.Background()

	admin, _ := server.authSvc.CreateUserWithOrg(ctx, "dbadmin", "dbadmin@procloud.local", "AdminPass123!", protocol.RoleSuperAdmin, "tnt-default", "DB Admin")
	adminToken, _, _ := server.authSvc.Login(ctx, admin.Username, "AdminPass123!")

	viewer, _ := server.authSvc.CreateUserWithOrg(ctx, "dbviewer", "dbviewer@procloud.local", "ViewerPass123!", protocol.RoleViewer, "tnt-default", "DB Viewer")
	viewerToken, _, _ := server.authSvc.Login(ctx, viewer.Username, "ViewerPass123!")

	// 1. Viewer blocked from creating DB cluster (403)
	reqCreateViewer := httptest.NewRequest("POST", "/api/v1/dbaas/clusters", bytes.NewReader([]byte(`{"name":"blocked-pg","engine":"postgresql"}`)))
	reqCreateViewer.Header.Set("Authorization", "Bearer "+viewerToken)
	reqCreateViewer.Header.Set("Content-Type", "application/json")
	recViewer := httptest.NewRecorder()
	server.ServeHTTP(recViewer, reqCreateViewer)
	if recViewer.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer DB create, got %d", recViewer.Code)
	}

	// 2. Create Multi-Node MySQL Cluster with DNS & L4 LB
	payload, _ := json.Marshal(protocol.CreateDBClusterRequest{
		Name:      "payments-mysql",
		Engine:    "mysql",
		Topology:  "multi-node",
		NodeCount: 2,
		EnableDNS: true,
		EnableLB:  true,
		Labels:    map[string]string{"env": "prod", "app": "payments"},
	})
	reqCreate := httptest.NewRequest("POST", "/api/v1/dbaas/clusters", bytes.NewReader(payload))
	reqCreate.Header.Set("Authorization", "Bearer "+adminToken)
	reqCreate.Header.Set("Content-Type", "application/json")
	recCreate := httptest.NewRecorder()
	server.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", recCreate.Code, recCreate.Body.String())
	}
	var created protocol.DBCluster
	_ = json.NewDecoder(recCreate.Body).Decode(&created)
	if created.NodeCount != 2 || created.Topology != "multi-node" || created.LoadBalancerID == "" || created.DNSEndpoint != "payments-mysql.db.internal" {
		t.Fatalf("unexpected created multi-node MySQL cluster: %+v", created)
	}

	// 3. Scale up to 3 nodes
	scalePayload, _ := json.Marshal(protocol.ScaleDBClusterRequest{NodeCount: 3})
	reqScale := httptest.NewRequest("POST", "/api/v1/dbaas/clusters/"+created.ID+"/scale", bytes.NewReader(scalePayload))
	reqScale.Header.Set("Authorization", "Bearer "+adminToken)
	reqScale.Header.Set("Content-Type", "application/json")
	recScale := httptest.NewRecorder()
	server.ServeHTTP(recScale, reqScale)
	if recScale.Code != http.StatusOK {
		t.Fatalf("scale failed: %d %s", recScale.Code, recScale.Body.String())
	}
	var scaled protocol.DBCluster
	_ = json.NewDecoder(recScale.Body).Decode(&scaled)
	if scaled.NodeCount != 3 || len(scaled.Nodes) != 3 {
		t.Fatalf("expected 3 nodes after scale, got %d", scaled.NodeCount)
	}

	// 4. Trigger Backup & Query
	reqBk := httptest.NewRequest("POST", "/api/v1/dbaas/clusters/"+created.ID+"/backups", nil)
	reqBk.Header.Set("Authorization", "Bearer "+adminToken)
	recBk := httptest.NewRecorder()
	server.ServeHTTP(recBk, reqBk)
	if recBk.Code != http.StatusCreated {
		t.Fatalf("backup expected 201, got %d", recBk.Code)
	}

	reqQ := httptest.NewRequest("POST", "/api/v1/dbaas/clusters/"+created.ID+"/query", bytes.NewReader([]byte(`{"command":"SHOW DATABASES;"}`)))
	reqQ.Header.Set("Authorization", "Bearer "+adminToken)
	recQ := httptest.NewRecorder()
	server.ServeHTTP(recQ, reqQ)
	if recQ.Code != http.StatusOK {
		t.Fatalf("query expected 200, got %d", recQ.Code)
	}

	// 5. Delete cluster
	reqDel := httptest.NewRequest("DELETE", "/api/v1/dbaas/clusters/"+created.ID, nil)
	reqDel.Header.Set("Authorization", "Bearer "+adminToken)
	recDel := httptest.NewRecorder()
	server.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete expected 200, got %d", recDel.Code)
	}
}
