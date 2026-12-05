package dbaas

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"procloud.io/procloud/internal/database/sqlite"
	"procloud.io/procloud/internal/dns"
	"procloud.io/procloud/internal/loadbalancer"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

func setupTestDBaaS(t *testing.T) (*Service, *podman.MockRuntime, func()) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test_dbaas.db")
	db, err := sqlite.Open(sqlite.DefaultConfig(dbPath))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	repo := sqlite.NewRepository(db)
	ctx := context.Background()
	_ = repo.CreateTenant(ctx, &protocol.Tenant{
		ID:        "tnt-default",
		Name:      "Default Organization",
		Slug:      "default-org",
		Plan:      "enterprise",
		Status:    "active",
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	})
	rt := podman.NewMockRuntime()
	svc := NewService(repo, rt)
	svc.SetDNSService(dns.NewService(repo))
	svc.SetLBService(loadbalancer.NewService(repo, rt, t.TempDir()))
	return svc, rt, func() { _ = db.Close() }
}

func TestDBaaSSingleAndMultiNodeLifecycle(t *testing.T) {
	svc, rt, cleanup := setupTestDBaaS(t)
	defer cleanup()
	ctx := context.Background()

	// 1. Supported engines catalog
	engines := svc.ListEngines()
	if len(engines) != 4 {
		t.Fatalf("expected 4 engines (postgresql, mysql, mongodb, redis), got %d", len(engines))
	}

	// 2. Single-node PostgreSQL cluster
	pg, err := svc.CreateCluster(ctx, protocol.CreateDBClusterRequest{
		TenantID:  "tnt-default",
		Name:      "orders-pg",
		Engine:    "postgresql",
		Topology:  "single",
		EnableDNS: true,
		Labels:    map[string]string{"env": "dev", "tier": "db"},
	}, "admin")
	if err != nil {
		t.Fatalf("CreateCluster single pg failed: %v", err)
	}
	if pg.NodeCount != 1 || pg.Topology != "single" || pg.DNSEndpoint != "orders-pg.db.internal" {
		t.Fatalf("unexpected single pg cluster: %+v", pg)
	}

	// Reveal stored secret credentials
	creds, err := svc.RevealCredentials(ctx, pg.ID)
	if err != nil || !strings.HasPrefix(creds["password"].(string), "pc_") {
		t.Fatalf("RevealCredentials unexpected: %v %+v", err, creds)
	}

	// 3. Multi-node MongoDB Replica Set (3 nodes + L4 Load Balancer + DNS)
	mongo, err := svc.CreateCluster(ctx, protocol.CreateDBClusterRequest{
		TenantID:  "tnt-default",
		Name:      "catalog-mongo",
		Engine:    "mongodb",
		Topology:  "multi-node",
		NodeCount: 3,
		EnableLB:  true,
		EnableDNS: true,
	}, "admin")
	if err != nil {
		t.Fatalf("CreateCluster multi-node mongo failed: %v", err)
	}
	if mongo.NodeCount != 3 || len(mongo.Nodes) != 3 || mongo.LoadBalancerID == "" {
		t.Fatalf("unexpected multi-node mongo: count=%d nodes=%d lb=%s", mongo.NodeCount, len(mongo.Nodes), mongo.LoadBalancerID)
	}
	if mongo.Nodes[0].Role != "primary" || mongo.Nodes[1].Role != "replica" || mongo.Nodes[2].Role != "replica" {
		t.Errorf("unexpected node roles: %+v", mongo.Nodes)
	}

	// 4. Promote node-2 to primary
	promoted, err := svc.PromoteNode(ctx, mongo.ID, mongo.Nodes[1].ID)
	if err != nil {
		t.Fatalf("PromoteNode failed: %v", err)
	}
	if promoted.Nodes[1].Role != "primary" || promoted.Nodes[0].Role != "replica" {
		t.Errorf("promotion did not update roles: %+v", promoted.Nodes)
	}

	// 5. Scale single-node PostgreSQL up to 2 nodes (multi-node), then back down to 1
	scaledUp, err := svc.ScaleCluster(ctx, pg.ID, 2)
	if err != nil || scaledUp.NodeCount != 2 || scaledUp.Topology != "multi-node" {
		t.Fatalf("ScaleCluster up failed: err=%v cluster=%+v", err, scaledUp)
	}
	scaledDown, err := svc.ScaleCluster(ctx, pg.ID, 1)
	if err != nil || scaledDown.NodeCount != 1 || scaledDown.Topology != "single" {
		t.Fatalf("ScaleCluster down failed: err=%v cluster=%+v", err, scaledDown)
	}

	// 6. Backup + Diagnostics Query
	bk, err := svc.TriggerBackup(ctx, pg.ID, "manual")
	if err != nil || bk.Status != "completed" {
		t.Fatalf("TriggerBackup failed: %v %+v", err, bk)
	}
	qRes, err := svc.ExecQuery(ctx, pg.ID, "SELECT version();")
	if err != nil || qRes["ok"] != true {
		t.Fatalf("ExecQuery failed: %v %+v", err, qRes)
	}

	// 7. Stop, Start, and Delete Cluster (cascade removing containers & secret)
	if _, err := svc.ControlCluster(ctx, pg.ID, "stop"); err != nil {
		t.Fatalf("stop cluster failed: %v", err)
	}
	if err := svc.DeleteCluster(ctx, pg.ID, true); err != nil {
		t.Fatalf("delete cluster failed: %v", err)
	}
	if _, err := rt.InspectContainer(ctx, "dbaas-orders-pg-node-1"); err == nil {
		t.Errorf("expected container dbaas-orders-pg-node-1 to be removed after DeleteCluster")
	}
}

