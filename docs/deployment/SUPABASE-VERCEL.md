# UMKM-OS — Supabase + Vercel

## Status

- Supabase project: `umkm-platform`
- Project ref: `ingqwjxwnecqdnsjwvix`
- Region saat pemeriksaan: `eu-west-1` (West EU / Ireland)
- Aplikasi memakai PostgreSQL langsung dari backend Go melalui `pgx`.
- Frontend Next.js tidak boleh memegang koneksi database, password database, atau secret key Supabase.
- Migrasi database hosted dikelola oleh Supabase CLI di `supabase/migrations/`.
- `DB_AUTO_MIGRATE=false` di local, Docker Compose, preview, dan production. Jangan jalankan migrasi DDL saat backend boot; gunakan Supabase CLI.
- Bootstrap owner/outlet memakai `DB_AUTO_SEED=true` satu kali saja di backend lokal, setelah migrasi berhasil. Pada Vercel nilainya harus `false`.

## Catatan region — tinjau sebelum migrasi pertama

Project saat ini berada di Ireland. Jika mayoritas pengguna dan operasional berada di Indonesia, region Singapore biasanya memberikan jarak jaringan lebih dekat. Region project tidak dapat dipindah setelah project dibuat; pilihan region lain berarti membuat project Supabase baru dan menghubungkan ulang CLI.

Database project saat ini masih kosong untuk tabel aplikasi pada pemeriksaan awal. Karena itu, keputusan region sebaiknya diambil sebelum migrasi pertama dan sebelum menyimpan data produksi.

## Supabase CLI

Project lokal sudah linked ke ref `ingqwjxwnecqdnsjwvix`. Pada host lokal Anda, `npx supabase projects list` juga menunjukkan project tersebut sebagai linked. SentinelX berjalan dengan identitas OS terpisah, jadi token CLI di terminal Anda tidak otomatis tersedia bagi proses SentinelX.

Periksa target sebelum menjalankan migrasi:

```bash
cat supabase/.temp/project-ref
npx supabase projects list
npx supabase migration list --remote
```

Buat migration baru menggunakan CLI (jangan membuat nama timestamp secara manual):

```bash
npx supabase migration new umkm_os_initial_schema
```

Isi file SQL yang dibuat dengan baseline schema UMKM-OS dan bagian keamanan RLS yang disiapkan bersama perubahan ini.

Setelah meninjau SQL dan memastikan project/region benar:

```bash
npx supabase db push --remote
npx supabase migration list --remote
```

`db push --remote` adalah operasi yang mengubah database hosted. Jalankan hanya setelah file migrasi ditinjau. Jangan gunakan `db reset --remote` pada project hosted.

## DATABASE_URL

Ambil connection string dari Supabase Dashboard → project → **Connect**. Pilih mode sesuai runtime Go:

**Local Go server dan Docker Compose (proses persisten):** gunakan **Session pooler** port 5432 (IPv4) atau direct connection bila host Anda mendukung IPv6. Template lokal memakai Session pooler:

```text
postgresql://postgres.<PROJECT_REF>:<DATABASE_PASSWORD>@<POOLER_HOST>:5432/postgres?sslmode=require&pool_max_conns=3
```

**Vercel Go Function (runtime serverless):** gunakan **Transaction pooler** port 6543:

```text
postgresql://postgres.<PROJECT_REF>:<DATABASE_PASSWORD>@<POOLER_HOST>:6543/postgres?sslmode=require&default_query_exec_mode=exec&pool_max_conns=1
```

Gunakan host, port, dan username persis dari dashboard; jangan menebak nama host pooler. Shared pooler menggunakan username `postgres.<PROJECT_REF>`.

- Password database bukan Supabase API key.
- Encode karakter khusus dalam password sebagai URL percent-encoding.
- Transaction pooler tidak mendukung prepared statements; `default_query_exec_mode=exec` mengatur pgx agar tidak memakai cached prepared statements.
- Batasi pool Vercel ke satu koneksi per instance; jangan menaikkan tanpa bukti antrean koneksi.
- Jangan gunakan nilai `DATABASE_URL` di browser atau variabel `NEXT_PUBLIC_*`.

## Local environment

### 1. Backend

```bash
cd backend
cp .env.example .env
```

Isi nilai berikut di `backend/.env`:

