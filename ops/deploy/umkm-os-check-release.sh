#!/usr/bin/env bash
set -Eeuo pipefail

REPOSITORY="ramadhancrs123/umkm-admin"
API_URL="https://api.github.com/repos/$REPOSITORY/releases/latest"
APP_ROOT="/opt/umkm-os"
INCOMING_DIR="$APP_ROOT/incoming"
DEPLOY_SCRIPT="/usr/local/sbin/umkm-os-deploy"
ENABLE_MARKER="/etc/umkm-os/DEPLOY_ENABLED"
ENV_FILE="/etc/umkm-os/backend.env"
HEALTH_URL="http://127.0.0.1:8080/health"
LOCK_FILE="$INCOMING_DIR/.release-check.lock"

# Production remains inert until the owner explicitly enables it on the VPS.
[[ -f "$ENABLE_MARKER" && -f "$ENV_FILE" ]] || exit 0
[[ -x "$DEPLOY_SCRIPT" ]] || exit 1

exec 9>"$LOCK_FILE"
flock -n 9 || exit 0

RESPONSE="$(mktemp "$INCOMING_DIR/.latest-release.XXXXXX")"
ARCHIVE_TMP=""
cleanup() {
  rm -f -- "$RESPONSE"
  [[ -z "$ARCHIVE_TMP" ]] || rm -f -- "$ARCHIVE_TMP"
}
trap cleanup EXIT

curl --fail --silent --show-error --location \
  --retry 3 --retry-delay 3 --connect-timeout 10 --max-time 30 \
  -H "Accept: application/vnd.github+json" \
  -H "X-GitHub-Api-Version: 2022-11-28" \
  "$API_URL" -o "$RESPONSE"

META="$(python3 - "$RESPONSE" <<'PY'
import json
import re
import sys

with open(sys.argv[1], "r", encoding="utf-8") as source:
    release = json.load(source)

tag = release.get("tag_name", "")
match = re.fullmatch(r"umkm-os-([0-9a-f]{40})", tag)
if not match or release.get("draft") or release.get("prerelease"):
    print("Latest public release is not a production UMKM-OS backend release.", file=sys.stderr)
    sys.exit(2)

asset = next(
    (item for item in release.get("assets", [])
     if item.get("name") == "umkm-os-release.tar.gz"),
    None,
)
if not asset:
    print("The latest UMKM-OS release has no backend artifact.", file=sys.stderr)
    sys.exit(3)

url = asset.get("browser_download_url", "")
prefix = "https://github.com/ramadhancrs123/umkm-admin/releases/download/"
if not url.startswith(prefix):
    print("Unexpected release asset download URL.", file=sys.stderr)
    sys.exit(4)

digest = asset.get("digest") or "-"
if digest != "-" and not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
    print("Unexpected release asset digest format.", file=sys.stderr)
    sys.exit(5)

print(match.group(1), url, digest)
PY
)"

read -r SHA ASSET_URL ASSET_DIGEST <<< "$META"
[[ "$SHA" =~ ^[0-9a-f]{40}$ ]] || exit 6

ACTIVE_SHA=""
if [[ -s "$APP_ROOT/current/build-info.json" ]]; then
  ACTIVE_SHA="$(python3 - "$APP_ROOT/current/build-info.json" <<'PY'
import json
import sys
try:
    with open(sys.argv[1], "r", encoding="utf-8") as source:
        info = json.load(source)
    value = info.get("commit", "")
    print(value if isinstance(value, str) else "")
except (OSError, ValueError):
    print("")
PY
)"
fi

wait_for_health() {
  for attempt in $(seq 1 30); do
    if curl --silent --show-error --fail --max-time 2 "$HEALTH_URL" >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  return 1
}

if [[ "$ACTIVE_SHA" == "$SHA" ]]; then
  if ! wait_for_health; then
    sudo -n /usr/bin/systemctl restart umkm-os-backend.service
    wait_for_health || exit 7
  fi
  sudo -n /usr/bin/systemctl enable umkm-os-backend.service
  exit 0
fi

ARCHIVE="$INCOMING_DIR/umkm-os-$SHA.tar.gz"
ARCHIVE_TMP="$INCOMING_DIR/.umkm-os-$SHA.tar.gz.part"
rm -f -- "$ARCHIVE_TMP"
curl --fail --silent --show-error --location \
  --retry 3 --retry-delay 3 --connect-timeout 10 --max-time 180 \
  --proto '=https' --tlsv1.2 \
  "$ASSET_URL" -o "$ARCHIVE_TMP"

if [[ "$ASSET_DIGEST" != "-" ]]; then
  EXPECTED="${ASSET_DIGEST#sha256:}"
  ACTUAL="$(sha256sum "$ARCHIVE_TMP" | cut -d' ' -f1)"
  [[ "$ACTUAL" == "$EXPECTED" ]] || {
    printf 'Release asset digest mismatch.\n' >&2
    exit 8
  }
fi

mv -f -- "$ARCHIVE_TMP" "$ARCHIVE"
ARCHIVE_TMP=""
"$DEPLOY_SCRIPT" "$SHA"
