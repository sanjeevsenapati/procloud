# ProCloud Architecture

ProCloud is a sovereign, single-node cloud platform designed to replace complex Kubernetes clusters with a clean, dependable Linux + Podman stack.

## Core Pillars

1. **Host-Native Orchestration**: Podman 4.x / 5.x engine running rootless or rootful OCI containers with direct cgroup v2 control.
2. **Systemd Quadlet Integration**: Container definitions compiled into native declarative systemd `.container`, `.pod`, and `.volume` unit files.
3. **Internal High-Performance Networking**: Netavark bridge network and CoreDNS integration with autonomous round-robin resolution.
4. **SQLite WAL Persistence**: Zero-dependency ACID metadata store operating in Write-Ahead Logging mode (`PRAGMA journal_mode=WAL;`).
5. **Multi-Tenant RBAC & Auto Secrets Vault**: Cryptographic tenant isolation paired with Podman Secrets Vault, automatically capturing DBaaS cluster and standalone database container passwords.
6. **Live Topology & Replication Visualization**: Dynamic 4-stage SVG flow diagrams for Load Balancers (Edge VIP &rarr; Listeners &rarr; Pools &rarr; Multi-Target Upstreams) and DBaaS clusters (Client &amp; Vault &rarr; DNSaaS / L4 LB &rarr; Primary/Replica Replication &rarr; Volumes).