| Variable | Nilai |
|---|---|
| `DATABASE_URL` | Session Pooler URL dari Supabase Dashboard (port `5432`); gunakan `pool_max_conns=3` |
| `DB_AUTO_MIGRATE` | `false` |
| `DB_AUTO_SEED` | `true` hanya untuk bootstrap pertama, lalu ubah menjadi `false` |
| `JWT_SECRET` | Secret acak kuat khusus penandatanganan token backend |
| `INTERNAL_API_KEY` | Secret acak kuat untuk komunikasi Next.js → Go |
| `OWNER_EMAIL` | Email owner pertama |
| `OWNER_PASSWORD` | Password owner pertama, kuat dan unik |
| `CLIENT_URL` | `http://localhost:3000` |
| `PORT` | `8080` |
| `DATABASE_REPLICA_URL` | Kosong |
| `DB_REFRESH_SECONDS` | `0` |
| `BACKUP_INTERVAL_SECONDS` | `0` untuk development Supabase |
| `OSCAR_DEV_PROACTIVE` | `0` untuk menonaktifkan loop proaktif yang tidak cocok untuk serverless |

Untuk membuat secret tanpa menampilkannya ke percakapan:

```bash
node -e "process.stdout.write(require('node:crypto').randomBytes(48).toString('base64url') + '\\n')"
```

Jalankan perintah tersebut secara terpisah untuk `JWT_SECRET`, `INTERNAL_API_KEY`, dan `AUTH_SECRET`. Nilai `INTERNAL_API_KEY` harus sama pada backend dan frontend.

Setelah migrasi hosted sudah diterapkan, jalankan backend satu kali dengan `DB_AUTO_SEED=true`:

```bash
cd backend
go run .
```

Tunggu log menyatakan PostgreSQL tersambung dan owner/outlet awal dibuat. Kemudian hentikan proses (Ctrl+C), ubah `DB_AUTO_SEED=false` di `backend/.env`, lalu jalankan kembali. Jangan biarkan bootstrap seed aktif pada deployment yang dapat menjalankan beberapa instance secara bersamaan.

### 2. Frontend

Dari terminal kedua:

```bash
cd frontend
cp .env.example .env.local
```

Isi minimal `frontend/.env.local`:

| Variable | Nilai |
|---|---|
| `AUTH_SECRET` | Secret acak khusus Auth.js, berbeda dari `JWT_SECRET` |
| `AUTH_TRUST_HOST` | `true`; Auth.js v5 mendeteksi host dari request |
| `DEV_ALLOWED_ORIGINS` | Opsional; IP/hostname HP di LAN, tanpa skema dan port |
| `API_URL` | `http://localhost:8080` |
| `BACKEND_URL` | `http://localhost:8080` |
| `INTERNAL_API_KEY` | Harus sama dengan backend |
| `AUTH_GOOGLE_ID` / `AUTH_GOOGLE_SECRET` | Opsional, hanya bila login Google akan digunakan |
| `AUTH_APPLE_ID` / `AUTH_APPLE_SECRET` | Opsional, hanya bila login Apple akan digunakan |

Untuk akses lokal dari beberapa hostname (misalnya `localhost` dan IP LAN HP), biarkan `AUTH_URL` tidak disetel agar Auth.js v5 mengikuti host request. `AUTH_URL` hanya perlu ditetapkan pada deployment dengan domain kanonis tetap.

Install dependency sekali, kemudian jalankan:

```bash
npm ci
npm run dev
```

Untuk menjalankan versi Docker Compose, salin root `.env.example` menjadi `.env`. Isi `DATABASE_URL`, `AUTH_SECRET`, `JWT_SECRET`, dan `INTERNAL_API_KEY`. Jalankan `docker compose up --build`; Compose juga menggunakan Supabase sebagai satu-satunya database. Tidak ada container PostgreSQL lokal. Seed awal melalui Compose dapat diaktifkan sementara dengan `DB_AUTO_SEED=true`, lalu wajib dikembalikan ke `false`.

### 3. Verifikasi lokal

```bash
curl -i http://localhost:8080/health
```

Buka `http://localhost:3000`. Untuk login, gunakan akun owner yang dibuat pada langkah seed.

## Vercel Services

