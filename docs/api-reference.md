# ProCloud REST API Reference

All API requests require HTTP Bearer authentication:
`Authorization: Bearer <token>`

## Containers
- `GET /api/v1/containers` - List all containers
- `POST /api/v1/containers` - Create and run a new container
- `POST /api/v1/containers/{id}/start` - Start container
- `POST /api/v1/containers/{id}/stop` - Stop container
- `DELETE /api/v1/containers/{id}` - Remove container

## Schedules & Jobs
- `GET /api/v1/schedules` - List all scheduled jobs
- `POST /api/v1/schedules` - Create a schedule
- `POST /api/v1/schedules/{id}/trigger` - Run job immediately
- `DELETE /api/v1/schedules/{id}` - Delete a schedule

## DNS Service
- `GET /api/v1/dns/records` - List DNS records
- `POST /api/v1/dns/records` - Create DNS record
- `DELETE /api/v1/dns/records/{id}` - Delete DNS record

## Database as a Service (DBaaS)
- `GET /api/v1/dbaas/engines` - List supported engines (`postgresql`, `mysql`, `mongodb`, `redis`)
- `GET /api/v1/dbaas/clusters` - List DBaaS clusters
- `POST /api/v1/dbaas/clusters` - Provision single-node or multi-node DBaaS cluster
- `POST /api/v1/dbaas/clusters/{id}/scale` - Scale cluster node count
- `POST /api/v1/dbaas/clusters/{id}/nodes/{nid}/promote` - Promote replica node to primary
- `GET /api/v1/dbaas/clusters/{id}/credentials` - Reveal cluster password and URIs
- `POST /api/v1/dbaas/clusters/{id}/backups` - Trigger manual snapshot backup
- `POST /api/v1/dbaas/clusters/{id}/query` - Execute SQL / Mongo / Redis command on primary node

## ProGit Git Service
- `GET /api/v1/git/repos` - List hosted repositories
- `POST /api/v1/git/repos` - Create or mirror repository (`import_url`)
- `GET /api/v1/git/repos/{id}/tree` - Browse repository files
- `POST /api/v1/git/repos/{id}/files` - Commit file directly from console
- `POST /api/v1/git/repos/{id}/deploy` - Trigger Build & Deploy workflow
- `POST /api/v1/git/tokens` - Generate Personal Access Token for Smart HTTP `/git/{owner}/{repo}.git`

## Load Balancers & System TLS
- `GET /api/v1/loadbalancers/{id}/proxy-status` - Live listener socket bind status
- `POST /api/v1/loadbalancers/{id}/pools/{pid}/members` - Attach `container`, `pod`, `database`, `nodeport`, or `ip` target
- `POST /api/v1/loadbalancers/{id}/listeners/{lid}/policies` - Create `PATH_PREFIX` or `HOST_HEADER` routing rule
- `GET /api/v1/system/version` - ProCloud, Agent, Podman versions and HTTPS/TLS state
