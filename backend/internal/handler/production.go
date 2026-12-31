package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/neuralforgeio/internal/db"
	"github.com/neuralforgeio/internal/middleware"
	"github.com/shopspring/decimal"
)

const (
	// Current Keripik Tempe Sagu quality standard.
	productionCheckOilDraining       = "OIL_DRAINING"
	productionCheckTextureMoisture   = "TEXTURE_MOISTURE"
	productionCheckColorDoneness     = "COLOR_DONENESS"
	productionCheckAromaTaste        = "AROMA_TASTE"
	productionCheckPhysicalIntegrity = "PHYSICAL_INTEGRITY"
	productionCheckPrepackTemp       = "PREPACK_TEMP"

	// Legacy codes remain readable for historical and legacy production flows.
	legacyProductionCheckRaw        = "RAW_MATERIAL"
	legacyProductionCheckFermentasi = "FERMENTATION"
	legacyProductionCheckIris       = "SLICING"
	legacyProductionCheckGoreng     = "FRYING"
	legacyProductionCheckDingin     = "COOLING"
	legacyProductionCheckKemas      = "PACKAGING"
)

var productionRequiredChecks = []string{
	productionCheckOilDraining,
	productionCheckTextureMoisture,
	productionCheckColorDoneness,
	productionCheckAromaTaste,
	productionCheckPhysicalIntegrity,
	productionCheckPrepackTemp,
}

var legacyProductionRequiredChecks = []string{
	legacyProductionCheckRaw,
	legacyProductionCheckFermentasi,
	legacyProductionCheckIris,
	legacyProductionCheckGoreng,
	legacyProductionCheckDingin,
	legacyProductionCheckKemas,
}

type ProductionMaterialInput struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	Unit        string  `json:"unit"`
	MinStockQty float64 `json:"min_stock_qty"`
}
type MaterialReceiveInput struct {
	Quantity     float64 `json:"quantity"`
	UnitCost     int64   `json:"unit_cost"`
	SupplierName string  `json:"supplier_name"`
	Note         string  `json:"note"`
}
type ProductionExperimentMeasurement struct {
	ID            int64     `json:"id"`
	ExperimentID  int64     `json:"experiment_id"`
	ProcessStage  string    `json:"process_stage"`
	Parameter     string    `json:"parameter"`
	MeasuredValue float64   `json:"measured_value"`
	Unit          string    `json:"unit"`
	Note          string    `json:"note"`
	MeasuredBy    int64     `json:"measured_by"`
	MeasuredAt    time.Time `json:"measured_at"`
}
type ProductionExperimentMeasurementInput struct {
	ProcessStage  string  `json:"process_stage"`
	Parameter     string  `json:"parameter"`
	MeasuredValue float64 `json:"measured_value"`
	Unit          string  `json:"unit"`
	Note          string  `json:"note"`
}
type ProductionBatchMeasurementsInput struct {
	SoybeanDryWeightG               *float64 `json:"soybean_dry_weight_g"`
	SoybeanCookedDrainedWeightG     *float64 `json:"soybean_cooked_drained_weight_g"`
	SoybeanAfterFermentationWeightG *float64 `json:"soybean_after_fermentation_weight_g"`
	SagoFlourWeightG                *float64 `json:"sago_flour_weight_g"`
	TapiocaFlourWeightG             *float64 `json:"tapioca_flour_weight_g"`
	StarterWeightG                  *float64 `json:"starter_weight_g"`
	SlicedMixWeightG                *float64 `json:"sliced_mix_weight_g"`
	FriedGrossWeightG               *float64 `json:"fried_gross_weight_g"`
	SaleableWeightG                 *float64 `json:"saleable_weight_g"`
	RejectedWeightG                 *float64 `json:"rejected_weight_g"`
	CrumbWeightG                    *float64 `json:"crumb_weight_g"`
	PackageNetWeightG               *float64 `json:"package_net_weight_g"`
}
type ProductionCostInput struct {
	Category    string `json:"category"`
	Description string `json:"description"`
	Amount      int64  `json:"amount"`
}
type ProductionCheckInput struct {
	CheckCode string `json:"check_code"`
	Observed  string `json:"observed"`
	Result    string `json:"result"`
	Notes     string `json:"notes"`
}

type ProductionMaterial struct {
	ID              int64   `json:"id"`
	Code            string  `json:"code"`
	Name            string  `json:"name"`
	Category        string  `json:"category"`
	Unit            string  `json:"unit"`
	StockQty        float64 `json:"stock_qty"`
	MinStockQty     float64 `json:"min_stock_qty"`
	AverageUnitCost int64   `json:"average_unit_cost"`
	IsActive        bool    `json:"is_active"`
}

type ProductionBatchRow struct {
	ID                              int64     `json:"id"`
	BatchCode                       string    `json:"batch_code"`
	RecipeID                        int64     `json:"recipe_id"`
	RecipeName                      string    `json:"recipe_name"`
	RecipeVersion                   int       `json:"recipe_version"`
	ProductID                       int64     `json:"product_id"`
	ProductName                     string    `json:"product_name"`
	ProductUnit                     string    `json:"product_unit"`
	ExperimentCode                  string    `json:"experiment_code"`
	PlannedOutputQty                int       `json:"planned_output_qty"`
	GoodOutputQty                   int       `json:"good_output_qty"`
	RejectedOutputQty               int       `json:"rejected_output_qty"`
	Status                          string    `json:"status"`
	MaterialCost                    int64     `json:"material_cost"`
	ConversionCost                  int64     `json:"conversion_cost"`
	TotalCost                       int64     `json:"total_cost"`
	UnitCost                        int64     `json:"unit_cost"`
	Notes                           string    `json:"notes"`
	SoybeanDryWeightG               *float64  `json:"soybean_dry_weight_g"`
	SoybeanCookedDrainedWeightG     *float64  `json:"soybean_cooked_drained_weight_g"`
	SoybeanAfterFermentationWeightG *float64  `json:"soybean_after_fermentation_weight_g"`
	SagoFlourWeightG                *float64  `json:"sago_flour_weight_g"`
	TapiocaFlourWeightG             *float64  `json:"tapioca_flour_weight_g"`
	StarterWeightG                  *float64  `json:"starter_weight_g"`
	SlicedMixWeightG                *float64  `json:"sliced_mix_weight_g"`
	FriedGrossWeightG               *float64  `json:"fried_gross_weight_g"`
	SaleableWeightG                 *float64  `json:"saleable_weight_g"`
	RejectedWeightG                 *float64  `json:"rejected_weight_g"`
	CrumbWeightG                    *float64  `json:"crumb_weight_g"`
	PackageNetWeightG               *float64  `json:"package_net_weight_g"`
	CreatedAt                       time.Time `json:"created_at"`
}

type ProductionRecipeItem struct {
	MaterialID   int64   `json:"material_id"`
	MaterialCode string  `json:"material_code"`
	MaterialName string  `json:"material_name"`
	Quantity     float64 `json:"quantity"`
	Unit         string  `json:"unit"`
	Note         string  `json:"note"`
}

type ProductionRecipe struct {
	ID             int64                  `json:"id"`
	ProductID      int64                  `json:"product_id"`
	ProductName    string                 `json:"product_name"`
	ProductUnit    string                 `json:"product_unit"`
	Name           string                 `json:"name"`
	Version        int                    `json:"version"`
	BasisOutputQty int                    `json:"basis_output_qty"`
	Instructions   string                 `json:"instructions"`
	ExperimentID   *int64                 `json:"experiment_id"`
	ExperimentCode string                 `json:"experiment_code"`
	IsActive       bool                   `json:"is_active"`
	CreatedAt      time.Time              `json:"created_at"`
	Items          []ProductionRecipeItem `json:"items"`
}

type ProductionExperiment struct {
	ID                  int64     `json:"id"`
	Code                string    `json:"code"`
	Objective           string    `json:"objective"`
	Hypothesis          string    `json:"hypothesis"`
	FormulaNote         string    `json:"formula_note"`
	SoybeanWeightBasis  string    `json:"soybean_weight_basis"`
	StarchAdditionStage string    `json:"starch_addition_stage"`
	SourceReference     string    `json:"source_reference"`
	Status              string    `json:"status"`
	Conclusion          string    `json:"conclusion"`
	Decision            string    `json:"decision"`
	ExperimentDate      time.Time `json:"experiment_date"`
	CreatedAt           time.Time `json:"created_at"`
}

func productionScope(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return resolveScopeOutlet(w, r)
}

func productionBusinessID(ctx context.Context, outletID int64) (int64, error) {
	var id int64
	err := db.Pool.QueryRow(ctx, `SELECT business_id FROM outlets WHERE id=$1 AND is_active=TRUE`, outletID).Scan(&id)
	return id, err
}

func productionLocationID(ctx context.Context, outletID int64, locationType string) (int64, error) {
	var id int64
	err := db.Pool.QueryRow(ctx, `SELECT id FROM inventory_locations
		WHERE outlet_id=$1 AND location_type=$2 AND is_active=TRUE
		ORDER BY is_default DESC,id LIMIT 1`, outletID, locationType).Scan(&id)
	return id, err
}

func legacyProductionDecimal(value float64) (decimal.Decimal, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return decimal.Zero, fmt.Errorf("kuantitas tidak valid")
	}
	return decimal.NewFromString(strconv.FormatFloat(value, 'f', -1, 64))
}

