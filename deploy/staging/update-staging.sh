#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
bash "$SCRIPT_DIR/assert-authorized-host.sh"

REPO_ROOT="${APGIC_REPO_ROOT:-/opt/apgic/current}"
ENV_FILE="${APGIC_ENV_FILE:-/etc/apgic/staging.env}"
TARGET_REF="${1:-origin/main}"
DEPLOY_LOCK_FILE="${APGIC_DEPLOY_LOCK_FILE:-/run/lock/apgic-staging-update.lock}"

mkdir -p "$(dirname "$DEPLOY_LOCK_FILE")"
exec 9>"$DEPLOY_LOCK_FILE"
if ! flock -n 9; then
  echo "another APGIC staging deployment is already running: $DEPLOY_LOCK_FILE" >&2
  exit 1
fi

cd "$REPO_ROOT"

if [[ ! -f "$ENV_FILE" ]]; then
  echo "missing APGIC environment file: $ENV_FILE" >&2
  exit 1
fi

set -a
source "$ENV_FILE"
set +a

: "${APGIC_DATABASE_URL:?APGIC_DATABASE_URL is required}"
: "${APGIC_COMMIT_SHA:?APGIC_COMMIT_SHA is required}"
: "${APGIC_MOBILE_POLICY_VERSION:?APGIC_MOBILE_POLICY_VERSION is required}"
: "${APGIC_MOBILE_CONTRACT_VERSION:?APGIC_MOBILE_CONTRACT_VERSION is required}"
: "${APGIC_MOBILE_SUPPORTED_CONTRACTS:?APGIC_MOBILE_SUPPORTED_CONTRACTS is required}"
: "${APGIC_MOBILE_FORCED_UPDATE_REASON:?APGIC_MOBILE_FORCED_UPDATE_REASON is required}"
: "${APGIC_IOS_MIN_VERSION:?APGIC_IOS_MIN_VERSION is required}"
: "${APGIC_IOS_RECOMMENDED_VERSION:?APGIC_IOS_RECOMMENDED_VERSION is required}"
: "${APGIC_IOS_MIN_BUILD:?APGIC_IOS_MIN_BUILD is required}"
: "${APGIC_IOS_UPDATE_URL:?APGIC_IOS_UPDATE_URL is required}"
: "${APGIC_ANDROID_MIN_VERSION:?APGIC_ANDROID_MIN_VERSION is required}"
: "${APGIC_ANDROID_RECOMMENDED_VERSION:?APGIC_ANDROID_RECOMMENDED_VERSION is required}"
: "${APGIC_ANDROID_MIN_BUILD:?APGIC_ANDROID_MIN_BUILD is required}"
: "${APGIC_ANDROID_UPDATE_URL:?APGIC_ANDROID_UPDATE_URL is required}"
: "${APGIC_REMOTE_CONFIG_KEY_ID:?APGIC_REMOTE_CONFIG_KEY_ID is required}"
: "${APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64:?APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64 is required}"
: "${APGIC_REMOTE_CONFIG_VERSION:?APGIC_REMOTE_CONFIG_VERSION is required}"
: "${APGIC_REMOTE_CONFIG_POLICY_ID:?APGIC_REMOTE_CONFIG_POLICY_ID is required}"
: "${APGIC_REMOTE_CONFIG_TTL_SECONDS:?APGIC_REMOTE_CONFIG_TTL_SECONDS is required}"

