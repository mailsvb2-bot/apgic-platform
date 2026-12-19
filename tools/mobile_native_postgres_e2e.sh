#!/usr/bin/env bash
# Run the native proof against this checkout's canonical API and disposable DB.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
case "${1:-}" in
  ios|android) surface="$1" ;;
  *) echo "usage: $0 ios|android" >&2; exit 2 ;;
esac
export PATH="${APGIC_CI_PG_BIN:?PostgreSQL 16 binaries required}:$PATH"
work="$(mktemp -d)"
api_pid=""
cleanup() {
  local status=$?
  trap - EXIT
  if [[ -n "$api_pid" ]]; then
    kill "$api_pid" 2>/dev/null || true
    wait "$api_pid" 2>/dev/null || true
  fi
  if [[ -f "$work/db/postmaster.pid" ]]; then
    pg_ctl -D "$work/db" -m fast -w stop >/dev/null || status=1
  fi
  if [[ "$status" != 0 && -f "$work/api.log" ]]; then
    tail -n 100 "$work/api.log" >&2
  fi
  rm -rf -- "$work"
  exit "$status"
}
trap cleanup EXIT
mkdir -p "$ROOT/evidence"
# No remote database, no existing local cluster, no production credentials.
initdb -D "$work/db" -U apgic --auth=trust --no-locale >/dev/null
pg_ctl -D "$work/db" -l "$work/postgres.log" -o "-h 127.0.0.1 -p 55439 -k $work" -w start >/dev/null
createdb -h 127.0.0.1 -p 55439 -U apgic apgic_native_ci
export APGIC_DATABASE_URL="postgres://apgic@127.0.0.1:55439/apgic_native_ci?sslmode=disable"
for migration in "$ROOT"/backend/migrations/[0-9][0-9][0-9][0-9][0-9][0-9]_*.sql; do
  psql "$APGIC_DATABASE_URL" -v ON_ERROR_STOP=1 -f "$migration" >/dev/null
done
export APGIC_ENVIRONMENT=STAGING APGIC_RELEASE_TRACK=R0
export APGIC_HTTP_ADDR=127.0.0.1:0
export APGIC_JURISDICTION_MATRIX_VERSION=jurisdiction-ci-v1
export APGIC_RETENTION_POLICY_VERSION=retention-ci-v1
export APGIC_SLO_POLICY_VERSION=slo-r0-ci-v1
export APGIC_PROVIDER_MATRIX_VERSION=providers-ci-v1
export APGIC_GROWTH_CONSENT_POLICY_VERSION=growth-consent-ci-v1
export APGIC_GROWTH_CONSENT_TEXT_HASH_OR_VERSION=ci-only:sha256:growth-consent-v1
export APGIC_COMMIT_SHA="$(git -C "$ROOT" rev-parse HEAD)"
export APGIC_CLIENT_SESSION_KEY=ci-only-native-session-key-000000000000
export APGIC_MOBILE_POLICY_VERSION=mobile013-ci-v1
export APGIC_MOBILE_CONTRACT_VERSION=0.10.0-r0-remote-config
export APGIC_MOBILE_SUPPORTED_CONTRACTS=0.8.0-r2-offline-sync,0.9.0-r0-mobile-compatibility,0.10.0-r0-remote-config
export APGIC_REMOTE_CONFIG_KEY_ID=native-ci-v1 APGIC_REMOTE_CONFIG_VERSION=1
export APGIC_REMOTE_CONFIG_POLICY_ID=native-ci-v1 APGIC_REMOTE_CONFIG_TTL_SECONDS=3600
export APGIC_REMOTE_CONFIG_DISABLED_CAPABILITIES=""
export APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64="$(python3 -c 'import base64; print(base64.b64encode(b"n"*32).decode())')"
export APGIC_MOBILE_FORCED_UPDATE_REASON=INCOMPATIBLE_CRITICAL
export APGIC_IOS_MIN_VERSION=1.4.0 APGIC_IOS_RECOMMENDED_VERSION=1.6.0 APGIC_IOS_MIN_BUILD=1 APGIC_IOS_UPDATE_URL=https://apgic.ru/update
export APGIC_ANDROID_MIN_VERSION=1.4.0 APGIC_ANDROID_RECOMMENDED_VERSION=1.6.0 APGIC_ANDROID_MIN_BUILD=1 APGIC_ANDROID_UPDATE_URL=https://apgic.ru/update
(cd "$ROOT/backend" && go build -o "$work/api" ./cmd/api)
"$work/api" >"$work/api.log" 2>&1 &
api_pid=$!
api_url=""
for attempt in $(seq 1 60); do
  kill -0 "$api_pid"
  # The API reports the actual address only after the socket is bound.
  addr="$(sed -nE 's/.* APGIC API listening on (127\.0\.0\.1:[1-9][0-9]{0,4})$/\1/p' "$work/api.log")"
  if [[ -n "$addr" ]] && curl -fsS --max-time 2 "http://$addr/readyz" | grep -q '"status":"ready"'; then
    api_url="http://$addr"
    break
  fi
  sleep 1
done
test -n "$api_url"
export APGIC_NATIVE_ORG_PRODUCT_BASE_URL="$api_url"
bash "$ROOT/tools/mobile_${surface}_capability_e2e.sh"
