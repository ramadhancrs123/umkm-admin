#!/usr/bin/env bash
set -Eeuo pipefail

REPOSITORY="ramadhancrs123/umkm-admin"
API_URL="https://api.github.com/repos/$REPOSITORY/releases/latest"
APP_ROOT="/opt/umkm-os"
INCOMING_DIR="$APP_ROOT/incoming"
DEPLOY_SCRIPT="/usr/local/sbin/umkm-os-deploy"
ENABLE_MARKER="/etc/umkm-os/DEPLOY_ENABLED"
ENV_FILE="/etc/umkm-os/backend.env"
LOCK_FILE="$INCOMING_DIR/.release-check.lock"

# Keep this poller inert until both explicit production gates are installed.
[[ -f "$ENABLE_MARKER" && -f "$ENV_FILE" ]] || exit 0
[[ -x "$DEPLOY_SCRIPT" && -d "$INCOMING_DIR" && -w "$INCOMING_DIR" ]] || exit 1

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
match = re.fullmatch(r"umkm-os-([0-9a-f]{40})", release.get("tag_name", ""))
if not match or release.get("draft") or release.get("prerelease"):
    raise SystemExit("Latest public release is not a production UMKM-OS backend release")
asset = next((item for item in release.get("assets", [])
              if item.get("name") == "umkm-os-release.tar.gz"), None)
if not asset:
    raise SystemExit("Release asset umkm-os-release.tar.gz is missing")
url = asset.get("browser_download_url", "")
prefix = "https://github.com/ramadhancrs123/umkm-admin/releases/download/"
if not url.startswith(prefix):
    raise SystemExit("Unexpected release asset download URL")
digest = asset.get("digest", "")
if not re.fullmatch(r"sha256:[0-9a-f]{64}", digest):
    raise SystemExit("GitHub release asset has no trusted SHA256 digest; refusing deployment")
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
        value = json.load(source).get("commit", "")
    print(value if isinstance(value, str) else "")
except (OSError, ValueError):
    print("")
PY
)"
fi

if [[ "$ACTIVE_SHA" == "$SHA" ]]; then
  sudo -n "$DEPLOY_SCRIPT" "$SHA" "$ASSET_DIGEST"
  exit 0
fi

ARCHIVE="$INCOMING_DIR/umkm-os-$SHA.tar.gz"
ARCHIVE_TMP="$INCOMING_DIR/.umkm-os-$SHA.tar.gz.part"
rm -f -- "$ARCHIVE_TMP"
curl --fail --silent --show-error --location \
  --retry 3 --retry-delay 3 --connect-timeout 10 --max-time 900 \
  --proto '=https' --tlsv1.2 \
  "$ASSET_URL" -o "$ARCHIVE_TMP"
mv -f -- "$ARCHIVE_TMP" "$ARCHIVE"
ARCHIVE_TMP=""
sudo -n "$DEPLOY_SCRIPT" "$SHA" "$ASSET_DIGEST"
