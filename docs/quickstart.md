# ProCloud Quickstart Guide

Get up and running with ProCloud in under 2 minutes.

## Prerequisites
- Linux (RHEL/Rocky/Alma/Fedora, Ubuntu/Debian) or macOS with Podman machine.
- Podman >= 4.4 installed (`podman --version`).
- Go >= 1.20 (if compiling from source).

## Installation

### Option 1: One-Line Curl Installer (Recommended)
Install the latest verified ProCloud release binary for macOS (`arm64` / `amd64`) or Linux (`amd64` / `arm64`):

```bash
curl -fsSL https://procloud.co.in/install.sh | bash
```

Useful installer options:
```bash
# Install a specific version
curl -fsSL https://procloud.co.in/install.sh | bash -s -- --version v1.1.0

# Install & enable systemd service on Linux
curl -fsSL https://procloud.co.in/install.sh | bash -s -- --systemd

# Compile from source if Go is installed
curl -fsSL https://procloud.co.in/install.sh | bash -s -- --from-source
```

### Option 2: Build from Source
```bash
git clone https://github.com/sanjeevsenapati/procloud.git
cd procloud
go build -o bin/procloud ./cmd/api
```

## Running the Server

```bash
procloud -port 8080 -tls-port 8443 -db procloud.db
```

Access the ProGit White & Light Blue web console:
- **HTTPS (TLS 1.2+ / HTTP/2)**: `https://localhost:8443`
- **HTTP**: `http://localhost:8080`

Default credentials: `admin` / `admin123`.
