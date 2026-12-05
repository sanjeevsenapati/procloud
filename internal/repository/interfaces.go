package repository

import (
	"context"
	"time"

	"procloud.io/procloud/pkg/protocol"
)

type NodeRepository interface {
	RegisterNode(ctx context.Context, node *protocol.Node) error
	GetNode(ctx context.Context, id string) (*protocol.Node, error)
	GetPrimaryNode(ctx context.Context) (*protocol.Node, error)
	UpdateNodeHeartbeat(ctx context.Context, id string, status string) error
	UpdateNodeResources(ctx context.Context, id string, allocCPU, allocMem, allocStorage int64) error
}

type UserRepository interface {
	CreateUser(ctx context.Context, user *protocol.User) error
	GetUserByUsername(ctx context.Context, username string) (*protocol.User, error)
	GetUserByID(ctx context.Context, id string) (*protocol.User, error)
	ListUsers(ctx context.Context, tenantID, role string) ([]*protocol.User, error)
	UpdateUser(ctx context.Context, user *protocol.User) error
	UpdateUserPassword(ctx context.Context, id, passwordHash string) error
	DeleteUser(ctx context.Context, id string) error
	CountUsers(ctx context.Context) (int, error)
}

type TenantRepository interface {
	CreateTenant(ctx context.Context, tenant *protocol.Tenant) error
	GetTenantByID(ctx context.Context, id string) (*protocol.Tenant, error)
	GetTenantBySlug(ctx context.Context, slug string) (*protocol.Tenant, error)
	ListTenants(ctx context.Context) ([]*protocol.Tenant, error)
	UpdateTenant(ctx context.Context, tenant *protocol.Tenant) error
	DeleteTenant(ctx context.Context, id string) error
	GetTenantMemberCount(ctx context.Context, tenantID string) (int, error)

	CreateProject(ctx context.Context, project *protocol.Project) error
	GetProjectByID(ctx context.Context, id string) (*protocol.Project, error)
	ListProjectsByTenant(ctx context.Context, tenantID string) ([]*protocol.Project, error)
}

type VPCRepository interface {
	CreateVPC(ctx context.Context, vpc *protocol.VPC) error
	GetVPCByID(ctx context.Context, id string) (*protocol.VPC, error)
	ListVPCsByTenant(ctx context.Context, tenantID string) ([]*protocol.VPC, error)

	CreateSubnet(ctx context.Context, subnet *protocol.Subnet) error
	GetSubnetByID(ctx context.Context, id string) (*protocol.Subnet, error)
	ListSubnetsByVPC(ctx context.Context, vpcID string) ([]*protocol.Subnet, error)
}

type VolumeRepository interface {
	CreateVolume(ctx context.Context, volume *protocol.Volume) error
	GetVolumeByID(ctx context.Context, id string) (*protocol.Volume, error)
	GetVolumeByName(ctx context.Context, tenantID, name string) (*protocol.Volume, error)
	ListVolumesByTenant(ctx context.Context, tenantID string) ([]*protocol.Volume, error)
	UpdateVolumeAttachment(ctx context.Context, id, appName, mountPath, status string) error
	DeleteVolume(ctx context.Context, id string) error
}

type WorkloadRepository interface {
	CreateWorkload(ctx context.Context, wl *protocol.Workload) error
	GetWorkloadByID(ctx context.Context, id string) (*protocol.Workload, error)
	GetWorkloadByName(ctx context.Context, projectID, name string) (*protocol.Workload, error)
	ListWorkloadsByProject(ctx context.Context, projectID string) ([]*protocol.Workload, error)
	ListAllWorkloads(ctx context.Context) ([]*protocol.Workload, error)
	UpdateWorkloadStatus(ctx context.Context, id, status, healthStatus, containerID, internalIP string) error
	UpdateWorkloadRelease(ctx context.Context, id string, releaseNum int, imageTag, imageDigest, commitSHA string) error
	DeleteWorkload(ctx context.Context, id string) error
}