func legacyProductionUnit(raw string) (dimension, baseUnit string, factor decimal.Decimal, err error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "mg":
		return "MASS", "g", decimal.RequireFromString("0.001"), nil
	case "g", "gram":
		return "MASS", "g", decimal.NewFromInt(1), nil
	case "kg", "kilogram":
		return "MASS", "g", decimal.NewFromInt(1000), nil
	case "ml":
		return "VOLUME", "ml", decimal.NewFromInt(1), nil
	case "l", "liter", "litre":
		return "VOLUME", "ml", decimal.NewFromInt(1000), nil
	case "pcs", "pc", "unit", "buah":
		return "COUNT", "pcs", decimal.NewFromInt(1), nil
	case "dozen", "lusin":
		return "COUNT", "pcs", decimal.NewFromInt(12), nil
	default:
		return "", "", decimal.Zero, fmt.Errorf("satuan tidak didukung")
	}
}

func decimalStringLegacy(value decimal.Decimal) string {
	return value.Round(6).StringFixed(6)
}

func validPositiveQty(value float64) bool {
	return value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0) && value <= 1_000_000_000
}

func validNonNegativeQty(value float64) bool {
	return value >= 0 && !math.IsNaN(value) && !math.IsInf(value, 0) && value <= 1_000_000_000
}

func productionUserID(r *http.Request) int64 {
	if user := middleware.User(r); user != nil {
		return user.UserID
	}
	return 0
}

// GET /api/v1/production/overview
func ProductionOverview(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	businessID, err := productionBusinessID(ctx, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	locationID, err := productionLocationID(ctx, outletID, "RAW_MATERIAL")
	if err != nil {
		Err(w, http.StatusConflict, "Lokasi gudang bahan baku outlet belum tersedia")
		return
	}
	var materials, lowMaterials, activeRecipes, openBatches, releasedBatches int64
	var stockValue, currentMonthCost int64
	err = db.Pool.QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE COALESCE(b.on_hand_qty,0)<=rm.min_stock_qty),
		       COALESCE(ROUND(SUM(COALESCE(b.on_hand_qty,0)*COALESCE(b.average_unit_cost,0))),0)::bigint
		FROM raw_materials rm
		LEFT JOIN material_stock_balances b
		  ON b.material_id=rm.id AND b.outlet_id=$2 AND b.location_id=$3
		WHERE rm.business_id=$1 AND (rm.outlet_id IS NULL OR rm.outlet_id=$2) AND rm.is_active
	`, businessID, outletID, locationID).Scan(&materials, &lowMaterials, &stockValue)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghitung ringkasan bahan baku")
		return
	}
	_ = db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM production_recipes WHERE business_id=$1 AND outlet_id=$2 AND is_active`, businessID, outletID).Scan(&activeRecipes)
	_ = db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM production_batches WHERE business_id=$1 AND outlet_id=$2 AND status NOT IN ('RELEASED','REJECTED','CANCELLED')`, businessID, outletID).Scan(&openBatches)
	_ = db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM production_batches WHERE business_id=$1 AND outlet_id=$2 AND status='RELEASED' AND released_at>=date_trunc('month',NOW())`, businessID, outletID).Scan(&releasedBatches)
	_ = db.Pool.QueryRow(ctx, `SELECT COALESCE(SUM(total_cost),0) FROM production_batches WHERE business_id=$1 AND outlet_id=$2 AND status='RELEASED' AND released_at>=date_trunc('month',NOW())`, businessID, outletID).Scan(&currentMonthCost)
	OK(w, map[string]interface{}{"materials": materials, "low_stock_materials": lowMaterials, "active_recipes": activeRecipes, "open_batches": openBatches,
		"released_batches_this_month": releasedBatches, "raw_material_stock_value": stockValue, "production_cost_this_month": currentMonthCost})
}

func ProductionListMaterials(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	businessID, err := productionBusinessID(r.Context(), outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	locationID, err := productionLocationID(r.Context(), outletID, "RAW_MATERIAL")
	if err != nil {
		Err(w, http.StatusConflict, "Lokasi gudang bahan baku outlet belum tersedia")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT rm.id,rm.code,rm.name,rm.category,rm.base_unit_code,
		       COALESCE(b.on_hand_qty,0)::float8,rm.min_stock_qty::float8,
		       COALESCE(ROUND(b.average_unit_cost),0)::bigint,rm.is_active
		FROM raw_materials rm
		LEFT JOIN material_stock_balances b ON b.material_id=rm.id AND b.outlet_id=$2 AND b.location_id=$3
		WHERE rm.business_id=$1 AND (rm.outlet_id IS NULL OR rm.outlet_id=$2)
		ORDER BY rm.is_active DESC,rm.name
	`, businessID, outletID, locationID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat bahan baku")
		return
	}
	defer rows.Close()
	items := []ProductionMaterial{}
	for rows.Next() {
		var item ProductionMaterial
		if err := rows.Scan(&item.ID, &item.Code, &item.Name, &item.Category, &item.Unit, &item.StockQty, &item.MinStockQty, &item.AverageUnitCost, &item.IsActive); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca bahan baku")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca bahan baku")
		return
	}
	OK(w, items)
}

func ProductionCreateMaterial(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	var req ProductionMaterialInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data bahan baku tidak valid")
		return
	}
	req.Code, req.Name, req.Category, req.Unit = strings.TrimSpace(req.Code), strings.TrimSpace(req.Name), strings.TrimSpace(req.Category), strings.TrimSpace(req.Unit)
	if req.Code == "" || len(req.Code) > 40 || req.Name == "" || len(req.Name) > 120 || !validNonNegativeQty(req.MinStockQty) {
		Err(w, http.StatusBadRequest, "Kode, nama, satuan, atau batas stok bahan baku tidak valid")
		return
	}
	if req.Category == "" {
		req.Category = "Bahan baku"
	}
	dimension, baseUnit, factor, err := legacyProductionUnit(req.Unit)
	if err != nil {
		Err(w, http.StatusBadRequest, "Satuan harus mg, g, kg, ml, liter, pcs, atau lusin")
		return
	}
	minimum, err := legacyProductionDecimal(req.MinStockQty)
	if err != nil {
		Err(w, http.StatusBadRequest, "Batas stok minimum tidak valid")
		return
	}
	minimum = minimum.Mul(factor).Round(6)
	ctx := r.Context()
	businessID, err := productionBusinessID(ctx, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	locationID, err := productionLocationID(ctx, outletID, "RAW_MATERIAL")
	if err != nil {
		Err(w, http.StatusConflict, "Lokasi gudang bahan baku outlet belum tersedia")
		return
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai pembuatan bahan")
		return
	}
	defer tx.Rollback(ctx)

	// Legacy production API shares the same required, business-scoped category
	// master as the newer manufacturing API. Preserve the legacy category label
	// while resolving it to a stable category_id inside the same transaction.
	var categoryID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO material_categories(business_id,name)
		VALUES($1,$2)
		ON CONFLICT DO NOTHING
		RETURNING id
	`, businessID, req.Category).Scan(&categoryID)
	if err == pgx.ErrNoRows {
		err = tx.QueryRow(ctx, `
			SELECT id FROM material_categories
			WHERE business_id=$1 AND lower(btrim(name))=lower(btrim($2))
		`, businessID, req.Category).Scan(&categoryID)
	}
	if err != nil {
		Err(w, http.StatusInternalServerError, "Kategori bahan baku gagal disiapkan")
		return
	}

	var item ProductionMaterial
	err = tx.QueryRow(ctx, `
		INSERT INTO raw_materials
		 (business_id,outlet_id,code,name,category,category_id,unit,unit_dimension,base_unit_code,min_stock_qty,is_packaging_material,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$7,$9,$10,$11)
		RETURNING id,code,name,category,base_unit_code,stock_qty,min_stock_qty,average_unit_cost,is_active
	`, businessID, outletID, req.Code, req.Name, req.Category, categoryID, baseUnit, dimension, decimalStringLegacy(minimum),
		strings.Contains(strings.ToLower(req.Category), "kemasan"), productionUserID(r)).
		Scan(&item.ID, &item.Code, &item.Name, &item.Category, &item.Unit, &item.StockQty, &item.MinStockQty, &item.AverageUnitCost, &item.IsActive)
	if err != nil {
		Err(w, http.StatusConflict, "Bahan baku gagal dibuat. Pastikan kode belum digunakan dalam bisnis.")
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, businessID, outletID, locationID, item.ID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyiapkan saldo gudang bahan")
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_unit_conversions(business_id,material_id,unit_code,quantity_in_base,conversion_label,is_purchase_unit)
		VALUES($1,$2,$3,1,'Satuan dasar',TRUE)
		ON CONFLICT(material_id,unit_code) DO UPDATE SET quantity_in_base=1,is_active=TRUE
	`, businessID, item.ID, baseUnit); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyiapkan satuan dasar bahan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pembuatan bahan gagal disimpan")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_MATERIAL_CREATE", "raw_material", item.ID, item.Code+" "+item.Name)
	Created(w, item)
}

func ProductionReceiveMaterial(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	materialID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || materialID <= 0 {
		Err(w, http.StatusBadRequest, "ID bahan baku tidak valid")
		return
	}
	var req MaterialReceiveInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data pembelian bahan tidak valid")
		return
	}
	req.SupplierName, req.Note = strings.TrimSpace(req.SupplierName), strings.TrimSpace(req.Note)
	if !validPositiveQty(req.Quantity) || req.UnitCost <= 0 || req.UnitCost > 1_000_000_000 {
		Err(w, http.StatusBadRequest, "Jumlah dan harga per satuan dasar harus lebih besar dari nol")
		return
	}
	qty, err := legacyProductionDecimal(req.Quantity)
	if err != nil || !qty.IsPositive() {
		Err(w, http.StatusBadRequest, "Jumlah pembelian tidak valid")
		return
	}
	ctx := r.Context()
	businessID, err := productionBusinessID(ctx, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	locationID, err := productionLocationID(ctx, outletID, "RAW_MATERIAL")
	if err != nil {
		Err(w, http.StatusConflict, "Lokasi gudang bahan baku outlet belum tersedia")
		return
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai penerimaan bahan")
		return
	}
	defer tx.Rollback(ctx)
	var baseUnit string
	if err := tx.QueryRow(ctx, `
		SELECT base_unit_code FROM raw_materials
		WHERE id=$1 AND business_id=$2 AND (outlet_id IS NULL OR outlet_id=$3) AND is_active=TRUE
		FOR UPDATE
	`, materialID, businessID, outletID).Scan(&baseUnit); err != nil {
		Err(w, http.StatusNotFound, "Bahan baku tidak ditemukan pada bisnis/outlet ini")
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, businessID, outletID, locationID, materialID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyiapkan saldo bahan")
		return
	}
	var oldQtyRaw, oldCostRaw string
	if err := tx.QueryRow(ctx, `
		SELECT on_hand_qty::text,average_unit_cost::text FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=$2 AND material_id=$3 FOR UPDATE
	`, outletID, locationID, materialID).Scan(&oldQtyRaw, &oldCostRaw); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca saldo bahan")
		return
	}
	oldQty, _ := decimal.NewFromString(oldQtyRaw)
	oldCost, _ := decimal.NewFromString(oldCostRaw)
	unitCost := decimal.NewFromInt(req.UnitCost)
	totalCost := qty.Mul(unitCost).Round(0).IntPart()
	newQty := oldQty.Add(qty)
	newCost := oldQty.Mul(oldCost).Add(decimal.NewFromInt(totalCost)).Div(newQty).Round(6)
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=$1,average_unit_cost=$2,updated_at=NOW()
		WHERE outlet_id=$3 AND location_id=$4 AND material_id=$5
	`, decimalStringLegacy(newQty), decimalStringLegacy(newCost), outletID, locationID, materialID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memperbarui saldo bahan")
		return
	}
	lotCode := fmt.Sprintf("LEGACY-%d-%s", materialID, time.Now().Format("20060102-150405.000000"))
	var lotID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO material_lots
		 (business_id,outlet_id,material_id,location_id,lot_code,supplier_name,received_qty,on_hand_qty,unit_cost,note,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$7,$8,$9,$10) RETURNING id
	`, businessID, outletID, materialID, locationID, lotCode, req.SupplierName, decimalStringLegacy(qty),
		decimalStringLegacy(unitCost), req.Note, productionUserID(r)).Scan(&lotID); err != nil {
		Err(w, http.StatusConflict, "Gagal membuat lot penerimaan bahan")
		return
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO material_stock_movements
		 (outlet_id,business_id,material_id,location_id,lot_id,movement_type,quantity,unit_cost,total_cost,
		  source_type,source_id,supplier_name,note,user_id)
		VALUES($1,$2,$3,$4,$5,'RECEIVE',$6,$7,$8,'PURCHASE',NULL,$9,$10,$11)
	`, outletID, businessID, materialID, locationID, lotID, decimalStringLegacy(qty), decimalStringLegacy(unitCost),
		totalCost, req.SupplierName, req.Note, productionUserID(r))
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mencatat pergerakan stok bahan")
		return
	}
	// Keep the old columns in sync as a compatibility projection, never as the source of truth.
	if _, err := tx.Exec(ctx, `
		UPDATE raw_materials SET stock_qty=$1,average_unit_cost=$2,updated_at=NOW()
		WHERE id=$3 AND business_id=$4
	`, decimalStringLegacy(newQty), newCost.Round(0).IntPart(), materialID, businessID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memperbarui proyeksi stok bahan lama")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Penerimaan bahan gagal disimpan")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_MATERIAL_RECEIVE", "raw_material", materialID,
		fmt.Sprintf("lot %s masuk %s %s", lotCode, decimalStringLegacy(qty), baseUnit))
	OK(w, map[string]interface{}{"stock_before": decimalStringLegacy(oldQty), "stock_after": decimalStringLegacy(newQty),
		"average_unit_cost": newCost.Round(0).IntPart(), "receipt_cost": totalCost, "lot_id": lotID, "lot_code": lotCode, "base_unit": baseUnit})
}

