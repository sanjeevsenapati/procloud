#!/usr/bin/env bash
# ==============================================================================
# ProCloud One-Line Installer
# Usage:
#   curl -fsSL https://procloud.co.in/install.sh | bash
#   curl -fsSL https://raw.githubusercontent.com/sanjeevsenapati/procloud/docs/install.sh | bash
#
# Options:
#   --version <tag>       Install a specific release tag (e.g. v1.1.0)
#   --install-dir <path>  Override target binary directory (default: /usr/local/bin)
#   --from-source         Build directly from Git source instead of release tarball
#   --skip-verify         Skip SHA-256 checksum verification
#   --systemd             Install & enable systemd service unit (Linux only)
#   --start               Start ProCloud control plane after installation
#   -h, --help            Show this help message
# ==============================================================================
set -euo pipefail

REPO_OWNER="sanjeevsenapati"
REPO_NAME="procloud"
REPO_URL="https://github.com/${REPO_OWNER}/${REPO_NAME}"
DEFAULT_VERSION="v1.1.0"

VERSION="${PROCLOUD_VERSION:-}"
INSTALL_DIR="${PROCLOUD_INSTALL_DIR:-}"
FROM_SOURCE="${PROCLOUD_FROM_SOURCE:-0}"
SKIP_VERIFY="${PROCLOUD_SKIP_VERIFY:-0}"
SETUP_SYSTEMD="0"
START_AFTER="0"
DATA_DIR="${PROCLOUD_DATA_DIR:-/var/lib/procloud}"

if [ -t 1 ]; then
  RED='\033[0;31m'
  GREEN='\033[0;32m'
  YELLOW='\033[1;33m'
  BLUE='\033[0;34m'
  CYAN='\033[0;36m'
  BOLD='\033[1m'
  NC='\033[0m'
else
  RED='' GREEN='' YELLOW='' BLUE='' CYAN='' BOLD='' NC=''
fi

info()  { printf "${BLUE}[ProCloud]${NC} %s\n" "$*"; }
ok()    { printf "${GREEN}[  OK  ]${NC} %s\n" "$*"; }
warn()  { printf "${YELLOW}[ WARN ]${NC} %s\n" "$*"; }
err()   { printf "${RED}[ERROR ]${NC} %s\n" "$*" >&2; }
die()   { err "$*"; exit 1; }

usage() {
  cat <<EOF
ProCloud Installer (${REPO_URL})

Usage:
  curl -fsSL https://procloud.co.in/install.sh | bash -s -- [options]

Options:
  --version <tag>       Release tag to install (default: latest release, fallback ${DEFAULT_VERSION})
  --install-dir <dir>   Target bin directory (default: /usr/local/bin or ~/.local/bin)
  --from-source         Clone repository and compile with Go instead of downloading binary
  --skip-verify         Skip SHA-256 checksum verification
  --systemd             Configure & enable systemd unit (Linux root/sudo)
  --start               Launch ProCloud immediately after installation
  -h, --help            Show this help output

Environment Variables:
  PROCLOUD_VERSION      Same as --version
  PROCLOUD_INSTALL_DIR  Same as --install-dir
  PROCLOUD_DATA_DIR     Database/TLS data directory for --systemd (default: /var/lib/procloud)
  PROCLOUD_FROM_SOURCE  Set to 1 to compile from source
  PROCLOUD_SKIP_VERIFY  Set to 1 to skip checksum verification
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    -v|--version)
      [ $# -ge 2 ] || die "--version requires an argument"
      VERSION="$2"; shift 2 ;;
    -d|--install-dir)
      [ $# -ge 2 ] || die "--install-dir requires an argument"
      INSTALL_DIR="$2"; shift 2 ;;
    --from-source)
      FROM_SOURCE="1"; shift ;;
    --skip-verify)
      SKIP_VERIFY="1"; shift ;;
    --systemd)
      SETUP_SYSTEMD="1"; shift ;;
    --start)
      START_AFTER="1"; shift ;;
    -h|--help)
      usage; exit 0 ;;
    *)
      die "Unknown option: $1 (use --help for usage)" ;;
  esac
done

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "Required command '$1' not found in PATH"
}

detect_platform() {
  local raw_os raw_arch
  raw_os="$(uname -s)"
  raw_arch="$(uname -m)"

  case "${raw_os}" in
    Linux|linux)   GOOS="linux" ;;
    Darwin|darwin) GOOS="darwin" ;;
    *) die "Unsupported operating system: ${raw_os} (supported: linux, darwin)" ;;
  esac

  case "${raw_arch}" in
    x86_64|amd64)  GOARCH="amd64" ;;
    arm64|aarch64) GOARCH="arm64" ;;
    *) die "Unsupported CPU architecture: ${raw_arch} (supported: amd64, arm64)" ;;
  esac
}