type DeploymentRepository interface {
	CreateDeployment(ctx context.Context, d *protocol.Deployment) error
	GetDeploymentByID(ctx context.Context, id string) (*protocol.Deployment, error)
	GetLatestDeployment(ctx context.Context, workloadID string) (*protocol.Deployment, error)
	GetDeploymentByRelease(ctx context.Context, workloadID string, releaseNum int) (*protocol.Deployment, error)
	ListDeploymentsByWorkload(ctx context.Context, workloadID string) ([]*protocol.Deployment, error)
	UpdateDeploymentStatus(ctx context.Context, id, status, errorMsg string, completedAt *time.Time) error
	AppendDeploymentLogs(ctx context.Context, id, logChunk string) error
}

type JobRepository interface {
	EnqueueJob(ctx context.Context, job *protocol.Job) error
	ClaimNextJob(ctx context.Context, workerID string) (*protocol.Job, error)
	CompleteJob(ctx context.Context, id string) error
	CompleteJobWithOutput(ctx context.Context, id string, logs string, exitCode int) error
	FailJob(ctx context.Context, id string, errStr string, retryIn *time.Duration) error
	FailJobWithOutput(ctx context.Context, id string, errStr string, logs string, exitCode int, retryIn *time.Duration) error
	RecoverInterruptedJobs(ctx context.Context) (int, error)
	GetJobByID(ctx context.Context, id string) (*protocol.Job, error)
	ListRecentJobs(ctx context.Context, limit int) ([]*protocol.Job, error)
	ListJobsBySchedule(ctx context.Context, scheduleID string, limit int) ([]*protocol.Job, error)
	IsScheduleRunning(ctx context.Context, scheduleID string) (bool, error)
}

type ScheduleRepository interface {
	CreateSchedule(ctx context.Context, s *protocol.Schedule) error
	GetScheduleByID(ctx context.Context, id string) (*protocol.Schedule, error)
	ListSchedules(ctx context.Context, tenantID string) ([]*protocol.Schedule, error)
	ListDueSchedules(ctx context.Context, now time.Time) ([]*protocol.Schedule, error)
	UpdateSchedule(ctx context.Context, s *protocol.Schedule) error
	UpdateScheduleStatus(ctx context.Context, id string, status string) error
	RecordScheduleRun(ctx context.Context, id string, lastRun time.Time, nextRun time.Time, status string) error
	DeleteSchedule(ctx context.Context, id string) error
}

type AuditRepository interface {
	RecordEvent(ctx context.Context, event *protocol.AuditEvent) error
	ListRecentEvents(ctx context.Context, limit int) ([]*protocol.AuditEvent, error)
}

type WorkflowRepository interface {
	CreateWorkflowRun(ctx context.Context, run *protocol.WorkflowRun) error
	GetWorkflowRun(ctx context.Context, id string) (*protocol.WorkflowRun, error)
	ListWorkflowRuns(ctx context.Context, limit int) ([]*protocol.WorkflowRun, error)
	UpdateWorkflowRun(ctx context.Context, run *protocol.WorkflowRun) error
	DeleteWorkflowRun(ctx context.Context, id string) error
}

type LoadBalancerRepository interface {
	CreateLoadBalancer(ctx context.Context, lb *protocol.LoadBalancer) error
	GetLoadBalancerByID(ctx context.Context, id string) (*protocol.LoadBalancer, error)
	ListLoadBalancers(ctx context.Context, tenantID string) ([]*protocol.LoadBalancer, error)
	UpdateLoadBalancer(ctx context.Context, lb *protocol.LoadBalancer) error
	DeleteLoadBalancer(ctx context.Context, id string) error

	CreateListener(ctx context.Context, listener *protocol.LBListener) error
	GetListenerByID(ctx context.Context, id string) (*protocol.LBListener, error)
	ListListenersByLB(ctx context.Context, lbID string) ([]*protocol.LBListener, error)
	UpdateListener(ctx context.Context, listener *protocol.LBListener) error
	DeleteListener(ctx context.Context, id string) error

	CreatePool(ctx context.Context, pool *protocol.LBPool) error
	GetPoolByID(ctx context.Context, id string) (*protocol.LBPool, error)
	ListPoolsByLB(ctx context.Context, lbID string) ([]*protocol.LBPool, error)
	DeletePool(ctx context.Context, id string) error

	CreateMember(ctx context.Context, member *protocol.LBMember) error
	GetMemberByID(ctx context.Context, id string) (*protocol.LBMember, error)
	ListMembersByPool(ctx context.Context, poolID string) ([]*protocol.LBMember, error)
	UpdateMemberStatus(ctx context.Context, id, status string) error
	DeleteMember(ctx context.Context, id string) error

	CreatePolicy(ctx context.Context, policy *protocol.LBL7Policy) error
	ListPoliciesByListener(ctx context.Context, listenerID string) ([]*protocol.LBL7Policy, error)
	DeletePolicy(ctx context.Context, id string) error
}

