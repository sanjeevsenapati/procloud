package protocol

import (
	"time"
)

// RBAC Roles Constants
const (
	RoleSuperAdmin = "admin"       // Platform / Support Admin (Global)
	RoleOrgAdmin   = "org_admin"   // Organization Administrator
	RoleDeveloper  = "developer"   // Developer / Operator
	RoleViewer     = "viewer"      // Read-only Auditor / Viewer
)

// User represents an authenticated platform user with RBAC role and organization affiliation.
type User struct {
	ID           string     `json:"id"`
	Username     string     `json:"username"`
	Email        string     `json:"email"`
	PasswordHash string     `json:"-"`
	Role         string     `json:"role"` // superadmin, org_admin, developer, viewer
	TenantID     string     `json:"tenant_id,omitempty"`
	TenantName   string     `json:"tenant_name,omitempty"`
	DisplayName  string     `json:"display_name,omitempty"`
	Status       string     `json:"status"` // active, suspended
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Tenant represents an organization or workspace boundary with resource quotas.
type Tenant struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Slug          string    `json:"slug"`
	Description   string    `json:"description,omitempty"`
	Plan          string    `json:"plan"` // free, developer, pro, enterprise
	Status        string    `json:"status"` // active, suspended
	MaxContainers int       `json:"max_containers"`
	MaxPods       int       `json:"max_pods"`
	MaxCPUCores   int       `json:"max_cpu_cores"`
	MaxMemoryMB   int       `json:"max_memory_mb"`
	MaxStorageGB  int       `json:"max_storage_gb"`
	MemberCount   int       `json:"member_count"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Project represents a tenant's project hosting applications and resources.
type Project struct {
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	Name          string    `json:"name"`
	Slug          string    `json:"slug"`
	RepositoryURL string    `json:"repository_url,omitempty"`
	Branch        string    `json:"branch,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Node represents a compute node. In single-node architecture, there is 1 authoritative registered node.
type Node struct {
	ID                string    `json:"id"`
	Hostname          string    `json:"hostname"`
	Arch              string    `json:"arch"`
	OS                string    `json:"os"`
	Kernel            string    `json:"kernel"`
	PodmanVersion     string    `json:"podman_version"`
	TotalCPUMillis    int64     `json:"total_cpu_millis"`
	TotalMemoryBytes  int64     `json:"total_memory_bytes"`
	TotalStorageBytes int64     `json:"total_storage_bytes"`
	AllocatedCPU      int64     `json:"allocated_cpu"`
	AllocatedMemory   int64     `json:"allocated_memory"`
	AllocatedStorage  int64     `json:"allocated_storage"`
	Status            string    `json:"status"` // ready, degraded, offline
	IPAddress         string    `json:"ip_address"`
	LastHeartbeat     time.Time `json:"last_heartbeat"`
	CreatedAt         time.Time `json:"created_at"`
}

// VPC represents a tenant's isolated virtual private cloud network.
type VPC struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Name      string    `json:"name"`
	CIDR      string    `json:"cidr"` // e.g. "10.100.0.0/16"
	Bridge    string    `json:"bridge"`
	CreatedAt time.Time `json:"created_at"`
}

// Subnet represents an isolated subnet within a VPC.
type Subnet struct {
	ID        string    `json:"id"`
	VPCID     string    `json:"vpc_id"`
	Name      string    `json:"name"`
	CIDR      string    `json:"cidr"` // e.g. "10.100.1.0/24"
	Gateway   string    `json:"gateway"`
	Netavark  string    `json:"netavark_network_name"`
	CreatedAt time.Time `json:"created_at"`
}

// Volume represents a persistent local storage volume independent of containers.
type Volume struct {
	ID             string    `json:"id"`
	TenantID       string    `json:"tenant_id"`
	ProjectID      string    `json:"project_id"`
	Name           string    `json:"name"`
	Driver         string    `json:"driver"` // "local", "podman"
	HostPath       string    `json:"host_path"`
	SizeMB         int64     `json:"size_mb"`
	AttachedApp    string    `json:"attached_app,omitempty"`
	AttachedMount  string    `json:"attached_mount,omitempty"`
	Status         string    `json:"status"` // "available", "in-use", "degraded"
	CreatedAt      time.Time `json:"created_at"`
}

