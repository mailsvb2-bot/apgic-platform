#!/usr/bin/env python3
from pathlib import Path

SCRIPT = Path("deploy/staging/update-staging.sh")

def require(text: str, needle: str) -> None:
    if needle not in text:
        raise SystemExit(f"staging updater contract missing: {needle}")

def ordered(text: str, first: str, second: str) -> None:
    if text.find(first) == -1 or text.find(second) == -1 or text.find(first) >= text.find(second):
        raise SystemExit(f"staging updater ordering invalid: {first!r} must precede {second!r}")

def main() -> None:
    text = SCRIPT.read_text(encoding="utf-8")

    for needle in (
        'APGIC_COMMIT_SHA',
        'APGIC_DEPLOY_LOCK_FILE',
        'APGIC_MOBILE_POLICY_VERSION',
        'APGIC_MOBILE_CONTRACT_VERSION',
        'APGIC_MOBILE_SUPPORTED_CONTRACTS',
        'APGIC_MOBILE_FORCED_UPDATE_REASON',
        'APGIC_IOS_MIN_BUILD',
        'APGIC_ANDROID_MIN_BUILD',
        'APGIC_REMOTE_CONFIG_KEY_ID',
        'APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64',
        'APGIC_REMOTE_CONFIG_VERSION',
        'APGIC_REMOTE_CONFIG_POLICY_ID',
        'APGIC_REMOTE_CONFIG_TTL_SECONDS',
        'target deployment requires missing environment key',
        'git show "$TARGET_SHA:deploy/staging/staging.env.example"',
        '=== Re-exec target updater ===',
        'APGIC_UPDATE_REEXEC=1 exec bash "$REPO_ROOT/deploy/staging/update-staging.sh" "$TARGET_SHA"',
        'validate_semver()',
        'validate_positive_integer()',
        'validate_https_url()',
        'current mobile contract is not in APGIC_MOBILE_SUPPORTED_CONTRACTS',
        'flock -n 9',
        'another APGIC staging deployment is already running',
        'git merge-base --is-ancestor',
        'git diff --name-status',
        "backend/migrations/[0-9][0-9][0-9][0-9][0-9][0-9]_*.sql",
        'case "$status" in',
        'A)',
        'refusing deployment: existing migration changed',
        "SELECT to_regclass('public.apgic_schema_migrations') IS NOT NULL",
        'backup_required=false',
        '[[ "$ledger_exists" != "t" ]] || (("${#new_migrations[@]}" > 0))',
        '=== Backup PostgreSQL before migration ledger bootstrap ===',
        '=== Backup PostgreSQL before new migrations ===',
        'systemctl start apgic-staging-backup.service',
        'refusing deployment: managed migration contains transaction control',
        'deploy/staging/apply-staging-migrations.sh',
        '=== Reconcile migration ledger ===',
        'umask 022',
        'install -d -m 0755 bin',
        'chmod 0755 bin/apgic-api bin/apgic-event-gateway bin/apgic-outbox-worker bin/apgic-finance-worker',
        'chmod 0700 bin/apgic-finance-mfa-admin',
        'chmod 0700 bin/apgic-specialist-moderator-admin',
        'find -P .next -type d -exec chmod 0755 {} +',
        'find -P .next -type f -exec chmod a+rX {} +',
        'go build -o bin/apgic-api ./cmd/api',
        'go build -o bin/apgic-outbox-worker ./cmd/outbox-worker',
        'go build -o bin/apgic-finance-worker ./cmd/finance-worker',
        'npm run build',
        '=== Reconcile staging maintenance units ===',
        'apgic-outbox-worker-staging.service',
        'apgic-finance-worker-staging.service',
        'apgic-staging-runtime-watchdog.service',
        'apgic-staging-backup.service',
        'apgic-staging-backup.timer',
        'apgic-staging-restore-verify.service',
        'apgic-staging-restore-verify.timer',
        'install -m 0644 "$source_unit" "$target_unit"',
        'systemctl daemon-reload',
        'systemctl enable --now apgic-staging-backup.timer apgic-staging-restore-verify.timer',
        'systemctl restart apgic-api-staging.service',
        'systemctl restart apgic-web-staging.service',
        'APGIC_FINANCE_WORKER_ENABLED',
        'finance_worker_enabled="${APGIC_FINANCE_WORKER_ENABLED:-0}"',
        'APGIC_FINANCE_WORKER_ENABLED must be 0 or 1',
        'APGIC_OUTBOX_WORKER_ENABLED',
        'APGIC_EVENT_GATEWAY_URL',
        'APGIC_EVENT_GATEWAY_PRINCIPAL_ID',
        'APGIC_EVENT_GATEWAY_CREDENTIAL',
        'systemctl restart apgic-outbox-worker-staging.service',
        'systemctl restart apgic-finance-worker-staging.service',
        'systemctl disable --now apgic-finance-worker-staging.service',
        'systemctl stop apgic-finance-worker-staging.service',
        'systemctl is-active --quiet apgic-finance-worker-staging.service',
        'systemctl disable --now apgic-outbox-worker-staging.service',
        'wait_for_http()',
        'wait_for_http "API" "http://127.0.0.1:43111/readyz" 30 1',
        'wait_for_http "Web" "http://127.0.0.1:43112/" 30 1',
        'journalctl -u apgic-api-staging.service -n 80 --no-pager',
        'journalctl -u apgic-web-staging.service -n 80 --no-pager',
        'bash "$REPO_ROOT/deploy/staging/check-staging-runtime.sh"',
        'runtime SHA mismatch',
    ):
        require(text, needle)

    ordered(text, 'umask 022', 'go build -o bin/apgic-api ./cmd/api')
    ordered(text, 'chmod 0755 bin/apgic-api bin/apgic-event-gateway bin/apgic-outbox-worker bin/apgic-finance-worker', 'systemctl restart apgic-api-staging.service')
    ordered(text, 'find -P .next -type f -exec chmod a+rX {} +', 'systemctl restart apgic-web-staging.service')
    ordered(text, 'flock -n 9', 'APGIC_MOBILE_POLICY_VERSION is required')
    ordered(text, 'APGIC_MOBILE_POLICY_VERSION is required', 'APGIC_OUTBOX_WORKER_ENABLED')
    ordered(text, 'APGIC_OUTBOX_WORKER_ENABLED', 'git fetch origin main')
    ordered(text, 'git fetch origin main', 'git merge-base --is-ancestor')
    ordered(text, 'git merge-base --is-ancestor', 'target deployment requires missing environment key')
    ordered(text, 'target deployment requires missing environment key', 'git reset --hard "$TARGET_SHA"')
    ordered(text, 'git reset --hard "$TARGET_SHA"', '=== Re-exec target updater ===')
    ordered(text, '=== Re-exec target updater ===', 'go build -o bin/apgic-api ./cmd/api')
    ordered(text, 'go build -o bin/apgic-api ./cmd/api', 'go build -o bin/apgic-outbox-worker ./cmd/outbox-worker')
    ordered(text, 'go build -o bin/apgic-outbox-worker ./cmd/outbox-worker', 'go build -o bin/apgic-finance-worker ./cmd/finance-worker')
    ordered(text, 'go build -o bin/apgic-finance-worker ./cmd/finance-worker', "SELECT to_regclass('public.apgic_schema_migrations') IS NOT NULL")
    ordered(text, 'npm run build', '=== Reconcile staging maintenance units ===')
    ordered(text, '=== Reconcile staging maintenance units ===', "SELECT to_regclass('public.apgic_schema_migrations') IS NOT NULL")
    ordered(text, "SELECT to_regclass('public.apgic_schema_migrations') IS NOT NULL", 'systemctl start apgic-staging-backup.service')
    ordered(text, 'systemctl start apgic-staging-backup.service', '=== Reconcile migration ledger ===')
    ordered(text, '=== Reconcile migration ledger ===', 'APGIC_COMMIT_SHA=$TARGET_SHA')
    ordered(text, 'APGIC_COMMIT_SHA=$TARGET_SHA', 'systemctl restart apgic-api-staging.service')
    ordered(text, 'systemctl stop apgic-finance-worker-staging.service', '=== Reconcile migration ledger ===')
    ordered(text, 'wait_for_http "Web" "http://127.0.0.1:43112/" 30 1', 'systemctl restart apgic-finance-worker-staging.service')
    ordered(text, 'systemctl restart apgic-finance-worker-staging.service', 'bash "$REPO_ROOT/deploy/staging/check-staging-runtime.sh"')
    ordered(text, 'wait_for_http "API" "http://127.0.0.1:43111/readyz" 30 1', 'wait_for_http "Web" "http://127.0.0.1:43112/" 30 1')
    ordered(text, 'wait_for_http "Web" "http://127.0.0.1:43112/" 30 1', 'bash "$REPO_ROOT/deploy/staging/check-staging-runtime.sh"')

    print("staging update guard: PASS")

if __name__ == "__main__":
    main()