resolve_latest_version() {
  if [ -n "${VERSION}" ]; then
    case "${VERSION}" in
      v*) ;;
      *)  VERSION="v${VERSION}" ;;
    esac
    return 0
  fi

  info "Detecting latest ProCloud release from GitHub..."
  local detected=""

  if command -v curl >/dev/null 2>&1; then
    detected="$(curl -fsSL "https://api.github.com/repos/${REPO_OWNER}/${REPO_NAME}/releases/latest" 2>/dev/null \
      | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)"

    if [ -z "${detected}" ]; then
      detected="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "${REPO_URL}/releases/latest" 2>/dev/null \
        | sed 's#.*/tag/##' || true)"
    fi
  fi

  case "${detected}" in
    v[0-9]*)
      VERSION="${detected}" ;;
    *)
      warn "Could not auto-detect latest tag; falling back to ${DEFAULT_VERSION}"
      VERSION="${DEFAULT_VERSION}" ;;
  esac
}

choose_install_dir() {
  if [ -n "${INSTALL_DIR}" ]; then
    return 0
  fi
  if [ -w "/usr/local/bin" ] || [ "$(id -u)" = "0" ] || command -v sudo >/dev/null 2>&1; then
    INSTALL_DIR="/usr/local/bin"
  else
    INSTALL_DIR="${HOME}/.local/bin"
  fi
}

install_binary_file() {
  local src_bin="$1"
  local target_bin="${INSTALL_DIR}/procloud"

  mkdir -p "${INSTALL_DIR}" 2>/dev/null || true

  if [ -w "${INSTALL_DIR}" ]; then
    install -m 0755 "${src_bin}" "${target_bin}"
  elif command -v sudo >/dev/null 2>&1; then
    info "Elevated permissions required to install binary into ${INSTALL_DIR}..."
    sudo mkdir -p "${INSTALL_DIR}"
    sudo install -m 0755 "${src_bin}" "${target_bin}"
  else
    INSTALL_DIR="${HOME}/.local/bin"
    target_bin="${INSTALL_DIR}/procloud"
    warn "Cannot write to /usr/local/bin without sudo; installing to ${INSTALL_DIR}"
    mkdir -p "${INSTALL_DIR}"
    install -m 0755 "${src_bin}" "${target_bin}"
  fi

  INSTALLED_BIN="${target_bin}"
}

verify_checksum() {
  local archive_file="$1"
  local checksums_file="$2"
  local expected actual archive_base

  archive_base="$(basename "${archive_file}")"
  expected="$(awk -v f="${archive_base}" '$2 == f || $2 == ("./" f) { print $1; exit }' "${checksums_file}")"
  [ -n "${expected}" ] || die "Checksum entry for ${archive_base} not found in checksums.txt"

  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "${archive_file}" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "${archive_file}" | awk '{print $1}')"
  else
    warn "Neither sha256sum nor shasum found; skipping checksum verification"
    return 0
  fi

  if [ "${expected}" != "${actual}" ]; then
    die "SHA-256 mismatch for ${archive_base}: expected ${expected}, got ${actual}"
  fi
  ok "Verified SHA-256 checksum (${actual})"
}

build_from_source() {
  local workdir="$1"
  require_cmd git
  require_cmd go

  info "Cloning ${REPO_URL} (${VERSION})..."
  if ! git clone --depth 1 --branch "${VERSION}" "${REPO_URL}.git" "${workdir}/src" 2>/dev/null; then
    warn "Tag ${VERSION} not found on remote; cloning default branch instead..."
    git clone --depth 1 "${REPO_URL}.git" "${workdir}/src"
  fi

  local ver_num commit build_date ldflags
  ver_num="${VERSION#v}"
  commit="$(git -C "${workdir}/src" rev-parse --short HEAD 2>/dev/null || echo 'source')"
  build_date="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  ldflags="-s -w -X 'main.Version=${ver_num}' -X 'main.GitCommit=${commit}' -X 'main.BuildDate=${build_date}'"

  info "Building ProCloud from source for ${GOOS}/${GOARCH}..."
  (
    cd "${workdir}/src"
    CGO_ENABLED=0 GOOS="${GOOS}" GOARCH="${GOARCH}" go build -ldflags "${ldflags}" -o "${workdir}/procloud" ./cmd/api
  )
  install_binary_file "${workdir}/procloud"
}

