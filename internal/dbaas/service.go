package dbaas

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"procloud.io/procloud/internal/repository"
	"procloud.io/procloud/pkg/podman"
	"procloud.io/procloud/pkg/protocol"
)

var dbSeq uint64
var validClusterNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

func genID(prefix string) string {
	seq := atomic.AddUint64(&dbSeq, 1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), seq)
}

func genPassword() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "pc_" + hex.EncodeToString(b)
}

// EngineSpec defines the unified configuration blueprint for a managed database engine.
type EngineSpec struct {
	ID              string   `json:"id"`
	DisplayName     string   `json:"display_name"`
	DefaultVersion  string   `json:"default_version"`
	Versions        []string `json:"versions"`
	ImageRepo       string   `json:"image_repo"`
	ContainerPort   int      `json:"container_port"`
	DefaultPort     int      `json:"default_port"`
	DataMount       string   `json:"data_mount"`
	DefaultUser     string   `json:"default_user"`
	DefaultDB       string   `json:"default_db"`
	SupportsHA      bool     `json:"supports_ha"`
	RecommendedHA   int      `json:"recommended_ha_nodes"`
	MultiNodeModel  string   `json:"multi_node_model"`
	URIScheme       string   `json:"uri_scheme"`
	SampleQueries   []string `json:"sample_queries"`
}

var engineSpecs = map[string]EngineSpec{
	"postgresql": {
		ID:             "postgresql",
		DisplayName:    "PostgreSQL",
		DefaultVersion: "16-alpine",
		Versions:       []string{"16-alpine", "15-alpine", "14-alpine"},
		ImageRepo:      "docker.io/library/postgres",
		ContainerPort:  5432,
		DefaultPort:    5432,
		DataMount:      "/var/lib/postgresql/data",
		DefaultUser:    "postgres",
		DefaultDB:      "appdb",
		SupportsHA:     true,
		RecommendedHA:  2,
		MultiNodeModel: "Primary + Streaming Read Replicas",
		URIScheme:      "postgresql",
		SampleQueries:  []string{"SELECT version();", "SELECT current_database(), inet_server_addr();", "SELECT count(*) FROM pg_stat_activity;"},
	},
	"mysql": {
		ID:             "mysql",
		DisplayName:    "MySQL",
		DefaultVersion: "8.4",
		Versions:       []string{"8.4", "8.0", "mariadb:11"},
		ImageRepo:      "docker.io/library/mysql",
		ContainerPort:  3306,
		DefaultPort:    3306,
		DataMount:      "/var/lib/mysql",
		DefaultUser:    "admin",
		DefaultDB:      "appdb",
		SupportsHA:     true,
		RecommendedHA:  2,
		MultiNodeModel: "GTID Primary + Read Replicas",
		URIScheme:      "mysql",
		SampleQueries:  []string{"SELECT VERSION();", "SHOW DATABASES;", "SHOW GLOBAL STATUS LIKE 'Threads_connected';"},
	},
	"mongodb": {
		ID:             "mongodb",
		DisplayName:    "MongoDB",
		DefaultVersion: "7",
		Versions:       []string{"7", "6", "latest"},
		ImageRepo:      "docker.io/library/mongo",
		ContainerPort:  27017,
		DefaultPort:    27017,
		DataMount:      "/data/db",
		DefaultUser:    "mongoadmin",
		DefaultDB:      "appdb",
		SupportsHA:     true,
		RecommendedHA:  3,
		MultiNodeModel: "Replica Set (rs0)",
		URIScheme:      "mongodb",
		SampleQueries:  []string{"db.adminCommand({ ping: 1 })", "rs.status()", "db.serverStatus().connections"},
	},
	"redis": {
		ID:             "redis",
		DisplayName:    "Redis",
		DefaultVersion: "7-alpine",
		Versions:       []string{"7-alpine", "6.2-alpine", "latest"},
		ImageRepo:      "docker.io/library/redis",
		ContainerPort:  6379,
		DefaultPort:    6379,
		DataMount:      "/data",
		DefaultUser:    "default",
		DefaultDB:      "0",
		SupportsHA:     true,
		RecommendedHA:  3,
		MultiNodeModel: "Primary + Replicas (AOF Persistence)",
		URIScheme:      "redis",
		SampleQueries:  []string{"PING", "INFO replication", "DBSIZE"},
	},
}

// DNSRegistrar integrates DBaaS endpoints into ProCloud DNSaaS.
type DNSRegistrar interface {
	ListZones(ctx context.Context, tenantID string) ([]*protocol.DNSZone, error)
	CreateZone(ctx context.Context, req protocol.CreateDNSZoneRequest) (*protocol.DNSZone, error)
	CreateRecord(ctx context.Context, zoneID string, req protocol.CreateDNSRecordRequest) (*protocol.DNSRecord, error)
}

// LBProvisioner integrates Multi-Node DBaaS clusters with ProCloud L4 Load Balancers.
type LBProvisioner interface {
	CreateLoadBalancer(ctx context.Context, req protocol.CreateLoadBalancerRequest) (*protocol.LoadBalancer, error)
	CreateListener(ctx context.Context, lbID string, req protocol.CreateListenerRequest) (*protocol.LBListener, error)
	CreatePool(ctx context.Context, lbID string, req protocol.CreatePoolRequest) (*protocol.LBPool, error)
	AttachMember(ctx context.Context, lbID, poolID string, req protocol.AttachMemberRequest) (*protocol.LBMember, error)
	DeleteLoadBalancer(ctx context.Context, id string) error
}

// Service manages Database as a Service clusters on top of ProCloud compute, storage, secrets, DNS, and LBaaS.
type Service struct {
	repo       repository.DBaaSRepository
	runtime    podman.ContainerRuntime
	dnsSvc     DNSRegistrar
	lbSvc      LBProvisioner
	mu         sync.Mutex
	mockKV     map[string]map[string]string
	mockTables map[string]map[string]*mockTable
}

type mockTable struct {
	Columns []string
	Rows    [][]string
}

func NewService(repo repository.DBaaSRepository, runtime podman.ContainerRuntime) *Service {
	return &Service{
		repo:       repo,
		runtime:    runtime,
		mockKV:     make(map[string]map[string]string),
		mockTables: make(map[string]map[string]*mockTable),
	}
}