func ProductionListMaterialMovements(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	businessID, err := productionBusinessID(r.Context(), outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 && v <= 500 {
			limit = v
		}
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT m.id, m.material_id, rm.name, rm.unit, m.movement_type, m.quantity,
		m.unit_cost, m.total_cost, m.supplier_name, m.note, u.name, m.created_at
		FROM material_stock_movements m JOIN raw_materials rm ON rm.id=m.material_id
		LEFT JOIN users u ON u.id=m.user_id WHERE m.business_id=$1 AND m.outlet_id=$2
		ORDER BY m.created_at DESC, m.id DESC LIMIT $3`, businessID, outletID, limit)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat riwayat bahan baku")
		return
	}
	defer rows.Close()
	type movement struct {
		ID           int64     `json:"id"`
		MaterialID   int64     `json:"material_id"`
		MaterialName string    `json:"material_name"`
		Unit         string    `json:"unit"`
		Type         string    `json:"type"`
		Quantity     float64   `json:"quantity"`
		UnitCost     *int64    `json:"unit_cost"`
		TotalCost    *int64    `json:"total_cost"`
		SupplierName string    `json:"supplier_name"`
		Note         string    `json:"note"`
		UserName     *string   `json:"user_name"`
		CreatedAt    time.Time `json:"created_at"`
	}
	items := []movement{}
	for rows.Next() {
		var item movement
		if err := rows.Scan(&item.ID, &item.MaterialID, &item.MaterialName, &item.Unit, &item.Type, &item.Quantity,
			&item.UnitCost, &item.TotalCost, &item.SupplierName, &item.Note, &item.UserName, &item.CreatedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca riwayat bahan baku")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca riwayat bahan baku")
		return
	}
	OK(w, items)
}

// GET /api/v1/production/experiments
func ProductionListExperiments(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT id, code, objective, hypothesis, formula_note, soybean_weight_basis, starch_addition_stage, source_reference,
		status, conclusion, decision, experiment_date::timestamptz, created_at FROM production_experiments WHERE outlet_id=$1 ORDER BY experiment_date DESC, id DESC LIMIT 200`, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat eksperimen")
		return
	}
	defer rows.Close()
	items := []ProductionExperiment{}
	for rows.Next() {
		var item ProductionExperiment
		if err := rows.Scan(&item.ID, &item.Code, &item.Objective, &item.Hypothesis, &item.FormulaNote,
			&item.SoybeanWeightBasis, &item.StarchAdditionStage, &item.SourceReference,
			&item.Status, &item.Conclusion, &item.Decision, &item.ExperimentDate, &item.CreatedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca eksperimen")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca eksperimen")
		return
	}
	OK(w, items)
}

type ExperimentInput struct {
	Code                string `json:"code"`
	Objective           string `json:"objective"`
	Hypothesis          string `json:"hypothesis"`
	FormulaNote         string `json:"formula_note"`
	SoybeanWeightBasis  string `json:"soybean_weight_basis"`
	StarchAdditionStage string `json:"starch_addition_stage"`
	SourceReference     string `json:"source_reference"`
	ExperimentDate      string `json:"experiment_date"`
}

