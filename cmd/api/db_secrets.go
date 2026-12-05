package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"procloud.io/procloud/pkg/podman"
)

func containerDBSecretName(containerName, engine string) string {
	base := strings.TrimSpace(containerName)
	if base == "" {
		base = "database"
	}
	return podman.SanitizeSecretName(fmt.Sprintf("db-%s-%s", base, engine))
}

func (s *Server) ensureSecretSyncMapsLocked() {
	if s.syncedSecretContainers == nil {
		s.syncedSecretContainers = make(map[string]bool)
	}
	if s.deletedAutoSecrets == nil {
		s.deletedAutoSecrets = make(map[string]bool)
	}
}

func (s *Server) markAutoSecretDeleted(nameOrID string) {
	s.dbSecretSyncMu.Lock()
	defer s.dbSecretSyncMu.Unlock()
	s.ensureSecretSyncMapsLocked()
	if trimmed := strings.TrimSpace(nameOrID); trimmed != "" {
		s.deletedAutoSecrets[trimmed] = true
	}
}

func (s *Server) storeContainerDBSecret(
	ctx context.Context,
	containerName, containerID, tenantID, secretName string,
	match podman.DBCredentialMatch,
	replace bool,
) error {
	if s.runtime == nil {
		return nil
	}
	if tenantID == "" {
		tenantID = "tnt-default"
	}
	labels := map[string]string{
		"procloud.io/organization": tenantID,
		"managed-by":               "procloud-auto-secret",
		"type":                     "database-password",
		"db.source":                "container",
		"db.container":             containerName,
		"db.engine":                match.Engine,
		"db.env_key":               match.SourceKey,
	}
	if containerID != "" {
		labels["db.container_id"] = containerID
	}
	_, err := s.runtime.CreateSecret(ctx, podman.SecretCreateOptions{
		Name:    secretName,
		Driver:  "file",
		Data:    match.Password,
		Labels:  labels,
		Replace: replace,
	})
	return err
}

// storeSecretForRunContainer inspects container launch options and automatically stores
// any database password into Podman Secrets.
func (s *Server) storeSecretForRunContainer(ctx context.Context, ctrID string, opts podman.RunOptions, tenantID string) string {
	if s.runtime == nil {
		return ""
	}
	if opts.Labels != nil && opts.Labels["managed-by"] == "procloud-dbaas" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(opts.Name)), "dbaas-") {
		return ""
	}

	s.dbSecretSyncMu.Lock()
	s.ensureSecretSyncMapsLocked()
	if ctrID != "" {
		s.syncedSecretContainers[ctrID] = true
	}
	s.dbSecretSyncMu.Unlock()

	match, ok := podman.ExtractDBPasswordFromRunOptions(opts)
	if !ok || match.Password == "" {
		return ""
	}

	ctrName := strings.TrimSpace(opts.Name)
	if ctrName == "" {
		ctrName = ctrID
		if len(ctrName) > 12 {
			ctrName = ctrName[:12]
		}
	}
	secName := containerDBSecretName(ctrName, match.Engine)

	s.dbSecretSyncMu.Lock()
	s.ensureSecretSyncMapsLocked()
	delete(s.deletedAutoSecrets, secName)
	s.dbSecretSyncMu.Unlock()

	if err := s.storeContainerDBSecret(ctx, ctrName, ctrID, tenantID, secName, match, true); err != nil {
		log.Printf("[Secrets] Warning: failed auto-storing DB password secret %s for container %s: %v", secName, ctrName, err)
		return ""
	}
	return secName
}

// syncAllDatabaseSecrets ensures all DBaaS cluster passwords and standalone database container
// passwords are stored in Podman Secrets. Container inspections are cached per container ID so
// repeated Secrets tab refreshes stay fast.
func (s *Server) syncAllDatabaseSecrets(ctx context.Context) {
	s.dbSecretSyncMu.Lock()
	defer s.dbSecretSyncMu.Unlock()
	s.ensureSecretSyncMapsLocked()

	if s.dbaasSvc != nil {
		if n, err := s.dbaasSvc.SyncDatabaseSecrets(ctx); err != nil {
			log.Printf("[Secrets] DBaaS secret sync warning: %v", err)
		} else if n > 0 {
			log.Printf("[Secrets] Automatically stored %d DBaaS password secret(s)", n)
		}
	}

	if s.runtime == nil {
		return
	}

	ctrs, err := s.runtime.ListContainers(ctx, true)
	if err != nil || len(ctrs) == 0 {
		return
	}

	unseen := make([]*podman.ContainerSummary, 0)
	for _, c := range ctrs {
		if c == nil || c.ID == "" || s.syncedSecretContainers[c.ID] {
			continue
		}
		s.syncedSecretContainers[c.ID] = true
		if c.Labels != nil && c.Labels["managed-by"] == "procloud-dbaas" {
			continue
		}
		ctrName := ""
		if len(c.Names) > 0 {
			ctrName = strings.TrimSpace(c.Names[0])
		}
		if strings.HasPrefix(strings.ToLower(ctrName), "dbaas-") {
			continue
		}
		unseen = append(unseen, c)
	}
	if len(unseen) == 0 {
		return
	}

	existing := make(map[string]bool)
	if secs, err := s.runtime.ListSecrets(ctx); err == nil {
		for _, sec := range secs {
			if sec != nil && sec.Name != "" {
				existing[sec.Name] = true
			}
		}
	}

	for _, c := range unseen {
		insp, err := s.runtime.InspectContainer(ctx, c.ID)
		if err != nil || insp == nil {
			continue
		}
		match, ok := podman.ExtractDBPasswordFromContainer(insp)
		if !ok || match.Password == "" {
			continue
		}
		ctrName := strings.TrimPrefix(strings.TrimSpace(insp.Name), "/")
		if ctrName == "" && len(c.Names) > 0 {
			ctrName = strings.TrimSpace(c.Names[0])
		}
		if strings.HasPrefix(strings.ToLower(ctrName), "dbaas-") {
			continue
		}
		secName := containerDBSecretName(ctrName, match.Engine)
		if existing[secName] || s.deletedAutoSecrets[secName] {
			continue
		}
		tenantID := "tnt-default"
		if insp.Labels != nil && insp.Labels["procloud.io/organization"] != "" {
			tenantID = insp.Labels["procloud.io/organization"]
		}
		if err := s.storeContainerDBSecret(ctx, ctrName, c.ID, tenantID, secName, match, false); err == nil {
			existing[secName] = true
			log.Printf("[Secrets] Automatically stored container database password secret %s (%s)", secName, match.Engine)
		}
	}
}
