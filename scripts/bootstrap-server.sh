#!/usr/bin/env sh
set -eu

APP_NAME="${APP_NAME:-oksana-vpn-wireguard}"
BRANCH="${BRANCH:-main}"
REPO_DIR="${REPO_DIR:-/var/repositories/${APP_NAME}}"
WORK_TREE="${WORK_TREE:-/var/apps/${APP_NAME}}"
STATE_DIR="${STATE_DIR:-/opt/oksana-vpn/wireguard}"
IMAGE_TAG="${IMAGE_TAG:-${APP_NAME}-builder:latest}"
CONTAINER_NAME="${CONTAINER_NAME:-${APP_NAME}-build}"

require_root() {
  if [ "$(id -u)" -ne 0 ]; then
    echo "This script must be run as root." >&2
    exit 1
  fi
}

detect_package_manager() {
  if command -v apt-get >/dev/null 2>&1; then
    echo "apt"
    return
  fi
  if command -v dnf >/dev/null 2>&1; then
    echo "dnf"
    return
  fi
  if command -v yum >/dev/null 2>&1; then
    echo "yum"
    return
  fi

  echo "Unsupported package manager. Install git and Docker manually." >&2
  exit 1
}

install_base_packages() {
  package_manager="$(detect_package_manager)"

  case "$package_manager" in
    apt)
      apt-get update
      apt-get install -y git ca-certificates curl docker.io
      ;;
    dnf)
      dnf install -y git ca-certificates curl docker
      ;;
    yum)
      yum install -y git ca-certificates curl docker
      ;;
  esac
}

enable_docker() {
  systemctl enable --now docker
}

prepare_directories() {
  mkdir -p \
    "$REPO_DIR" \
    "$WORK_TREE" \
    "$WORK_TREE/bin" \
    "$WORK_TREE/configs" \
    "$STATE_DIR/clients" \
    "$STATE_DIR/backups"

  chmod 755 \
    /var/repositories \
    "$(dirname "$WORK_TREE")" \
    "$WORK_TREE" \
    "$WORK_TREE/bin" \
    "$STATE_DIR" \
    "$STATE_DIR/clients" \
    "$STATE_DIR/backups"
}

init_bare_repo() {
  if [ ! -d "$REPO_DIR/refs" ]; then
    git init --bare "$REPO_DIR"
  fi

  git --git-dir="$REPO_DIR" symbolic-ref HEAD "refs/heads/${BRANCH}"
}

install_post_receive_hook() {
  cat > "${REPO_DIR}/hooks/post-receive" <<EOF
#!/usr/bin/env sh
set -eu

GIT_DIR="${REPO_DIR}"
WORK_TREE="${WORK_TREE}"
STATE_DIR="${STATE_DIR}"
BRANCH="refs/heads/${BRANCH}"
IMAGE_TAG="${IMAGE_TAG}"
CONTAINER_NAME="${CONTAINER_NAME}"

build_binary() {
  mkdir -p "\${WORK_TREE}/bin"
  docker build -f "\${WORK_TREE}/build/Dockerfile" -t "\${IMAGE_TAG}" "\${WORK_TREE}"
  docker rm -f "\${CONTAINER_NAME}" >/dev/null 2>&1 || true
  docker create --name "\${CONTAINER_NAME}" "\${IMAGE_TAG}" >/dev/null
  docker cp "\${CONTAINER_NAME}:/out/oksana-wg" "\${WORK_TREE}/bin/oksana-wg"
  docker rm -f "\${CONTAINER_NAME}" >/dev/null
  chmod 755 "\${WORK_TREE}/bin/oksana-wg"
}

ensure_runtime_layout() {
  mkdir -p "\${STATE_DIR}/clients" "\${STATE_DIR}/backups" "\${WORK_TREE}/configs"

  if [ ! -f "\${WORK_TREE}/configs/config.yml" ] && [ -f "\${WORK_TREE}/configs/config.yml.example" ]; then
    cp "\${WORK_TREE}/configs/config.yml.example" "\${WORK_TREE}/configs/config.yml"
    chmod 600 "\${WORK_TREE}/configs/config.yml"
  fi
}

while read oldrev newrev refname; do
  if [ "\${refname}" = "\${BRANCH}" ]; then
    mkdir -p "\${WORK_TREE}"
    git --work-tree="\${WORK_TREE}" --git-dir="\${GIT_DIR}" checkout -f ${BRANCH}
    ensure_runtime_layout
    build_binary
  fi
done
EOF

  chmod 755 "${REPO_DIR}/hooks/post-receive"
}

print_next_steps() {
  cat <<EOF
Server bootstrap completed.

Next steps:
1. Add the remote locally:
   git remote add production root@<server-ip>:${REPO_DIR}
2. Push the project:
   git push -u production ${BRANCH}
3. Edit the server config if needed:
   ${WORK_TREE}/configs/config.yml
4. Start the service in background after the first push:
   sh ${WORK_TREE}/scripts/install-systemd-service.sh
EOF
}

require_root
install_base_packages
enable_docker
prepare_directories
init_bare_repo
install_post_receive_hook
print_next_steps
