#!/usr/bin/env bash
# Called only by the canonical staging updater. A declaration in the env,
# release note or marker file cannot authorize this schema transition.
set -euo pipefail

repo="${1:?repository is required}"
current="${2:?current immutable commit is required}"
target="${3:?target immutable commit is required}"
meta="${4:-}"
migration=backend/migrations/000204_booking_participant_technical_report.sql
owner=backend/internal/runtimepostgres/booking_service_reports.go
# Exact verified pre-204 bridge owner blob. Merge commits can differ; the
# compatibility implementation cannot. The live binary also has to advertise
# its compiled capability and the same current deployment SHA.
bridge_owner_blob=d49ebbc184104ff605b3c11b31333c08bf4e0895

if ! git -C "$repo" cat-file -e "$target:$migration" 2>/dev/null; then
  if git -C "$repo" cat-file -e "$current:$migration" 2>/dev/null; then
    echo "refusing to remove participant report schema; use verified compatible bridge binary under the existing recovery procedure" >&2
    exit 1
  fi
  exit 0
fi

if ! git -C "$repo" cat-file -e "$current:$migration" 2>/dev/null; then
  actual_owner="$(git -C "$repo" rev-parse "$current:$owner")"
  if [[ "$actual_owner" != "$bridge_owner_blob" ]]; then
    echo "refusing migration 204: first deploy the verified participant report bridge predecessor" >&2
    exit 1
  fi
fi

python3 - "$current" "$meta" <<'PY'
import json
import sys
try:
    value = json.loads(sys.argv[2])
except (ValueError, TypeError):
    raise SystemExit("refusing participant report transition: current runtime metadata unavailable")
if not isinstance(value, dict) or value.get("service") != "apgic-api" or value.get("commit_sha") != sys.argv[1] or value.get("booking_report_compatibility") != "participant-receipts-v1":
    raise SystemExit("refusing participant report transition: exact current runtime bridge capability not confirmed")
PY

echo "APGIC participant report bridge predecessor: PASS current=$current target=$target"
