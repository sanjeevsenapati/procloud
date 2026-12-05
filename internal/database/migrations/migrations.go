package migrations

// Migration represents a versioned SQL migration.
type Migration struct {
	Version     int
	Description string
	SQL         string
}

// AllMigrations returns the ordered list of schema migrations.
var AllMigrations = []Migration{
	{
		Version:     1,
		Description: "Initial schema: core tables for single-node ProCloud",
		SQL: `
-- Users
CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'member',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

-- Tenants (Organizations)
CREATE TABLE IF NOT EXISTS tenants (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    slug TEXT NOT NULL UNIQUE,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

-- Projects
CREATE TABLE IF NOT EXISTS projects (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    slug TEXT NOT NULL,
    repository_url TEXT NOT NULL DEFAULT '',
    branch TEXT NOT NULL DEFAULT 'main',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE(tenant_id, slug)
);

-- Compute Nodes
CREATE TABLE IF NOT EXISTS nodes (
    id TEXT PRIMARY KEY,
    hostname TEXT NOT NULL UNIQUE,
    arch TEXT NOT NULL,
    os TEXT NOT NULL,
    kernel TEXT NOT NULL,
    podman_version TEXT NOT NULL,
    total_cpu_millis INTEGER NOT NULL,
    total_memory_bytes INTEGER NOT NULL,
    total_storage_bytes INTEGER NOT NULL,
    allocated_cpu INTEGER NOT NULL DEFAULT 0,
    allocated_memory INTEGER NOT NULL DEFAULT 0,
    allocated_storage INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'ready',
    ip_address TEXT NOT NULL DEFAULT '127.0.0.1',
    last_heartbeat DATETIME NOT NULL,
    created_at DATETIME NOT NULL
);

-- VPCs
CREATE TABLE IF NOT EXISTS vpcs (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    cidr TEXT NOT NULL,
    bridge TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    UNIQUE(tenant_id, name)
);

-- Subnets
CREATE TABLE IF NOT EXISTS subnets (
    id TEXT PRIMARY KEY,
    vpc_id TEXT NOT NULL REFERENCES vpcs(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    cidr TEXT NOT NULL,
    gateway TEXT NOT NULL,
    netavark_network_name TEXT NOT NULL UNIQUE,
    created_at DATETIME NOT NULL
);

-- Volumes
CREATE TABLE IF NOT EXISTS volumes (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    driver TEXT NOT NULL DEFAULT 'local',
    host_path TEXT NOT NULL,
    size_mb INTEGER NOT NULL DEFAULT 1024,
    attached_app TEXT NOT NULL DEFAULT '',
    attached_mount TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'available',
    created_at DATETIME NOT NULL,
    UNIQUE(tenant_id, name)
);

-- Workloads
CREATE TABLE IF NOT EXISTS workloads (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    vpc_id TEXT NOT NULL REFERENCES vpcs(id),
    subnet_id TEXT NOT NULL REFERENCES subnets(id),
    name TEXT NOT NULL,
    image_tag TEXT NOT NULL,
    image_digest TEXT NOT NULL DEFAULT '',
    commit_sha TEXT NOT NULL DEFAULT '',
    container_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'stopped',
    health_status TEXT NOT NULL DEFAULT 'pending',
    internal_ip TEXT NOT NULL DEFAULT '',
    host_port INTEGER NOT NULL DEFAULT 0,
    container_port INTEGER NOT NULL DEFAULT 0,
    ingress_domain TEXT NOT NULL DEFAULT '',
    current_release INTEGER NOT NULL DEFAULT 1,
    quadlet_unit_name TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE(project_id, name)
);

-- Deployments (immutable history)
CREATE TABLE IF NOT EXISTS deployments (
    id TEXT PRIMARY KEY,
    workload_id TEXT NOT NULL REFERENCES workloads(id) ON DELETE CASCADE,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    release_number INTEGER NOT NULL,
    commit_sha TEXT NOT NULL,
    image_tag TEXT NOT NULL,
    image_digest TEXT NOT NULL,
    manifest_yaml TEXT NOT NULL,
    quadlet_spec TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'queued',
    logs TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    started_at DATETIME NOT NULL,
    completed_at DATETIME
);

-- Background Jobs (SQLite durable queue)
CREATE TABLE IF NOT EXISTS jobs (
    id TEXT PRIMARY KEY,
    type TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'QUEUED',
    payload_json TEXT NOT NULL,
    idempotency_key TEXT NOT NULL DEFAULT '',
    retry_count INTEGER NOT NULL DEFAULT 0,
    max_retries INTEGER NOT NULL DEFAULT 3,
    worker_id TEXT NOT NULL DEFAULT '',
    error_details TEXT NOT NULL DEFAULT '',
    scheduled_at DATETIME NOT NULL,
    started_at DATETIME,
    completed_at DATETIME,
    created_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_jobs_status_scheduled ON jobs(status, scheduled_at);
CREATE INDEX IF NOT EXISTS idx_jobs_idempotency ON jobs(idempotency_key) WHERE idempotency_key != '';

-- Audit Events
CREATE TABLE IF NOT EXISTS audit_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    ip_address TEXT NOT NULL DEFAULT '',
    details TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_events(created_at);
`,
	},
	{
		Version:     2,
		Description: "Add workflow_runs table for build & deploy pipelines",
		SQL: `
CREATE TABLE IF NOT EXISTS workflow_runs (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    target_type TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'QUEUED',
    stage TEXT NOT NULL DEFAULT 'init',
    image_tag TEXT NOT NULL,
    source_type TEXT NOT NULL DEFAULT 'inline',
    source_summary TEXT NOT NULL DEFAULT '',
    containerfile TEXT NOT NULL,
    deploy_yaml TEXT NOT NULL,
    build_logs TEXT NOT NULL DEFAULT '',
    deploy_logs TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    target_name TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    duration_ms INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workflow_runs_created ON workflow_runs(created_at DESC);
`,
	},
	{
		Version:     3,
		Description: "Organization quotas, user RBAC roles, and tenant associations",
		SQL: `
ALTER TABLE tenants ADD COLUMN description TEXT DEFAULT '';
ALTER TABLE tenants ADD COLUMN plan TEXT DEFAULT 'free';
ALTER TABLE tenants ADD COLUMN status TEXT DEFAULT 'active';
ALTER TABLE tenants ADD COLUMN max_containers INTEGER DEFAULT 20;
ALTER TABLE tenants ADD COLUMN max_pods INTEGER DEFAULT 10;
ALTER TABLE tenants ADD COLUMN max_cpu_cores INTEGER DEFAULT 8;
ALTER TABLE tenants ADD COLUMN max_memory_mb INTEGER DEFAULT 16384;
ALTER TABLE tenants ADD COLUMN max_storage_gb INTEGER DEFAULT 100;

ALTER TABLE users ADD COLUMN tenant_id TEXT DEFAULT '';
ALTER TABLE users ADD COLUMN display_name TEXT DEFAULT '';
ALTER TABLE users ADD COLUMN status TEXT DEFAULT 'active';
ALTER TABLE users ADD COLUMN last_login_at DATETIME;
`,
	},
	{
		Version:     4,
		Description: "Load Balancer as a Service (LBaaS): L4/L7 listeners, pools, members, policies",
		SQL: `
CREATE TABLE IF NOT EXISTS loadbalancers (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    vpc_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    type TEXT NOT NULL DEFAULT 'hybrid',
    public_ip TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS lb_listeners (
    id TEXT PRIMARY KEY,
    loadbalancer_id TEXT NOT NULL REFERENCES loadbalancers(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    port INTEGER NOT NULL,
    protocol TEXT NOT NULL,
    ssl_cert_secret TEXT NOT NULL DEFAULT '',
    default_pool_id TEXT NOT NULL DEFAULT '',
    http_redirect INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS lb_pools (
    id TEXT PRIMARY KEY,
    loadbalancer_id TEXT NOT NULL REFERENCES loadbalancers(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    protocol TEXT NOT NULL DEFAULT 'HTTP',
    algorithm TEXT NOT NULL DEFAULT 'round_robin',
    health_path TEXT NOT NULL DEFAULT '/healthz',
    health_interval_sec INTEGER NOT NULL DEFAULT 5,
    health_timeout_sec INTEGER NOT NULL DEFAULT 2,
    health_unhealthy_threshold INTEGER NOT NULL DEFAULT 3,
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS lb_members (
    id TEXT PRIMARY KEY,
    pool_id TEXT NOT NULL REFERENCES lb_pools(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL DEFAULT 'container',
    target_ref TEXT NOT NULL DEFAULT '',
    ip TEXT NOT NULL,
    port INTEGER NOT NULL,
    weight INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'healthy',
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS lb_policies (
    id TEXT PRIMARY KEY,
    listener_id TEXT NOT NULL REFERENCES lb_listeners(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    action TEXT NOT NULL DEFAULT 'FORWARD',
    rule_type TEXT NOT NULL DEFAULT 'PATH_PREFIX',
    rule_value TEXT NOT NULL,
    target_pool_id TEXT NOT NULL REFERENCES lb_pools(id) ON DELETE CASCADE,
    priority INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_lb_tenant ON loadbalancers(tenant_id);
CREATE INDEX IF NOT EXISTS idx_lb_listeners ON lb_listeners(loadbalancer_id);
CREATE INDEX IF NOT EXISTS idx_lb_pools ON lb_pools(loadbalancer_id);
CREATE INDEX IF NOT EXISTS idx_lb_members ON lb_members(pool_id);
CREATE INDEX IF NOT EXISTS idx_lb_policies ON lb_policies(listener_id);
`,
	},
	{
		Version:     5,
		Description: "Create DNS service hosted zones and authoritative records tables",
		SQL: `
CREATE TABLE IF NOT EXISTS dns_zones (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    vpc_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL,
    type TEXT NOT NULL DEFAULT 'private',
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS dns_records (
    id TEXT PRIMARY KEY,
    zone_id TEXT NOT NULL REFERENCES dns_zones(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    type TEXT NOT NULL,
    value TEXT NOT NULL,
    ttl INTEGER NOT NULL DEFAULT 300,
    routing_policy TEXT NOT NULL DEFAULT 'simple',
    status TEXT NOT NULL DEFAULT 'active',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_dns_zones_tenant ON dns_zones(tenant_id);
CREATE INDEX IF NOT EXISTS idx_dns_zones_name ON dns_zones(name);
CREATE INDEX IF NOT EXISTS idx_dns_records_zone ON dns_records(zone_id);
CREATE INDEX IF NOT EXISTS idx_dns_records_lookup ON dns_records(zone_id, name, type);
`,
	},
	{
		Version:     6,
		Description: "Add ssl_cert_type to lb_listeners for LBaaS SSL options",
		SQL: `
ALTER TABLE lb_listeners ADD COLUMN ssl_cert_type TEXT NOT NULL DEFAULT 'auto';
`,
	},
	{
		Version:     7,
		Description: "Add ssl_cert_secret and ssl_cert_type to loadbalancers for attached LB SSL secret",
		SQL: `
ALTER TABLE loadbalancers ADD COLUMN ssl_cert_secret TEXT NOT NULL DEFAULT '';
ALTER TABLE loadbalancers ADD COLUMN ssl_cert_type TEXT NOT NULL DEFAULT 'auto';
`,
	},
	{
		Version:     8,
		Description: "Create cron_schedules and add logs/tracking to jobs table",
		SQL: `
ALTER TABLE jobs ADD COLUMN logs TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN schedule_id TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN trigger_type TEXT NOT NULL DEFAULT 'manual';
ALTER TABLE jobs ADD COLUMN exit_code INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_jobs_schedule_id ON jobs(schedule_id) WHERE schedule_id != '';

CREATE TABLE IF NOT EXISTS cron_schedules (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    cron_expression TEXT NOT NULL,
    job_type TEXT NOT NULL DEFAULT 'container',
    target_spec_json TEXT NOT NULL DEFAULT '{}',
    concurrency_policy TEXT NOT NULL DEFAULT 'Forbid',
    max_retries INTEGER NOT NULL DEFAULT 3,
    timeout_seconds INTEGER NOT NULL DEFAULT 1800,
    status TEXT NOT NULL DEFAULT 'active',
    last_run_at DATETIME,
    last_run_status TEXT NOT NULL DEFAULT '',
    next_run_at DATETIME NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_cron_schedules_tenant ON cron_schedules(tenant_id);
CREATE INDEX IF NOT EXISTS idx_cron_schedules_status_next ON cron_schedules(status, next_run_at);
`,
	},
	{
		Version:     9,
		Description: "Create ProGit Git Service repositories, webhooks, and access tokens tables",
		SQL: `
CREATE TABLE IF NOT EXISTS git_repositories (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    owner TEXT NOT NULL,
    name TEXT NOT NULL,
    full_name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    visibility TEXT NOT NULL DEFAULT 'private',
    default_branch TEXT NOT NULL DEFAULT 'main',
    storage_path TEXT NOT NULL DEFAULT '',
    labels_json TEXT NOT NULL DEFAULT '{}',
    auto_deploy INTEGER NOT NULL DEFAULT 0,
    synced_progit_oss INTEGER NOT NULL DEFAULT 0,
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE(owner, name)
);

CREATE TABLE IF NOT EXISTS git_webhooks (
    id TEXT PRIMARY KEY,
    repo_id TEXT NOT NULL REFERENCES git_repositories(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    secret TEXT NOT NULL DEFAULT '',
    events TEXT NOT NULL DEFAULT 'push',
    active INTEGER NOT NULL DEFAULT 1,
    last_status INTEGER NOT NULL DEFAULT 0,
    last_triggered_at DATETIME,
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS git_tokens (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    username TEXT NOT NULL,
    name TEXT NOT NULL,
    token_prefix TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    scopes TEXT NOT NULL DEFAULT 'repo:write',
    last_used_at DATETIME,
    created_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_git_repos_tenant ON git_repositories(tenant_id);
CREATE INDEX IF NOT EXISTS idx_git_repos_fullname ON git_repositories(full_name);
CREATE INDEX IF NOT EXISTS idx_git_webhooks_repo ON git_webhooks(repo_id);
CREATE INDEX IF NOT EXISTS idx_git_tokens_user ON git_tokens(user_id);
CREATE INDEX IF NOT EXISTS idx_git_tokens_hash ON git_tokens(token_hash);
`,
	},
	{
		Version:     10,
		Description: "Create Database as a Service (DBaaS) clusters, nodes, and backups tables",
		SQL: `
CREATE TABLE IF NOT EXISTS db_clusters (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    engine TEXT NOT NULL,
    version TEXT NOT NULL,
    topology TEXT NOT NULL DEFAULT 'single',
    node_count INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'running',
    database_name TEXT NOT NULL DEFAULT 'appdb',
    username TEXT NOT NULL DEFAULT 'admin',
    secret_name TEXT NOT NULL DEFAULT '',
    network_name TEXT NOT NULL DEFAULT 'podman',
    dns_zone_id TEXT NOT NULL DEFAULT '',
    dns_endpoint TEXT NOT NULL DEFAULT '',
    loadbalancer_id TEXT NOT NULL DEFAULT '',
    lb_endpoint TEXT NOT NULL DEFAULT '',
    port INTEGER NOT NULL,
    read_port INTEGER NOT NULL DEFAULT 0,
    connection_uri TEXT NOT NULL DEFAULT '',
    read_only_uri TEXT NOT NULL DEFAULT '',
    labels_json TEXT NOT NULL DEFAULT '{}',
    backup_schedule_id TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE(tenant_id, name)
);

CREATE TABLE IF NOT EXISTS db_nodes (
    id TEXT PRIMARY KEY,
    cluster_id TEXT NOT NULL REFERENCES db_clusters(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    container_id TEXT NOT NULL DEFAULT '',
    volume_name TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'primary',
    host TEXT NOT NULL DEFAULT 'localhost',
    port INTEGER NOT NULL,
    internal_ip TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'running',
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS db_backups (
    id TEXT PRIMARY KEY,
    cluster_id TEXT NOT NULL REFERENCES db_clusters(id) ON DELETE CASCADE,
    engine TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'completed',
    size_kb INTEGER NOT NULL DEFAULT 0,
    storage_path TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    triggered_by TEXT NOT NULL DEFAULT 'manual',
    created_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_db_clusters_tenant ON db_clusters(tenant_id);
CREATE INDEX IF NOT EXISTS idx_db_nodes_cluster ON db_nodes(cluster_id);
CREATE INDEX IF NOT EXISTS idx_db_backups_cluster ON db_backups(cluster_id);
`,
	},
}