validate_semver() {
  [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
}
validate_positive_integer() {
  [[ "$1" =~ ^[1-9][0-9]*$ ]]
}
validate_https_url() {
  [[ "$1" =~ ^https://[^[:space:]]+$ ]]
}

case "$APGIC_MOBILE_FORCED_UPDATE_REASON" in
  SECURITY_CRITICAL|LEGAL_CRITICAL|INCOMPATIBLE_CRITICAL) ;;
  *)
    echo "invalid APGIC_MOBILE_FORCED_UPDATE_REASON: $APGIC_MOBILE_FORCED_UPDATE_REASON" >&2
    exit 1
    ;;
esac

for value in "$APGIC_IOS_MIN_VERSION" "$APGIC_IOS_RECOMMENDED_VERSION" "$APGIC_ANDROID_MIN_VERSION" "$APGIC_ANDROID_RECOMMENDED_VERSION"; do
  validate_semver "$value" || { echo "invalid mobile semantic version: $value" >&2; exit 1; }
done
validate_positive_integer "$APGIC_IOS_MIN_BUILD" || { echo "invalid APGIC_IOS_MIN_BUILD" >&2; exit 1; }
validate_positive_integer "$APGIC_ANDROID_MIN_BUILD" || { echo "invalid APGIC_ANDROID_MIN_BUILD" >&2; exit 1; }
validate_https_url "$APGIC_IOS_UPDATE_URL" || { echo "invalid APGIC_IOS_UPDATE_URL" >&2; exit 1; }
validate_https_url "$APGIC_ANDROID_UPDATE_URL" || { echo "invalid APGIC_ANDROID_UPDATE_URL" >&2; exit 1; }
validate_positive_integer "$APGIC_REMOTE_CONFIG_VERSION" || { echo "invalid APGIC_REMOTE_CONFIG_VERSION" >&2; exit 1; }
validate_positive_integer "$APGIC_REMOTE_CONFIG_TTL_SECONDS" || { echo "invalid APGIC_REMOTE_CONFIG_TTL_SECONDS" >&2; exit 1; }
if (( APGIC_REMOTE_CONFIG_TTL_SECONDS < 60 || APGIC_REMOTE_CONFIG_TTL_SECONDS > 604800 )); then
  echo "APGIC_REMOTE_CONFIG_TTL_SECONDS must be between 60 and 604800" >&2
  exit 1
fi
python3 - "$APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64" <<'PY'
import base64
import binascii
import sys
try:
    raw = base64.b64decode(sys.argv[1], validate=True)
except (binascii.Error, ValueError):
    raise SystemExit("APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64 is not valid base64")
if len(raw) not in (32, 64):
    raise SystemExit("APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64 must decode to 32-byte Ed25519 seed or 64-byte private key")
PY

case ",$APGIC_MOBILE_SUPPORTED_CONTRACTS," in
  *,"$APGIC_MOBILE_CONTRACT_VERSION",*) ;;
  *)
    echo "current mobile contract is not in APGIC_MOBILE_SUPPORTED_CONTRACTS" >&2
    exit 1
    ;;
esac

finance_worker_enabled="${APGIC_FINANCE_WORKER_ENABLED:-0}"
case "$finance_worker_enabled" in
  0|1) ;;
  *)
    echo "APGIC_FINANCE_WORKER_ENABLED must be 0 or 1" >&2
    exit 1
    ;;
esac

