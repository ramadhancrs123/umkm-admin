package db

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neuralforgeio/internal/auth"
	"github.com/neuralforgeio/internal/config"
	"github.com/neuralforgeio/internal/logger"
	"github.com/neuralforgeio/internal/schema"
)

// Pool = koneksi PostgreSQL yang dipakai seluruh aplikasi.
var Pool *pgxpool.Pool

func Connect() {
	logger.Info("[db] Menghubungkan ke PostgreSQL...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := poolDenganProfiler(ctx, config.DatabaseURL())
	if err != nil {
		fatal("[db] DATABASE_URL tidak valid: %v", err)
	}

	if err := pool.Ping(ctx); err != nil {
		fatal("[db] Gagal connect PostgreSQL: %v — pastikan container database jalan (docker compose up -d)", err)
	}
	Pool = pool
	logger.Success("[db] PostgreSQL connected")

	if config.AutoMigrate() {
		if err := migrate(ctx); err != nil {
			fatal("[db] Gagal migrasi schema: %v", err)
		}
	} else {
		logger.Info("[db] Migrasi otomatis nonaktif; gunakan Supabase CLI untuk menerapkan supabase/migrations")
	}

	if config.AutoSeed() {
		if err := seedOwner(ctx); err != nil {
			fatal("[db] Gagal seed owner awal: %v", err)
		}
		if err := ensureOwnerBusinesses(ctx); err != nil {
			fatal("[db] Gagal menyiapkan tenant bisnis owner: %v", err)
		}
		importLegacyOutlets(ctx)
		if err := ensureOutletOperationalDefaults(ctx); err != nil {
			fatal("[db] Gagal menyiapkan stok/logistik outlet: %v", err)
		}
		if err := seedDeveloper(ctx); err != nil {
			fatal("[db] Gagal seed developer: %v", err)
		}
		warnWeakOwnerPassword(ctx)
	} else {
		logger.Info("[db] Bootstrap outlet/akun otomatis nonaktif")
	}
}

func fatal(format string, a ...interface{}) {
	logger.Error(format, a...)
	logger.Close()
	os.Exit(1)
}

func migrate(ctx context.Context) error {
	for i, stmt := range schema.Pernyataan {
		if _, err := Pool.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("gagal menjalankan pernyataan schema nomor %d: %w", i+1, err)
		}
	}

	if _, err := Pool.Exec(ctx, schema.ManufacturingV2SQL, pgx.QueryExecModeSimpleProtocol); err != nil {
		return fmt.Errorf("gagal menjalankan migrasi manufaktur v2: %w", err)
	}
	logger.Success("[db] Schema siap (%d DDL legacy + migrasi manufaktur v2)", len(schema.Pernyataan))
	return nil
}

