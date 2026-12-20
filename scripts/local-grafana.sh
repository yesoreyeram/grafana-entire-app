#!/usr/bin/env bash
# Run a local Grafana (no Docker) with this repo's dist/ and provisioning.
# Usage: scripts/local-grafana.sh [start|stop]   (needs dist/ built first)
set -euo pipefail

VERSION="${GRAFANA_VERSION:-13.4.0}"
REPO="$(cd "$(dirname "$0")/.." && pwd)"
HOME_DIR="${GF_LOCAL_HOME:-/tmp/gf}"
INSTALL="/opt/grafana-dl/grafana-${VERSION}"
# The local mock API (TST-FR-05) listens on its own loopback address, so the host policy can exempt
# it while localhost and 127.0.0.1 stay refused (the SEC-FR-01 e2e test relies on that).
MOCK_ADDR="${ENTIRE_MOCK_API_ADDR:-127.0.0.2:8443}"

# Started by absolute path so stop matches only this Grafana; its plugin processes exit with it.
stop() {
  pkill -f "${HOME_DIR}/mockapi -addr" 2>/dev/null || true
  pkill -f "${INSTALL}/bin/grafana server" 2>/dev/null || true
  for _ in $(seq 1 20); do pgrep -f "${INSTALL}/bin/grafana server" >/dev/null || return 0; sleep 0.5; done
}

if [[ "${1:-start}" == "stop" ]]; then stop; exit 0; fi

if [[ ! -x "${INSTALL}/bin/grafana" ]]; then
  mkdir -p /opt/grafana-dl
  curl -fsSL "https://dl.grafana.com/oss/release/grafana-${VERSION}.linux-amd64.tar.gz" -o /opt/grafana-dl/grafana.tgz
  tar -xzf /opt/grafana-dl/grafana.tgz -C /opt/grafana-dl
  [[ -d "${INSTALL}" ]] || mv /opt/grafana-dl/grafana-v"${VERSION}" "${INSTALL}"
fi

stop
mkdir -p "${HOME_DIR}"/{data,logs,plugins,prov}
ln -sfn "${REPO}/dist" "${HOME_DIR}/plugins/yesoreyeram-entire-app"
rm -rf "${HOME_DIR:?}/prov/"*
cp -r "${REPO}/provisioning/"* "${HOME_DIR}/prov/"
mkdir -p "${HOME_DIR}/prov/alerting" "${HOME_DIR}/prov/dashboards"

(cd "${REPO}" && go build -o "${HOME_DIR}/mockapi" ./tests/mockapi)
setsid "${HOME_DIR}/mockapi" -addr "${MOCK_ADDR}" -hosts "${MOCK_ADDR%:*}" >"${HOME_DIR}/mockapi.log" 2>&1 &
for _ in $(seq 1 20); do "${HOME_DIR}/mockapi" -probe "${MOCK_ADDR}" 2>/dev/null && break; sleep 0.5; done

(
  cd "${INSTALL}"
  export GF_PATHS_DATA="${HOME_DIR}/data" GF_PATHS_PLUGINS="${HOME_DIR}/plugins" \
    GF_PATHS_PROVISIONING="${HOME_DIR}/prov" GF_PATHS_LOGS="${HOME_DIR}/logs" \
    GF_SERVER_HTTP_PORT=3000 GF_SECURITY_ADMIN_PASSWORD=admin GF_USERS_DEFAULT_THEME=dark \
    GF_PLUGINS_ALLOW_LOADING_UNSIGNED_PLUGINS=yesoreyeram-entire-app,yesoreyeram-entire-datasource \
    GF_FEATURE_TOGGLES_ENABLE=externalServiceAccounts GF_AUTH_MANAGED_SERVICE_ACCOUNTS_ENABLED=true \
    GF_PLUGINS_FORWARD_HOST_ENV_VARS=yesoreyeram-entire-datasource \
    ENTIRE_MOCK_API_URL="https://${MOCK_ADDR}" \
    GF_PLUGIN_ALLOWED_INTERNAL_NETWORKS="${MOCK_ADDR%:*}/32" \
    GF_ANALYTICS_REPORTING_ENABLED=false GF_ANALYTICS_CHECK_FOR_UPDATES=false \
    GF_ANALYTICS_CHECK_FOR_PLUGIN_UPDATES=false GF_NEWS_NEWS_FEED_ENABLED=false \
    NO_PROXY="localhost,127.0.0.1,${MOCK_ADDR%:*}" no_proxy="localhost,127.0.0.1,${MOCK_ADDR%:*}"
  setsid "${INSTALL}/bin/grafana" server --homepath "${INSTALL}" >"${HOME_DIR}/grafana.log" 2>&1 &
)

for _ in $(seq 1 60); do
  curl -fs http://127.0.0.1:3000/api/health >/dev/null 2>&1 && { echo "Grafana ${VERSION} on http://127.0.0.1:3000 (admin/admin)"; exit 0; }
  sleep 2
done
echo "Grafana did not start; see ${HOME_DIR}/grafana.log" >&2
exit 1