outbox_enabled="${APGIC_OUTBOX_WORKER_ENABLED:-0}"
case "$outbox_enabled" in
  0)
    ;;
  1)
    : "${APGIC_EVENT_GATEWAY_URL:?APGIC_EVENT_GATEWAY_URL is required when APGIC_OUTBOX_WORKER_ENABLED=1}"
    : "${APGIC_EVENT_GATEWAY_PRINCIPAL_ID:?APGIC_EVENT_GATEWAY_PRINCIPAL_ID is required when APGIC_OUTBOX_WORKER_ENABLED=1}"
    : "${APGIC_EVENT_GATEWAY_CREDENTIAL:?APGIC_EVENT_GATEWAY_CREDENTIAL is required when APGIC_OUTBOX_WORKER_ENABLED=1}"
    validate_https_url "$APGIC_EVENT_GATEWAY_URL" || { echo "invalid APGIC_EVENT_GATEWAY_URL" >&2; exit 1; }
    if (( ${#APGIC_EVENT_GATEWAY_CREDENTIAL} < 32 )); then
      echo "APGIC_EVENT_GATEWAY_CREDENTIAL must be at least 32 bytes" >&2
      exit 1
    fi
    ;;
  *)
    echo "APGIC_OUTBOX_WORKER_ENABLED must be 0 or 1" >&2
    exit 1
    ;;
esac

# Finance settlement emits provider-executed instructions through the durable
# outbox. Without its delivery worker a successful deploy would silently strand
# payouts and report a healthy API while no provider can execute them.
if [[ "$finance_worker_enabled" == "1" && "$outbox_enabled" != "1" ]]; then
  echo "APGIC finance worker activation requires APGIC_OUTBOX_WORKER_ENABLED=1" >&2
  exit 1
fi

# Finance is high-risk: never activate the worker while the second-factor
# service would be unavailable. The secret is an independent AES-256 key.
if [[ "$finance_worker_enabled" == "1" ]]; then
  python3 - <<'PY'
import base64
import os
import sys
try:
    key = base64.b64decode(os.getenv("APGIC_MFA_ENCRYPTION_KEY_BASE64", ""), validate=True)
except Exception:
    key = b""
if len(key) != 32 or key == bytes(32):
    sys.exit("APGIC staging deployment refused: missing independent AES-256 MFA key")
PY
fi

CURRENT_SHA="$APGIC_COMMIT_SHA"

git fetch origin main
TARGET_SHA="$(git rev-parse "$TARGET_REF^{commit}")"

if ! git cat-file -e "$CURRENT_SHA^{commit}" 2>/dev/null; then
  echo "deployed commit is not available locally: $CURRENT_SHA" >&2
  exit 1
fi

if ! git merge-base --is-ancestor "$CURRENT_SHA" "$TARGET_SHA"; then
  echo "refusing non-forward deployment: current=$CURRENT_SHA target=$TARGET_SHA" >&2
  exit 1
fi

while IFS= read -r target_key; do
  [[ -z "$target_key" ]] && continue
  if ! grep -q "^${target_key}=" "$ENV_FILE"; then
    echo "target deployment requires missing environment key: $target_key" >&2
    exit 1
  fi
done < <(
  git show "$TARGET_SHA:deploy/staging/staging.env.example" |
    sed -n 's/^\([A-Z0-9_][A-Z0-9_]*\)=.*/\1/p'
)

if [[ "$CURRENT_SHA" == "$TARGET_SHA" ]]; then
  # The environment pin is written before service restarts. A retry after an
  # interrupted restart must not mistake that pin for a verified deployment.
  if [[ "$(git rev-parse HEAD)" != "$TARGET_SHA" || -n "$(git status --porcelain)" ]]; then
    echo "refusing same-target verification: checkout differs from the pinned candidate" >&2
    exit 1
  fi
  APGIC_ENV_FILE="$ENV_FILE" bash "$SCRIPT_DIR/check-staging-runtime.sh"
  echo "APGIC staging already runs target commit $TARGET_SHA (verified)"
  exit 0
fi

mapfile -t migration_changes < <(
  git diff --name-status "$CURRENT_SHA" "$TARGET_SHA" -- 'backend/migrations/[0-9][0-9][0-9][0-9][0-9][0-9]_*.sql'
)

new_migrations=()
for change in "${migration_changes[@]}"; do
  status="${change%%$'\t'*}"
  path="${change#*$'\t'}"
  case "$status" in
    A)
      new_migrations+=("$path")
      ;;
    *)
      echo "refusing deployment: existing migration changed between deployed and target commits: $change" >&2
      exit 1
      ;;
  esac
done

if (("${#new_migrations[@]}" > 0)); then
  mapfile -t new_migrations < <(printf '%s\n' "${new_migrations[@]}" | LC_ALL=C sort)
fi

echo "APGIC staging update"
echo "  current: $CURRENT_SHA"
echo "  target:  $TARGET_SHA"
if (("${#new_migrations[@]}" > 0)); then
  printf '  migrations:\n'
  printf '    %s\n' "${new_migrations[@]}"
else
  echo "  migrations: none"
fi

git reset --hard "$TARGET_SHA"

if [[ "${APGIC_UPDATE_REEXEC:-0}" != "1" ]]; then
  echo "=== Re-exec target updater ==="
  APGIC_UPDATE_REEXEC=1 exec bash "$REPO_ROOT/deploy/staging/update-staging.sh" "$TARGET_SHA"
fi

# Schema 204 can add a specialist receipt that old binaries cannot safely
# interpret. Require the exact compatible predecessor (and its live compiled
# marker) before building or applying any migration. Re-execution above runs
# the target updater, including when a legacy release initiates an upgrade.
report_migration=backend/migrations/000204_booking_participant_technical_report.sql
report_meta=""
if git cat-file -e "$TARGET_SHA:$report_migration" 2>/dev/null; then
  report_meta="$(curl -fsS --max-time 5 http://127.0.0.1:43111/v1/meta)"
fi
bash "$REPO_ROOT/deploy/staging/check-booking-report-bridge.sh" "$REPO_ROOT" "$CURRENT_SHA" "$TARGET_SHA" "$report_meta"