func TestDBaaSQueryExecutorAllEngines(t *testing.T) {
	svc, _, cleanup := setupTestDBaaS(t)
	defer cleanup()
	ctx := context.Background()

	pg, err := svc.CreateCluster(ctx, protocol.CreateDBClusterRequest{
		TenantID: "tnt-default", Name: "q-pg", Engine: "postgresql", Topology: "single",
	}, "admin")
	if err != nil {
		t.Fatalf("create pg: %v", err)
	}
	res, err := svc.ExecQuery(ctx, pg.ID, "SELECT version();")
	if err != nil || res["ok"] != true || !strings.Contains(res["output"].(string), "PostgreSQL") {
		t.Fatalf("pg SELECT version() unexpected: err=%v res=%+v", err, res)
	}
	if _, err := svc.ExecQuery(ctx, pg.ID, "CREATE TABLE items (id INT, name TEXT);"); err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}
	if _, err := svc.ExecQuery(ctx, pg.ID, "INSERT INTO items VALUES (1, 'widget');"); err != nil {
		t.Fatalf("INSERT failed: %v", err)
	}
	sel, err := svc.ExecQuery(ctx, pg.ID, "SELECT * FROM items;")
	if err != nil || sel["ok"] != true || !strings.Contains(sel["output"].(string), "widget") {
		t.Fatalf("SELECT * FROM items unexpected: err=%v sel=%+v", err, sel)
	}

	my, err := svc.CreateCluster(ctx, protocol.CreateDBClusterRequest{
		TenantID: "tnt-default", Name: "q-mysql", Engine: "mysql", Topology: "single",
	}, "admin")
	if err != nil {
		t.Fatalf("create mysql: %v", err)
	}
	mRes, err := svc.ExecQuery(ctx, my.ID, "SHOW DATABASES;")
	if err != nil || mRes["ok"] != true || !strings.Contains(mRes["output"].(string), my.DatabaseName) {
		t.Fatalf("mysql SHOW DATABASES unexpected: err=%v res=%+v", err, mRes)
	}

	mg, err := svc.CreateCluster(ctx, protocol.CreateDBClusterRequest{
		TenantID: "tnt-default", Name: "q-mongo", Engine: "mongodb", Topology: "multi-node", NodeCount: 3,
	}, "admin")
	if err != nil {
		t.Fatalf("create mongo: %v", err)
	}
	mgRes, err := svc.ExecQuery(ctx, mg.ID, "rs.status()")
	if err != nil || mgRes["ok"] != true || !strings.Contains(mgRes["output"].(string), "PRIMARY") {
		t.Fatalf("mongo rs.status() unexpected: err=%v res=%+v", err, mgRes)
	}

	rd, err := svc.CreateCluster(ctx, protocol.CreateDBClusterRequest{
		TenantID: "tnt-default", Name: "q-redis", Engine: "redis", Topology: "multi-node", NodeCount: 3,
	}, "admin")
	if err != nil {
		t.Fatalf("create redis: %v", err)
	}
	if pRes, err := svc.ExecQuery(ctx, rd.ID, "PING"); err != nil || pRes["output"] != "PONG" {
		t.Fatalf("redis PING unexpected: err=%v res=%+v", err, pRes)
	}
	if _, err := svc.ExecQuery(ctx, rd.ID, `SET greeting "hello procloud"`); err != nil {
		t.Fatalf("redis SET failed: %v", err)
	}
	if gRes, err := svc.ExecQuery(ctx, rd.ID, "GET greeting"); err != nil || gRes["output"] != `"hello procloud"` {
		t.Fatalf("redis GET unexpected: err=%v res=%+v", err, gRes)
	}
	if infoRes, err := svc.ExecQuery(ctx, rd.ID, "INFO replication"); err != nil || !strings.Contains(infoRes["output"].(string), "connected_slaves:2") {
		t.Fatalf("redis INFO unexpected: err=%v res=%+v", err, infoRes)
	}

	// Stopped cluster returns ok=false cleanly
	if _, err := svc.ControlCluster(ctx, rd.ID, "stop"); err != nil {
		t.Fatalf("stop redis failed: %v", err)
	}
	stoppedRes, err := svc.ExecQuery(ctx, rd.ID, "PING")
	if err != nil || stoppedRes["ok"] != false {
		t.Fatalf("expected ok=false when cluster is stopped, got err=%v res=%+v", err, stoppedRes)
	}
}

