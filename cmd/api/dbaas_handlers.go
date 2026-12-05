package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"procloud.io/procloud/pkg/protocol"
)

func (s *Server) registerDBaaSRoutes() {
	s.mux.HandleFunc("GET /api/v1/dbaas/engines", s.authRequired(s.handleListDBaaSEngines))
	s.mux.HandleFunc("GET /api/v1/dbaas/clusters", s.authRequired(s.handleListDBClusters))
	s.mux.HandleFunc("POST /api/v1/dbaas/clusters", s.writeRequired(s.handleCreateDBCluster))
	s.mux.HandleFunc("GET /api/v1/dbaas/clusters/{id}", s.authRequired(s.handleGetDBCluster))
	s.mux.HandleFunc("DELETE /api/v1/dbaas/clusters/{id}", s.writeRequired(s.handleDeleteDBCluster))

	s.mux.HandleFunc("POST /api/v1/dbaas/clusters/{id}/start", s.writeRequired(s.handleStartDBCluster))
	s.mux.HandleFunc("POST /api/v1/dbaas/clusters/{id}/stop", s.writeRequired(s.handleStopDBCluster))
	s.mux.HandleFunc("POST /api/v1/dbaas/clusters/{id}/restart", s.writeRequired(s.handleRestartDBCluster))
	s.mux.HandleFunc("POST /api/v1/dbaas/clusters/{id}/scale", s.writeRequired(s.handleScaleDBCluster))
	s.mux.HandleFunc("POST /api/v1/dbaas/clusters/{id}/nodes/{nid}/promote", s.writeRequired(s.handlePromoteDBNode))

	s.mux.HandleFunc("GET /api/v1/dbaas/clusters/{id}/credentials", s.authRequired(s.handleRevealDBCredentials))
	s.mux.HandleFunc("GET /api/v1/dbaas/clusters/{id}/backups", s.authRequired(s.handleListDBBackups))
	s.mux.HandleFunc("POST /api/v1/dbaas/clusters/{id}/backups", s.writeRequired(s.handleTriggerDBBackup))
	s.mux.HandleFunc("POST /api/v1/dbaas/clusters/{id}/query", s.writeRequired(s.handleExecDBQuery))
}

func (s *Server) actorName(r *http.Request) string {
	if claims := getClaims(r); claims != nil && claims.Username != "" {
		return claims.Username
	}
	return "admin"
}

func (s *Server) getAuthorizedDBCluster(w http.ResponseWriter, r *http.Request) (*protocol.DBCluster, bool) {
	id := r.PathValue("id")
	c, err := s.dbaasSvc.GetCluster(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return nil, false
	}
	claims := getClaims(r)
	if claims != nil && claims.Role != protocol.RoleSuperAdmin && claims.TenantID != "" && c.TenantID != claims.TenantID {
		http.Error(w, "forbidden: database cluster belongs to another organization", http.StatusForbidden)
		return nil, false
	}
	return c, true
}

func (s *Server) handleListDBaaSEngines(w http.ResponseWriter, r *http.Request) {
	respondJSON(w, http.StatusOK, s.dbaasSvc.ListEngines())
}

func (s *Server) handleListDBClusters(w http.ResponseWriter, r *http.Request) {
	tenantID := r.URL.Query().Get("tenant_id")
	if claims := getClaims(r); claims != nil && claims.Role != protocol.RoleSuperAdmin && claims.TenantID != "" {
		tenantID = claims.TenantID
	}
	clusters, err := s.dbaasSvc.ListClusters(r.Context(), tenantID)
	if err != nil {
		http.Error(w, "failed listing database clusters: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if clusters == nil {
		clusters = []*protocol.DBCluster{}
	}
	respondJSON(w, http.StatusOK, clusters)
}

func (s *Server) handleCreateDBCluster(w http.ResponseWriter, r *http.Request) {
	var req protocol.CreateDBClusterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json payload: "+err.Error(), http.StatusBadRequest)
		return
	}
	req.TenantID = s.resolveTenantID(r, req.TenantID)
	actor := s.actorName(r)

	// Check organization container quota before spinning up nodes
	requestedNodes := req.NodeCount
	if strings.ToLower(req.Topology) == "single" || requestedNodes < 1 {
		requestedNodes = 1
	}
	if org, err := s.tenantSvc.GetOrganization(r.Context(), req.TenantID); err == nil && org != nil && org.MaxContainers > 0 {
		if existing, err := s.runtime.ListContainers(r.Context(), true); err == nil {
			count := 0
			for _, ct := range existing {
				if ct.Labels != nil && ct.Labels["procloud.io/organization"] == req.TenantID {
					count++
				}
			}
			if count+requestedNodes > org.MaxContainers {
				http.Error(w, fmt.Sprintf("organization container quota exceeded: %s allows %d containers (%d active, %d requested)", org.Name, org.MaxContainers, count, requestedNodes), http.StatusForbidden)
				return
			}
		}
	}

	cluster, err := s.dbaasSvc.CreateCluster(r.Context(), req, actor)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Register optional Cron Backup Schedule in ProCloud Cron & Schedules
	if strings.TrimSpace(req.AutoBackupCron) != "" && s.cronSvc != nil {
		if sched, err := s.cronSvc.CreateSchedule(r.Context(), protocol.CreateScheduleRequest{
			TenantID:       cluster.TenantID,
			Name:           fmt.Sprintf("dbaas-backup-%s", cluster.Name),
			Description:    fmt.Sprintf("Automated %s backup for %s", cluster.Engine, cluster.Name),
			CronExpression: strings.TrimSpace(req.AutoBackupCron),
			JobType:        "http",
			TargetSpec: protocol.ScheduleTargetSpec{
				HTTPURL:    fmt.Sprintf("http://127.0.0.1:8080/api/v1/dbaas/clusters/%s/backups", cluster.ID),
				HTTPMethod: "POST",
			},
			ConcurrencyPolicy: "Forbid",
		}); err == nil && sched != nil {
			cluster.BackupScheduleID = sched.ID
			_ = s.dbaasSvc.SetBackupSchedule(r.Context(), cluster.ID, sched.ID)
		}
	}

	s.auditSvc.Log(r.Context(), actor, "DBAAS_CREATE", "DatabaseCluster", cluster.Name, r.RemoteAddr,
		fmt.Sprintf("Provisioned %s %s (%s, %d node(s), port %d)", cluster.Engine, cluster.Version, cluster.Topology, cluster.NodeCount, cluster.Port))

	respondJSON(w, http.StatusCreated, cluster)
}