func ProductionCreateExperiment(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	var req ExperimentInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data eksperimen tidak valid")
		return
	}
	req.Code, req.Objective = strings.TrimSpace(req.Code), strings.TrimSpace(req.Objective)
	req.SoybeanWeightBasis = strings.ToUpper(strings.TrimSpace(req.SoybeanWeightBasis))
	req.StarchAdditionStage = strings.ToUpper(strings.TrimSpace(req.StarchAdditionStage))
	req.SourceReference = strings.TrimSpace(req.SourceReference)
	if req.SoybeanWeightBasis == "" {
		req.SoybeanWeightBasis = "DRY_SOYBEAN_INPUT"
	}
	if req.StarchAdditionStage == "" {
		req.StarchAdditionStage = "AFTER_FERMENTATION"
	}
	if req.SoybeanWeightBasis != "DRY_SOYBEAN_INPUT" && req.SoybeanWeightBasis != "COOKED_DRAINED_SOYBEAN" && req.SoybeanWeightBasis != "AFTER_FERMENTATION_MIX" {
		Err(w, http.StatusBadRequest, "Basis berat kedelai tidak valid")
		return
	}
	if req.StarchAdditionStage != "BEFORE_FERMENTATION" && req.StarchAdditionStage != "AFTER_FERMENTATION" && req.StarchAdditionStage != "COATING_AFTER_TEMPEH" {
		Err(w, http.StatusBadRequest, "Tahap penambahan pati tidak valid")
		return
	}
	if len(req.SourceReference) > 500 || req.Code == "" || len(req.Code) > 40 || req.Objective == "" || len(req.Objective) > 500 {
		Err(w, http.StatusBadRequest, "Kode, tujuan, atau rujukan eksperimen tidak valid")
		return
	}
	date := time.Now().Format("2006-01-02")
	if req.ExperimentDate != "" {
		if _, err := time.Parse("2006-01-02", req.ExperimentDate); err != nil {
			Err(w, http.StatusBadRequest, "Tanggal eksperimen tidak valid")
			return
		}
		date = req.ExperimentDate
	}
	businessID, err := productionBusinessID(r.Context(), outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	var item ProductionExperiment
	err = db.Pool.QueryRow(r.Context(), `
		INSERT INTO production_experiments
		 (outlet_id,business_id,code,objective,hypothesis,formula_note,soybean_weight_basis,
		  starch_addition_stage,source_reference,experiment_date,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::date,$11)
		RETURNING id,code,objective,hypothesis,formula_note,soybean_weight_basis,starch_addition_stage,
		  source_reference,status,conclusion,decision,experiment_date::timestamptz,created_at
	`, outletID, businessID, req.Code, req.Objective, strings.TrimSpace(req.Hypothesis), strings.TrimSpace(req.FormulaNote),
		req.SoybeanWeightBasis, req.StarchAdditionStage, req.SourceReference, date, productionUserID(r)).
		Scan(&item.ID, &item.Code, &item.Objective, &item.Hypothesis, &item.FormulaNote,
			&item.SoybeanWeightBasis, &item.StarchAdditionStage, &item.SourceReference,
			&item.Status, &item.Conclusion, &item.Decision, &item.ExperimentDate, &item.CreatedAt)
	if err != nil {
		Err(w, http.StatusConflict, "Eksperimen gagal dibuat. Pastikan kode belum digunakan dalam outlet.")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_EXPERIMENT_CREATE", "production_experiment", item.ID, item.Code)
	Created(w, item)
}

func ProductionListExperimentMeasurements(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		Err(w, http.StatusBadRequest, "ID eksperimen tidak valid")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT id, experiment_id, process_stage, parameter, measured_value, unit, note, COALESCE(measured_by,0), measured_at
		FROM production_experiment_measurements WHERE experiment_id=$1 AND outlet_id=$2
		ORDER BY measured_at DESC, id DESC`, id, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat pengukuran eksperimen")
		return
	}
	defer rows.Close()
	items := []ProductionExperimentMeasurement{}
	for rows.Next() {
		var item ProductionExperimentMeasurement
		if err := rows.Scan(&item.ID, &item.ExperimentID, &item.ProcessStage, &item.Parameter,
			&item.MeasuredValue, &item.Unit, &item.Note, &item.MeasuredBy, &item.MeasuredAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca pengukuran eksperimen")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca pengukuran eksperimen")
		return
	}
	OK(w, items)
}

// POST /api/v1/production/experiments/{id}/measurements
func ProductionCreateExperimentMeasurement(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		Err(w, http.StatusBadRequest, "ID eksperimen tidak valid")
		return
	}
	var req ProductionExperimentMeasurementInput
	if err := Decode(r, &req); err != nil {
		Err(w, http.StatusBadRequest, "Data pengukuran tidak valid")
		return
	}
	req.ProcessStage = strings.ToUpper(strings.TrimSpace(req.ProcessStage))
	req.Parameter, req.Unit, req.Note = strings.TrimSpace(req.Parameter), strings.TrimSpace(req.Unit), strings.TrimSpace(req.Note)
	validStage := false
	for _, stage := range []string{"PREPARATION", "SOAKING", "BOILING", "FERMENTATION", "DRYING", "SLICING", "FRYING", "COOLING", "PACKAGING", "FINAL"} {
		if req.ProcessStage == stage {
			validStage = true
			break
		}
	}
	if !validStage || req.Parameter == "" || len(req.Parameter) > 120 || !validNonNegativeQty(req.MeasuredValue) || req.Unit == "" || len(req.Unit) > 24 || len(req.Note) > 1000 {
		Err(w, http.StatusBadRequest, "Tahap, parameter, nilai, atau satuan pengukuran tidak valid")
		return
	}
	var item ProductionExperimentMeasurement
	err = db.Pool.QueryRow(r.Context(), `
		INSERT INTO production_experiment_measurements
			(outlet_id, experiment_id, process_stage, parameter, measured_value, unit, note, measured_by)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8
		WHERE EXISTS (SELECT 1 FROM production_experiments WHERE id=$2 AND outlet_id=$1)
		RETURNING id, experiment_id, process_stage, parameter, measured_value, unit, note, COALESCE(measured_by,0), measured_at`,
		outletID, id, req.ProcessStage, req.Parameter, req.MeasuredValue, req.Unit, req.Note, productionUserID(r)).
		Scan(&item.ID, &item.ExperimentID, &item.ProcessStage, &item.Parameter, &item.MeasuredValue,
			&item.Unit, &item.Note, &item.MeasuredBy, &item.MeasuredAt)
	if err != nil {
		Err(w, http.StatusNotFound, "Eksperimen tidak ditemukan atau pengukuran gagal disimpan")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_EXPERIMENT_MEASUREMENT", "production_experiment", id, req.ProcessStage+" / "+req.Parameter)
	Created(w, item)
}

type ExperimentUpdateInput struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Decision   string `json:"decision"`
}

func ProductionUpdateExperiment(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		Err(w, http.StatusBadRequest, "ID eksperimen tidak valid")
		return
	}
	var req ExperimentUpdateInput
	if err := Decode(r, &req); err != nil {
		Err(w, http.StatusBadRequest, "Data evaluasi eksperimen tidak valid")
		return
	}
	req.Status = strings.ToUpper(strings.TrimSpace(req.Status))
	switch req.Status {
	case "PLANNED", "TESTING", "EVALUATED", "APPROVED", "REJECTED", "ARCHIVED":
	default:
		Err(w, http.StatusBadRequest, "Status eksperimen tidak valid")
		return
	}
	if req.Status == "EVALUATED" || req.Status == "APPROVED" || req.Status == "REJECTED" {
		if strings.TrimSpace(req.Conclusion) == "" || strings.TrimSpace(req.Decision) == "" {
			Err(w, http.StatusBadRequest, "Kesimpulan dan keputusan wajib diisi untuk evaluasi")
			return
		}
	}
	tag, err := db.Pool.Exec(r.Context(), `UPDATE production_experiments SET status=$1, conclusion=$2, decision=$3, updated_at=NOW()
		WHERE id=$4 AND outlet_id=$5`, req.Status, strings.TrimSpace(req.Conclusion), strings.TrimSpace(req.Decision), id, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memperbarui evaluasi eksperimen")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusNotFound, "Eksperimen tidak ditemukan")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_EXPERIMENT_UPDATE", "production_experiment", id, req.Status)
	OK(w, map[string]bool{"updated": true})
}

// GET /api/v1/production/recipes
func ProductionListRecipes(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	businessID, err := productionBusinessID(r.Context(), outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT r.id, r.product_id, p.name, p.unit, r.name, r.version, r.basis_output_qty,
		r.instructions, r.experiment_id, COALESCE(e.code,''), r.is_active, r.created_at
		FROM production_recipes r JOIN products p ON p.id=r.product_id
		LEFT JOIN production_experiments e ON e.id=r.experiment_id
		WHERE r.business_id=$1 AND r.outlet_id=$2 ORDER BY r.is_active DESC, p.name, r.version DESC`, businessID, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat resep")
		return
	}
	defer rows.Close()
	items := []ProductionRecipe{}
	for rows.Next() {
		var item ProductionRecipe
		item.Items = []ProductionRecipeItem{}
		if err := rows.Scan(&item.ID, &item.ProductID, &item.ProductName, &item.ProductUnit, &item.Name, &item.Version,
			&item.BasisOutputQty, &item.Instructions, &item.ExperimentID, &item.ExperimentCode, &item.IsActive, &item.CreatedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca resep")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca resep")
		return
	}
	if len(items) == 0 {
		OK(w, items)
		return
	}
	recipeIDs := make([]int64, 0, len(items))
	for _, item := range items {
		recipeIDs = append(recipeIDs, item.ID)
	}
	itemRows, err := db.Pool.Query(r.Context(), `SELECT ri.recipe_id, ri.material_id, rm.code, rm.name, ri.quantity, ri.unit, ri.note
		FROM production_recipe_items ri JOIN raw_materials rm ON rm.id=ri.material_id
		WHERE ri.outlet_id=$1 AND ri.recipe_id=ANY($2)
		ORDER BY ri.recipe_id, rm.name`, outletID, recipeIDs)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat komposisi resep")
		return
	}
	defer itemRows.Close()
	byRecipe := make(map[int64][]ProductionRecipeItem)
	for itemRows.Next() {
		var recipeID int64
		var item ProductionRecipeItem
		if err := itemRows.Scan(&recipeID, &item.MaterialID, &item.MaterialCode, &item.MaterialName, &item.Quantity, &item.Unit, &item.Note); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca komposisi resep")
			return
		}
		byRecipe[recipeID] = append(byRecipe[recipeID], item)
	}
	for i := range items {
		items[i].Items = byRecipe[items[i].ID]
	}
	OK(w, items)
}

type ProductionRecipeItemInput struct {
	MaterialID int64   `json:"material_id"`
	Quantity   float64 `json:"quantity"`
	Note       string  `json:"note"`
}
type ProductionRecipeInput struct {
	ProductID      int64                       `json:"product_id"`
	Name           string                      `json:"name"`
	BasisOutputQty int                         `json:"basis_output_qty"`
	Instructions   string                      `json:"instructions"`
	ExperimentID   *int64                      `json:"experiment_id"`
	Items          []ProductionRecipeItemInput `json:"items"`
}