download_and_install_release() {
  local workdir="$1"
  local archive_name="procloud_${VERSION}_${GOOS}_${GOARCH}"
  local archive_file="${workdir}/${archive_name}.tar.gz"
  local base_url="${PROCLOUD_RELEASE_BASE:-${REPO_URL}/releases/download}/${VERSION}"
  local checksums_file="${workdir}/checksums.txt"

  require_cmd curl
  require_cmd tar

  info "Downloading ProCloud ${VERSION} (${GOOS}/${GOARCH})..."
  if ! curl -fsSL -o "${archive_file}" "${base_url}/${archive_name}.tar.gz"; then
    if command -v go >/dev/null 2>&1 && command -v git >/dev/null 2>&1; then
      warn "Release asset ${archive_name}.tar.gz unavailable (CI build may still be running); falling back to source build..."
      build_from_source "${workdir}"
      return 0
    fi
    die "Failed downloading ${base_url}/${archive_name}.tar.gz (check release tag or retry with --from-source)"
  fi

  if [ "${SKIP_VERIFY}" != "1" ]; then
    if curl -fsSL -o "${checksums_file}" "${base_url}/checksums.txt"; then
      verify_checksum "${archive_file}" "${checksums_file}"
    else
      warn "checksums.txt not found for ${VERSION}; skipping SHA-256 verification"
    fi
  fi

  tar -xzf "${archive_file}" -C "${workdir}"
  local extracted_bin="${workdir}/${archive_name}/procloud"
  [ -f "${extracted_bin}" ] || die "Expected binary not found inside ${archive_name}.tar.gz"

  install_binary_file "${extracted_bin}"
}

setup_systemd_service() {
  [ "${GOOS}" = "linux" ] || die "--systemd is only supported on Linux hosts"
  command -v systemctl >/dev/null 2>&1 || die "systemctl not found"

  local unit_file="/etc/systemd/system/procloud.service"
  local unit_content
  unit_content="[Unit]
Description=ProCloud Single-Node Sovereign Cloud Control Plane
Documentation=${REPO_URL}
After=network-online.target podman.socket
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${DATA_DIR}
ExecStart=${INSTALLED_BIN} -port 8080 -tls-port 8443 -db ${DATA_DIR}/procloud.db
Restart=on-failure
RestartSec=5s
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
"
  info "Installing systemd unit at ${unit_file}..."
  if [ "$(id -u)" = "0" ]; then
    mkdir -p "${DATA_DIR}"
    printf "%s" "${unit_content}" > "${unit_file}"
    systemctl daemon-reload
    systemctl enable --now procloud
  else
    sudo mkdir -p "${DATA_DIR}"
    printf "%s" "${unit_content}" | sudo tee "${unit_file}" >/dev/null
    sudo systemctl daemon-reload
    sudo systemctl enable --now procloud
  fi
  ok "systemd service 'procloud' enabled and started (data dir: ${DATA_DIR})"
}

check_podman() {
  if command -v podman >/dev/null 2>&1; then
    ok "Podman detected: $(podman --version)"
  else
    warn "Podman CLI was not found in PATH."
    if [ "${GOOS}" = "darwin" ]; then
      printf "       Install on macOS: brew install podman && podman machine init && podman machine start\n"
    else
      printf "       Install on Linux: sudo apt install -y podman  (Debian/Ubuntu) or  sudo dnf install -y podman  (RHEL/Fedora)\n"
    fi
    printf "       ProCloud can still run in sandbox mode using: procloud -mock\n"
  fi
}

main() {
  printf "\n${BOLD}${CYAN}  ⚡ ProCloud Control Plane Installer${NC}\n"
  printf "  ------------------------------------\n\n"

  detect_platform
  resolve_latest_version
  choose_install_dir

  local workdir
  workdir="$(mktemp -d)"
  trap "rm -rf '${workdir}'" EXIT

  if [ "${FROM_SOURCE}" = "1" ]; then
    build_from_source "${workdir}"
  else
    download_and_install_release "${workdir}"
  fi

  ok "Installed binary: ${INSTALLED_BIN}"
  if "${INSTALLED_BIN}" -version >/dev/null 2>&1; then
    info "Installed version: $("${INSTALLED_BIN}" -version)"
  fi

  check_podman

  if [ "${SETUP_SYSTEMD}" = "1" ]; then
    setup_systemd_service
  fi

  case ":${PATH}:" in
    *":${INSTALL_DIR}:"*) ;;
    *)
      warn "${INSTALL_DIR} is not currently in your PATH."
      printf "       Add it via: export PATH=\"%s:\$PATH\"\n" "${INSTALL_DIR}"
      ;;
  esac

  printf "\n${GREEN}${BOLD}ProCloud ${VERSION} is ready!${NC}\n\n"
  printf "  ${BOLD}Start ProCloud Control Plane:${NC}\n"
  printf "    ${CYAN}procloud -port 8080 -tls-port 8443 -db procloud.db${NC}\n\n"
  printf "  ${BOLD}Web Console URLs:${NC}\n"
  printf "    HTTPS (TLS / HTTP/2): ${GREEN}https://localhost:8443${NC}\n"
  printf "    HTTP:                 ${BLUE}http://localhost:8080${NC}\n\n"
  printf "  ${BOLD}Default Login:${NC} admin / admin123\n\n"

  if [ "${START_AFTER}" = "1" ] && [ "${SETUP_SYSTEMD}" != "1" ]; then
    local runtime_dir="${HOME}/.procloud"
    mkdir -p "${runtime_dir}"
    info "Launching ProCloud (db: ${runtime_dir}/procloud.db)..."
    exec "${INSTALLED_BIN}" -port 8080 -tls-port 8443 -db "${runtime_dir}/procloud.db"
  fi
}

main "$@"