func (s *Server) handleGetDBCluster(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	respondJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteDBCluster(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	delVols := r.URL.Query().Get("delete_volumes") != "false"
	if err := s.dbaasSvc.DeleteCluster(r.Context(), c.ID, delVols); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditSvc.Log(r.Context(), s.actorName(r), "DBAAS_DELETE", "DatabaseCluster", c.Name, r.RemoteAddr,
		fmt.Sprintf("Deleted %s cluster (%d node(s), delete_volumes=%v)", c.Engine, c.NodeCount, delVols))
	respondJSON(w, http.StatusOK, map[string]string{"status": "deleted", "id": c.ID, "name": c.Name})
}

func (s *Server) handleControlDBCluster(w http.ResponseWriter, r *http.Request, action string) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	updated, err := s.dbaasSvc.ControlCluster(r.Context(), c.ID, action)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditSvc.Log(r.Context(), s.actorName(r), "DBAAS_CONTROL", "DatabaseCluster", c.Name, r.RemoteAddr, fmt.Sprintf("Action: %s", action))
	respondJSON(w, http.StatusOK, updated)
}

func (s *Server) handleStartDBCluster(w http.ResponseWriter, r *http.Request) {
	s.handleControlDBCluster(w, r, "start")
}

func (s *Server) handleStopDBCluster(w http.ResponseWriter, r *http.Request) {
	s.handleControlDBCluster(w, r, "stop")
}

func (s *Server) handleRestartDBCluster(w http.ResponseWriter, r *http.Request) {
	s.handleControlDBCluster(w, r, "restart")
}

func (s *Server) handleScaleDBCluster(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	var req protocol.ScaleDBClusterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	updated, err := s.dbaasSvc.ScaleCluster(r.Context(), c.ID, req.NodeCount)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.auditSvc.Log(r.Context(), s.actorName(r), "DBAAS_SCALE", "DatabaseCluster", c.Name, r.RemoteAddr,
		fmt.Sprintf("Scaled cluster to %d node(s) (%s)", updated.NodeCount, updated.Topology))
	respondJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePromoteDBNode(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	nid := r.PathValue("nid")
	updated, err := s.dbaasSvc.PromoteNode(r.Context(), c.ID, nid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.auditSvc.Log(r.Context(), s.actorName(r), "DBAAS_PROMOTE", "DatabaseCluster", c.Name, r.RemoteAddr, fmt.Sprintf("Promoted node %s to primary", nid))
	respondJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRevealDBCredentials(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	creds, err := s.dbaasSvc.RevealCredentials(r.Context(), c.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	respondJSON(w, http.StatusOK, creds)
}

func (s *Server) handleListDBBackups(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	backups, err := s.dbaasSvc.ListBackups(r.Context(), c.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if backups == nil {
		backups = []*protocol.DBBackup{}
	}
	respondJSON(w, http.StatusOK, backups)
}

func (s *Server) handleTriggerDBBackup(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	bk, err := s.dbaasSvc.TriggerBackup(r.Context(), c.ID, s.actorName(r))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.auditSvc.Log(r.Context(), s.actorName(r), "DBAAS_BACKUP", "DatabaseCluster", c.Name, r.RemoteAddr, fmt.Sprintf("Completed snapshot backup %s", bk.ID))
	respondJSON(w, http.StatusCreated, bk)
}

func (s *Server) handleExecDBQuery(w http.ResponseWriter, r *http.Request) {
	c, ok := s.getAuthorizedDBCluster(w, r)
	if !ok {
		return
	}
	var req protocol.DBExecQueryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, err := s.dbaasSvc.ExecQuery(r.Context(), c.ID, req.Command)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	respondJSON(w, http.StatusOK, res)
}