func ProductionCreateRecipe(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	var req ProductionRecipeInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data resep tidak valid")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.ProductID < 1 || req.Name == "" || len(req.Name) > 120 || req.BasisOutputQty < 1 || req.BasisOutputQty > 1_000_000 || len(req.Items) == 0 || len(req.Items) > 100 {
		Err(w, http.StatusBadRequest, "Produk, nama resep, jumlah hasil dasar, dan minimal satu bahan wajib diisi")
		return
	}
	ctx := r.Context()
	businessID, err := productionBusinessID(ctx, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai pembuatan resep")
		return
	}
	defer tx.Rollback(ctx)
	var productUnit string
	var packagingProfileID *int64
	if err := tx.QueryRow(ctx, `
		SELECT unit,packaging_profile_id FROM products
		WHERE id=$1 AND outlet_id=$2 AND is_active=TRUE FOR UPDATE
	`, req.ProductID, outletID).Scan(&productUnit, &packagingProfileID); err != nil {
		Err(w, http.StatusNotFound, "Produk hasil produksi tidak ditemukan atau tidak aktif")
		return
	}
	if packagingProfileID != nil {
		Err(w, http.StatusConflict, "Produk dengan profil kemasan harus memakai resep produk curah pada modul manufaktur baru")
		return
	}
	var experimentID interface{}
	if req.ExperimentID != nil && *req.ExperimentID > 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM production_experiments WHERE id=$1 AND business_id=$2 AND outlet_id=$3)`,
			*req.ExperimentID, businessID, outletID).Scan(&exists); err != nil || !exists {
			Err(w, http.StatusBadRequest, "Eksperimen tidak ditemukan di outlet ini")
			return
		}
		experimentID = *req.ExperimentID
	}
	type recipeMaterial struct {
		ID        int64
		Qty       decimal.Decimal
		Unit      string
		Dimension string
		Note      string
	}
	materials := make([]recipeMaterial, 0, len(req.Items))
	seen := map[int64]bool{}
	for _, input := range req.Items {
		if input.MaterialID < 1 || !validPositiveQty(input.Quantity) || seen[input.MaterialID] {
			Err(w, http.StatusBadRequest, "Daftar bahan resep tidak valid atau berulang")
			return
		}
		seen[input.MaterialID] = true
		var unit, dimension string
		if err := tx.QueryRow(ctx, `
			SELECT base_unit_code,unit_dimension FROM raw_materials
			WHERE id=$1 AND business_id=$2 AND (outlet_id IS NULL OR outlet_id=$3) AND is_active=TRUE
		`, input.MaterialID, businessID, outletID).Scan(&unit, &dimension); err != nil {
			Err(w, http.StatusBadRequest, "Ada bahan resep yang tidak ditemukan atau nonaktif")
			return
		}
		qty, err := legacyProductionDecimal(input.Quantity)
		if err != nil || !qty.IsPositive() {
			Err(w, http.StatusBadRequest, "Jumlah salah satu bahan tidak valid")
			return
		}
		materials = append(materials, recipeMaterial{ID: input.MaterialID, Qty: qty, Unit: unit, Dimension: dimension, Note: strings.TrimSpace(input.Note)})
	}
	var version int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version),0)+1 FROM production_recipes
		WHERE business_id=$1 AND outlet_id=$2 AND product_id=$3
	`, businessID, outletID, req.ProductID).Scan(&version); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan versi resep")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_recipes SET is_active=FALSE,recipe_status='ARCHIVED'
		WHERE business_id=$1 AND outlet_id=$2 AND product_id=$3 AND is_active
	`, businessID, outletID, req.ProductID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mengarsipkan versi resep lama")
		return
	}
	var recipeID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO production_recipes
		 (outlet_id,business_id,product_id,name,version,basis_output_qty,instructions,experiment_id,
		  created_by,recipe_status,is_active,basis_weight_basis,starch_addition_stage)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'APPROVED',TRUE,'CUSTOM','AFTER_FERMENTATION')
		RETURNING id
	`, outletID, businessID, req.ProductID, req.Name, version, req.BasisOutputQty,
		strings.TrimSpace(req.Instructions), experimentID, productionUserID(r)).Scan(&recipeID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan resep")
		return
	}
	for _, item := range materials {
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_recipe_items
			 (outlet_id,business_id,recipe_id,material_id,quantity,unit,note,input_quantity,input_unit_code,
			  quantity_base,unit_dimension,stage_code)
			VALUES($1,$2,$3,$4,$5,$6,$7,$5,$6,$5,$8,'PREPARATION')
		`, outletID, businessID, recipeID, item.ID, decimalStringLegacy(item.Qty), item.Unit, item.Note, item.Dimension); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan komposisi resep")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan resep")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_RECIPE_CREATE", "production_recipe", recipeID, fmt.Sprintf("%s v%d untuk %s", req.Name, version, productUnit))
	Created(w, map[string]interface{}{"id": recipeID, "version": version})
}

func ProductionListBatches(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	businessID, err := productionBusinessID(r.Context(), outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT b.id, b.batch_code, b.recipe_id, r.name, r.version, b.product_id, p.name, p.unit,
		COALESCE(e.code,''), b.planned_output_qty, b.good_output_qty, b.rejected_output_qty, b.status,
		b.material_cost, b.conversion_cost, b.total_cost, b.unit_cost, b.notes,
		b.soybean_dry_weight_g, b.soybean_cooked_drained_weight_g, b.soybean_after_fermentation_weight_g,
		b.sago_flour_weight_g, b.tapioca_flour_weight_g, b.starter_weight_g, b.sliced_mix_weight_g,
		b.fried_gross_weight_g, b.saleable_weight_g, b.rejected_weight_g, b.crumb_weight_g, b.package_net_weight_g,
		b.created_at
		FROM production_batches b JOIN production_recipes r ON r.id=b.recipe_id
		JOIN products p ON p.id=b.product_id LEFT JOIN production_experiments e ON e.id=b.experiment_id
		WHERE b.business_id=$1 AND b.outlet_id=$2 ORDER BY b.created_at DESC, b.id DESC LIMIT 200`, businessID, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat batch produksi")
		return
	}
	defer rows.Close()
	items := []ProductionBatchRow{}
	for rows.Next() {
		var item ProductionBatchRow
		if err := rows.Scan(&item.ID, &item.BatchCode, &item.RecipeID, &item.RecipeName, &item.RecipeVersion, &item.ProductID,
			&item.ProductName, &item.ProductUnit, &item.ExperimentCode, &item.PlannedOutputQty, &item.GoodOutputQty,
			&item.RejectedOutputQty, &item.Status, &item.MaterialCost, &item.ConversionCost, &item.TotalCost,
			&item.UnitCost, &item.Notes,
			&item.SoybeanDryWeightG, &item.SoybeanCookedDrainedWeightG, &item.SoybeanAfterFermentationWeightG,
			&item.SagoFlourWeightG, &item.TapiocaFlourWeightG, &item.StarterWeightG, &item.SlicedMixWeightG,
			&item.FriedGrossWeightG, &item.SaleableWeightG, &item.RejectedWeightG, &item.CrumbWeightG, &item.PackageNetWeightG,
			&item.CreatedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca batch produksi")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca batch produksi")
		return
	}
	OK(w, items)
}

type ProductionBatchCreateInput struct {
	RecipeID         int64  `json:"recipe_id"`
	PlannedOutputQty int    `json:"planned_output_qty"`
	ExperimentID     *int64 `json:"experiment_id"`
	Notes            string `json:"notes"`
}