# Runtime artifacts are consumed by DynamicUser services, not by the root
# deploy operator. A restrictive caller umask must not make a successful build
# unexecutable. Isolate the artifact umask from secrets, logs and migrations.
(
  umask 022
  echo "=== Build API, event gateway, outbox worker and finance worker ==="
  cd "$REPO_ROOT/backend"
  install -d -m 0755 bin
  go build -o bin/apgic-api ./cmd/api
  go build -o bin/apgic-event-gateway ./cmd/event-gateway
  go build -o bin/apgic-outbox-worker ./cmd/outbox-worker
  go build -o bin/apgic-finance-worker ./cmd/finance-worker
  go build -o bin/apgic-finance-mfa-admin ./cmd/finance-mfa-admin
  go build -o bin/apgic-specialist-moderator-admin ./cmd/specialist-moderator-admin
  chmod 0755 bin/apgic-api bin/apgic-event-gateway bin/apgic-outbox-worker bin/apgic-finance-worker
  chmod 0700 bin/apgic-finance-mfa-admin
  chmod 0700 bin/apgic-specialist-moderator-admin

  echo "=== Build Web ==="
  cd "$REPO_ROOT/apps/web"
  npm install --ignore-scripts --no-audit --no-fund --package-lock=false
  npm run build

  # Next.js may rewrite the tracked next-env.d.ts during build. Deployment
  # artifacts must never make the canonical checkout diverge from GitHub.
  git restore -- next-env.d.ts

  # The Next build directory is generated and must be readable by the web
  # service, including pre-existing artifacts created under a stricter mask.
  find -P .next -type d -exec chmod 0755 {} +
  find -P .next -type f -exec chmod a+rX {} +
  test -s .next/BUILD_ID
)

cd "$REPO_ROOT"

echo "=== Reconcile staging maintenance units ==="
maintenance_units=(
  apgic-event-gateway-staging.service
  apgic-outbox-worker-staging.service
  apgic-finance-worker-staging.service
  apgic-staging-runtime-watchdog.service
  apgic-staging-backup.service
  apgic-staging-backup.timer
  apgic-staging-restore-verify.service
  apgic-staging-restore-verify.timer
)
units_changed=false
for unit in "${maintenance_units[@]}"; do
  source_unit="$REPO_ROOT/deploy/staging/$unit"
  target_unit="/etc/systemd/system/$unit"
  if [[ ! -f "$target_unit" ]] || ! cmp -s "$source_unit" "$target_unit"; then
    install -m 0644 "$source_unit" "$target_unit"
    units_changed=true
  fi
done
if [[ "$units_changed" == "true" ]]; then
  systemctl daemon-reload
fi
systemctl enable --now apgic-staging-backup.timer apgic-staging-restore-verify.timer
# Stop the prior worker before any schema migration; restart only after readiness.
systemctl stop apgic-finance-worker-staging.service >/dev/null 2>&1 || true

if [[ -n "$(git status --porcelain)" ]]; then
  echo "deployment left the canonical checkout dirty:" >&2
  git status --short >&2
  exit 1
fi

ledger_exists="$(
  psql "$APGIC_DATABASE_URL" -Atqc     "SELECT to_regclass('public.apgic_schema_migrations') IS NOT NULL"
)"
case "$ledger_exists" in
  t|f) ;;
  *)
    echo "could not determine migration ledger state: $ledger_exists" >&2
    exit 1
    ;;
esac

backup_required=false
if [[ "$ledger_exists" != "t" ]] || (("${#new_migrations[@]}" > 0)); then
  backup_required=true
fi

if (("${#new_migrations[@]}" > 0)); then
  for migration in "${new_migrations[@]}"; do
    if grep -Eiq '^[[:space:]]*(BEGIN|COMMIT)[[:space:]]*;' "$REPO_ROOT/$migration"; then
      echo "refusing deployment: managed migration contains transaction control: $migration" >&2
      exit 1
    fi
  done
fi

if [[ "$backup_required" == "true" ]]; then
  if [[ "$ledger_exists" != "t" ]]; then
    echo "=== Backup PostgreSQL before migration ledger bootstrap ==="
  else
    echo "=== Backup PostgreSQL before new migrations ==="
  fi
  systemctl start apgic-staging-backup.service
  backup_result="$(systemctl show -p Result --value apgic-staging-backup.service)"
  if [[ "$backup_result" != "success" ]]; then
    echo "staging backup failed: Result=$backup_result" >&2
    exit 1
  fi
fi

echo "=== Reconcile migration ledger ==="
APGIC_REPO_ROOT="$REPO_ROOT" \
APGIC_DATABASE_URL="$APGIC_DATABASE_URL" \
bash "$REPO_ROOT/deploy/staging/apply-staging-migrations.sh" \
  "$CURRENT_SHA" "$TARGET_SHA" "${new_migrations[@]}"

