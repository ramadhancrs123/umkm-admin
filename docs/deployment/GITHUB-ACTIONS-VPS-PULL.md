# UMKM-OS — GitHub Actions Build + VPS Pull Deployment

## 1. Architecture

Production backend delivery uses a pull-based release model:

```text
Push to main
  -> GitHub Actions
       -> go vet ./...
       -> go test ./... -count=1
       -> build static Linux AMD64 binaries
       -> package checksums + commit metadata
       -> publish GitHub Release (only when PRODUCTION_DEPLOY_ENABLED=true)
  -> Debian VPS systemd timer (every 5 minutes)
       -> read latest public GitHub Release over HTTPS
       -> validate release tag, asset URL and optional GitHub asset digest
       -> download artifact
       -> verify archive contents, binary checksums and embedded commit SHA
       -> atomically switch /opt/umkm-os/current
       -> restart systemd backend
       -> GET http://127.0.0.1:8080/health
       -> rollback symlink if health check fails
```

The VPS does not install Go and does not compile source code. It downloads the binaries already built and tested by GitHub Actions. No inbound SSH connection from GitHub is used. The timer makes an outbound HTTPS request to GitHub, so the deployment path does not require opening another VPS port.

The repository is currently public. Release assets are public as well, consistent with the source repository's visibility. If repository visibility changes to private, the VPS poller must be redesigned to authenticate for both release metadata and asset downloads; do not store a personal access token in the repository.

## 2. GitHub workflow

Workflow file: `.github/workflows/backend-ci-deploy.yml`

- Pull requests to `main`: validation and Linux AMD64 build only.
- Push to `main`: validation and build; release publication is a separate gated job.
- Manual workflow dispatch: validation/build only; it does not publish a production release.
- Go version is taken from `backend/go.mod`.
- Actions are pinned to commit SHAs.
- The release tag is `umkm-os-<40-character-commit-sha>`.
- Release asset name: `umkm-os-release.tar.gz`.

The repository variable `PRODUCTION_DEPLOY_ENABLED` is an explicit publication gate. It is currently `false`. Keep it false while database configuration, domain, and first production health check are incomplete.

To enable release publication later:

1. Open repository Settings → Secrets and variables → Actions → Variables.
2. Set `PRODUCTION_DEPLOY_ENABLED` to `true`.
3. A successful push to `main` that touches the configured backend/infra paths will publish a release after CI passes.

Do not enable this variable before the VPS environment and production endpoint have been validated.

## 3. VPS components

The VPS has these production components prepared:

| Component | Purpose |
|---|---|
| `umkm-os` user | Runs the Go API as a non-root service account |
| `umkm-deploy` user | Runs the release poller and activation script; login shell is disabled |
| `umkm-os-backend.service` | Persistent Go API process |
| `umkm-os-release-check.service` | One-shot GitHub release poller |
| `umkm-os-release-check.timer` | Starts the poller every five minutes |
| `/usr/local/sbin/umkm-os-deploy` | Verifies and activates a release, checks health, and rolls back on failure |
| `/usr/local/sbin/umkm-os-check-release` | Reads GitHub Releases and downloads a newer backend build |

Important directories:

- `/opt/umkm-os/incoming`: temporary release downloads.
- `/opt/umkm-os/releases/<commit-sha>`: immutable-by-convention release directories.
- `/opt/umkm-os/current`: atomic symlink to the active release.
- `/var/lib/umkm-os`: persistent application state, AI configuration, and backup files.
- `/var/log/umkm-os`: application logs.
- `/etc/umkm-os/backend.env`: root-owned production environment file.
- `/etc/umkm-os/DEPLOY_ENABLED`: empty marker file authorizing the VPS poller.

The deployment helper can only run these privileged systemd commands as `umkm-deploy`: restart/stop/enable `umkm-os-backend.service`. It has no general-purpose sudo rule.

## 4. Two independent production gates

The server does not deploy merely because the timer is enabled.

**Gate A — GitHub publication:** repository variable `PRODUCTION_DEPLOY_ENABLED=true`.

