# ProCloud — Single-Node Sovereign Cloud Platform

ProCloud is a single-node, SQLite-first sovereign cloud control plane written in Go. It transforms a single Linux server into a cloud platform utilizing **Podman**, **Quadlet**, **systemd**, **Netavark**, **nftables**, **Nginx**, and **SQLite with Write-Ahead Logging (WAL)**.

---

## 🏗️ Architecture & Philosophy

ProCloud is designed around the core principle of **Sovereign Single-Node Simplicity**:
- **Zero Heavy Orchestrators**: No Kubernetes, no Nomad, no distributed etcd control planes.
- **Zero External Middleware**: No external Redis, RabbitMQ, or PostgreSQL dependencies.
- **Embedded WAL Persistence**: SQLite configured with WAL mode, foreign key enforcement, 5000ms busy timeout, and memory temp store.
- **Systemd-Native Container Management**: Generates native Quadlet `.container`, `.network`, and `.volume` units for container lifecycle.
- **Clean Interface Decoupling**: Business logic interacts strictly through repository and provider interfaces (`NodeRepository`, `NetworkProvider`, `StorageProvider`, `ImageBuilder`, `Scheduler`), ensuring a clean path to multi-node or PostgreSQL in future releases without touching business code.

---

## 📸 Screenshots & Web Console

### 1. Enterprise Sovereign Sign-In & Overview Dashboard
![ProCloud Login Screen](docs/images/procloud-login-screen.png)
![ProCloud Overview Dashboard](docs/images/procloud-overview-dashboard.png)

### 2. Real Interactive Container Terminal (Host-Native PTY via WebSockets)
![ProCloud Interactive Container Terminal](docs/images/procloud-container-terminal.png)

### 3. Container Workloads & Live Streaming Image Pull
![ProCloud Container Workloads](docs/images/procloud-containers-list.png)
![ProCloud Live Image Pull Progress](docs/images/procloud-image-pull-progress.png)

### 4. Cron Scheduler & Autonomous Background Jobs
![ProCloud Cron Scheduler](docs/images/procloud-cron-schedules.png)

### 5. Load Balancer Architecture Flow Diagram & Real-Time Metrics
![ProCloud Load Balancer Flow Diagram](docs/images/procloud-lb-flow-diagram.png)
![ProCloud Load Balancer Metrics](docs/images/procloud-loadbalancer-metrics.png)

### 6. Live Embedded L4/L7 Listeners & Multi-Target Upstream Attachment
![ProCloud Load Balancer Live Listeners](docs/images/procloud-lb-live-listeners.png)
![ProCloud LB Target Attachment](docs/images/procloud-lb-attach-target.png)

### 7. Database as a Service (DBaaS), Architecture Flow & Provisioning Progress
![ProCloud DBaaS Clusters](docs/images/procloud-dbaas-clusters.png)
![ProCloud DBaaS Architecture Flow Diagram](docs/images/procloud-dbaas-flow-diagram.png)
![ProCloud DBaaS Provisioning Progress](docs/images/procloud-dbaas-provision-progress.png)
![ProCloud DBaaS Query Executor](docs/images/procloud-dbaas-query.png)
![ProCloud DBaaS Themed Delete Modal](docs/images/procloud-dbaas-delete-modal.png)

### 8. Podman Secrets Vault & Automatic Database Password Storage
![ProCloud Secrets Vault Auto DB Passwords](docs/images/procloud-secrets-vault.png)

### 9. Integrated ProGit Git Service & Repository Code Browser
![ProCloud ProGit Git Service](docs/images/procloud-git-service.png)
![ProCloud ProGit Repository Browser](docs/images/procloud-git-repo-code.png)

### 10. Image, Volume & Network Hierarchy Details
![ProCloud Image Details](docs/images/procloud-image-details.png)
![ProCloud Volume Details](docs/images/procloud-volume-details.png)
![ProCloud Network Hierarchy](docs/images/procloud-network-hierarchy.png)

### 11. Control Plane Over Native HTTPS / TLS
![ProCloud HTTPS Web Console](docs/images/procloud-https-console.png)

---

## 🚀 Key Enhancements Added