func ProductionCreateBatch(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	var req ProductionBatchCreateInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data batch tidak valid")
		return
	}
	if req.RecipeID < 1 || req.PlannedOutputQty < 1 || req.PlannedOutputQty > 1_000_000 {
		Err(w, http.StatusBadRequest, "Resep dan jumlah rencana produksi wajib dipilih")
		return
	}
	ctx := r.Context()
	businessID, err := productionBusinessID(ctx, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat membuat batch")
		return
	}
	defer tx.Rollback(ctx)
	var productID int64
	var basis int
	var recipeVersion int
	var productUnit string
	if err := tx.QueryRow(ctx, `
		SELECT r.product_id,r.basis_output_qty,r.version,p.unit
		FROM production_recipes r JOIN products p ON p.id=r.product_id AND p.outlet_id=r.outlet_id
		WHERE r.id=$1 AND r.business_id=$2 AND r.outlet_id=$3 AND r.is_active
		FOR SHARE OF r,p
	`, req.RecipeID, businessID, outletID).Scan(&productID, &basis, &recipeVersion, &productUnit); err != nil {
		Err(w, http.StatusNotFound, "Resep aktif tidak ditemukan")
		return
	}
	if basis <= 0 {
		Err(w, http.StatusConflict, "Basis hasil resep tidak valid")
		return
	}
	var experimentID interface{}
	if req.ExperimentID != nil && *req.ExperimentID > 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM production_experiments WHERE id=$1 AND business_id=$2 AND outlet_id=$3)`,
			*req.ExperimentID, businessID, outletID).Scan(&exists); err != nil || !exists {
			Err(w, http.StatusBadRequest, "Eksperimen tidak ditemukan di outlet ini")
			return
		}
		experimentID = *req.ExperimentID
	}
	type recipeLine struct {
		MaterialID int64
		Qty        string
		Unit       string
		Dimension  string
		Stage      string
	}
	rows, err := tx.Query(ctx, `
		SELECT ri.material_id,ri.quantity_base::text,rm.base_unit_code,rm.unit_dimension,ri.stage_code
		FROM production_recipe_items ri JOIN raw_materials rm ON rm.id=ri.material_id
		WHERE ri.recipe_id=$1 AND ri.business_id=$2 ORDER BY ri.material_id
	`, req.RecipeID, businessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca komposisi resep")
		return
	}
	lines := []recipeLine{}
	for rows.Next() {
		var line recipeLine
		if err := rows.Scan(&line.MaterialID, &line.Qty, &line.Unit, &line.Dimension, &line.Stage); err != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca komposisi resep")
			return
		}
		lines = append(lines, line)
	}
	rows.Close()
	if len(lines) == 0 {
		Err(w, http.StatusConflict, "Resep belum memiliki bahan")
		return
	}
	code := fmt.Sprintf("BATCH-%s-%06d", time.Now().Format("20060102-150405"), time.Now().Nanosecond()/1000%1_000_000)
	snapshotItems := []map[string]interface{}{}
	for _, line := range lines {
		recipeQty, e := decimal.NewFromString(line.Qty)
		if e != nil || !recipeQty.IsPositive() {
			Err(w, http.StatusConflict, "Kuantitas komposisi resep tidak valid")
			return
		}
		scaled := recipeQty.Mul(decimal.NewFromInt(int64(req.PlannedOutputQty))).Div(decimal.NewFromInt(int64(basis)))
		snapshotItems = append(snapshotItems, map[string]interface{}{"material_id": line.MaterialID, "quantity_base": decimalStringLegacy(scaled), "unit": line.Unit, "stage_code": line.Stage})
	}
	snapshot, _ := json.Marshal(map[string]interface{}{"legacy_recipe_id": req.RecipeID, "recipe_version": recipeVersion,
		"planned_output_qty": req.PlannedOutputQty, "output_unit": productUnit, "items": snapshotItems})
	var batchID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO production_batches
		 (outlet_id,business_id,batch_code,recipe_id,product_id,experiment_id,planned_output_qty,notes,created_by,
		  recipe_snapshot)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb) RETURNING id
	`, outletID, businessID, code, req.RecipeID, productID, experimentID, req.PlannedOutputQty,
		strings.TrimSpace(req.Notes), productionUserID(r), string(snapshot)).Scan(&batchID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membuat batch produksi")
		return
	}
	for i, line := range lines {
		qty := snapshotItems[i]["quantity_base"].(string)
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_batch_materials
			 (outlet_id,business_id,batch_id,material_id,planned_qty,unit,planned_qty_base,input_unit_code,stage_code)
			VALUES($1,$2,$3,$4,$5,$6,$5,$6,$7)
		`, outletID, businessID, batchID, line.MaterialID, qty, line.Unit, line.Stage); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membuat kebutuhan bahan batch")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan batch")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_BATCH_CREATE", "production_batch", batchID, code)
	Created(w, map[string]interface{}{"id": batchID, "batch_code": code, "planned_output_qty": req.PlannedOutputQty, "status": "DRAFT"})
}

func ProductionUpdateBatchMeasurements(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req ProductionBatchMeasurementsInput
	if err := Decode(r, &req); err != nil {
		Err(w, http.StatusBadRequest, "Data berat produksi tidak valid")
		return
	}
	values := []*float64{
		req.SoybeanDryWeightG, req.SoybeanCookedDrainedWeightG, req.SoybeanAfterFermentationWeightG,
		req.SagoFlourWeightG, req.TapiocaFlourWeightG, req.StarterWeightG, req.SlicedMixWeightG,
		req.FriedGrossWeightG, req.SaleableWeightG, req.RejectedWeightG, req.CrumbWeightG, req.PackageNetWeightG,
	}
	hasValue := false
	for _, value := range values {
		if value != nil {
			hasValue = true
			if !validNonNegativeQty(*value) {
				Err(w, http.StatusBadRequest, "Berat aktual tidak boleh negatif atau melebihi batas sistem")
				return
			}
		}
	}
	if !hasValue {
		Err(w, http.StatusBadRequest, "Isi minimal satu nilai pengukuran")
		return
	}
	tag, err := db.Pool.Exec(r.Context(), `
		UPDATE production_batches SET
			soybean_dry_weight_g=COALESCE($1,soybean_dry_weight_g),
			soybean_cooked_drained_weight_g=COALESCE($2,soybean_cooked_drained_weight_g),
			soybean_after_fermentation_weight_g=COALESCE($3,soybean_after_fermentation_weight_g),
			sago_flour_weight_g=COALESCE($4,sago_flour_weight_g),
			tapioca_flour_weight_g=COALESCE($5,tapioca_flour_weight_g),
			starter_weight_g=COALESCE($6,starter_weight_g),
			sliced_mix_weight_g=COALESCE($7,sliced_mix_weight_g),
			fried_gross_weight_g=COALESCE($8,fried_gross_weight_g),
			saleable_weight_g=COALESCE($9,saleable_weight_g),
			rejected_weight_g=COALESCE($10,rejected_weight_g),
			crumb_weight_g=COALESCE($11,crumb_weight_g),
			package_net_weight_g=COALESCE($12,package_net_weight_g),
			updated_at=NOW()
		WHERE id=$13 AND outlet_id=$14 AND status IN ('DRAFT','IN_PROGRESS')`,
		req.SoybeanDryWeightG, req.SoybeanCookedDrainedWeightG, req.SoybeanAfterFermentationWeightG,
		req.SagoFlourWeightG, req.TapiocaFlourWeightG, req.StarterWeightG, req.SlicedMixWeightG,
		req.FriedGrossWeightG, req.SaleableWeightG, req.RejectedWeightG, req.CrumbWeightG, req.PackageNetWeightG,
		id, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan pengukuran batch")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusConflict, "Batch tidak ditemukan atau pengukuran sudah dikunci setelah proses selesai")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_BATCH_MEASUREMENTS", "production_batch", id, "pengukuran berat diperbarui")
	OK(w, map[string]bool{"saved": true})
}

func ProductionStartBatch(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai batch")
		return
	}
	defer tx.Rollback(ctx)
	var code, status string
	if err := tx.QueryRow(ctx, `
		SELECT batch_code,status FROM production_batches
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&code, &status); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	if status != "DRAFT" {
		Err(w, http.StatusConflict, "Batch hanya dapat dimulai dari status Draft")
		return
	}
	rows, err := tx.Query(ctx, `
		SELECT id,material_id,planned_qty_base::text
		FROM production_batch_materials WHERE batch_id=$1 AND business_id=$2 ORDER BY material_id
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca kebutuhan bahan batch")
		return
	}
	type line struct {
		ID         int64
		MaterialID int64
		Qty        string
	}
	lines := []line{}
	for rows.Next() {
		var x line
		if err := rows.Scan(&x.ID, &x.MaterialID, &x.Qty); err != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca kebutuhan bahan")
			return
		}
		lines = append(lines, x)
	}
	rows.Close()
	if len(lines) == 0 {
		Err(w, http.StatusConflict, "Batch tidak memiliki komposisi bahan")
		return
	}
	for _, line := range lines {
		qty, e := decimal.NewFromString(line.Qty)
		if e != nil || !qty.IsPositive() {
			Err(w, http.StatusConflict, "Jumlah kebutuhan bahan batch tidak valid")
			return
		}
		if e := manufacturingIssueToWIP(ctx, tx, c, id, line.ID, line.MaterialID, qty, manufacturingUserID(r)); e != nil {
			Err(w, http.StatusConflict, e.Error())
			return
		}
		if _, e := tx.Exec(ctx, `
			UPDATE production_batch_materials SET issued_qty_base=$1
			WHERE id=$2 AND batch_id=$3 AND business_id=$4
		`, decimalStringLegacy(qty), line.ID, id, c.BusinessID); e != nil {
			Err(w, http.StatusInternalServerError, "Gagal mencatat pengeluaran bahan")
			return
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_batches SET status='IN_PROGRESS',started_at=COALESCE(started_at,NOW()),updated_at=NOW()
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3
	`, id, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memulai produksi")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pengeluaran bahan gagal disimpan")
		return
	}
	LogAudit(r, manufacturingUserID(r), "PRODUCTION_BATCH_START", "production_batch", id, code+"; bahan dipindahkan ke WIP")
	OK(w, map[string]interface{}{"started": true, "status": "IN_PROGRESS", "batch_code": code})
}

type ProductionMaterialUsageInput struct {
	MaterialID int64   `json:"material_id"`
	ActualQty  float64 `json:"actual_qty"`
}

func ProductionSetMaterialUsage(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req ProductionMaterialUsageInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Pemakaian bahan tidak valid")
		return
	}
	if req.MaterialID <= 0 || !validNonNegativeQty(req.ActualQty) {
		Err(w, http.StatusBadRequest, "Jumlah aktual bahan tidak boleh negatif")
		return
	}
	qty, err := legacyProductionDecimal(req.ActualQty)
	if err != nil {
		Err(w, http.StatusBadRequest, "Jumlah aktual bahan tidak valid")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memperbarui pemakaian bahan")
		return
	}
	defer tx.Rollback(ctx)
	var status string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM production_batches
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&status); err != nil || status != "IN_PROGRESS" {
		Err(w, http.StatusConflict, "Pemakaian aktual hanya dapat dicatat pada batch yang sedang berjalan")
		return
	}
	var plannedRaw, issuedRaw string
	if err := tx.QueryRow(ctx, `
		SELECT planned_qty_base::text,issued_qty_base::text
		FROM production_batch_materials
		WHERE batch_id=$1 AND material_id=$2 AND business_id=$3
	`, id, req.MaterialID, c.BusinessID).Scan(&plannedRaw, &issuedRaw); err != nil {
		Err(w, http.StatusNotFound, "Bahan tidak termasuk dalam resep batch")
		return
	}
	issued, _ := decimal.NewFromString(issuedRaw)
	if qty.GreaterThan(issued) {
		Err(w, http.StatusConflict, "Pemakaian melebihi bahan yang sudah dikeluarkan ke proses. Catat pengeluaran tambahan terlebih dahulu.")
		return
	}
	tag, err := tx.Exec(ctx, `
		UPDATE production_batch_materials SET actual_qty=$1,actual_qty_base=$1
		WHERE batch_id=$2 AND material_id=$3 AND business_id=$4
	`, decimalStringLegacy(qty), id, req.MaterialID, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan pemakaian bahan")
		return
	}
	if tag.RowsAffected() != 1 {
		Err(w, http.StatusNotFound, "Bahan tidak ditemukan pada batch")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pemakaian bahan gagal disimpan")
		return
	}
	LogAudit(r, manufacturingUserID(r), "PRODUCTION_BATCH_MATERIAL_USAGE", "production_batch", id,
		fmt.Sprintf("bahan %d digunakan %s; rencana %s", req.MaterialID, decimalStringLegacy(qty), plannedRaw))
	OK(w, map[string]interface{}{"saved": true, "actual_qty": decimalStringLegacy(qty), "issued_qty": decimalStringLegacy(issued)})
}

