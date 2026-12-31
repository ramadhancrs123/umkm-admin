package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/neuralforgeio/internal/auth"
	"github.com/neuralforgeio/internal/db"
)

// Verifies that the legacy /production contract used by the existing owner UI
// remains functional after the new canonical inventory/manufacturing schema.
func TestLegacyProductionAPICompatibilityIntegration(t *testing.T) {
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

	fixture := newIntegrationFixture(t, ctx)
	defer fixture.cleanup(t)
	ownerToken, err := auth.GenerateToken(fixture.ownerID, "IT Owner", fixture.ownerEmail, "OWNER")
	if err != nil {
		t.Fatal(err)
	}
	outletQ := "?outlet_id=" + strconv.FormatInt(fixture.outletID, 10)

	// 1) Existing page's initial parallel reads.
	for _, request := range []struct {
		path   string
		route  string
		handle http.HandlerFunc
	}{
		{"/production/overview" + outletQ, "/production/overview", ProductionOverview},
		{"/production/materials" + outletQ, "/production/materials", ProductionListMaterials},
		{"/production/material-movements?limit=100" + "&outlet_id=" + strconv.FormatInt(fixture.outletID, 10), "/production/material-movements", ProductionListMaterialMovements},
		{"/production/experiments" + outletQ, "/production/experiments", ProductionListExperiments},
		{"/products?all=true&outlet_id=" + strconv.FormatInt(fixture.outletID, 10), "/products", ListProducts},
		{"/production/recipes" + outletQ, "/production/recipes", ProductionListRecipes},
		{"/production/batches" + outletQ, "/production/batches", ProductionListBatches},
	} {
		e2eCallOK(t, ownerToken, http.MethodGet, request.path, request.route, nil, request.handle)
	}

	// 2) Legacy material master + receiving payload. Unit and unit_cost are
	// deliberately expressed in the API's normalized base unit returned to UI.
	materialCode := "LEGACY-KDL-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	material := e2eCallOK(t, ownerToken, http.MethodPost, "/production/materials"+outletQ,
		"/production/materials", map[string]any{
			"code": materialCode, "name": "Kedelai legacy integration",
			"category": "Bahan baku", "unit": "g", "min_stock_qty": 100,
		}, ProductionCreateMaterial)
	materialID := e2eDataID(t, material, "id")
	var linkedCategory string
	var linkedCategoryBusiness int64
	if err := pool.QueryRow(ctx, `
		SELECT mc.name,mc.business_id
		FROM raw_materials rm
		JOIN material_categories mc ON mc.id=rm.category_id AND mc.business_id=rm.business_id
		WHERE rm.id=$1
	`, materialID).Scan(&linkedCategory, &linkedCategoryBusiness); err != nil {
		t.Fatalf("legacy material was not assigned a business category: %v", err)
	}
	if linkedCategory != "Bahan baku" || linkedCategoryBusiness != fixture.businessID {
		t.Fatalf("legacy material category mapping mismatch name=%q business=%d", linkedCategory, linkedCategoryBusiness)
	}
	e2eCallOK(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/production/materials/%d/receive%s", materialID, outletQ),
		"/production/materials/{id}/receive",
		map[string]any{
			"quantity": 2000, "unit_cost": 15,
			"supplier_name": "Pemasok pengujian", "note": "LEGACY CONTRACT TEST",
		}, ProductionReceiveMaterial)
	materialList := e2eCallOK(t, ownerToken, http.MethodGet, "/production/materials"+outletQ,
		"/production/materials", nil, ProductionListMaterials)
	movementList := e2eCallOK(t, ownerToken, http.MethodGet,
		"/production/material-movements?limit=100&outlet_id="+strconv.FormatInt(fixture.outletID, 10),
		"/production/material-movements", nil, ProductionListMaterialMovements)
	assertLegacyEnvelopeArray(t, materialList)
	assertLegacyEnvelopeArray(t, movementList)
	assertIntegrationInt(t, ctx, "SELECT stock_qty::bigint FROM raw_materials WHERE id=$1", materialID, 2000)

	// 3) Experiment CRUD + measurements exactly as the existing UI submits.
	experimentCode := "LEGACY-RND-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	experiment := e2eCallOK(t, ownerToken, http.MethodPost, "/production/experiments"+outletQ,
		"/production/experiments", map[string]any{
			"code":                  experimentCode,
			"objective":             "Validasi bentuk response eksperimen lama",
			"hypothesis":            "API lama tetap kompatibel",
			"formula_note":          "Integration fixture only",
			"soybean_weight_basis":  "DRY_SOYBEAN_INPUT",
			"starch_addition_stage": "AFTER_FERMENTATION",
			"source_reference":      "internal integration test",
			"experiment_date":       time.Now().Format("2006-01-02"),
		}, ProductionCreateExperiment)
	experimentID := e2eDataID(t, experiment, "id")
	e2eCallOK(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/production/experiments/%d/measurements%s", experimentID, outletQ),
		"/production/experiments/{id}/measurements",
		map[string]any{
			"process_stage": "PREPARATION", "parameter": "Berat kedelai kering",
			"measured_value": 2000, "unit": "g", "note": "Legacy UI integration",
		}, ProductionCreateExperimentMeasurement)
	measurementList := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/production/experiments/%d/measurements%s", experimentID, outletQ),
		"/production/experiments/{id}/measurements", nil, ProductionListExperimentMeasurements)
	assertLegacyEnvelopeArray(t, measurementList)
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/production/experiments/%d%s", experimentID, outletQ),
		"/production/experiments/{id}", map[string]any{
			"status": "TESTING", "conclusion": "", "decision": "",
		}, ProductionUpdateExperiment)

	// 4) Recipe and batch creation use the old JSON contract (product_id,
	// basis_output_qty, items[{material_id,quantity,note}]).
	recipe := e2eCallOK(t, ownerToken, http.MethodPost, "/production/recipes"+outletQ,
		"/production/recipes", map[string]any{
			"product_id":       fixture.productID,
			"name":             "Legacy recipe compatibility",
			"basis_output_qty": 10,
			"instructions":     "Legacy endpoint test; not a production formula.",
			"experiment_id":    experimentID,
			"items": []map[string]any{{
				"material_id": materialID, "quantity": 1000, "note": "base quantity in g",
			}},
		}, ProductionCreateRecipe)
	recipeID := e2eDataID(t, recipe, "id")
	e2eCallOK(t, ownerToken, http.MethodGet, "/production/recipes"+outletQ,
		"/production/recipes", nil, ProductionListRecipes)

	batch := e2eCallOK(t, ownerToken, http.MethodPost, "/production/batches"+outletQ,
		"/production/batches", map[string]any{
			"recipe_id": recipeID, "planned_output_qty": 10,
			"experiment_id": experimentID, "notes": "Legacy compatibility batch",
		}, ProductionCreateBatch)
	batchID := e2eDataID(t, batch, "id")
	e2eCallOK(t, ownerToken, http.MethodGet, "/production/batches"+outletQ,
		"/production/batches", nil, ProductionListBatches)
	e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/production/batches/%d/detail%s", batchID, outletQ),
		"/production/batches/{id}/detail", nil, ProductionBatchDetail)

	// Draft measurements are accepted before production starts.
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/production/batches/%d/measurements%s", batchID, outletQ),
		"/production/batches/{id}/measurements",
		map[string]any{
			"soybean_dry_weight_g": 2000,
			"starter_weight_g":     2,
		}, ProductionUpdateBatchMeasurements)
	// Draft must not consume raw material; start issues the scaled 1,000 g.
	assertIntegrationInt(t, ctx, "SELECT stock_qty::bigint FROM raw_materials WHERE id=$1", materialID, 2000)
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/production/batches/%d/start%s", batchID, outletQ),
		"/production/batches/{id}/start", nil, ProductionStartBatch)
	assertMaterialBalance(t, ctx, fixture, materialID, "RAW_MATERIAL", "1000")

	// Actual usage below issued quantity must return the remaining WIP on release.
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/production/batches/%d/materials%s", batchID, outletQ),
		"/production/batches/{id}/materials",
		map[string]any{"material_id": materialID, "actual_qty": 900},
		ProductionSetMaterialUsage)
	e2eCallOK(t, ownerToken, http.MethodPost,
		fmt.Sprintf("/production/batches/%d/costs%s", batchID, outletQ),
		"/production/batches/{id}/costs",
		map[string]any{"category": "LABOUR", "description": "Biaya tenaga kerja legacy IT", "amount": 10000},
		ProductionAddBatchCost)
	for _, checkCode := range []string{"RAW_MATERIAL", "FERMENTATION", "SLICING", "FRYING", "COOLING", "PACKAGING"} {
		e2eCallOK(t, ownerToken, http.MethodPost,
			fmt.Sprintf("/production/batches/%d/checks%s", batchID, outletQ),
			"/production/batches/{id}/checks",
			map[string]any{
				"check_code": checkCode, "observed": "PASS - legacy contract fixture",
				"result": "PASS", "notes": "legacy UI compatibility test",
			}, ProductionAddBatchCheck)
	}
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/production/batches/%d/complete%s", batchID, outletQ),
		"/production/batches/{id}/complete",
		map[string]any{"good_output_qty": 10, "rejected_output_qty": 0, "notes": "Legacy API test complete"},
		ProductionCompleteBatch)
	e2eCallOK(t, ownerToken, http.MethodPut,
		fmt.Sprintf("/production/batches/%d/release%s", batchID, outletQ),
		"/production/batches/{id}/release", nil, ProductionReleaseBatch)

	// The page's detail/list/overview shapes remain readable after the lifecycle.
	detail := e2eCallOK(t, ownerToken, http.MethodGet,
		fmt.Sprintf("/production/batches/%d/detail%s", batchID, outletQ),
		"/production/batches/{id}/detail", nil, ProductionBatchDetail)
	assertLegacyEnvelopeObject(t, detail, "batch")
	e2eCallOK(t, ownerToken, http.MethodGet, "/production/batches"+outletQ,
		"/production/batches", nil, ProductionListBatches)
	e2eCallOK(t, ownerToken, http.MethodGet, "/production/overview"+outletQ,
		"/production/overview", nil, ProductionOverview)

	assertIntegrationString(t, ctx, "SELECT status FROM production_batches WHERE id=$1", batchID, "RELEASED")
	assertIntegrationInt(t, ctx, "SELECT stock::bigint FROM products WHERE id=$1", fixture.productID, 15)
	assertMaterialBalance(t, ctx, fixture, materialID, "RAW_MATERIAL", "1100")
	assertIntegrationInt(t, ctx, "SELECT count(*) FROM production_batch_materials WHERE batch_id=$1 AND actual_qty=900", batchID, 1)
	assertIntegrationInt(t, ctx, "SELECT count(*) FROM material_stock_movements WHERE material_id=$1", materialID, 4)
}

func assertLegacyEnvelopeArray(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	var env struct {
		Success bool              `json:"success"`
		Data    []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Success || env.Data == nil {
		t.Fatalf("legacy response data must be an array: %s err=%v", rec.Body.String(), err)
	}
}

func assertLegacyEnvelopeObject(t *testing.T, rec *httptest.ResponseRecorder, key string) {
	t.Helper()
	data := e2eData(t, rec)
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data[key], &obj); err != nil || obj == nil {
		t.Fatalf("legacy response data.%s must be an object: %s err=%v", key, rec.Body.String(), err)
	}
}
