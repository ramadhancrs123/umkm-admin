package handler

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neuralforgeio/internal/auth"
	"github.com/neuralforgeio/internal/db"
	"github.com/neuralforgeio/internal/middleware"
)

// Opt-in integration suite. UMKM_IT_DATABASE_URL must point to a disposable
// PostgreSQL database with the backend schema already migrated.
func TestManufacturingDatabaseIntegration(t *testing.T) {
	dsn := os.Getenv("UMKM_IT_DATABASE_URL")
	if dsn == "" {
		t.Skip("set UMKM_IT_DATABASE_URL to a dedicated disposable database")
	}
	ctx := context.Background()
	pool, err := openIntegrationPool(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	oldPool := db.Pool
	db.Pool = pool
	defer func() { db.Pool = oldPool; pool.Close() }()

	oldSecret, hadSecret := os.LookupEnv("JWT_SECRET")
	_ = os.Setenv("JWT_SECRET", "umkm-manufacturing-integration-test-secret")
	defer func() {
		if hadSecret {
			_ = os.Setenv("JWT_SECRET", oldSecret)
		} else {
			_ = os.Unsetenv("JWT_SECRET")
		}
	}()

	f := newIntegrationFixture(t, ctx)
	defer f.cleanup(t)

	ownerToken, err := auth.GenerateToken(f.ownerID, "IT Owner", f.ownerEmail, "OWNER")
	if err != nil {
		t.Fatal(err)
	}
	productionToken, err := auth.GenerateToken(f.productionID, "IT Production", f.productionEmail, "CASHIER")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("production role defaults and explicit permission override", func(t *testing.T) {
		allowed := routePermissionCheck(t, productionToken, f.outletID, "production.start")
		if allowed.Code != http.StatusNoContent {
			t.Fatalf("production.start should be allowed by production role: %d %s", allowed.Code, allowed.Body.String())
		}
		denied := routePermissionCheck(t, productionToken, f.outletID, "inventory.manage")
		if denied.Code != http.StatusForbidden {
			t.Fatalf("inventory.manage should be denied by default: %d %s", denied.Code, denied.Body.String())
		}

		r := chi.NewRouter()
		r.Use(middleware.RequireAuth)
		r.Put("/outlets/{id}/members/{user_id}/permissions", ManufacturingSetMemberPermissions)
		path := fmt.Sprintf("/outlets/%d/members/%d/permissions", f.outletID, f.productionID)
		body := []byte("{\"permissions\":[{\"permission_key\":\"inventory.manage\",\"is_allowed\":true},{\"permission_key\":\"sales.view_cost\",\"is_allowed\":true}]}")
		req := httptest.NewRequest(http.MethodPut, path, bytesReader(body))
		req.Header.Set("Authorization", "Bearer "+ownerToken)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("owner could not set member permission: %d %s", res.Code, res.Body.String())
		}

		granted := routePermissionCheck(t, productionToken, f.outletID, "inventory.manage")
		if granted.Code != http.StatusNoContent {
			t.Fatalf("explicit permission override should grant inventory.manage: %d %s", granted.Code, granted.Body.String())
		}
		assertIntegrationInt(t, ctx, "SELECT count(*) FROM outlet_member_permissions WHERE user_id=$1 AND permission_key='sales.view_cost' AND is_allowed=TRUE", f.productionID, 1)
	})

	t.Run("refund restores stock and reverses cash atomically once", func(t *testing.T) {
		transactionID, itemID := f.createSale(t, 2, 4000)
		path := fmt.Sprintf("/transactions/%d/refund?outlet_id=%d", transactionID, f.outletID)
		body := []byte(fmt.Sprintf("{\"reason\":\"integration refund\",\"items\":[{\"transaction_item_id\":%d,\"disposition\":\"RESTOCK\"}]}", itemID))
		res := refundRequest(t, ownerToken, path, body)
		if res.Code != http.StatusOK {
			t.Fatalf("refund failed: %d %s", res.Code, res.Body.String())
		}

		assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", f.productID, 5)
		assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 500000)
		assertIntegrationString(t, ctx, "SELECT status FROM transactions WHERE id=$1", transactionID, "REFUNDED")
		assertIntegrationInt(t, ctx, "SELECT count(*) FROM business_financial_movements WHERE source_type='TRANSACTION' AND source_id=$1 AND movement_type='POS_REFUND' AND direction='OUT'", transactionID, 1)
		assertIntegrationInt(t, ctx, "SELECT count(*) FROM transaction_returns WHERE transaction_id=$1", transactionID, 1)
		assertIntegrationString(t, ctx, "SELECT disposition FROM transaction_return_items i JOIN transaction_returns r ON r.id=i.transaction_return_id WHERE r.transaction_id=$1", transactionID, "RESTOCK")

		replay := refundRequest(t, ownerToken, path, body)
		if replay.Code != http.StatusConflict {
			t.Fatalf("duplicate refund must conflict: %d %s", replay.Code, replay.Body.String())
		}
		assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", f.productID, 5)
		assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 500000)
		assertIntegrationInt(t, ctx, "SELECT count(*) FROM business_financial_movements WHERE source_type='TRANSACTION' AND source_id=$1 AND movement_type='POS_REFUND' AND direction='OUT'", transactionID, 1)
	})

	t.Run("quarantine refund never returns goods to sellable stock", func(t *testing.T) {
		transactionID, itemID := f.createSale(t, 1, 2000)
		path := fmt.Sprintf("/transactions/%d/refund?outlet_id=%d", transactionID, f.outletID)
		body := []byte(fmt.Sprintf("{\"reason\":\"awaiting inspection\",\"items\":[{\"transaction_item_id\":%d,\"disposition\":\"QUARANTINE\"}]}", itemID))
		res := refundRequest(t, ownerToken, path, body)
		if res.Code != http.StatusOK {
			t.Fatalf("quarantine refund failed: %d %s", res.Code, res.Body.String())
		}
		assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", f.productID, 4)
		assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 500000)
		assertIntegrationString(t, ctx, "SELECT disposition FROM transaction_return_items i JOIN transaction_returns r ON r.id=i.transaction_return_id WHERE r.transaction_id=$1", transactionID, "QUARANTINE")
		assertIntegrationInt(t, ctx, "SELECT count(*) FROM stock_movements WHERE transaction_id=$1 AND type='IN'", transactionID, 0)
	})
}