### 1. Hybrid Dual-Mode Runtime Engine
- **Linux Native & Podman Machine**: Auto-detects Linux systemd environments and writes Quadlet units to `~/.config/containers/systemd` or `/etc/containers/systemd`.
- **Hermetic Testing & CI**: Includes an in-memory `MockRuntime` allowing full 16-step milestone verification and unit testing in CI/CD without requiring root privileges.

### 2. Durable SQLite-Backed Job Queue with Concurrency Safety
- Workers claim jobs in atomic, microsecond-duration database transactions:
  ```sql
  UPDATE jobs SET status = 'RUNNING', worker_id = ?, started_at = ? WHERE id = (
      SELECT id FROM jobs WHERE status = 'QUEUED' AND scheduled_at <= ? ORDER BY scheduled_at ASC LIMIT 1
  );
  ```
- **Guaranteed No-Lock Rule**: Database transactions are never held open during image builds or container launches.
- **Interrupted Job Recovery**: On boot, the engine scans for dangling `RUNNING` jobs from prior crashes and resets them to `QUEUED` with incremented retry counts.

### 3. Automated WAL Checkpoint Coordinator & Online Hot Backup
- Background WAL monitor samples journal size every 30 seconds.
- Issues `PASSIVE` checkpoints during idle periods and automatic `TRUNCATE` checkpoints when WAL exceeds 20MB.
- Live, non-blocking online database backups using SQLite's `VACUUM INTO 'backup.db'`.

### 4. GitOps Immutable Releases & 1-Click Rollback
- Every deployment creates an immutable release record containing the exact commit SHA, OCI image digest, validated manifest YAML, and Quadlet unit file.
- Rollbacks bypass rebuilding: they instantly reinstall the immutable Quadlet unit, restart the container, and update Nginx upstream routes.

### 5. Automated Nginx Ingress & IPAM Netavark Integration
- Tenant VPCs are assigned non-overlapping RFC1918 blocks (`10.X.0.0/16`).
- Subnets (`10.X.Y.0/24`) automatically generate Netavark bridge networks with internal Aardvark DNS.
- Dynamic Nginx virtual host generator with WebSocket support and graceful reload (`nginx -s reload`).

### 6. Embedded Zero-Dependency Web Console
- Built-in single-page web console embedded directly into the single `procloud` binary using Go's `embed.FS`.
- Real-time telemetry, node resource allocation, workload list, persistent volume table, job queue status, and 1-click Milestone runner.

### 7. Real Interactive Container Terminal (PTY via WebSockets)
- **Host-Native PTY Allocation**: Spawns an actual Linux/macOS pseudo-terminal (`/dev/pts/*`) via `creack/pty` attached directly to the container (`podman exec -it <id> <shell>` or `podman attach`).
- **Bi-Directional Streaming**: Full bi-directional I/O over WebSocket (`/api/v1/containers/{id}/terminal?token=...`) supporting curses apps (`top`, `htop`, `vi`, `nano`), raw signal interrupts (`Ctrl+C` / SIGINT), EOF, and Tab auto-completion.
- **Strict Per-Container Isolation**: Each container runs an isolated terminal instance and DOM viewport; terminal history and output never bleed across containers.
- **Embedded xterm.js**: Bundled with self-hosted `xterm.js` and `xterm-addon-fit.js` with ANSI colors and dynamic window resizing.

### 8. Multi-Platform Releases (macOS & Linux)
- Pure Go cross-compilation (`CGO_ENABLED=0`) produces standalone, static executables for:
  - **macOS Apple Silicon** (`darwin/arm64` — M1/M2/M3/M4)
  - **macOS Intel** (`darwin/amd64`)
  - **Linux x86_64** (`linux/amd64`)
  - **Linux ARM64** (`linux/arm64` — aarch64)
- Automated GitHub Actions release pipeline (`.github/workflows/release.yml`) and local builder (`make release` / `scripts/build-release.sh`).

