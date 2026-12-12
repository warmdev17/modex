#!/usr/bin/env bash
set -euo pipefail

# Build and deploy modex-cloud to a Linux amd64 VPS without hardcoding server addresses or secrets.
# Usage:
#   VPS_HOST=1.2.3.4 VPS_PORT=22 VPS_USER=root DOMAIN=modex.example.com ./scripts/deploy_modex_cloud.sh
# Or for bare-IP self-signed TLS:
#   VPS_HOST=1.2.3.4 VPS_PORT=22 VPS_USER=root TLS_IP=1.2.3.4 ./scripts/deploy_modex_cloud.sh

: "${VPS_HOST:?Set VPS_HOST}"
VPS_PORT="${VPS_PORT:-22}"
VPS_USER="${VPS_USER:-root}"
POP_ID="${POP_ID:-pop-1}"
REGION="${REGION:-default}"
MODE="${MODE:-all}"
DOMAIN="${DOMAIN:-}"
TLS_IP="${TLS_IP:-}"
PLAIN_LISTEN="${PLAIN_LISTEN:-}"
EXTRA_ARGS="${EXTRA_ARGS:-}"

if [[ -z "$DOMAIN" && -z "$TLS_IP" ]]; then
  echo "error: set DOMAIN (for HTTPS CA/Let's Encrypt) or TLS_IP (for self-signed IP SAN TLS)" >&2
  exit 1
fi

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP_BIN="$(mktemp)"
trap 'rm -f "$TMP_BIN"' EXIT

echo "Building linux/amd64 modex-cloud..."
(cd "$REPO_ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$TMP_BIN" ./cmd/modex-cloud)

SSH_OPTS=(-p "$VPS_PORT" -o BatchMode=yes -o ConnectTimeout=10)
SCP_OPTS=(-P "$VPS_PORT" -o BatchMode=yes -o ConnectTimeout=10)

echo "Uploading binary and systemd unit to ${VPS_USER}@${VPS_HOST}:${VPS_PORT}..."
scp "${SCP_OPTS[@]}" "$TMP_BIN" "${VPS_USER}@${VPS_HOST}:/usr/local/bin/modex-cloud.new"
scp "${SCP_OPTS[@]}" "$REPO_ROOT/scripts/modex-cloud.service" "${VPS_USER}@${VPS_HOST}:/etc/systemd/system/modex-cloud.service"

if [[ -n "$DOMAIN" && -z "$TLS_IP" ]]; then
  ARGS="--state-dir /var/lib/modex-cloud --mode ${MODE} --listen :443 --pop-id ${POP_ID} --region ${REGION} --public-url https://${DOMAIN} --tls-cert /var/lib/modex-cloud/certs/fullchain.pem --tls-key /var/lib/modex-cloud/certs/privkey.pem"
elif [[ -n "$DOMAIN" && -n "$TLS_IP" ]]; then
  ARGS="--state-dir /var/lib/modex-cloud --mode ${MODE} --listen :443 --plain-listen ${PLAIN_LISTEN:-127.0.0.1:8443} --pop-id ${POP_ID} --region ${REGION} --public-url https://${DOMAIN} --tls-self-signed-ip ${TLS_IP}"
else
  ARGS="--state-dir /var/lib/modex-cloud --mode ${MODE} --listen :443 --pop-id ${POP_ID} --region ${REGION} --public-url https://${TLS_IP} --tls-self-signed-ip ${TLS_IP}"
fi
if [[ -n "$PLAIN_LISTEN" && "$ARGS" != *"--plain-listen"* ]]; then
  ARGS="${ARGS} --plain-listen ${PLAIN_LISTEN}"
fi
if [[ -n "$EXTRA_ARGS" ]]; then
  ARGS="${ARGS} ${EXTRA_ARGS}"
fi

ssh "${SSH_OPTS[@]}" "${VPS_USER}@${VPS_HOST}" bash -s -- "$ARGS" <<'REMOTE'
set -euo pipefail
ARGS="$*"
id -u modex-cloud >/dev/null 2>&1 || useradd --system --home-dir /var/lib/modex-cloud --shell /usr/sbin/nologin modex-cloud
install -d -m 0700 -o modex-cloud -g modex-cloud /var/lib/modex-cloud
install -d -m 0750 -o root -g modex-cloud /etc/modex-cloud
chmod 0755 /usr/local/bin/modex-cloud.new
mv /usr/local/bin/modex-cloud.new /usr/local/bin/modex-cloud
ENV_FILE=/etc/modex-cloud/env
ENV_TMP=$(mktemp /etc/modex-cloud/env.XXXXXX)
if [[ -f "$ENV_FILE" ]]; then
  grep -v '^MODEX_CLOUD_ARGS=' "$ENV_FILE" > "$ENV_TMP" || true
fi
printf 'MODEX_CLOUD_ARGS="%s"\n' "$ARGS" >> "$ENV_TMP"
chmod 0640 "$ENV_TMP"
chown root:modex-cloud "$ENV_TMP"
mv "$ENV_TMP" "$ENV_FILE"
systemctl daemon-reload
systemctl enable modex-cloud
systemctl restart modex-cloud
sleep 1
systemctl --no-pager -l status modex-cloud | head -n 20
REMOTE
