package handler

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/neuralforgeio/internal/db"
	"github.com/neuralforgeio/internal/middleware"
)

var manufacturingPermissionKeys = []string{
	"inventory.view", "inventory.manage", "inventory.receive", "inventory.transfer",
	"recipe.view", "recipe.manage", "recipe.approve",
	"production.view", "production.create", "production.start", "production.complete", "production.qc", "production.release",
	"packaging.view", "packaging.manage", "packaging.execute", "packaging.release",
	"sales.view_cost", "sales.view_lots", "sales.select_batch",
	"pos.sell", "pos.discount", "pos.refund",
}

func isAssignableManufacturingPermission(key string) bool {
	for _, candidate := range manufacturingPermissionKeys {
		if candidate == key {
			return true
		}
	}
	return false
}

func defaultBusinessPermission(role, key string) bool {
	switch role {
	case "MANAGER":
		switch key {
		case "inventory.view", "inventory.manage", "inventory.receive", "inventory.adjust", "inventory.transfer",
			"recipe.view", "recipe.manage", "recipe.approve",
			"production.view", "production.create", "production.start", "production.complete", "production.qc", "production.release",
			"packaging.view", "packaging.manage", "packaging.execute", "packaging.release",
			"sales.view_lots", "sales.select_batch", "pos.sell":
			return true
		}
		return false
	case "PRODUCTION":
		switch key {
		case "inventory.view", "recipe.view", "production.view", "production.create", "production.start", "production.complete", "production.qc", "packaging.view", "packaging.execute":
			return true
		}
	case "CASHIER":
		return key == "pos.sell" || key == "sales.view_lots"
	}
	return false
}

func userHasBusinessPermission(ctx context.Context, userID int64, globalRole string, outletID int64, key string) (bool, error) {
	if globalRole == "OWNER" || globalRole == "DEVELOPER" {
		return true, nil
	}
	var role *string
	err := db.Pool.QueryRow(ctx,
		"SELECT COALESCE((SELECT role FROM outlet_members WHERE outlet_id=$1 AND user_id=$2 AND is_active=TRUE), CASE WHEN outlet_id=$1 THEN users.role ELSE NULL END) FROM users WHERE id=$2 AND deleted_at IS NULL",
		outletID, userID).Scan(&role)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var allowed bool
	err = db.Pool.QueryRow(ctx,
		"SELECT is_allowed FROM outlet_member_permissions WHERE outlet_id=$1 AND user_id=$2 AND permission_key=$3",
		outletID, userID, key).Scan(&allowed)
	if err == nil {
		return allowed, nil
	}
	if err != pgx.ErrNoRows {
		return false, err
	}
	if role == nil {
		return false, nil
	}
	return defaultBusinessPermission(strings.ToUpper(*role), key), nil
}

func RequireBusinessPermission(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := middleware.User(r)
			if user == nil {
				Err(w, http.StatusUnauthorized, "Tidak terautentikasi")
				return
			}
			outletID, ok := resolveScopeOutlet(w, r)
			if !ok {
				return
			}
			allowed, err := userHasBusinessPermission(r.Context(), user.UserID, user.Role, outletID, key)
			if err != nil {
				Err(w, http.StatusInternalServerError, "Gagal memverifikasi hak akses")
				return
			}
			if !allowed {
				Err(w, http.StatusForbidden, "Akses tidak diizinkan untuk tindakan ini")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type memberPermission struct {
	PermissionKey string `json:"permission_key"`
	IsAllowed     *bool  `json:"is_allowed"`
	Effective     bool   `json:"effective"`
	Source        string `json:"source"`
}
type memberPermissionResponse struct {
	OutletID    int64              `json:"outlet_id"`
	UserID      int64              `json:"user_id"`
	Role        string             `json:"role"`
	Permissions []memberPermission `json:"permissions"`
}
type memberPermissionPayload struct {
	Permissions []struct {
		PermissionKey string `json:"permission_key"`
		IsAllowed     *bool  `json:"is_allowed"`
	} `json:"permissions"`
}

func memberPermissionScope(w http.ResponseWriter, r *http.Request) (int64, int64, string, bool) {
	actor := middleware.User(r)
	if actor == nil {
		Err(w, 401, "Tidak terautentikasi")
		return 0, 0, "", false
	}
	outletID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || outletID <= 0 {
		Err(w, 400, "ID outlet tidak valid")
		return 0, 0, "", false
	}
	targetID, err := strconv.ParseInt(chi.URLParam(r, "user_id"), 10, 64)
	if err != nil || targetID <= 0 {
		Err(w, 400, "ID pengguna tidak valid")
		return 0, 0, "", false
	}
	var allowed bool
	if actor.Role == "DEVELOPER" {
		err = db.Pool.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM outlets WHERE id=$1 AND is_active=TRUE)", outletID).Scan(&allowed)
	} else {
		err = db.Pool.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM outlets o JOIN businesses b ON b.id=o.business_id JOIN business_members bm ON bm.business_id=b.id AND bm.user_id=b.owner_user_id WHERE o.id=$1 AND o.is_active=TRUE AND b.owner_user_id=$2 AND b.status='ACTIVE' AND bm.is_active=TRUE)", outletID, actor.UserID).Scan(&allowed)
	}
	if err != nil {
		Err(w, 500, "Gagal memvalidasi outlet")
		return 0, 0, "", false
	}
	if !allowed {
		Err(w, 403, "Outlet bukan bagian dari bisnis yang Anda kelola")
		return 0, 0, "", false
	}
	var role *string
	err = db.Pool.QueryRow(r.Context(), "SELECT COALESCE((SELECT role FROM outlet_members WHERE outlet_id=$1 AND user_id=$2 AND is_active=TRUE), CASE WHEN outlet_id=$1 THEN users.role ELSE NULL END) FROM users WHERE id=$2 AND deleted_at IS NULL", outletID, targetID).Scan(&role)
	if err != nil || role == nil {
		Err(w, 404, "Pengguna tidak ditugaskan ke outlet ini")
		return 0, 0, "", false
	}
	return outletID, targetID, strings.ToUpper(*role), true
}