func TestDBaaSSyncMissingSecretsAndRecovery(t *testing.T) {
	svc, rt, cleanup := setupTestDBaaS(t)
	defer cleanup()
	ctx := context.Background()

	pg, err := svc.CreateCluster(ctx, protocol.CreateDBClusterRequest{
		TenantID: "tnt-default",
		Name:     "sync-pg",
		Engine:   "postgresql",
		Password: "CustomPGSecret99!",
		Topology: "single",
	}, "admin")
	if err != nil {
		t.Fatalf("CreateCluster failed: %v", err)
	}

	sec, err := rt.InspectSecret(ctx, pg.SecretName, true)
	if err != nil || sec.SecretData != "CustomPGSecret99!" {
		t.Fatalf("expected initial secret stored with custom password, got err=%v sec=%+v", err, sec)
	}
	if sec.Labels["type"] != "database-password" || sec.Labels["managed-by"] != "procloud-dbaas" {
		t.Fatalf("unexpected secret labels: %+v", sec.Labels)
	}

	// Simulate missing secret (e.g., Podman reset or cluster created earlier without secret)
	if err := rt.RemoveSecret(ctx, pg.SecretName); err != nil {
		t.Fatalf("RemoveSecret failed: %v", err)
	}

	syncedCount, err := svc.SyncDatabaseSecrets(ctx)
	if err != nil || syncedCount != 1 {
		t.Fatalf("SyncDatabaseSecrets expected syncedCount=1, got count=%d err=%v", syncedCount, err)
	}

	restored, err := rt.InspectSecret(ctx, pg.SecretName, true)
	if err != nil || restored.SecretData != "CustomPGSecret99!" {
		t.Fatalf("expected SyncDatabaseSecrets to recover password from container env, got err=%v restored=%+v", err, restored)
	}
}
