#!/usr/bin/env bash
set -Eeuo pipefail

APP_ROOT="/opt/umkm-os"
INCOMING_DIR="$APP_ROOT/incoming"
RELEASES_DIR="$APP_ROOT/releases"
CURRENT_LINK="$APP_ROOT/current"
HEALTH_URL="http://127.0.0.1:8080/health"
SYSTEMD_UNIT="umkm-os-backend.service"

fail() {
  printf 'DEPLOY ERROR: %s\n' "$*" >&2
  exit 1
}

SHA="${1:-}"
[[ "$SHA" =~ ^[0-9a-f]{40}$ ]] || fail "commit SHA must be 40 lowercase hex characters"

ARCHIVE="$INCOMING_DIR/umkm-os-$SHA.tar.gz"
RELEASE_DIR="$RELEASES_DIR/$SHA"
[[ -s "$ARCHIVE" ]] || fail "artifact not found: $ARCHIVE"
if [[ -e "$RELEASE_DIR" ]]; then
  ACTIVE_TARGET="$(readlink -f "$CURRENT_LINK" 2>/dev/null || true)"
  [[ "$ACTIVE_TARGET" != "$RELEASE_DIR" ]] || fail "release is already active: $SHA"
  rm -rf -- "$RELEASE_DIR"
fi

mkdir -m 2750 "$RELEASE_DIR"
cleanup_failed_release() {
  rm -rf "$RELEASE_DIR"
}
trap cleanup_failed_release ERR

while IFS= read -r entry; do
  case "$entry" in
    umkm-os-backend|umkm-selftest|SHA256SUMS|build-info.json) ;;
    *) fail "unexpected archive entry: $entry" ;;
  esac
done < <(tar -tzf "$ARCHIVE")

tar -xzf "$ARCHIVE" -C "$RELEASE_DIR"
(
  cd "$RELEASE_DIR"
  for file in umkm-os-backend umkm-selftest SHA256SUMS build-info.json; do
    [[ -f "$file" && ! -L "$file" && -s "$file" ]] || fail "artifact file is missing or not regular: $file"
  done
  sha256sum -c SHA256SUMS
  grep -Fq "\"commit\":\"$SHA\"" build-info.json || fail "build metadata commit mismatch"
)

chgrp -R umkm-os "$RELEASE_DIR"
chmod 2750 "$RELEASE_DIR"
chmod 0550 "$RELEASE_DIR/umkm-os-backend" "$RELEASE_DIR/umkm-selftest"
chmod 0440 "$RELEASE_DIR/SHA256SUMS" "$RELEASE_DIR/build-info.json"
# The release is now complete and verified. Do not let later activation errors
# trigger cleanup of a release that may already be referenced by current.
trap - ERR

wait_for_health() {
  for attempt in $(seq 1 30); do
    if curl --silent --show-error --fail --max-time 2 "$HEALTH_URL" >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  return 1
}

OLD_TARGET=""
if [[ -L "$CURRENT_LINK" ]]; then
  OLD_TARGET="$(readlink "$CURRENT_LINK")"
  [[ "$OLD_TARGET" == "$RELEASES_DIR/"* ]] || fail "current symlink points outside releases"
fi

TMP_LINK="$APP_ROOT/.current-$SHA-$$"
ln -s "$RELEASE_DIR" "$TMP_LINK"
mv -Tf "$TMP_LINK" "$CURRENT_LINK"

rollback() {
  printf 'Health check failed; attempting rollback.\n' >&2
  if [[ -n "$OLD_TARGET" ]]; then
    local rollback_link="$APP_ROOT/.rollback-$$"
    ln -s "$OLD_TARGET" "$rollback_link"
    mv -Tf "$rollback_link" "$CURRENT_LINK"
    sudo -n /usr/bin/systemctl restart "$SYSTEMD_UNIT"
    wait_for_health || fail "previous release was restored but did not become healthy"
  else
    rm -f "$CURRENT_LINK"
    sudo -n /usr/bin/systemctl stop "$SYSTEMD_UNIT" || true
  fi
}

if ! sudo -n /usr/bin/systemctl restart "$SYSTEMD_UNIT"; then
  rollback
  fail "systemd restart failed"
fi

if ! wait_for_health; then
  rollback
  fail "API did not become healthy within 60 seconds"
fi

# Enable boot-time startup only after the first successful health check.
if ! sudo -n /usr/bin/systemctl enable "$SYSTEMD_UNIT"; then
  rollback
  fail "could not enable backend service at boot"
fi

rm -f "$ARCHIVE"
ACTIVE_RELEASE="$(readlink -f "$CURRENT_LINK")"
while IFS= read -r old_release; do
  [[ -n "$old_release" ]] || continue
  [[ "$old_release" == "$ACTIVE_RELEASE" ]] && continue
  rm -rf -- "$old_release"
done < <(find "$RELEASES_DIR" -mindepth 1 -maxdepth 1 -type d -printf '%T@ %p\n' | sort -nr | tail -n +6 | cut -d' ' -f2-)

printf 'DEPLOY OK: %s\n' "$SHA"
printf 'HEALTH: %s\n' "$HEALTH_URL"
printf 'ACTIVE: %s\n' "$ACTIVE_RELEASE"