Pada Vercel, buat/import project dengan repository root sebagai **Root Directory**. Jangan set Root Directory ke `frontend/` atau `backend/`; `vercel.json` di root mengatur dua service sekaligus.

Root repository harus tetap menjadi root project Vercel karena `vercel.json` mendefinisikan dua service:

- `frontend`: Next.js pada `frontend/`
- `backend`: Go pada `backend/`

Frontend menerima URL backend dari service bindings `API_URL` dan `BACKEND_URL`. Backend tetap private; seluruh request publik masuk ke Next.js, lalu Next.js meneruskan request yang memerlukan Go melalui server-side route. Jangan membuat rewrite publik langsung ke backend kecuali memang dirancang dan diaudit khusus.

### Environment variables Vercel

Set variabel berikut di Vercel Project → Settings → Environment Variables. Project-level variables tersedia bagi kedua services; jangan menyetel API URL binding secara manual karena nilainya diinjeksikan oleh Vercel.

| Variable | Nilai / aturan |
|---|---|
| `DATABASE_URL` | Supabase Transaction Pooler; `pool_max_conns=1`, `sslmode=require`, `default_query_exec_mode=exec` |
| `JWT_SECRET` | Secret acak khusus Go backend |
| `INTERNAL_API_KEY` | Secret bersama untuk frontend dan backend |
| `DB_AUTO_MIGRATE` | `false` |
| `DB_AUTO_SEED` | `false` |
| `DATABASE_REPLICA_URL` | Jangan set / kosong |
| `DB_REFRESH_SECONDS` | `0` |
| `BACKUP_INTERVAL_SECONDS` | `0` |
| `OSCAR_DEV_PROACTIVE` | `0` |
| `BACKUP_DIR` | `/tmp/backups` (sementara, tidak persisten) |
| `AI_DATA_DIR` | `/tmp/aidata` (sementara, tidak persisten) |
| `LOG_DIR` | `/tmp/logs` (sementara) |
| `CLIENT_URL` | URL HTTPS frontend, misalnya `https://<domain-anda>` |
| `AUTH_SECRET` | Secret acak khusus Auth.js |
| `AUTH_URL` | URL HTTPS frontend yang sama |
| `AUTH_TRUST_HOST` | `true` |
| `AUTH_GOOGLE_ID` / `AUTH_GOOGLE_SECRET` | Opsional |
| `AUTH_APPLE_ID` / `AUTH_APPLE_SECRET` | Opsional |
| `LLM_API_KEY` | Opsional; diperlukan agar integrasi model AI eksternal dapat digunakan |

`PORT` disediakan oleh platform. `API_URL` dan `BACKEND_URL` dibuat oleh bindings Vercel. Jangan menambahkan kredensial database atau secret Supabase ke variabel frontend yang diawali `NEXT_PUBLIC_`.

### Link dan dev lokal Vercel

Setelah project Vercel dibuat dan repository dihubungkan, jalankan dari root repository:

```bash
vercel link
vercel dev -L
```

`vercel dev -L` menjalankan Services lokal dan membuat binding antar-service untuk pengujian. Untuk alur paling sederhana tanpa Vercel CLI, dua terminal manual di bagian Local environment juga didukung.

## Batasan yang harus ditutup sebelum produksi penuh

1. Vercel Services dan Go Runtime masih berstatus Beta. Lakukan Preview deployment dan uji endpoint, login, transaksi, serta beban sebelum produksi.
2. File system function bersifat sementara. Pengaturan AI, PIN/config Developer, laporan JSON, backup, dan file log yang diarahkan ke `/tmp` tidak boleh dianggap tersimpan permanen. Pindahkan state penting ke PostgreSQL/Supabase Storage atau jalankan backend persistent di VPS sebelum mengandalkan fitur tersebut.
3. Semua loop background dimatikan melalui environment. Worker/sinkronisasi terjadwal harus dijalankan pada VPS/worker terpisah, bukan bergantung pada umur instance Go Function.
4. Skema saat ini belum membuktikan isolasi tenant perusahaan. Model outlet dan role yang sudah ada bukan pengganti `tenant_id` + authorization boundary tingkat perusahaan. Selesaikan desain tenant dan uji akses silang sebelum membuka layanan SaaS multi-UMKM.
5. Uji security advisors, RLS, backup/restore, dan pemulihan database sebelum memasukkan data produksi.