### 9. Live L4/L7 Load Balancer Proxy, Routing, Flow Diagrams & Metrics
- **Embedded Live Data Plane (`internal/loadbalancer/proxy.go`)**: Runs live HTTP, HTTPS (TLS), and L4 TCP stream proxy listeners alongside Nginx config synthesis, with socket status surfaced via `GET /api/v1/loadbalancers/{id}/proxy-status`.
- **Dynamic SVG Flow Diagram (`renderLBTopologyFlow`)**: Interactive 4-stage Bezier diagram visualizing Edge VIP & DNS &rarr; Live Listeners & Sorted L7 Path/Host Rules &rarr; Backend Pools &rarr; Multi-Target Upstreams (**Container**, **Pod**, **Managed Database**, **NodePort**, **Custom IP**).
- **L7 Path & Name-Based Routing**: Evaluates `PATH_PREFIX` (longest-match/priority order) and `HOST_HEADER` (exact and `*.domain` wildcard) policies, plus HTTP-to-HTTPS 301 redirects.
- **Real-Time Telemetry Streaming**: Continuous live polling ticker (2s / 5s / 10s) monitoring total ingress requests, requests per second (RPS), active connections, 2xx/3xx/4xx/5xx distribution, upstream member health probes, live log stream, and synthetic traffic simulation (`POST /api/v1/loadbalancers/{id}/metrics/simulate`).

### 10. Database as a Service (DBaaS) & Automatic Secret Vault
- **Supported Engines**: Provision managed **PostgreSQL**, **MySQL**, **MongoDB**, and **Redis** clusters in either **Single-Node** or **Multi-Node** topologies (`internal/dbaas/`).
- **Interactive Provisioning & Architecture Diagram**: Live multi-step provisioning progress tracker (`#dbaas-provision-progress-box`), in-theme delete confirmation modal, and a dynamic SVG cluster architecture & replication flow diagram (`renderDBArchitectureFlow`) mapping Client & Secret Vault &rarr; DNSaaS & L4 TCP Load Balancer &rarr; Primary/Replica Nodes &rarr; Persistent Podman Volumes.
- **Automatic Database Password Secrets (`cmd/api/db_secrets.go`, `pkg/podman/db_credentials.go`)**: Automatically encrypts and stores both DBaaS cluster credentials (`dbaas-<cluster>-<engine>`) and standalone database container passwords (`db-<container>-<engine>`) inside Podman Secrets on creation, startup, and vault refresh.
- **Cluster Operations**: Dynamic node scaling (`/api/v1/dbaas/clusters/{id}/scale`), replica promotion (`/nodes/{nid}/promote`), persistent Podman volume mounts, Secret Vault credential reveal (`/credentials`), automated/manual snapshots (`/backups`), and real `psql` / `mysql` / `mongosh` / `redis-cli` query execution (`/query`).

### 11. Streaming OCI Image Pull & Container Fleet Filters
- **Real-Time Streaming Image Pull (`POST /api/v1/images/pull`)**: Streams line-by-line `podman pull` progress percentage, stage indicator, terminal logs, and inline registry errors directly in the Web Console.
- **Container Fleet Search & Filters**: Filter containers by search text, status, or resource tags cleanly alongside quick navigation from the Overview dashboard.

### 11. Integrated ProGit Git Service & Smart HTTP
- **Native Git Hosting (`internal/gitservice/`)**: Self-hosted bare Git repositories stored cleanly alongside ProCloud with repository creation, upstream mirroring (`import_url`), online tree/blob browsing, web-based file commits, branch/commit management, webhooks, and Personal Access Tokens (`/api/v1/git/tokens`).
- **Smart HTTP & 1-Click CI/CD**: Clone and push directly via `/git/{owner}/{repo}.git` (HTTP/HTTPS) and trigger automated Build & Deploy workflows on repository push events or from the UI (`/api/v1/git/repos/{id}/deploy`).

### 12. Native Control Plane HTTPS / TLS
- **Zero-Config HTTPS by Default**: Serves the ProCloud Web Console and REST API over TLS 1.2+ / HTTP/2 (`https://localhost:8443`), auto-generating and reusing an ECDSA P-256 X.509 SAN certificate (`certs/procloud-server.crt`) covering `localhost`, `*.procloud.local`, `*.procloud.net`, `127.0.0.1`, `::1`, and local host IP interfaces (`cmd/api/tls.go`).
- **HSTS & Redirect Controls**: Sets `Strict-Transport-Security` over TLS and supports optional HTTP-to-HTTPS redirection (`-tls-redirect`) or custom certificates (`-tls-cert`, `-tls-key`).

---

## 📁 Project Structure