func ManufacturingListMemberPermissions(w http.ResponseWriter, r *http.Request) {
	outletID, userID, role, ok := memberPermissionScope(w, r)
	if !ok {
		return
	}
	keys := append([]string(nil), manufacturingPermissionKeys...)
	sort.Strings(keys)
	result := make([]memberPermission, 0, len(keys))
	for _, key := range keys {
		var override bool
		err := db.Pool.QueryRow(r.Context(), "SELECT is_allowed FROM outlet_member_permissions WHERE outlet_id=$1 AND user_id=$2 AND permission_key=$3", outletID, userID, key).Scan(&override)
		entry := memberPermission{PermissionKey: key}
		if err == nil {
			entry.IsAllowed = &override
			entry.Effective = override
			entry.Source = "override"
		} else if err == pgx.ErrNoRows {
			entry.Effective = defaultBusinessPermission(role, key)
			entry.Source = "role_default"
		} else {
			Err(w, 500, "Gagal membaca hak akses")
			return
		}
		result = append(result, entry)
	}
	OK(w, memberPermissionResponse{OutletID: outletID, UserID: userID, Role: role, Permissions: result})
}

func ManufacturingSetMemberPermissions(w http.ResponseWriter, r *http.Request) {
	outletID, userID, _, ok := memberPermissionScope(w, r)
	if !ok {
		return
	}
	var payload memberPermissionPayload
	if err := Decode(r, &payload); err != nil || len(payload.Permissions) == 0 || len(payload.Permissions) > len(manufacturingPermissionKeys) {
		Err(w, 400, "Daftar hak akses tidak valid")
		return
	}
	allowedKeys := map[string]bool{}
	for _, key := range manufacturingPermissionKeys {
		allowedKeys[key] = true
	}
	seen := map[string]bool{}
	tx, err := db.Pool.Begin(r.Context())
	if err != nil {
		Err(w, 500, "Gagal memulai perubahan hak akses")
		return
	}
	defer tx.Rollback(r.Context())
	for _, item := range payload.Permissions {
		key := strings.TrimSpace(item.PermissionKey)
		if !allowedKeys[key] || seen[key] {
			Err(w, 400, "Hak akses tidak dikenal atau dikirim berulang")
			return
		}
		seen[key] = true
		if item.IsAllowed == nil {
			_, err = tx.Exec(r.Context(), "DELETE FROM outlet_member_permissions WHERE outlet_id=$1 AND user_id=$2 AND permission_key=$3", outletID, userID, key)
		} else {
			_, err = tx.Exec(r.Context(), "INSERT INTO outlet_member_permissions(outlet_id,user_id,permission_key,is_allowed,granted_by) VALUES($1,$2,$3,$4,$5) ON CONFLICT(outlet_id,user_id,permission_key) DO UPDATE SET is_allowed=EXCLUDED.is_allowed,granted_by=EXCLUDED.granted_by,updated_at=NOW()", outletID, userID, key, *item.IsAllowed, middleware.User(r).UserID)
		}
		if err != nil {
			Err(w, 500, "Gagal menyimpan hak akses")
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		Err(w, 500, "Gagal menyelesaikan perubahan hak akses")
		return
	}
	LogAudit(r, middleware.User(r).UserID, "OUTLET_MEMBER_PERMISSIONS_UPDATE", "user", userID, "hak akses outlet diperbarui")
	q := r.URL.Query()
	q.Set("outlet_id", strconv.FormatInt(outletID, 10))
	u := *r.URL
	u.RawQuery = q.Encode()
	r2 := r.Clone(r.Context())
	r2.URL = &u
	ManufacturingListMemberPermissions(w, r2)
}
