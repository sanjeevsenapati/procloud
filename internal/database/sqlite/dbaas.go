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
// Database as a Service (DBaaS) Persistence
// -------------------------------------------------------------

func (r *Repository) CreateDBCluster(ctx context.Context, c *protocol.DBCluster) error {
	labelsBytes, _ := json.Marshal(c.Labels)
	if len(labelsBytes) == 0 {
		labelsBytes = []byte("{}")
	}
	query := `
		INSERT INTO db_clusters (
			id, tenant_id, name, engine, version, topology, node_count, status,
			database_name, username, secret_name, network_name, dns_zone_id, dns_endpoint,
			loadbalancer_id, lb_endpoint, port, read_port, connection_uri, read_only_uri,
			labels_json, backup_schedule_id, created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	_, err := r.db.sqlDB.ExecContext(ctx, query,
		c.ID, c.TenantID, c.Name, c.Engine, c.Version, c.Topology, c.NodeCount, c.Status,
		c.DatabaseName, c.Username, c.SecretName, c.NetworkName, c.DNSZoneID, c.DNSEndpoint,
		c.LoadBalancerID, c.LBEndpoint, c.Port, c.ReadPort, c.ConnectionURI, c.ReadOnlyURI,
		string(labelsBytes), c.BackupScheduleID, c.CreatedBy, c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed inserting db_cluster: %w", err)
	}
	return nil
}

func scanDBCluster(scanner interface{ Scan(...any) error }) (*protocol.DBCluster, error) {
	c := &protocol.DBCluster{}
	var labelsJSON string
	err := scanner.Scan(
		&c.ID, &c.TenantID, &c.Name, &c.Engine, &c.Version, &c.Topology, &c.NodeCount, &c.Status,
		&c.DatabaseName, &c.Username, &c.SecretName, &c.NetworkName, &c.DNSZoneID, &c.DNSEndpoint,
		&c.LoadBalancerID, &c.LBEndpoint, &c.Port, &c.ReadPort, &c.ConnectionURI, &c.ReadOnlyURI,
		&labelsJSON, &c.BackupScheduleID, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	c.Labels = make(map[string]string)
	if labelsJSON != "" {
		_ = json.Unmarshal([]byte(labelsJSON), &c.Labels)
	}
	return c, nil
}

const dbClusterSelectCols = `
	id, tenant_id, name, engine, version, topology, node_count, status,
	database_name, username, secret_name, network_name, dns_zone_id, dns_endpoint,
	loadbalancer_id, lb_endpoint, port, read_port, connection_uri, read_only_uri,
	labels_json, backup_schedule_id, created_by, created_at, updated_at
`

func (r *Repository) GetDBClusterByID(ctx context.Context, id string) (*protocol.DBCluster, error) {
	row := r.db.sqlDB.QueryRowContext(ctx, `SELECT `+dbClusterSelectCols+` FROM db_clusters WHERE id = ?`, id)
	c, err := scanDBCluster(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("database cluster %s not found", id)
		}
		return nil, err
	}
	nodes, _ := r.ListDBNodes(ctx, c.ID)
	c.Nodes = nodes
	backups, _ := r.ListDBBackups(ctx, c.ID)
	c.BackupCount = len(backups)
	return c, nil
}

func (r *Repository) GetDBClusterByName(ctx context.Context, tenantID, name string) (*protocol.DBCluster, error) {
	row := r.db.sqlDB.QueryRowContext(ctx,
		`SELECT `+dbClusterSelectCols+` FROM db_clusters WHERE tenant_id = ? AND lower(name) = lower(?) LIMIT 1`,
		tenantID, name,
	)
	c, err := scanDBCluster(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("database cluster %s not found", name)
		}
		return nil, err
	}
	nodes, _ := r.ListDBNodes(ctx, c.ID)
	c.Nodes = nodes
	return c, nil
}

func (r *Repository) ListDBClusters(ctx context.Context, tenantID string) ([]*protocol.DBCluster, error) {
	rows, err := r.db.sqlDB.QueryContext(ctx,
		`SELECT `+dbClusterSelectCols+` FROM db_clusters WHERE (? = '' OR tenant_id = ?) ORDER BY created_at DESC`,
		tenantID, tenantID,
	)
	if err != nil {
		return nil, fmt.Errorf("querying db_clusters: %w", err)
	}
	defer rows.Close()

	var clusters []*protocol.DBCluster
	for rows.Next() {
		c, err := scanDBCluster(rows)
		if err != nil {
			return nil, err
		}
		nodes, _ := r.ListDBNodes(ctx, c.ID)
		c.Nodes = nodes
		backups, _ := r.ListDBBackups(ctx, c.ID)
		c.BackupCount = len(backups)
		clusters = append(clusters, c)
	}
	return clusters, nil
}

func (r *Repository) UpdateDBCluster(ctx context.Context, c *protocol.DBCluster) error {
	labelsBytes, _ := json.Marshal(c.Labels)
	if len(labelsBytes) == 0 {
		labelsBytes = []byte("{}")
	}
	c.UpdatedAt = time.Now()
	_, err := r.db.sqlDB.ExecContext(ctx, `
		UPDATE db_clusters
		SET topology = ?, node_count = ?, status = ?, dns_zone_id = ?, dns_endpoint = ?,
		    loadbalancer_id = ?, lb_endpoint = ?, read_port = ?, connection_uri = ?, read_only_uri = ?,
		    labels_json = ?, backup_schedule_id = ?, updated_at = ?
		WHERE id = ?
	`, c.Topology, c.NodeCount, c.Status, c.DNSZoneID, c.DNSEndpoint,
		c.LoadBalancerID, c.LBEndpoint, c.ReadPort, c.ConnectionURI, c.ReadOnlyURI,
		string(labelsBytes), c.BackupScheduleID, c.UpdatedAt, c.ID,
	)
	return err
}

func (r *Repository) DeleteDBCluster(ctx context.Context, id string) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `DELETE FROM db_clusters WHERE id = ?`, id)
	return err
}

// -------------------------------------------------------------
// DBaaS Nodes
// -------------------------------------------------------------

func (r *Repository) CreateDBNode(ctx context.Context, n *protocol.DBNode) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `
		INSERT INTO db_nodes (id, cluster_id, name, container_id, volume_name, role, host, port, internal_ip, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, n.ID, n.ClusterID, n.Name, n.ContainerID, n.VolumeName, n.Role, n.Host, n.Port, n.InternalIP, n.Status, n.CreatedAt)
	return err
}