// Workload represents an application deployed onto the node.
type Workload struct {
	ID              string    `json:"id"`
	ProjectID       string    `json:"project_id"`
	VPCID           string    `json:"vpc_id"`
	SubnetID        string    `json:"subnet_id"`
	Name            string    `json:"name"`
	ImageTag        string    `json:"image_tag"`
	ImageDigest     string    `json:"image_digest"`
	CommitSHA       string    `json:"commit_sha"`
	ContainerID     string    `json:"container_id,omitempty"`
	Status          string    `json:"status"` // running, stopped, deploying, failed, rolled_back
	HealthStatus    string    `json:"health_status"` // healthy, unhealthy, pending
	InternalIP      string    `json:"internal_ip,omitempty"`
	HostPort        int       `json:"host_port,omitempty"`
	ContainerPort   int       `json:"container_port,omitempty"`
	IngressDomain   string    `json:"ingress_domain,omitempty"`
	CurrentRelease  int       `json:"current_release"`
	QuadletUnitName string    `json:"quadlet_unit_name"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Deployment represents an immutable deployment operation and release.
type Deployment struct {
	ID            string    `json:"id"`
	WorkloadID    string    `json:"workload_id"`
	ProjectID     string    `json:"project_id"`
	ReleaseNumber int       `json:"release_number"`
	CommitSHA     string    `json:"commit_sha"`
	ImageTag      string    `json:"image_tag"`
	ImageDigest   string    `json:"image_digest"`
	ManifestYAML  string    `json:"manifest_yaml"`
	QuadletSpec   string    `json:"quadlet_spec"`
	Status        string    `json:"status"` // queued, building, deploying, running, failed, rolled_back
	Logs          string    `json:"logs,omitempty"`
	ErrorMessage  string    `json:"error_message,omitempty"`
	StartedAt     time.Time `json:"started_at"`
	CompletedAt   time.Time `json:"completed_at,omitempty"`
}

// Job represents a background durable task backed by SQLite.
type Job struct {
	ID             string     `json:"id"`
	Type           string     `json:"type"` // build_and_deploy, rollback, volume_backup, wal_checkpoint, container_run, workflow_run, http_webhook
	Status         string     `json:"status"` // QUEUED, RUNNING, COMPLETED, FAILED, RETRYING
	PayloadJSON    string     `json:"payload_json"`
	IdempotencyKey string     `json:"idempotency_key,omitempty"`
	RetryCount     int        `json:"retry_count"`
	MaxRetries     int        `json:"max_retries"`
	WorkerID       string     `json:"worker_id,omitempty"`
	ErrorDetails   string     `json:"error_details,omitempty"`
	Logs           string     `json:"logs,omitempty"`
	ScheduleID     string     `json:"schedule_id,omitempty"`
	TriggerType    string     `json:"trigger_type,omitempty"` // cron, manual, webhook
	ExitCode       int        `json:"exit_code"`
	ScheduledAt    time.Time  `json:"scheduled_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// Schedule represents a user-configured scheduled cron job.
type Schedule struct {
	ID                string     `json:"id"`
	TenantID          string     `json:"tenant_id"`
	Name              string     `json:"name"`
	Description       string     `json:"description,omitempty"`
	CronExpression    string     `json:"cron_expression"`
	HumanSchedule     string     `json:"human_schedule,omitempty"`
	JobType           string     `json:"job_type"` // container, workflow, http
	TargetSpecJSON    string     `json:"target_spec_json"`
	TargetSpec        *ScheduleTargetSpec `json:"target_spec,omitempty"`
	ConcurrencyPolicy string     `json:"concurrency_policy"` // Forbid, Allow
	MaxRetries        int        `json:"max_retries"`
	TimeoutSeconds    int        `json:"timeout_seconds"`
	Status            string     `json:"status"` // active, paused
	LastRunAt         *time.Time `json:"last_run_at,omitempty"`
	LastRunStatus     string     `json:"last_run_status,omitempty"` // SUCCESS, FAILED, RUNNING
	NextRunAt         time.Time  `json:"next_run_at"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// ScheduleTargetSpec describes the workload payload for scheduled executions.
type ScheduleTargetSpec struct {
	// Container execution
	Image       string            `json:"image,omitempty"`
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Volumes     []string          `json:"volumes,omitempty"`
	CPURequest  string            `json:"cpu_request,omitempty"`
	MemRequest  string            `json:"mem_request,omitempty"`

	// Workflow execution
	WorkflowName string           `json:"workflow_name,omitempty"`

	// HTTP webhook execution
	HTTPURL     string            `json:"http_url,omitempty"`
	HTTPMethod  string            `json:"http_method,omitempty"`
	HTTPHeaders map[string]string `json:"http_headers,omitempty"`
	HTTPBody    string            `json:"http_body,omitempty"`
}

// CreateScheduleRequest represents payload to create a new scheduled job.
type CreateScheduleRequest struct {
	TenantID          string              `json:"tenant_id,omitempty"`
	Name              string              `json:"name"`
	Description       string              `json:"description,omitempty"`
	CronExpression    string              `json:"cron_expression"`
	JobType           string              `json:"job_type"` // container, workflow, http
	TargetSpec        ScheduleTargetSpec  `json:"target_spec"`
	ConcurrencyPolicy string              `json:"concurrency_policy,omitempty"` // Forbid, Allow
	MaxRetries        int                 `json:"max_retries,omitempty"`
	TimeoutSeconds    int                 `json:"timeout_seconds,omitempty"`
}

// UpdateScheduleRequest represents payload to modify an existing scheduled job.
type UpdateScheduleRequest struct {
	Name              string              `json:"name,omitempty"`
	Description       string              `json:"description,omitempty"`
	CronExpression    string              `json:"cron_expression,omitempty"`
	JobType           string              `json:"job_type,omitempty"`
	TargetSpec        *ScheduleTargetSpec `json:"target_spec,omitempty"`
	ConcurrencyPolicy string              `json:"concurrency_policy,omitempty"`
	MaxRetries        *int                `json:"max_retries,omitempty"`
	TimeoutSeconds    *int                `json:"timeout_seconds,omitempty"`
}

// AuditEvent represents an immutable audit log entry.
type AuditEvent struct {
	ID           int64     `json:"id"`
	Actor        string    `json:"actor"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	IPAddress    string    `json:"ip_address,omitempty"`
	Details      string    `json:"details,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// DatabaseStatus provides health and WAL metrics.
type DatabaseStatus struct {
	Mode             string `json:"mode"`
	ForeignKeys      bool   `json:"foreign_keys"`
	BusyTimeoutMs    int    `json:"busy_timeout_ms"`
	Synchronous      string `json:"synchronous"`
	WALSizeBytes     int64  `json:"wal_size_bytes"`
	DBSizeBytes      int64  `json:"db_size_bytes"`
	OpenConnections  int    `json:"open_connections"`
	MaxOpenConns     int    `json:"max_open_conns"`
	PendingCheckpts  int    `json:"pending_checkpoints"`
	LastBackupTime   string `json:"last_backup_time,omitempty"`
	LastBackupPath   string `json:"last_backup_path,omitempty"`
	Healthy          bool   `json:"healthy"`
}

// WorkflowRun represents an execution of a source -> Containerfile -> deploy.yaml pipeline.
type WorkflowRun struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	TargetType    string    `json:"target_type"` // "container" or "pod"
	Status        string    `json:"status"`      // "QUEUED", "BUILDING", "DEPLOYING", "SUCCESS", "FAILED"
	Stage         string    `json:"stage"`       // "init", "build", "deploy", "completed", "failed"
	ImageTag      string    `json:"image_tag"`
	SourceType    string    `json:"source_type"` // "inline", "git", "path"
	SourceSummary string    `json:"source_summary"`
	Containerfile string    `json:"containerfile"`
	DeployYAML    string    `json:"deploy_yaml"`
	BuildLogs     string    `json:"build_logs"`
	DeployLogs    string    `json:"deploy_logs"`
	TargetID      string    `json:"target_id"`
	TargetName    string    `json:"target_name"`
	ErrorMessage  string    `json:"error_message,omitempty"`
	DurationMs    int64     `json:"duration_ms"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// WorkflowRunRequest represents the incoming submission to build and deploy.
type WorkflowRunRequest struct {
	Name          string            `json:"name"`
	TargetType    string            `json:"target_type"` // "container" or "pod"
	SourceType    string            `json:"source_type"` // "inline", "git", "path"
	SourceFiles   map[string]string `json:"source_files,omitempty"`
	GitURL        string            `json:"git_url,omitempty"`
	GitBranch     string            `json:"git_branch,omitempty"`
	LocalPath     string            `json:"local_path,omitempty"`
	Containerfile string            `json:"containerfile"`
	DeployYAML    string            `json:"deploy_yaml"`
	ImageTag      string            `json:"image_tag"`
	Ports         []string          `json:"ports,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
}

// -------------------------------------------------------------
// Load Balancer as a Service (LBaaS) Models
// -------------------------------------------------------------

// LoadBalancer represents an LBaaS instance managing L4/L7 ingress traffic.
type LoadBalancer struct {
	ID            string        `json:"id"`
	TenantID      string        `json:"tenant_id"`
	VPCID         string        `json:"vpc_id,omitempty"`
	Name          string        `json:"name"`
	Description   string        `json:"description,omitempty"`
	Type          string        `json:"type"`      // "l4", "l7", "hybrid"
	PublicIP      string        `json:"public_ip"` // Bound Floating IP / VIP
	Status        string        `json:"status"`    // "active", "provisioning", "error", "disabled"
	SSLCertSecret string        `json:"ssl_cert_secret,omitempty"`
	SSLCertType   string        `json:"ssl_cert_type,omitempty"` // "auto", "secret", "custom"
	DNSName       string        `json:"dns_name,omitempty"`      // e.g. "pd-lb.procloud.net"
	CNAME         string        `json:"cname,omitempty"`         // e.g. "pd-lb.procloud.net"
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
	Listeners     []*LBListener `json:"listeners,omitempty"`
	Pools         []*LBPool     `json:"pools,omitempty"`
}

// LBListener represents a frontend listening port and protocol on the Load Balancer.
type LBListener struct {
	ID             string        `json:"id"`
	LoadBalancerID string        `json:"loadbalancer_id"`
	Name           string        `json:"name"`
	Port           int           `json:"port"`
	Protocol       string        `json:"protocol"` // "HTTP", "HTTPS", "TCP", "UDP"
	SSLCertSecret  string        `json:"ssl_cert_secret,omitempty"`
	SSLCertType    string        `json:"ssl_cert_type,omitempty"` // "auto", "secret", "custom"
	DefaultPoolID  string        `json:"default_pool_id,omitempty"`
	HTTPRedirect   bool          `json:"http_redirect"`
	CreatedAt      time.Time     `json:"created_at"`
	Policies       []*LBL7Policy `json:"policies,omitempty"`
}

// LBPool represents an upstream backend group with load balancing algorithm and health monitor.
type LBPool struct {
	ID                       string      `json:"id"`
	LoadBalancerID           string      `json:"loadbalancer_id"`
	Name                     string      `json:"name"`
	Protocol                 string      `json:"protocol"` // "HTTP", "HTTPS", "TCP", "UDP"
	Algorithm                string      `json:"algorithm"` // "round_robin", "least_conn", "ip_hash"
	HealthPath               string      `json:"health_path"`
	HealthIntervalSec        int         `json:"health_interval_sec"`
	HealthTimeoutSec         int         `json:"health_timeout_sec"`
	HealthUnhealthyThreshold int         `json:"health_unhealthy_threshold"`
	CreatedAt                time.Time   `json:"created_at"`
	Members                  []*LBMember `json:"members,omitempty"`
}

// LBMember represents a single upstream destination (container, pod, or IP) inside a pool.
type LBMember struct {
	ID         string    `json:"id"`
	PoolID     string    `json:"pool_id"`
	TargetType string    `json:"target_type"` // "container", "pod", "ip"
	TargetRef  string    `json:"target_ref"`  // Name or ID of container/pod
	IP         string    `json:"ip"`
	Port       int       `json:"port"`
	Weight     int       `json:"weight"`
	Status     string    `json:"status"` // "healthy", "unhealthy", "draining"
	CreatedAt  time.Time `json:"created_at"`
}

// LBL7Policy represents a Layer 7 routing rule matching host or path prefix.
type LBL7Policy struct {
	ID           string    `json:"id"`
	ListenerID   string    `json:"listener_id"`
	Name         string    `json:"name"`
	Action       string    `json:"action"`    // "FORWARD"
	RuleType     string    `json:"rule_type"` // "PATH_PREFIX", "HOST_HEADER"
	RuleValue    string    `json:"rule_value"`
	TargetPoolID string    `json:"target_pool_id"`
	Priority     int       `json:"priority"`
	CreatedAt    time.Time `json:"created_at"`
}

// LBaaS Request DTOs
type CreateLoadBalancerRequest struct {
	TenantID      string `json:"tenant_id"`
	VPCID         string `json:"vpc_id,omitempty"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	Type          string `json:"type"`      // "l4", "l7", "hybrid"
	PublicIP      string `json:"public_ip"` // VIP
	SSLCertSecret string `json:"ssl_cert_secret,omitempty"`
	SSLCertType   string `json:"ssl_cert_type,omitempty"`
	SSLCertData   string `json:"ssl_cert_data,omitempty"`
	SSLKeyData    string `json:"ssl_key_data,omitempty"`
}

type AttachSSLSecretRequest struct {
	SSLCertType   string `json:"ssl_cert_type"`             // "secret", "custom", "auto"
	SSLCertSecret string `json:"ssl_cert_secret,omitempty"` // Name of secret in vault
	SSLCertData   string `json:"ssl_cert_data,omitempty"`   // PEM Certificate if manually adding
	SSLKeyData    string `json:"ssl_key_data,omitempty"`    // PEM Private Key if manually adding
}

type CreateListenerRequest struct {
	Name            string `json:"name"`
	Port            int    `json:"port"`
	Protocol        string `json:"protocol"` // "HTTP", "HTTPS", "TCP", "UDP"
	SSLCertSecret   string `json:"ssl_cert_secret,omitempty"`
	SSLSecretName   string `json:"ssl_secret_name,omitempty"` // Alias for UI compatibility
	SSLCertType     string `json:"ssl_cert_type,omitempty"`   // "auto", "secret", "custom"
	SSLCertData     string `json:"ssl_cert_data,omitempty"`   // PEM Certificate for custom
	SSLKeyData      string `json:"ssl_key_data,omitempty"`    // PEM Private Key for custom
	DefaultPoolID   string `json:"default_pool_id,omitempty"`
	HTTPRedirect    bool   `json:"http_redirect"`
	RedirectToHTTPS bool   `json:"redirect_to_https"` // Alias for UI compatibility
}

type CreatePoolRequest struct {
	Name                     string `json:"name"`
	Protocol                 string `json:"protocol"` // "HTTP", "HTTPS", "TCP", "UDP"
	Algorithm                string `json:"algorithm"`
	HealthPath               string `json:"health_path,omitempty"`
	HealthIntervalSec        int    `json:"health_interval_sec,omitempty"`
	HealthTimeoutSec         int    `json:"health_timeout_sec,omitempty"`
	HealthUnhealthyThreshold int    `json:"health_unhealthy_threshold,omitempty"`
}

type AttachMemberRequest struct {
	TargetType string `json:"target_type"` // "container", "pod", "ip"
	TargetRef  string `json:"target_ref,omitempty"`
	IP         string `json:"ip,omitempty"`
	Port       int    `json:"port"`
	Weight     int    `json:"weight,omitempty"`
}

type CreatePolicyRequest struct {
	Name         string `json:"name"`
	RuleType     string `json:"rule_type"` // "PATH_PREFIX", "HOST_HEADER"
	RuleValue    string `json:"rule_value"`
	TargetPoolID string `json:"target_pool_id"`
	Priority     int    `json:"priority,omitempty"`
}

// LBMetrics represents real-time operational telemetry for a Load Balancer instance.
type LBMetrics struct {
	LoadBalancerID string            `json:"load_balancer_id"`
	Name           string            `json:"name"`
	VIP            string            `json:"vip"`
	TotalRequests  uint64            `json:"total_requests"`
	RequestsPerSec float64           `json:"requests_per_sec"`
	ActiveConns    int               `json:"active_conns"`
	BytesIn        uint64            `json:"bytes_in"`
	BytesOut       uint64            `json:"bytes_out"`
	TotalErrors    uint64            `json:"total_errors"`
	ErrorRatePct   float64           `json:"error_rate_pct"`
	Status2xx      uint64            `json:"status_2xx"`
	Status3xx      uint64            `json:"status_3xx"`
	Status4xx      uint64            `json:"status_4xx"`
	Status5xx      uint64            `json:"status_5xx"`
	AvgLatencyMs   float64           `json:"avg_latency_ms"`
	P95LatencyMs   float64           `json:"p95_latency_ms"`
	UpstreamHealth []*LBMemberHealth `json:"upstream_health"`
	TrafficHistory []*LBTrafficPoint `json:"traffic_history"`
	RecentLogs     []*LBLogEntry     `json:"recent_logs"`
	SampleTime     time.Time         `json:"sample_time"`
}

// LBMemberHealth represents health and latency telemetry for an individual upstream member.
type LBMemberHealth struct {
	MemberID  string  `json:"member_id"`
	TargetRef string  `json:"target_ref"`
	IP        string  `json:"ip"`
	Port      int     `json:"port"`
	Weight    int     `json:"weight"`
	Status    string  `json:"status"` // "healthy", "unhealthy", "draining"
	LatencyMs float64 `json:"latency_ms"`
	PoolName  string  `json:"pool_name"`
}

// LBTrafficPoint represents a historical sample point for charts.
type LBTrafficPoint struct {
	Timestamp int64   `json:"timestamp"` // unix seconds
	RPS       float64 `json:"rps"`
	Errors    uint64  `json:"errors"`
	LatencyMs float64 `json:"latency_ms"`
}

// LBLogEntry represents a sampled or recent ingress access/error log event.
type LBLogEntry struct {
	Timestamp  time.Time `json:"timestamp"`
	ClientIP   string    `json:"client_ip"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	StatusCode int       `json:"status_code"`
	LatencyMs  float64   `json:"latency_ms"`
	Upstream   string    `json:"upstream"`
}

// SimulateLBTrafficRequest is the request payload to simulate synthetic traffic for testing.
type SimulateLBTrafficRequest struct {
	Count        int     `json:"count"`          // Number of requests to simulate
	ErrorRatePct float64 `json:"error_rate_pct"` // Simulated error rate (e.g. 5.0 for 5%)
}

// -------------------------------------------------------------
// DNS Service as a Service (DNSaaS) Models
// -------------------------------------------------------------

// DNSZone represents a private or public DNS hosted zone.
type DNSZone struct {
	ID          string       `json:"id"`
	TenantID    string       `json:"tenant_id"`
	VPCID       string       `json:"vpc_id,omitempty"`
	Name        string       `json:"name"` // e.g. "corp.internal"
	Type        string       `json:"type"` // "private" or "public"
	Description string       `json:"description,omitempty"`
	Status      string       `json:"status"` // "active"
	RecordCount int          `json:"record_count"`
	Records     []*DNSRecord `json:"records,omitempty"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// DNSRecord represents an authoritative resource record within a zone.
type DNSRecord struct {
	ID            string    `json:"id"`
	ZoneID        string    `json:"zone_id"`
	Name          string    `json:"name"` // e.g. "api", "db", "@", "*"
	Type          string    `json:"type"` // "A", "AAAA", "CNAME", "TXT", "SRV", "PTR"
	Value         string    `json:"value"`
	TTL           int       `json:"ttl"`
	RoutingPolicy string    `json:"routing_policy"` // "simple", "weighted"
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// DNS Request DTOs
type CreateDNSZoneRequest struct {
	TenantID    string `json:"tenant_id"`
	VPCID       string `json:"vpc_id,omitempty"`
	Name        string `json:"name"`
	Type        string `json:"type"` // "private", "public"
	Description string `json:"description,omitempty"`
}

type CreateDNSRecordRequest struct {
	Name          string `json:"name"`
	Type          string `json:"type"` // "A", "AAAA", "CNAME", "TXT", "SRV", "PTR"
	Value         string `json:"value"`
	TTL           int    `json:"ttl,omitempty"`
	RoutingPolicy string `json:"routing_policy,omitempty"`
}

type DNSQueryRequest struct {
	ZoneName string `json:"zone_name,omitempty"`
	Host     string `json:"host"`
	Type     string `json:"type"` // e.g. "A"
}

type DNSQueryResponse struct {
	Host     string       `json:"host"`
	Type     string       `json:"type"`
	Answers  []*DNSRecord `json:"answers"`
	Resolved string       `json:"resolved,omitempty"`
	Status   string       `json:"status"` // "NOERROR", "NXDOMAIN"
}

// -------------------------------------------------------------
// ProGit Git Service as a Service (GaaS) Models
// -------------------------------------------------------------

// GitRepository represents a ProGit-managed Git repository hosted in ProCloud.
type GitRepository struct {
	ID                string            `json:"id"`
	TenantID          string            `json:"tenant_id"`
	Owner             string            `json:"owner"`
	Name              string            `json:"name"`
	FullName          string            `json:"full_name"`
	Description       string            `json:"description,omitempty"`
	Visibility        string            `json:"visibility"` // "public", "private", "internal"
	DefaultBranch     string            `json:"default_branch"`
	CloneURL          string            `json:"clone_url"`
	SSHURL            string            `json:"ssh_url,omitempty"`
	StoragePath       string            `json:"storage_path,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	AutoDeploy        bool              `json:"auto_deploy"`
	SyncedWithProGit  bool              `json:"synced_progit_oss"`
	CommitCount       int               `json:"commit_count"`
	BranchCount       int               `json:"branch_count"`
	SizeKB            int64             `json:"size_kb"`
	CreatedBy         string            `json:"created_by"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

// GitWebhook represents an outbound webhook attached to a ProGit repository.
type GitWebhook struct {
	ID              string     `json:"id"`
	RepoID          string     `json:"repo_id"`
	URL             string     `json:"url"`
	Secret          string     `json:"secret,omitempty"`
	Events          string     `json:"events"` // e.g. "push"
	Active          bool       `json:"active"`
	LastStatus      int        `json:"last_status"`
	LastTriggeredAt *time.Time `json:"last_triggered_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

// GitToken represents a Personal Access Token for Git Smart HTTP authentication.
type GitToken struct {
	ID          string     `json:"id"`
	UserID      string     `json:"user_id"`
	Username    string     `json:"username"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	TokenHash   string     `json:"-"`
	Scopes      string     `json:"scopes"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type GitTreeEntry struct {
	Mode string `json:"mode"`
	Type string `json:"type"` // "blob" or "tree"
	SHA  string `json:"sha"`
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size,omitempty"`
}

type GitCommitInfo struct {
	SHA       string    `json:"sha"`
	ShortSHA  string    `json:"short_sha"`
	Author    string    `json:"author"`
	Email     string    `json:"email"`
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
}

type GitBranchInfo struct {
	Name      string `json:"name"`
	CommitSHA string `json:"commit_sha"`
	IsDefault bool   `json:"is_default"`
}

type CreateGitRepoRequest struct {
	TenantID      string            `json:"tenant_id,omitempty"`
	Owner         string            `json:"owner,omitempty"`
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	Visibility    string            `json:"visibility,omitempty"`
	DefaultBranch string            `json:"default_branch,omitempty"`
	InitReadme    bool              `json:"init_readme"`
	Template      string            `json:"template,omitempty"` // "empty", "node", "python", "go", "nginx"
	ImportURL     string            `json:"import_url,omitempty"`
	AutoDeploy    bool              `json:"auto_deploy"`
	Labels        map[string]string `json:"labels,omitempty"`
}

type UpdateGitRepoRequest struct {
	Description   *string           `json:"description,omitempty"`
	Visibility    *string           `json:"visibility,omitempty"`
	DefaultBranch *string           `json:"default_branch,omitempty"`
	AutoDeploy    *bool             `json:"auto_deploy,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
}

type GitFileCommitRequest struct {
	Branch      string `json:"branch,omitempty"`
	Path        string `json:"path"`
	Content     string `json:"content"`
	Message     string `json:"message,omitempty"`
	AuthorName  string `json:"author_name,omitempty"`
	AuthorEmail string `json:"author_email,omitempty"`
}

type GitBranchRequest struct {
	Name    string `json:"name"`
	FromRef string `json:"from_ref,omitempty"`
}

type CreateGitWebhookRequest struct {
	URL    string `json:"url"`
	Secret string `json:"secret,omitempty"`
	Events string `json:"events,omitempty"`
	Active *bool  `json:"active,omitempty"`
}

type CreateGitTokenRequest struct {
	Name   string `json:"name"`
	Scopes string `json:"scopes,omitempty"`
}

// -------------------------------------------------------------
// Database as a Service (DBaaS) Models
// -------------------------------------------------------------

// DBCluster represents a managed single-node or multi-node database cluster.
type DBCluster struct {
	ID               string            `json:"id"`
	TenantID         string            `json:"tenant_id"`
	Name             string            `json:"name"`
	Engine           string            `json:"engine"`   // "postgresql", "mysql", "mongodb", "redis"
	Version          string            `json:"version"`  // e.g. "16-alpine", "8.4", "7", "7-alpine"
	Topology         string            `json:"topology"` // "single" or "multi-node"
	NodeCount        int               `json:"node_count"`
	Status           string            `json:"status"` // "running", "stopped", "degraded", "provisioning"
	DatabaseName     string            `json:"database_name"`
	Username         string            `json:"username"`
	SecretName       string            `json:"secret_name"`
	NetworkName      string            `json:"network_name"`
	DNSZoneID        string            `json:"dns_zone_id,omitempty"`
	DNSEndpoint      string            `json:"dns_endpoint,omitempty"`
	LoadBalancerID   string            `json:"loadbalancer_id,omitempty"`
	LBEndpoint       string            `json:"lb_endpoint,omitempty"`
	Port             int               `json:"port"`
	ReadPort         int               `json:"read_port,omitempty"`
	ConnectionURI    string            `json:"connection_uri"`
	ReadOnlyURI      string            `json:"read_only_uri,omitempty"`
	Labels           map[string]string `json:"labels,omitempty"`
	BackupScheduleID string            `json:"backup_schedule_id,omitempty"`
	BackupCount      int               `json:"backup_count"`
	Nodes            []*DBNode         `json:"nodes,omitempty"`
	CreatedBy        string            `json:"created_by"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

// DBNode represents an individual container node belonging to a DBaaS cluster.
type DBNode struct {
	ID          string    `json:"id"`
	ClusterID   string    `json:"cluster_id"`
	Name        string    `json:"name"`
	ContainerID string    `json:"container_id"`
	VolumeName  string    `json:"volume_name"`
	Role        string    `json:"role"` // "primary", "replica", "sentinel"
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	InternalIP  string    `json:"internal_ip"`
	Status      string    `json:"status"` // "running", "stopped", "error"
	CreatedAt   time.Time `json:"created_at"`
}

// DBBackup represents a point-in-time logical/snapshot backup of a DBaaS cluster.
type DBBackup struct {
	ID          string    `json:"id"`
	ClusterID   string    `json:"cluster_id"`
	Engine      string    `json:"engine"`
	Status      string    `json:"status"` // "completed", "failed"
	SizeKB      int64     `json:"size_kb"`
	StoragePath string    `json:"storage_path"`
	Summary     string    `json:"summary,omitempty"`
	TriggeredBy string    `json:"triggered_by"`
	CreatedAt   time.Time `json:"created_at"`
}

type CreateDBClusterRequest struct {
	TenantID       string            `json:"tenant_id,omitempty"`
	Name           string            `json:"name"`
	Engine         string            `json:"engine"`   // "postgresql", "mysql", "mongodb", "redis"
	Version        string            `json:"version,omitempty"`
	Topology       string            `json:"topology,omitempty"` // "single" or "multi-node"
	NodeCount      int               `json:"node_count,omitempty"`
	DatabaseName   string            `json:"database_name,omitempty"`
	Username       string            `json:"username,omitempty"`
	Password       string            `json:"password,omitempty"`
	NetworkName    string            `json:"network_name,omitempty"`
	Port           int               `json:"port,omitempty"`
	EnableLB       bool              `json:"enable_lb"`
	EnableDNS      bool              `json:"enable_dns"`
	AutoBackupCron string            `json:"auto_backup_cron,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
}

type ScaleDBClusterRequest struct {
	NodeCount int `json:"node_count"`
}

type DBExecQueryRequest struct {
	Command string `json:"command"`
}