func ProductionAddBatchCost(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req ProductionCostInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Biaya batch tidak valid")
		return
	}
	req.Category, req.Description = strings.ToUpper(strings.TrimSpace(req.Category)), strings.TrimSpace(req.Description)
	switch req.Category {
	case "LABOUR", "ENERGY", "FRYING_OIL", "OTHER":
	default:
		Err(w, http.StatusBadRequest, "Kategori biaya tidak valid")
		return
	}
	if req.Description == "" || req.Amount <= 0 || req.Amount > 1_000_000_000 {
		Err(w, http.StatusBadRequest, "Keterangan dan nominal biaya wajib diisi")
		return
	}
	businessID, err := productionBusinessID(r.Context(), outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	tag, err := db.Pool.Exec(r.Context(), `
		INSERT INTO production_batch_costs(outlet_id,business_id,batch_id,category,description,amount,created_by)
		SELECT $1,$2,$3,$4,$5,$6,$7 WHERE EXISTS(
			SELECT 1 FROM production_batches WHERE id=$3 AND outlet_id=$1 AND business_id=$2 AND status='IN_PROGRESS'
		)
	`, outletID, businessID, id, req.Category, req.Description, req.Amount, productionUserID(r))
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mencatat biaya batch")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusConflict, "Batch tidak ditemukan atau tidak sedang berjalan")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_BATCH_COST", "production_batch", id, req.Category+" Rp"+strconv.FormatInt(req.Amount, 10))
	OK(w, map[string]bool{"saved": true})
}

func ProductionAddBatchCheck(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req ProductionCheckInput
	if err := Decode(r, &req); err != nil {
		Err(w, http.StatusBadRequest, "Catatan pemeriksaan tidak valid")
		return
	}
	req.CheckCode, req.Result, req.Observed = strings.ToUpper(strings.TrimSpace(req.CheckCode)), strings.ToUpper(strings.TrimSpace(req.Result)), strings.TrimSpace(req.Observed)
	validCode := false
	for _, code := range append(append([]string{}, productionRequiredChecks...), legacyProductionRequiredChecks...) {
		if req.CheckCode == code {
			validCode = true
			break
		}
	}
	if !validCode || req.Observed == "" || len(req.Observed) > 2000 {
		Err(w, http.StatusBadRequest, "Tahap pemeriksaan dan hasil pengamatan wajib diisi")
		return
	}
	if req.Result != "PASS" && req.Result != "WARN" && req.Result != "FAIL" {
		Err(w, http.StatusBadRequest, "Hasil pemeriksaan tidak valid")
		return
	}
	tag, err := db.Pool.Exec(r.Context(), `INSERT INTO production_batch_checks
		(outlet_id, batch_id, check_code, observed, result, notes, checked_by)
		SELECT $1,$2,$3,$4,$5,$6,$7 WHERE EXISTS (SELECT 1 FROM production_batches WHERE id=$2 AND outlet_id=$1 AND status IN ('IN_PROGRESS','READY_FOR_QC','COMPLETED_PENDING_QC','QUALITY_HOLD'))`,
		outletID, id, req.CheckCode, req.Observed, req.Result, strings.TrimSpace(req.Notes), productionUserID(r))
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan pemeriksaan mutu")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusConflict, "Batch tidak ditemukan atau tidak menerima pemeriksaan")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_BATCH_QC", "production_batch", id, req.CheckCode+" "+req.Result)
	OK(w, map[string]bool{"saved": true})
}

type ProductionCompleteInput struct {
	GoodOutputQty     int    `json:"good_output_qty"`
	RejectedOutputQty int    `json:"rejected_output_qty"`
	Notes             string `json:"notes"`
}

func ProductionCompleteBatch(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req ProductionCompleteInput
	if err := Decode(r, &req); err != nil {
		Err(w, http.StatusBadRequest, "Hasil batch tidak valid")
		return
	}
	if req.GoodOutputQty < 0 || req.RejectedOutputQty < 0 || req.GoodOutputQty > 1_000_000 || req.RejectedOutputQty > 1_000_000 || req.GoodOutputQty+req.RejectedOutputQty == 0 {
		Err(w, http.StatusBadRequest, "Hasil layak jual dan produk cacat harus diisi")
		return
	}
	status := "READY_FOR_QC"
	tag, err := db.Pool.Exec(r.Context(), `UPDATE production_batches SET good_output_qty=$1, rejected_output_qty=$2, notes=CASE WHEN $3='' THEN notes ELSE notes || E'\n' || $3 END,
		status=$4, completed_at=NOW(), updated_at=NOW()
		WHERE id=$5 AND outlet_id=$6 AND status='IN_PROGRESS'`, req.GoodOutputQty, req.RejectedOutputQty, strings.TrimSpace(req.Notes), status, id, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan hasil produksi")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusConflict, "Batch tidak ditemukan atau belum berjalan")
		return
	}
	LogAudit(r, productionUserID(r), "PRODUCTION_BATCH_COMPLETE", "production_batch", id, fmt.Sprintf("layak jual %d; cacat %d", req.GoodOutputQty, req.RejectedOutputQty))
	OK(w, map[string]interface{}{"status": status, "good_output_qty": req.GoodOutputQty, "rejected_output_qty": req.RejectedOutputQty})
}