type integrationFixture struct {
	ctx                                                                                        context.Context
	ownerID, productionID, businessID, outletID, destinationOutletID, productID, cashAccountID int64
	ownerEmail, productionEmail                                                                string
	transactionIDs                                                                             []int64
}

func newIntegrationFixture(t *testing.T, ctx context.Context) *integrationFixture {
	t.Helper()
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	f := &integrationFixture{ctx: ctx, ownerEmail: "it-owner-" + suffix + "@example.test", productionEmail: "it-production-" + suffix + "@example.test"}
	q := func(sql string, args ...any) error { _, e := db.Pool.Exec(ctx, sql, args...); return e }
	if err := db.Pool.QueryRow(ctx, "INSERT INTO users(name,email,password_hash,role,is_active) VALUES('IT Owner',$1,'unused','OWNER',TRUE) RETURNING id", f.ownerEmail).Scan(&f.ownerID); err != nil {
		t.Fatalf("create IT owner: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO users(name,email,password_hash,role,is_active) VALUES('IT Production',$1,'unused','CASHIER',TRUE) RETURNING id", f.productionEmail).Scan(&f.productionID); err != nil {
		t.Fatalf("create IT production user: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO businesses(name,owner_user_id,status) VALUES($1,$2,'ACTIVE') RETURNING id", "IT Business "+suffix, f.ownerID).Scan(&f.businessID); err != nil {
		t.Fatalf("create IT business: %v", err)
	}
	if err := q("INSERT INTO business_members(business_id,user_id,role,is_active) VALUES($1,$2,'OWNER',TRUE)", f.businessID, f.ownerID); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO outlets(name,business_id,is_active) VALUES($1,$2,TRUE) RETURNING id", "IT Outlet "+suffix, f.businessID).Scan(&f.outletID); err != nil {
		t.Fatalf("create IT outlet: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO outlets(name,business_id,is_active) VALUES($1,$2,TRUE) RETURNING id", "IT Destination "+suffix, f.businessID).Scan(&f.destinationOutletID); err != nil {
		t.Fatalf("create IT destination outlet: %v", err)
	}
	if err := q("UPDATE users SET outlet_id=$1 WHERE id IN ($2,$3)", f.outletID, f.ownerID, f.productionID); err != nil {
		t.Fatal(err)
	}
	if err := q("INSERT INTO outlet_members(outlet_id,user_id,role,is_active) VALUES($1,$2,'PRODUCTION',TRUE)", f.outletID, f.productionID); err != nil {
		t.Fatal(err)
	}

	locations := []struct {
		code, kind string
		def        bool
	}{
		{"RAW", "RAW_MATERIAL", true}, {"PROD", "PRODUCTION", false}, {"WIP", "WIP", false},
		{"BULK", "BULK_FINISHED", false}, {"PACK", "PACKAGED_FINISHED", false}, {"HOLD", "QUARANTINE", false},
	}
	for _, loc := range locations {
		if err := q("INSERT INTO inventory_locations(business_id,outlet_id,code,name,location_type,is_default,is_active) VALUES($1,$2,$3,$4,$5,$6,TRUE)",
			f.businessID, f.outletID, loc.code+"-"+suffix, loc.kind, loc.kind, loc.def); err != nil {
			t.Fatalf("create %s location: %v", loc.kind, err)
		}
	}
	for _, loc := range locations {
		if err := q("INSERT INTO inventory_locations(business_id,outlet_id,code,name,location_type,is_default,is_active) VALUES($1,$2,$3,$4,$5,$6,TRUE)",
			f.businessID, f.destinationOutletID, "DEST-"+loc.code+"-"+suffix, loc.kind, loc.kind, loc.def); err != nil {
			t.Fatalf("create destination %s location: %v", loc.kind, err)
		}
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO business_financial_accounts(business_id,outlet_id,code,name,payment_method,current_balance) VALUES($1,$2,$3,'IT Cash','CASH',500000) RETURNING id",
		f.businessID, f.outletID, "CASH-"+suffix).Scan(&f.cashAccountID); err != nil {
		t.Fatalf("create IT cash account: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO products(name,category,price,cost,stock,min_stock,unit,is_active,outlet_id) VALUES($1,'Snack',2000,1000,5,0,'pcs',TRUE,$2) RETURNING id",
		"IT product "+suffix, f.outletID).Scan(&f.productID); err != nil {
		t.Fatalf("create IT product: %v", err)
	}
	return f
}

func (f *integrationFixture) createSale(t *testing.T, qty int, total int64) (int64, int64) {
	t.Helper()
	receipt := "IT-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	var transactionID, itemID int64
	if err := db.Pool.QueryRow(f.ctx, "INSERT INTO transactions(receipt_no,cashier_id,subtotal,discount,total,payment_method,paid_amount,change_amount,status,outlet_id) VALUES($1,$2,$3,0,$3,'CASH',$3,0,'COMPLETED',$4) RETURNING id",
		receipt, f.productionID, total, f.outletID).Scan(&transactionID); err != nil {
		t.Fatalf("create IT transaction: %v", err)
	}
	if err := db.Pool.QueryRow(f.ctx, "INSERT INTO transaction_items(transaction_id,product_id,product_name,price,qty,subtotal) VALUES($1,$2,'IT product',$3,$4,$5) RETURNING id",
		transactionID, f.productID, total/int64(qty), qty, total).Scan(&itemID); err != nil {
		t.Fatalf("create IT transaction item: %v", err)
	}
	if _, err := db.Pool.Exec(f.ctx, "UPDATE products SET stock=stock-$1 WHERE id=$2", qty, f.productID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(f.ctx, "UPDATE business_financial_accounts SET current_balance=current_balance+$1 WHERE id=$2", total, f.cashAccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(f.ctx, "INSERT INTO business_financial_movements(business_id,outlet_id,account_id,direction,movement_type,amount,source_type,source_id,reference,note,user_id) VALUES($1,$2,$3,'IN','POS_SALE',$4,'TRANSACTION',$5,$6,'IT sale',$7)",
		f.businessID, f.outletID, f.cashAccountID, total, transactionID, receipt, f.productionID); err != nil {
		t.Fatal(err)
	}
	f.transactionIDs = append(f.transactionIDs, transactionID)
	return transactionID, itemID
}

func (f *integrationFixture) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	type cleanupStatement struct {
		query string
		args  []any
	}
	outlet := []any{[]int64{f.outletID, f.destinationOutletID}}
	business := []any{f.businessID}
	users := []int64{f.ownerID, f.productionID}
	statements := []cleanupStatement{
		{"DELETE FROM transaction_returns WHERE business_id=$1", business},
		{"DELETE FROM inventory_transfer_items WHERE business_id=$1", business},
		{"DELETE FROM inventory_transfers WHERE business_id=$1", business},
		{"DELETE FROM business_financial_movements WHERE business_id=$1", business},
		{"DELETE FROM stock_movements WHERE product_id IN (SELECT id FROM products WHERE outlet_id=ANY($1))", outlet},
		{"DELETE FROM transactions WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM finished_goods_lots WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_run_checks WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_run_material_allocations WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_run_materials WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_run_costs WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_runs WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_profile_outlets WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_profile_items WHERE business_id=$1", business},
		{"DELETE FROM bulk_inventory_lots WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_batch_checks WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_batch_material_allocations WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_batch_materials WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_batch_costs WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_batches WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_recipe_items WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_recipes WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM production_experiment_measurements WHERE experiment_id IN (SELECT id FROM production_experiments WHERE outlet_id=ANY($1))", outlet},
		{"DELETE FROM production_experiments WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM products WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM packaging_profiles WHERE business_id=$1", business},
		{"DELETE FROM business_products WHERE business_id=$1", business},
		{"DELETE FROM material_stock_movements WHERE business_id=$1", business},
		{"UPDATE material_lots SET parent_lot_id=NULL WHERE business_id=$1", business},
		{"DELETE FROM material_lots WHERE business_id=$1", business},
		{"DELETE FROM material_unit_conversions WHERE business_id=$1", business},
		{"DELETE FROM material_stock_balances WHERE business_id=$1", business},
		{"DELETE FROM raw_materials WHERE business_id=$1", business},
		{"DELETE FROM outlet_member_permissions WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM outlet_members WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM business_members WHERE business_id=$1", business},
		{"DELETE FROM audit_logs WHERE user_id=ANY($1)", []any{users}},
		{"DELETE FROM business_financial_accounts WHERE outlet_id=ANY($1)", outlet},
		{"DELETE FROM inventory_locations WHERE business_id=$1", business},
	}
	for _, statement := range statements {
		if _, err := db.Pool.Exec(ctx, statement.query, statement.args...); err != nil {
			t.Errorf("cleanup failed for %q: %v", statement.query, err)
		}
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE users SET outlet_id=NULL WHERE id=ANY($1)", []int64{f.ownerID, f.productionID}); err != nil {
		t.Errorf("cleanup failed unbinding fixture users from outlet: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, "DELETE FROM outlets WHERE business_id=$1", f.businessID); err != nil {
		t.Errorf("cleanup failed deleting outlets for business %d: %v", f.businessID, err)
	}
	if _, err := db.Pool.Exec(ctx, "DELETE FROM businesses WHERE id=$1", f.businessID); err != nil {
		t.Errorf("cleanup failed deleting business %d: %v", f.businessID, err)
	}
	if _, err := db.Pool.Exec(ctx, "DELETE FROM users WHERE id=ANY($1)", []int64{f.ownerID, f.productionID}); err != nil {
		t.Errorf("cleanup failed deleting fixture users: %v", err)
	}
	for _, check := range []struct {
		table string
		id    int64
	}{
		{"outlets", f.outletID}, {"outlets", f.destinationOutletID}, {"businesses", f.businessID},
		{"users", f.ownerID}, {"users", f.productionID},
	} {
		var exists bool
		if err := db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM "+check.table+" WHERE id=$1)", check.id).Scan(&exists); err != nil {
			t.Errorf("cleanup verification for %s id=%d failed: %v", check.table, check.id, err)
		} else if exists {
			t.Errorf("cleanup left fixture row in %s id=%d", check.table, check.id)
		}
	}
}

func openIntegrationPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, dsn)
}

func routePermissionCheck(t *testing.T, token string, outletID int64, permission string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	r.Use(middleware.RequireAuth)
	r.With(RequireBusinessPermission(permission)).Get("/check", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	req := httptest.NewRequest(http.MethodGet, "/check?outlet_id="+strconv.FormatInt(outletID, 10), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}

func refundRequest(t *testing.T, token, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	r.Use(middleware.RequireAuth)
	r.Post("/transactions/{id}/refund", RefundTransaction)
	req := httptest.NewRequest(http.MethodPost, path, bytesReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}

func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

func assertIntegrationInt(t *testing.T, ctx context.Context, sql string, arg, want int64) {
	t.Helper()
	var got int64
	if err := db.Pool.QueryRow(ctx, sql, arg).Scan(&got); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	if got != want {
		t.Fatalf("query %q returned %d, want %d", sql, got, want)
	}
}
func assertIntegrationString(t *testing.T, ctx context.Context, sql string, arg int64, want string) {
	t.Helper()
	var got string
	if err := db.Pool.QueryRow(ctx, sql, arg).Scan(&got); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	if got != want {
		t.Fatalf("query %q returned %q, want %q", sql, got, want)
	}
}
