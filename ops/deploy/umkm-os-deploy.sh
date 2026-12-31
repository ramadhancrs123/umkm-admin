#!/usr/bin/env bash
set -Eeuo pipefail
umask 027

APP_ROOT="/opt/umkm-os"
INCOMING_DIR="$APP_ROOT/incoming"
RELEASES_DIR="$APP_ROOT/releases"
CURRENT_LINK="$APP_ROOT/current"
RELEASE_ENV="/etc/umkm-os/release.env"
BACKEND_ENV="/etc/umkm-os/backend.env"
HEALTH_URL="http://127.0.0.1:8080/health"
SYSTEMD_UNIT="umkm-os-backend.service"
NETWORK_NAME="umkm-os-backend-net"
IMAGE_REPOSITORY="umkm-os-backend"

fail() { printf 'DEPLOY ERROR: %s\n' "$*" >&2; exit 1; }

[[ "$EUID" -eq 0 ]] || fail "must run as root through the restricted sudo rule"
if [[ "${1:-}" == "--repair" ]]; then
  [[ "$#" -eq 2 ]] || fail "repair mode expects exactly one commit SHA"
  SHA="$2"
  [[ "$SHA" =~ ^[0-9a-f]{40}$ ]] || fail "repair commit SHA must be 40 lowercase hex characters"
  [[ -L "$CURRENT_LINK" && -s "$CURRENT_LINK/build-info.json" ]] || fail "active release metadata is missing"
  ACTIVE_SHA="$(python3 - "$CURRENT_LINK/build-info.json" <<'PY'
import json
import sys
with open(sys.argv[1], "r", encoding="utf-8") as source:
    info = json.load(source)
print(info.get("commit", ""))
PY
)"
  [[ "$ACTIVE_SHA" == "$SHA" ]] || fail "repair SHA does not match the active release"
  if ! docker network inspect "$NETWORK_NAME" >/dev/null 2>&1; then
    docker network create --driver bridge "$NETWORK_NAME" >/dev/null
  fi
  healthy=false
  for attempt in $(seq 1 45); do
    if curl --silent --show-error --fail --max-time 3 "$HEALTH_URL" >/dev/null 2>&1; then
      healthy=true
      break
    fi
    sleep 2
  done
  if [[ "$healthy" != true ]]; then
    systemctl restart "$SYSTEMD_UNIT" || fail "backend restart failed in repair mode"
    healthy=false
    for attempt in $(seq 1 45); do
      if curl --silent --show-error --fail --max-time 3 "$HEALTH_URL" >/dev/null 2>&1; then
        healthy=true
        break
      fi
      sleep 2
    done
  fi
  [[ "$healthy" == true ]] || fail "active Docker release remains unhealthy after repair"
  systemctl enable "$SYSTEMD_UNIT"
  printf 'REPAIR OK: %s\n' "$SHA"
  exit 0
fi

