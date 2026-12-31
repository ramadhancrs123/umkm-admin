package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/neuralforgeio/internal/db"
	"github.com/neuralforgeio/internal/middleware"
)

// =====================================================================
// SCOPE OUTLET (v1.5.0) — satu penentu "outlet mana yang dimaksud" untuk
// seluruh endpoint ter-scope (produk, transaksi, antrean, refund, stok,
// laporan).
//
// Aturan:
//   DEVELOPER  -> WAJIB ?outlet_id= (konsol dev selalu per-outlet; mode
//                 maintenance frontend mengirimkannya otomatis lewat
//                 cookie dev_outlet). Parameter dari akun lain diabaikan.
//   OWNER/     -> ikatan akun dibaca SEGAR dari users.outlet_id di setiap
//   CASHIER       request (re-bind langsung berlaku tanpa login ulang).
//                 Akun era pra-multi-outlet tanpa ikatan jatuh ke outlet
//                 pertama (outlet utama) — perilaku yang sama dengan era
//                 single-outlet, tidak ada yang tiba-tiba kehilangan akses.
//
// Penegakan scoping tetap di SQL (WHERE outlet_id = ...) — helper ini
// hanya menentukan ANGKA-nya; parameter ?outlet_id dari OWNER/KASIR
// tidak pernah dipercaya.
// =====================================================================

// =====================================================================
// VARIAN SENYAP (v1.6.0) — dipakai LogAudit: menentukan outlet tempat
// aksi terjadi TANPA menulis respons error. Kegagalan resolusi tidak
// boleh membatalkan aksi utama ataupun pencatatan auditnya — audit
// tanpa outlet tetap sah (tampil "—" di konsol), bukan alasan gagal.
//
// Sumber penentu: developer (claims ada) dari ?outlet_id=; selain itu
// dari ikatan SEGAR users.outlet_id milik AKTOR — mencakup juga event
// login/pra-token (mis. auth.go Login) yang belum punya claims di
// context. Login owner/kasir tercatat di outletnya; login developer
// dan aksi konsol dev lintas outlet tercatat tanpa outlet.
// =====================================================================

