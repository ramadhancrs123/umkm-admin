# UMKM-OS — GitHub Actions + Docker Compose VPS Deployment

## Runtime topology
- Frontend: Vercel.
- Backend: Go API in a Docker container on the Debian VPS.
- Database: Supabase PostgreSQL Session Pooler. No production PostgreSQL container.
- Reverse proxy: Nginx HTTPS to 127.0.0.1:8080 after the API domain is supplied.
- The backend host port is loopback-only. Never expose 8080 or 5432 publicly.

## Delivery model
1. A pull request runs Go vet and unit tests.
2. GitHub Actions builds the immutable Linux AMD64 Docker image for the exact commit SHA.
3. CI runs the production Compose stack with a disposable PostgreSQL container, verifies its health endpoint, container UID, security controls, port binding, restart and volume persistence.
4. CI packages the Docker image archive, production Compose file, checksums and build metadata into a GitHub Release asset.
5. A successful push to main publishes only when repository variable PRODUCTION_DEPLOY_ENABLED is exactly true.
6. The VPS timer polls public GitHub Releases over HTTPS. A narrow root-owned helper validates the release checksum, archive files, image metadata and Compose file, loads the image, activates it with systemd and rolls back if health fails.

The VPS never builds application source. No inbound SSH deploy access is required. The repository is public; if it becomes private, the poller needs authenticated release and asset access.

## Docker runtime policy
The dedicated production Compose file is ops/docker-compose.production.yml. It contains only the backend and must not reuse the developer all-in-one Compose stack.

The container:
- Runs UID/GID 10001, never root.
- Has a read-only root filesystem.
- Has only logs, AI settings and manual backups on persistent named volumes.
- Drops all Linux capabilities and enables no-new-privileges.
- Uses a bounded tmpfs for temporary files.
- Is limited to 768 MiB RAM, 0.85 CPU, 128 processes and bounded file descriptors.
- Rotates json-file logs and handles SIGTERM gracefully.
- Exposes port 8080 only on VPS loopback.
- Uses /health as Docker healthcheck.
- Connects to Supabase using a Session Pooler URL.

The VPS Docker Engine is 29.10.2 and Compose is 5.8.1. The poller does not receive Docker group membership.

## Permissions
- umkm-deploy is a non-login poller account.
- /usr/local/sbin/umkm-os-check-release is root:root mode 0755: the service account may execute/read it but cannot modify it.
- /usr/local/sbin/umkm-os-deploy is root:root mode 0750: the poller cannot execute it directly and must use the narrowly scoped sudo rule.
- Only /opt/umkm-os/incoming is writable by umkm-deploy; /opt/umkm-os and release directories remain root-owned.
- The poller can invoke only /usr/local/sbin/umkm-os-deploy through its restricted sudo rule.
- The root helper accepts exactly a 40-character commit SHA plus GitHub SHA256 digest.
- The helper checks archive member names, checksums, build metadata, image architecture, user and source revision label, then validates Compose before switching releases.
- The systemd backend unit owns the Docker Compose lifecycle. The application process remains unprivileged inside the container.
- Do not add SentinelX or umkm-deploy to the docker group.

## Required production environment
Create /etc/umkm-os/backend.env on the VPS, root-owned and mode 0600. Never commit it.

Required:
- DATABASE_URL: exact Supabase Session Pooler connection string copied from Dashboard → Connect; port 5432, sslmode=require, pool_max_conns=3. Do not guess the host or username.
- JWT_SECRET: unique, high-entropy backend signing secret.
- INTERNAL_API_KEY: unique shared key; the Vercel server-side environment must use the same value.
- CLIENT_URL: exact production frontend HTTPS origin.
- DB_AUTO_MIGRATE=false and DB_AUTO_SEED=false.

Initial operational values:
- PORT=8080
- TZ=Asia/Jakarta
- DATABASE_REPLICA_URL empty
- DB_REFRESH_SECONDS=0
- BACKUP_INTERVAL_SECONDS=0
- OSCAR_DEV_PROACTIVE=0
- LOG_DIR=/app/logs
- BACKUP_DIR=/app/backups
- AI_DATA_DIR=/app/aidata
- LLM_ENABLED=false until provider and key are chosen

Migrations remain an explicit Supabase CLI operation. Never migrate, seed, reset or execute destructive SQL in the Docker deploy workflow. Bootstrap the owner/outlet only once with the application version that has explicit seed controls.

## Two independent release gates
GitHub publication gate: repository variable PRODUCTION_DEPLOY_ENABLED must be true.
VPS activation gate: both /etc/umkm-os/backend.env and /etc/umkm-os/DEPLOY_ENABLED must exist.

Both remain closed until the backend code honors DB_AUTO_MIGRATE=false and DB_AUTO_SEED=false, the schema and bootstrap are reviewed, Supabase connectivity is verified, Vercel secrets are aligned and API domain/HTTPS is configured.

## Pre-production checklist
1. Merge the reviewed application source implementing explicit migration and seed guards. Merely setting unknown environment variables is not a control.
2. Review and apply Supabase migrations with Supabase CLI against the confirmed project and region.
3. Plan and execute one-time owner/outlet bootstrap; confirm seed is false afterwards.
4. Install DATABASE_URL, JWT_SECRET, INTERNAL_API_KEY and CLIENT_URL securely on the VPS.
5. Set matching server-side Vercel variables; do not expose backend secrets through NEXT_PUBLIC variables.
6. Select API domain, point DNS to VPS and configure Nginx HTTPS proxy to 127.0.0.1:8080.
7. Verify the VPS can connect with TLS to the Supabase Session Pooler.
8. Create /etc/umkm-os/DEPLOY_ENABLED only after all checks. Only then enable PRODUCTION_DEPLOY_ENABLED.
9. Verify Docker health, API health, container UID, loopback binding, named-volume persistence, reboot recovery and rollback.

## Diagnostics
- systemctl status umkm-os-release-check.timer
- systemctl status umkm-os-backend.service
- journalctl -u umkm-os-release-check.service -n 100 --no-pager
- journalctl -u umkm-os-backend.service -n 100 --no-pager
- docker compose --project-name umkm-os --env-file /etc/umkm-os/release.env -f /opt/umkm-os/current/compose.production.yml ps
- docker compose --project-name umkm-os --env-file /etc/umkm-os/release.env -f /opt/umkm-os/current/compose.production.yml logs --tail=100 backend
- curl -fsS http://127.0.0.1:8080/health
- readlink -f /opt/umkm-os/current


## Migration and seed guards

The Go backend reads DB_AUTO_MIGRATE and DB_AUTO_SEED. Both default to false in application code. The production Compose file also defaults both to false and sets the values in the container environment, overriding any values accidentally present in backend.env.

The local all-in-one development Compose file opts into both flags by default because it uses an isolated local PostgreSQL database. The root and backend environment examples identify these as development-only settings.

CI verifies both modes against disposable PostgreSQL: it first applies the application schema with DB_AUTO_MIGRATE=true and DB_AUTO_SEED=false, then force-recreates the backend with both flags false and verifies the final container environment before health, restart, and volume-persistence checks. Neither GitHub CI nor VPS deployment runs migration or seed against the real Supabase project.