func (r *Repository) ListDBNodes(ctx context.Context, clusterID string) ([]*protocol.DBNode, error) {
	rows, err := r.db.sqlDB.QueryContext(ctx, `
		SELECT id, cluster_id, name, container_id, volume_name, role, host, port, internal_ip, status, created_at
		FROM db_nodes WHERE cluster_id = ? ORDER BY created_at ASC
	`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []*protocol.DBNode
	for rows.Next() {
		n := &protocol.DBNode{}
		if err := rows.Scan(&n.ID, &n.ClusterID, &n.Name, &n.ContainerID, &n.VolumeName, &n.Role, &n.Host, &n.Port, &n.InternalIP, &n.Status, &n.CreatedAt); err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, nil
}

func (r *Repository) UpdateDBNode(ctx context.Context, n *protocol.DBNode) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `
		UPDATE db_nodes SET container_id = ?, role = ?, host = ?, port = ?, internal_ip = ?, status = ?
		WHERE id = ?
	`, n.ContainerID, n.Role, n.Host, n.Port, n.InternalIP, n.Status, n.ID)
	return err
}

func (r *Repository) DeleteDBNode(ctx context.Context, id string) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `DELETE FROM db_nodes WHERE id = ?`, id)
	return err
}

// -------------------------------------------------------------
// DBaaS Backups
// -------------------------------------------------------------

func (r *Repository) CreateDBBackup(ctx context.Context, b *protocol.DBBackup) error {
	_, err := r.db.sqlDB.ExecContext(ctx, `
		INSERT INTO db_backups (id, cluster_id, engine, status, size_kb, storage_path, summary, triggered_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, b.ID, b.ClusterID, b.Engine, b.Status, b.SizeKB, b.StoragePath, b.Summary, b.TriggeredBy, b.CreatedAt)
	return err
}

func (r *Repository) ListDBBackups(ctx context.Context, clusterID string) ([]*protocol.DBBackup, error) {
	rows, err := r.db.sqlDB.QueryContext(ctx, `
		SELECT id, cluster_id, engine, status, size_kb, storage_path, summary, triggered_by, created_at
		FROM db_backups WHERE cluster_id = ? ORDER BY created_at DESC
	`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var backups []*protocol.DBBackup
	for rows.Next() {
		b := &protocol.DBBackup{}
		if err := rows.Scan(&b.ID, &b.ClusterID, &b.Engine, &b.Status, &b.SizeKB, &b.StoragePath, &b.Summary, &b.TriggeredBy, &b.CreatedAt); err != nil {
			return nil, err
		}
		backups = append(backups, b)
	}
	return backups, nil
}