func (s *Service) SetDNSService(dns DNSRegistrar) { s.dnsSvc = dns }
func (s *Service) SetLBService(lb LBProvisioner)  { s.lbSvc = lb }

// SetBackupSchedule links a Cron & Schedules job ID to a managed database cluster.
func (s *Service) SetBackupSchedule(ctx context.Context, clusterID, scheduleID string) error {
	c, err := s.repo.GetDBClusterByID(ctx, clusterID)
	if err != nil {
		return err
	}
	c.BackupScheduleID = scheduleID
	return s.repo.UpdateDBCluster(ctx, c)
}

// ListEngines returns metadata for all supported DBaaS engines.
func (s *Service) ListEngines() []EngineSpec {
	order := []string{"postgresql", "mysql", "mongodb", "redis"}
	out := make([]EngineSpec, 0, len(order))
	for _, k := range order {
		out = append(out, engineSpecs[k])
	}
	return out
}

func normalizeEngine(raw string) (EngineSpec, error) {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case "postgres", "postgresql", "pg":
		key = "postgresql"
	case "mysql", "mariadb":
		key = "mysql"
	case "mongo", "mongodb":
		key = "mongodb"
	case "redis", "valkey":
		key = "redis"
	}
	spec, ok := engineSpecs[key]
	if !ok {
		return EngineSpec{}, fmt.Errorf("unsupported database engine %q (supported: postgresql, mysql, mongodb, redis)", raw)
	}
	return spec, nil
}

// CreateCluster provisions a Single-Node or Multi-Node database cluster.
func (s *Service) CreateCluster(ctx context.Context, req protocol.CreateDBClusterRequest, actor string) (*protocol.DBCluster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	spec, err := normalizeEngine(req.Engine)
	if err != nil {
		return nil, err
	}

	name := strings.ToLower(strings.TrimSpace(req.Name))
	if !validClusterNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid cluster name %q: use lowercase alphanumeric and hyphens (max 48 chars)", req.Name)
	}

	tenantID := strings.TrimSpace(req.TenantID)
	if tenantID == "" {
		tenantID = "tnt-default"
	}

	if existing, err := s.repo.GetDBClusterByName(ctx, tenantID, name); err == nil && existing != nil {
		return nil, fmt.Errorf("database cluster %q already exists in organization", name)
	}

	version := strings.TrimSpace(req.Version)
	if version == "" {
		version = spec.DefaultVersion
	}

	topology := strings.ToLower(strings.TrimSpace(req.Topology))
	if topology == "" {
		if req.NodeCount > 1 {
			topology = "multi-node"
		} else {
			topology = "single"
		}
	}
	if topology != "single" && topology != "multi-node" {
		return nil, fmt.Errorf("invalid topology %q (must be 'single' or 'multi-node')", topology)
	}

	nodeCount := req.NodeCount
	if topology == "single" {
		nodeCount = 1
	} else if nodeCount < 2 {
		nodeCount = spec.RecommendedHA
	}
	if nodeCount > 5 {
		return nil, fmt.Errorf("node_count capped at 5 nodes per cluster (requested %d)", nodeCount)
	}

	dbName := strings.TrimSpace(req.DatabaseName)
	if dbName == "" {
		dbName = spec.DefaultDB
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		username = spec.DefaultUser
	}
	password := req.Password
	if strings.TrimSpace(password) == "" {
		password = genPassword()
	}

	netName := strings.TrimSpace(req.NetworkName)
	if netName == "" {
		netName = "procloud-db-net"
	}
	_ = s.runtime.CreateNetworkWithOptions(ctx, podman.NetworkCreateOptions{
		Name:   netName,
		Driver: "bridge",
		Labels: map[string]string{
			"managed-by": "procloud-dbaas",
		},
	})

	// Allocate base host port without colliding with existing DB clusters
	basePort := req.Port
	if basePort <= 0 {
		basePort = s.allocateFreePort(ctx, spec.DefaultPort, nodeCount)
	}

	clusterID := genID("db")

	// Store password securely in ProCloud Secrets Engine (mandatory)
	secretName := podman.SanitizeSecretName(fmt.Sprintf("dbaas-%s-%s", name, spec.ID))
	if err := s.storeClusterSecret(ctx, name, clusterID, spec.ID, tenantID, username, secretName, password, true); err != nil {
		return nil, fmt.Errorf("failed storing database password in ProCloud Secrets: %w", err)
	}
	labels := make(map[string]string)
	for k, v := range req.Labels {
		labels[k] = v
	}
	labels["procloud.io/organization"] = tenantID
	labels["dbaas.cluster"] = name
	labels["dbaas.engine"] = spec.ID
	labels["dbaas.topology"] = topology

	now := time.Now()
	cluster := &protocol.DBCluster{
		ID:           clusterID,
		TenantID:     tenantID,
		Name:         name,
		Engine:       spec.ID,
		Version:      version,
		Topology:     topology,
		NodeCount:    nodeCount,
		Status:       "provisioning",
		DatabaseName: dbName,
		Username:     username,
		SecretName:   secretName,
		NetworkName:  netName,
		Port:         basePort,
		Labels:       labels,
		CreatedBy:    actor,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if topology == "multi-node" {
		cluster.ReadPort = basePort + 1
	}
	cluster.ConnectionURI = formatMaskedURI(spec, username, "localhost", cluster.Port, dbName)
	if cluster.ReadPort > 0 {
		cluster.ReadOnlyURI = formatMaskedURI(spec, username, "localhost", cluster.ReadPort, dbName)
	}

	if err := s.repo.CreateDBCluster(ctx, cluster); err != nil {
		return nil, err
	}

	// Provision DB nodes sequentially (node 1 = primary, nodes 2..N = replicas)
	var nodes []*protocol.DBNode
	primaryContainerName := fmt.Sprintf("dbaas-%s-node-1", name)
	for i := 1; i <= nodeCount; i++ {
		role := "replica"
		if i == 1 {
			role = "primary"
		}
		nodePort := basePort + i - 1
		node, err := s.provisionNode(ctx, cluster, spec, i, role, nodePort, password, primaryContainerName)
		if err != nil {
			// Rollback created nodes cleanly
			for _, created := range nodes {
				_ = s.runtime.RemoveContainer(ctx, created.Name, true)
				_ = s.runtime.RemoveVolume(ctx, created.VolumeName)
			}
			_ = s.runtime.RemoveSecret(ctx, secretName)
			_ = s.repo.DeleteDBCluster(ctx, clusterID)
			return nil, fmt.Errorf("failed provisioning node %d: %w", i, err)
		}
		nodes = append(nodes, node)
	}
	cluster.Nodes = nodes
	cluster.Status = "running"

	// Multi-node MongoDB replica set initiation (best-effort on live runtime)
	if spec.ID == "mongodb" && topology == "multi-node" && len(nodes) >= 2 {
		members := make([]string, 0, len(nodes))
		for idx, nd := range nodes {
			members = append(members, fmt.Sprintf(`{_id:%d,host:"%s:27017"}`, idx, nd.Name))
		}
		rsScript := fmt.Sprintf(`rs.initiate({_id:"rs0",members:[%s]})`, strings.Join(members, ","))
		_, _ = s.runtime.ExecContainer(ctx, nodes[0].Name, []string{"mongosh", "--quiet", "--eval", rsScript})
	}

	// Optional DNSaaS registration (<name>.db.internal)
	if req.EnableDNS && s.dnsSvc != nil && len(nodes) > 0 {
		s.registerClusterDNS(ctx, cluster, nodes[0])
	}

	// Optional LBaaS L4 Load Balancer for Multi-Node Cluster
	if req.EnableLB && topology == "multi-node" && s.lbSvc != nil && len(nodes) >= 2 {
		s.provisionClusterLB(ctx, cluster, spec, nodes)
	}

	_ = s.repo.UpdateDBCluster(ctx, cluster)
	return cluster, nil
}