[[ "$#" -eq 2 ]] || fail "expected commit SHA and GitHub asset digest"
SHA="$1"
ASSET_DIGEST="$2"
[[ "$SHA" =~ ^[0-9a-f]{40}$ ]] || fail "commit SHA must be 40 lowercase hex characters"
[[ "$ASSET_DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] || fail "a valid GitHub SHA256 asset digest is required"
[[ -f "$BACKEND_ENV" && ! -L "$BACKEND_ENV" ]] || fail "backend environment file is missing"
ENV_META="$(stat -c '%u:%a' "$BACKEND_ENV")"
[[ "$ENV_META" == "0:600" ]] || fail "backend.env must be root-owned with mode 0600"
[[ -d "$INCOMING_DIR" && -d "$RELEASES_DIR" ]] || fail "deployment directories are missing"

ARCHIVE="$INCOMING_DIR/umkm-os-$SHA.tar.gz"
[[ -f "$ARCHIVE" && ! -L "$ARCHIVE" ]] || fail "release archive is missing or not a regular file"

TMP_DIR="$(mktemp -d "$RELEASES_DIR/.incoming-$SHA.XXXXXX")"
cleanup_tmp() { [[ -z "${TMP_DIR:-}" ]] || rm -rf -- "$TMP_DIR"; }
trap cleanup_tmp EXIT

# Copy from the untrusted writable incoming directory into a root-owned
# private directory, without following symlinks; then verify GitHub's digest.
python3 - "$ARCHIVE" "$TMP_DIR/release.tar.gz" <<'PY'
import os
import shutil
import stat
import sys

src, dst = sys.argv[1:]
fd = os.open(src, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
try:
    if not stat.S_ISREG(os.fstat(fd).st_mode):
        raise SystemExit("release source is not a regular file")
    with os.fdopen(fd, "rb", closefd=False) as source, open(dst, "xb") as target:
        shutil.copyfileobj(source, target, length=1024 * 1024)
finally:
    os.close(fd)
PY
ACTUAL_DIGEST="$(sha256sum "$TMP_DIR/release.tar.gz" | cut -d' ' -f1)"
EXPECTED_DIGEST="${ASSET_DIGEST#sha256:}"
[[ "$ACTUAL_DIGEST" == "$EXPECTED_DIGEST" ]] || fail "GitHub release asset digest mismatch"

tar -tzf "$TMP_DIR/release.tar.gz" > "$TMP_DIR/archive.list" || fail "release archive is invalid"
EXPECTED_ENTRIES=$'SHA256SUMS\nbuild-info.json\ncompose.production.yml\nimage-reference.txt\numkm-os-backend-image.tar'
ACTUAL_ENTRIES="$(LC_ALL=C sort "$TMP_DIR/archive.list")"
[[ "$ACTUAL_ENTRIES" == "$EXPECTED_ENTRIES" ]] || fail "release archive contains unexpected, missing, or duplicate entries"

tar -xzf "$TMP_DIR/release.tar.gz" --no-same-owner --no-same-permissions -C "$TMP_DIR"
for file in SHA256SUMS build-info.json compose.production.yml image-reference.txt umkm-os-backend-image.tar; do
  [[ -f "$TMP_DIR/$file" && ! -L "$TMP_DIR/$file" && -s "$TMP_DIR/$file" ]] || fail "release file is missing, empty, or not regular: $file"
done
(
  cd "$TMP_DIR"
  sha256sum --strict -c SHA256SUMS
)

python3 - "$TMP_DIR/build-info.json" "$TMP_DIR/image-reference.txt" "$TMP_DIR/compose.production.yml" "$SHA" <<'PY'
import hashlib
import json
import pathlib
import sys

metadata_path, reference_path, compose_path, expected_sha = sys.argv[1:]
with open(metadata_path, "r", encoding="utf-8") as source:
    metadata = json.load(source)
reference = pathlib.Path(reference_path).read_text(encoding="utf-8").strip()
expected_image = f"umkm-os-backend:{expected_sha}"
compose_hash = hashlib.sha256(pathlib.Path(compose_path).read_bytes()).hexdigest()
if metadata.get("commit") != expected_sha:
    raise SystemExit("build metadata commit does not match release tag")
if metadata.get("target") != "linux/amd64":
    raise SystemExit("release image is not linux/amd64")
if metadata.get("image") != expected_image or reference != expected_image:
    raise SystemExit("image reference does not match release SHA")
if metadata.get("image_user") != "10001:10001":
    raise SystemExit("image runtime user metadata is invalid")
if metadata.get("compose_sha256") != compose_hash:
    raise SystemExit("Compose file checksum does not match build metadata")
PY

IMAGE="$IMAGE_REPOSITORY:$SHA"
docker load --input "$TMP_DIR/umkm-os-backend-image.tar"
INSPECT="$(docker image inspect "$IMAGE" --format '{{.Os}}|{{.Architecture}}|{{.Config.User}}|{{index .Config.Labels "org.opencontainers.image.revision"}}' 2>/dev/null)" \
  || fail "loaded image tag is missing"
[[ "$INSPECT" == "linux|amd64|10001:10001|$SHA" ]] || fail "loaded image metadata does not match expected platform, UID, or commit"

TMP_ENV="$(mktemp /etc/umkm-os/.release-env.XXXXXX)"
printf 'UMKM_OS_IMAGE_TAG=%s\n' "$SHA" > "$TMP_ENV"
chmod 0644 "$TMP_ENV"
chown root:root "$TMP_ENV"
UMKM_OS_BACKEND_ENV_FILE="$BACKEND_ENV" \
  docker compose --project-name umkm-os --env-file "$TMP_ENV" \
    -f "$TMP_DIR/compose.production.yml" config --quiet \
  || fail "Docker Compose configuration validation failed"
rm -f -- "$TMP_ENV"

if ! docker network inspect "$NETWORK_NAME" >/dev/null 2>&1; then
  docker network create --driver bridge "$NETWORK_NAME" >/dev/null
fi

RELEASE_DIR="$RELEASES_DIR/$SHA"
if [[ -e "$RELEASE_DIR" ]]; then
  ACTIVE_TARGET="$(readlink -f "$CURRENT_LINK" 2>/dev/null || true)"
  [[ "$ACTIVE_TARGET" != "$RELEASE_DIR" ]] || fail "release is already active"
  rm -rf -- "$RELEASE_DIR"
fi

rm -f -- "$TMP_DIR/archive.list" "$TMP_DIR/release.tar.gz" "$TMP_DIR/umkm-os-backend-image.tar"
chown -R root:umkm-os "$TMP_DIR"
chmod 0750 "$TMP_DIR"
chmod 0440 "$TMP_DIR/SHA256SUMS" "$TMP_DIR/build-info.json" \
  "$TMP_DIR/compose.production.yml" "$TMP_DIR/image-reference.txt"
mv "$TMP_DIR" "$RELEASE_DIR"
TMP_DIR=""
trap - EXIT

OLD_TARGET=""
OLD_SHA=""
if [[ -L "$CURRENT_LINK" ]]; then
  OLD_TARGET="$(readlink -f "$CURRENT_LINK")"
  [[ "$OLD_TARGET" == "$RELEASES_DIR/"* && -d "$OLD_TARGET" ]] || fail "current symlink points outside releases"
  if [[ -s "$OLD_TARGET/build-info.json" ]]; then
    OLD_SHA="$(python3 - "$OLD_TARGET/build-info.json" <<'PY'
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
fi

write_release_env() {
  local sha="$1"
  local temporary
  temporary="$(mktemp /etc/umkm-os/.release-env.XXXXXX)"
  printf 'UMKM_OS_IMAGE_TAG=%s\n' "$sha" > "$temporary"
  chmod 0644 "$temporary"
  chown root:root "$temporary"
  mv -f "$temporary" "$RELEASE_ENV"
}
switch_current() {
  local target="$1"
  local temporary="$APP_ROOT/.current-$SHA-$$"
  ln -s "$target" "$temporary"
  mv -Tf "$temporary" "$CURRENT_LINK"
}
wait_for_health() {
  for attempt in $(seq 1 45); do
    if curl --silent --show-error --fail --max-time 3 "$HEALTH_URL" >/dev/null 2>&1; then return 0; fi
    sleep 2
  done
  return 1
}
rollback() {
  printf 'New Docker release did not become healthy; rolling back.\n' >&2
  if [[ -n "$OLD_SHA" && -n "$OLD_TARGET" && -d "$OLD_TARGET" ]]; then
    write_release_env "$OLD_SHA"
    switch_current "$OLD_TARGET"
    systemctl restart "$SYSTEMD_UNIT" || true
    wait_for_health || fail "previous Docker release restored but is not healthy"
  else
    systemctl stop "$SYSTEMD_UNIT" || true
    rm -f -- "$CURRENT_LINK" "$RELEASE_ENV"
  fi
}

write_release_env "$SHA"
switch_current "$RELEASE_DIR"
if ! systemctl restart "$SYSTEMD_UNIT"; then
  rollback
  fail "Docker Compose service failed to start"
fi
if ! wait_for_health; then
  rollback
  fail "API health check failed after Docker Compose startup"
fi
if ! systemctl enable "$SYSTEMD_UNIT"; then
  rollback
  fail "could not enable Docker Compose backend at boot"
fi

rm -f -- "$ARCHIVE"
while IFS= read -r old_release; do
  [[ -n "$old_release" && "$old_release" != "$RELEASE_DIR" ]] || continue
  old_sha="$(basename "$old_release")"
  rm -rf -- "$old_release"
  docker image rm "$IMAGE_REPOSITORY:$old_sha" >/dev/null 2>&1 || true
done < <(
  find "$RELEASES_DIR" -mindepth 1 -maxdepth 1 -type d ! -name '.incoming-*' \
    -printf '%T@ %p\n' | sort -nr | tail -n +6 | cut -d' ' -f2-
)

printf 'DEPLOY OK: %s\n' "$SHA"
printf 'IMAGE: %s\n' "$IMAGE"
printf 'HEALTH: %s\n' "$HEALTH_URL"
printf 'ACTIVE: %s\n' "$RELEASE_DIR"