func resolveAuditOutlet(r *http.Request, userID int64) (int64, bool) {
	if c := middleware.User(r); c != nil && c.Role == "DEVELOPER" {
		id, err := strconv.ParseInt(r.URL.Query().Get("outlet_id"), 10, 64)
		if err != nil || id <= 0 {
			return 0, false
		}
		return id, true
	}

	var bound *int64
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT outlet_id FROM users WHERE id = $1 AND deleted_at IS NULL`, userID,
	).Scan(&bound); err == nil && bound != nil && *bound > 0 {
		return *bound, true
	}
	return 0, false
}

func resolveScopeOutlet(w http.ResponseWriter, r *http.Request) (int64, bool) {
	c := middleware.User(r)
	if c == nil {
		Err(w, http.StatusUnauthorized, "Tidak terautentikasi")
		return 0, false
	}
	requested := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("outlet_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			Err(w, http.StatusBadRequest, "Parameter outlet_id tidak valid")
			return 0, false
		}
		requested = id
	}
	if c.Role == "DEVELOPER" {
		if requested == 0 {
			Err(w, http.StatusBadRequest, "Parameter outlet_id wajib untuk developer — pilih outlet di konsol dev")
			return 0, false
		}
		var exists bool
		if err := db.Pool.QueryRow(r.Context(),
			`SELECT EXISTS(SELECT 1 FROM outlets WHERE id=$1 AND is_active=TRUE)`, requested).Scan(&exists); err != nil || !exists {
			Err(w, http.StatusNotFound, "Outlet tidak ditemukan atau nonaktif")
			return 0, false
		}
		return requested, true
	}
	if c.Role == "OWNER" {
		var businessID int64
		if err := db.Pool.QueryRow(r.Context(),
			`SELECT b.id FROM businesses b
			 JOIN business_members bm ON bm.business_id=b.id AND bm.user_id=b.owner_user_id
			 WHERE b.owner_user_id=$1 AND bm.is_active=TRUE AND b.status='ACTIVE'
			 LIMIT 1`, c.UserID).Scan(&businessID); err != nil {
			Err(w, http.StatusForbidden, "Akun owner belum terhubung dengan bisnis aktif")
			return 0, false
		}
		if requested > 0 {
			var allowed bool
			if err := db.Pool.QueryRow(r.Context(),
				`SELECT EXISTS(SELECT 1 FROM outlets WHERE id=$1 AND business_id=$2 AND is_active=TRUE)`,
				requested, businessID).Scan(&allowed); err != nil || !allowed {
				Err(w, http.StatusForbidden, "Outlet tidak berada dalam bisnis Anda")
				return 0, false
			}
			return requested, true
		}
		var bound *int64
		if err := db.Pool.QueryRow(r.Context(),
			`SELECT outlet_id FROM users WHERE id=$1 AND deleted_at IS NULL`, c.UserID).Scan(&bound); err == nil && bound != nil && *bound > 0 {
			var allowed bool
			if err := db.Pool.QueryRow(r.Context(),
				`SELECT EXISTS(SELECT 1 FROM outlets WHERE id=$1 AND business_id=$2 AND is_active=TRUE)`,
				*bound, businessID).Scan(&allowed); err == nil && allowed {
				return *bound, true
			}
		}
		var firstID int64
		var count int
		if err := db.Pool.QueryRow(r.Context(),
			`SELECT COUNT(*), COALESCE(MIN(id),0) FROM outlets WHERE business_id=$1 AND is_active=TRUE`,
			businessID).Scan(&count, &firstID); err != nil || count == 0 {
			Err(w, http.StatusConflict, "Bisnis belum memiliki outlet aktif")
			return 0, false
		}
		if count == 1 {
			return firstID, true
		}
		Err(w, http.StatusBadRequest, "Pilih outlet aktif dengan parameter outlet_id")
		return 0, false
	}
	if requested > 0 {
		var allowed bool
		if err := db.Pool.QueryRow(r.Context(),
			`SELECT EXISTS(
			   SELECT 1 FROM users u
			   JOIN outlets o ON o.id=$2 AND o.is_active=TRUE
			   WHERE u.id=$1 AND u.deleted_at IS NULL
			     AND (u.outlet_id=o.id OR EXISTS(
			       SELECT 1 FROM outlet_members om
			       WHERE om.user_id=u.id AND om.outlet_id=o.id AND om.is_active=TRUE
			     ))
			 )`, c.UserID, requested).Scan(&allowed); err != nil || !allowed {
			Err(w, http.StatusForbidden, "Akun Anda tidak ditugaskan ke outlet tersebut")
			return 0, false
		}
		return requested, true
	}
	var bound *int64
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT outlet_id FROM users WHERE id=$1 AND deleted_at IS NULL`, c.UserID).Scan(&bound); err == nil && bound != nil && *bound > 0 {
		return *bound, true
	}
	var firstID int64
	var count int
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT COUNT(*), COALESCE(MIN(o.id),0)
		 FROM outlet_members om JOIN outlets o ON o.id=om.outlet_id
		 WHERE om.user_id=$1 AND om.is_active=TRUE AND o.is_active=TRUE`, c.UserID).Scan(&count, &firstID); err != nil || count == 0 {
		Err(w, http.StatusForbidden, "Akun belum ditugaskan ke outlet aktif")
		return 0, false
	}
	if count == 1 {
		return firstID, true
	}
	Err(w, http.StatusBadRequest, "Pilih outlet aktif dengan parameter outlet_id")
	return 0, false
}

// GET /api/v1/my/outlet — identitas outlet konteks pemanggil, SEMUA peran
// yang login. Frontend memakai ini sebagai satu-satunya pintu identitas
// outlet (nama/alamat/telepon/logo) — pengganti fallback prisma.findFirst
// era single-outlet yang selalu menjatuhkan semua orang ke outlet pertama.
func MyOutlet(w http.ResponseWriter, r *http.Request) {
	id, ok := resolveScopeOutlet(w, r)
	if !ok {
		return
	}
	o, err := loadOutlet(r.Context(), id)
	if err != nil {
		Err(w, http.StatusNotFound, "Outlet tidak ditemukan")
		return
	}
	OK(w, o)
}