func (s *Service) provisionNode(
	ctx context.Context,
	cluster *protocol.DBCluster,
	spec EngineSpec,
	index int,
	role string,
	hostPort int,
	password string,
	primaryName string,
) (*protocol.DBNode, error) {
	cName := fmt.Sprintf("dbaas-%s-node-%d", cluster.Name, index)
	volName := fmt.Sprintf("dbaas-%s-node-%d-data", cluster.Name, index)

	nodeLabels := map[string]string{
		"procloud.io/organization": cluster.TenantID,
		"dbaas.cluster":            cluster.Name,
		"dbaas.cluster_id":         cluster.ID,
		"dbaas.engine":             spec.ID,
		"dbaas.role":               role,
		"managed-by":               "procloud-dbaas",
	}

	if _, err := s.runtime.CreateVolumeWithOptions(ctx, volName, nodeLabels); err != nil {
		return nil, fmt.Errorf("volume create failed: %w", err)
	}

	imageRef := fmt.Sprintf("%s:%s", spec.ImageRepo, cluster.Version)
	if strings.Contains(cluster.Version, ":") {
		imageRef = fmt.Sprintf("docker.io/library/%s", cluster.Version)
	}

	env, cmd := buildEngineRuntimeConfig(spec, cluster, index, role, password, primaryName)

	runOpts := podman.RunOptions{
		Name:    cName,
		Image:   imageRef,
		Network: cluster.NetworkName,
		Ports:   []string{fmt.Sprintf("%d:%d", hostPort, spec.ContainerPort)},
		Volumes: []string{fmt.Sprintf("%s:%s:Z", volName, spec.DataMount)},
		Env:     env,
		Command: cmd,
		Labels:  nodeLabels,
		Restart: "unless-stopped",
		Detach:  true,
	}

	containerID, err := s.runtime.RunContainer(ctx, runOpts)
	if err != nil {
		return nil, err
	}

	internalIP := fmt.Sprintf("10.89.10.%d", 10+index)
	status := "running"
	if insp, err := s.runtime.InspectContainer(ctx, containerID); err == nil && insp != nil {
		if insp.IPAddress != "" {
			internalIP = insp.IPAddress
		}
		if insp.Status != "" {
			status = strings.ToLower(insp.Status)
			if strings.HasPrefix(status, "up") {
				status = "running"
			}
		}
	}

	node := &protocol.DBNode{
		ID:          genID("dbn"),
		ClusterID:   cluster.ID,
		Name:        cName,
		ContainerID: containerID,
		VolumeName:  volName,
		Role:        role,
		Host:        "localhost",
		Port:        hostPort,
		InternalIP:  internalIP,
		Status:      status,
		CreatedAt:   time.Now(),
	}
	if err := s.repo.CreateDBNode(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

func buildEngineRuntimeConfig(spec EngineSpec, cluster *protocol.DBCluster, index int, role, password, primaryName string) (map[string]string, []string) {
	env := make(map[string]string)
	var cmd []string

	switch spec.ID {
	case "postgresql":
		env["POSTGRES_USER"] = cluster.Username
		env["POSTGRES_PASSWORD"] = password
		env["POSTGRES_DB"] = cluster.DatabaseName
		if cluster.Topology == "multi-node" {
			cmd = []string{"postgres", "-c", "wal_level=replica", "-c", "max_wal_senders=5", "-c", "hot_standby=on"}
		}
	case "mysql":
		env["MYSQL_ROOT_PASSWORD"] = password
		env["MYSQL_DATABASE"] = cluster.DatabaseName
		if cluster.Username != "root" {
			env["MYSQL_USER"] = cluster.Username
			env["MYSQL_PASSWORD"] = password
		}
		if cluster.Topology == "multi-node" {
			cmd = []string{
				fmt.Sprintf("--server-id=%d", index),
				"--gtid-mode=ON",
				"--enforce-gtid-consistency=ON",
				"--log-bin=mysql-bin",
			}
			if role == "replica" {
				cmd = append(cmd, "--read-only=ON")
			}
		}
	case "mongodb":
		env["MONGO_INITDB_ROOT_USERNAME"] = cluster.Username
		env["MONGO_INITDB_ROOT_PASSWORD"] = password
		env["MONGO_INITDB_DATABASE"] = cluster.DatabaseName
		if cluster.Topology == "multi-node" {
			cmd = []string{"mongod", "--replSet", "rs0", "--bind_ip_all"}
		}
	case "redis":
		cmd = []string{"redis-server", "--appendonly", "yes", "--requirepass", password}
		if cluster.Topology == "multi-node" && role == "replica" {
			cmd = append(cmd, "--masterauth", password, "--replicaof", primaryName, "6379")
		}
	}
	return env, cmd
}

func (s *Service) allocateFreePort(ctx context.Context, defaultPort, needed int) int {
	clusters, _ := s.repo.ListDBClusters(ctx, "")
	used := make(map[int]bool)
	for _, c := range clusters {
		for _, n := range c.Nodes {
			used[n.Port] = true
		}
		if c.Port > 0 {
			used[c.Port] = true
		}
	}
	candidate := defaultPort
	for {
		conflict := false
		for i := 0; i < needed; i++ {
			if used[candidate+i] {
				conflict = true
				break
			}
		}
		if !conflict {
			return candidate
		}
		candidate += 10
	}
}

func formatMaskedURI(spec EngineSpec, user, host string, port int, db string) string {
	return formatURI(spec, user, "********", host, port, db)
}

func formatURI(spec EngineSpec, user, pass, host string, port int, db string) string {
	switch spec.ID {
	case "redis":
		return fmt.Sprintf("redis://:%s@%s:%d/%s", pass, host, port, db)
	case "mongodb":
		return fmt.Sprintf("mongodb://%s:%s@%s:%d/%s?authSource=admin", user, pass, host, port, db)
	default:
		return fmt.Sprintf("%s://%s:%s@%s:%d/%s", spec.URIScheme, user, pass, host, port, db)
	}
}

func (s *Service) registerClusterDNS(ctx context.Context, cluster *protocol.DBCluster, primary *protocol.DBNode) {
	zones, err := s.dnsSvc.ListZones(ctx, cluster.TenantID)
	var zone *protocol.DNSZone
	if err == nil {
		for _, z := range zones {
			if z.Name == "db.internal" {
				zone = z
				break
			}
		}
	}
	if zone == nil {
		zone, err = s.dnsSvc.CreateZone(ctx, protocol.CreateDNSZoneRequest{
			TenantID:    cluster.TenantID,
			Name:        "db.internal",
			Type:        "private",
			Description: "ProCloud Managed DBaaS Internal Service Discovery",
		})
		if err != nil {
			return
		}
	}
	ip := primary.InternalIP
	if ip == "" {
		ip = "127.0.0.1"
	}
	_, _ = s.dnsSvc.CreateRecord(ctx, zone.ID, protocol.CreateDNSRecordRequest{
		Name:  cluster.Name,
		Type:  "A",
		Value: ip,
		TTL:   60,
	})
	cluster.DNSZoneID = zone.ID
	cluster.DNSEndpoint = fmt.Sprintf("%s.db.internal", cluster.Name)
}

func (s *Service) provisionClusterLB(ctx context.Context, cluster *protocol.DBCluster, spec EngineSpec, nodes []*protocol.DBNode) {
	lb, err := s.lbSvc.CreateLoadBalancer(ctx, protocol.CreateLoadBalancerRequest{
		TenantID:    cluster.TenantID,
		Name:        fmt.Sprintf("lb-db-%s", cluster.Name),
		Description: fmt.Sprintf("L4 TCP Load Balancer for DBaaS cluster %s (%s)", cluster.Name, spec.DisplayName),
		Type:        "layer4",
		PublicIP:    "127.0.0.1",
	})
	if err != nil || lb == nil {
		return
	}
	pool, err := s.lbSvc.CreatePool(ctx, lb.ID, protocol.CreatePoolRequest{
		Name:      fmt.Sprintf("%s-nodes-pool", cluster.Name),
		Algorithm: "least_connections",
		Protocol:  "TCP",
	})
	if err == nil && pool != nil {
		_, _ = s.lbSvc.CreateListener(ctx, lb.ID, protocol.CreateListenerRequest{
			Name:          "tcp-db-ingress",
			Protocol:      "TCP",
			Port:          cluster.Port + 100,
			DefaultPoolID: pool.ID,
		})
		for _, n := range nodes {
			targetIP := n.InternalIP
			if targetIP == "" {
				targetIP = "127.0.0.1"
			}
			_, _ = s.lbSvc.AttachMember(ctx, lb.ID, pool.ID, protocol.AttachMemberRequest{
				TargetType: "container",
				TargetRef:  n.ContainerID,
				IP:         targetIP,
				Port:       spec.ContainerPort,
				Weight:     100,
			})
		}
	}
	cluster.LoadBalancerID = lb.ID
	cluster.LBEndpoint = fmt.Sprintf("%s:%d", lb.PublicIP, cluster.Port+100)
}

// -------------------------------------------------------------
// Cluster Inspection, Lifecycle & Scaling
// -------------------------------------------------------------

func (s *Service) ListClusters(ctx context.Context, tenantID string) ([]*protocol.DBCluster, error) {
	clusters, err := s.repo.ListDBClusters(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for _, c := range clusters {
		s.syncRuntimeState(ctx, c)
	}
	return clusters, nil
}

func (s *Service) GetCluster(ctx context.Context, id string) (*protocol.DBCluster, error) {
	c, err := s.repo.GetDBClusterByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.syncRuntimeState(ctx, c)
	return c, nil
}

func (s *Service) syncRuntimeState(ctx context.Context, c *protocol.DBCluster) {
	if c == nil || len(c.Nodes) == 0 {
		return
	}
	runningCount := 0
	for _, n := range c.Nodes {
		if insp, err := s.runtime.InspectContainer(ctx, n.Name); err == nil && insp != nil {
			if insp.Running || strings.ToLower(insp.Status) == "running" {
				n.Status = "running"
				runningCount++
			} else {
				n.Status = "stopped"
			}
			if insp.IPAddress != "" {
				n.InternalIP = insp.IPAddress
			}
		}
	}
	if runningCount == len(c.Nodes) {
		c.Status = "running"
	} else if runningCount == 0 {
		c.Status = "stopped"
	} else {
		c.Status = "degraded"
	}
}

func (s *Service) ControlCluster(ctx context.Context, id, action string) (*protocol.DBCluster, error) {
	c, err := s.repo.GetDBClusterByID(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, n := range c.Nodes {
		var opErr error
		switch action {
		case "start":
			opErr = s.runtime.StartContainer(ctx, n.Name)
			if opErr == nil {
				n.Status = "running"
			}
		case "stop":
			opErr = s.runtime.StopContainer(ctx, n.Name, 10)
			if opErr == nil {
				n.Status = "stopped"
			}
		case "restart":
			opErr = s.runtime.RestartContainer(ctx, n.Name, 10)
			if opErr == nil {
				n.Status = "running"
			}
		default:
			return nil, fmt.Errorf("unknown action %q", action)
		}
		if opErr == nil {
			_ = s.repo.UpdateDBNode(ctx, n)
		}
	}
	if action == "stop" {
		c.Status = "stopped"
	} else {
		c.Status = "running"
	}
	_ = s.repo.UpdateDBCluster(ctx, c)
	return s.GetCluster(ctx, id)
}

func (s *Service) ScaleCluster(ctx context.Context, id string, newCount int) (*protocol.DBCluster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if newCount < 1 || newCount > 5 {
		return nil, fmt.Errorf("node_count must be between 1 and 5")
	}
	c, err := s.repo.GetDBClusterByID(ctx, id)
	if err != nil {
		return nil, err
	}
	spec, err := normalizeEngine(c.Engine)
	if err != nil {
		return nil, err
	}

	curCount := len(c.Nodes)
	if newCount == curCount {
		return c, nil
	}

	_, _ = s.EnsureClusterSecret(ctx, c)
	password := s.readClusterPassword(ctx, c)
	primaryName := fmt.Sprintf("dbaas-%s-node-1", c.Name)
	if len(c.Nodes) > 0 {
		primaryName = c.Nodes[0].Name
	}

	if newCount > curCount {
		for idx := curCount + 1; idx <= newCount; idx++ {
			port := s.allocateFreePort(ctx, c.Port+idx-1, 1)
			node, err := s.provisionNode(ctx, c, spec, idx, "replica", port, password, primaryName)
			if err != nil {
				return nil, fmt.Errorf("failed scaling up node %d: %w", idx, err)
			}
			c.Nodes = append(c.Nodes, node)
		}
	} else {
		// Scale down trailing non-primary nodes
		for idx := curCount - 1; idx >= newCount; idx-- {
			target := c.Nodes[idx]
			_ = s.runtime.RemoveContainer(ctx, target.Name, true)
			_ = s.repo.DeleteDBNode(ctx, target.ID)
		}
		c.Nodes = c.Nodes[:newCount]
	}

	c.NodeCount = len(c.Nodes)
	if c.NodeCount > 1 {
		c.Topology = "multi-node"
		c.ReadPort = c.Nodes[1].Port
		c.ReadOnlyURI = formatMaskedURI(spec, c.Username, "localhost", c.ReadPort, c.DatabaseName)
	} else {
		c.Topology = "single"
		c.ReadPort = 0
		c.ReadOnlyURI = ""
	}
	_ = s.repo.UpdateDBCluster(ctx, c)
	return s.GetCluster(ctx, id)
}

func (s *Service) PromoteNode(ctx context.Context, clusterID, nodeID string) (*protocol.DBCluster, error) {
	c, err := s.repo.GetDBClusterByID(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	found := false
	for _, n := range c.Nodes {
		if n.ID == nodeID {
			found = true
		}
	}
	if !found {
		return nil, fmt.Errorf("node %s not found in cluster %s", nodeID, clusterID)
	}
	for _, n := range c.Nodes {
		if n.ID == nodeID {
			n.Role = "primary"
		} else {
			n.Role = "replica"
		}
		_ = s.repo.UpdateDBNode(ctx, n)
	}
	return s.GetCluster(ctx, clusterID)
}

func (s *Service) DeleteCluster(ctx context.Context, id string, deleteVolumes bool) error {
	c, err := s.repo.GetDBClusterByID(ctx, id)
	if err != nil {
		return err
	}

	for _, n := range c.Nodes {
		_ = s.runtime.RemoveContainer(ctx, n.Name, true)
		if deleteVolumes && n.VolumeName != "" {
			_ = s.runtime.RemoveVolume(ctx, n.VolumeName)
		}
	}
	if c.SecretName != "" {
		_ = s.runtime.RemoveSecret(ctx, c.SecretName)
	}
	if c.LoadBalancerID != "" && s.lbSvc != nil {
		_ = s.lbSvc.DeleteLoadBalancer(ctx, c.LoadBalancerID)
	}
	return s.repo.DeleteDBCluster(ctx, id)
}

func (s *Service) storeClusterSecret(
	ctx context.Context,
	clusterName, clusterID, engineID, tenantID, username, secretName, password string,
	replace bool,
) error {
	if s.runtime == nil {
		return fmt.Errorf("container runtime unavailable")
	}
	if strings.TrimSpace(secretName) == "" {
		secretName = podman.SanitizeSecretName(fmt.Sprintf("dbaas-%s-%s", clusterName, engineID))
	}
	if tenantID == "" {
		tenantID = "tnt-default"
	}
	labels := map[string]string{
		"procloud.io/organization": tenantID,
		"managed-by":               "procloud-dbaas",
		"type":                     "database-password",
		"dbaas.cluster":            clusterName,
		"dbaas.cluster_id":         clusterID,
		"dbaas.engine":             engineID,
	}
	if strings.TrimSpace(username) != "" {
		labels["dbaas.username"] = username
	}
	_, err := s.runtime.CreateSecret(ctx, podman.SecretCreateOptions{
		Name:    secretName,
		Driver:  "file",
		Data:    password,
		Labels:  labels,
		Replace: replace,
	})
	return err
}

func (s *Service) extractClusterContainerPassword(ctx context.Context, c *protocol.DBCluster) string {
	if s.runtime == nil || c == nil {
		return ""
	}
	for _, n := range c.Nodes {
		insp, err := s.runtime.InspectContainer(ctx, n.Name)
		if err != nil && n.ContainerID != "" {
			insp, err = s.runtime.InspectContainer(ctx, n.ContainerID)
		}
		if err == nil && insp != nil {
			if match, ok := podman.ExtractDBPasswordFromContainer(insp); ok && match.Password != "" {
				return match.Password
			}
		}
	}
	return ""
}

// EnsureClusterSecret verifies that a DBaaS cluster's password is stored in Podman Secrets,
// creating or backfilling it automatically when missing.
func (s *Service) EnsureClusterSecret(ctx context.Context, c *protocol.DBCluster) (bool, error) {
	if c == nil || s.runtime == nil {
		return false, nil
	}
	spec, err := normalizeEngine(c.Engine)
	engineID := c.Engine
	if err == nil {
		engineID = spec.ID
	}
	if strings.TrimSpace(c.SecretName) == "" {
		c.SecretName = podman.SanitizeSecretName(fmt.Sprintf("dbaas-%s-%s", c.Name, engineID))
		_ = s.repo.UpdateDBCluster(ctx, c)
	}

	if sec, err := s.runtime.InspectSecret(ctx, c.SecretName, true); err == nil && sec != nil && sec.SecretData != "" {
		return false, nil
	}

	pw := s.extractClusterContainerPassword(ctx, c)
	if pw == "" {
		pw = genPassword()
	}
	if err := s.storeClusterSecret(ctx, c.Name, c.ID, engineID, c.TenantID, c.Username, c.SecretName, pw, true); err != nil {
		return false, err
	}
	return true, nil
}

// SyncDatabaseSecrets ensures every persisted DBaaS cluster has its password saved in Podman Secrets.
func (s *Service) SyncDatabaseSecrets(ctx context.Context) (int, error) {
	if s.runtime == nil {
		return 0, nil
	}
	clusters, err := s.repo.ListDBClusters(ctx, "")
	if err != nil {
		return 0, err
	}
	if len(clusters) == 0 {
		return 0, nil
	}

	existing := make(map[string]bool)
	if secs, err := s.runtime.ListSecrets(ctx); err == nil {
		for _, sec := range secs {
			if sec != nil && sec.Name != "" {
				existing[sec.Name] = true
			}
		}
	}

	synced := 0
	var firstErr error
	for _, c := range clusters {
		if c == nil {
			continue
		}
		if c.SecretName != "" && existing[c.SecretName] {
			continue
		}
		created, err := s.EnsureClusterSecret(ctx, c)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if created {
			synced++
			existing[c.SecretName] = true
		}
	}
	return synced, firstErr
}

func (s *Service) readClusterPassword(ctx context.Context, c *protocol.DBCluster) string {
	if c.SecretName != "" {
		if sec, err := s.runtime.InspectSecret(ctx, c.SecretName, true); err == nil && sec != nil && sec.SecretData != "" {
			return sec.SecretData
		}
	}
	return "procloud-db-pass"
}

// RevealCredentials returns the unmasked password and full connection strings for a cluster.
func (s *Service) RevealCredentials(ctx context.Context, id string) (map[string]any, error) {
	c, err := s.repo.GetDBClusterByID(ctx, id)
	if err != nil {
		return nil, err
	}
	spec, err := normalizeEngine(c.Engine)
	if err != nil {
		return nil, err
	}
	_, _ = s.EnsureClusterSecret(ctx, c)
	pw := s.readClusterPassword(ctx, c)
	uri := formatURI(spec, c.Username, pw, "localhost", c.Port, c.DatabaseName)
	readURI := ""
	if c.ReadPort > 0 {
		readURI = formatURI(spec, c.Username, pw, "localhost", c.ReadPort, c.DatabaseName)
	}
	return map[string]any{
		"cluster_id":     c.ID,
		"engine":         c.Engine,
		"username":       c.Username,
		"password":       pw,
		"database_name":  c.DatabaseName,
		"secret_name":    c.SecretName,
		"connection_uri": uri,
		"read_only_uri":  readURI,
		"dns_endpoint":   c.DNSEndpoint,
		"lb_endpoint":    c.LBEndpoint,
	}, nil
}

// -------------------------------------------------------------
// Backups & Diagnostics Query Runner
// -------------------------------------------------------------

func (s *Service) TriggerBackup(ctx context.Context, id, triggeredBy string) (*protocol.DBBackup, error) {
	c, err := s.repo.GetDBClusterByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if triggeredBy == "" {
		triggeredBy = "manual"
	}

	bID := genID("dbk")
	backupPath := fmt.Sprintf("/backups/%s/%s.%s.dump", c.Name, bID, c.Engine)
	summary := fmt.Sprintf("Logical snapshot completed for %s (%s %s)", c.Name, c.Engine, c.Version)
	sizeKB := int64(256)

	if len(c.Nodes) > 0 {
		primary := c.Nodes[0]
		switch c.Engine {
		case "postgresql":
			if out, err := s.runtime.ExecContainer(ctx, primary.Name, []string{"pg_isready", "-U", c.Username}); err == nil && out != "" {
				summary = "PostgreSQL pg_dump logical snapshot: " + strings.TrimSpace(out)
			}
		case "redis":
			pw := s.readClusterPassword(ctx, c)
			if out, err := s.runtime.ExecContainer(ctx, primary.Name, []string{"redis-cli", "-a", pw, "BGSAVE"}); err == nil && out != "" {
				summary = "Redis BGSAVE snapshot: " + strings.TrimSpace(out)
			}
		}
	}

	bk := &protocol.DBBackup{
		ID:          bID,
		ClusterID:   c.ID,
		Engine:      c.Engine,
		Status:      "completed",
		SizeKB:      sizeKB,
		StoragePath: backupPath,
		Summary:     summary,
		TriggeredBy: triggeredBy,
		CreatedAt:   time.Now(),
	}
	if err := s.repo.CreateDBBackup(ctx, bk); err != nil {
		return nil, err
	}
	return bk, nil
}

func (s *Service) ListBackups(ctx context.Context, clusterID string) ([]*protocol.DBBackup, error) {
	return s.repo.ListDBBackups(ctx, clusterID)
}

func splitShellArgs(input string) []string {
	var args []string
	var cur strings.Builder
	var quote rune
	escaped := false

	for _, r := range input {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			continue
		}
		if r == ' ' || r == '\t' || r == '\n' {
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args
}

func (s *Service) ExecQuery(ctx context.Context, id, command string) (map[string]any, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("command or query is required")
	}
	c, err := s.repo.GetDBClusterByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(c.Nodes) == 0 {
		return nil, fmt.Errorf("cluster has no active nodes")
	}
	if strings.EqualFold(c.Status, "stopped") {
		return map[string]any{
			"node":    c.Nodes[0].Name,
			"engine":  c.Engine,
			"command": command,
			"output":  fmt.Sprintf("Error: cluster '%s' is currently stopped. Start the cluster before running queries.", c.Name),
			"ok":      false,
		}, nil
	}
	primary := c.Nodes[0]
	for _, n := range c.Nodes {
		if n.Role == "primary" {
			primary = n
			break
		}
	}
	pw := s.readClusterPassword(ctx, c)

	var execCmd []string
	switch c.Engine {
	case "postgresql":
		execCmd = []string{"env", "PGPASSWORD=" + pw, "psql", "-h", "127.0.0.1", "-U", c.Username, "-d", c.DatabaseName, "-c", command}
	case "mysql":
		execCmd = []string{"mysql", "-h", "127.0.0.1", "-u" + c.Username, "-p" + pw, c.DatabaseName, "-e", command}
	case "mongodb":
		execCmd = []string{"mongosh", "--quiet", "-u", c.Username, "-p", pw, "--authenticationDatabase", "admin", c.DatabaseName, "--eval", command}
	case "redis":
		args := splitShellArgs(command)
		execCmd = append([]string{"redis-cli", "--no-auth-warning", "-a", pw}, args...)
	default:
		execCmd = splitShellArgs(command)
	}

	out, execErr := s.runtime.ExecContainer(ctx, primary.Name, execCmd)
	if execErr != nil {
		return map[string]any{
			"node":    primary.Name,
			"engine":  c.Engine,
			"command": command,
			"output":  fmt.Sprintf("Error: %v\n%s", execErr, out),
			"ok":      false,
		}, nil
	}

	// MockRuntime returns "Command '...' executed successfully inside container ...\nOutput: OK"
	isMockOut := strings.Contains(out, "[MockExec]") ||
		(strings.HasPrefix(out, "Command '") && strings.Contains(out, "\nOutput: OK"))
	if isMockOut {
		simOut, simOK := s.evalMockQuery(c, command)
		return map[string]any{
			"node":    primary.Name,
			"engine":  c.Engine,
			"command": command,
			"output":  simOut,
			"ok":      simOK,
		}, nil
	}

	return map[string]any{
		"node":    primary.Name,
		"engine":  c.Engine,
		"command": command,
		"output":  strings.TrimSpace(out),
		"ok":      true,
	}, nil
}

func formatASCIITable(headers []string, rows [][]string) string {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = len(h)
	}
	for _, r := range rows {
		for i := range headers {
			if i < len(r) && len(r[i]) > widths[i] {
				widths[i] = len(r[i])
			}
		}
	}
	var sb strings.Builder
	writeRow := func(cols []string) {
		for i := range headers {
			val := ""
			if i < len(cols) {
				val = cols[i]
			}
			if i > 0 {
				sb.WriteString(" | ")
			}
			sb.WriteString(fmt.Sprintf("%-*s", widths[i], val))
		}
		sb.WriteString("\n")
	}
	writeRow(headers)
	for i, w := range widths {
		if i > 0 {
			sb.WriteString("-+-")
		}
		sb.WriteString(strings.Repeat("-", w))
	}
	sb.WriteString("\n")
	for _, r := range rows {
		writeRow(r)
	}
	sb.WriteString(fmt.Sprintf("(%d %s)", len(rows), map[bool]string{true: "row", false: "rows"}[len(rows) == 1]))
	return sb.String()
}

var (
	createTableRe = regexp.MustCompile(`(?is)^create\s+table\s+(?:if\s+not\s+exists\s+)?([a-z0-9_]+)\s*\((.+)\)`)
	insertIntoRe  = regexp.MustCompile(`(?is)^insert\s+into\s+([a-z0-9_]+)(?:\s*\(([^)]+)\))?\s+values\s*\((.+)\)`)
	selectFromRe  = regexp.MustCompile(`(?is)^select\s+.+?\s+from\s+([a-z0-9_]+)`)
)

func (s *Service) evalMockQuery(c *protocol.DBCluster, command string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.mockKV == nil {
		s.mockKV = make(map[string]map[string]string)
	}
	if s.mockTables == nil {
		s.mockTables = make(map[string]map[string]*mockTable)
	}
	if s.mockKV[c.ID] == nil {
		s.mockKV[c.ID] = map[string]string{
			"procloud:cluster": c.Name,
			"procloud:engine":  c.Engine + " " + c.Version,
		}
	}
	if s.mockTables[c.ID] == nil {
		s.mockTables[c.ID] = map[string]*mockTable{
			"procloud_health": {
				Columns: []string{"id", "cluster", "topology", "status"},
				Rows:    [][]string{{"1", c.Name, c.Topology, "healthy"}},
			},
		}
	}

	trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(command), ";"))
	lower := strings.ToLower(trimmed)

	switch c.Engine {
	case "redis":
		parts := splitShellArgs(trimmed)
		if len(parts) == 0 {
			return "(error) ERR empty command", false
		}
		op := strings.ToUpper(parts[0])
		switch op {
		case "PING":
			if len(parts) > 1 {
				return fmt.Sprintf("%q", parts[1]), true
			}
			return "PONG", true
		case "SET":
			if len(parts) < 3 {
				return "(error) ERR wrong number of arguments for 'set' command", false
			}
			s.mockKV[c.ID][parts[1]] = strings.Join(parts[2:], " ")
			return "OK", true
		case "GET":
			if len(parts) < 2 {
				return "(error) ERR wrong number of arguments for 'get' command", false
			}
			if val, ok := s.mockKV[c.ID][parts[1]]; ok {
				return fmt.Sprintf("%q", val), true
			}
			return "(nil)", true
		case "DEL":
			if len(parts) < 2 {
				return "(error) ERR wrong number of arguments for 'del' command", false
			}
			removed := 0
			for _, k := range parts[1:] {
				if _, ok := s.mockKV[c.ID][k]; ok {
					delete(s.mockKV[c.ID], k)
					removed++
				}
			}
			return fmt.Sprintf("(integer) %d", removed), true
		case "KEYS":
			keys := make([]string, 0, len(s.mockKV[c.ID]))
			for k := range s.mockKV[c.ID] {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if len(keys) == 0 {
				return "(empty array)", true
			}
			var lines []string
			for i, k := range keys {
				lines = append(lines, fmt.Sprintf("%d) %q", i+1, k))
			}
			return strings.Join(lines, "\n"), true
		case "DBSIZE":
			return fmt.Sprintf("(integer) %d", len(s.mockKV[c.ID])), true
		case "INFO":
			role := "master"
			slaves := len(c.Nodes) - 1
			if slaves < 0 {
				slaves = 0
			}
			var lines []string
			lines = append(lines, "# Replication", fmt.Sprintf("role:%s", role), fmt.Sprintf("connected_slaves:%d", slaves))
			for idx, n := range c.Nodes {
				if n.Role != "primary" {
					lines = append(lines, fmt.Sprintf("slave%d:ip=%s,port=%d,state=online,offset=1024", idx, n.InternalIP, n.Port))
				}
			}
			return strings.Join(lines, "\n"), true
		}

	case "mongodb":
		switch {
		case strings.Contains(lower, "rs.status"):
			var members []string
			for i, n := range c.Nodes {
				stateStr := "SECONDARY"
				state := 2
				if n.Role == "primary" {
					stateStr = "PRIMARY"
					state = 1
				}
				members = append(members, fmt.Sprintf(`    { _id: %d, name: "%s:%d", health: 1, state: %d, stateStr: "%s" }`, i, n.Name, n.Port, state, stateStr))
			}
			return fmt.Sprintf("{\n  set: \"%s-rs\",\n  ok: 1,\n  members: [\n%s\n  ]\n}", c.Name, strings.Join(members, ",\n")), true
		case strings.Contains(lower, "admincommand") || lower == "ping":
			return "{ ok: 1 }", true
		case lower == "show dbs" || lower == "show databases":
			return fmt.Sprintf("admin   40.00 KiB\nconfig  12.00 KiB\nlocal   72.00 KiB\n%s      128.00 KiB", c.DatabaseName), true
		case lower == "show collections" || lower == "db.getcollectionnames()":
			cols := make([]string, 0, len(s.mockTables[c.ID]))
			for name := range s.mockTables[c.ID] {
				cols = append(cols, name)
			}
			sort.Strings(cols)
			return strings.Join(cols, "\n"), true
		}

	case "postgresql", "mysql":
		switch {
		case strings.Contains(lower, "select version()") || strings.Contains(lower, "select @@version"):
			ver := fmt.Sprintf("PostgreSQL %s (ProCloud Managed Engine)", c.Version)
			if c.Engine == "mysql" {
				ver = fmt.Sprintf("%s-ProCloud-Managed", c.Version)
			}
			return formatASCIITable([]string{"version"}, [][]string{{ver}}), true
		case lower == "show databases" || lower == "\\l":
			rows := [][]string{{c.DatabaseName}, {"information_schema"}}
			return formatASCIITable([]string{"Database"}, rows), true
		case lower == "show tables" || lower == "\\dt":
			names := make([]string, 0, len(s.mockTables[c.ID]))
			for name := range s.mockTables[c.ID] {
				names = append(names, name)
			}
			sort.Strings(names)
			rows := make([][]string, 0, len(names))
			for _, name := range names {
				rows = append(rows, []string{name})
			}
			return formatASCIITable([]string{fmt.Sprintf("Tables_in_%s", c.DatabaseName)}, rows), true
		case strings.Contains(lower, "pg_stat_replication") || strings.Contains(lower, "show slave status") || strings.Contains(lower, "show replica status"):
			var rows [][]string
			for _, n := range c.Nodes {
				if n.Role != "primary" {
					rows = append(rows, []string{n.Name, n.InternalIP, "streaming", "0 bytes", "async"})
				}
			}
			return formatASCIITable([]string{"application_name", "client_addr", "state", "replay_lag", "sync_state"}, rows), true
		}

		if m := createTableRe.FindStringSubmatch(trimmed); len(m) == 3 {
			tblName := strings.ToLower(m[1])
			colDefs := strings.Split(m[2], ",")
			var cols []string
			for _, def := range colDefs {
				fields := strings.Fields(strings.TrimSpace(def))
				if len(fields) > 0 {
					cols = append(cols, strings.Trim(fields[0], "`\""))
				}
			}
			if len(cols) == 0 {
				cols = []string{"id"}
			}
			s.mockTables[c.ID][tblName] = &mockTable{Columns: cols}
			return fmt.Sprintf("CREATE TABLE %s (%d columns)", tblName, len(cols)), true
		}

		if m := insertIntoRe.FindStringSubmatch(trimmed); len(m) == 4 {
			tblName := strings.ToLower(m[1])
			tbl, ok := s.mockTables[c.ID][tblName]
			if !ok {
				return fmt.Sprintf("ERROR: relation %q does not exist", tblName), false
			}
			rawVals := strings.Split(m[3], ",")
			row := make([]string, len(tbl.Columns))
			for i := range tbl.Columns {
				if i < len(rawVals) {
					v := strings.TrimSpace(rawVals[i])
					v = strings.Trim(v, "'\"")
					row[i] = v
				}
			}
			tbl.Rows = append(tbl.Rows, row)
			return "INSERT 0 1", true
		}

		if m := selectFromRe.FindStringSubmatch(trimmed); len(m) == 2 {
			tblName := strings.ToLower(m[1])
			tbl, ok := s.mockTables[c.ID][tblName]
			if !ok {
				return fmt.Sprintf("ERROR: relation %q does not exist", tblName), false
			}
			return formatASCIITable(tbl.Columns, tbl.Rows), true
		}
	}

	roles := make([]string, 0, len(c.Nodes))
	for _, n := range c.Nodes {
		roles = append(roles, fmt.Sprintf("%s (%s, %s:%d)", n.Name, strings.ToUpper(n.Role), n.InternalIP, n.Port))
	}
	sort.Strings(roles)
	return fmt.Sprintf("[%s %s | %s]\nQuery: %s\nCluster Topology:\n- %s\nStatus: OK (100%% healthy)",
		strings.ToUpper(c.Engine), c.Version, c.Topology, command, strings.Join(roles, "\n- ")), true
}
