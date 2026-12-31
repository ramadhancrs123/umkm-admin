# UMKM-OS Production Integration: Vercel + Supabase + VPS

## Deployment topology

- Frontend: Next.js on Vercel, project Root Directory frontend, Node.js 24.x.
- Backend: Go API in the Docker Compose production stack on the Debian VPS.
- Database: the existing Supabase project umkm-platform (ingqwjxwnecqdnsjwvix, region eu-west-1).
- Public routes: frontend HTTPS origin on Vercel; API HTTPS origin on the VPS through Nginx.
- The browser calls the same-origin Next.js proxy at /api/go/*; server-side code forwards to the Go API. Keep backend keys out of browser variables.

## Vercel environment import

Use frontend/vercel.production.env after replacing all placeholders. The tracked file frontend/vercel.production.env.example is only a template.

1. Open the Vercel project for umkm-admin.
2. Open Settings → Environment Variables → Add New → Import .env.
3. Select frontend/vercel.production.env.
4. Select Production only for the initial production connection. Do not point untrusted Preview deployments at production data.
5. Save the import and review variable types. Mark AUTH_SECRET and INTERNAL_API_KEY as Sensitive/Secret.
6. Redeploy after changing variables; existing deployments keep their previous environment.

Vercel supports importing an existing .env file in the Environment Variables form. Import does not remove the need to replace placeholder values and review the environment scope/type before saving.

Do not import frontend/.env.local, frontend/.env.example, the repository root .env.example, or any .env file from development.

### Variables in the Vercel import file

| Key | Value / boundary |
| --- | --- |
| AUTH_SECRET | Unique random secret for Auth.js only. Do not reuse as JWT or internal API key. |
| AUTH_TRUST_HOST | true for the trusted Vercel reverse-proxy deployment. |
| AUTH_URL | Exact public frontend HTTPS origin, no path. |
| NEXT_PUBLIC_APP_URL | Same exact frontend HTTPS origin; public by design. |
| API_URL | Exact backend HTTPS origin, no /api suffix. |
| BACKEND_URL | Same backend HTTPS origin; server-only. |
| INTERNAL_API_KEY | Secret shared only between Vercel server-side runtime and the Go backend. Must match byte-for-byte. |

No DATABASE_URL, JWT_SECRET, Supabase service-role key, or database password belongs in Vercel. The frontend package does not use the Supabase JS SDK directly; the Go backend is the only database client in this architecture. Therefore a Supabase publishable key is not required by this frontend proxy configuration.

## Supabase database connection

Use the existing umkm-platform project. Do not create a second production database.

The VPS backend uses PostgreSQL through the Supabase Session Pooler on port 5432, as specified by the deployment architecture. Copy the exact host and username from Supabase Dashboard → Connect → Session pooler; do not infer the pooler hostname or username. Keep TLS required and set pool_max_conns=3 in the connection URL.

The final DATABASE_URL is installed only in /etc/umkm-os/backend.env on the VPS. It must never be added to Vercel or GitHub. The actual database password should be entered through a secure secret-entry channel, not pasted into chat.

No migration or seed is run automatically at backend startup. Review and apply migrations as a separate, explicit Supabase operation. Production must keep DB_AUTO_MIGRATE=false and DB_AUTO_SEED=false.

## VPS environment

Use backend/production.env.example as the basis for /etc/umkm-os/backend.env.

- Owner: root:root
- Mode: 0600
- Contains DATABASE_URL, JWT_SECRET, INTERNAL_API_KEY, CLIENT_URL, and LLM_ENABLED.
- INTERNAL_API_KEY must match the value imported into Vercel.
- CLIENT_URL must equal the exact Vercel production origin.
- JWT_SECRET is a separate random secret owned only by the Go backend.

The production Compose file at ops/docker-compose.production.yml forces the backend to port 8080, binds it to 127.0.0.1, and uses persistent Docker volumes for logs, AI state, and backups. It enforces DB_AUTO_MIGRATE=false, DB_AUTO_SEED=false, DATABASE_REPLICA_URL="", DB_REFRESH_SECONDS=0, BACKUP_INTERVAL_SECONDS=0, and OSCAR_DEV_PROACTIVE=0. Do not change those safeguards during first activation.

The deployment poller also requires /etc/umkm-os/DEPLOY_ENABLED. Keep that marker absent until the environment, database connection, HTTPS, and health checks have passed. The GitHub variable PRODUCTION_DEPLOY_ENABLED must also remain false until the release process is approved.

## Domain and HTTPS layout

Recommended stable layout:

- Frontend: https://<FRONTEND_DOMAIN> (Vercel-managed domain).
- API: https://api.<YOUR_DOMAIN> (DNS A record to 172.93.101.78).
- Nginx on the VPS terminates TLS and proxies internally to http://127.0.0.1:8080.
- Never expose TCP 8080 or PostgreSQL 5432 publicly.

The API hostname must resolve to the VPS before Nginx TLS issuance. Use a certificate with automated renewal, HTTP→HTTPS redirect, TLS 1.2/1.3, and proxy headers (Host, X-Forwarded-For, X-Forwarded-Proto). Test /health through localhost and the public HTTPS hostname before opening the release gate.

## Activation sequence

1. Create the Vercel project and connect ramadhancrs123/umkm-admin; Root Directory must be frontend, framework Next.js, Node.js 24.x.
2. Decide the frontend and API hostnames and configure DNS.
3. Install the final backend environment file securely; test the Supabase Session Pooler connection from the VPS without printing credentials.
4. Configure Nginx HTTPS to reverse proxy the API to 127.0.0.1:8080.
5. Import the final Vercel .env file into Production and verify the variable names and scope (never read secret values back into logs).
6. Build and deploy an immutable backend image only after the reviewed PRs are merged. Test /health, application API, authentication, and database access.
7. Create /etc/umkm-os/DEPLOY_ENABLED and enable GitHub release publication only after the owner approves the production cutover.

## Current known blockers

- The connected Vercel team is din-media on Hobby. The team owner is visible, but the Vercel integration API returned HTTP 403 for project creation. No Vercel project named umkm-admin exists yet.
- No custom domains are registered in the connected Vercel team; the DNS provider/domain has not been supplied.
- No Cloudflare integration is configured in SentinelX.
- Supabase umkm-platform is active and has 21 recorded migrations. Its DB password and exact Session Pooler connection string have not been installed on the VPS.
- VPS backend environment and deployment marker are absent; no backend container is running.