// seedOwner membuat 1 akun OWNER kalau tabel users masih kosong.
// Password diambil dari env OWNER_PASSWORD; bila env kosong, dibuat
// password acak 16 karakter yang dicetak SEKALI ke layar konsol —
// sengaja tidak lewat logger supaya tidak ikut tersimpan ke file log
// harian (.log / .csv) yang bisa dibaca siapa pun yang pegang disk.
func seedOwner(ctx context.Context) error {
	var count int
	if err := Pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	email := config.OwnerEmail()
	password := config.OwnerPassword()
	if password == "" {
		password = randomPassword(16)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if _, err := Pool.Exec(ctx,
		`INSERT INTO users (name, email, password_hash, role) VALUES ($1, $2, $3, 'OWNER')`,
		"Owner UMKM", email, hash,
	); err != nil {
		return err
	}

	if config.OwnerPassword() == "" {
		fmt.Println()
		fmt.Println("======================================================================")
		fmt.Println(" OWNER AWAL DIBUAT (database masih kosong).")
		fmt.Printf(" Email    : %s\n", email)
		fmt.Println(" Password (acak — dicetak sekali saja, TIDAK tersimpan di log):")
		fmt.Printf("     %s\n", password)
		fmt.Println(" Salin sekarang -> login -> segera ganti ke password pilihan Anda")
		fmt.Println(" lewat POST /api/v1/auth/change-password atau menu ganti password.")
		fmt.Println(" Atur OWNER_PASSWORD di .env SEBELUM boot pertama untuk memilih")
		fmt.Println(" sendiri password awalnya.")
		fmt.Println("======================================================================")
		fmt.Println()
		logger.Success("[db] Owner awal dibuat -> %s (password acak — lihat kotak di atas)", email)
		return nil
	}
	logger.Success("[db] Owner awal dibuat -> %s (password mengikuti env OWNER_PASSWORD; segera ganti setelah login!)", email)
	return nil
}

// seedDeveloper membuat akun DEVELOPER (konsol lintas outlet) HANYA bila
// DEVELOPER_EMAIL & DEVELOPER_PASSWORD diatur di backend/.env — tanpa
// kredensial default yang bisa dipakai siapa pun yang membaca repo
// publik ini. Akun dibuat sekali; ganti password selanjutnya lewat menu
// ganti password biasa.
func seedDeveloper(ctx context.Context) error {
	email := config.DeveloperEmail()
	password := config.DeveloperPassword()
	if email == "" || password == "" {
		logger.Info("[db] Akun developer tidak dibuat — atur DEVELOPER_EMAIL & DEVELOPER_PASSWORD di backend/.env lalu restart untuk mengaktifkannya.")
		return nil
	}

	var exists bool
	if err := Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM users WHERE email = $1)`, email).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		hash, err := auth.HashPassword(password)
		if err != nil {
			return err
		}
		tag, err := Pool.Exec(ctx,
			`INSERT INTO users (name, email, password_hash, role)
                         VALUES ($1, $2, $3, 'DEVELOPER')
                         ON CONFLICT (email) DO NOTHING`,
			"Developer", email, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			logger.Success("[db] Akun developer dibuat -> %s (password tidak pernah dicatat di log)", email)
		}
	}
	return nil
}

// warnWeakOwnerPassword mengingatkan bila OWNER_PASSWORD yang terpasang
// di .env pendek (<12 karakter) DAN itu memang password aktif akun owner
// — password pendek wajib diganti. Pemeriksaan generik: TIDAK ada nilai
// password apa pun yang tertulis di kode (repo ini publik).
func warnWeakOwnerPassword(ctx context.Context) {
	envPassword := config.OwnerPassword()
	if envPassword == "" || len(envPassword) >= 12 {
		return
	}
	var hash string
	err := Pool.QueryRow(ctx,
		`SELECT password_hash FROM users WHERE role = 'OWNER' AND email = $1 LIMIT 1`,
		config.OwnerEmail()).Scan(&hash)
	if err != nil || !auth.CheckPassword(hash, envPassword) {
		return
	}
	logger.Warn("[db] PERINGATAN: password owner saat ini kurang dari 12 karakter — segera ganti lewat POST /api/v1/auth/change-password atau menu ganti password!")
}

// randomPassword membuat password acak alfanumerik tanpa karakter yang
// mudah tertukar saat dibaca manusia (0/O, 1/l/I) — dipakai seed owner
// saat OWNER_PASSWORD tidak diatur di .env.
const passwordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789"

func randomPassword(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		fatal("[db] Gagal membuat password acak: %v", err)
	}
	for i := range b {
		b[i] = passwordAlphabet[int(b[i])%len(passwordAlphabet)]
	}
	return string(b)
}

// importLegacyOutlets (v1.4.0) — jembatan satu arah dari era Prisma.
//
// Boot PERTAMA v1.4.0 pada database lama: tabel `outlets` masih kosong,
// sedangkan identitas warung (nama/alamat/telepon/logo) hidup di tabel
// PascalCase "Outlet" milik Prisma. Identitas itu diimpor SEKALI ke
// `outlets` supaya tidak ada yang harus diatur ulang oleh pemilik.
// Karena guard "outlets sudah terisi -> lewati", boot-boot berikutnya
// (dan pembuatan outlet baru dari konsol) tidak pernah memicu ulang.
// Database baru tanpa Prisma: jatuh ke seed satu outlet "Warung".
func ensureOwnerBusinesses(ctx context.Context) error {
	rows, err := Pool.Query(ctx, `SELECT id,name FROM users WHERE role='OWNER' AND deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return err
	}
	type owner struct {
		ID   int64
		Name string
	}
	owners := []owner{}
	for rows.Next() {
		var o owner
		if err := rows.Scan(&o.ID, &o.Name); err != nil {
			rows.Close()
			return err
		}
		owners = append(owners, o)
	}
	rows.Close()
	for _, o := range owners {
		name := strings.TrimSpace(o.Name)
		if name == "" {
			name = "Usaha Utama"
		} else {
			name = "Usaha " + name
		}
		var businessID int64
		if err := Pool.QueryRow(ctx, `INSERT INTO businesses(name,owner_user_id)
			VALUES($1,$2)
			ON CONFLICT(owner_user_id) DO UPDATE SET owner_user_id=EXCLUDED.owner_user_id
			RETURNING id`, name, o.ID).Scan(&businessID); err != nil {
			return err
		}
		if _, err := Pool.Exec(ctx, `INSERT INTO business_members(business_id,user_id,role,is_active)
			VALUES($1,$2,'OWNER',TRUE)
			ON CONFLICT(business_id,user_id) DO UPDATE SET role='OWNER',is_active=TRUE`, businessID, o.ID); err != nil {
			return err
		}
	}
	return nil
}

