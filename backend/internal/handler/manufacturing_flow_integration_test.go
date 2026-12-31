package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/neuralforgeio/internal/auth"
	"github.com/neuralforgeio/internal/db"
	"github.com/neuralforgeio/internal/middleware"
	"github.com/shopspring/decimal"
)

// Opt-in, isolated full workflow test. UMKM_IT_DATABASE_URL must target a
// disposable PostgreSQL database with the backend schema already migrated.
func TestManufacturingFlowEndToEndIntegration(t *testing.T) {
	dsn := os.Getenv("UMKM_IT_DATABASE_URL")
	if dsn == "" {
		t.Skip("set UMKM_IT_DATABASE_URL to a dedicated disposable database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, err := openIntegrationPool(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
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
	outletQ := "?outlet_id=" + strconv.FormatInt(f.outletID, 10)
	destinationQ := "?outlet_id=" + strconv.FormatInt(f.destinationOutletID, 10)

	// Business owner may select any outlet in their own tenant, while an
	// assigned outlet member must be denied access to another outlet.
	if got := routePermissionCheck(t, ownerToken, f.destinationOutletID, "inventory.view").Code; got != http.StatusNoContent {
		t.Fatalf("owner should access another outlet in the same business: %d", got)
	}
	if got := routePermissionCheck(t, productionToken, f.destinationOutletID, "inventory.view").Code; got != http.StatusForbidden {
		t.Fatalf("production member must not access an outlet without assignment: %d", got)
	}
	if got := routePermissionCheck(t, productionToken, f.outletID, "recipe.view").Code; got != http.StatusNoContent {
		t.Fatalf("production member should read recipes in assigned outlet: %d", got)
	}
	if got := routePermissionCheck(t, productionToken, f.outletID, "inventory.receive").Code; got != http.StatusForbidden {
		t.Fatalf("production member should not receive purchases by default: %d", got)
	}

	// A second tenant is created only inside the disposable test database.
	// Even a known outlet ID must not be enough for cross-business access.
	foreignEmail := "it-foreign-" + strconv.FormatInt(time.Now().UnixNano(), 10) + "@example.test"
	var foreignUserID, foreignBusinessID, foreignOutletID int64
	if err := db.Pool.QueryRow(ctx, "INSERT INTO users(name,email,password_hash,role,is_active) VALUES('IT Foreign Owner',$1,'unused','OWNER',TRUE) RETURNING id", foreignEmail).Scan(&foreignUserID); err != nil {
		t.Fatalf("create foreign owner: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO businesses(name,owner_user_id,status) VALUES($1,$2,'ACTIVE') RETURNING id", "IT Foreign Business "+foreignEmail, foreignUserID).Scan(&foreignBusinessID); err != nil {
		t.Fatalf("create foreign business: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO business_members(business_id,user_id,role,is_active) VALUES($1,$2,'OWNER',TRUE)", foreignBusinessID, foreignUserID); err != nil {
		t.Fatalf("create foreign owner membership: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, "INSERT INTO outlets(name,business_id,is_active) VALUES('IT Foreign Outlet',$1,TRUE) RETURNING id", foreignBusinessID).Scan(&foreignOutletID); err != nil {
		t.Fatalf("create foreign outlet: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = db.Pool.Exec(cleanupCtx, "DELETE FROM outlets WHERE id=$1", foreignOutletID)
		_, _ = db.Pool.Exec(cleanupCtx, "DELETE FROM business_members WHERE business_id=$1", foreignBusinessID)
		_, _ = db.Pool.Exec(cleanupCtx, "DELETE FROM businesses WHERE id=$1", foreignBusinessID)
		_, _ = db.Pool.Exec(cleanupCtx, "DELETE FROM users WHERE id=$1", foreignUserID)
	}()
	if got := routePermissionCheck(t, ownerToken, foreignOutletID, "inventory.view").Code; got != http.StatusForbidden {
		t.Fatalf("owner must not access another business even with a known outlet ID: %d", got)
	}
	foreignOutletQuery := "?outlet_id=" + strconv.FormatInt(foreignOutletID, 10)
	foreignList := e2eCallRaw(t, ownerToken, http.MethodGet, "/manufacturing/materials"+foreignOutletQuery,
		"/manufacturing/materials", nil, ManufacturingListMaterials)
	if foreignList.Code != http.StatusForbidden {
		t.Fatalf("manufacturing material API must reject cross-business outlet: %d %s", foreignList.Code, foreignList.Body.String())
	}

	// Categories are business-scoped master data; duplicate names resolve
	// case-insensitively and a material keeps its category relation.
	categoryList := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/material-categories"+outletQ,
		"/manufacturing/material-categories", nil, ManufacturingListMaterialCategories)
	var categories []struct {
		ID            int64  `json:"id"`
		Name          string `json:"name"`
		MaterialCount int    `json:"material_count"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, categoryList), &categories); err != nil || len(categories) < 4 {
		t.Fatalf("default material categories missing: %s (%v)", categoryList.Body.String(), err)
	}
	categoryName := "IT Bahan Cair"
	createdCategory := e2eCallOK(t, ownerToken, http.MethodPost, "/manufacturing/material-categories"+outletQ,
		"/manufacturing/material-categories", map[string]any{"name": categoryName}, ManufacturingCreateMaterialCategory)
	categoryID := e2eDataID(t, createdCategory, "id")
	duplicateCategory := e2eCallOK(t, ownerToken, http.MethodPost, "/manufacturing/material-categories"+outletQ,
		"/manufacturing/material-categories", map[string]any{"name": "it bahan cair"}, ManufacturingCreateMaterialCategory)
	if e2eDataID(t, duplicateCategory, "id") != categoryID {
		t.Fatalf("duplicate category should resolve to the same ID: %s", duplicateCategory.Body.String())
	}
	categoryMaterialCode := "IT-CAT-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	categoryMaterial := e2eCallOK(t, ownerToken, http.MethodPost, "/manufacturing/materials"+outletQ,
		"/manufacturing/materials", map[string]any{
			"code": categoryMaterialCode, "name": "IT Bahan dengan kategori", "category_id": categoryID,
			"dimension": "VOLUME", "base_unit_code": "ml", "min_stock": "0", "is_packaging_material": false,
		}, ManufacturingCreateMaterial)
	categoryMaterialID := e2eDataID(t, categoryMaterial, "id")
	categoryMaterialList := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/materials"+outletQ,
		"/manufacturing/materials", nil, ManufacturingListMaterials)
	var categoryMaterialRows []struct {
		ID         int64  `json:"id"`
		CategoryID int64  `json:"category_id"`
		Category   string `json:"category"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, categoryMaterialList), &categoryMaterialRows); err != nil {
		t.Fatalf("decode categorized materials: %v", err)
	}
	foundCategoryMaterial := false
	for _, row := range categoryMaterialRows {
		if row.ID == categoryMaterialID {
			foundCategoryMaterial = row.CategoryID == categoryID && row.Category == categoryName
		}
	}
	if !foundCategoryMaterial {
		t.Fatalf("material category relation was not returned by the list API: %s", categoryMaterialList.Body.String())
	}

	// Supplier and supplier-lot metadata are optional; the system generates
	// an internal lot code and still normalizes the selected purchase unit.
	optionalReceipt := e2eCallOK(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/manufacturing/materials/%d/receive%s", categoryMaterialID, outletQ),
		"/manufacturing/materials/{id}/receive", map[string]any{
			"quantity": "2", "unit_code": "L", "total_cost": 35000,
		}, ManufacturingReceiveMaterial)
	optionalReceiptData := e2eData(t, optionalReceipt)
	optionalLotID := e2eJSONInt64(t, optionalReceiptData, "lot_id")
	var optionalLotCode, supplierName, supplierLot, lotNote, receivedBaseQty string
	if err := db.Pool.QueryRow(ctx, `
		SELECT lot_code,supplier_name,supplier_lot_code,note,received_qty::text
		FROM material_lots WHERE id=$1
	`, optionalLotID).Scan(&optionalLotCode, &supplierName, &supplierLot, &lotNote, &receivedBaseQty); err != nil {
		t.Fatalf("read receipt without supplier metadata: %v", err)
	}
	if optionalLotCode == "" || supplierName != "" || supplierLot != "" || lotNote != "" || receivedBaseQty != "2000.000000" {
		t.Fatalf("optional receipt metadata or liter normalization incorrect: lot=%q supplier=%q supplierLot=%q note=%q baseQty=%q",
			optionalLotCode, supplierName, supplierLot, lotNote, receivedBaseQty)
	}

	soyID := e2eCreateMaterial(t, ownerToken, outletQ, "SOY", "Kedelai kering IT", "MASS", "g", false)
	sagoID := e2eCreateMaterial(t, ownerToken, outletQ, "SAGO", "Pati sagu IT", "MASS", "g", false)
	pouchID := e2eCreateMaterial(t, ownerToken, outletQ, "POUCH", "Pouch kemasan IT", "COUNT", "pcs", true)
	seasoningID := e2eCreateMaterial(t, ownerToken, outletQ, "SEASONING", "Bumbu balado IT", "MASS", "g", false)
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/materials/%d/conversions%s", soyID, outletQ),
		"/manufacturing/materials/{id}/conversions",
		map[string]any{"unit_code": "kg", "quantity_in_base": "1000", "label": "1 kg = 1000 g"},
		ManufacturingCreateMaterialConversion)
	wrongDimension := e2eCallRaw(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/materials/%d/conversions%s", soyID, outletQ),
		"/manufacturing/materials/{id}/conversions",
		map[string]any{"unit_code": "L", "quantity_in_base": "1000", "label": "invalid kg to liter conversion"},
		ManufacturingCreateMaterialConversion)
	if wrongDimension.Code != http.StatusBadRequest {
		t.Fatalf("mass material must reject a volume conversion, got %d: %s", wrongDimension.Code, wrongDimension.Body.String())
	}
	e2eReceiveMaterial(t, ownerToken, outletQ, soyID, "2", "kg", 30000, f.cashAccountID)
	e2eReceiveMaterial(t, ownerToken, outletQ, sagoID, "1000", "g", 8000, f.cashAccountID)
	e2eReceiveMaterial(t, ownerToken, outletQ, pouchID, "20", "pcs", 4000, f.cashAccountID)
	materialLotsResponse := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/material-lots"+outletQ,
		"/manufacturing/material-lots", nil, ManufacturingListMaterialLots)
	var materialLotsEnvelope struct {
		Data []struct {
			MaterialID int64  `json:"material_id"`
			UnitCode   string `json:"unit_code"`
			OnHand     string `json:"on_hand_qty"`
		} `json:"data"`
	}
	if err := json.Unmarshal(materialLotsResponse.Body.Bytes(), &materialLotsEnvelope); err != nil {
		t.Fatalf("decode material-lots API: %v (%s)", err, materialLotsResponse.Body.String())
	}
	foundSoyLot := false
	for _, lot := range materialLotsEnvelope.Data {
		if lot.MaterialID == soyID && lot.UnitCode == "g" && lot.OnHand == "2000.000000" {
			foundSoyLot = true
		}
	}
	if !foundSoyLot {
		t.Fatalf("material-lots API omitted normalized soybean lot: %+v", materialLotsEnvelope.Data)
	}
	var sourceSoyLotID int64
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM material_lots WHERE outlet_id=$1 AND material_id=$2 ORDER BY id LIMIT 1", f.outletID, soyID).Scan(&sourceSoyLotID); err != nil {
		t.Fatalf("find source soybean lot for transfer: %v", err)
	}
	transferID := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/transfers"+outletQ,
		"/manufacturing/transfers", ManufacturingCreateTransfer,
		map[string]any{
			"destination_outlet_id": f.destinationOutletID,
			"note":                  "E2E inter-outlet traceability test",
			"items": []map[string]any{{
				"item_type": "MATERIAL", "material_lot_id": sourceSoyLotID, "quantity": "100",
			}},
		})
	// A source outlet cannot receive its own outbound transfer.
	wrongOutletReceive := e2eCallRaw(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/manufacturing/transfers/%d/receive%s", transferID, outletQ),
		"/manufacturing/transfers/{id}/receive", nil, ManufacturingReceiveTransfer)
	if wrongOutletReceive.Code != http.StatusForbidden {
		t.Fatalf("source outlet must not receive its own transfer; got %d: %s", wrongOutletReceive.Code, wrongOutletReceive.Body.String())
	}
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/manufacturing/transfers/%d/ship%s", transferID, outletQ),
		"/manufacturing/transfers/{id}/ship", nil, ManufacturingShipTransfer)
	var materialTransferItemID int64
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM inventory_transfer_items WHERE transfer_id=$1", transferID).Scan(&materialTransferItemID); err != nil {
		t.Fatalf("find material transfer item: %v", err)
	}
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/manufacturing/transfers/%d/receive%s", transferID, destinationQ),
		"/manufacturing/transfers/{id}/receive",
		map[string]any{"items": []map[string]any{{
			"transfer_item_id": materialTransferItemID, "received_qty": "80",
			"damaged_qty": "10", "note": "10 g rusak dan 10 g tidak diterima saat pengiriman",
		}}}, ManufacturingReceiveTransfer)
	assertMaterialBalance(t, ctx, f, soyID, "RAW_MATERIAL", "1900")
	assertMaterialBalanceAtOutlet(t, ctx, f.businessID, f.destinationOutletID, soyID, "RAW_MATERIAL", "80")
	var destinationHoldLocationID int64
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM inventory_locations WHERE outlet_id=$1 AND location_type='QUARANTINE' ORDER BY id LIMIT 1", f.destinationOutletID).Scan(&destinationHoldLocationID); err != nil {
		t.Fatalf("find destination quarantine location: %v", err)
	}
	var quarantineQty int64
	if err := db.Pool.QueryRow(ctx, "SELECT on_hand_qty::bigint FROM material_stock_balances WHERE outlet_id=$1 AND location_id=$2 AND material_id=$3", f.destinationOutletID, destinationHoldLocationID, soyID).Scan(&quarantineQty); err != nil || quarantineQty != 10 {
		t.Fatalf("quarantine balance should contain 10 g damaged material, got %d (%v)", quarantineQty, err)
	}
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM material_lots WHERE outlet_id=$1 AND material_id=$2 AND parent_lot_id=$3 AND location_id=$4 AND on_hand_qty=10", 1, f.destinationOutletID, soyID, sourceSoyLotID, destinationHoldLocationID)
	assertIntegrationString(t, ctx, "SELECT status FROM inventory_transfers WHERE id=$1", transferID, "RECEIVED")
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM inventory_transfer_items WHERE transfer_id=$1 AND received_qty=80 AND damaged_qty=10 AND short_qty=10 AND received_note LIKE '%rusak%'", 1, transferID)
	transferDetail := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/transfers/%d%s", transferID, destinationQ),
		"/manufacturing/transfers/{id}", nil, ManufacturingGetTransfer)
	transferDetailData := e2eData(t, transferDetail)
	var transferDetailItems []map[string]json.RawMessage
	if err := json.Unmarshal(transferDetailData["items"], &transferDetailItems); err != nil || len(transferDetailItems) != 1 {
		t.Fatalf("transfer detail did not return one item: %s (%v)", transferDetail.Body.String(), err)
	}
	var transferDetailDamaged, transferDetailShort string
	_ = json.Unmarshal(transferDetailItems[0]["damaged_qty"], &transferDetailDamaged)
	_ = json.Unmarshal(transferDetailItems[0]["short_qty"], &transferDetailShort)
	if transferDetailDamaged != "10.000000" || transferDetailShort != "10.000000" {
		t.Fatalf("transfer detail lost discrepancy fields: damaged=%s short=%s", transferDetailDamaged, transferDetailShort)
	}
	var transferUnit string
	if err := json.Unmarshal(transferDetailItems[0]["unit_code"], &transferUnit); err != nil || transferUnit != "g" {
		t.Fatalf("transfer detail must include the raw-material base unit g, got %q (%v)", transferUnit, err)
	}
	operatorTransferDetail := e2eCallOK(t, productionToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/transfers/%d%s", transferID, outletQ),
		"/manufacturing/transfers/{id}", nil, ManufacturingGetTransfer)
	operatorTransferData := e2eData(t, operatorTransferDetail)
	var operatorTransferItems []map[string]json.RawMessage
	if err := json.Unmarshal(operatorTransferData["items"], &operatorTransferItems); err != nil || len(operatorTransferItems) != 1 {
		t.Fatalf("operator transfer detail malformed: %s (%v)", operatorTransferDetail.Body.String(), err)
	}
	if _, exists := operatorTransferItems[0]["unit_cost_snapshot"]; exists {
		t.Fatal("production role can see unit HPP through transfer detail")
	}
	assertIntegrationInt(t, ctx, "SELECT count(*) FROM business_financial_movements WHERE source_type='INVENTORY_TRANSFER' AND source_id=$1", transferID, 0)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 458000)
	assertMaterialBalance(t, ctx, f, sagoID, "RAW_MATERIAL", "1000")
	assertMaterialBalance(t, ctx, f, pouchID, "RAW_MATERIAL", "20")
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 458000)
	// Seasoning stock is seeded without a cash payment so the unrelated cash-ledger fixture remains stable.
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/materials/%d/receive%s", seasoningID, outletQ),
		"/manufacturing/materials/{id}/receive", map[string]any{
			"quantity": "100", "unit_code": "g", "total_cost": 5000,
			"supplier_name": "Integration seasoning vendor", "lot_code": fmt.Sprintf("IT-SEASONING-%d", time.Now().UnixNano()),
			"paid_amount": 0,
		}, ManufacturingReceiveMaterial)

	// Receipt cost must not silently default to zero, and each purchase must
	// update latest purchase price and moving weighted-average stock cost.
	zeroCostReceipt := e2eCallRaw(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/manufacturing/materials/%d/receive%s", soyID, outletQ),
		"/manufacturing/materials/{id}/receive", map[string]any{
			"quantity": "1", "unit_code": "kg", "total_cost": 0,
		}, ManufacturingReceiveMaterial)
	if zeroCostReceipt.Code != http.StatusBadRequest {
		t.Fatalf("zero-cost receipt must be rejected to protect HPP, got %d: %s", zeroCostReceipt.Code, zeroCostReceipt.Body.String())
	}

	// Add 1 kg at Rp18,000/kg without a cash movement and compare the stored
	// weighted average against the formula using the actual pre-receipt balance.
	var soyQtyBeforeRaw, soyAverageBeforeRaw string
	if err := db.Pool.QueryRow(ctx, `
		SELECT on_hand_qty::text,average_unit_cost::text FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=(SELECT id FROM inventory_locations WHERE outlet_id=$1 AND location_type='RAW_MATERIAL' ORDER BY is_default DESC,id LIMIT 1)
		  AND material_id=$2
	`, f.outletID, soyID).Scan(&soyQtyBeforeRaw, &soyAverageBeforeRaw); err != nil {
		t.Fatalf("read soybean balance before second purchase: %v", err)
	}
	soyQtyBefore, qtyBeforeErr := decimal.NewFromString(soyQtyBeforeRaw)
	soyAverageBefore, averageBeforeErr := decimal.NewFromString(soyAverageBeforeRaw)
	if qtyBeforeErr != nil || averageBeforeErr != nil || !soyQtyBefore.IsPositive() || !soyAverageBefore.IsPositive() {
		t.Fatalf("invalid soybean pre-receipt stock/cost: qty=%s avg=%s (%v, %v)", soyQtyBeforeRaw, soyAverageBeforeRaw, qtyBeforeErr, averageBeforeErr)
	}
	expectedSoyAverage := soyQtyBefore.Mul(soyAverageBefore).Add(decimal.NewFromInt(18000)).Div(soyQtyBefore.Add(decimal.NewFromInt(1000))).Round(6)
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/materials/%d/receive%s", soyID, outletQ),
		"/manufacturing/materials/{id}/receive", map[string]any{
			"quantity": "1", "unit_code": "kg", "total_cost": 18000,
			"supplier_name": "Integration vendor B", "lot_code": fmt.Sprintf("IT-RCV-PRICE-%d", time.Now().UnixNano()),
			"paid_amount": 0,
		}, ManufacturingReceiveMaterial)
	var soyAverageRaw, soyOnHandRaw string
	if err := db.Pool.QueryRow(ctx, `
		SELECT on_hand_qty::text,average_unit_cost::text FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=(SELECT id FROM inventory_locations WHERE outlet_id=$1 AND location_type='RAW_MATERIAL' ORDER BY is_default DESC,id LIMIT 1)
		  AND material_id=$2
	`, f.outletID, soyID).Scan(&soyOnHandRaw, &soyAverageRaw); err != nil {
		t.Fatalf("read weighted-average cost after second purchase: %v", err)
	}
	if got, qtyErr := decimal.NewFromString(soyOnHandRaw); qtyErr != nil || !got.Equal(decimal.NewFromInt(2900)) {
		t.Fatalf("soybean stock after second purchase = %s, want 2900 (%v)", soyOnHandRaw, qtyErr)
	}
	actualSoyAverage, parseAverageErr := decimal.NewFromString(soyAverageRaw)
	if parseAverageErr != nil || !actualSoyAverage.Equal(expectedSoyAverage) {
		t.Fatalf("weighted-average soybean cost = %s, want %s (%v)", soyAverageRaw, expectedSoyAverage, parseAverageErr)
	}
	latestMaterialResponse := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/materials"+outletQ,
		"/manufacturing/materials", nil, ManufacturingListMaterials)
	var latestMaterialRows []struct {
		ID         int64  `json:"id"`
		LatestCost string `json:"latest_purchase_unit_cost"`
		Average    string `json:"average_unit_cost"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, latestMaterialResponse), &latestMaterialRows); err != nil {
		t.Fatalf("decode latest material prices: %v", err)
	}
	foundUpdatedSoyPrice := false
	for _, row := range latestMaterialRows {
		if row.ID == soyID {
			latestCost, latestErr := decimal.NewFromString(row.LatestCost)
			average, averageErr := decimal.NewFromString(row.Average)
			foundUpdatedSoyPrice = latestErr == nil && averageErr == nil &&
				latestCost.Equal(decimal.NewFromInt(18)) && average.Equal(expectedSoyAverage)
		}
	}
	if !foundUpdatedSoyPrice {
		t.Fatalf("material list must return latest purchase price Rp18/g and weighted average %s: %s", expectedSoyAverage, latestMaterialResponse.Body.String())
	}
	priceHistoryResponse := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/materials/%d/price-history%s", soyID, outletQ),
		"/manufacturing/materials/{id}/price-history", nil, ManufacturingListMaterialPriceHistory)
	var priceHistoryRows []struct {
		UnitCost string `json:"unit_cost_per_base"`
		Total    int64  `json:"total_cost"`
		Supplier string `json:"supplier_name"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, priceHistoryResponse), &priceHistoryRows); err != nil || len(priceHistoryRows) != 2 {
		t.Fatalf("price history must preserve both purchases: %s (%v)", priceHistoryResponse.Body.String(), err)
	}
	latestHistoryCost, latestHistoryErr := decimal.NewFromString(priceHistoryRows[0].UnitCost)
	olderHistoryCost, olderHistoryErr := decimal.NewFromString(priceHistoryRows[1].UnitCost)
	if latestHistoryErr != nil || olderHistoryErr != nil ||
		!latestHistoryCost.Equal(decimal.NewFromInt(18)) || !olderHistoryCost.Equal(decimal.NewFromInt(15)) ||
		priceHistoryRows[0].Total != 18000 || priceHistoryRows[0].Supplier != "Integration vendor B" {
		t.Fatalf("price history lost purchase amount, supplier, or old/new unit prices: %+v", priceHistoryRows)
	}
	operatorPriceHistory := e2eCallOK(t, productionToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/materials/%d/price-history%s", soyID, outletQ),
		"/manufacturing/materials/{id}/price-history", nil, ManufacturingListMaterialPriceHistory)
	var operatorPriceRows []map[string]json.RawMessage
	if err := json.Unmarshal(e2eDataRaw(t, operatorPriceHistory), &operatorPriceRows); err != nil || len(operatorPriceRows) != 2 {
		t.Fatalf("operator price history response malformed: %s (%v)", operatorPriceHistory.Body.String(), err)
	}
	if _, exists := operatorPriceRows[0]["unit_cost_per_base"]; exists {
		t.Fatal("production role without sales.view_cost must not see purchase cost history")
	}
	if _, exists := operatorPriceRows[0]["total_cost"]; exists {
		t.Fatal("production role without sales.view_cost must not see receipt total cost")
	}

	// A production member may calculate a recipe but must not receive HPP
	// fields unless the owner explicitly grants sales.view_cost.
	categoryCreated := e2eCallOK(t, ownerToken, http.MethodPost, "/manufacturing/product-categories"+outletQ,
		"/manufacturing/product-categories", map[string]any{"name": "Produk curah integrasi"}, ManufacturingCreateBusinessProductCategory)
	productCategoryID := e2eDataID(t, categoryCreated, "id")
	categoryProduct := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/products"+outletQ,
		"/manufacturing/products", ManufacturingCreateBusinessProduct, map[string]any{
			"code": "IT-CAT-" + strconv.FormatInt(time.Now().UnixNano(), 10),
			"name": "Produk kategori integrasi", "category_id": productCategoryID,
			"product_kind": "BULK", "unit": "g",
		})
	assertIntegrationString(t, ctx, "SELECT category FROM business_products WHERE id=$1", categoryProduct, "Produk curah integrasi")
	businessProductCategoriesResponse := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/product-categories"+outletQ,
		"/manufacturing/product-categories", nil, ManufacturingListBusinessProductCategories)
	var categoryRows []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, businessProductCategoriesResponse), &categoryRows); err != nil {
		t.Fatalf("product category list is malformed: %s (%v)", businessProductCategoriesResponse.Body.String(), err)
	}
	categoryFound := false
	for _, category := range categoryRows {
		if category.ID == productCategoryID && category.Name == "Produk curah integrasi" {
			categoryFound = true
			break
		}
	}
	if !categoryFound {
		t.Fatalf("new product category is missing from list: %+v", categoryRows)
	}

	bulkBP := e2eCreateBusinessProduct(t, ownerToken, outletQ, "BULK", "Keripik Tempe Sagu curah IT", "g")
	packBP := e2eCreateBusinessProduct(t, ownerToken, outletQ, "PACKAGED", "Keripik Tempe Sagu 100 g IT", "pcs")
	recipe := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/recipes"+outletQ,
		"/manufacturing/recipes", ManufacturingCreateRecipe, map[string]any{
			"business_product_id": bulkBP, "name": "Resep uji end-to-end",
			"basis_material_id": soyID, "basis_quantity": "1000", "basis_unit_code": "g",
			"basis_weight_basis": "DRY_SOYBEAN_INPUT", "starch_addition_stage": "BEFORE_FERMENTATION",
			"expected_cooked_soybean_min_g_per_kg": "1600", "expected_cooked_soybean_max_g_per_kg": "1700",
			"expected_bulk_output_min_g_per_kg": "1500", "expected_bulk_output_max_g_per_kg": "1733.333",
			"expected_yield_notes": "Hipotesis fixture untuk pengujian.",
			"source_reference":     "disposable integration fixture",
			"instructions":         "Uji alur sistem; bukan formula produksi resmi.",
			"items": []map[string]any{
				{"material_id": soyID, "quantity": "1000", "unit_code": "g", "stage_code": "PREPARATION"},
				{"material_id": sagoID, "quantity": "500", "unit_code": "g", "stage_code": "PREPARATION"},
			},
		})
	assertIntegrationString(t, ctx, "SELECT starch_addition_stage FROM production_recipes WHERE id=$1", recipe, "BEFORE_FERMENTATION")
	assertIntegrationStringArgs(t, ctx, "SELECT stage_code FROM production_recipe_items WHERE recipe_id=$1 AND material_id=$2", "BEFORE_FERMENTATION", recipe, sagoID)
	assertIntegrationString(t, ctx, "SELECT expected_cooked_soybean_yield_min_ratio::text FROM production_recipe_yield_profiles WHERE recipe_id=$1", recipe, "1.6000000000")
	assertIntegrationString(t, ctx, "SELECT expected_bulk_output_yield_max_ratio::text FROM production_recipe_yield_profiles WHERE recipe_id=$1", recipe, "1.7333330000")
	recipeDetailResponse := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/recipes/%d%s", recipe, outletQ),
		"/manufacturing/recipes/{id}", nil, ManufacturingGetRecipe)
	var recipeDetail struct {
		Name     string `json:"name"`
		Business struct {
			Name string `json:"name"`
		} `json:"business"`
		Items []struct {
			UnitCode  string `json:"unit_code"`
			StageCode string `json:"stage_code"`
		} `json:"items"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, recipeDetailResponse), &recipeDetail); err != nil ||
		recipeDetail.Name != "Resep uji end-to-end" || recipeDetail.Business.Name == "" || len(recipeDetail.Items) != 2 {
		t.Fatalf("recipe detail endpoint returned incomplete recipe document: %s (%v)", recipeDetailResponse.Body.String(), err)
	}
	if recipeDetail.Items[0].UnitCode != "g" || recipeDetail.Items[0].StageCode != "PREPARATION" {
		t.Fatalf("recipe detail must preserve ingredient units and stages: %+v", recipeDetail.Items)
	}
	recipeListResponse := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/recipes"+outletQ,
		"/manufacturing/recipes", nil, ManufacturingListRecipes)
	var recipeListRows []struct {
		ID                    int64 `json:"id"`
		EstimatedMaterialCost int64 `json:"estimated_material_cost"`
		UnpricedMaterialCount int   `json:"unpriced_material_count"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, recipeListResponse), &recipeListRows); err != nil {
		t.Fatalf("decode recipe cost list: %v", err)
	}
	foundEstimatedRecipe := false
	for _, row := range recipeListRows {
		if row.ID == recipe {
			// 1 kg soybean at the current weighted average plus 500 g sago at Rp8/g.
			foundEstimatedRecipe = row.EstimatedMaterialCost == 20034 && row.UnpricedMaterialCount == 0
		}
	}
	if !foundEstimatedRecipe {
		t.Fatalf("recipe list must estimate per-basis material cost from weighted-average prices: %s", recipeListResponse.Body.String())
	}
	operatorRecipeList := e2eCallOK(t, productionToken, http.MethodGet, "/manufacturing/recipes"+outletQ,
		"/manufacturing/recipes", nil, ManufacturingListRecipes)
	var operatorRecipeRows []map[string]json.RawMessage
	if err := json.Unmarshal(e2eDataRaw(t, operatorRecipeList), &operatorRecipeRows); err != nil {
		t.Fatalf("decode operator recipe list: %v", err)
	}
	for _, row := range operatorRecipeRows {
		var rowID int64
		_ = json.Unmarshal(row["id"], &rowID)
		if rowID == recipe {
			if _, exists := row["estimated_material_cost"]; exists {
				t.Fatal("recipe list must redact estimated cost for production role without sales.view_cost")
			}
		}
	}

	// Volume-based recipe uses 1 L as its basis; the legacy starch-stage column
	// remains populated automatically when the new UI omits that field.
	liquidID := e2eCreateMaterial(t, ownerToken, outletQ, "WATER", "Air", "VOLUME", "ml", false)
	liquidProductID := e2eCreateBusinessProduct(t, ownerToken, outletQ, "BULK", "Produk basis liter IT", "ml")
	volumeRecipe := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/recipes"+outletQ,
		"/manufacturing/recipes", ManufacturingCreateRecipe, map[string]any{
			"business_product_id": liquidProductID, "name": "Resep basis liter integrasi",
			"basis_material_id": liquidID, "basis_quantity": "1", "basis_unit_code": "L",
			"basis_weight_basis": "CUSTOM", "instructions": "Takaran uji berbasis volume.",
			"items": []map[string]any{
				{"material_id": liquidID, "quantity": "1", "unit_code": "L", "stage_code": "PREPARATION"},
			},
		})
	assertIntegrationString(t, ctx, "SELECT basis_unit_code FROM production_recipes WHERE id=$1", volumeRecipe, "L")
	assertIntegrationString(t, ctx, "SELECT basis_quantity_base::text FROM production_recipes WHERE id=$1", volumeRecipe, "1000.000000")
	assertIntegrationString(t, ctx, "SELECT starch_addition_stage FROM production_recipes WHERE id=$1", volumeRecipe, "NOT_APPLICABLE")
	e2eCallOK(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/manufacturing/recipes/%d/approve%s", volumeRecipe, outletQ),
		"/manufacturing/recipes/{id}/approve", nil, ManufacturingApproveRecipe)
	volumeCalculation := e2eCallOK(t, ownerToken, http.MethodPost,
		"/manufacturing/recipes/calculate"+outletQ, "/manufacturing/recipes/calculate",
		map[string]any{"recipe_id": volumeRecipe, "target_quantity": "2", "target_unit_code": "L"},
		ManufacturingCalculateRecipe)
	var volumeCalculationData struct {
		TargetQuantityBase string `json:"target_quantity_base"`
		ScaleFactor        string `json:"scale_factor"`
		Materials          []struct {
			RequiredQuantity string `json:"required_quantity"`
			BaseUnit         string `json:"base_unit_code"`
		} `json:"materials"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, volumeCalculation), &volumeCalculationData); err != nil ||
		volumeCalculationData.TargetQuantityBase != "2000.000000" ||
		volumeCalculationData.ScaleFactor != "2.000000" ||
		len(volumeCalculationData.Materials) != 1 ||
		volumeCalculationData.Materials[0].RequiredQuantity != "2000.000000" ||
		volumeCalculationData.Materials[0].BaseUnit != "ml" {
		t.Fatalf("volume recipe scaling failed for 2 L: %+v (%v) %s",
			volumeCalculationData, err, volumeCalculation.Body.String())
	}

	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/recipes/%d/approve%s", recipe, outletQ),
		"/manufacturing/recipes/{id}/approve", nil, ManufacturingApproveRecipe)

	calculationPath := "/manufacturing/recipes/calculate" + outletQ
	calculationPayload := map[string]any{"recipe_id": recipe, "target_quantity": "1000", "target_unit_code": "g"}
	withoutCost := e2eCallOK(t, productionToken, http.MethodPost, calculationPath,
		"/manufacturing/recipes/calculate", calculationPayload, ManufacturingCalculateRecipe)
	assertRecipeCalculationCostVisibility(t, withoutCost, false)
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO outlet_member_permissions(outlet_id,user_id,permission_key,is_allowed,granted_by)
		VALUES($1,$2,'sales.view_cost',TRUE,$3)
	`, f.outletID, f.productionID, f.ownerID); err != nil {
		t.Fatalf("grant HPP visibility to production user: %v", err)
	}
	withCost := e2eCallOK(t, productionToken, http.MethodPost, calculationPath,
		"/manufacturing/recipes/calculate", calculationPayload, ManufacturingCalculateRecipe)
	assertRecipeCalculationCostVisibility(t, withCost, true)

	batch := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/batches"+outletQ,
		"/manufacturing/batches", ManufacturingCreateBatch, map[string]any{
			"recipe_id": recipe, "planned_basis_quantity": "1", "planned_basis_unit_code": "kg",
			"notes": "Disposable E2E fixture",
		})
	assertIntegrationString(t, ctx, "SELECT status FROM production_batches WHERE id=$1", batch, "DRAFT")
	var batchCode string
	if err := db.Pool.QueryRow(ctx, "SELECT batch_code FROM production_batches WHERE id=$1", batch).Scan(&batchCode); err != nil {
		t.Fatalf("read batch code: %v", err)
	}
	if matched, _ := regexp.MatchString(`^BATCH-[0-9]{3,}-[0-9]{2}-[0-9]{2}-[0-9]{4}$`, batchCode); !matched {
		t.Fatalf("batch code should be readable BATCH-number-DD-MM-YYYY, got %q", batchCode)
	}

	batchDetailResponse := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d%s", batch, outletQ),
		"/manufacturing/batches/{id}", nil, ManufacturingBatchDetailV2)
	var preflightEnvelope struct {
		Calculation struct {
			StockSufficient bool `json:"stock_sufficient"`
			Materials       []struct {
				Shortage      string `json:"shortage"`
				EstimatedCost int64  `json:"estimated_cost"`
			} `json:"materials"`
			EstimatedMaterialCost int64 `json:"estimated_material_cost"`
		} `json:"calculation"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, batchDetailResponse), &preflightEnvelope); err != nil ||
		!preflightEnvelope.Calculation.StockSufficient || len(preflightEnvelope.Calculation.Materials) != 2 {
		t.Fatalf("draft detail must include stock and recipe calculation: %s (%v)", batchDetailResponse.Body.String(), err)
	}

	shortageBatch := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/batches"+outletQ,
		"/manufacturing/batches", ManufacturingCreateBatch, map[string]any{
			"recipe_id": recipe, "planned_basis_quantity": "20", "planned_basis_unit_code": "kg",
			"notes": "Shortage preflight fixture",
		})
	shortageDetail := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d%s", shortageBatch, outletQ),
		"/manufacturing/batches/{id}", nil, ManufacturingBatchDetailV2)
	var shortageEnvelope struct {
		Calculation struct {
			StockSufficient bool `json:"stock_sufficient"`
			Materials       []struct {
				Shortage string `json:"shortage"`
			} `json:"materials"`
		} `json:"calculation"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, shortageDetail), &shortageEnvelope); err != nil ||
		shortageEnvelope.Calculation.StockSufficient || len(shortageEnvelope.Calculation.Materials) != 2 {
		t.Fatalf("oversized draft must report material shortages: %s (%v)", shortageDetail.Body.String(), err)
	}
	blockedStart := e2eCallRaw(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/manufacturing/batches/%d/start%s", shortageBatch, outletQ),
		"/manufacturing/batches/{id}/start", map[string]any{}, ManufacturingStartBatch)
	if blockedStart.Code != http.StatusConflict {
		t.Fatalf("starting a batch with insufficient materials must be blocked, got %d: %s", blockedStart.Code, blockedStart.Body.String())
	}

	assertMaterialBalance(t, ctx, f, soyID, "RAW_MATERIAL", "2900")
	assertMaterialBalance(t, ctx, f, sagoID, "RAW_MATERIAL", "1000")

	e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/batches/%d/start%s", batch, outletQ),
		"/manufacturing/batches/{id}/start", nil, ManufacturingStartBatch)
	processStepsResponse := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d/process-steps%s", batch, outletQ),
		"/manufacturing/batches/{id}/process-steps", nil, ManufacturingListBatchProcessSteps)
	var processSteps []struct {
		Code      string     `json:"step_code"`
		Name      string     `json:"step_name"`
		Status    string     `json:"status"`
		Sequence  int        `json:"sequence_no"`
		StartedAt *time.Time `json:"started_at"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, processStepsResponse), &processSteps); err != nil || len(processSteps) != 11 {
		t.Fatalf("start batch must initialize the 11-step kitchen timeline: %s (%v)", processStepsResponse.Body.String(), err)
	}
	expectedSteps := []struct{ code, name string }{
		{"SORTING_WEIGHING", "Sortir dan penimbangan"},
		{"SOAKING_1", "Perendaman I"},
		{"INITIAL_BOILING", "Perebusan awal"},
		{"SOAKING_2", "Perendaman II"},
		{"CLEANING", "Pembersihan"},
		{"SECOND_BOILING", "Perebusan II"},
		{"DRAINING_MIXING", "Penirisan dan pencampuran bahan"},
		{"FERMENTATION", "Fermentasi"},
		{"SLICING", "Pengirisan"},
		{"FRYING", "Penggorengan"},
		{"FINISHED", "Selesai"},
	}
	for index, step := range processSteps {
		if step.Code != expectedSteps[index].code || step.Name != expectedSteps[index].name || step.Sequence != index+1 || step.Status != "PENDING" || step.StartedAt != nil {
			t.Fatalf("process step %d must match the manual kitchen plan and start pending, got %+v", index+1, step)
		}
	}
	startOutOfOrder := e2eCallRaw(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/manufacturing/batches/%d/process-steps/SOAKING_1/start%s", batch, outletQ),
		"/manufacturing/batches/{id}/process-steps/{step_code}/start", map[string]any{}, ManufacturingStartBatchProcessStep)
	if startOutOfOrder.Code != http.StatusConflict {
		t.Fatalf("a later process step must not start before its predecessor, got %d: %s", startOutOfOrder.Code, startOutOfOrder.Body.String())
	}
	prematureStepComplete := e2eCallRaw(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/manufacturing/batches/%d/process-steps/SORTING_WEIGHING/complete%s", batch, outletQ),
		"/manufacturing/batches/{id}/process-steps/{step_code}/complete", map[string]any{}, ManufacturingCompleteBatchProcessStep)
	if prematureStepComplete.Code != http.StatusConflict {
		t.Fatalf("a pending process step cannot be completed before manual start, got %d: %s", prematureStepComplete.Code, prematureStepComplete.Body.String())
	}
	packagingOutsideTimeline := e2eCallRaw(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/manufacturing/batches/%d/process-steps/PACKAGING/start%s", batch, outletQ),
		"/manufacturing/batches/{id}/process-steps/{step_code}/start", map[string]any{}, ManufacturingStartBatchProcessStep)
	if packagingOutsideTimeline.Code != http.StatusBadRequest {
		t.Fatalf("packaging must not be accepted as a kitchen timeline step, got %d: %s", packagingOutsideTimeline.Code, packagingOutsideTimeline.Body.String())
	}
	startStep := func(code string) {
		t.Helper()
		e2eCallOK(t, ownerToken, http.MethodPost,
			fmt.Sprintf("/manufacturing/batches/%d/process-steps/%s/start%s", batch, code, outletQ),
			"/manufacturing/batches/{id}/process-steps/{step_code}/start", map[string]any{}, ManufacturingStartBatchProcessStep)
	}
	finishStep := func(code string) {
		t.Helper()
		e2eCallOK(t, ownerToken, http.MethodPost,
			fmt.Sprintf("/manufacturing/batches/%d/process-steps/%s/complete%s", batch, code, outletQ),
			"/manufacturing/batches/{id}/process-steps/{step_code}/complete",
			map[string]any{"note": "Tahap dikonfirmasi selesai oleh operator integration fixture."}, ManufacturingCompleteBatchProcessStep)
	}
	for index := 0; index < 10; index++ {
		code := expectedSteps[index].code
		startStep(code)
		finishStep(code)
		if index < 9 {
			rows := e2eCallOK(t, ownerToken, http.MethodGet,
				fmt.Sprintf("/manufacturing/batches/%d/process-steps%s", batch, outletQ),
				"/manufacturing/batches/{id}/process-steps", nil, ManufacturingListBatchProcessSteps)
			var timeline []struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(e2eDataRaw(t, rows), &timeline); err != nil || len(timeline) != 11 {
				t.Fatalf("read manual process timeline after %s: %s (%v)", code, rows.Body.String(), err)
			}
			running := 0
			for _, row := range timeline {
				if row.Status == "IN_PROGRESS" {
					running++
				}
			}
			if running != 0 {
				t.Fatalf("finishing %s must not auto-start the next step: %+v", code, timeline)
			}
		}
	}
	prematureComplete := e2eCallRaw(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/manufacturing/batches/%d/complete%s", batch, outletQ),
		"/manufacturing/batches/{id}/complete", map[string]any{
			"actual_basis_quantity": "1", "actual_basis_unit_code": "kg",
			"good_output_grams": "1200", "rejected_output_grams": "0", "crumb_output_grams": "0",
			"materials": []map[string]any{
				{"material_id": soyID, "consumed_quantity": "1050", "waste_quantity": "0"},
				{"material_id": sagoID, "consumed_quantity": "490", "waste_quantity": "0"},
			},
		}, ManufacturingCompleteBatch)
	if prematureComplete.Code != http.StatusConflict {
		t.Fatalf("batch cannot be marked complete before all 11 kitchen steps, got %d: %s", prematureComplete.Code, prematureComplete.Body.String())
	}

	startStep("FINISHED")
	finishStep("FINISHED")
	finalKitchenTimeline := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d/process-steps%s", batch, outletQ),
		"/manufacturing/batches/{id}/process-steps", nil, ManufacturingListBatchProcessSteps)
	var completedKitchenSteps []struct {
		Code   string `json:"step_code"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, finalKitchenTimeline), &completedKitchenSteps); err != nil || len(completedKitchenSteps) != 11 {
		t.Fatalf("final kitchen timeline response malformed: %s (%v)", finalKitchenTimeline.Body.String(), err)
	}
	for index, step := range completedKitchenSteps {
		if step.Code != expectedSteps[index].code || step.Status != "COMPLETED" {
			t.Fatalf("all 11 kitchen steps should finish in order before actual output: %+v", completedKitchenSteps)
		}
	}

	var firstIssueCostRaw string
	if err := db.Pool.QueryRow(ctx, `
		SELECT unit_cost_snapshot::text FROM production_batch_material_allocations
		WHERE batch_id=$1 AND material_id=$2 ORDER BY id LIMIT 1
	`, batch, soyID).Scan(&firstIssueCostRaw); err != nil {
		t.Fatalf("read initial batch soybean cost snapshot: %v", err)
	}
	firstIssueCost, firstIssueErr := decimal.NewFromString(firstIssueCostRaw)
	if firstIssueErr != nil || !firstIssueCost.Equal(expectedSoyAverage) {
		t.Fatalf("initial issue cost snapshot = %s, want weighted average %s (%v)", firstIssueCostRaw, expectedSoyAverage, firstIssueErr)
	}
	// A newer supplier price during the active batch changes future issues,
	// but must not rewrite the allocation snapshot captured at batch start.
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/materials/%d/receive%s", soyID, outletQ),
		"/manufacturing/materials/{id}/receive", map[string]any{
			"quantity": "1", "unit_code": "kg", "total_cost": 20000,
			"supplier_name": "Integration vendor C", "lot_code": fmt.Sprintf("IT-RCV-ACTIVE-%d", time.Now().UnixNano()),
			"paid_amount": 0,
		}, ManufacturingReceiveMaterial)
	var currentRawQty, currentAverageRaw string
	if err := db.Pool.QueryRow(ctx, `
		SELECT on_hand_qty::text,average_unit_cost::text FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=(SELECT id FROM inventory_locations WHERE outlet_id=$1 AND location_type='RAW_MATERIAL' ORDER BY is_default DESC,id LIMIT 1)
		  AND material_id=$2
	`, f.outletID, soyID).Scan(&currentRawQty, &currentAverageRaw); err != nil {
		t.Fatalf("read material balance after supplier price change: %v", err)
	}
	currentRawQtyDecimal, _ := decimal.NewFromString(currentRawQty)
	currentAverage, _ := decimal.NewFromString(currentAverageRaw)
	if !currentRawQtyDecimal.Equal(decimal.NewFromInt(2900)) || !currentAverage.GreaterThan(expectedSoyAverage) {
		t.Fatalf("new receipt must update raw stock and weighted average during active batch: qty=%s avg=%s", currentRawQty, currentAverageRaw)
	}
	if err := db.Pool.QueryRow(ctx, `
		SELECT unit_cost_snapshot::text FROM production_batch_material_allocations
		WHERE batch_id=$1 AND material_id=$2 ORDER BY id LIMIT 1
	`, batch, soyID).Scan(&firstIssueCostRaw); err != nil {
		t.Fatalf("re-read initial batch cost snapshot: %v", err)
	}
	firstIssueCost, firstIssueErr = decimal.NewFromString(firstIssueCostRaw)
	if firstIssueErr != nil || !firstIssueCost.Equal(expectedSoyAverage) {
		t.Fatalf("later purchase changed historical batch snapshot to %s; expected %s", firstIssueCostRaw, expectedSoyAverage)
	}
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/batches/%d/materials/%d/issue%s", batch, soyID, outletQ),
		"/manufacturing/batches/{id}/materials/{material_id}/issue",
		map[string]any{"quantity": "100", "unit_code": "g"}, ManufacturingAddBatchMaterialIssue)
	var additionalIssueCostRaw string
	if err := db.Pool.QueryRow(ctx, `
		SELECT unit_cost_snapshot::text FROM production_batch_material_allocations
		WHERE batch_id=$1 AND material_id=$2 ORDER BY id DESC LIMIT 1
	`, batch, soyID).Scan(&additionalIssueCostRaw); err != nil {
		t.Fatalf("read additional issue weighted-average snapshot: %v", err)
	}
	additionalIssueCost, additionalIssueErr := decimal.NewFromString(additionalIssueCostRaw)
	if additionalIssueErr != nil || !additionalIssueCost.Equal(currentAverage) {
		t.Fatalf("additional issue snapshot = %s, want new average %s (%v)", additionalIssueCostRaw, currentAverage, additionalIssueErr)
	}
	duplicatePackagingCost := e2eCallRaw(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/batches/%d/costs%s", batch, outletQ),
		"/manufacturing/batches/{id}/costs",
		map[string]any{"category": "PACKAGING", "description": "Biaya kemasan harus dicatat di modul pengemasan", "amount": 10000}, ManufacturingAddBatchCost)
	if duplicatePackagingCost.Code != http.StatusBadRequest {
		t.Fatalf("packaging costs must stay in the separate packaging module, got %d: %s", duplicatePackagingCost.Code, duplicatePackagingCost.Body.String())
	}
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/batches/%d/costs%s", batch, outletQ),
		"/manufacturing/batches/{id}/costs",
		map[string]any{"category": "LABOUR", "description": "Tenaga kerja pengolahan IT", "amount": 10000}, ManufacturingAddBatchCost)
	measurementResponse := e2eCallOK(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/manufacturing/batches/%d/measurements%s", batch, outletQ),
		"/manufacturing/batches/{id}/measurements", map[string]any{
			"step_code": "SORTING_WEIGHING", "measurement_code": "SOYBEAN_DRY_SORTED",
			"measured_value": "1", "input_unit_code": "kg", "scale_resolution": "0.001",
			"notes": "Kedelai bersih setelah sortasi",
		}, ManufacturingAddBatchMeasurement)
	var normalizedMeasurement string
	if err := json.Unmarshal(e2eData(t, measurementResponse)["measured_value_base"], &normalizedMeasurement); err != nil || normalizedMeasurement != "1000.000000" {
		t.Fatalf("clean dry soybean measurement should normalize to 1000 g: %s (%v)", measurementResponse.Body.String(), err)
	}
	measurementHistory := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d/measurements%s", batch, outletQ),
		"/manufacturing/batches/{id}/measurements", nil, ManufacturingListBatchMeasurements)
	var measurementRows []struct {
		Code  string `json:"measurement_code"`
		Value string `json:"measured_value_base"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, measurementHistory), &measurementRows); err != nil || len(measurementRows) != 1 || measurementRows[0].Code != "SOYBEAN_DRY_SORTED" || measurementRows[0].Value != "1000.000000" {
		t.Fatalf("optional stage measurement history is incomplete: %s (%v)", measurementHistory.Body.String(), err)
	}
	e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/batches/%d/complete%s", batch, outletQ),
		"/manufacturing/batches/{id}/complete",
		map[string]any{"good_output_grams": "1200"}, ManufacturingCompleteBatch)
	assertIntegrationString(t, ctx, "SELECT actual_basis_quantity_base::text FROM production_batches WHERE id=$1", batch, "1000.000000")
	assertIntegrationStringArgs(t, ctx, "SELECT COALESCE(SUM(consumed_qty),0)::text FROM production_batch_material_allocations WHERE batch_id=$1 AND material_id=$2", "1000.000000", batch, soyID)
	assertIntegrationStringArgs(t, ctx, "SELECT COALESCE(SUM(returned_qty),0)::text FROM production_batch_material_allocations WHERE batch_id=$1 AND material_id=$2", "100.000000", batch, soyID)
	assertIntegrationStringArgs(t, ctx, "SELECT COALESCE(SUM(waste_qty),0)::text FROM production_batch_material_allocations WHERE batch_id=$1 AND material_id=$2", "0.000000", batch, soyID)
	assertIntegrationStringArgs(t, ctx, "SELECT COALESCE(SUM(consumed_qty),0)::text FROM production_batch_material_allocations WHERE batch_id=$1 AND material_id=$2", "500.000000", batch, sagoID)
	failedAssessment := make([]map[string]any, 0, len(productionRequiredChecks))
	for index, code := range productionRequiredChecks {
		row := map[string]any{"check_code": code, "result": "PASS"}
		if index == 0 {
			row["result"] = "FAIL"
			row["observed"] = "Minyak masih berlebih pada permukaan produk"
		}
		failedAssessment = append(failedAssessment, row)
	}
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/batches/%d/checks/bulk%s", batch, outletQ),
		"/manufacturing/batches/{id}/checks/bulk",
		map[string]any{"checks": failedAssessment}, ProductionSaveBatchChecksBulk)
	assertIntegrationString(t, ctx, "SELECT status FROM production_batches WHERE id=$1", batch, "QUALITY_HOLD")

	// A subsequent complete all-pass assessment is saved as one second event
	// set; the first failed inspection remains in the append-only QC history.
	bulkChecks := make([]map[string]any, 0, len(productionRequiredChecks))
	for _, code := range productionRequiredChecks {
		bulkChecks = append(bulkChecks, map[string]any{"check_code": code, "result": "PASS"})
	}
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/batches/%d/checks/bulk%s", batch, outletQ),
		"/manufacturing/batches/{id}/checks/bulk",
		map[string]any{"checks": bulkChecks}, ProductionSaveBatchChecksBulk)
	batchCheckResponse := e2eCallOK(t, ownerToken, http.MethodGet, fmt.Sprintf("/manufacturing/batches/%d/checks%s", batch, outletQ),
		"/manufacturing/batches/{id}/checks", nil, ManufacturingListBatchChecks)
	var batchChecksEnvelope struct {
		Data []struct {
			Code     string `json:"check_code"`
			Observed string `json:"observed"`
			Result   string `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(batchCheckResponse.Body.Bytes(), &batchChecksEnvelope); err != nil || len(batchChecksEnvelope.Data) != 12 {
		t.Fatalf("batch QC history must retain both six-check assessments: count=%d err=%v body=%s", len(batchChecksEnvelope.Data), err, batchCheckResponse.Body.String())
	}
	latestChecks := map[string]struct {
		Observed string
		Result   string
	}{}
	hasFailedHistory := false
	for _, check := range batchChecksEnvelope.Data {
		if check.Result == "FAIL" {
			hasFailedHistory = true
		}
		if _, exists := latestChecks[check.Code]; !exists {
			latestChecks[check.Code] = struct {
				Observed string
				Result   string
			}{Observed: check.Observed, Result: check.Result}
		}
	}
	if !hasFailedHistory {
		t.Fatal("QC history must preserve the previous failed finding")
	}
	for _, code := range productionRequiredChecks {
		latest, exists := latestChecks[code]
		if !exists || latest.Result != "PASS" || latest.Observed != "" {
			t.Fatalf("latest QC assessment should pass without required observation for %s: %+v", code, latest)
		}
	}
	batchRelease := e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/batches/%d/release%s", batch, outletQ),
		"/manufacturing/batches/{id}/release", nil, ManufacturingReleaseBatch)
	bulkLot := e2eDataID(t, batchRelease, "bulk_lot_id")
	assertIntegrationString(t, ctx, "SELECT status FROM production_batches WHERE id=$1", batch, "AVAILABLE_FOR_PACKAGING")
	batchDetailWithBulkLot := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d%s", batch, outletQ),
		"/manufacturing/batches/{id}", nil, ManufacturingBatchDetailV2)
	var bulkLotEnvelope struct {
		BulkLot *struct {
			ID        int64  `json:"id"`
			LotCode   string `json:"lot_code"`
			Available string `json:"available_grams"`
			Status    string `json:"status"`
		} `json:"bulk_lot"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, batchDetailWithBulkLot), &bulkLotEnvelope); err != nil || bulkLotEnvelope.BulkLot == nil || bulkLotEnvelope.BulkLot.ID != bulkLot {
		t.Fatalf("batch detail must expose its related bulk lot for the packaging handoff: %s (%v)", batchDetailWithBulkLot.Body.String(), err)
	}
	assertMaterialBalance(t, ctx, f, soyID, "RAW_MATERIAL", "2900")
	assertMaterialBalance(t, ctx, f, sagoID, "RAW_MATERIAL", "500")

	profile := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/packaging-profiles"+outletQ,
		"/manufacturing/packaging-profiles", ManufacturingCreatePackagingProfile, map[string]any{
			"code": "IT-100G-" + strconv.FormatInt(time.Now().UnixNano(), 10), "name": "Pouch 100 gram IT",
			"source_business_product_id": bulkBP, "packaged_business_product_id": packBP,
			"package_type": "POUCH", "net_weight_grams": "100",
			"items": []map[string]any{
				{"material_id": seasoningID, "component_type": "PRODUCT_INGREDIENT", "quantity_per_pack": "2", "unit_code": "g", "note": "bumbu per pouch"},
				{"material_id": pouchID, "component_type": "PACKAGING_COMPONENT", "quantity_per_pack": "1", "unit_code": "pcs", "note": "one pouch"},
			},
		})
	mapped := e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/packaging-profiles/%d/outlets%s", profile, outletQ),
		"/manufacturing/packaging-profiles/{id}/outlets",
		map[string]any{
			"sku":  "IT-100G-" + strconv.FormatInt(time.Now().UnixNano(), 10),
			"name": "Keripik Tempe Sagu 100 g IT", "category": "Keripik", "selling_price": 5000, "min_stock": 0,
		}, ManufacturingMapPackagingProfileOutlet)
	posProduct := e2eDataID(t, mapped, "product_id")
	var destinationPOSProductID int64
	destinationLookupSKU := "IT-DEST-LOOKUP-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := db.Pool.QueryRow(ctx, `
		INSERT INTO products(name,sku,category,price,cost,stock,min_stock,unit,outlet_id,business_product_id)
		VALUES('Keripik Tempe Sagu 100 g tujuan IT',$1,'Keripik',5000,0,0,0,'pcs',$2,$3) RETURNING id
	`, destinationLookupSKU, f.destinationOutletID, packBP).Scan(&destinationPOSProductID); err != nil {
		t.Fatalf("create destination POS product fixture: %v", err)
	}
	destinationProductsResponse := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/outlets/%d/packaged-products%s&business_product_id=%d", f.destinationOutletID, outletQ, packBP),
		"/manufacturing/outlets/{id}/packaged-products", nil, ManufacturingListOutletPackagedProducts)
	var destinationProductsEnvelope struct {
		Data []struct {
			ID                int64 `json:"id"`
			BusinessProductID int64 `json:"business_product_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(destinationProductsResponse.Body.Bytes(), &destinationProductsEnvelope); err != nil || len(destinationProductsEnvelope.Data) != 1 || destinationProductsEnvelope.Data[0].ID != destinationPOSProductID || destinationProductsEnvelope.Data[0].BusinessProductID != packBP {
		t.Fatalf("destination packaged-product lookup returned wrong variant: %s (%v)", destinationProductsResponse.Body.String(), err)
	}
	staffCrossOutletProducts := e2eCallRaw(t, productionToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/outlets/%d/packaged-products%s&business_product_id=%d", f.destinationOutletID, outletQ, packBP),
		"/manufacturing/outlets/{id}/packaged-products", nil, ManufacturingListOutletPackagedProducts)
	if staffCrossOutletProducts.Code != http.StatusForbidden {
		t.Fatalf("staff not assigned to destination must not enumerate its POS products: %d %s", staffCrossOutletProducts.Code, staffCrossOutletProducts.Body.String())
	}
	assertIntegrationString(t, ctx, "SELECT bulk_product_qty_per_pack_g::text FROM packaging_profiles WHERE id=$1", profile, "98.000000")
	run := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/packaging-runs"+outletQ,
		"/manufacturing/packaging-runs", ManufacturingCreatePackagingRun,
		map[string]any{"bulk_lot_id": bulkLot, "profile_id": profile, "target_pack_count": 10, "notes": "E2E fixture"})
	assertIntegrationString(t, ctx, "SELECT planned_bulk_qty_g::text FROM packaging_runs WHERE id=$1", run, "980.000000")
	assertIntegrationStringArgs(t, ctx, "SELECT planned_qty_base::text FROM packaging_run_materials WHERE packaging_run_id=$1 AND material_id=$2", "20.000000", run, seasoningID)
	assertIntegrationStringArgs(t, ctx, "SELECT planned_qty_base::text FROM packaging_run_materials WHERE packaging_run_id=$1 AND material_id=$2", "10.000000", run, pouchID)
	e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/packaging-runs/%d/start%s", run, outletQ),
		"/manufacturing/packaging-runs/{id}/start", nil, ManufacturingStartPackagingRun)
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/packaging-runs/%d/costs%s", run, outletQ),
		"/manufacturing/packaging-runs/{id}/costs",
		map[string]any{"category": "LABOUR", "description": "Tenaga kerja kemasan IT", "amount": 2000}, ManufacturingAddPackagingCost)
	e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/packaging-runs/%d/complete%s", run, outletQ),
		"/manufacturing/packaging-runs/{id}/complete",
		map[string]any{"good_pack_count": 10, "rejected_pack_count": 0}, ManufacturingCompletePackagingRun)
	assertIntegrationString(t, ctx, "SELECT actual_bulk_used_g::text FROM packaging_runs WHERE id=$1", run, "980.000000")
	assertIntegrationStringArgs(t, ctx, "SELECT COALESCE(SUM(consumed_qty),0)::text FROM packaging_run_material_allocations WHERE packaging_run_id=$1 AND material_id=$2", "20.000000", run, seasoningID)
	assertIntegrationStringArgs(t, ctx, "SELECT COALESCE(SUM(consumed_qty),0)::text FROM packaging_run_material_allocations WHERE packaging_run_id=$1 AND material_id=$2", "10.000000", run, pouchID)
	for _, code := range []string{"NET_WEIGHT", "SEAL", "LABEL", "PACKAGE_CONDITION", "COUNT"} {
		e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/manufacturing/packaging-runs/%d/checks%s", run, outletQ),
			"/manufacturing/packaging-runs/{id}/checks",
			map[string]any{"check_code": code, "observed": "PASS - integration fixture", "result": "PASS"}, ManufacturingAddPackagingCheck)
	}
	packagingCheckResponse := e2eCallOK(t, ownerToken, http.MethodGet, fmt.Sprintf("/manufacturing/packaging-runs/%d/checks%s", run, outletQ),
		"/manufacturing/packaging-runs/{id}/checks", nil, ManufacturingListPackagingChecks)
	var packagingChecksEnvelope struct {
		Data []struct {
			Code     string `json:"check_code"`
			Observed string `json:"observed"`
			Result   string `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(packagingCheckResponse.Body.Bytes(), &packagingChecksEnvelope); err != nil || len(packagingChecksEnvelope.Data) != 5 {
		t.Fatalf("packaging QC history must return five rows: count=%d err=%v body=%s", len(packagingChecksEnvelope.Data), err, packagingCheckResponse.Body.String())
	}
	for _, check := range packagingChecksEnvelope.Data {
		if check.Result != "PASS" || check.Observed == "" {
			t.Fatalf("packaging QC history has incomplete data: %+v", check)
		}
	}
	packRelease := e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/packaging-runs/%d/release%s", run, outletQ),
		"/manufacturing/packaging-runs/{id}/release", nil, ManufacturingReleasePackagingRun)
	fgLot := e2eDataID(t, packRelease, "finished_goods_lot_id")
	assertMaterialBalance(t, ctx, f, seasoningID, "RAW_MATERIAL", "80")
	finalBatchDetailResponse := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d%s", batch, outletQ),
		"/manufacturing/batches/{id}", nil, ManufacturingBatchDetailV2)
	var batchDetailCost struct {
		Materials []struct {
			ID            int64 `json:"material_id"`
			ActualCost    int64 `json:"actual_cost"`
			CostAvailable bool  `json:"cost_available"`
		} `json:"materials"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, finalBatchDetailResponse), &batchDetailCost); err != nil {
		t.Fatalf("decode batch actual material cost detail: %v (%s)", err, finalBatchDetailResponse.Body.String())
	}
	for _, materialID := range []int64{soyID, sagoID} {
		foundCost := false
		for _, line := range batchDetailCost.Materials {
			if line.ID == materialID {
				foundCost = line.CostAvailable && line.ActualCost > 0
			}
		}
		if !foundCost {
			t.Fatalf("batch detail must expose the snapshotted actual cost for material %d: %+v", materialID, batchDetailCost.Materials)
		}
	}
	packRunList := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/packaging-runs"+outletQ,
		"/manufacturing/packaging-runs", nil, ManufacturingListPackagingRuns)
	var packRunRows []struct {
		ID                int64 `json:"id"`
		BulkCost          int64 `json:"bulk_cost"`
		IngredientCost    int64 `json:"ingredient_cost"`
		PackagingCost     int64 `json:"packaging_component_cost"`
		ConversionCost    int64 `json:"conversion_cost"`
		TotalCost         int64 `json:"total_cost"`
		UnitCost          int64 `json:"unit_cost"`
		MaterialBreakdown []struct {
			MaterialID    int64  `json:"material_id"`
			ComponentType string `json:"component_type"`
			TotalCost     int64  `json:"total_cost"`
		} `json:"material_breakdown"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, packRunList), &packRunRows); err != nil {
		t.Fatalf("decode detailed packaging HPP: %v", err)
	}
	foundPackRunCost := false
	for _, row := range packRunRows {
		if row.ID == run {
			hasSeasoningLine, hasPouchLine := false, false
			for _, line := range row.MaterialBreakdown {
				if line.MaterialID == seasoningID && line.ComponentType == "PRODUCT_INGREDIENT" && line.TotalCost > 0 {
					hasSeasoningLine = true
				}
				if line.MaterialID == pouchID && line.ComponentType == "PACKAGING_COMPONENT" && line.TotalCost > 0 {
					hasPouchLine = true
				}
			}
			foundPackRunCost = row.BulkCost > 0 && row.IngredientCost > 0 && row.PackagingCost > 0 && row.ConversionCost == 2000 && row.TotalCost == row.BulkCost+row.IngredientCost+row.PackagingCost+row.ConversionCost && row.UnitCost > 0 && hasSeasoningLine && hasPouchLine
		}
	}
	if !foundPackRunCost {
		t.Fatalf("packaging run must expose detailed HPP categories: %s", packRunList.Body.String())
	}
	packagingRunsResponse := e2eCallOK(t, ownerToken, http.MethodGet, "/manufacturing/packaging-runs"+outletQ,
		"/manufacturing/packaging-runs", nil, ManufacturingListPackagingRuns)
	var packagingRunRows []struct {
		ID        int64  `json:"id"`
		BulkLotID int64  `json:"bulk_lot_id"`
		BatchID   int64  `json:"batch_id"`
		BatchCode string `json:"batch_code"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, packagingRunsResponse), &packagingRunRows); err != nil {
		t.Fatalf("decode packaging runs with batch lineage: %v (%s)", err, packagingRunsResponse.Body.String())
	}
	foundLinkedRun := false
	for _, item := range packagingRunRows {
		if item.ID == run {
			foundLinkedRun = item.BulkLotID == bulkLot && item.BatchID == batch && item.BatchCode != ""
		}
	}
	if !foundLinkedRun {
		t.Fatalf("packaging run must retain its source batch and bulk-lot identity: %+v", packagingRunRows)
	}
	postPackagingKitchenTimeline := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/batches/%d/process-steps%s", batch, outletQ),
		"/manufacturing/batches/{id}/process-steps", nil, ManufacturingListBatchProcessSteps)
	var finalKitchenRows []struct {
		Code   string `json:"step_code"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(e2eDataRaw(t, postPackagingKitchenTimeline), &finalKitchenRows); err != nil || len(finalKitchenRows) != 11 {
		t.Fatalf("packaging must stay outside the final 11-step kitchen timeline: %s (%v)", postPackagingKitchenTimeline.Body.String(), err)
	}
	for index, row := range finalKitchenRows {
		if row.Code != expectedSteps[index].code || row.Status != "COMPLETED" {
			t.Fatalf("packaging changes must not mutate the completed kitchen timeline: %+v", finalKitchenRows)
		}
	}
	finishedGoodsResponse := e2eCallOK(t, ownerToken, http.MethodGet, "/pos/finished-goods-lots"+outletQ,
		"/pos/finished-goods-lots", nil, ManufacturingListFinishedGoodsLots)
	var finishedGoodsEnvelope struct {
		Data []struct {
			ID                        int64 `json:"id"`
			PackagedBusinessProductID int64 `json:"packaged_business_product_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(finishedGoodsResponse.Body.Bytes(), &finishedGoodsEnvelope); err != nil {
		t.Fatalf("decode finished-goods API: %v (%s)", err, finishedGoodsResponse.Body.String())
	}
	foundFinishedLot := false
	for _, lot := range finishedGoodsEnvelope.Data {
		if lot.ID == fgLot && lot.PackagedBusinessProductID == packBP {
			foundFinishedLot = true
		}
	}
	if !foundFinishedLot {
		t.Fatalf("finished-goods API omitted packaged business product identity: %+v", finishedGoodsEnvelope.Data)
	}
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 10)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 10)
	assertIntegrationInt(t, ctx, "SELECT available_qty_g::bigint FROM bulk_inventory_lots WHERE id=$1", bulkLot, 220)
	assertMaterialBalance(t, ctx, f, pouchID, "RAW_MATERIAL", "10")
	var lineage int64
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM finished_goods_lots WHERE id=$1 AND packaging_run_id=$2 AND batch_id=$3 AND bulk_lot_id=$4", fgLot, run, batch, bulkLot).Scan(&lineage); err != nil || lineage != 1 {
		t.Fatalf("finished-goods lot lineage mismatch: count=%d err=%v", lineage, err)
	}

	// A cashier may sell with automatic FIFO/FEFO lot selection, but manual
	// lot choice and HPP visibility must stay opt-in.
	if _, err := db.Pool.Exec(ctx, "DELETE FROM outlet_member_permissions WHERE outlet_id=$1 AND user_id=$2 AND permission_key='sales.view_cost'", f.outletID, f.productionID); err != nil {
		t.Fatalf("revoke temporary HPP permission: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE outlet_members SET role='CASHIER' WHERE outlet_id=$1 AND user_id=$2 AND is_active=TRUE", f.outletID, f.productionID); err != nil {
		t.Fatalf("assign cashier role for POS test: %v", err)
	}
	if got := routePermissionCheck(t, productionToken, f.outletID, "pos.sell").Code; got != http.StatusNoContent {
		t.Fatalf("cashier should have pos.sell by default, got %d", got)
	}
	if got := routePermissionCheck(t, productionToken, f.outletID, "sales.view_lots").Code; got != http.StatusNoContent {
		t.Fatalf("cashier should be able to view available sales lots, got %d", got)
	}
	if got := routePermissionCheck(t, productionToken, f.outletID, "sales.select_batch").Code; got != http.StatusForbidden {
		t.Fatalf("cashier must not manually select a batch without an explicit grant, got %d", got)
	}
	lotsResponse := e2eCallRaw(t, productionToken, http.MethodGet,
		"/pos/finished-goods-lots"+outletQ+"&product_id="+strconv.FormatInt(posProduct, 10),
		"/pos/finished-goods-lots", nil, ManufacturingListFinishedGoodsLots)
	if lotsResponse.Code != http.StatusOK {
		t.Fatalf("cashier should be able to view available POS lots without HPP: %d %s", lotsResponse.Code, lotsResponse.Body.String())
	}
	var lotsEnvelope map[string]json.RawMessage
	if err := json.Unmarshal(lotsResponse.Body.Bytes(), &lotsEnvelope); err != nil {
		t.Fatalf("invalid cashier POS lot response: %s (%v)", lotsResponse.Body.String(), err)
	}
	var success bool
	var lots []map[string]json.RawMessage
	if err := json.Unmarshal(lotsEnvelope["success"], &success); err != nil || !success {
		t.Fatalf("cashier POS lot response not successful: %s", lotsResponse.Body.String())
	}
	if err := json.Unmarshal(lotsEnvelope["data"], &lots); err != nil || len(lots) != 1 {
		t.Fatalf("invalid cashier POS lot data: %s (%v)", lotsResponse.Body.String(), err)
	}
	if _, exists := lots[0]["unit_cost"]; exists {
		t.Fatal("cashier POS lot list leaked unit_cost")
	}
	if _, exists := lots[0]["total_cost"]; exists {
		t.Fatal("cashier POS lot list leaked total_cost")
	}
	cashierManualPayload, _ := json.Marshal(map[string]any{
		"items":    []map[string]any{{"product_id": posProduct, "qty": 1, "finished_goods_lot_id": fgLot}},
		"discount": 0, "payment_method": "CASH", "paid_amount": 5000,
		"payment_account_id": f.cashAccountID, "idempotency_key": "it-cashier-manual-" + strconv.FormatInt(time.Now().UnixNano(), 10),
	})
	manualDenied := e2eCallRaw(t, productionToken, http.MethodPost, "/transactions"+outletQ,
		"/transactions", cashierManualPayload, CreateTransaction)
	if manualDenied.Code != http.StatusForbidden {
		t.Fatalf("cashier without sales.select_batch must not select a lot manually: %d %s", manualDenied.Code, manualDenied.Body.String())
	}
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 10)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 10)
	cashierAutoPayload, _ := json.Marshal(map[string]any{
		"items":    []map[string]any{{"product_id": posProduct, "qty": 1}},
		"discount": 0, "payment_method": "CASH", "paid_amount": 5000,
		"payment_account_id": f.cashAccountID, "idempotency_key": "it-cashier-auto-" + strconv.FormatInt(time.Now().UnixNano(), 10),
	})
	cashierAutoSale := e2eCallOK(t, productionToken, http.MethodPost, "/transactions"+outletQ,
		"/transactions", cashierAutoPayload, CreateTransaction)
	cashierSaleData := e2eDataObject(t, cashierAutoSale, "transaction")
	cashierSaleID := e2eJSONInt64(t, cashierSaleData, "id")
	f.transactionIDs = append(f.transactionIDs, cashierSaleID)
	var cashierItemID, cashierLotID, cashierCost int64
	if err := db.Pool.QueryRow(ctx, "SELECT id,finished_goods_lot_id,total_cost_snapshot FROM transaction_items WHERE transaction_id=$1", cashierSaleID).
		Scan(&cashierItemID, &cashierLotID, &cashierCost); err != nil || cashierLotID != fgLot || cashierCost <= 0 {
		t.Fatalf("automatic POS lot selection did not snapshot lineage/HPP: item=%d lot=%d cost=%d err=%v", cashierItemID, cashierLotID, cashierCost, err)
	}
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 9)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 9)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 463000)
	cashierRefundBody, _ := json.Marshal(map[string]any{
		"reason": "integration test: owner refund cashier automatic sale",
		"items":  []map[string]any{{"transaction_item_id": cashierItemID, "disposition": "RESTOCK"}},
	})
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/transactions/%d/refund%s", cashierSaleID, outletQ),
		"/transactions/{id}/refund", cashierRefundBody, RefundTransaction)
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 10)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 10)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 458000)

	// Same-key concurrent retries must resolve to one committed POS sale.
	sameKey := "it-concurrent-same-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	samePayload, _ := json.Marshal(map[string]any{
		"items":    []map[string]any{{"product_id": posProduct, "qty": 1, "finished_goods_lot_id": fgLot}},
		"discount": 0, "payment_method": "CASH", "paid_amount": 5000,
		"payment_account_id": f.cashAccountID, "idempotency_key": sameKey,
	})
	sameKeyResponses := e2eConcurrentPOST(t, ownerToken, "/transactions"+outletQ, "/transactions", samePayload, 2)
	for _, response := range sameKeyResponses {
		if response.Code < 200 || response.Code >= 300 {
			t.Fatalf("same-key POS retry failed: %d %s", response.Code, response.Body.String())
		}
	}
	var sameKeyTxn int64
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM transactions WHERE cashier_id=$1 AND outlet_id=$2 AND idempotency_key=$3", f.ownerID, f.outletID, sameKey).Scan(&sameKeyTxn); err != nil {
		t.Fatalf("same-key concurrent sale was not stored: %v", err)
	}
	f.transactionIDs = append(f.transactionIDs, sameKeyTxn)
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM transactions WHERE cashier_id=$1 AND outlet_id=$2 AND idempotency_key=$3", 1, f.ownerID, f.outletID, sameKey)
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 9)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 9)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 463000)

	// Distinct concurrent orders cannot oversell the same one-lot stock.
	oversellKeyA := "it-oversell-a-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	oversellKeyB := "it-oversell-b-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	oversellPayloadA, _ := json.Marshal(map[string]any{
		"items":    []map[string]any{{"product_id": posProduct, "qty": 5, "finished_goods_lot_id": fgLot}},
		"discount": 0, "payment_method": "CASH", "paid_amount": 25000,
		"payment_account_id": f.cashAccountID, "idempotency_key": oversellKeyA,
	})
	oversellPayloadB, _ := json.Marshal(map[string]any{
		"items":    []map[string]any{{"product_id": posProduct, "qty": 5, "finished_goods_lot_id": fgLot}},
		"discount": 0, "payment_method": "CASH", "paid_amount": 25000,
		"payment_account_id": f.cashAccountID, "idempotency_key": oversellKeyB,
	})
	oversellResponses := e2eConcurrentPOSTPair(t, ownerToken, "/transactions"+outletQ, "/transactions", oversellPayloadA, oversellPayloadB)
	var oversellSaleID, oversellItemID int64
	successCount, conflictCount := 0, 0
	for _, response := range oversellResponses {
		switch response.Code {
		case http.StatusCreated, http.StatusOK:
			successCount++
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("unexpected concurrent oversell response %d: %s", response.Code, response.Body.String())
		}
	}
	if successCount != 1 || conflictCount != 1 {
		t.Fatalf("expected one checkout success and one stock conflict; got success=%d conflict=%d", successCount, conflictCount)
	}
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM transactions WHERE cashier_id=$1 AND outlet_id=$2 AND idempotency_key IN ($3,$4)", f.ownerID, f.outletID, oversellKeyA, oversellKeyB).Scan(&oversellSaleID); err != nil {
		t.Fatalf("single oversell winner not found: %v", err)
	}
	f.transactionIDs = append(f.transactionIDs, oversellSaleID)
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM transaction_items WHERE transaction_id=$1", oversellSaleID).Scan(&oversellItemID); err != nil {
		t.Fatalf("oversell winner item not found: %v", err)
	}
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM transactions WHERE cashier_id=$1 AND outlet_id=$2 AND idempotency_key IN ($3,$4)", 1, f.ownerID, f.outletID, oversellKeyA, oversellKeyB)
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 4)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 4)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 488000)

	oversellRefundBody, _ := json.Marshal(map[string]any{
		"reason": "integration test: refund oversell winner",
		"items":  []map[string]any{{"transaction_item_id": oversellItemID, "disposition": "RESTOCK"}},
	})
	e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/transactions/%d/refund%s", oversellSaleID, outletQ),
		"/transactions/{id}/refund", oversellRefundBody, RefundTransaction)
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 9)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 9)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 463000)

	idempotencyKey := "it-flow-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	salePayload := map[string]any{
		"items":    []map[string]any{{"product_id": posProduct, "qty": 1, "finished_goods_lot_id": fgLot}},
		"discount": 0, "payment_method": "CASH", "paid_amount": 5000,
		"payment_account_id": f.cashAccountID, "idempotency_key": idempotencyKey,
	}
	sale := e2eCallOK(t, ownerToken, http.MethodPost, "/transactions"+outletQ, "/transactions", salePayload, CreateTransaction)
	saleData := e2eDataObject(t, sale, "transaction")
	transactionID := e2eJSONInt64(t, saleData, "id")
	var itemID, lotSnap, batchSnap, runSnap, costSnap int64
	if err := db.Pool.QueryRow(ctx, "SELECT id,finished_goods_lot_id,production_batch_id,packaging_run_id,total_cost_snapshot FROM transaction_items WHERE transaction_id=$1", transactionID).
		Scan(&itemID, &lotSnap, &batchSnap, &runSnap, &costSnap); err != nil {
		t.Fatalf("POS lineage snapshot not found: %v", err)
	}
	if lotSnap != fgLot || batchSnap != batch || runSnap != run || costSnap <= 0 {
		t.Fatalf("invalid POS snapshot: lot=%d batch=%d run=%d cost=%d", lotSnap, batchSnap, runSnap, costSnap)
	}
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 8)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 8)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 468000)

	replay := e2eCallOK(t, ownerToken, http.MethodPost, "/transactions"+outletQ, "/transactions", salePayload, CreateTransaction)
	replayTxn := e2eDataObject(t, replay, "transaction")
	if e2eJSONInt64(t, replayTxn, "id") != transactionID {
		t.Fatal("idempotent replay returned another transaction")
	}
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 8)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 468000)
	assertIntegrationInt(t, ctx, "SELECT count(*) FROM transactions WHERE id=$1", transactionID, 1)
	f.transactionIDs = append(f.transactionIDs, transactionID)

	refundBody, _ := json.Marshal(map[string]any{
		"reason": "Integration test: pengembalian barang",
		"items":  []map[string]any{{"transaction_item_id": itemID, "disposition": "RESTOCK"}},
	})
	refund := e2eCallOK(t, ownerToken, http.MethodPost, fmt.Sprintf("/transactions/%d/refund%s", transactionID, outletQ),
		"/transactions/{id}/refund", refundBody, RefundTransaction)
	_ = refund
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 9)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 9)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 463000)
	assertIntegrationInt(t, ctx, "SELECT count(*) FROM business_financial_movements WHERE source_type='TRANSACTION' AND source_id=$1 AND movement_type='POS_REFUND' AND direction='OUT'", transactionID, 1)

	// Finished-goods transfer keeps manufacturing lineage across outlets.
	var destinationProductID int64
	destinationSKU := "IT-DEST-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := db.Pool.QueryRow(ctx, `
		INSERT INTO products(name,sku,category,price,cost,stock,min_stock,unit,is_active,outlet_id,business_product_id,packaging_profile_id)
		VALUES('Keripik Tempe Sagu tujuan IT',$1,'Keripik',5000,0,0,0,'pcs',TRUE,$2,$3,$4)
		RETURNING id
	`, destinationSKU, f.destinationOutletID, packBP, profile).Scan(&destinationProductID); err != nil {
		t.Fatalf("create destination POS product: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO packaging_profile_outlets(business_id,profile_id,outlet_id,product_id)
		VALUES($1,$2,$3,$4)
	`, f.businessID, profile, f.destinationOutletID, destinationProductID); err != nil {
		t.Fatalf("map packaging profile to destination outlet: %v", err)
	}
	var movementCountBefore int64
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM business_financial_movements WHERE business_id=$1", f.businessID).Scan(&movementCountBefore); err != nil {
		t.Fatalf("count financial movements before transfer: %v", err)
	}
	finishedTransfer := e2ePostID(t, ownerToken, http.MethodPost, "/manufacturing/transfers"+outletQ,
		"/manufacturing/transfers", ManufacturingCreateTransfer, map[string]any{
			"destination_outlet_id": f.destinationOutletID,
			"note":                  "E2E finished goods lineage transfer",
			"items": []map[string]any{{
				"item_type": "FINISHED_GOOD", "finished_goods_lot_id": fgLot,
				"destination_product_id": destinationProductID, "quantity": "2",
			}},
		})
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 9)
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 9)
	e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/transfers/%d/ship%s", finishedTransfer, outletQ),
		"/manufacturing/transfers/{id}/ship", nil, ManufacturingShipTransfer)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", fgLot, 7)
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", posProduct, 7)
	var finishedTransferItemID int64
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM inventory_transfer_items WHERE transfer_id=$1", finishedTransfer).Scan(&finishedTransferItemID); err != nil {
		t.Fatalf("find finished-goods transfer item: %v", err)
	}
	e2eCallOK(t, ownerToken, http.MethodPut, fmt.Sprintf("/manufacturing/transfers/%d/receive%s", finishedTransfer, destinationQ),
		"/manufacturing/transfers/{id}/receive",
		map[string]any{"items": []map[string]any{{
			"transfer_item_id": finishedTransferItemID, "received_qty": "1",
			"damaged_qty": "1", "note": "Satu kemasan rusak dalam perjalanan",
		}}}, ManufacturingReceiveTransfer)
	assertIntegrationString(t, ctx, "SELECT status FROM inventory_transfers WHERE id=$1", finishedTransfer, "RECEIVED")
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM inventory_transfer_items WHERE transfer_id=$1 AND received_qty=1 AND damaged_qty=1 AND short_qty=0 AND finished_goods_lot_id=$2 AND destination_product_id=$3", 1, finishedTransfer, fgLot, destinationProductID)
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", destinationProductID, 1)
	var destinationLotID, destinationLotUnitCost int64
	if err := db.Pool.QueryRow(ctx, `
		SELECT id,unit_cost FROM finished_goods_lots
		WHERE outlet_id=$1 AND product_id=$2 AND packaging_run_id=$3 AND lot_code LIKE 'TRF-FG-%' AND status='AVAILABLE'
		ORDER BY id DESC LIMIT 1
	`, f.destinationOutletID, destinationProductID, run).Scan(&destinationLotID, &destinationLotUnitCost); err != nil {
		t.Fatalf("find transferred finished-goods lot: %v", err)
	}
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", destinationLotID, 1)
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM finished_goods_lots WHERE outlet_id=$1 AND product_id=$2 AND packaging_run_id=$3 AND status='HOLD' AND available_qty=1", 1, f.destinationOutletID, destinationProductID, run)
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM finished_goods_lots WHERE id=$1 AND packaged_business_product_id=$2 AND packaging_profile_id=$3 AND packaging_run_id=$4 AND bulk_lot_id=$5 AND batch_id=$6", 1, destinationLotID, packBP, profile, run, bulkLot, batch)
	assertIntegrationInt(t, ctx, "SELECT count(*) FROM business_financial_movements WHERE business_id=$1", f.businessID, movementCountBefore)
	finishedTransferDetail := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/manufacturing/transfers/%d%s", finishedTransfer, destinationQ),
		"/manufacturing/transfers/{id}", nil, ManufacturingGetTransfer)
	finishedDetailData := e2eData(t, finishedTransferDetail)
	var finishedDetailItems []map[string]json.RawMessage
	if err := json.Unmarshal(finishedDetailData["items"], &finishedDetailItems); err != nil || len(finishedDetailItems) != 1 {
		t.Fatalf("finished-goods transfer detail missing its line: %s (%v)", finishedTransferDetail.Body.String(), err)
	}
	var finishedDamaged string
	_ = json.Unmarshal(finishedDetailItems[0]["damaged_qty"], &finishedDamaged)
	if finishedDamaged != "1.000000" {
		t.Fatalf("finished-goods transfer detail lost damaged quantity: %s", finishedDamaged)
	}
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", f.cashAccountID, 463000)

	// The transferred lot remains sellable and traceable at the destination.
	var destinationCashID int64
	if err := db.Pool.QueryRow(ctx, `
		INSERT INTO business_financial_accounts(business_id,outlet_id,code,name,payment_method,current_balance)
		VALUES($1,$2,$3,'IT Destination Cash','CASH',0) RETURNING id
	`, f.businessID, f.destinationOutletID, "DEST-CASH-"+strconv.FormatInt(time.Now().UnixNano(), 10)).Scan(&destinationCashID); err != nil {
		t.Fatalf("create destination cash account: %v", err)
	}
	destinationSale := e2eCallOK(t, ownerToken, http.MethodPost, "/transactions"+destinationQ, "/transactions",
		map[string]any{
			"items":    []map[string]any{{"product_id": destinationProductID, "qty": 1, "finished_goods_lot_id": destinationLotID}},
			"discount": 0, "payment_method": "CASH", "paid_amount": 5000,
			"payment_account_id": destinationCashID,
			"idempotency_key":    "it-destination-sale-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		}, CreateTransaction)
	destinationSaleData := e2eDataObject(t, destinationSale, "transaction")
	destinationSaleID := e2eJSONInt64(t, destinationSaleData, "id")
	f.transactionIDs = append(f.transactionIDs, destinationSaleID)
	var destinationItemLotID, destinationItemCost, destinationItemBatchID, destinationItemRunID int64
	if err := db.Pool.QueryRow(ctx, `
		SELECT finished_goods_lot_id,total_cost_snapshot,production_batch_id,packaging_run_id
		FROM transaction_items WHERE transaction_id=$1
	`, destinationSaleID).Scan(&destinationItemLotID, &destinationItemCost, &destinationItemBatchID, &destinationItemRunID); err != nil {
		t.Fatalf("destination POS manufacturing snapshot: %v", err)
	}
	if destinationItemLotID != destinationLotID || destinationItemCost != destinationLotUnitCost ||
		destinationItemBatchID != batch || destinationItemRunID != run {
		t.Fatalf("destination POS lineage/cost snapshot mismatch lot=%d cost=%d batch=%d run=%d",
			destinationItemLotID, destinationItemCost, destinationItemBatchID, destinationItemRunID)
	}
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", destinationProductID, 0)
	assertIntegrationInt(t, ctx, "SELECT available_qty::bigint FROM finished_goods_lots WHERE id=$1", destinationLotID, 0)
	assertIntegrationIntArgs(t, ctx, "SELECT count(*) FROM finished_goods_lots WHERE outlet_id=$1 AND product_id=$2 AND packaging_run_id=$3 AND status='HOLD' AND available_qty=1", 1, f.destinationOutletID, destinationProductID, run)
	assertIntegrationInt(t, ctx, "SELECT current_balance FROM business_financial_accounts WHERE id=$1", destinationCashID, 5000)
}

func assertRecipeCalculationCostVisibility(t *testing.T, rec *httptest.ResponseRecorder, want bool) {
	t.Helper()
	data := e2eData(t, rec)
	_, hasTotal := data["estimated_material_cost"]
	var materials []map[string]json.RawMessage
	if err := json.Unmarshal(data["materials"], &materials); err != nil || len(materials) == 0 {
		t.Fatalf("recipe calculation has no material lines: %s", rec.Body.String())
	}
	if hasTotal != want {
		t.Fatalf("estimated_material_cost visible=%v, want %v: %s", hasTotal, want, rec.Body.String())
	}
	for i, material := range materials {
		_, hasAverage := material["average_unit_cost"]
		_, hasEstimated := material["estimated_cost"]
		if hasAverage != want || hasEstimated != want {
			t.Fatalf("material line %d cost visibility average=%v estimated=%v, want %v: %s", i, hasAverage, hasEstimated, want, rec.Body.String())
		}
	}
}

func e2eCreateMaterial(t *testing.T, token, outletQ, code, name, dimension, unit string, packaging bool) int64 {
	t.Helper()
	payload := map[string]any{"code": "IT-" + code + "-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		"name": name, "category": "IT", "dimension": dimension, "base_unit_code": unit,
		"is_packaging_material": packaging}
	rec := e2eCallOK(t, token, http.MethodPost, "/manufacturing/materials"+outletQ,
		"/manufacturing/materials", payload, ManufacturingCreateMaterial)
	return e2eDataID(t, rec, "id")
}
func e2eReceiveMaterial(t *testing.T, token, outletQ string, id int64, quantity, unit string, cost, accountID int64) {
	t.Helper()
	payload := map[string]any{"quantity": quantity, "unit_code": unit, "total_cost": cost,
		"supplier_name": "Integration vendor", "lot_code": fmt.Sprintf("IT-RCV-%d-%d", id, time.Now().UnixNano()),
		"payment_account_id": accountID, "paid_amount": cost}
	e2eCallOK(t, token, http.MethodPost, fmt.Sprintf("/manufacturing/materials/%d/receive%s", id, outletQ),
		"/manufacturing/materials/{id}/receive", payload, ManufacturingReceiveMaterial)
}
func e2eCreateBusinessProduct(t *testing.T, token, outletQ, kind, name, unit string) int64 {
	t.Helper()
	payload := map[string]any{"code": "IT-" + kind + "-" + strconv.FormatInt(time.Now().UnixNano(), 10),
		"name": name, "category": "Keripik", "product_kind": kind, "unit": unit}
	rec := e2eCallOK(t, token, http.MethodPost, "/manufacturing/products"+outletQ,
		"/manufacturing/products", payload, ManufacturingCreateBusinessProduct)
	return e2eDataID(t, rec, "id")
}
func e2ePostID(t *testing.T, token string, method, path, route string, handler http.HandlerFunc, payload map[string]any) int64 {
	t.Helper()
	rec := e2eCallOK(t, token, method, path, route, payload, handler)
	return e2eDataID(t, rec, "id")
}
func e2eCallRaw(t *testing.T, token, method, path, route string, payload any, handler http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if payload != nil {
		if raw, ok := payload.([]byte); ok {
			body = raw
		} else {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal %s payload: %v", route, err)
			}
		}
	}
	router := chi.NewRouter()
	router.Use(middleware.RequireAuth)
	router.Method(method, route, handler)
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func e2eCallOK(t *testing.T, token, method, path, route string, payload any, handler http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	rec := e2eCallRaw(t, token, method, path, route, payload, handler)
	var env struct {
		Success bool `json:"success"`
		Error   *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("expected JSON envelope status=%d body=%s: %v", rec.Code, rec.Body.String(), err)
	}
	if rec.Code < 200 || rec.Code >= 300 || !env.Success {
		message := ""
		if env.Error != nil {
			message = env.Error.Message
		}
		t.Fatalf("API failed %s status=%d error=%s body=%s", route, rec.Code, message, rec.Body.String())
	}
	return rec
}

func e2eDataRaw(t *testing.T, rec *httptest.ResponseRecorder) json.RawMessage {
	t.Helper()
	var env struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Success {
		t.Fatalf("invalid response envelope: %s", rec.Body.String())
	}
	return env.Data
}

func e2eData(t *testing.T, rec *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var env struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Success {
		t.Fatalf("invalid response envelope: %s", rec.Body.String())
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("expected object response data: %s", string(env.Data))
	}
	return data
}
func e2eDataID(t *testing.T, rec *httptest.ResponseRecorder, key string) int64 {
	t.Helper()
	var value int64
	if err := json.Unmarshal(e2eData(t, rec)[key], &value); err != nil || value <= 0 {
		t.Fatalf("missing positive data.%s in %s", key, rec.Body.String())
	}
	return value
}
func e2eDataObject(t *testing.T, rec *httptest.ResponseRecorder, key string) map[string]json.RawMessage {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal(e2eData(t, rec)[key], &object); err != nil {
		t.Fatalf("missing data.%s: %s", key, rec.Body.String())
	}
	return object
}
func e2eJSONInt64(t *testing.T, data map[string]json.RawMessage, key string) int64 {
	t.Helper()
	var value int64
	if err := json.Unmarshal(data[key], &value); err != nil {
		t.Fatalf("invalid %s: %s", key, string(data[key]))
	}
	return value
}

func assertIntegrationStringArgs(t *testing.T, ctx context.Context, sql, want string, args ...any) {
	t.Helper()
	var got string
	if err := db.Pool.QueryRow(ctx, sql, args...).Scan(&got); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	if got != want {
		t.Fatalf("query %q returned %q, want %q", sql, got, want)
	}
}

func assertMaterialBalance(t *testing.T, ctx context.Context, f *integrationFixture, materialID int64, locationType, want string) {
	t.Helper()
	var got string
	err := db.Pool.QueryRow(ctx, "SELECT b.on_hand_qty::text FROM material_stock_balances b JOIN inventory_locations l ON l.id=b.location_id WHERE b.outlet_id=$1 AND b.material_id=$2 AND l.location_type=$3",
		f.outletID, materialID, locationType).Scan(&got)
	gotQty, gotErr := decimal.NewFromString(got)
	wantQty, wantErr := decimal.NewFromString(want)
	if err != nil || gotErr != nil || wantErr != nil || !gotQty.Equal(wantQty) {
		t.Fatalf("material %d at %s expected %s got %q err=%v parseErr=%v/%v", materialID, locationType, want, got, err, gotErr, wantErr)
	}
}

func e2eConcurrentPOST(t *testing.T, token, path, route string, payload []byte, count int) []*httptest.ResponseRecorder {
	t.Helper()
	results := make(chan *httptest.ResponseRecorder, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			router := chi.NewRouter()
			router.Use(middleware.RequireAuth)
			router.Post(route, CreateTransaction)
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			results <- rec
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	out := make([]*httptest.ResponseRecorder, 0, count)
	for rec := range results {
		out = append(out, rec)
	}
	return out
}

func e2eConcurrentPOSTPair(t *testing.T, token, path, route string, first, second []byte) []*httptest.ResponseRecorder {
	t.Helper()
	results := make(chan *httptest.ResponseRecorder, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, payload := range [][]byte{first, second} {
		payload := payload
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			router := chi.NewRouter()
			router.Use(middleware.RequireAuth)
			router.Post(route, CreateTransaction)
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			results <- rec
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	out := make([]*httptest.ResponseRecorder, 0, 2)
	for rec := range results {
		out = append(out, rec)
	}
	return out
}

func assertIntegrationIntArgs(t *testing.T, ctx context.Context, query string, want int64, args ...any) {
	t.Helper()
	var got int64
	if err := db.Pool.QueryRow(ctx, query, args...).Scan(&got); err != nil {
		t.Fatalf("query %q failed: %v", query, err)
	}
	if got != want {
		t.Fatalf("query %q returned %d, want %d", query, got, want)
	}
}

func assertMaterialBalanceAtOutlet(t *testing.T, ctx context.Context, businessID, outletID, materialID int64, locationType, want string) {
	t.Helper()
	var got string
	err := db.Pool.QueryRow(ctx, "SELECT b.on_hand_qty::text FROM material_stock_balances b JOIN inventory_locations l ON l.id=b.location_id WHERE b.business_id=$1 AND b.outlet_id=$2 AND b.material_id=$3 AND l.location_type=$4",
		businessID, outletID, materialID, locationType).Scan(&got)
	gotQty, gotErr := decimal.NewFromString(got)
	wantQty, wantErr := decimal.NewFromString(want)
	if err != nil || gotErr != nil || wantErr != nil || !gotQty.Equal(wantQty) {
		t.Fatalf("material %d at outlet %d %s expected %s got %q err=%v parseErr=%v/%v", materialID, outletID, locationType, want, got, err, gotErr, wantErr)
	}
}
