# Changelog

All notable changes to **ProCloud** are documented in this file.

## [v1.1.0] - 2026-12-05

### Added
- **Native Control Plane HTTPS / TLS (`cmd/api/tls.go`, `cmd/api/main.go`, `cmd/api/server.go`)**:
  - HTTPS enabled by default on `:8443` (`-tls`, `-tls-port`) alongside HTTP on `:8080` (`-port`), with optional custom certificates (`-tls-cert`, `-tls-key`) and HTTP-to-HTTPS redirects (`-tls-redirect`).
  - Auto-generates and caches an ECDSA P-256 SAN certificate (`certs/procloud-server.crt`) covering `localhost`, `procloud.local`, `*.procloud.local`, `*.procloud.net`, `127.0.0.1`, `::1`, and local host IP addresses.
  - Emits `Strict-Transport-Security` over TLS and surfaces TLS status in `GET /api/v1/system/version`.
- **Database as a Service (DBaaS) (`internal/dbaas/`, `cmd/api/dbaas_handlers.go`, `internal/database/sqlite/dbaas.go`)**:
  - Managed **PostgreSQL**, **MySQL**, **MongoDB**, and **Redis** clusters in single-node and multi-node topologies with persistent volumes, Secret Vault credentials, DNSaaS registration, L4 Load Balancer VIPs, scaling, replica promotion, and snapshot backups.
  - Interactive **Query & Diagnostics** executor (`POST /api/v1/dbaas/clusters/{id}/query`) supporting real `psql`, `mysql`, `mongosh`, and `redis-cli` commands plus stateful mock evaluation.
- **Embedded Live L4/L7 Load Balancer Proxy (`internal/loadbalancer/proxy.go`)**:
  - Real `net/http`, HTTPS TLS, and L4 TCP stream listeners synchronized automatically on LB/pool/member/listener/policy updates (`GET /api/v1/loadbalancers/{id}/proxy-status`).
  - Target resolution across `container`, `pod`, `database` (DBaaS), `nodeport`, and `ip`, plus L7 `PATH_PREFIX` and `HOST_HEADER` routing policies and live metrics capture.
- **Integrated ProGit Git Service (`internal/gitservice/`, `cmd/api/git_service_handlers.go`)**:
  - Built-in bare repository hosting, Smart HTTP `/git/{owner}/{repo}.git`, remote mirroring (`import_url`), branch/commit/tree/blob UI, online commits, webhooks, Personal Access Tokens, and 1-click Build & Deploy triggers.

### Fixed
- Replaced native browser `confirm()` dialog on DBaaS cluster deletion with ProCloud's themed `promptConfirmAction` confirmation modal in `web/static/index.html`.
- Fixed DBaaS Query Executor real container client flags (`PGPASSWORD`, `-h 127.0.0.1`, Mongo `--authenticationDatabase admin`, quote-aware Redis CLI args) and mock runtime query detection.

## [v1.0.0]

- Initial ProCloud single-node sovereign cloud control plane release with Podman/Quadlet orchestration, SQLite WAL persistence, Netavark/VPC IPAM, Nginx Ingress, LBaaS UI & telemetry, DNSaaS, Cron Scheduler, PTY Terminal WebSockets, resource tagging, details pages, and cross-platform builds.
