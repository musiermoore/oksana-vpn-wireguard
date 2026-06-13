#!/usr/bin/env sh
set -eu

APP_NAME="${APP_NAME:-oksana-vpn-wireguard}"
WORK_TREE="${WORK_TREE:-/var/apps/${APP_NAME}}"
CONFIG_PATH="${CONFIG_PATH:-${WORK_TREE}/configs/config.yml}"
BINARY_PATH="${BINARY_PATH:-${WORK_TREE}/bin/oksana-wg}"
UNIT_PATH="${UNIT_PATH:-/etc/systemd/system/oksana-wg.service}"
STATE_DIR="${STATE_DIR:-/opt/oksana-vpn/wireguard}"

require_root() {
  if [ "$(id -u)" -ne 0 ]; then
    echo "This script must be run as root." >&2
    exit 1
  fi
}

ensure_files() {
  if [ ! -x "$BINARY_PATH" ]; then
    echo "Binary not found: $BINARY_PATH" >&2
    echo "Push the project first so post-receive can build it." >&2
    exit 1
  fi

  if [ ! -f "$CONFIG_PATH" ] && [ -f "${WORK_TREE}/configs/config.yml.example" ]; then
    cp "${WORK_TREE}/configs/config.yml.example" "$CONFIG_PATH"
    chmod 600 "$CONFIG_PATH"
  fi

  if [ ! -f "$CONFIG_PATH" ]; then
    echo "Config not found: $CONFIG_PATH" >&2
    exit 1
  fi
}

prepare_runtime_directories() {
  mkdir -p \
    "$STATE_DIR/clients" \
    "$STATE_DIR/backups" \
    "$(dirname "$CONFIG_PATH")"
}

install_unit() {
  cat > "$UNIT_PATH" <<EOF
[Unit]
Description=Oksana VPN WireGuard Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${WORK_TREE}
ExecStart=${BINARY_PATH} -config ${CONFIG_PATH}
Restart=always
RestartSec=5
User=root

[Install]
WantedBy=multi-user.target
EOF
}

enable_service() {
  systemctl daemon-reload
  systemctl enable --now oksana-wg.service
  systemctl status --no-pager oksana-wg.service
}

require_root
prepare_runtime_directories
ensure_files
install_unit
enable_service