echo "=== Pin deployed SHA ==="
if grep -q '^APGIC_COMMIT_SHA=' "$ENV_FILE"; then
  sed -i "s/^APGIC_COMMIT_SHA=.*/APGIC_COMMIT_SHA=$TARGET_SHA/" "$ENV_FILE"
else
  printf '\nAPGIC_COMMIT_SHA=%s\n' "$TARGET_SHA" >> "$ENV_FILE"
fi

set -a
source "$ENV_FILE"
set +a

echo "=== Restart runtime ==="
systemctl restart apgic-api-staging.service
systemctl restart apgic-web-staging.service

case "$outbox_enabled" in
  0)
    systemctl disable --now apgic-outbox-worker-staging.service >/dev/null 2>&1 || true
    echo "APGIC outbox worker: disabled (EVENT-001 remains without staging delivery evidence)"
    ;;
  1)
    systemctl enable apgic-outbox-worker-staging.service >/dev/null
    systemctl restart apgic-outbox-worker-staging.service
    ;;
esac


wait_for_http() {
  local name="$1"
  local url="$2"
  local attempts="${3:-30}"
  local delay="${4:-1}"

  for ((attempt = 1; attempt <= attempts; attempt++)); do
    if curl -fsS --max-time 2 "$url" >/dev/null; then
      printf '%s ready after %d attempt(s): %s\n' "$name" "$attempt" "$url"
      return 0
    fi
    sleep "$delay"
  done

  printf '%s did not become ready after %d attempts: %s\n' "$name" "$attempts" "$url" >&2
  return 1
}

echo "=== Wait for runtime readiness ==="
if ! wait_for_http "API" "http://127.0.0.1:43111/readyz" 30 1; then
  systemctl --no-pager --full status apgic-api-staging.service >&2 || true
  journalctl -u apgic-api-staging.service -n 80 --no-pager >&2 || true
  exit 1
fi

if ! wait_for_http "Web" "http://127.0.0.1:43112/" 30 1; then
  systemctl --no-pager --full status apgic-web-staging.service >&2 || true
  journalctl -u apgic-web-staging.service -n 80 --no-pager >&2 || true
  exit 1
fi

case "$finance_worker_enabled" in
  0)
    systemctl disable --now apgic-finance-worker-staging.service >/dev/null 2>&1 || true
    echo "APGIC finance worker: disabled (R4 settlement/reconciliation staging evidence not claimed)"
    ;;
  1)
    systemctl enable apgic-finance-worker-staging.service >/dev/null
    systemctl restart apgic-finance-worker-staging.service
    if ! systemctl is-active --quiet apgic-finance-worker-staging.service; then
      systemctl --no-pager --full status apgic-finance-worker-staging.service >&2 || true
      journalctl -u apgic-finance-worker-staging.service -n 80 --no-pager >&2 || true
      exit 1
    fi
    ;;
esac

# Reconcile the versioned local-only HTTPS gateway whenever receiver credentials exist.
# Secrets stay exclusively in /etc/apgic/staging.env; do not start finance.
if [[ -n "${APGIC_EVENT_GATEWAY_PRINCIPAL_ID:-}" && -n "${APGIC_EVENT_GATEWAY_CREDENTIAL:-}" ]]; then
  echo "=== Reconcile managed gateway ingress ==="
  systemctl enable apgic-event-gateway-staging.service >/dev/null
  # A rebuilt binary does not replace an already-running gateway process.
  # Restart it before probing the managed HTTPS receiver, otherwise a
  # deploy can falsely pass while the old booking-only handler rejects
  # canonical Academy events with HTTP 422.
  systemctl restart apgic-event-gateway-staging.service
  if ! systemctl is-active --quiet apgic-event-gateway-staging.service; then
    systemctl --no-pager --full status apgic-event-gateway-staging.service >&2 || true
    exit 1
  fi
  bash "$REPO_ROOT/deploy/staging/install-event-gateway-nginx.sh"
else
  echo "APGIC gateway ingress: deferred until receiver credentials configured"
fi

echo "=== Verify runtime ==="
bash "$REPO_ROOT/deploy/staging/check-staging-runtime.sh"

actual_meta="$(curl -fsS --max-time 5 http://127.0.0.1:43111/v1/meta)"
python3 - "$TARGET_SHA" "$actual_meta" <<'PY'
import json
import sys

expected = sys.argv[1]
payload = json.loads(sys.argv[2])
actual = payload.get("commit_sha")
if actual != expected:
    raise SystemExit(f"runtime SHA mismatch: expected={expected} actual={actual}")
print(f"APGIC staging update: PASS sha={actual}")
PY