// DNSRepository handles storage for DNS hosted zones and authoritative resource records.
type DNSRepository interface {
	CreateZone(ctx context.Context, zone *protocol.DNSZone) error
	GetZoneByID(ctx context.Context, id string) (*protocol.DNSZone, error)
	GetZoneByName(ctx context.Context, tenantID, name string) (*protocol.DNSZone, error)
	ListZones(ctx context.Context, tenantID string) ([]*protocol.DNSZone, error)
	UpdateZone(ctx context.Context, zone *protocol.DNSZone) error
	DeleteZone(ctx context.Context, id string) error

	CreateRecord(ctx context.Context, record *protocol.DNSRecord) error
	GetRecordByID(ctx context.Context, id string) (*protocol.DNSRecord, error)
	ListRecordsByZone(ctx context.Context, zoneID string) ([]*protocol.DNSRecord, error)
	UpdateRecord(ctx context.Context, record *protocol.DNSRecord) error
	DeleteRecord(ctx context.Context, id string) error
	LookupRecords(ctx context.Context, zoneID, name, recordType string) ([]*protocol.DNSRecord, error)
}

// GitRepositoryStore handles persistence for ProGit Git Service repositories, webhooks, and access tokens.
type GitRepositoryStore interface {
	CreateGitRepo(ctx context.Context, repo *protocol.GitRepository) error
	GetGitRepoByID(ctx context.Context, id string) (*protocol.GitRepository, error)
	GetGitRepoByFullName(ctx context.Context, owner, name string) (*protocol.GitRepository, error)
	ListGitRepos(ctx context.Context, tenantID string) ([]*protocol.GitRepository, error)
	UpdateGitRepo(ctx context.Context, repo *protocol.GitRepository) error
	DeleteGitRepo(ctx context.Context, id string) error

	CreateGitWebhook(ctx context.Context, hook *protocol.GitWebhook) error
	GetGitWebhook(ctx context.Context, id string) (*protocol.GitWebhook, error)
	ListGitWebhooks(ctx context.Context, repoID string) ([]*protocol.GitWebhook, error)
	UpdateGitWebhookDelivery(ctx context.Context, id string, status int, triggeredAt time.Time) error
	DeleteGitWebhook(ctx context.Context, id string) error

	CreateGitToken(ctx context.Context, token *protocol.GitToken) error
	GetGitTokenByHash(ctx context.Context, tokenHash string) (*protocol.GitToken, error)
	ListGitTokensByUser(ctx context.Context, userID string) ([]*protocol.GitToken, error)
	UpdateGitTokenLastUsed(ctx context.Context, id string, usedAt time.Time) error
	DeleteGitToken(ctx context.Context, id string) error
}

// DBaaSRepository handles persistence for managed database clusters, nodes, and backups.
type DBaaSRepository interface {
	CreateDBCluster(ctx context.Context, c *protocol.DBCluster) error
	GetDBClusterByID(ctx context.Context, id string) (*protocol.DBCluster, error)
	GetDBClusterByName(ctx context.Context, tenantID, name string) (*protocol.DBCluster, error)
	ListDBClusters(ctx context.Context, tenantID string) ([]*protocol.DBCluster, error)
	UpdateDBCluster(ctx context.Context, c *protocol.DBCluster) error
	DeleteDBCluster(ctx context.Context, id string) error

	CreateDBNode(ctx context.Context, n *protocol.DBNode) error
	ListDBNodes(ctx context.Context, clusterID string) ([]*protocol.DBNode, error)
	UpdateDBNode(ctx context.Context, n *protocol.DBNode) error
	DeleteDBNode(ctx context.Context, id string) error

	CreateDBBackup(ctx context.Context, b *protocol.DBBackup) error
	ListDBBackups(ctx context.Context, clusterID string) ([]*protocol.DBBackup, error)
}