// Release is the only operation that consumes raw materials and adds finished goods to POS stock.
// It locks all affected rows and commits material movements, finished stock, HPP, and batch status atomically.
func ProductionReleaseBatch(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai rilis batch")
		return
	}
	defer tx.Rollback(ctx)

	var batchCode, status string
	var productID int64
	var goodQty int
	if err := tx.QueryRow(ctx, `
		SELECT batch_code,product_id,good_output_qty,status
		FROM production_batches
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&batchCode, &productID, &goodQty, &status); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	if status != "READY_FOR_QC" && status != "QUALITY_HOLD" {
		Err(w, http.StatusConflict, "Batch belum siap untuk pemeriksaan akhir")
		return
	}
	if goodQty <= 0 {
		Err(w, http.StatusConflict, "Batch tidak memiliki hasil layak jual")
		return
	}

	checkRows, err := tx.Query(ctx, `
		SELECT DISTINCT ON(check_code) check_code,result
		FROM production_batch_checks WHERE batch_id=$1 AND outlet_id=$2
		ORDER BY check_code,checked_at DESC,id DESC
	`, id, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa status mutu batch")
		return
	}
	latest := map[string]string{}
	for checkRows.Next() {
		var code, result string
		if err := checkRows.Scan(&code, &result); err != nil {
			checkRows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca pemeriksaan mutu")
			return
		}
		latest[code] = result
	}
	checkRows.Close()
	for _, code := range legacyProductionRequiredChecks {
		if latest[code] != "PASS" {
			_, _ = tx.Exec(ctx, `UPDATE production_batches SET status='QUALITY_HOLD',updated_at=NOW()
				WHERE id=$1 AND business_id=$2 AND outlet_id=$3`, id, c.BusinessID, c.OutletID)
			if err := tx.Commit(ctx); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal menyimpan status tahan mutu")
				return
			}
			Err(w, http.StatusConflict, "Batch ditahan: semua enam pemeriksaan harus memiliki hasil PASS terbaru sebelum stok dilepas")
			return
		}
	}

	rows, err := tx.Query(ctx, `
		SELECT id,material_id,actual_qty::text,issued_qty_base::text
		FROM production_batch_materials
		WHERE batch_id=$1 AND business_id=$2 ORDER BY material_id
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca pemakaian bahan")
		return
	}
	type useRow struct {
		BatchMaterialID int64
		MaterialID      int64
		Actual          string
		Issued          string
	}
	uses := []useRow{}
	for rows.Next() {
		var line useRow
		var actual *string
		if err := rows.Scan(&line.BatchMaterialID, &line.MaterialID, &actual, &line.Issued); err != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca pemakaian bahan")
			return
		}
		if actual == nil {
			rows.Close()
			Err(w, http.StatusConflict, "Pemakaian aktual seluruh bahan wajib dicatat sebelum rilis")
			return
		}
		line.Actual = *actual
		uses = append(uses, line)
	}
	rows.Close()
	if len(uses) == 0 {
		Err(w, http.StatusConflict, "Batch tidak memiliki kebutuhan bahan")
		return
	}
	for _, line := range uses {
		actual, e := decimal.NewFromString(line.Actual)
		issued, e2 := decimal.NewFromString(line.Issued)
		if e != nil || e2 != nil || actual.IsNegative() || actual.GreaterThan(issued) {
			Err(w, http.StatusConflict, "Pemakaian aktual salah satu bahan melebihi jumlah yang telah dikeluarkan")
			return
		}
		if e := reconcileBatchWIP(ctx, tx, c, id, line.MaterialID, line.BatchMaterialID, actual, decimal.Zero, manufacturingUserID(r)); e != nil {
			Err(w, http.StatusConflict, e.Error())
			return
		}
	}

	var materialCost int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(ROUND(SUM((consumed_qty+waste_qty)*unit_cost_snapshot)),0)::bigint
		FROM production_batch_material_allocations
		WHERE batch_id=$1 AND business_id=$2
	`, id, c.BusinessID).Scan(&materialCost); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghitung biaya bahan batch")
		return
	}
	var unvalued int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM production_batch_material_allocations
		WHERE batch_id=$1 AND business_id=$2 AND (unit_cost_snapshot<=0)
		  AND consumed_qty+waste_qty>0
	`, id, c.BusinessID).Scan(&unvalued); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa nilai bahan batch")
		return
	}
	if unvalued > 0 {
		Err(w, http.StatusConflict, "Ada bahan yang belum memiliki biaya perolehan. Perbaiki nilai lot bahan sebelum rilis.")
		return
	}
	var conversionCost int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM production_batch_costs
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3`, id, c.BusinessID, c.OutletID).Scan(&conversionCost); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghitung biaya tambahan batch")
		return
	}
	totalCost := materialCost + conversionCost
	unitCost := int64(math.Round(float64(totalCost) / float64(goodQty)))

	var productName string
	var oldStock int
	var oldCost int64
	var active bool
	var packagingProfileID *int64
	if err := tx.QueryRow(ctx, `SELECT name,stock,cost,is_active,packaging_profile_id
		FROM products WHERE id=$1 AND outlet_id=$2 FOR UPDATE`, productID, c.OutletID).
		Scan(&productName, &oldStock, &oldCost, &active, &packagingProfileID); err != nil || !active {
		Err(w, http.StatusConflict, "Produk hasil produksi tidak ditemukan atau nonaktif")
		return
	}
	if packagingProfileID != nil {
		Err(w, http.StatusConflict, "Produk ini sudah memakai alur kemasan terpisah. Gunakan rilis produk curah dan pekerjaan pengemasan; jalur produksi lama tidak boleh memasukkan stok langsung ke POS.")
		return
	}
	newStock := oldStock + goodQty
	if newStock > 2_000_000_000 {
		Err(w, http.StatusConflict, "Jumlah stok hasil produksi melebihi batas sistem")
		return
	}
	newCost := unitCost
	if newStock > 0 {
		newCost = int64(math.Round((float64(oldStock)*float64(oldCost) + float64(goodQty)*float64(unitCost)) / float64(newStock)))
	}
	if _, err := tx.Exec(ctx, `UPDATE products SET stock=$1,cost=$2,updated_at=NOW() WHERE id=$3 AND outlet_id=$4`, newStock, newCost, productID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menambahkan hasil produksi ke stok barang jadi")
		return
	}
	if _, err := tx.Exec(ctx, `INSERT INTO stock_movements(product_id,type,qty,unit_cost,note,user_id)
		VALUES($1,'IN',$2,$3,$4,$5)`, productID, goodQty, unitCost, "Hasil produksi "+batchCode, manufacturingUserID(r)); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mencatat stok hasil produksi")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_batch_materials bm
		SET unit_cost_snapshot=COALESCE(x.unit_cost,0),total_cost_snapshot=COALESCE(x.total_cost,0)
		FROM (
		  SELECT batch_material_id,
		         CASE WHEN SUM(consumed_qty+waste_qty)>0
		              THEN SUM((consumed_qty+waste_qty)*unit_cost_snapshot)/SUM(consumed_qty+waste_qty)
		              ELSE 0 END AS unit_cost,
		         ROUND(SUM((consumed_qty+waste_qty)*unit_cost_snapshot))::bigint AS total_cost
		  FROM production_batch_material_allocations
		  WHERE batch_id=$1 AND business_id=$2
		  GROUP BY batch_material_id
		) x
		WHERE bm.id=x.batch_material_id AND bm.batch_id=$1 AND bm.business_id=$2
	`, id, c.BusinessID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan snapshot biaya aktual bahan")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_batches SET status='RELEASED',material_cost=$1,conversion_cost=$2,total_cost=$3,
		  unit_cost=$4,released_at=NOW(),released_by=$5,updated_at=NOW()
		WHERE id=$6 AND business_id=$7 AND outlet_id=$8
	`, materialCost, conversionCost, totalCost, unitCost, manufacturingUserID(r), id, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyelesaikan rilis batch")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Rilis batch gagal disimpan")
		return
	}
	LogAudit(r, manufacturingUserID(r), "PRODUCTION_BATCH_RELEASE", "production_batch", id,
		fmt.Sprintf("%s: %d %s; HPP/unit Rp%d", productName, goodQty, "unit", unitCost))
	OK(w, map[string]interface{}{"batch_code": batchCode, "product_id": productID, "product_name": productName,
		"good_output_qty": goodQty, "stock_before": oldStock, "stock_after": newStock,
		"material_cost": materialCost, "conversion_cost": conversionCost, "total_cost": totalCost,
		"unit_cost": unitCost, "new_average_product_cost": newCost, "status": "RELEASED"})
}

func ProductionBatchDetail(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	businessID, err := productionBusinessID(r.Context(), outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan bisnis outlet")
		return
	}
	locationID, err := productionLocationID(r.Context(), outletID, "RAW_MATERIAL")
	if err != nil {
		Err(w, http.StatusConflict, "Lokasi gudang bahan baku outlet belum tersedia")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var batch ProductionBatchRow
	err = db.Pool.QueryRow(r.Context(), `
		SELECT b.id,b.batch_code,b.recipe_id,r.name,r.version,b.product_id,p.name,p.unit,
		       COALESCE(e.code,''),b.planned_output_qty,b.good_output_qty,b.rejected_output_qty,b.status,
		       b.material_cost,b.conversion_cost,b.total_cost,b.unit_cost,b.notes,
		       b.soybean_dry_weight_g,b.soybean_cooked_drained_weight_g,b.soybean_after_fermentation_weight_g,
		       b.sago_flour_weight_g,b.tapioca_flour_weight_g,b.starter_weight_g,b.sliced_mix_weight_g,
		       b.fried_gross_weight_g,b.saleable_weight_g,b.rejected_weight_g,b.crumb_weight_g,b.package_net_weight_g,
		       b.created_at
		FROM production_batches b
		JOIN production_recipes r ON r.id=b.recipe_id AND r.business_id=b.business_id
		JOIN products p ON p.id=b.product_id AND p.outlet_id=b.outlet_id
		LEFT JOIN production_experiments e ON e.id=b.experiment_id AND e.business_id=b.business_id
		WHERE b.id=$1 AND b.business_id=$2 AND b.outlet_id=$3
	`, id, businessID, outletID).Scan(
		&batch.ID, &batch.BatchCode, &batch.RecipeID, &batch.RecipeName, &batch.RecipeVersion, &batch.ProductID, &batch.ProductName,
		&batch.ProductUnit, &batch.ExperimentCode, &batch.PlannedOutputQty, &batch.GoodOutputQty, &batch.RejectedOutputQty,
		&batch.Status, &batch.MaterialCost, &batch.ConversionCost, &batch.TotalCost, &batch.UnitCost, &batch.Notes,
		&batch.SoybeanDryWeightG, &batch.SoybeanCookedDrainedWeightG, &batch.SoybeanAfterFermentationWeightG,
		&batch.SagoFlourWeightG, &batch.TapiocaFlourWeightG, &batch.StarterWeightG, &batch.SlicedMixWeightG,
		&batch.FriedGrossWeightG, &batch.SaleableWeightG, &batch.RejectedWeightG, &batch.CrumbWeightG, &batch.PackageNetWeightG,
		&batch.CreatedAt)
	if err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	matRows, err := db.Pool.Query(r.Context(), `
		SELECT bm.material_id,rm.name,bm.planned_qty,bm.actual_qty,bm.unit,
		       bm.unit_cost_snapshot,bm.total_cost_snapshot,
		       COALESCE(b.on_hand_qty,0)::float8,COALESCE(ROUND(b.average_unit_cost),0)::bigint
		FROM production_batch_materials bm
		JOIN raw_materials rm ON rm.id=bm.material_id AND rm.business_id=bm.business_id
		LEFT JOIN material_stock_balances b
		  ON b.material_id=rm.id AND b.outlet_id=$2 AND b.location_id=$3
		WHERE bm.batch_id=$1 AND bm.business_id=$4 AND bm.outlet_id=$2
		ORDER BY rm.name
	`, id, outletID, locationID, businessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat rincian bahan batch")
		return
	}
	defer matRows.Close()
	type matDetail struct {
		MaterialID        int64    `json:"material_id"`
		MaterialName      string   `json:"material_name"`
		PlannedQty        float64  `json:"planned_qty"`
		ActualQty         *float64 `json:"actual_qty"`
		Unit              string   `json:"unit"`
		UnitCostSnapshot  *int64   `json:"unit_cost_snapshot"`
		TotalCostSnapshot *int64   `json:"total_cost_snapshot"`
		StockQty          float64  `json:"stock_qty"`
		AverageUnitCost   int64    `json:"average_unit_cost"`
	}
	materials := []matDetail{}
	for matRows.Next() {
		var item matDetail
		if err := matRows.Scan(&item.MaterialID, &item.MaterialName, &item.PlannedQty, &item.ActualQty, &item.Unit,
			&item.UnitCostSnapshot, &item.TotalCostSnapshot, &item.StockQty, &item.AverageUnitCost); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca bahan batch")
			return
		}
		materials = append(materials, item)
	}
	if err := matRows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca bahan batch")
		return
	}
	checkRows, err := db.Pool.Query(r.Context(), `
		SELECT check_code,observed,result,notes,checked_at
		FROM production_batch_checks WHERE batch_id=$1 AND outlet_id=$2
		ORDER BY checked_at DESC,id DESC
	`, id, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat pemeriksaan mutu")
		return
	}
	defer checkRows.Close()
	type checkDetail struct {
		CheckCode string    `json:"check_code"`
		Observed  string    `json:"observed"`
		Result    string    `json:"result"`
		Notes     string    `json:"notes"`
		CheckedAt time.Time `json:"checked_at"`
	}
	checks := []checkDetail{}
	for checkRows.Next() {
		var item checkDetail
		if err := checkRows.Scan(&item.CheckCode, &item.Observed, &item.Result, &item.Notes, &item.CheckedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca pemeriksaan")
			return
		}
		checks = append(checks, item)
	}
	if err := checkRows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca pemeriksaan")
		return
	}
	OK(w, map[string]interface{}{"batch": batch, "materials": materials, "checks": checks, "required_checks": legacyProductionRequiredChecks})
}
