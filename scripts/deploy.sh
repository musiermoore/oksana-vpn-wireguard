#!/usr/bin/env sh
set -eu

SERVER_HOST="${SERVER_HOST:-root@31.128.43.64}"
APP_NAME="${APP_NAME:-oksana-vpn-wireguard}"
WORK_TREE="${WORK_TREE:-/var/apps/${APP_NAME}}"
STATE_DIR="${STATE_DIR:-/opt/oksana-vpn/wireguard}"
CONFIG_REMOTE_PATH="${CONFIG_REMOTE_PATH:-${WORK_TREE}/configs/config.yml}"
UNIT_NAME="${UNIT_NAME:-oksana-wg.service}"
LOCAL_BIN_DIR="${LOCAL_BIN_DIR:-bin}"
LOCAL_BIN_PATH="${LOCAL_BIN_PATH:-${LOCAL_BIN_DIR}/oksana-wg-linux-amd64}"
REMOTE_BIN_PATH="${REMOTE_BIN_PATH:-${WORK_TREE}/bin/oksana-wg}"
SERVER_IP="${SERVER_IP:-31.128.43.64}"
AUTH_USERNAME="${AUTH_USERNAME:-admin}"
AUTH_PASSWORD="${AUTH_PASSWORD:-27D5575F-11E7-41DD-B089-A0840ACF69C4}"
SERVER_LISTEN="${SERVER_LISTEN:-127.0.0.1:8090}"
WG_INTERFACE="${WG_INTERFACE:-wg0}"
WG_PORT="${WG_PORT:-51820}"
WG_IPV4_SUBNET="${WG_IPV4_SUBNET:-10.7.0.0/24}"
WG_IPV6_SUBNET="${WG_IPV6_SUBNET:-fddd:2c4:2c4:2c4::/64}"
WG_CONFIG_PATH="${WG_CONFIG_PATH:-/etc/wireguard/wg0.conf}"
STATE_CLIENTS_DIR="${STATE_CLIENTS_DIR:-${STATE_DIR}/clients}"
STATE_BACKUPS_DIR="${STATE_BACKUPS_DIR:-${STATE_DIR}/backups}"
STATE_SQLITE_PATH="${STATE_SQLITE_PATH:-${STATE_DIR}/state.db}"
TMP_CONFIG_PATH=""

cleanup() {
  if [ -n "${TMP_CONFIG_PATH}" ] && [ -f "${TMP_CONFIG_PATH}" ]; then
    rm -f "${TMP_CONFIG_PATH}"
  fi
}

trap cleanup EXIT INT TERM

require_local_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "Required command not found: $1" >&2
    exit 1
  fi
}

ensure_go_module() {
  if [ ! -f "go.mod" ]; then
    echo "Run this script from the project root." >&2
    exit 1
  fi
}

build_binary() {
  mkdir -p "${LOCAL_BIN_DIR}"
  GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "${LOCAL_BIN_PATH}" ./cmd/oksana-wg
}

render_config() {
  TMP_CONFIG_PATH="$(mktemp)"
  cat > "${TMP_CONFIG_PATH}" <<EOF
server:
  listen: "${SERVER_LISTEN}"

auth:
  username: "${AUTH_USERNAME}"
  password: "${AUTH_PASSWORD}"

wireguard:
  interface: "${WG_INTERFACE}"
  listen_port: ${WG_PORT}
  endpoint: "${SERVER_IP}"
  ipv4_subnet: "${WG_IPV4_SUBNET}"
  ipv6_subnet: "${WG_IPV6_SUBNET}"
  default_dns:
    - "1.1.1.1"
    - "1.0.0.1"
  config_path: "${WG_CONFIG_PATH}"

paths:
  clients_dir: "${STATE_CLIENTS_DIR}"
  backups_dir: "${STATE_BACKUPS_DIR}"
  sqlite_path: "${STATE_SQLITE_PATH}"
EOF
}

prepare_server() {
  ssh "${SERVER_HOST}" \
    WORK_TREE="${WORK_TREE}" \
    STATE_DIR="${STATE_DIR}" \
    CONFIG_REMOTE_PATH="${CONFIG_REMOTE_PATH}" \
    REMOTE_BIN_PATH="${REMOTE_BIN_PATH}" \
    UNIT_NAME="${UNIT_NAME}" \
    'sh -s' <<'EOF'
set -eu

require_root() {
  if [ "$(id -u)" -ne 0 ]; then
    echo "This script must run as root on the server." >&2
    exit 1
  fi
}

detect_package_manager() {
  if command -v apt-get >/dev/null 2>&1; then
    echo apt
    return
  fi
  if command -v dnf >/dev/null 2>&1; then
    echo dnf
    return
  fi
  if command -v yum >/dev/null 2>&1; then
    echo yum
    return
  fi
  echo "Unsupported package manager." >&2
  exit 1
}

install_packages() {
  if command -v update-ca-certificates >/dev/null 2>&1; then
    return
  fi

  package_manager="$(detect_package_manager)"
  case "$package_manager" in
    apt)
      apt-get update
      apt-get install -y ca-certificates
      ;;
    dnf)
      dnf install -y ca-certificates
      ;;
    yum)
      yum install -y ca-certificates
      ;;
  esac
}

prepare_directories() {
  mkdir -p \
    "$WORK_TREE" \
    "$WORK_TREE/bin" \
    "$WORK_TREE/configs" \
    "$STATE_DIR/clients" \
    "$STATE_DIR/backups"
}

install_systemd_unit() {
  cat > "/etc/systemd/system/${UNIT_NAME}" <<UNIT
[Unit]
Description=Oksana VPN WireGuard Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${WORK_TREE}
ExecStart=${REMOTE_BIN_PATH} -config ${CONFIG_REMOTE_PATH}
Restart=always
RestartSec=5
User=root

[Install]
WantedBy=multi-user.target
UNIT

  systemctl daemon-reload
}

require_root
install_packages
prepare_directories
install_systemd_unit
EOF
}

upload_artifacts() {
  remote_bin_tmp="${REMOTE_BIN_PATH}.tmp"
  remote_config_tmp="${CONFIG_REMOTE_PATH}.tmp"

  scp "${LOCAL_BIN_PATH}" "${SERVER_HOST}:${remote_bin_tmp}"
  scp "${TMP_CONFIG_PATH}" "${SERVER_HOST}:${remote_config_tmp}"
  ssh "${SERVER_HOST}" "mv '${remote_bin_tmp}' '${REMOTE_BIN_PATH}' && mv '${remote_config_tmp}' '${CONFIG_REMOTE_PATH}' && chmod 755 '${REMOTE_BIN_PATH}' && chmod 600 '${CONFIG_REMOTE_PATH}'"
}

start_service() {
  ssh "${SERVER_HOST}" "systemctl enable --now '${UNIT_NAME}' && systemctl restart '${UNIT_NAME}' && systemctl status --no-pager '${UNIT_NAME}'"
}

main() {
  require_local_command go
  require_local_command ssh
  require_local_command scp
  ensure_go_module
  build_binary
  render_config
  prepare_server
  upload_artifacts
  start_service

  cat <<EOF
Deployment completed.

Server: ${SERVER_HOST}
App directory: ${WORK_TREE}
Binary: ${REMOTE_BIN_PATH}
Config: ${CONFIG_REMOTE_PATH}
Service: ${UNIT_NAME}
Endpoint: ${SERVER_IP}
Auth user: ${AUTH_USERNAME}
EOF
}

main "$@"