```
procloud/
├── bin/                       # Compiled binaries (procloud, procloud-worker, procloud-agent)
├── cmd/
│   ├── api/                   # Main API server, web console, and milestone orchestrator
│   ├── agent/                 # Node health and heartbeat telemetry agent
│   └── worker/                # Standalone durable SQLite background worker
├── internal/
│   ├── audit/                 # Immutable audit event logging
│   ├── auth/                  # JWT auth, bcrypt hashing, ProGit auth
│   ├── build/                 # ImageBuilder interface & Podman buildah implementation
│   ├── compute/               # Compute node abstraction & host capacity detection
│   ├── database/
│   │   ├── migrations/        # Versioned database migrations
│   │   └── sqlite/            # SQLite WAL connection manager, pool & repositories
│   ├── dbaas/                 # DBaaS orchestration (PostgreSQL, MySQL, MongoDB, Redis)
│   ├── deployment/            # Deployment orchestrator & rollback engine
│   ├── dns/                   # Authoritative RFC 1035 UDP DNSaaS service
│   ├── gitservice/            # Integrated ProGit bare repo & Smart HTTP server
│   ├── ingress/               # Nginx reverse proxy generator & reloader
│   ├── job/                   # Durable SQLite background job queue
│   ├── loadbalancer/          # LBaaS config synthesizer, metrics & embedded L4/L7 proxy
│   ├── manifest/              # deploy.yml v1alpha1 parser & schema validator
│   ├── monitoring/            # WAL monitoring & automated checkpoint coordinator
│   ├── network/               # NetworkProvider interface & Netavark bridge
│   ├── repository/            # Clean repository interfaces (SQL decoupled)
│   ├── scheduler/             # Capacity-aware single-node scheduler
│   ├── storage/               # Persistent volume manager, tar.gz hot backup/restore
│   ├── tenant/                # Organizations, projects, and tenant isolation
│   └── vpc/                   # IPAM, VPC, and subnet allocation
├── pkg/
│   ├── podman/                # Podman CLI & mock runtime implementations
│   ├── protocol/              # DTOs, API models, database structures
│   └── quadlet/               # Quadlet generator (.container, .volume, .network)
├── web/                       # Embedded web UI console (static/index.html)
├── deployments/               # Sample deploy.yml manifests
├── templates/                 # Nginx and Quadlet templates
├── scripts/                   # run.sh and automation helpers
├── tests/                     # Unit, integration, and Milestone E2E tests
└── docs/                      # Specification & architectural documentation
```

---

## ⚡ Quick Start

### 1. One-Line Install (macOS & Linux)
```bash
curl -fsSL https://procloud.co.in/install.sh | bash
```

### 2. Build from Source
```bash
go build -o bin/procloud ./cmd/api
go build -o bin/procloud-worker ./cmd/worker
go build -o bin/procloud-agent ./cmd/agent
```

### 2. Run Test Suite
```bash
go test -v ./tests/...
```

### 3. Start ProCloud
```bash
./bin/procloud -port 8080 -tls-port 8443 -db procloud.db
```
Web Console URLs:
- **HTTPS (TLS 1.2+ / HTTP/2)**: `https://localhost:8443`
- **HTTP**: `http://localhost:8080`

CLI Flags:
- `-port <int>`: HTTP server listening port, or `0` to disable plain HTTP (default: `8080`)
- `-tls`: Enable HTTPS/TLS control plane listener (default: `true`)
- `-tls-port <int>`: HTTPS TLS listening port (default: `8443`)
- `-tls-cert <string>`: Path to TLS server certificate PEM (auto-generated SAN cert if omitted)
- `-tls-key <string>`: Path to TLS server private key PEM (auto-generated if omitted)
- `-tls-redirect`: Redirect plain HTTP traffic on `-port` to HTTPS (`-tls-port`) (default: `false`)
- `-db <string>`: SQLite database path (default: `procloud.db`)
- `-mock`: Run with hermetic in-memory mock container runtime
- `-version`: Print ProCloud version, git commit SHA, and build date

### 4. Cross-Platform Release Packaging
Package standalone binaries for macOS (arm64, amd64) and Linux (amd64, arm64) with SHA-256 checksums:
```bash
make release
# Or specify a version tag:
./scripts/build-release.sh v1.1.0
```

### 5. Trigger Milestone 1 (16 Steps)
Click the **"▶ Run First Milestone (16 Steps)"** button on the web console, or invoke via curl:
```bash
curl -X POST http://localhost:8080/api/v1/milestone/run
```