**Gate B — VPS activation:** both files must exist:

- `/etc/umkm-os/backend.env`
- `/etc/umkm-os/DEPLOY_ENABLED`

The timer is enabled, but the marker and environment file are intentionally absent until production configuration is reviewed. While either file is absent, the poller exits before calling GitHub. The backend systemd unit is loaded but disabled and inactive; it becomes enabled for boot only after the first successful health check.

## 5. Backend environment

Create `/etc/umkm-os/backend.env` directly on the VPS. Do not commit it or paste secret values into GitHub source files.

Required values:

| Variable | Production rule |
|---|---|
| `PORT` | `8080`; not exposed directly to the Internet |
| `DATABASE_URL` | Supabase **Session Pooler**, port `5432`, `sslmode=require`, `pool_max_conns=3`; use the exact host and username from Supabase Dashboard |
| `DB_AUTO_MIGRATE` | `false`; schema changes remain an explicit Supabase CLI operation |
| `DB_AUTO_SEED` | `false`; do not run bootstrap seed on each production restart |
| `JWT_SECRET` | Unique, strong random signing secret |
| `INTERNAL_API_KEY` | Unique shared secret; coordinate with the Vercel server-side environment |
| `CLIENT_URL` | Exact HTTPS origin of the production frontend |
| `DATABASE_REPLICA_URL` | Empty until an approved replica design exists |
| `DB_REFRESH_SECONDS` | `0` until a persistent refresh strategy is configured |
| `BACKUP_INTERVAL_SECONDS` | `0` until retention and off-host backup policy are configured |
| `OSCAR_DEV_PROACTIVE` | `0` for initial production deployment |
| `LOG_DIR` | `/var/log/umkm-os` |
| `BACKUP_DIR` | `/var/lib/umkm-os/backups` |
| `AI_DATA_DIR` | `/var/lib/umkm-os/aidata` |
| `TZ` | `Asia/Jakarta` |

Optional LLM settings should only be added when the provider, model and key are confirmed.

The VPS backend is a persistent runtime. Do not use the Supabase Transaction Pooler settings intended for serverless functions. Do not enable automatic migrations or seed operations from the deployment workflow.

## 6. Enable production only after validation

Before creating the marker or enabling GitHub release publication, verify:

1. The Supabase Session Pooler URL works from the VPS.
2. `JWT_SECRET`, `INTERNAL_API_KEY`, and the matching frontend environment are installed securely.
3. The canonical frontend origin is known and written to `CLIENT_URL`.
4. A public API domain is configured in Nginx with HTTPS and forwards to `127.0.0.1:8080`. Port 8080 must remain private; the existing firewall allows 22, 80 and 443 only.
5. The production schema has been applied and reviewed separately through Supabase CLI.
6. The initial deployment passes `GET /health`.

After those checks, create the empty marker with owner `root`, group `umkm-deploy`, mode `0640`, then set the GitHub repository variable to `true`. The already-enabled timer will begin polling on its next interval.

Useful diagnostics:

```bash
systemctl status umkm-os-release-check.timer
systemctl status umkm-os-backend.service
journalctl -u umkm-os-release-check.service -n 100 --no-pager
journalctl -u umkm-os-backend.service -n 100 --no-pager
readlink -f /opt/umkm-os/current
curl -fsS http://127.0.0.1:8080/health
```

## 7. Operational safety

- The poller only accepts releases with the exact `umkm-os-<sha>` tag pattern and the expected release asset.
- The activation script restricts archive entries to the two binaries and metadata/checksum files.
- The release helper verifies SHA256 checksums and confirms the embedded commit SHA.
- The release symlink is switched atomically.
- A failed restart/health check restores the prior release symlink; the first deployment is stopped and the marker can be removed to halt future attempts.
- Five recent release directories are retained.
- The deployment workflow never runs Supabase migrations, seeds, destructive SQL or schema reset commands.
- If the backend API domain or database credentials change, update the environment file deliberately and revalidate health before allowing future releases.
