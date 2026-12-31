package handler

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/neuralforgeio/internal/db"
)

type packagingConfigurationWorkflowInput struct {
	ProfileID                 int64                       `json:"profile_id"`
	PackagedBusinessProductID int64                       `json:"packaged_business_product_id"`
	SourceBusinessProductID   int64                       `json:"source_business_product_id"`
	BusinessProductCode       string                      `json:"business_product_code"`
	BusinessProductName       string                      `json:"business_product_name"`
	BusinessProductCategory   string                      `json:"business_product_category"`
	ProfileCode               string                      `json:"profile_code"`
	ProfileName               string                      `json:"profile_name"`
	PackageType               string                      `json:"package_type"`
	NetWeightGrams            string                      `json:"net_weight_grams"`
	SKU                       string                      `json:"sku"`
	POSName                   string                      `json:"pos_name"`
	Category                  string                      `json:"category"`
	InitialSellingPrice       int64                       `json:"initial_selling_price"`
	MinStock                  int                         `json:"min_stock"`
	Items                     []packagingProfileItemInput `json:"items"`
}

// One operation persists the packaged product, profile, BOM, POS SKU and
// outlet mapping. Editing a profile creates a new immutable profile version.
func ManufacturingSavePackagingConfiguration(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req packagingConfigurationWorkflowInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Konfigurasi kemasan tidak valid")
		return
	}
	req.BusinessProductCode = strings.TrimSpace(req.BusinessProductCode)
	req.BusinessProductName = strings.TrimSpace(req.BusinessProductName)
	req.BusinessProductCategory = strings.TrimSpace(req.BusinessProductCategory)
	req.ProfileCode = strings.TrimSpace(req.ProfileCode)
	req.ProfileName = strings.TrimSpace(req.ProfileName)
	req.PackageType = strings.TrimSpace(req.PackageType)
	req.SKU = strings.TrimSpace(req.SKU)
	req.POSName = strings.TrimSpace(req.POSName)
	req.Category = strings.TrimSpace(req.Category)
	if req.SourceBusinessProductID <= 0 || req.ProfileCode == "" || req.ProfileName == "" ||
		req.PackageType == "" || req.SKU == "" || req.POSName == "" ||
		req.InitialSellingPrice < 0 || req.MinStock < 0 || len(req.Items) == 0 || len(req.Items) > 50 {
		Err(w, http.StatusBadRequest, "Produk curah, identitas SKU, berat, BOM, dan jenis kemasan wajib dilengkapi")
		return
	}
	netWeight, err := parseQty(req.NetWeightGrams, false)
	if err != nil {
		Err(w, http.StatusBadRequest, "Berat netto harus lebih besar dari nol")
		return
	}
	if req.ProfileID == 0 && req.PackagedBusinessProductID == 0 && (req.BusinessProductCode == "" || req.BusinessProductName == "") {
		Err(w, http.StatusBadRequest, "Pilih produk induk atau isi nama dan kode produk baru")
		return
	}

	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat menyimpan konfigurasi kemasan")
		return
	}
	defer tx.Rollback(ctx)

	var sourceKind string
	if err := tx.QueryRow(ctx, `
		SELECT product_kind FROM business_products
		WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
	`, req.SourceBusinessProductID, c.BusinessID).Scan(&sourceKind); err != nil || sourceKind != "BULK" {
		Err(w, http.StatusBadRequest, "Produk sumber harus produk curah aktif pada bisnis ini")
		return
	}

	var packagedBusinessProductID, existingProductID int64
	if req.ProfileID > 0 {
		if err := tx.QueryRow(ctx, `
			SELECT p.packaged_business_product_id,ppo.product_id
			FROM packaging_profiles p
			JOIN packaging_profile_outlets ppo ON ppo.profile_id=p.id
			  AND ppo.business_id=p.business_id AND ppo.outlet_id=$3 AND ppo.is_active=TRUE
			WHERE p.id=$1 AND p.business_id=$2
			FOR UPDATE OF p,ppo
		`, req.ProfileID, c.BusinessID, c.OutletID).Scan(&packagedBusinessProductID, &existingProductID); err != nil {
			Err(w, http.StatusNotFound, "Konfigurasi kemasan tidak ditemukan pada outlet ini")
			return
		}
		var packagedKind string
		if err := tx.QueryRow(ctx, `
			SELECT product_kind FROM business_products
			WHERE id=$1 AND business_id=$2 AND is_active=TRUE
		`, packagedBusinessProductID, c.BusinessID).Scan(&packagedKind); err != nil || packagedKind != "PACKAGED" {
			Err(w, http.StatusConflict, "Produk kemasan pada konfigurasi lama tidak valid")
			return
		}
	} else if req.PackagedBusinessProductID > 0 {
		packagedBusinessProductID = req.PackagedBusinessProductID
		var packagedKind string
		if err := tx.QueryRow(ctx, `
			SELECT product_kind FROM business_products
			WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
		`, packagedBusinessProductID, c.BusinessID).Scan(&packagedKind); err != nil || packagedKind != "PACKAGED" {
			Err(w, http.StatusBadRequest, "Produk induk yang dipilih bukan produk kemasan aktif")
			return
		}
	} else {
		category := req.BusinessProductCategory
		if category == "" {
			category = "Keripik Tempe Sagu"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO business_product_categories(business_id,name)
			VALUES($1,$2) ON CONFLICT DO NOTHING
		`, c.BusinessID, category); err != nil {
			Err(w, http.StatusInternalServerError, "Kategori produk gagal disiapkan")
			return
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO business_products(business_id,code,name,category,product_kind,unit,created_by)
			VALUES($1,$2,$3,$4,'PACKAGED','pcs',$5) RETURNING id
		`, c.BusinessID, req.BusinessProductCode, req.BusinessProductName, category, manufacturingUserID(r)).Scan(&packagedBusinessProductID); err != nil {
			Err(w, http.StatusConflict, "Produk kemasan gagal dibuat. Periksa kode produk.")
			return
		}
	}

	type normalizedItem struct {
		materialID int64
		component  string
		quantity   decimal.Decimal
		baseUnit   string
		note       string
	}
	normalized := make([]normalizedItem, 0, len(req.Items))
	seen := map[int64]bool{}
	hasPhysicalPackaging := false
	bulkPerPack := netWeight
	for _, input := range req.Items {
		if input.MaterialID <= 0 || seen[input.MaterialID] {
			Err(w, http.StatusBadRequest, "BOM tidak valid atau terdapat bahan berulang")
			return
		}
		seen[input.MaterialID] = true
		qty, parseErr := parseQty(input.QuantityPerPack, false)
		if parseErr != nil || strings.TrimSpace(input.UnitCode) == "" {
			Err(w, http.StatusBadRequest, "Jumlah bahan per kemasan tidak valid")
			return
		}
		component := strings.ToUpper(strings.TrimSpace(input.ComponentType))
		if component == "" {
			component = "PACKAGING_COMPONENT"
		}
		if component != "PRODUCT_INGREDIENT" && component != "PACKAGING_COMPONENT" {
			Err(w, http.StatusBadRequest, "Jenis komponen kemasan tidak valid")
			return
		}
		unit, unitErr := resolveMaterialUnit(ctx, tx, c.BusinessID, input.MaterialID, strings.TrimSpace(input.UnitCode))
		if unitErr != nil {
			Err(w, http.StatusBadRequest, unitErr.Error())
			return
		}
		var baseUnit, dimension string
		var isPackaging bool
		if err := tx.QueryRow(ctx, `
			SELECT base_unit_code,unit_dimension,is_packaging_material
			FROM raw_materials WHERE id=$1 AND business_id=$2 AND is_active=TRUE
		`, input.MaterialID, c.BusinessID).Scan(&baseUnit, &dimension, &isPackaging); err != nil {
			Err(w, http.StatusBadRequest, "Bahan konfigurasi tidak ditemukan atau nonaktif")
			return
		}
		if unit.BaseUnit != baseUnit || unit.Dimension != dimension {
			Err(w, http.StatusBadRequest, "Satuan BOM tidak cocok dengan master bahan")
			return
		}
		baseQty := qty.Mul(unit.Factor)
		switch component {
		case "PACKAGING_COMPONENT":
			if !isPackaging {
				Err(w, http.StatusBadRequest, "Pouch, label, dan segel harus ditandai sebagai bahan kemasan")
				return
			}
			hasPhysicalPackaging = true
		case "PRODUCT_INGREDIENT":
			if isPackaging || dimension != "MASS" || strings.ToLower(baseUnit) != "g" {
				Err(w, http.StatusBadRequest, "Bumbu/bahan isi harus berupa bahan non-kemasan dengan satuan dasar gram")
				return
			}
			bulkPerPack = bulkPerPack.Sub(baseQty)
		}
		normalized = append(normalized, normalizedItem{input.MaterialID, component, baseQty, baseUnit, strings.TrimSpace(input.Note)})
	}
	if !hasPhysicalPackaging {
		Err(w, http.StatusBadRequest, "Tambahkan minimal satu komponen fisik kemasan, misalnya pouch atau plastik")
		return
	}
	if !bulkPerPack.IsPositive() {
		Err(w, http.StatusBadRequest, "Total bumbu/bahan isi harus lebih kecil dari berat netto")
		return
	}

	var version int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version),0)+1 FROM packaging_profiles
		WHERE business_id=$1 AND code=$2
	`, c.BusinessID, req.ProfileCode).Scan(&version); err != nil {
		Err(w, http.StatusInternalServerError, "Versi konfigurasi tidak dapat ditentukan")
		return
	}
	var newProfileID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO packaging_profiles
		 (business_id,code,name,source_business_product_id,packaged_business_product_id,
		  package_type,net_weight_g,bulk_product_qty_per_pack_g,version,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id
	`, c.BusinessID, req.ProfileCode, req.ProfileName, req.SourceBusinessProductID,
		packagedBusinessProductID, req.PackageType, decimalString(netWeight),
		decimalString(bulkPerPack), version, manufacturingUserID(r)).Scan(&newProfileID); err != nil {
		Err(w, http.StatusConflict, "Versi konfigurasi gagal disimpan")
		return
	}
	for _, item := range normalized {
		if _, err := tx.Exec(ctx, `
			INSERT INTO packaging_profile_items
			 (business_id,profile_id,material_id,component_type,quantity_per_pack_base,unit_code,note)
			VALUES($1,$2,$3,$4,$5,$6,$7)
		`, c.BusinessID, newProfileID, item.materialID, item.component,
			decimalString(item.quantity), item.baseUnit, item.note); err != nil {
			Err(w, http.StatusInternalServerError, "Komposisi bahan gagal disimpan")
			return
		}
	}

	if req.ProfileID > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE packaging_profile_outlets SET profile_id=$1
			WHERE profile_id=$2 AND outlet_id=$3 AND business_id=$4 AND product_id=$5
		`, newProfileID, req.ProfileID, c.OutletID, c.BusinessID, existingProductID); err != nil {
			Err(w, http.StatusInternalServerError, "Pemetaan produk kemasan gagal diperbarui")
			return
		}
		if _, err := tx.Exec(ctx, `
			UPDATE products SET packaging_profile_id=$1,business_product_id=$2
			WHERE id=$3 AND outlet_id=$4
		`, newProfileID, packagedBusinessProductID, existingProductID, c.OutletID); err != nil {
			Err(w, http.StatusInternalServerError, "Hubungan SKU dengan konfigurasi baru gagal diperbarui")
			return
		}
	} else {
		category := req.Category
		if category == "" {
			category = "Keripik Tempe Sagu"
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO products(name,sku,category,price,cost,stock,min_stock,unit,outlet_id,business_product_id,packaging_profile_id)
			VALUES($1,$2,$3,$4,0,0,$5,'pcs',$6,$7,$8) RETURNING id
		`, req.POSName, req.SKU, category, req.InitialSellingPrice, req.MinStock,
			c.OutletID, packagedBusinessProductID, newProfileID).Scan(&existingProductID); err != nil {
			Err(w, http.StatusConflict, "SKU penjualan gagal dibuat. Periksa kode SKU.")
			return
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO packaging_profile_outlets(business_id,profile_id,outlet_id,product_id)
			VALUES($1,$2,$3,$4)
		`, c.BusinessID, newProfileID, c.OutletID, existingProductID); err != nil {
			Err(w, http.StatusConflict, "SKU gagal dihubungkan dengan konfigurasi kemasan")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Konfigurasi kemasan gagal disimpan")
		return
	}
	action := "MANUFACTURING_PACKAGING_CONFIGURATION_CREATE"
	if req.ProfileID > 0 {
		action = "MANUFACTURING_PACKAGING_CONFIGURATION_VERSION"
	}
	manufacturingAudit(r, action, "packaging_profile", newProfileID,
		fmt.Sprintf("%s versi %d; SKU %s", req.ProfileName, version, req.SKU))
	Created(w, map[string]interface{}{
		"id": newProfileID, "version": version, "product_id": existingProductID,
		"business_product_id": packagedBusinessProductID, "sku": req.SKU,
		"net_weight_grams":                     decimalString(netWeight),
		"bulk_product_quantity_per_pack_grams": decimalString(bulkPerPack),
	})
}

type packagingRecordCheckInput struct {
	CheckCode string `json:"check_code"`
	Observed  string `json:"observed"`
	Result    string `json:"result"`
	Notes     string `json:"notes"`
}
type packagingRecordMaterialInput struct {
	MaterialID       int64  `json:"material_id"`
	ConsumedQuantity string `json:"consumed_quantity"`
	WasteQuantity    string `json:"waste_quantity"`
}
type packagingRecordCostInput struct {
	Category    string `json:"category"`
	Description string `json:"description"`
	Amount      int64  `json:"amount"`
}
type packagingRecordInput struct {
	BatchID             int64                          `json:"batch_id"`
	ProfileID           int64                          `json:"profile_id"`
	GoodPackCount       int                            `json:"good_pack_count"`
	RejectedPackCount   int                            `json:"rejected_pack_count"`
	SellingPrice        int64                          `json:"selling_price"`
	ActualBulkUsedGrams string                         `json:"actual_bulk_used_grams"`
	Materials           []packagingRecordMaterialInput `json:"materials"`
	Costs               []packagingRecordCostInput     `json:"costs"`
	Checks              []packagingRecordCheckInput    `json:"checks"`
	Notes               string                         `json:"notes"`
}

var packagingRequiredChecks = []string{"NET_WEIGHT", "SEAL", "LABEL", "PACKAGE_CONDITION", "COUNT"}

func validatePackagingRecordChecks(checks []packagingRecordCheckInput) (bool, error) {
	if len(checks) != len(packagingRequiredChecks) {
		return false, fmt.Errorf("lengkapi lima pemeriksaan mutu kemasan")
	}
	seen := map[string]bool{}
	allPass := true
	for _, check := range checks {
		code := strings.ToUpper(strings.TrimSpace(check.CheckCode))
		result := strings.ToUpper(strings.TrimSpace(check.Result))
		if !containsString(packagingRequiredChecks, code) || seen[code] {
			return false, fmt.Errorf("kode pemeriksaan tidak valid atau berulang")
		}
		seen[code] = true
		if result != "PASS" && result != "FAIL" {
			return false, fmt.Errorf("setiap pemeriksaan harus dipilih Lulus atau Tidak Lulus")
		}
		if result == "FAIL" {
			allPass = false
			if strings.TrimSpace(check.Observed) == "" {
				return false, fmt.Errorf("temuan wajib diisi pada pemeriksaan yang tidak lulus")
			}
		}
		if len(check.Observed) > 2000 || len(check.Notes) > 2000 {
			return false, fmt.Errorf("temuan dan catatan maksimal 2.000 karakter")
		}
	}
	for _, code := range packagingRequiredChecks {
		if !seen[code] {
			return false, fmt.Errorf("lengkapi lima pemeriksaan mutu kemasan")
		}
	}
	return allPass, nil
}

func containsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func insertPackagingRecordChecks(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	runID int64, checks []packagingRecordCheckInput, userID int64) error {
	for _, check := range checks {
		_, err := tx.Exec(ctx, `
			INSERT INTO packaging_run_checks
			 (business_id,outlet_id,packaging_run_id,check_code,observed,result,notes,checked_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		`, c.BusinessID, c.OutletID, runID, strings.ToUpper(strings.TrimSpace(check.CheckCode)),
			strings.TrimSpace(check.Observed), strings.ToUpper(strings.TrimSpace(check.Result)),
			strings.TrimSpace(check.Notes), userID)
		if err != nil {
			return err
		}
	}
	return nil
}

func finalizeAtomicPackagingRun(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	runID int64, userID int64) (map[string]interface{}, error) {
	var runCode, status string
	var productID, bulkLotID, profileID int64
	var goodCount int
	var totalCost, unitCost int64
	if err := tx.QueryRow(ctx, `
		SELECT run_code,product_id,bulk_lot_id,profile_id,good_pack_count,total_cost,unit_cost,status
		FROM packaging_runs
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 AND atomic_recorded=TRUE
		FOR UPDATE
	`, runID, c.BusinessID, c.OutletID).Scan(&runCode, &productID, &bulkLotID, &profileID,
		&goodCount, &totalCost, &unitCost, &status); err != nil {
		return nil, err
	}
	if status == "RELEASED" {
		return nil, fmt.Errorf("hasil pengemasan ini sudah masuk stok penjualan")
	}
	if goodCount <= 0 {
		return nil, fmt.Errorf("tidak ada kemasan layak untuk dirilis")
	}
	var existingLotID int64
	err := tx.QueryRow(ctx, `SELECT id FROM finished_goods_lots WHERE packaging_run_id=$1`, runID).Scan(&existingLotID)
	if err == nil {
		return nil, fmt.Errorf("lot barang jadi untuk pekerjaan ini sudah terbentuk")
	}
	if err != pgx.ErrNoRows {
		return nil, err
	}

	var oldStock int
	var oldCost int64
	if err := tx.QueryRow(ctx, `
		SELECT stock,cost FROM products WHERE id=$1 AND outlet_id=$2 AND is_active=TRUE FOR UPDATE
	`, productID, c.OutletID).Scan(&oldStock, &oldCost); err != nil {
		return nil, fmt.Errorf("produk penjualan tidak ditemukan atau nonaktif: %w", err)
	}
	newStock := oldStock + goodCount
	newCost := unitCost
	if newStock > 0 {
		newCost = int64(decimal.NewFromInt(int64(oldStock)).Mul(decimal.NewFromInt(oldCost)).
			Add(decimal.NewFromInt(int64(goodCount)).Mul(decimal.NewFromInt(unitCost))).
			Div(decimal.NewFromInt(int64(newStock))).Round(0).IntPart())
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products SET stock=$1,cost=$2,updated_at=NOW()
		WHERE id=$3 AND outlet_id=$4
	`, newStock, newCost, productID, c.OutletID); err != nil {
		return nil, err
	}

	var batchID int64
	if err := tx.QueryRow(ctx, `
		SELECT batch_id FROM bulk_inventory_lots WHERE id=$1 AND business_id=$2 AND outlet_id=$3
	`, bulkLotID, c.BusinessID, c.OutletID).Scan(&batchID); err != nil {
		return nil, err
	}
	lotCode := fmt.Sprintf("FG-%s", runCode)
	var finishedGoodsLotID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO finished_goods_lots
		 (business_id,outlet_id,product_id,packaged_business_product_id,packaging_profile_id,
		  packaging_run_id,bulk_lot_id,batch_id,lot_code,total_qty,available_qty,unit_cost,total_cost,status)
		SELECT $1,$2,$3,p.packaged_business_product_id,$4,$5,$6,$7,$8,$9,$9,$10,$11,'AVAILABLE'
		FROM packaging_profiles p WHERE p.id=$4 AND p.business_id=$1
		RETURNING id
	`, c.BusinessID, c.OutletID, productID, profileID, runID, bulkLotID, batchID,
		lotCode, goodCount, unitCost, totalCost).Scan(&finishedGoodsLotID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO stock_movements(product_id,type,qty,unit_cost,note,user_id,finished_goods_lot_id)
		VALUES($1,'IN',$2,$3,$4,$5,$6)
	`, productID, goodCount, unitCost, "Hasil pengemasan "+runCode, userID, finishedGoodsLotID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE packaging_runs SET status='RELEASED',released_at=NOW(),updated_at=NOW()
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3
	`, runID, c.BusinessID, c.OutletID); err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"finished_goods_lot_id": finishedGoodsLotID, "lot_code": lotCode,
		"stock_before": oldStock, "stock_after": newStock,
	}, nil
}

func ManufacturingRecordPackaging(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req packagingRecordInput
	if Decode(r, &req) != nil || req.BatchID <= 0 || req.ProfileID <= 0 ||
		req.GoodPackCount <= 0 || req.RejectedPackCount < 0 ||
		req.GoodPackCount+req.RejectedPackCount > 1000000 || req.SellingPrice < 0 ||
		len(req.Materials) > 50 || len(req.Costs) > 20 {
		Err(w, http.StatusBadRequest, "Batch, konfigurasi, jumlah hasil, dan harga jual tidak valid")
		return
	}
	allPass, err := validatePackagingRecordChecks(req.Checks)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	totalPackCount := req.GoodPackCount + req.RejectedPackCount
	userID := manufacturingUserID(r)
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat mencatat hasil pengemasan")
		return
	}
	defer tx.Rollback(ctx)

	var sourceProductID, packagedProductID int64
	var netWeightRaw, bulkPerPackRaw string
	if err := tx.QueryRow(ctx, `
		SELECT source_business_product_id,packaged_business_product_id,
		       net_weight_g::text,bulk_product_qty_per_pack_g::text
		FROM packaging_profiles WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
	`, req.ProfileID, c.BusinessID).Scan(&sourceProductID, &packagedProductID, &netWeightRaw, &bulkPerPackRaw); err != nil {
		Err(w, http.StatusNotFound, "Konfigurasi kemasan tidak ditemukan atau tidak aktif")
		return
	}
	bulkPerPack, parseErr := decimal.NewFromString(bulkPerPackRaw)
	if parseErr != nil || !bulkPerPack.IsPositive() {
		Err(w, http.StatusConflict, "Komposisi keripik curah pada konfigurasi tidak valid")
		return
	}
	formulaBulk := bulkPerPack.Mul(decimal.NewFromInt(int64(totalPackCount)))
	actualBulk := formulaBulk
	if strings.TrimSpace(req.ActualBulkUsedGrams) != "" {
		actualBulk, err = parseQty(req.ActualBulkUsedGrams, false)
		if err != nil || actualBulk.LessThan(formulaBulk) {
			Err(w, http.StatusBadRequest, "Pemakaian curah aktual tidak boleh kurang dari kebutuhan komposisi standar")
			return
		}
	}
	var bulkLotID, bulkProductID int64
	var bulkLotCode, batchCode, batchStatus string
	var bulkAvailableRaw, bulkReservedRaw string
	if err := tx.QueryRow(ctx, `
		SELECT bl.id,bl.lot_code,bl.available_qty_g::text,bl.reserved_qty_g::text,
		       bl.business_product_id,pb.batch_code,pb.status
		FROM bulk_inventory_lots bl
		JOIN production_batches pb ON pb.id=bl.batch_id
		  AND pb.business_id=bl.business_id AND pb.outlet_id=bl.outlet_id
		WHERE bl.batch_id=$1 AND bl.business_id=$2 AND bl.outlet_id=$3 AND bl.status='AVAILABLE'
		FOR UPDATE OF bl,pb
	`, req.BatchID, c.BusinessID, c.OutletID).Scan(&bulkLotID, &bulkLotCode, &bulkAvailableRaw,
		&bulkReservedRaw, &bulkProductID, &batchCode, &batchStatus); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak memiliki produk curah yang tersedia untuk dikemas")
		return
	}
	if bulkProductID != sourceProductID || (batchStatus != "AVAILABLE_FOR_PACKAGING" && batchStatus != "PARTIALLY_PACKAGED") {
		Err(w, http.StatusConflict, "Batch tidak cocok dengan konfigurasi atau belum tersedia untuk dikemas")
		return
	}
	bulkAvailable, _ := decimal.NewFromString(bulkAvailableRaw)
	bulkReserved, _ := decimal.NewFromString(bulkReservedRaw)
	freeBulk := bulkAvailable.Sub(bulkReserved)
	if freeBulk.LessThan(actualBulk) {
		Err(w, http.StatusConflict, fmt.Sprintf("Stok curah bebas hanya %s g, kebutuhan %s g", decimalString(freeBulk), decimalString(actualBulk)))
		return
	}

	var productID int64
	if err := tx.QueryRow(ctx, `
		SELECT ppo.product_id FROM packaging_profile_outlets ppo
		JOIN products p ON p.id=ppo.product_id AND p.outlet_id=ppo.outlet_id
		WHERE ppo.profile_id=$1 AND ppo.outlet_id=$2 AND ppo.business_id=$3
		  AND ppo.is_active=TRUE AND p.is_active=TRUE AND p.business_product_id=$4
		FOR UPDATE OF p
	`, req.ProfileID, c.OutletID, c.BusinessID, packagedProductID).Scan(&productID); err != nil {
		Err(w, http.StatusConflict, "SKU hasil konfigurasi tidak tersedia pada outlet ini")
		return
	}

	type profileLine struct {
		materialID int64
		component  string
		perPack    decimal.Decimal
		unit       string
	}
	lineRows, err := tx.Query(ctx, `
		SELECT pi.material_id,pi.component_type,pi.quantity_per_pack_base::text,pi.unit_code
		FROM packaging_profile_items pi
		JOIN raw_materials rm ON rm.id=pi.material_id AND rm.business_id=pi.business_id
		WHERE pi.profile_id=$1 AND pi.business_id=$2 ORDER BY pi.component_type,rm.name
	`, req.ProfileID, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Komposisi konfigurasi gagal dibaca")
		return
	}
	profileLines := []profileLine{}
	for lineRows.Next() {
		var row profileLine
		var qtyRaw string
		if err := lineRows.Scan(&row.materialID, &row.component, &qtyRaw, &row.unit); err != nil {
			lineRows.Close()
			Err(w, http.StatusInternalServerError, "Komposisi konfigurasi tidak dapat dibaca")
			return
		}
		row.perPack, _ = decimal.NewFromString(qtyRaw)
		profileLines = append(profileLines, row)
	}
	if err := lineRows.Err(); err != nil {
		lineRows.Close()
		Err(w, http.StatusInternalServerError, "Komposisi konfigurasi gagal dibaca")
		return
	}
	lineRows.Close()
	if len(profileLines) == 0 {
		Err(w, http.StatusConflict, "Konfigurasi kemasan belum memiliki BOM")
		return
	}

	materialOverrides := map[int64]packagingRecordMaterialInput{}
	for _, item := range req.Materials {
		if item.MaterialID <= 0 {
			Err(w, http.StatusBadRequest, "Penyesuaian bahan tidak valid")
			return
		}
		if _, exists := materialOverrides[item.MaterialID]; exists {
			Err(w, http.StatusBadRequest, "Bahan yang sama tidak boleh disesuaikan dua kali")
			return
		}
		materialOverrides[item.MaterialID] = item
	}
	seen := map[int64]bool{}
	for _, line := range profileLines {
		seen[line.materialID] = true
	}
	for id := range materialOverrides {
		if !seen[id] {
			Err(w, http.StatusBadRequest, "Penyesuaian mengacu pada bahan yang tidak termasuk BOM")
			return
		}
	}

	runCode := fmt.Sprintf("PACK-%d-%s", c.OutletID, time.Now().Format("20060102-150405.000000"))
	var runID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO packaging_runs
		 (business_id,outlet_id,run_code,bulk_lot_id,profile_id,product_id,status,target_pack_count,
		  planned_bulk_qty_g,issued_bulk_qty_g,actual_bulk_used_g,returned_bulk_qty_g,
		  good_pack_count,rejected_pack_count,notes,created_by,started_at,completed_at,
		  atomic_recorded,selling_price_snapshot,bulk_waste_qty_g)
		VALUES($1,$2,$3,$4,$5,$6,'QUALITY_HOLD',$7,$8,$9,$9,0,$10,$11,$12,$13,NOW(),NOW(),
		       TRUE,$14,$15) RETURNING id
	`, c.BusinessID, c.OutletID, runCode, bulkLotID, req.ProfileID, productID,
		totalPackCount, decimalString(formulaBulk), decimalString(actualBulk),
		req.GoodPackCount, req.RejectedPackCount, strings.TrimSpace(req.Notes), userID,
		req.SellingPrice, decimalString(actualBulk.Sub(formulaBulk))).Scan(&runID); err != nil {
		Err(w, http.StatusInternalServerError, "Pekerjaan pengemasan gagal dibuat")
		return
	}

	for _, line := range profileLines {
		consumed := line.perPack.Mul(decimal.NewFromInt(int64(totalPackCount)))
		waste := decimal.Zero
		if override, exists := materialOverrides[line.materialID]; exists {
			if strings.TrimSpace(override.ConsumedQuantity) != "" {
				consumed, err = parseQty(override.ConsumedQuantity, true)
				if err != nil || consumed.LessThan(line.perPack.Mul(decimal.NewFromInt(int64(req.GoodPackCount)))) {
					Err(w, http.StatusBadRequest, "Pemakaian aktual tidak boleh kurang dari kebutuhan kemasan layak")
					return
				}
			}
			if strings.TrimSpace(override.WasteQuantity) != "" {
				waste, err = parseQty(override.WasteQuantity, true)
				if err != nil {
					Err(w, http.StatusBadRequest, "Jumlah bahan terbuang tidak valid")
					return
				}
			}
		}
		issueQty := consumed.Add(waste)
		if !issueQty.IsPositive() {
			Err(w, http.StatusBadRequest, "Pemakaian bahan harus lebih besar dari nol")
			return
		}
		var runMaterialID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO packaging_run_materials
			 (business_id,outlet_id,packaging_run_id,material_id,planned_qty_base,issued_qty_base,unit_code)
			VALUES($1,$2,$3,$4,$5,0,$6) RETURNING id
		`, c.BusinessID, c.OutletID, runID, line.materialID, decimalString(issueQty), line.unit).Scan(&runMaterialID); err != nil {
			Err(w, http.StatusInternalServerError, "Kebutuhan BOM tidak dapat disiapkan")
			return
		}
		if err := manufacturingIssuePackagingToWIP(ctx, tx, c, runID, runMaterialID, line.materialID, issueQty, userID); err != nil {
			Err(w, http.StatusConflict, err.Error())
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE packaging_run_materials SET issued_qty_base=$1 WHERE id=$2`, decimalString(issueQty), runMaterialID); err != nil {
			Err(w, http.StatusInternalServerError, "Pemakaian stok bahan gagal dicatat")
			return
		}
		if err := reconcilePackagingWIP(ctx, tx, c, runID, line.materialID, runMaterialID, consumed, waste, userID); err != nil {
			Err(w, http.StatusConflict, err.Error())
			return
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE bulk_inventory_lots
		SET available_qty_g=available_qty_g-$1,
		    status=CASE WHEN available_qty_g-$1<=0 THEN 'DEPLETED' ELSE status END
		WHERE id=$2 AND business_id=$3 AND outlet_id=$4
		  AND available_qty_g-reserved_qty_g >= $1
	`, decimalString(actualBulk), bulkLotID, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Stok curah gagal diperbarui")
		return
	}
	for _, cost := range req.Costs {
		category := strings.ToUpper(strings.TrimSpace(cost.Category))
		switch category {
		case "LABOUR", "ENERGY", "LABEL_PRINT", "OTHER":
		default:
			Err(w, http.StatusBadRequest, "Jenis biaya pengemasan tidak valid")
			return
		}
		if cost.Amount < 0 || cost.Amount > 1000000000 {
			Err(w, http.StatusBadRequest, "Nominal biaya pengemasan tidak valid")
			return
		}
		if cost.Amount == 0 {
			continue
		}
		description := strings.TrimSpace(cost.Description)
		if description == "" {
			description = map[string]string{"LABOUR": "Tenaga kerja pengemasan", "ENERGY": "Energi pengemasan", "LABEL_PRINT": "Cetak label", "OTHER": "Biaya lain"}[category]
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO packaging_run_costs(business_id,outlet_id,packaging_run_id,category,description,amount,created_by)
			VALUES($1,$2,$3,$4,$5,$6,$7)
		`, c.BusinessID, c.OutletID, runID, category, description, cost.Amount, userID); err != nil {
			Err(w, http.StatusInternalServerError, "Biaya pengemasan gagal dicatat")
			return
		}
	}
	if err := insertPackagingRecordChecks(ctx, tx, c, runID, req.Checks, userID); err != nil {
		Err(w, http.StatusInternalServerError, "Pemeriksaan mutu gagal dicatat")
		return
	}

	var bulkCostPerGramRaw string
	if err := tx.QueryRow(ctx, `SELECT unit_cost_per_g::text FROM bulk_inventory_lots WHERE id=$1`, bulkLotID).Scan(&bulkCostPerGramRaw); err != nil {
		Err(w, http.StatusInternalServerError, "HPP curah tidak dapat dibaca")
		return
	}
	bulkCostPerGram, _ := decimal.NewFromString(bulkCostPerGramRaw)
	bulkCost := actualBulk.Mul(bulkCostPerGram).Round(0).IntPart()
	var ingredientsCost, packagingComponentCost int64
	if err := tx.QueryRow(ctx, `
		SELECT
		  COALESCE(ROUND(SUM(CASE WHEN ppi.component_type='PRODUCT_INGREDIENT'
		    THEN (a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot ELSE 0 END)),0)::bigint,
		  COALESCE(ROUND(SUM(CASE WHEN ppi.component_type='PACKAGING_COMPONENT'
		    THEN (a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot ELSE 0 END)),0)::bigint
		FROM packaging_run_material_allocations a
		JOIN packaging_run_materials prm ON prm.id=a.run_material_id
		LEFT JOIN packaging_profile_items ppi ON ppi.profile_id=$2
		  AND ppi.material_id=prm.material_id AND ppi.business_id=prm.business_id
		WHERE a.packaging_run_id=$1 AND a.business_id=$3 AND a.outlet_id=$4
	`, runID, req.ProfileID, c.BusinessID, c.OutletID).Scan(&ingredientsCost, &packagingComponentCost); err != nil {
		Err(w, http.StatusInternalServerError, "Biaya bahan pengemasan gagal dihitung")
		return
	}
	var conversionCost int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount),0)::bigint FROM packaging_run_costs
		WHERE packaging_run_id=$1 AND business_id=$2 AND outlet_id=$3
	`, runID, c.BusinessID, c.OutletID).Scan(&conversionCost); err != nil {
		Err(w, http.StatusInternalServerError, "Biaya proses pengemasan gagal dihitung")
		return
	}
	totalCost := bulkCost + ingredientsCost + packagingComponentCost + conversionCost
	unitCost := int64(decimal.NewFromInt(totalCost).Div(decimal.NewFromInt(int64(req.GoodPackCount))).Round(0).IntPart())
	grossProfit := req.SellingPrice - unitCost
	grossMargin := decimal.Zero
	if req.SellingPrice > 0 {
		grossMargin = decimal.NewFromInt(grossProfit).Mul(decimal.NewFromInt(100)).Div(decimal.NewFromInt(req.SellingPrice))
	}
	finalStatus := "QUALITY_HOLD"
	if allPass {
		finalStatus = "COMPLETED_PENDING_QC"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE packaging_runs SET status=$1,total_packaging_cost=$2,total_cost=$3,unit_cost=$4,
		  gross_profit_per_pack_snapshot=$5,gross_margin_percentage_snapshot=$6,updated_at=NOW()
		WHERE id=$7 AND business_id=$8 AND outlet_id=$9
	`, finalStatus, ingredientsCost+packagingComponentCost+conversionCost, totalCost, unitCost,
		grossProfit, decimalString(grossMargin), runID, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Ringkasan HPP gagal disimpan")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products SET price=$1,updated_at=NOW()
		WHERE id=$2 AND outlet_id=$3 AND is_active=TRUE
	`, req.SellingPrice, productID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Harga jual SKU gagal diperbarui")
		return
	}
	var remainingRaw, reservedRaw string
	if err := tx.QueryRow(ctx, `
		SELECT available_qty_g::text,reserved_qty_g::text
		FROM bulk_inventory_lots WHERE id=$1 AND business_id=$2 AND outlet_id=$3
	`, bulkLotID, c.BusinessID, c.OutletID).Scan(&remainingRaw, &reservedRaw); err != nil {
		Err(w, http.StatusInternalServerError, "Sisa stok curah gagal dibaca")
		return
	}
	remaining, _ := decimal.NewFromString(remainingRaw)
	reservedRemaining, _ := decimal.NewFromString(reservedRaw)
	batchStatusAfter := "PARTIALLY_PACKAGED"
	if !remaining.IsPositive() && !reservedRemaining.IsPositive() {
		batchStatusAfter = "PACKAGED"
	}

	if _, err := tx.Exec(ctx, `
		UPDATE production_batches SET status=$1,updated_at=NOW()
		WHERE id=$2 AND business_id=$3 AND outlet_id=$4
	`, batchStatusAfter, req.BatchID, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Status batch setelah pengemasan gagal diperbarui")
		return
	}
	var releaseInfo map[string]interface{}
	if allPass {
		releaseInfo, err = finalizeAtomicPackagingRun(ctx, tx, c, runID, userID)
		if err != nil {
			Err(w, http.StatusConflict, err.Error())
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Hasil pengemasan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_RECORD", "packaging_run", runID,
		fmt.Sprintf("%s · batch %s · %d kemasan layak", runCode, batchCode, req.GoodPackCount))
	status := "QUALITY_HOLD"
	if allPass {
		status = "RELEASED"
	}
	Created(w, map[string]interface{}{
		"id": runID, "run_code": runCode, "status": status,
		"batch_id": req.BatchID, "batch_code": batchCode, "bulk_lot_id": bulkLotID, "bulk_lot_code": bulkLotCode,
		"good_pack_count": req.GoodPackCount, "rejected_pack_count": req.RejectedPackCount,
		"total_pack_count": totalPackCount, "formula_bulk_grams": decimalString(formulaBulk),
		"actual_bulk_grams": decimalString(actualBulk), "bulk_waste_grams": decimalString(actualBulk.Sub(formulaBulk)),
		"remaining_bulk_grams": decimalString(remaining), "bulk_cost": bulkCost,
		"ingredient_cost": ingredientsCost, "packaging_component_cost": packagingComponentCost,
		"conversion_cost": conversionCost, "total_cost": totalCost, "unit_cost": unitCost,
		"selling_price_snapshot": req.SellingPrice, "gross_profit_per_pack": grossProfit,
		"gross_margin_percentage": decimalString(grossMargin), "production_batch_status": batchStatusAfter,
		"release": releaseInfo,
	})
}

func ManufacturingRecheckAtomicPackaging(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID pengemasan tidak valid")
		return
	}
	var req struct {
		Checks []packagingRecordCheckInput `json:"checks"`
	}
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Pemeriksaan ulang tidak valid")
		return
	}
	allPass, err := validatePackagingRecordChecks(req.Checks)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat menyimpan pemeriksaan ulang")
		return
	}
	defer tx.Rollback(ctx)
	var status string
	var atomicRecorded bool
	if err := tx.QueryRow(ctx, `
		SELECT status,atomic_recorded FROM packaging_runs
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&status, &atomicRecorded); err != nil {
		Err(w, http.StatusNotFound, "Pekerjaan pengemasan tidak ditemukan")
		return
	}
	if !atomicRecorded || (status != "QUALITY_HOLD" && status != "COMPLETED_PENDING_QC") {
		Err(w, http.StatusConflict, "Pemeriksaan ulang hanya tersedia untuk hasil pengemasan yang ditahan")
		return
	}
	if err := insertPackagingRecordChecks(ctx, tx, c, id, req.Checks, manufacturingUserID(r)); err != nil {
		Err(w, http.StatusInternalServerError, "Pemeriksaan ulang gagal disimpan")
		return
	}
	finalStatus := "QUALITY_HOLD"
	var releaseInfo map[string]interface{}
	if allPass {
		releaseInfo, err = finalizeAtomicPackagingRun(ctx, tx, c, id, manufacturingUserID(r))
		if err != nil {
			Err(w, http.StatusConflict, err.Error())
			return
		}
		finalStatus = "RELEASED"
	} else if _, err := tx.Exec(ctx, `
		UPDATE packaging_runs SET status='QUALITY_HOLD',updated_at=NOW()
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3
	`, id, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Status tahan mutu gagal diperbarui")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pemeriksaan ulang gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_RECHECK", "packaging_run", id, finalStatus)
	OK(w, map[string]interface{}{"status": finalStatus, "release": releaseInfo})
}