func importLegacyOutlets(ctx context.Context) {
	var count int
	if err := Pool.QueryRow(ctx, `SELECT COUNT(*) FROM outlets`).Scan(&count); err != nil {
		fatal("[db] Gagal memeriksa tabel outlets: %v", err)
	}
	if count > 0 {
		return
	}
	var businessID int64
	if err := Pool.QueryRow(ctx, `SELECT b.id FROM businesses b JOIN users u ON u.id=b.owner_user_id
		WHERE u.role='OWNER' AND b.status='ACTIVE' ORDER BY b.id LIMIT 1`).Scan(&businessID); err != nil {
		fatal("[db] Tidak ada bisnis owner untuk mengikat outlet awal: %v", err)
	}
	var hasTable *bool
	if err := Pool.QueryRow(ctx, `SELECT to_regclass('public."Outlet"') IS NOT NULL`).Scan(&hasTable); err == nil && hasTable != nil && *hasTable {
		tag, err := Pool.Exec(ctx, `
			INSERT INTO outlets(business_id,name,address,phone,logo_mime_type,logo_data,logo_version,is_active,created_at)
			SELECT $1,"name",COALESCE("address",''),COALESCE("phone",''),"logoMimeType","logoData",
			       COALESCE("logoVersion",0),COALESCE("isActive",TRUE),COALESCE("createdAt",NOW())
			FROM "Outlet" ORDER BY "createdAt" ASC
		`, businessID)
		if err == nil && tag.RowsAffected() > 0 {
			logger.Success("[db] Identitas outlet diimpor dan diikat ke bisnis owner")
			return
		}
		if err != nil {
			logger.Warn("[db] Impor tabel Prisma lama dilewati: %v", err)
		}
	}
	if _, err := Pool.Exec(ctx, `INSERT INTO outlets(business_id,name) VALUES($1,'Warung')`, businessID); err != nil {
		fatal("[db] Gagal membuat outlet awal: %v", err)
	}
	logger.Success("[db] Outlet utama siap (default Warung)")
}

func ensureOutletOperationalDefaults(ctx context.Context) error {
	_, err := Pool.Exec(ctx, `
		INSERT INTO inventory_locations(business_id,outlet_id,code,name,location_type,is_default)
		SELECT o.business_id,o.id,v.code,v.name,v.location_type,v.is_default
		FROM outlets o
		CROSS JOIN (VALUES
		 ('RAW','Gudang Bahan Baku','RAW_MATERIAL',TRUE),
		 ('PRODUCTION','Area Produksi','PRODUCTION',FALSE),
		 ('WIP','Bahan Dalam Proses','WIP',FALSE),
		 ('BULK','Produk Curah','BULK_FINISHED',FALSE),
		 ('FINISHED','Produk Siap Jual','PACKAGED_FINISHED',FALSE),
		 ('HOLD','Karantina Mutu','QUARANTINE',FALSE)
		) AS v(code,name,location_type,is_default)
		ON CONFLICT(outlet_id,code) DO NOTHING;

		INSERT INTO business_financial_accounts(business_id,outlet_id,code,name,payment_method)
		SELECT o.business_id,o.id,v.code,v.name,v.method
		FROM outlets o
		CROSS JOIN (VALUES
		 ('CASH','Kas Tunai','CASH'),('QRIS','QRIS','QRIS'),('DEBIT','Kartu Debit','DEBIT')
		) AS v(code,name,method)
		ON CONFLICT(outlet_id,code) DO NOTHING;

		INSERT INTO outlet_members(outlet_id,user_id,role,is_active)
		SELECT u.outlet_id,u.id,CASE WHEN u.role='CASHIER' THEN 'CASHIER' ELSE 'MANAGER' END,TRUE
		FROM users u WHERE u.outlet_id IS NOT NULL AND u.deleted_at IS NULL
		  AND u.role IN ('OWNER','CASHIER')
		ON CONFLICT(outlet_id,user_id) DO NOTHING;
	`)
	return err
}
