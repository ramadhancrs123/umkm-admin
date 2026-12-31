package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/neuralforgeio/internal/db"
	"github.com/neuralforgeio/internal/middleware"
)

type manufacturingContext struct {
	BusinessID int64
	OutletID   int64
	RawLocID   int64
	ProdLocID  int64
	WIPLocID   int64
	BulkLocID  int64
	PackLocID  int64
	HoldLocID  int64
}

func manufacturingScope(w http.ResponseWriter, r *http.Request) (*manufacturingContext, bool) {
	outletID, ok := resolveScopeOutlet(w, r)
	if !ok {
		return nil, false
	}
	var c manufacturingContext
	c.OutletID = outletID
	err := db.Pool.QueryRow(r.Context(), `
		SELECT business_id FROM outlets WHERE id=$1 AND is_active=TRUE
	`, outletID).Scan(&c.BusinessID)
	if err != nil {
		Err(w, http.StatusNotFound, "Outlet tidak ditemukan atau tidak aktif")
		return nil, false
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT id, location_type FROM inventory_locations
		WHERE outlet_id=$1 AND business_id=$2 AND is_active=TRUE
	`, outletID, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat lokasi persediaan")
		return nil, false
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var typ string
		if err := rows.Scan(&id, &typ); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca lokasi persediaan")
			return nil, false
		}
		switch typ {
		case "RAW_MATERIAL":
			c.RawLocID = id
		case "PRODUCTION":
			c.ProdLocID = id
		case "WIP":
			c.WIPLocID = id
		case "BULK_FINISHED":
			c.BulkLocID = id
		case "PACKAGED_FINISHED":
			c.PackLocID = id
		case "QUARANTINE":
			c.HoldLocID = id
		}
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca lokasi persediaan")
		return nil, false
	}
	if c.RawLocID == 0 || c.WIPLocID == 0 || c.BulkLocID == 0 || c.PackLocID == 0 {
		Err(w, http.StatusConflict, "Konfigurasi lokasi persediaan outlet belum lengkap")
		return nil, false
	}
	return &c, true
}

func parseQty(raw string, allowZero bool) (decimal.Decimal, error) {
	value, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		return decimal.Zero, fmt.Errorf("angka tidak valid")
	}
	if value.IsNegative() || (!allowZero && value.IsZero()) {
		return decimal.Zero, fmt.Errorf("jumlah harus lebih besar dari nol")
	}
	if value.GreaterThan(decimal.NewFromInt(1_000_000_000_000)) {
		return decimal.Zero, fmt.Errorf("jumlah melebihi batas sistem")
	}
	if value.Exponent() < -6 {
		return decimal.Zero, fmt.Errorf("maksimal 6 angka desimal")
	}
	return value, nil
}

func decimalString(value decimal.Decimal) string {
	return value.Round(6).StringFixed(6)
}

// scaleRecipeQuantity scales a recipe ingredient from the locked recipe basis
// to a requested production basis. All quantities must already be normalized
// to the same material dimension/base unit.
func scaleRecipeQuantity(recipeQuantity, targetBasis, recipeBasis decimal.Decimal) (decimal.Decimal, error) {
	if !recipeQuantity.IsPositive() || !targetBasis.IsPositive() || !recipeBasis.IsPositive() {
		return decimal.Zero, fmt.Errorf("basis dan kuantitas resep harus lebih besar dari nol")
	}
	return recipeQuantity.Mul(targetBasis).Div(recipeBasis), nil
}

type unitInfo struct {
	Dimension string
	BaseUnit  string
	Factor    decimal.Decimal
}

type manufacturingQuerier interface {
	QueryRow(context.Context, string, ...interface{}) pgx.Row
}

func resolveMaterialUnit(ctx context.Context, q manufacturingQuerier, businessID, materialID int64, unitCode string) (unitInfo, error) {
	var out unitInfo
	var quantityInBase string
	err := q.QueryRow(ctx, `
		SELECT quantity_in_base::text
		FROM material_unit_conversions
		WHERE business_id=$1 AND material_id=$2 AND unit_code=$3 AND is_active=TRUE
	`, businessID, materialID, unitCode).Scan(&quantityInBase)
	if err == nil {
		var baseDimension, baseUnit string
		if err := q.QueryRow(ctx, `
			SELECT unit_dimension, base_unit_code FROM raw_materials
			WHERE id=$1 AND business_id=$2 AND is_active=TRUE
		`, materialID, businessID).Scan(&baseDimension, &baseUnit); err != nil {
			return out, fmt.Errorf("bahan tidak ditemukan")
		}
		factor, parseErr := decimal.NewFromString(quantityInBase)
		if parseErr != nil || !factor.IsPositive() {
			return out, fmt.Errorf("konversi bahan tidak valid")
		}
		return unitInfo{Dimension: baseDimension, BaseUnit: baseUnit, Factor: factor}, nil
	}
	if err != pgx.ErrNoRows {
		return out, err
	}
	err = q.QueryRow(ctx, `
		SELECT u.dimension, u.base_unit_code, u.factor_to_base::text,
		       rm.unit_dimension, rm.base_unit_code
		FROM measurement_units u
		JOIN raw_materials rm ON rm.id=$2 AND rm.business_id=$1 AND rm.is_active=TRUE
		WHERE u.code=$3 AND u.is_active=TRUE
	`, businessID, materialID, unitCode).Scan(
		&out.Dimension, &out.BaseUnit, new(string), new(string), new(string))
	// Read into concrete strings so NUMERIC never travels through float64.
	var factor, materialDimension, materialBase string
	err = q.QueryRow(ctx, `
		SELECT u.dimension, u.base_unit_code, u.factor_to_base::text,
		       rm.unit_dimension, rm.base_unit_code
		FROM measurement_units u
		JOIN raw_materials rm ON rm.id=$2 AND rm.business_id=$1 AND rm.is_active=TRUE
		WHERE u.code=$3 AND u.is_active=TRUE
	`, businessID, materialID, unitCode).Scan(
		&out.Dimension, &out.BaseUnit, &factor, &materialDimension, &materialBase)
	if err != nil {
		return out, err
	}
	if out.Dimension != materialDimension || out.BaseUnit != materialBase {
		return out, fmt.Errorf("satuan %s tidak cocok dengan dimensi bahan", unitCode)
	}
	out.Factor, err = decimal.NewFromString(factor)
	if err != nil || !out.Factor.IsPositive() {
		return out, fmt.Errorf("faktor satuan tidak valid")
	}
	return out, nil
}

func manufacturingUserID(r *http.Request) int64 {
	if user := middleware.User(r); user != nil {
		return user.UserID
	}
	return 0
}

func manufacturingAudit(r *http.Request, action, entity string, entityID int64, detail string) {
	if user := middleware.User(r); user != nil {
		LogAudit(r, user.UserID, action, entity, entityID, detail)
	}
}

func manufacturingDefaultLocation(ctx context.Context, tx pgx.Tx, c *manufacturingContext, typ string) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `
		SELECT id FROM inventory_locations
		WHERE outlet_id=$1 AND business_id=$2 AND location_type=$3 AND is_active=TRUE
		ORDER BY is_default DESC,id LIMIT 1
	`, c.OutletID, c.BusinessID, typ).Scan(&id)
	return id, err
}

func manufacturingAddMovement(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	materialID, locationID, toLocationID, lotID int64, movementType string,
	qty, unitCost decimal.Decimal, totalCost int64, sourceType string, sourceID int64,
	note string, idempotencyKey string, userID int64) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO material_stock_movements
		 (outlet_id,business_id,material_id,location_id,to_location_id,lot_id,movement_type,
		  quantity,unit_cost,total_cost,source_type,source_id,note,idempotency_key,user_id)
		VALUES ($1,$2,$3,NULLIF($4,0),NULLIF($5,0),NULLIF($6,0),$7,$8,$9,$10,$11,NULLIF($12,0),$13,NULLIF($14,''),$15)
	`, c.OutletID, c.BusinessID, materialID, locationID, toLocationID, lotID, movementType,
		decimalString(qty), decimalString(unitCost), totalCost, sourceType, sourceID, note, idempotencyKey, userID)
	return err
}

func ManufacturingListUnits(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Pool.Query(r.Context(), `
		SELECT code,name,dimension,base_unit_code,factor_to_base::text
		FROM measurement_units WHERE is_active=TRUE
		ORDER BY dimension, factor_to_base, code
	`)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat daftar satuan")
		return
	}
	defer rows.Close()
	type unitRow struct {
		Code      string `json:"code"`
		Name      string `json:"name"`
		Dimension string `json:"dimension"`
		BaseUnit  string `json:"base_unit_code"`
		Factor    string `json:"factor_to_base"`
	}
	items := []unitRow{}
	for rows.Next() {
		var item unitRow
		if err := rows.Scan(&item.Code, &item.Name, &item.Dimension, &item.BaseUnit, &item.Factor); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca daftar satuan")
			return
		}
		items = append(items, item)
	}
	OK(w, items)
}

type manufacturingMaterialCategoryInput struct {
	Name string `json:"name"`
}

func ManufacturingListMaterialCategories(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	_, err := db.Pool.Exec(r.Context(), `
		INSERT INTO material_categories(business_id,name)
		VALUES ($1,'Bahan utama'),($1,'Bahan tambahan'),($1,'Bumbu & penunjang'),($1,'Bahan kemasan')
		ON CONFLICT DO NOTHING
	`, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyiapkan kategori bahan")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT mc.id,mc.name,COUNT(rm.id) FILTER (WHERE rm.is_active=TRUE)::int
		FROM material_categories mc
		LEFT JOIN raw_materials rm ON rm.category_id=mc.id AND rm.business_id=mc.business_id
		WHERE mc.business_id=$1
		GROUP BY mc.id,mc.name
		ORDER BY lower(mc.name),mc.id
	`, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat kategori bahan")
		return
	}
	defer rows.Close()
	type categoryRow struct {
		ID            int64  `json:"id"`
		Name          string `json:"name"`
		MaterialCount int    `json:"material_count"`
	}
	items := []categoryRow{}
	for rows.Next() {
		var item categoryRow
		if err := rows.Scan(&item.ID, &item.Name, &item.MaterialCount); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca kategori bahan")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca kategori bahan")
		return
	}
	OK(w, items)
}

func ManufacturingCreateMaterialCategory(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingMaterialCategoryInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data kategori tidak valid")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len([]rune(req.Name)) > 80 {
		Err(w, http.StatusBadRequest, "Nama kategori wajib diisi (maksimal 80 karakter)")
		return
	}
	var id int64
	err := db.Pool.QueryRow(r.Context(), `
		INSERT INTO material_categories(business_id,name) VALUES($1,$2)
		ON CONFLICT DO NOTHING RETURNING id
	`, c.BusinessID, req.Name).Scan(&id)
	if err != nil {
		if err != pgx.ErrNoRows {
			Err(w, http.StatusInternalServerError, "Kategori bahan gagal disimpan")
			return
		}
		if err := db.Pool.QueryRow(r.Context(), `
			SELECT id FROM material_categories
			WHERE business_id=$1 AND lower(btrim(name))=lower(btrim($2))
		`, c.BusinessID, req.Name).Scan(&id); err != nil {
			Err(w, http.StatusInternalServerError, "Kategori bahan gagal dibaca")
			return
		}
		OK(w, map[string]interface{}{"id": id, "name": req.Name, "already_exists": true})
		return
	}
	manufacturingAudit(r, "MANUFACTURING_MATERIAL_CATEGORY_CREATE", "material_category", id, req.Name)
	Created(w, map[string]interface{}{"id": id, "name": req.Name, "already_exists": false})
}

type manufacturingMaterialInput struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	CategoryID    int64  `json:"category_id"`
	Category      string `json:"category"`
	Dimension     string `json:"dimension"`
	BaseUnit      string `json:"base_unit_code"`
	MinStock      string `json:"min_stock"`
	IsPackaging   bool   `json:"is_packaging_material"`
	Brand         string `json:"brand"`
	Specification string `json:"specification"`
}

func ManufacturingListMaterials(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT rm.id,rm.code,rm.name,COALESCE(mc.name,rm.category),COALESCE(rm.category_id,0),rm.unit_dimension,rm.base_unit_code,
		       rm.is_packaging_material,rm.brand,rm.specification,
		       COALESCE(b.on_hand_qty,0)::text,COALESCE(b.reserved_qty,0)::text,
		       COALESCE(b.on_hand_qty-b.reserved_qty,0)::text,
		       COALESCE(b.average_unit_cost,0)::text,COALESCE(rm.min_stock_qty,0)::text,
		       COALESCE(lp.unit_cost,0)::text,lp.received_at,COALESCE(lp.supplier_name,'')
		FROM raw_materials rm
		LEFT JOIN material_categories mc ON mc.id=rm.category_id AND mc.business_id=rm.business_id
		LEFT JOIN material_stock_balances b
		  ON b.material_id=rm.id AND b.outlet_id=$2 AND b.location_id=$3
		LEFT JOIN LATERAL (
		  SELECT ml.unit_cost,m.created_at AS received_at,ml.supplier_name
		  FROM material_stock_movements m
		  JOIN material_lots ml ON ml.id=m.lot_id AND ml.business_id=m.business_id
		  WHERE m.business_id=rm.business_id AND m.outlet_id=$2 AND m.material_id=rm.id
		    AND m.movement_type='RECEIVE' AND m.lot_id IS NOT NULL
		  ORDER BY m.created_at DESC,m.id DESC LIMIT 1
		) lp ON TRUE
		WHERE rm.business_id=$1 AND rm.is_active=TRUE
		ORDER BY rm.is_packaging_material,rm.name
	`, c.BusinessID, c.OutletID, c.RawLocID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat bahan dan stok outlet")
		return
	}
	defer rows.Close()
	type row struct {
		ID             int64      `json:"id"`
		Code           string     `json:"code"`
		Name           string     `json:"name"`
		Category       string     `json:"category"`
		CategoryID     int64      `json:"category_id"`
		Dimension      string     `json:"dimension"`
		BaseUnit       string     `json:"base_unit_code"`
		IsPackaging    bool       `json:"is_packaging_material"`
		Brand          string     `json:"brand"`
		Specification  string     `json:"specification"`
		OnHand         string     `json:"on_hand"`
		Reserved       string     `json:"reserved"`
		Available      string     `json:"available"`
		AverageCost    string     `json:"average_unit_cost"`
		MinStock       string     `json:"min_stock"`
		LatestCost     string     `json:"latest_purchase_unit_cost"`
		LatestAt       *time.Time `json:"latest_purchase_at"`
		LatestSupplier string     `json:"latest_supplier_name"`
	}
	items := []row{}
	for rows.Next() {
		var item row
		if err := rows.Scan(&item.ID, &item.Code, &item.Name, &item.Category, &item.CategoryID, &item.Dimension, &item.BaseUnit,
			&item.IsPackaging, &item.Brand, &item.Specification, &item.OnHand, &item.Reserved,
			&item.Available, &item.AverageCost, &item.MinStock, &item.LatestCost, &item.LatestAt, &item.LatestSupplier); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca data bahan")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca data bahan")
		return
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

// ManufacturingListMaterialPriceHistory reads actual RECEIVE ledger entries.
// It intentionally uses the existing purchase ledger instead of a second price master.
func ManufacturingListMaterialPriceHistory(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	materialID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || materialID <= 0 {
		Err(w, http.StatusBadRequest, "ID bahan tidak valid")
		return
	}
	var exists bool
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT EXISTS(SELECT 1 FROM raw_materials WHERE id=$1 AND business_id=$2)
	`, materialID, c.BusinessID).Scan(&exists); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa bahan")
		return
	}
	if !exists {
		Err(w, http.StatusNotFound, "Bahan tidak ditemukan")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT m.id,COALESCE(ml.lot_code,''),m.quantity::text,rm.base_unit_code,
		       COALESCE(m.unit_cost,0)::text,COALESCE(m.total_cost,0),
		       COALESCE(NULLIF(ml.supplier_name,''),m.supplier_name,''),m.created_at
		FROM material_stock_movements m
		JOIN raw_materials rm ON rm.id=m.material_id AND rm.business_id=m.business_id
		LEFT JOIN material_lots ml ON ml.id=m.lot_id AND ml.business_id=m.business_id
		WHERE m.business_id=$1 AND m.outlet_id=$2 AND m.material_id=$3
		  AND m.movement_type='RECEIVE'
		ORDER BY m.created_at DESC,m.id DESC
		LIMIT 100
	`, c.BusinessID, c.OutletID, materialID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat riwayat harga bahan")
		return
	}
	defer rows.Close()
	type receipt struct {
		ID              int64     `json:"id"`
		LotCode         string    `json:"lot_code"`
		QuantityBase    string    `json:"quantity_base"`
		BaseUnitCode    string    `json:"base_unit_code"`
		UnitCostPerBase string    `json:"unit_cost_per_base"`
		TotalCost       int64     `json:"total_cost"`
		SupplierName    string    `json:"supplier_name"`
		ReceivedAt      time.Time `json:"received_at"`
	}
	items := make([]receipt, 0)
	for rows.Next() {
		var item receipt
		if err := rows.Scan(&item.ID, &item.LotCode, &item.QuantityBase, &item.BaseUnitCode,
			&item.UnitCostPerBase, &item.TotalCost, &item.SupplierName, &item.ReceivedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca riwayat harga bahan")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca riwayat harga bahan")
		return
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

func ManufacturingCreateMaterial(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingMaterialInput
	if err := Decode(r, &req); err != nil {
		Err(w, http.StatusBadRequest, "Data bahan tidak valid")
		return
	}
	req.Code = strings.TrimSpace(req.Code)
	req.Name = strings.TrimSpace(req.Name)
	req.Category = strings.TrimSpace(req.Category)
	req.Dimension = strings.ToUpper(strings.TrimSpace(req.Dimension))
	req.BaseUnit = strings.TrimSpace(req.BaseUnit)
	req.Brand = strings.TrimSpace(req.Brand)
	req.Specification = strings.TrimSpace(req.Specification)
	if req.Code == "" || len(req.Code) > 50 || req.Name == "" || len(req.Name) > 150 {
		Err(w, http.StatusBadRequest, "Kode dan nama bahan wajib diisi")
		return
	}
	var unitDimension, baseUnit string
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT dimension,base_unit_code FROM measurement_units
		WHERE code=$1 AND is_active=TRUE AND code=base_unit_code
	`, req.BaseUnit).Scan(&unitDimension, &baseUnit); err != nil || unitDimension != req.Dimension {
		Err(w, http.StatusBadRequest, "Satuan dasar tidak cocok dengan dimensi bahan")
		return
	}
	minStock, err := parseQty(req.MinStock, true)
	if req.MinStock == "" {
		minStock = decimal.Zero
		err = nil
	}
	if err != nil {
		Err(w, http.StatusBadRequest, "Batas stok minimum tidak valid")
		return
	}
	categoryName := req.Category
	categoryID := req.CategoryID
	if categoryID > 0 {
		if err := db.Pool.QueryRow(r.Context(), `
			SELECT name FROM material_categories WHERE id=$1 AND business_id=$2
		`, categoryID, c.BusinessID).Scan(&categoryName); err != nil {
			Err(w, http.StatusBadRequest, "Kategori bahan tidak ditemukan di bisnis ini")
			return
		}
	} else {
		if categoryName == "" {
			categoryName = "Bahan utama"
		}
		if err := db.Pool.QueryRow(r.Context(), `
			INSERT INTO material_categories(business_id,name) VALUES($1,$2)
			ON CONFLICT DO NOTHING RETURNING id
		`, c.BusinessID, categoryName).Scan(&categoryID); err != nil {
			if err := db.Pool.QueryRow(r.Context(), `
				SELECT id,name FROM material_categories
				WHERE business_id=$1 AND lower(btrim(name))=lower(btrim($2))
			`, c.BusinessID, categoryName).Scan(&categoryID, &categoryName); err != nil {
				Err(w, http.StatusInternalServerError, "Kategori bahan gagal disiapkan")
				return
			}
		}
	}
	var itemID int64
	err = db.Pool.QueryRow(r.Context(), `
		INSERT INTO raw_materials
		 (business_id,outlet_id,code,name,category,category_id,unit,unit_dimension,base_unit_code,is_packaging_material,
		  brand,specification,min_stock_qty,created_by)
		VALUES ($1,NULL,$2,$3,$4,$5,$6,$7,$6,$8,$9,$10,$11,$12)
		RETURNING id
	`, c.BusinessID, req.Code, req.Name, categoryName, categoryID, baseUnit, unitDimension, req.IsPackaging,
		req.Brand, req.Specification, decimalString(minStock), manufacturingUserID(r)).Scan(&itemID)
	if err != nil {
		Err(w, http.StatusConflict, "Bahan gagal dibuat. Periksa kode bahan dalam bisnis.")
		return
	}
	_, err = db.Pool.Exec(r.Context(), `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, c.BusinessID, c.OutletID, c.RawLocID, itemID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Bahan dibuat, tetapi saldo outlet gagal disiapkan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_MATERIAL_CREATE", "raw_material", itemID, req.Code+" "+req.Name)
	Created(w, map[string]interface{}{"id": itemID, "code": req.Code, "name": req.Name, "base_unit_code": baseUnit, "dimension": unitDimension})
}

type manufacturingConversionInput struct {
	UnitCode       string `json:"unit_code"`
	QuantityInBase string `json:"quantity_in_base"`
	Label          string `json:"label"`
}

func ManufacturingCreateMaterialConversion(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	materialID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || materialID <= 0 {
		Err(w, http.StatusBadRequest, "ID bahan tidak valid")
		return
	}
	var req manufacturingConversionInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Konversi tidak valid")
		return
	}
	req.UnitCode = strings.TrimSpace(req.UnitCode)
	req.Label = strings.TrimSpace(req.Label)
	factor, err := parseQty(req.QuantityInBase, false)
	if err != nil || req.UnitCode == "" {
		Err(w, http.StatusBadRequest, "Satuan dan faktor konversi wajib diisi")
		return
	}
	var materialDimension, unitDimension string
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT rm.unit_dimension, mu.dimension
		FROM raw_materials rm
		CROSS JOIN measurement_units mu
		WHERE rm.id=$1 AND rm.business_id=$2 AND rm.is_active=TRUE
		  AND mu.code=$3 AND mu.is_active=TRUE
	`, materialID, c.BusinessID, req.UnitCode).Scan(&materialDimension, &unitDimension); err != nil {
		Err(w, http.StatusBadRequest, "Bahan atau satuan tidak tersedia pada katalog aktif")
		return
	}
	if !strings.EqualFold(materialDimension, unitDimension) {
		Err(w, http.StatusBadRequest, "Dimensi satuan harus sama dengan dimensi bahan; konversi massa, volume, dan jumlah tidak boleh dicampur")
		return
	}
	_, err = db.Pool.Exec(r.Context(), `
		INSERT INTO material_unit_conversions(business_id,material_id,unit_code,quantity_in_base,conversion_label)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT(material_id,unit_code) DO UPDATE SET
		  quantity_in_base=EXCLUDED.quantity_in_base,conversion_label=EXCLUDED.conversion_label,
		  is_active=TRUE,created_at=NOW()
	`, c.BusinessID, materialID, req.UnitCode, decimalString(factor), req.Label)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan konversi satuan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_MATERIAL_CONVERSION", "raw_material", materialID, req.UnitCode+" = "+decimalString(factor))
	OK(w, map[string]bool{"saved": true})
}

type manufacturingReceiveInput struct {
	Quantity         string `json:"quantity"`
	UnitCode         string `json:"unit_code"`
	TotalCost        int64  `json:"total_cost"`
	SupplierName     string `json:"supplier_name"`
	SupplierLotCode  string `json:"supplier_lot_code"`
	LotCode          string `json:"lot_code"`
	ExpiresAt        string `json:"expires_at"`
	PaymentAccountID int64  `json:"payment_account_id"`
	PaidAmount       int64  `json:"paid_amount"`
	Note             string `json:"note"`
}

func ManufacturingReceiveMaterial(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	materialID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || materialID <= 0 {
		Err(w, http.StatusBadRequest, "ID bahan tidak valid")
		return
	}
	var req manufacturingReceiveInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data penerimaan bahan tidak valid")
		return
	}
	qty, err := parseQty(req.Quantity, false)
	if err != nil || req.TotalCost <= 0 || req.PaidAmount < 0 {
		Err(w, http.StatusBadRequest, "Jumlah dan total harga pembelian wajib lebih dari nol")
		return
	}
	req.UnitCode = strings.TrimSpace(req.UnitCode)
	if req.UnitCode == "" {
		Err(w, http.StatusBadRequest, "Satuan pembelian wajib dipilih")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai penerimaan")
		return
	}
	defer tx.Rollback(ctx)
	var dim, baseUnit string
	if err := tx.QueryRow(ctx, `
		SELECT unit_dimension,base_unit_code FROM raw_materials
		WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR UPDATE
	`, materialID, c.BusinessID).Scan(&dim, &baseUnit); err != nil {
		Err(w, http.StatusNotFound, "Bahan tidak ditemukan")
		return
	}
	unit, err := resolveMaterialUnit(ctx, tx, c.BusinessID, materialID, req.UnitCode)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	if unit.Dimension != dim || unit.BaseUnit != baseUnit {
		Err(w, http.StatusBadRequest, "Satuan pembelian tidak cocok dengan satuan dasar bahan")
		return
	}
	baseQty := qty.Mul(unit.Factor)
	roundedBaseQty := baseQty.Round(6)
	if baseQty.IsZero() || !baseQty.Equal(roundedBaseQty) {
		Err(w, http.StatusBadRequest, "Konversi menghasilkan jumlah di luar presisi")
		return
	}
	baseQty = roundedBaseQty
	if req.TotalCost > 0 && !baseQty.IsPositive() {
		Err(w, http.StatusBadRequest, "Jumlah pembelian tidak valid")
		return
	}
	unitCost := decimal.Zero
	if req.TotalCost > 0 {
		unitCost = decimal.NewFromInt(req.TotalCost).Div(baseQty)
	}
	if req.PaidAmount > req.TotalCost && req.TotalCost > 0 {
		Err(w, http.StatusBadRequest, "Pembayaran tidak boleh melebihi nilai penerimaan")
		return
	}
	if req.PaidAmount > 0 && req.PaymentAccountID <= 0 {
		Err(w, http.StatusBadRequest, "Pilih akun pembayaran untuk transaksi yang dibayar")
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, c.BusinessID, c.OutletID, c.RawLocID, materialID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyiapkan saldo bahan")
		return
	}
	var oldQtyRaw, oldCostRaw string
	if err := tx.QueryRow(ctx, `
		SELECT on_hand_qty::text,average_unit_cost::text FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=$2 AND material_id=$3 FOR UPDATE
	`, c.OutletID, c.RawLocID, materialID).Scan(&oldQtyRaw, &oldCostRaw); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca saldo bahan")
		return
	}
	oldQty, _ := decimal.NewFromString(oldQtyRaw)
	oldCost, _ := decimal.NewFromString(oldCostRaw)
	newQty := oldQty.Add(baseQty)
	newCost := oldCost
	if req.TotalCost > 0 {
		newCost = oldQty.Mul(oldCost).Add(decimal.NewFromInt(req.TotalCost)).Div(newQty)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=$1,average_unit_cost=$2,updated_at=NOW()
		WHERE outlet_id=$3 AND location_id=$4 AND material_id=$5
	`, decimalString(newQty), decimalString(newCost), c.OutletID, c.RawLocID, materialID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memperbarui saldo bahan")
		return
	}
	lotCode := strings.TrimSpace(req.LotCode)
	if lotCode == "" {
		lotCode = fmt.Sprintf("LOT-%d-%s", materialID, time.Now().Format("20060102-150405.000000"))
	}
	var expires interface{}
	if strings.TrimSpace(req.ExpiresAt) != "" {
		d, parseErr := time.Parse("2006-01-02", strings.TrimSpace(req.ExpiresAt))
		if parseErr != nil {
			Err(w, http.StatusBadRequest, "Tanggal kedaluwarsa tidak valid")
			return
		}
		expires = d
	}
	var lotID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO material_lots
		 (business_id,outlet_id,material_id,location_id,lot_code,supplier_name,supplier_lot_code,
		  received_qty,on_hand_qty,unit_cost,expires_at,note,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$10,$11,$12) RETURNING id
	`, c.BusinessID, c.OutletID, materialID, c.RawLocID, lotCode, strings.TrimSpace(req.SupplierName),
		strings.TrimSpace(req.SupplierLotCode), decimalString(baseQty), decimalString(unitCost), expires,
		strings.TrimSpace(req.Note), manufacturingUserID(r)).Scan(&lotID); err != nil {
		Err(w, http.StatusConflict, "Kode lot sudah dipakai atau data lot tidak valid")
		return
	}
	if err := manufacturingAddMovement(ctx, tx, c, materialID, c.RawLocID, 0, lotID, "RECEIVE", baseQty, unitCost, req.TotalCost,
		"PURCHASE", 0, strings.TrimSpace(req.Note), "", manufacturingUserID(r)); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mencatat pergerakan bahan")
		return
	}
	if req.PaidAmount > 0 {
		var accountBusiness int64
		if err := tx.QueryRow(ctx, `
			SELECT business_id FROM business_financial_accounts WHERE id=$1 AND outlet_id=$2 AND is_active=TRUE FOR UPDATE
		`, req.PaymentAccountID, c.OutletID).Scan(&accountBusiness); err != nil || accountBusiness != c.BusinessID {
			Err(w, http.StatusBadRequest, "Akun pembayaran tidak ditemukan di outlet")
			return
		}
		if _, err := tx.Exec(ctx, `
			UPDATE business_financial_accounts SET current_balance=current_balance-$1 WHERE id=$2
		`, req.PaidAmount, req.PaymentAccountID); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal memperbarui saldo akun")
			return
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO business_financial_movements
			 (business_id,outlet_id,account_id,direction,movement_type,amount,source_type,source_id,reference,note,user_id)
			VALUES($1,$2,$3,'OUT','MATERIAL_PURCHASE',$4,'MATERIAL_LOT',$5,$6,$7,$8)
		`, c.BusinessID, c.OutletID, req.PaymentAccountID, req.PaidAmount, lotID, lotCode, strings.TrimSpace(req.Note), manufacturingUserID(r)); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal mencatat pembayaran bahan")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Penerimaan bahan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_MATERIAL_RECEIVE", "material_lot", lotID, fmt.Sprintf("%s %s => %s %s", qty.String(), req.UnitCode, baseQty.String(), baseUnit))
	manufacturingCreatedWithCostPolicy(w, r, c, map[string]interface{}{"lot_id": lotID, "lot_code": lotCode, "received_quantity": qty.String(), "received_unit": req.UnitCode,
		"base_quantity": decimalString(baseQty), "base_unit": baseUnit, "stock_before": decimalString(oldQty), "stock_after": decimalString(newQty),
		"average_unit_cost": decimalString(newCost), "receipt_cost": req.TotalCost})
}

// -----------------------------------------------------------------------------
// Manufacturing v2: business products, normalized recipes, batch planning,
// WIP issue/return and release to bulk inventory. All quantities remain decimal.
// -----------------------------------------------------------------------------

type manufacturingBusinessProductInput struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	CategoryID int64  `json:"category_id"`
	Category   string `json:"category"`
	Kind       string `json:"product_kind"`
	Unit       string `json:"unit"`
}

type manufacturingBusinessProductCategoryInput struct {
	Name string `json:"name"`
}

func ManufacturingListBusinessProductCategories(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	if _, err := db.Pool.Exec(r.Context(), `
		INSERT INTO business_product_categories(business_id,name)
		SELECT DISTINCT business_id,COALESCE(NULLIF(btrim(category),''),'Produk')
		FROM business_products WHERE business_id=$1 ON CONFLICT DO NOTHING
	`, c.BusinessID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyiapkan kategori produk")
		return
	}
	if _, err := db.Pool.Exec(r.Context(), `
		INSERT INTO business_product_categories(business_id,name)
		SELECT $1,'Produk curah'
		WHERE NOT EXISTS (SELECT 1 FROM business_product_categories WHERE business_id=$1)
		ON CONFLICT DO NOTHING
	`, c.BusinessID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyiapkan kategori produk")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT bc.id,bc.name,COUNT(bp.id) FILTER (WHERE bp.is_active=TRUE)::int
		FROM business_product_categories bc
		LEFT JOIN business_products bp ON bp.business_id=bc.business_id
		 AND lower(btrim(bp.category))=lower(btrim(bc.name))
		WHERE bc.business_id=$1 GROUP BY bc.id,bc.name ORDER BY lower(bc.name),bc.id
	`, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat kategori produk")
		return
	}
	defer rows.Close()
	type categoryRow struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		ProductCount int    `json:"product_count"`
	}
	items := []categoryRow{}
	for rows.Next() {
		var item categoryRow
		if err := rows.Scan(&item.ID, &item.Name, &item.ProductCount); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca kategori produk")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca kategori produk")
		return
	}
	OK(w, items)
}

func ManufacturingCreateBusinessProductCategory(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingBusinessProductCategoryInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data kategori tidak valid")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len([]rune(req.Name)) > 80 {
		Err(w, http.StatusBadRequest, "Nama kategori wajib diisi (maksimal 80 karakter)")
		return
	}
	var id int64
	err := db.Pool.QueryRow(r.Context(), `
		INSERT INTO business_product_categories(business_id,name) VALUES($1,$2)
		ON CONFLICT DO NOTHING RETURNING id
	`, c.BusinessID, req.Name).Scan(&id)
	if err != nil {
		if err != pgx.ErrNoRows {
			Err(w, http.StatusInternalServerError, "Kategori produk gagal disimpan")
			return
		}
		if err := db.Pool.QueryRow(r.Context(), `
			SELECT id FROM business_product_categories
			WHERE business_id=$1 AND lower(btrim(name))=lower(btrim($2))
		`, c.BusinessID, req.Name).Scan(&id); err != nil {
			Err(w, http.StatusInternalServerError, "Kategori produk gagal dibaca")
			return
		}
		OK(w, map[string]interface{}{"id": id, "name": req.Name, "already_exists": true})
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PRODUCT_CATEGORY_CREATE", "business_product_category", id, req.Name)
	Created(w, map[string]interface{}{"id": id, "name": req.Name, "already_exists": false})
}

func ManufacturingListBusinessProducts(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT id,code,name,category,product_kind,unit,is_active
		FROM business_products WHERE business_id=$1
		ORDER BY is_active DESC,product_kind,name
	`, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat katalog produk bisnis")
		return
	}
	defer rows.Close()
	type item struct {
		ID       int64  `json:"id"`
		Code     string `json:"code"`
		Name     string `json:"name"`
		Category string `json:"category"`
		Kind     string `json:"product_kind"`
		Unit     string `json:"unit"`
		Active   bool   `json:"is_active"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.ID, &x.Code, &x.Name, &x.Category, &x.Kind, &x.Unit, &x.Active); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca katalog produk")
			return
		}
		items = append(items, x)
	}
	OK(w, items)
}

func ManufacturingCreateBusinessProduct(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingBusinessProductInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data produk bisnis tidak valid")
		return
	}
	req.Code = strings.TrimSpace(req.Code)
	req.Name = strings.TrimSpace(req.Name)
	req.Category = strings.TrimSpace(req.Category)
	req.Kind = strings.ToUpper(strings.TrimSpace(req.Kind))
	req.Unit = strings.TrimSpace(req.Unit)
	if req.Code == "" || req.Name == "" || len(req.Code) > 50 || len(req.Name) > 150 ||
		(req.Kind != "BULK" && req.Kind != "PACKAGED") {
		Err(w, http.StatusBadRequest, "Kode, nama, dan jenis produk wajib diisi")
		return
	}
	if req.CategoryID > 0 {
		if err := db.Pool.QueryRow(r.Context(), `SELECT name FROM business_product_categories WHERE id=$1 AND business_id=$2`, req.CategoryID, c.BusinessID).Scan(&req.Category); err != nil {
			Err(w, http.StatusBadRequest, "Kategori produk tidak ditemukan dalam bisnis ini")
			return
		}
	} else {
		if req.Category == "" {
			req.Category = "Produk"
		}
		if _, err := db.Pool.Exec(r.Context(), `INSERT INTO business_product_categories(business_id,name) VALUES($1,$2) ON CONFLICT DO NOTHING`, c.BusinessID, req.Category); err != nil {
			Err(w, http.StatusInternalServerError, "Kategori produk gagal disiapkan")
			return
		}
	}
	if req.Unit == "" {
		if req.Kind == "BULK" {
			req.Unit = "g"
		} else {
			req.Unit = "pcs"
		}
	}
	var id int64
	err := db.Pool.QueryRow(r.Context(), `
		INSERT INTO business_products(business_id,code,name,category,product_kind,unit,created_by)
		VALUES($1,$2,$3,COALESCE(NULLIF($4,''),'Produk'),$5,$6,$7)
		RETURNING id
	`, c.BusinessID, req.Code, req.Name, req.Category, req.Kind, req.Unit, manufacturingUserID(r)).Scan(&id)
	if err != nil {
		Err(w, http.StatusConflict, "Produk bisnis gagal dibuat. Periksa kode produk.")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PRODUCT_CREATE", "business_product", id, req.Code+" "+req.Name)
	Created(w, map[string]interface{}{"id": id, "code": req.Code, "name": req.Name, "product_kind": req.Kind, "unit": req.Unit})
}

type manufacturingRecipeItemInput struct {
	MaterialID int64  `json:"material_id"`
	Quantity   string `json:"quantity"`
	UnitCode   string `json:"unit_code"`
	StageCode  string `json:"stage_code"`
	Note       string `json:"note"`
}

type manufacturingRecipeInput struct {
	BusinessProductID              int64                          `json:"business_product_id"`
	Name                           string                         `json:"name"`
	BasisMaterialID                int64                          `json:"basis_material_id"`
	BasisQuantity                  string                         `json:"basis_quantity"`
	BasisUnitCode                  string                         `json:"basis_unit_code"`
	BasisWeightBasis               string                         `json:"basis_weight_basis"`
	StarchAdditionStage            string                         `json:"starch_addition_stage"`
	SourceReference                string                         `json:"source_reference"`
	ExperimentID                   *int64                         `json:"experiment_id"`
	Instructions                   string                         `json:"instructions"`
	ExpectedCookedSoybeanMinGPerKg string                         `json:"expected_cooked_soybean_min_g_per_kg"`
	ExpectedCookedSoybeanMaxGPerKg string                         `json:"expected_cooked_soybean_max_g_per_kg"`
	ExpectedBulkOutputMinGPerKg    string                         `json:"expected_bulk_output_min_g_per_kg"`
	ExpectedBulkOutputMaxGPerKg    string                         `json:"expected_bulk_output_max_g_per_kg"`
	ExpectedYieldNotes             string                         `json:"expected_yield_notes"`
	Items                          []manufacturingRecipeItemInput `json:"items"`
}

func ManufacturingCreateRecipe(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingRecipeInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data resep tidak valid")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.BasisUnitCode = strings.TrimSpace(req.BasisUnitCode)
	req.BasisWeightBasis = strings.ToUpper(strings.TrimSpace(req.BasisWeightBasis))
	req.StarchAdditionStage = strings.ToUpper(strings.TrimSpace(req.StarchAdditionStage))
	if req.StarchAdditionStage == "" {
		req.StarchAdditionStage = "NOT_APPLICABLE"
	}
	if req.BusinessProductID <= 0 || req.BasisMaterialID <= 0 || req.Name == "" || len(req.Items) == 0 || len(req.Items) > 100 {
		Err(w, http.StatusBadRequest, "Produk curah, basis bahan, nama resep, dan komposisi wajib diisi")
		return
	}
	switch req.BasisWeightBasis {
	case "DRY_SOYBEAN_INPUT", "COOKED_DRAINED_SOYBEAN", "AFTER_FERMENTATION_MIX", "CUSTOM":
	default:
		Err(w, http.StatusBadRequest, "Basis berat resep tidak valid")
		return
	}
	switch req.StarchAdditionStage {
	case "BEFORE_FERMENTATION", "AFTER_FERMENTATION", "COATING_AFTER_TEMPEH", "NOT_APPLICABLE":
	default:
		Err(w, http.StatusBadRequest, "Tahap penambahan pati tidak valid")
		return
	}
	basisQty, err := parseQty(req.BasisQuantity, false)
	if err != nil || req.BasisUnitCode == "" {
		Err(w, http.StatusBadRequest, "Jumlah dan satuan basis resep tidak valid")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai penyimpanan resep")
		return
	}
	defer tx.Rollback(ctx)
	var productKind string
	if err := tx.QueryRow(ctx, `
		SELECT product_kind FROM business_products WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
	`, req.BusinessProductID, c.BusinessID).Scan(&productKind); err != nil || productKind != "BULK" {
		Err(w, http.StatusBadRequest, "Resep produksi harus menghasilkan produk curah dalam bisnis ini")
		return
	}
	var basisMaterialName string
	if err := tx.QueryRow(ctx, `
		SELECT name FROM raw_materials WHERE id=$1 AND business_id=$2 AND is_active=TRUE
	`, req.BasisMaterialID, c.BusinessID).Scan(&basisMaterialName); err != nil {
		Err(w, http.StatusBadRequest, "Bahan acuan resep tidak ditemukan atau nonaktif")
		return
	}
	if strings.Contains(strings.ToLower(basisMaterialName), "kedelai") && req.BasisWeightBasis != "DRY_SOYBEAN_INPUT" {
		Err(w, http.StatusBadRequest, "Untuk resep keripik tempe sagu, basis kedelai harus kedelai kering bersih setelah sortasi dan sebelum perendaman")
		return
	}
	basisUnit, err := resolveMaterialUnit(ctx, tx, c.BusinessID, req.BasisMaterialID, req.BasisUnitCode)
	if err != nil {
		Err(w, http.StatusBadRequest, "Satuan bahan acuan resep tidak dapat dikonversi")
		return
	}
	if basisUnit.Dimension != "MASS" && req.BasisWeightBasis != "CUSTOM" {
		Err(w, http.StatusBadRequest, "Basis volume atau jumlah harus menggunakan acuan khusus")
		return
	}
	basisQtyBase := basisQty.Mul(basisUnit.Factor)
	var yieldCookedMin, yieldCookedMax, yieldBulkMin, yieldBulkMax decimal.Decimal
	yieldValues := []string{req.ExpectedCookedSoybeanMinGPerKg, req.ExpectedCookedSoybeanMaxGPerKg,
		req.ExpectedBulkOutputMinGPerKg, req.ExpectedBulkOutputMaxGPerKg}
	yieldValuesProvided := 0
	for _, raw := range yieldValues {
		if strings.TrimSpace(raw) != "" {
			yieldValuesProvided++
		}
	}
	if yieldValuesProvided != 0 && yieldValuesProvided != len(yieldValues) {
		Err(w, http.StatusBadRequest, "Lengkapi seluruh rentang estimasi kedelai matang dan hasil curah, atau kosongkan semuanya")
		return
	}
	if yieldValuesProvided == len(yieldValues) {
		yieldCookedMin, err = parseQty(req.ExpectedCookedSoybeanMinGPerKg, false)
		if err == nil {
			yieldCookedMax, err = parseQty(req.ExpectedCookedSoybeanMaxGPerKg, false)
		}
		if err == nil {
			yieldBulkMin, err = parseQty(req.ExpectedBulkOutputMinGPerKg, false)
		}
		if err == nil {
			yieldBulkMax, err = parseQty(req.ExpectedBulkOutputMaxGPerKg, false)
		}
		if err != nil || yieldCookedMax.LessThan(yieldCookedMin) || yieldBulkMax.LessThan(yieldBulkMin) || req.BasisWeightBasis != "DRY_SOYBEAN_INPUT" {
			Err(w, http.StatusBadRequest, "Rentang estimasi hasil harus valid dan hanya dapat digunakan untuk basis kedelai kering")
			return
		}
	}
	type normalizedItem struct {
		MaterialID int64
		InputQty   decimal.Decimal
		InputUnit  string
		BaseQty    decimal.Decimal
		BaseUnit   string
		Dimension  string
		Stage      string
		Note       string
	}
	items := make([]normalizedItem, 0, len(req.Items))
	seen := map[int64]bool{}
	hasBasis := false
	hasStarchIngredient := false
	for _, input := range req.Items {
		if input.MaterialID <= 0 || seen[input.MaterialID] || strings.TrimSpace(input.UnitCode) == "" {
			Err(w, http.StatusBadRequest, "Bahan resep tidak valid atau berulang")
			return
		}
		seen[input.MaterialID] = true
		qty, err := parseQty(input.Quantity, false)
		if err != nil {
			Err(w, http.StatusBadRequest, "Jumlah salah satu bahan resep tidak valid")
			return
		}
		unit, err := resolveMaterialUnit(ctx, tx, c.BusinessID, input.MaterialID, strings.TrimSpace(input.UnitCode))
		if err != nil {
			Err(w, http.StatusBadRequest, err.Error())
			return
		}
		var dimension, baseUnit, materialName string
		if err := tx.QueryRow(ctx, `
			SELECT unit_dimension,base_unit_code,name FROM raw_materials
			WHERE id=$1 AND business_id=$2 AND is_active=TRUE
		`, input.MaterialID, c.BusinessID).Scan(&dimension, &baseUnit, &materialName); err != nil {
			Err(w, http.StatusBadRequest, "Ada bahan resep yang tidak aktif atau tidak ditemukan")
			return
		}
		if dimension != unit.Dimension || baseUnit != unit.BaseUnit {
			Err(w, http.StatusBadRequest, "Satuan bahan resep tidak cocok dengan master bahan")
			return
		}
		stage := strings.ToUpper(strings.TrimSpace(input.StageCode))
		if stage == "" {
			stage = "PREPARATION"
		}
		lowerMaterialName := strings.ToLower(materialName)
		isStarchIngredient := strings.Contains(lowerMaterialName, "tapioka") || strings.Contains(lowerMaterialName, "sagu") || strings.Contains(lowerMaterialName, "pati")
		if isStarchIngredient {
			hasStarchIngredient = true
			switch req.StarchAdditionStage {
			case "BEFORE_FERMENTATION":
				stage = "BEFORE_FERMENTATION"
			case "AFTER_FERMENTATION", "COATING_AFTER_TEMPEH":
				stage = "AFTER_FERMENTATION"
			default:
				Err(w, http.StatusBadRequest, "Pilih tahap penambahan pati agar urutan resep tidak ambigu")
				return
			}
		}
		switch stage {
		case "PREPARATION", "BEFORE_FERMENTATION", "AFTER_FERMENTATION", "DRYING", "SLICING", "FRYING", "SEASONING", "PACKAGING":
		default:
			Err(w, http.StatusBadRequest, "Tahap penggunaan bahan tidak valid")
			return
		}
		if input.MaterialID == req.BasisMaterialID {
			hasBasis = true
		}
		items = append(items, normalizedItem{input.MaterialID, qty, strings.TrimSpace(input.UnitCode),
			qty.Mul(unit.Factor), baseUnit, dimension, stage, strings.TrimSpace(input.Note)})
	}
	if !hasBasis {
		Err(w, http.StatusBadRequest, "Bahan basis harus dicantumkan sebagai salah satu komposisi resep")
		return
	}
	if hasStarchIngredient && req.StarchAdditionStage == "NOT_APPLICABLE" {
		Err(w, http.StatusBadRequest, "Resep mengandung tapioka/sagu/pati; tahap penambahannya wajib ditentukan")
		return
	}
	var experiment interface{}
	if req.ExperimentID != nil && *req.ExperimentID > 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM production_experiments WHERE id=$1 AND business_id=$2)
		`, *req.ExperimentID, c.BusinessID).Scan(&exists); err != nil || !exists {
			Err(w, http.StatusBadRequest, "Eksperimen tidak ditemukan dalam bisnis ini")
			return
		}
		experiment = *req.ExperimentID
	}
	var version int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version),0)+1 FROM production_recipes
		WHERE business_id=$1 AND business_product_id=$2
	`, c.BusinessID, req.BusinessProductID).Scan(&version); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan versi resep")
		return
	}
	var recipeID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO production_recipes
		 (outlet_id,business_id,product_id,business_product_id,name,version,basis_output_qty,
		  instructions,experiment_id,basis_material_id,basis_quantity,basis_unit_code,basis_quantity_base,
		  basis_weight_basis,starch_addition_stage,source_reference,recipe_status,is_active,created_by)
		VALUES($1,$2,NULL,$3,$4,$5,1,$6,$7,$8,$9,$10,$11,$12,$13,$14,'DRAFT',FALSE,$15)
		RETURNING id
	`, c.OutletID, c.BusinessID, req.BusinessProductID, req.Name, version, strings.TrimSpace(req.Instructions),
		experiment, req.BasisMaterialID, decimalString(basisQty), req.BasisUnitCode, decimalString(basisQtyBase),
		req.BasisWeightBasis, req.StarchAdditionStage, strings.TrimSpace(req.SourceReference), manufacturingUserID(r)).Scan(&recipeID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan versi resep")
		return
	}
	for _, item := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_recipe_items
			 (outlet_id,business_id,recipe_id,material_id,quantity,unit,note,input_quantity,input_unit_code,quantity_base,stage_code,unit_dimension)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		`, c.OutletID, c.BusinessID, recipeID, item.MaterialID, decimalString(item.BaseQty), item.BaseUnit, item.Note,
			decimalString(item.InputQty), item.InputUnit, decimalString(item.BaseQty), item.Stage, item.Dimension); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan komposisi resep")
			return
		}
	}
	if yieldValuesProvided == len(yieldValues) {
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_recipe_yield_profiles
			 (business_id,recipe_id,expected_cooked_soybean_yield_min_ratio,expected_cooked_soybean_yield_max_ratio,
			  expected_bulk_output_yield_min_ratio,expected_bulk_output_yield_max_ratio,source_type,source_notes,created_by)
			VALUES($1,$2,$3,$4,$5,$6,'OWNER_HYPOTHESIS',$7,$8)
		`, c.BusinessID, recipeID, decimalString(yieldCookedMin.Div(decimal.NewFromInt(1000))),
			decimalString(yieldCookedMax.Div(decimal.NewFromInt(1000))), decimalString(yieldBulkMin.Div(decimal.NewFromInt(1000))),
			decimalString(yieldBulkMax.Div(decimal.NewFromInt(1000))), strings.TrimSpace(req.ExpectedYieldNotes), manufacturingUserID(r)); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan estimasi hasil versi resep")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Penyimpanan resep gagal")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_RECIPE_CREATE", "production_recipe", recipeID, req.Name+" v"+strconv.Itoa(version))
	Created(w, map[string]interface{}{"id": recipeID, "version": version, "status": "DRAFT", "basis_quantity": decimalString(basisQty),
		"basis_unit_code": req.BasisUnitCode, "basis_quantity_base": decimalString(basisQtyBase), "base_unit_code": basisUnit.BaseUnit})
}

type manufacturingRecipeCalculateInput struct {
	RecipeID       int64  `json:"recipe_id"`
	TargetQuantity string `json:"target_quantity"`
	TargetUnitCode string `json:"target_unit_code"`
}

type manufacturingRequirement struct {
	MaterialID    int64  `json:"material_id"`
	Name          string `json:"name"`
	Dimension     string `json:"dimension"`
	BaseUnit      string `json:"base_unit_code"`
	Required      string `json:"required_quantity"`
	OnHand        string `json:"on_hand"`
	Reserved      string `json:"reserved"`
	Available     string `json:"available"`
	Shortage      string `json:"shortage"`
	AverageCost   string `json:"average_unit_cost"`
	EstimatedCost int64  `json:"estimated_cost"`
	PriceMissing  bool   `json:"price_missing"`
	Stage         string `json:"stage_code"`
}

func calculateManufacturingRecipe(ctx context.Context, c *manufacturingContext, recipeID int64, targetQty decimal.Decimal, targetUnit string, allowArchived bool) (map[string]interface{}, error) {
	var basisMaterial int64
	var basisQtyRaw, basisUnit string
	var recipeName string
	var recipeVersion int
	var status string
	if err := db.Pool.QueryRow(ctx, `
		SELECT basis_material_id,basis_quantity_base::text,basis_unit_code,name,version,recipe_status
		FROM production_recipes
		WHERE id=$1 AND business_id=$2
	`, recipeID, c.BusinessID).Scan(&basisMaterial, &basisQtyRaw, &basisUnit, &recipeName, &recipeVersion, &status); err != nil {
		return nil, fmt.Errorf("versi resep tidak ditemukan")
	}
	if status != "APPROVED" && !(allowArchived && status == "ARCHIVED") {
		return nil, fmt.Errorf("resep belum pernah disetujui untuk perencanaan batch")
	}
	basisQtyBase, err := decimal.NewFromString(basisQtyRaw)
	if err != nil || !basisQtyBase.IsPositive() {
		return nil, fmt.Errorf("basis resep tidak valid")
	}
	targetUnitInfo, err := resolveMaterialUnit(ctx, db.Pool, c.BusinessID, basisMaterial, targetUnit)
	if err != nil {
		return nil, err
	}
	var basisMaterialDim, basisMaterialBase string
	if err := db.Pool.QueryRow(ctx, `
		SELECT unit_dimension,base_unit_code FROM raw_materials WHERE id=$1 AND business_id=$2
	`, basisMaterial, c.BusinessID).Scan(&basisMaterialDim, &basisMaterialBase); err != nil {
		return nil, fmt.Errorf("bahan basis resep tidak ditemukan")
	}
	if targetUnitInfo.Dimension != basisMaterialDim || targetUnitInfo.BaseUnit != basisMaterialBase {
		return nil, fmt.Errorf("satuan target tidak cocok dengan basis resep")
	}
	targetBase := targetQty.Mul(targetUnitInfo.Factor)
	scale := targetBase.Div(basisQtyBase)
	rows, err := db.Pool.Query(ctx, `
		SELECT ri.material_id,rm.name,rm.unit_dimension,rm.base_unit_code,
		       ri.quantity_base::text,COALESCE(ri.stage_code,'PREPARATION'),
		       COALESCE(b.on_hand_qty,0)::text,COALESCE(b.reserved_qty,0)::text,
		       COALESCE(b.average_unit_cost,0)::text
		FROM production_recipe_items ri
		JOIN raw_materials rm ON rm.id=ri.material_id AND rm.business_id=$2
		LEFT JOIN material_stock_balances b ON b.material_id=rm.id AND b.outlet_id=$3 AND b.location_id=$4
		WHERE ri.recipe_id=$1 AND ri.business_id=$2
		ORDER BY rm.name
	`, recipeID, c.BusinessID, c.OutletID, c.RawLocID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []manufacturingRequirement{}
	totalCost := int64(0)
	complete := true
	costsComplete := true
	for rows.Next() {
		var id int64
		var name, dimension, baseUnit, qtyRaw, stage, onHandRaw, reservedRaw, costRaw string
		if err := rows.Scan(&id, &name, &dimension, &baseUnit, &qtyRaw, &stage, &onHandRaw, &reservedRaw, &costRaw); err != nil {
			return nil, err
		}
		recipeQty, e := decimal.NewFromString(qtyRaw)
		if e != nil {
			return nil, e
		}
		onHand, e := decimal.NewFromString(onHandRaw)
		if e != nil {
			return nil, e
		}
		reserved, e := decimal.NewFromString(reservedRaw)
		if e != nil {
			return nil, e
		}
		cost, e := decimal.NewFromString(costRaw)
		if e != nil {
			return nil, e
		}
		required, scaleErr := scaleRecipeQuantity(recipeQty, targetBase, basisQtyBase)
		if scaleErr != nil {
			return nil, scaleErr
		}
		available := onHand.Sub(reserved)
		shortage := decimal.Zero
		if required.GreaterThan(available) {
			shortage = required.Sub(available)
			complete = false
		}
		priceMissing := !cost.IsPositive()
		if priceMissing {
			costsComplete = false
		}
		lineCost := required.Mul(cost).Round(0).IntPart()
		totalCost += lineCost
		items = append(items, manufacturingRequirement{
			MaterialID: id, Name: name, Dimension: dimension, BaseUnit: baseUnit,
			Required: decimalString(required), OnHand: decimalString(onHand), Reserved: decimalString(reserved),
			Available: decimalString(available), Shortage: decimalString(shortage), AverageCost: decimalString(cost),
			EstimatedCost: lineCost, PriceMissing: priceMissing, Stage: stage,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("resep belum memiliki komposisi bahan")
	}
	return map[string]interface{}{
		"recipe_id": recipeID, "recipe_name": recipeName, "recipe_version": recipeVersion,
		"basis_quantity": decimalString(basisQtyBase), "basis_unit_code": basisMaterialBase,
		"target_quantity": decimalString(targetQty), "target_unit_code": targetUnit,
		"target_quantity_base": decimalString(targetBase), "scale_factor": decimalString(scale),
		"materials": items, "estimated_material_cost": totalCost, "stock_sufficient": complete,
		"costs_complete": costsComplete, "cost_reference_at": time.Now(),
	}, nil
}

func ManufacturingCalculateRecipe(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingRecipeCalculateInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data simulasi resep tidak valid")
		return
	}
	target, err := parseQty(req.TargetQuantity, false)
	if err != nil || req.RecipeID <= 0 || strings.TrimSpace(req.TargetUnitCode) == "" {
		Err(w, http.StatusBadRequest, "Resep, jumlah target, dan satuan target wajib dipilih")
		return
	}
	result, err := calculateManufacturingRecipe(r.Context(), c, req.RecipeID, target, strings.TrimSpace(req.TargetUnitCode), false)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	manufacturingOKWithCostPolicy(w, r, c, result)
}

func ManufacturingListRecipes(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT r.id,r.business_product_id,bp.code,bp.name,r.name,r.version,r.basis_material_id,
		       rm.name,r.basis_quantity::text,r.basis_unit_code,r.basis_quantity_base::text,
		       r.basis_weight_basis,r.starch_addition_stage,r.source_reference,r.recipe_status,r.is_active,
		       r.instructions,COALESCE(e.code,''),r.created_at,
		       COALESCE(costs.estimated_material_cost,0)::bigint,costs.unpriced_material_count,NOW()
		FROM production_recipes r
		JOIN business_products bp ON bp.id=r.business_product_id AND bp.business_id=r.business_id
		JOIN raw_materials rm ON rm.id=r.basis_material_id AND rm.business_id=r.business_id
		LEFT JOIN production_experiments e ON e.id=r.experiment_id
		LEFT JOIN LATERAL (
		  SELECT COALESCE(SUM(ROUND(ri.quantity_base*COALESCE(b.average_unit_cost,0))),0)::bigint AS estimated_material_cost,
		         COUNT(*) FILTER (WHERE COALESCE(b.average_unit_cost,0)<=0)::int AS unpriced_material_count
		  FROM production_recipe_items ri
		  LEFT JOIN material_stock_balances b
		    ON b.material_id=ri.material_id AND b.outlet_id=$2 AND b.location_id=$3
		  WHERE ri.recipe_id=r.id AND ri.business_id=r.business_id
		) costs ON TRUE
		WHERE r.business_id=$1
		ORDER BY bp.name,r.version DESC
	`, c.BusinessID, c.OutletID, c.RawLocID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat katalog resep")
		return
	}
	defer rows.Close()
	type item struct {
		ID                    int64     `json:"id"`
		BusinessProductID     int64     `json:"business_product_id"`
		ProductCode           string    `json:"product_code"`
		ProductName           string    `json:"product_name"`
		Name                  string    `json:"name"`
		Version               int       `json:"version"`
		BasisMaterialID       int64     `json:"basis_material_id"`
		BasisMaterialName     string    `json:"basis_material_name"`
		BasisQuantity         string    `json:"basis_quantity"`
		BasisUnitCode         string    `json:"basis_unit_code"`
		BasisQuantityBase     string    `json:"basis_quantity_base"`
		BasisWeightBasis      string    `json:"basis_weight_basis"`
		StarchAdditionStage   string    `json:"starch_addition_stage"`
		SourceReference       string    `json:"source_reference"`
		Status                string    `json:"status"`
		IsActive              bool      `json:"is_active"`
		Instructions          string    `json:"instructions"`
		ExperimentCode        string    `json:"experiment_code"`
		CreatedAt             time.Time `json:"created_at"`
		EstimatedMaterialCost int64     `json:"estimated_material_cost"`
		UnpricedMaterialCount int       `json:"unpriced_material_count"`
		CostReferenceAt       time.Time `json:"cost_reference_at"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.ID, &x.BusinessProductID, &x.ProductCode, &x.ProductName, &x.Name, &x.Version,
			&x.BasisMaterialID, &x.BasisMaterialName, &x.BasisQuantity, &x.BasisUnitCode, &x.BasisQuantityBase,
			&x.BasisWeightBasis, &x.StarchAdditionStage, &x.SourceReference, &x.Status, &x.IsActive,
			&x.Instructions, &x.ExperimentCode, &x.CreatedAt, &x.EstimatedMaterialCost,
			&x.UnpricedMaterialCount, &x.CostReferenceAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca resep")
			return
		}
		items = append(items, x)
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

func ManufacturingGetRecipe(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID resep tidak valid")
		return
	}

	type businessProfile struct {
		Name    string `json:"name"`
		Address string `json:"address"`
		Phone   string `json:"phone"`
	}
	type recipeDetailItem struct {
		MaterialID       int64  `json:"material_id"`
		MaterialName     string `json:"material_name"`
		MaterialCategory string `json:"material_category"`
		Quantity         string `json:"quantity"`
		UnitCode         string `json:"unit_code"`
		BaseQuantity     string `json:"base_quantity"`
		BaseUnitCode     string `json:"base_unit_code"`
		StageCode        string `json:"stage_code"`
		Note             string `json:"note"`
	}
	type recipeDetail struct {
		ID                int64              `json:"id"`
		BusinessProductID int64              `json:"business_product_id"`
		ProductCode       string             `json:"product_code"`
		ProductName       string             `json:"product_name"`
		ProductCategory   string             `json:"product_category"`
		Name              string             `json:"name"`
		Version           int                `json:"version"`
		BasisMaterialID   int64              `json:"basis_material_id"`
		BasisMaterialName string             `json:"basis_material_name"`
		BasisQuantity     string             `json:"basis_quantity"`
		BasisUnitCode     string             `json:"basis_unit_code"`
		BasisQuantityBase string             `json:"basis_quantity_base"`
		BasisWeightBasis  string             `json:"basis_weight_basis"`
		SourceReference   string             `json:"source_reference"`
		Status            string             `json:"status"`
		IsActive          bool               `json:"is_active"`
		Instructions      string             `json:"instructions"`
		ExperimentCode    string             `json:"experiment_code"`
		CreatedAt         time.Time          `json:"created_at"`
		Business          businessProfile    `json:"business"`
		Items             []recipeDetailItem `json:"items"`
	}
	var item recipeDetail
	err = db.Pool.QueryRow(r.Context(), `
		SELECT r.id,r.business_product_id,bp.code,bp.name,bp.category,r.name,r.version,
		       r.basis_material_id,rm.name,r.basis_quantity::text,r.basis_unit_code,
		       r.basis_quantity_base::text,r.basis_weight_basis,r.source_reference,
		       r.recipe_status,r.is_active,r.instructions,COALESCE(e.code,''),r.created_at,
		       COALESCE(NULLIF(o.name,''),b.name),COALESCE(o.address,''),COALESCE(o.phone,'')
		FROM production_recipes r
		JOIN business_products bp ON bp.id=r.business_product_id AND bp.business_id=r.business_id
		JOIN raw_materials rm ON rm.id=r.basis_material_id AND rm.business_id=r.business_id
		JOIN businesses b ON b.id=r.business_id
		JOIN outlets o ON o.id=$3 AND o.business_id=r.business_id
		LEFT JOIN production_experiments e ON e.id=r.experiment_id AND e.business_id=r.business_id
		WHERE r.id=$1 AND r.business_id=$2
	`, id, c.BusinessID, c.OutletID).Scan(
		&item.ID, &item.BusinessProductID, &item.ProductCode, &item.ProductName, &item.ProductCategory,
		&item.Name, &item.Version, &item.BasisMaterialID, &item.BasisMaterialName,
		&item.BasisQuantity, &item.BasisUnitCode, &item.BasisQuantityBase, &item.BasisWeightBasis,
		&item.SourceReference, &item.Status, &item.IsActive, &item.Instructions, &item.ExperimentCode,
		&item.CreatedAt, &item.Business.Name, &item.Business.Address, &item.Business.Phone)
	if err != nil {
		if err == pgx.ErrNoRows {
			Err(w, http.StatusNotFound, "Resep tidak ditemukan")
			return
		}
		Err(w, http.StatusInternalServerError, "Gagal memuat detail resep")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT ri.material_id,rm.name,rm.category,COALESCE(ri.input_quantity,ri.quantity)::text,COALESCE(NULLIF(ri.input_unit_code,''),ri.unit),
		       ri.quantity_base::text,rm.base_unit_code,COALESCE(ri.stage_code,'PREPARATION'),
		       COALESCE(ri.note,'')
		FROM production_recipe_items ri
		JOIN raw_materials rm ON rm.id=ri.material_id AND rm.business_id=ri.business_id
		WHERE ri.recipe_id=$1 AND ri.business_id=$2 ORDER BY ri.id
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat komposisi resep")
		return
	}
	defer rows.Close()
	item.Items = []recipeDetailItem{}
	for rows.Next() {
		var ingredient recipeDetailItem
		if err := rows.Scan(&ingredient.MaterialID, &ingredient.MaterialName, &ingredient.MaterialCategory,
			&ingredient.Quantity, &ingredient.UnitCode, &ingredient.BaseQuantity,
			&ingredient.BaseUnitCode, &ingredient.StageCode, &ingredient.Note); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca komposisi resep")
			return
		}
		item.Items = append(item.Items, ingredient)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca komposisi resep")
		return
	}
	OK(w, item)
}

func ManufacturingApproveRecipe(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID resep tidak valid")
		return
	}
	tx, err := db.Pool.Begin(r.Context())
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai persetujuan resep")
		return
	}
	defer tx.Rollback(r.Context())
	var productID int64
	var status string
	if err := tx.QueryRow(r.Context(), `
		SELECT business_product_id,recipe_status FROM production_recipes
		WHERE id=$1 AND business_id=$2 FOR UPDATE
	`, id, c.BusinessID).Scan(&productID, &status); err != nil {
		Err(w, http.StatusNotFound, "Resep tidak ditemukan")
		return
	}
	if status == "APPROVED" {
		Err(w, http.StatusConflict, "Resep sudah disetujui")
		return
	}
	var count int
	if err := tx.QueryRow(r.Context(), `
		SELECT COUNT(*) FROM production_recipe_items WHERE recipe_id=$1 AND business_id=$2
	`, id, c.BusinessID).Scan(&count); err != nil || count == 0 {
		Err(w, http.StatusConflict, "Resep belum memiliki komposisi bahan")
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE production_recipes SET recipe_status='ARCHIVED',is_active=FALSE
		WHERE business_id=$1 AND business_product_id=$2 AND recipe_status='APPROVED'
	`, c.BusinessID, productID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mengarsipkan versi aktif sebelumnya")
		return
	}
	if _, err := tx.Exec(r.Context(), `
		UPDATE production_recipes SET recipe_status='APPROVED',is_active=TRUE,approved_by=$1,approved_at=NOW()
		WHERE id=$2 AND business_id=$3
	`, manufacturingUserID(r), id, c.BusinessID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyetujui resep")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		Err(w, http.StatusInternalServerError, "Persetujuan resep gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_RECIPE_APPROVE", "production_recipe", id, "resep disetujui")
	OK(w, map[string]interface{}{"approved": true, "recipe_id": id})
}

type manufacturingBatchCreateInput struct {
	RecipeID             int64  `json:"recipe_id"`
	PlannedBasisQuantity string `json:"planned_basis_quantity"`
	PlannedBasisUnitCode string `json:"planned_basis_unit_code"`
	ExperimentID         *int64 `json:"experiment_id"`
	Notes                string `json:"notes"`
}

func ManufacturingCreateBatch(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingBatchCreateInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data rencana batch tidak valid")
		return
	}
	qty, err := parseQty(req.PlannedBasisQuantity, false)
	if err != nil || req.RecipeID <= 0 || strings.TrimSpace(req.PlannedBasisUnitCode) == "" {
		Err(w, http.StatusBadRequest, "Pilih resep dan masukkan jumlah rencana produksi")
		return
	}
	ctx := r.Context()
	result, err := calculateManufacturingRecipe(ctx, c, req.RecipeID, qty, strings.TrimSpace(req.PlannedBasisUnitCode), false)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	if result["stock_sufficient"] != true {
		// Draft tetap boleh dibuat. Kekurangan stok ditampilkan sehingga owner
		// dapat merencanakan pengadaan tanpa mengurangi stok.
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat membuat draft batch")
		return
	}
	defer tx.Rollback(ctx)
	var businessProductID, basisMaterialID int64
	var basisQtyRaw, basisUnit, recipeName string
	var recipeVersion int
	var status string
	if err := tx.QueryRow(ctx, `
		SELECT business_product_id,basis_material_id,basis_quantity_base::text,basis_unit_code,name,version,recipe_status
		FROM production_recipes WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
	`, req.RecipeID, c.BusinessID).Scan(&businessProductID, &basisMaterialID, &basisQtyRaw, &basisUnit, &recipeName, &recipeVersion, &status); err != nil || status != "APPROVED" {
		Err(w, http.StatusConflict, "Resep aktif yang disetujui tidak ditemukan")
		return
	}
	basisInfo, err := resolveMaterialUnit(ctx, tx, c.BusinessID, basisMaterialID, req.PlannedBasisUnitCode)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	plannedBase := qty.Mul(basisInfo.Factor)
	basisQty, err := decimal.NewFromString(basisQtyRaw)
	if err != nil || !basisQty.IsPositive() {
		Err(w, http.StatusConflict, "Basis resep tidak valid")
		return
	}
	var batchID int64
	if err := tx.QueryRow(ctx, "SELECT nextval(pg_get_serial_sequence('public.production_batches','id'))").Scan(&batchID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan nomor batch")
		return
	}
	code := formatProductionBatchCode(batchID, time.Now())
	var experiment interface{}
	if req.ExperimentID != nil && *req.ExperimentID > 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM production_experiments WHERE id=$1 AND business_id=$2)`, *req.ExperimentID, c.BusinessID).Scan(&exists); err != nil || !exists {
			Err(w, http.StatusBadRequest, "Eksperimen tidak ditemukan dalam bisnis ini")
			return
		}
		experiment = *req.ExperimentID
	}
	var itemRows []map[string]interface{}
	rows, err := tx.Query(ctx, `
		SELECT ri.material_id,rm.name,rm.base_unit_code,ri.quantity_base::text,ri.stage_code
		FROM production_recipe_items ri JOIN raw_materials rm ON rm.id=ri.material_id
		WHERE ri.recipe_id=$1 AND ri.business_id=$2 ORDER BY ri.material_id
	`, req.RecipeID, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca komposisi resep")
		return
	}
	for rows.Next() {
		var id int64
		var name, baseUnit, baseQtyRaw, stage string
		if err := rows.Scan(&id, &name, &baseUnit, &baseQtyRaw, &stage); err != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca komposisi resep")
			return
		}
		lineQty, e := decimal.NewFromString(baseQtyRaw)
		if e != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Komposisi resep memiliki angka yang tidak valid")
			return
		}
		scaled, scaleErr := scaleRecipeQuantity(lineQty, plannedBase, basisQty)
		if scaleErr != nil {
			rows.Close()
			Err(w, http.StatusBadRequest, scaleErr.Error())
			return
		}
		itemRows = append(itemRows, map[string]interface{}{"material_id": id, "name": name, "planned_qty_base": decimalString(scaled), "unit": baseUnit, "stage": stage})
	}
	rows.Close()
	if len(itemRows) == 0 {
		Err(w, http.StatusConflict, "Resep belum memiliki bahan")
		return
	}
	snapshot, _ := json.Marshal(map[string]interface{}{
		"recipe_id": req.RecipeID, "recipe_name": recipeName, "recipe_version": recipeVersion,
		"basis_material_id": basisMaterialID, "basis_quantity_base": basisQtyRaw, "basis_unit_code": basisUnit,
		"planned_basis_quantity": qty.String(), "planned_basis_unit_code": req.PlannedBasisUnitCode,
		"planned_basis_quantity_base": decimalString(plannedBase), "items": itemRows,
	})
	if _, err := tx.Exec(ctx, `
		INSERT INTO production_batches
		 (id,outlet_id,business_id,batch_code,recipe_id,product_id,business_product_id,experiment_id,
		  planned_output_qty,planned_basis_quantity,planned_basis_unit_code,planned_basis_quantity_base,
		  basis_material_id,recipe_snapshot,notes,created_by,status)
		VALUES($1,$2,$3,$4,$5,NULL,$6,$7,0,$8,$9,$10,$11,$12,$13,$14,'DRAFT')
	`, batchID, c.OutletID, c.BusinessID, code, req.RecipeID, businessProductID, experiment,
		decimalString(qty), req.PlannedBasisUnitCode, decimalString(plannedBase), basisMaterialID, string(snapshot),
		strings.TrimSpace(req.Notes), manufacturingUserID(r)); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membuat draft batch")
		return
	}
	for _, item := range itemRows {
		materialID := item["material_id"].(int64)
		planned := item["planned_qty_base"].(string)
		unit := item["unit"].(string)
		stage := item["stage"].(string)
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_batch_materials
			 (outlet_id,business_id,batch_id,material_id,planned_qty,unit,planned_qty_base,input_unit_code,stage_code)
			VALUES($1,$2,$3,$4,$5,$6,$5,$6,$7)
		`, c.OutletID, c.BusinessID, batchID, materialID, planned, unit, stage); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan kebutuhan bahan draft")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Draft batch gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_CREATE", "production_batch", batchID, code)
	manufacturingCreatedWithCostPolicy(w, r, c, map[string]interface{}{"id": batchID, "batch_code": code, "status": "DRAFT", "calculation": result})
}

func ManufacturingListBatches(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT b.id,b.batch_code,b.recipe_id,r.name,r.version,b.business_product_id,bp.name,
		       b.status,b.planned_basis_quantity::text,b.planned_basis_unit_code,b.planned_basis_quantity_base::text,
		       COALESCE(b.bulk_good_output_g,0)::text,COALESCE(b.bulk_unit_cost_per_g,0)::text,
		       b.material_cost,b.conversion_cost,b.total_cost,b.notes,b.created_at
		FROM production_batches b
		JOIN production_recipes r ON r.id=b.recipe_id
		JOIN business_products bp ON bp.id=b.business_product_id
		WHERE b.business_id=$1 AND b.outlet_id=$2
		ORDER BY b.created_at DESC,b.id DESC LIMIT 200
	`, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat batch produksi")
		return
	}
	defer rows.Close()
	type item struct {
		ID                int64     `json:"id"`
		Code              string    `json:"batch_code"`
		RecipeID          int64     `json:"recipe_id"`
		RecipeName        string    `json:"recipe_name"`
		RecipeVersion     int       `json:"recipe_version"`
		BusinessProductID int64     `json:"business_product_id"`
		ProductName       string    `json:"product_name"`
		Status            string    `json:"status"`
		PlannedQty        string    `json:"planned_basis_quantity"`
		PlannedUnit       string    `json:"planned_basis_unit_code"`
		PlannedBase       string    `json:"planned_basis_quantity_base"`
		GoodOutput        string    `json:"bulk_good_output_g"`
		UnitCostPerG      string    `json:"bulk_unit_cost_per_g"`
		MaterialCost      int64     `json:"material_cost"`
		ConversionCost    int64     `json:"conversion_cost"`
		TotalCost         int64     `json:"total_cost"`
		Notes             string    `json:"notes"`
		CreatedAt         time.Time `json:"created_at"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.ID, &x.Code, &x.RecipeID, &x.RecipeName, &x.RecipeVersion, &x.BusinessProductID, &x.ProductName,
			&x.Status, &x.PlannedQty, &x.PlannedUnit, &x.PlannedBase, &x.GoodOutput, &x.UnitCostPerG,
			&x.MaterialCost, &x.ConversionCost, &x.TotalCost, &x.Notes, &x.CreatedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca batch")
			return
		}
		items = append(items, x)
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

func manufacturingIssueToWIP(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	batchID, batchMaterialID, materialID int64, qty decimal.Decimal, userID int64) error {
	if !qty.IsPositive() {
		return fmt.Errorf("kebutuhan bahan tidak valid")
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, c.BusinessID, c.OutletID, c.RawLocID, materialID); err != nil {
		return err
	}
	var balanceRaw, reservedRaw, averageCostRaw, materialName string
	if err := tx.QueryRow(ctx, `
		SELECT b.on_hand_qty::text,b.reserved_qty::text,b.average_unit_cost::text,rm.name
		FROM material_stock_balances b
		JOIN raw_materials rm ON rm.id=b.material_id AND rm.business_id=b.business_id
		WHERE b.outlet_id=$1 AND b.location_id=$2 AND b.material_id=$3 FOR UPDATE OF b
	`, c.OutletID, c.RawLocID, materialID).Scan(&balanceRaw, &reservedRaw, &averageCostRaw, &materialName); err != nil {
		return err
	}
	stock, _ := decimal.NewFromString(balanceRaw)
	reserved, _ := decimal.NewFromString(reservedRaw)
	averageCost, _ := decimal.NewFromString(averageCostRaw)
	if !averageCost.IsPositive() {
		return fmt.Errorf("harga pokok bahan %s belum tercatat. Lengkapi harga pada penerimaan bahan sebelum memulai produksi", materialName)
	}
	if stock.Sub(reserved).LessThan(qty) {
		return fmt.Errorf("stok bahan ID %d tidak mencukupi: tersedia %s, perlu %s", materialID, decimalString(stock.Sub(reserved)), decimalString(qty))
	}
	rows, err := tx.Query(ctx, `
		SELECT id,lot_code,COALESCE(supplier_name,''),COALESCE(supplier_lot_code,''),on_hand_qty::text,unit_cost::text
		FROM material_lots
		WHERE business_id=$1 AND outlet_id=$2 AND material_id=$3 AND location_id=$4 AND on_hand_qty>0
		ORDER BY expires_at ASC NULLS LAST,received_at ASC,id ASC
		FOR UPDATE
	`, c.BusinessID, c.OutletID, materialID, c.RawLocID)
	if err != nil {
		return err
	}
	type lotRow struct {
		ID                                     int64
		Code, Supplier, SupplierLot, Qty, Cost string
	}
	lots := []lotRow{}
	for rows.Next() {
		var x lotRow
		if err := rows.Scan(&x.ID, &x.Code, &x.Supplier, &x.SupplierLot, &x.Qty, &x.Cost); err != nil {
			rows.Close()
			return err
		}
		lots = append(lots, x)
	}
	rows.Close()
	need := qty
	for _, lot := range lots {
		if need.IsZero() {
			break
		}
		lotQty, _ := decimal.NewFromString(lot.Qty)
		// The physical lot remains FEFO, but valuation follows the weighted-average
		// stock cost captured under the locked balance row above.
		cost := averageCost
		portion := decimal.Min(lotQty, need)
		if !portion.IsPositive() {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE material_lots SET on_hand_qty=on_hand_qty-$1 WHERE id=$2`, decimalString(portion), lot.ID); err != nil {
			return err
		}
		wipCode := fmt.Sprintf("WIP-B%d-M%d-L%d-%d", batchID, materialID, lot.ID, time.Now().UnixNano())
		var wipLotID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO material_lots
			 (business_id,outlet_id,material_id,location_id,lot_code,supplier_name,supplier_lot_code,
			  received_qty,on_hand_qty,unit_cost,parent_lot_id,note,created_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$10,$11,$12) RETURNING id
		`, c.BusinessID, c.OutletID, materialID, c.WIPLocID, wipCode, lot.Supplier, lot.Code,
			decimalString(portion), decimalString(cost), lot.ID, "WIP untuk batch produksi", userID).Scan(&wipLotID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_batch_material_allocations
			 (business_id,outlet_id,batch_id,batch_material_id,material_id,material_lot_id,source_material_lot_id,
			  source_location_id,wip_location_id,issued_qty,unit_cost_snapshot)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		`, c.BusinessID, c.OutletID, batchID, batchMaterialID, materialID, wipLotID, lot.ID, c.RawLocID, c.WIPLocID,
			decimalString(portion), decimalString(cost)); err != nil {
			return err
		}
		need = need.Sub(portion)
	}
	if need.IsPositive() {
		return fmt.Errorf("stok bahan ID %d tidak memiliki lot yang cukup; kekurangan %s", materialID, decimalString(need))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=on_hand_qty-$1,updated_at=NOW()
		WHERE outlet_id=$2 AND location_id=$3 AND material_id=$4 AND on_hand_qty-reserved_qty >= $1
	`, decimalString(qty), c.OutletID, c.RawLocID, materialID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, c.BusinessID, c.OutletID, c.WIPLocID, materialID); err != nil {
		return err
	}
	var wipQtyRaw, wipCostRaw string
	if err := tx.QueryRow(ctx, `
		SELECT on_hand_qty::text,average_unit_cost::text FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=$2 AND material_id=$3 FOR UPDATE
	`, c.OutletID, c.WIPLocID, materialID).Scan(&wipQtyRaw, &wipCostRaw); err != nil {
		return err
	}
	wipQty, _ := decimal.NewFromString(wipQtyRaw)
	wipCost, _ := decimal.NewFromString(wipCostRaw)
	newWIPQty := wipQty.Add(qty)
	newWIPCost := wipCost
	if newWIPQty.IsPositive() {
		newWIPCost = wipQty.Mul(wipCost).Add(qty.Mul(averageCost)).Div(newWIPQty)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=$1,average_unit_cost=$2,updated_at=NOW()
		WHERE outlet_id=$3 AND location_id=$4 AND material_id=$5
	`, decimalString(newWIPQty), decimalString(newWIPCost), c.OutletID, c.WIPLocID, materialID); err != nil {
		return err
	}
	return manufacturingAddMovement(ctx, tx, c, materialID, c.RawLocID, c.WIPLocID, 0, "ISSUE_TO_BATCH", qty, decimal.Zero, 0,
		"PRODUCTION_BATCH", batchID, "Pengeluaran bahan untuk batch", "", userID)
}

func ManufacturingStartBatch(w http.ResponseWriter, r *http.Request) {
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
		ID, MaterialID int64
		Qty            string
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
		if e != nil {
			Err(w, http.StatusConflict, "Kebutuhan bahan memiliki jumlah yang tidak valid")
			return
		}
		if e := manufacturingIssueToWIP(ctx, tx, c, id, line.ID, line.MaterialID, qty, manufacturingUserID(r)); e != nil {
			Err(w, http.StatusConflict, e.Error())
			return
		}
		if _, e := tx.Exec(ctx, `
			UPDATE production_batch_materials SET issued_qty_base=$1
			WHERE id=$2 AND batch_id=$3
		`, decimalString(qty), line.ID, id); e != nil {
			Err(w, http.StatusInternalServerError, "Gagal mencatat pengeluaran bahan")
			return
		}
	}
	for index, step := range manufacturingBatchProcessPlan {
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_batch_process_steps
			 (business_id,outlet_id,batch_id,step_code,step_name,sequence_no,status)
			VALUES($1,$2,$3,$4,$5,$6,'PENDING')
			ON CONFLICT(batch_id,step_code) DO NOTHING
		`, c.BusinessID, c.OutletID, id, step.Code, step.Name, index+1); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyiapkan timeline produksi")
			return
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_batches SET status='IN_PROGRESS',started_at=NOW(),updated_at=NOW()
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3
	`, id, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memulai produksi")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pengeluaran bahan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_START", "production_batch", id, code)
	OK(w, map[string]interface{}{"started": true, "batch_code": code, "status": "IN_PROGRESS"})
}

type manufacturingBatchProcessStepDefinition struct {
	Code string
	Name string
}

var manufacturingBatchProcessPlan = []manufacturingBatchProcessStepDefinition{
	{Code: "SORTING_WEIGHING", Name: "Sortir dan penimbangan"},
	{Code: "SOAKING_1", Name: "Perendaman I"},
	{Code: "INITIAL_BOILING", Name: "Perebusan awal"},
	{Code: "SOAKING_2", Name: "Perendaman II"},
	{Code: "CLEANING", Name: "Pembersihan"},
	{Code: "SECOND_BOILING", Name: "Perebusan II"},
	{Code: "DRAINING_MIXING", Name: "Penirisan dan pencampuran bahan"},
	{Code: "FERMENTATION", Name: "Fermentasi"},
	{Code: "SLICING", Name: "Pengirisan"},
	{Code: "FRYING", Name: "Penggorengan"},
	{Code: "FINISHED", Name: "Selesai"},
}

const manufacturingKitchenProcessStepCount = 11

func manufacturingIsKitchenProcessStep(code string) bool {
	for _, step := range manufacturingBatchProcessPlan {
		if step.Code == code {
			return true
		}
	}
	return false
}

func formatProductionBatchCode(id int64, at time.Time) string {
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		loc = time.FixedZone("WIB", 7*60*60)
	}
	return fmt.Sprintf("BATCH-%03d-%s", id, at.In(loc).Format("02-01-2006"))
}

func ManufacturingListBatchProcessSteps(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	batchID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || batchID <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var batchStatus string
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT status FROM production_batches
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3
	`, batchID, c.BusinessID, c.OutletID).Scan(&batchStatus); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT step_code,step_name,sequence_no,status,started_at,completed_at,note
		FROM production_batch_process_steps
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3 AND sequence_no <= $4
		ORDER BY sequence_no
	`, batchID, c.BusinessID, c.OutletID, manufacturingKitchenProcessStepCount)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat timeline produksi")
		return
	}
	defer rows.Close()
	type processStep struct {
		Code        string     `json:"step_code"`
		Name        string     `json:"step_name"`
		Sequence    int        `json:"sequence_no"`
		Status      string     `json:"status"`
		StartedAt   *time.Time `json:"started_at"`
		CompletedAt *time.Time `json:"completed_at"`
		Note        string     `json:"note"`
	}
	items := []processStep{}
	for rows.Next() {
		var item processStep
		if err := rows.Scan(&item.Code, &item.Name, &item.Sequence, &item.Status, &item.StartedAt, &item.CompletedAt, &item.Note); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca timeline produksi")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca timeline produksi")
		return
	}
	if len(items) == 0 && batchStatus == "DRAFT" {
		for index, step := range manufacturingBatchProcessPlan {
			items = append(items, processStep{Code: step.Code, Name: step.Name, Sequence: index + 1, Status: "PENDING"})
		}
	}
	OK(w, items)
}

type manufacturingProcessStepInput struct {
	Note string `json:"note"`
}

// Optional process measurements enrich yield estimates without adding mandatory
// operator fields to the production timeline.
type manufacturingBatchMeasurementInput struct {
	StepCode                string `json:"step_code"`
	MeasurementCode         string `json:"measurement_code"`
	MeasuredValue           string `json:"measured_value"`
	InputUnitCode           string `json:"input_unit_code"`
	ScaleResolution         string `json:"scale_resolution"`
	Notes                   string `json:"notes"`
	SupersedesMeasurementID int64  `json:"supersedes_measurement_id"`
}

var manufacturingBatchMeasurementStages = map[string]string{
	"SOYBEAN_DRY_SORTED":       "SORTING_WEIGHING",
	"SOYBEAN_COOKED_DRAINED":   "DRAINING_MIXING",
	"MIXED_DOUGH":              "DRAINING_MIXING",
	"FERMENTED_MIX":            "FERMENTATION",
	"SLICED_MIX":               "SLICING",
	"FRIED_PRODUCT_AFTER_COOL": "FINISHED",
}

func ManufacturingListBatchMeasurements(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	batchID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || batchID <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var exists bool
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT EXISTS(SELECT 1 FROM production_batches WHERE id=$1 AND business_id=$2 AND outlet_id=$3)
	`, batchID, c.BusinessID, c.OutletID).Scan(&exists); err != nil || !exists {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT m.id,m.step_code,m.measurement_code,m.measured_value::text,m.input_unit_code,
		       m.measured_value_base::text,m.unit_code,m.scale_resolution_base::text,
		       m.notes,m.measured_at,m.measured_by,COALESCE(u.name,'')
		FROM production_batch_measurements m
		LEFT JOIN users u ON u.id=m.measured_by
		WHERE m.batch_id=$1 AND m.business_id=$2 AND m.outlet_id=$3
		ORDER BY m.measured_at DESC,m.id DESC LIMIT 200
	`, batchID, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat pengukuran batch")
		return
	}
	defer rows.Close()
	type measurement struct {
		ID              int64     `json:"id"`
		StepCode        string    `json:"step_code"`
		MeasurementCode string    `json:"measurement_code"`
		MeasuredValue   string    `json:"measured_value"`
		InputUnitCode   string    `json:"input_unit_code"`
		ValueBase       string    `json:"measured_value_base"`
		UnitCode        string    `json:"unit_code"`
		ResolutionBase  *string   `json:"scale_resolution_base"`
		Notes           string    `json:"notes"`
		MeasuredAt      time.Time `json:"measured_at"`
		MeasuredBy      *int64    `json:"measured_by"`
		MeasuredByName  string    `json:"measured_by_name"`
	}
	items := []measurement{}
	for rows.Next() {
		var row measurement
		if err := rows.Scan(&row.ID, &row.StepCode, &row.MeasurementCode, &row.MeasuredValue, &row.InputUnitCode,
			&row.ValueBase, &row.UnitCode, &row.ResolutionBase, &row.Notes, &row.MeasuredAt, &row.MeasuredBy, &row.MeasuredByName); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca pengukuran batch")
			return
		}
		items = append(items, row)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca pengukuran batch")
		return
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

func ManufacturingAddBatchMeasurement(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	batchID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || batchID <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req manufacturingBatchMeasurementInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data pengukuran tidak valid")
		return
	}
	req.StepCode = strings.ToUpper(strings.TrimSpace(req.StepCode))
	req.MeasurementCode = strings.ToUpper(strings.TrimSpace(req.MeasurementCode))
	req.InputUnitCode = strings.TrimSpace(req.InputUnitCode)
	req.Notes = strings.TrimSpace(req.Notes)
	expectedStep, allowed := manufacturingBatchMeasurementStages[req.MeasurementCode]
	if !allowed || req.StepCode != expectedStep || req.InputUnitCode == "" {
		Err(w, http.StatusBadRequest, "Titik pengukuran, tahap, dan satuan tidak cocok")
		return
	}
	if len([]rune(req.Notes)) > 1000 {
		Err(w, http.StatusBadRequest, "Catatan pengukuran maksimal 1.000 karakter")
		return
	}
	value, err := parseQty(req.MeasuredValue, false)
	if err != nil || !value.IsPositive() {
		Err(w, http.StatusBadRequest, "Berat aktual harus lebih besar dari nol")
		return
	}
	var dimension, baseUnit, factorRaw string
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT dimension,base_unit_code,factor_to_base::text
		FROM measurement_units WHERE code=$1 AND is_active=TRUE
	`, req.InputUnitCode).Scan(&dimension, &baseUnit, &factorRaw); err != nil || dimension != "MASS" || strings.ToLower(baseUnit) != "g" {
		Err(w, http.StatusBadRequest, "Satuan pengukuran harus satuan massa yang dapat dikonversi ke gram")
		return
	}
	factor, err := decimal.NewFromString(factorRaw)
	if err != nil || !factor.IsPositive() {
		Err(w, http.StatusInternalServerError, "Konversi satuan pengukuran tidak valid")
		return
	}
	valueBase := value.Mul(factor)
	var resolutionBase interface{}
	if strings.TrimSpace(req.ScaleResolution) != "" {
		resolution, e := parseQty(req.ScaleResolution, false)
		if e != nil || !resolution.IsPositive() {
			Err(w, http.StatusBadRequest, "Resolusi timbangan harus lebih besar dari nol")
			return
		}
		resolutionBase = decimalString(resolution.Mul(factor))
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat menyimpan pengukuran")
		return
	}
	defer tx.Rollback(ctx)
	var batchStatus, stepStatus string
	if err := tx.QueryRow(ctx, `
		SELECT b.status,s.status
		FROM production_batches b
		JOIN production_batch_process_steps s ON s.batch_id=b.id AND s.business_id=b.business_id AND s.outlet_id=b.outlet_id
		WHERE b.id=$1 AND b.business_id=$2 AND b.outlet_id=$3 AND s.step_code=$4
		FOR UPDATE OF b,s
	`, batchID, c.BusinessID, c.OutletID, req.StepCode).Scan(&batchStatus, &stepStatus); err != nil {
		Err(w, http.StatusNotFound, "Batch atau tahap pengukuran tidak ditemukan")
		return
	}
	if batchStatus != "IN_PROGRESS" || (stepStatus != "IN_PROGRESS" && stepStatus != "COMPLETED") {
		Err(w, http.StatusConflict, "Pengukuran hanya dapat dicatat pada tahap yang sedang berjalan atau telah selesai")
		return
	}
	var supersedes interface{}
	if req.SupersedesMeasurementID > 0 {
		var sameMeasurement bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM production_batch_measurements
			 WHERE id=$1 AND batch_id=$2 AND business_id=$3 AND outlet_id=$4 AND measurement_code=$5)
		`, req.SupersedesMeasurementID, batchID, c.BusinessID, c.OutletID, req.MeasurementCode).Scan(&sameMeasurement); err != nil || !sameMeasurement {
			Err(w, http.StatusBadRequest, "Pengukuran yang dikoreksi tidak ditemukan")
			return
		}
		supersedes = req.SupersedesMeasurementID
	}
	var measurementID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO production_batch_measurements
		 (business_id,outlet_id,batch_id,step_code,measurement_code,measured_value,input_unit_code,
		  measured_value_base,unit_code,scale_resolution_base,notes,measured_by,supersedes_measurement_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,'g',$9,$10,$11,$12)
		RETURNING id
	`, c.BusinessID, c.OutletID, batchID, req.StepCode, req.MeasurementCode, decimalString(value), req.InputUnitCode,
		decimalString(valueBase), resolutionBase, req.Notes, manufacturingUserID(r), supersedes).Scan(&measurementID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan pengukuran batch")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pengukuran batch gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_MEASUREMENT", "production_batch", batchID, req.MeasurementCode+" "+decimalString(valueBase)+" g")
	Created(w, map[string]interface{}{"id": measurementID, "measurement_code": req.MeasurementCode,
		"measured_value_base": decimalString(valueBase), "unit_code": "g"})
}

func ManufacturingStartBatchProcessStep(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	batchID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || batchID <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	stepCode := strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "step_code")))
	if !manufacturingIsKitchenProcessStep(stepCode) {
		Err(w, http.StatusBadRequest, "Tahap ini bukan bagian dari alur dapur")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai tahap produksi")
		return
	}
	defer tx.Rollback(ctx)

	var batchStatus string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM production_batches
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, batchID, c.BusinessID, c.OutletID).Scan(&batchStatus); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	var stepID int64
	var sequence int
	var stepStatus, stepName string
	if err := tx.QueryRow(ctx, `
		SELECT id,sequence_no,status,step_name
		FROM production_batch_process_steps
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3 AND step_code=$4 FOR UPDATE
	`, batchID, c.BusinessID, c.OutletID, stepCode).Scan(&stepID, &sequence, &stepStatus, &stepName); err != nil {
		if err == pgx.ErrNoRows {
			Err(w, http.StatusNotFound, "Tahap produksi tidak ditemukan")
			return
		}
		Err(w, http.StatusInternalServerError, "Gagal membaca tahap produksi")
		return
	}
	if stepStatus != "PENDING" {
		Err(w, http.StatusConflict, "Tahap ini tidak lagi menunggu untuk dimulai")
		return
	}
	if batchStatus != "IN_PROGRESS" || sequence > manufacturingKitchenProcessStepCount {
		Err(w, http.StatusConflict, "Tahap dapur hanya dapat dimulai saat batch sedang diproduksi")
		return
	}
	var previousIncomplete, runningCount int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE sequence_no<$4 AND status<>'COMPLETED'),
		       COUNT(*) FILTER (WHERE sequence_no <= $5 AND status='IN_PROGRESS')
		FROM production_batch_process_steps
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3
	`, batchID, c.BusinessID, c.OutletID, sequence, manufacturingKitchenProcessStepCount).Scan(&previousIncomplete, &runningCount); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa urutan tahap produksi")
		return
	}
	if previousIncomplete > 0 {
		Err(w, http.StatusConflict, "Selesaikan tahap sebelumnya terlebih dahulu")
		return
	}
	if runningCount > 0 {
		Err(w, http.StatusConflict, "Selesaikan tahap yang sedang berjalan sebelum memulai tahap berikutnya")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_batch_process_steps
		SET status='IN_PROGRESS',started_at=NOW(),started_by=$1,updated_at=NOW()
		WHERE id=$2 AND batch_id=$3 AND business_id=$4 AND outlet_id=$5 AND status='PENDING'
	`, manufacturingUserID(r), stepID, batchID, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memulai tahap produksi")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Tahap produksi gagal dimulai")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_STEP_START", "production_batch", batchID, fmt.Sprintf("%s (%d)", stepCode, sequence))
	OK(w, map[string]interface{}{"started": true, "step_code": stepCode, "step_name": stepName, "sequence_no": sequence})
}

func ManufacturingCompleteBatchProcessStep(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	batchID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || batchID <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	stepCode := strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "step_code")))
	if !manufacturingIsKitchenProcessStep(stepCode) {
		Err(w, http.StatusBadRequest, "Tahap ini bukan bagian dari alur dapur")
		return
	}
	var req manufacturingProcessStepInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Catatan tahap tidak valid")
		return
	}
	req.Note = strings.TrimSpace(req.Note)
	if len([]rune(req.Note)) > 1000 {
		Err(w, http.StatusBadRequest, "Catatan tahap maksimal 1.000 karakter")
		return
	}

	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat menyelesaikan tahap produksi")
		return
	}
	defer tx.Rollback(ctx)
	var batchStatus string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM production_batches
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, batchID, c.BusinessID, c.OutletID).Scan(&batchStatus); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	var stepID int64
	var currentStatus, stepName string
	var sequence int
	if err := tx.QueryRow(ctx, `
		SELECT id,status,sequence_no,step_name FROM production_batch_process_steps
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3 AND step_code=$4 FOR UPDATE
	`, batchID, c.BusinessID, c.OutletID, stepCode).Scan(&stepID, &currentStatus, &sequence, &stepName); err != nil {
		if err == pgx.ErrNoRows {
			Err(w, http.StatusNotFound, "Tahap produksi tidak ditemukan")
			return
		}
		Err(w, http.StatusInternalServerError, "Gagal membaca tahap produksi")
		return
	}
	if currentStatus != "IN_PROGRESS" {
		Err(w, http.StatusConflict, "Mulai tahap ini terlebih dahulu sebelum menyelesaikannya")
		return
	}
	if batchStatus != "IN_PROGRESS" || sequence > manufacturingKitchenProcessStepCount {
		Err(w, http.StatusConflict, "Tahap dapur hanya dapat diselesaikan saat batch sedang diproduksi")
		return
	}
	var previousIncomplete, otherRunning int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE sequence_no<$4 AND status<>'COMPLETED'),
		       COUNT(*) FILTER (WHERE sequence_no <= $6 AND status='IN_PROGRESS' AND id<>$5)
		FROM production_batch_process_steps
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3
	`, batchID, c.BusinessID, c.OutletID, sequence, stepID, manufacturingKitchenProcessStepCount).Scan(&previousIncomplete, &otherRunning); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa urutan tahap produksi")
		return
	}
	if previousIncomplete > 0 || otherRunning > 0 {
		Err(w, http.StatusConflict, "Selesaikan tahap sebelumnya dan pastikan tidak ada tahap lain yang berjalan")
		return
	}

	if _, err := tx.Exec(ctx, `
		UPDATE production_batch_process_steps
		SET status='COMPLETED',completed_at=NOW(),completed_by=$1,note=$2,updated_at=NOW()
		WHERE id=$3 AND batch_id=$4 AND business_id=$5 AND outlet_id=$6 AND status='IN_PROGRESS'
	`, manufacturingUserID(r), req.Note, stepID, batchID, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan penyelesaian tahap")
		return
	}
	var allComplete bool
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)=$4 AND COUNT(*)=COUNT(*) FILTER (WHERE status='COMPLETED')
		FROM production_batch_process_steps
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3 AND sequence_no <= $4
	`, batchID, c.BusinessID, c.OutletID, manufacturingKitchenProcessStepCount).Scan(&allComplete); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa status akhir timeline")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Perubahan timeline gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_STEP_COMPLETE", "production_batch", batchID, fmt.Sprintf("%s (%d)", stepCode, sequence))
	OK(w, map[string]interface{}{"completed": true, "step_code": stepCode, "step_name": stepName, "sequence_no": sequence, "all_steps_completed": allComplete})
}

type manufacturingActualMaterial struct {
	MaterialID       int64  `json:"material_id"`
	ConsumedQuantity string `json:"consumed_quantity"`
	WasteQuantity    string `json:"waste_quantity"`
}
type manufacturingBatchCompleteInput struct {
	ActualBasisQuantity string                        `json:"actual_basis_quantity"`
	ActualBasisUnitCode string                        `json:"actual_basis_unit_code"`
	GoodOutputGrams     string                        `json:"good_output_grams"`
	RejectedOutputGrams string                        `json:"rejected_output_grams"`
	CrumbOutputGrams    string                        `json:"crumb_output_grams"`
	Materials           []manufacturingActualMaterial `json:"materials"`
	Notes               string                        `json:"notes"`
}

func reconcileBatchWIP(ctx context.Context, tx pgx.Tx, c *manufacturingContext, batchID, materialID, batchMaterialID int64,
	consumed, waste decimal.Decimal, userID int64) error {
	rows, err := tx.Query(ctx, `
		SELECT a.id,a.material_lot_id,a.source_material_lot_id,a.issued_qty::text,a.unit_cost_snapshot::text,
		       ml.lot_code,ml.supplier_name,ml.supplier_lot_code
		FROM production_batch_material_allocations a
		JOIN material_lots ml ON ml.id=a.material_lot_id
		WHERE a.batch_id=$1 AND a.material_id=$2 AND a.batch_material_id=$3
		ORDER BY a.id FOR UPDATE OF a,ml
	`, batchID, materialID, batchMaterialID)
	if err != nil {
		return err
	}
	type alloc struct {
		ID, WIPLot, SourceLot                     int64
		Issued, Cost, Code, Supplier, SupplierLot string
	}
	allocs := []alloc{}
	var issuedTotal decimal.Decimal
	for rows.Next() {
		var x alloc
		if err := rows.Scan(&x.ID, &x.WIPLot, &x.SourceLot, &x.Issued, &x.Cost, &x.Code, &x.Supplier, &x.SupplierLot); err != nil {
			rows.Close()
			return err
		}
		q, _ := decimal.NewFromString(x.Issued)
		issuedTotal = issuedTotal.Add(q)
		allocs = append(allocs, x)
	}
	rows.Close()
	needed := consumed.Add(waste)
	if len(allocs) == 0 || needed.GreaterThan(issuedTotal) {
		return fmt.Errorf("pemakaian bahan ID %d melebihi jumlah yang dikeluarkan", materialID)
	}
	consumeRemain := consumed
	wasteRemain := waste
	var returnedTotal decimal.Decimal
	for _, a := range allocs {
		issued, _ := decimal.NewFromString(a.Issued)
		cost, _ := decimal.NewFromString(a.Cost)
		consumePart := decimal.Min(issued, consumeRemain)
		consumeRemain = consumeRemain.Sub(consumePart)
		left := issued.Sub(consumePart)
		wastePart := decimal.Min(left, wasteRemain)
		wasteRemain = wasteRemain.Sub(wastePart)
		returned := issued.Sub(consumePart).Sub(wastePart)
		returnedTotal = returnedTotal.Add(returned)
		if _, err := tx.Exec(ctx, `
			UPDATE production_batch_material_allocations
			SET consumed_qty=$1,returned_qty=$2,waste_qty=$3
			WHERE id=$4
		`, decimalString(consumePart), decimalString(returned), decimalString(wastePart), a.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE material_lots SET on_hand_qty=0 WHERE id=$1`, a.WIPLot); err != nil {
			return err
		}
		if consumePart.IsPositive() {
			money := consumePart.Mul(cost).Round(0).IntPart()
			if err := manufacturingAddMovement(ctx, tx, c, materialID, c.WIPLocID, 0, a.WIPLot, "CONSUME", consumePart, cost, money,
				"PRODUCTION_BATCH", batchID, "Bahan dipakai pada batch", "", userID); err != nil {
				return err
			}
		}
		if wastePart.IsPositive() {
			money := wastePart.Mul(cost).Round(0).IntPart()
			if err := manufacturingAddMovement(ctx, tx, c, materialID, c.WIPLocID, 0, a.WIPLot, "WASTE", wastePart, cost, money,
				"PRODUCTION_BATCH", batchID, "Susut atau bahan terbuang pada batch", "", userID); err != nil {
				return err
			}
		}
		if returned.IsPositive() {
			var srcLoc int64
			if err := tx.QueryRow(ctx, `
				SELECT source_location_id FROM production_batch_material_allocations WHERE id=$1
			`, a.ID).Scan(&srcLoc); err != nil {
				return err
			}
			lotCode := fmt.Sprintf("RET-B%d-%d", batchID, a.ID)
			var returnedLotID int64
			if err := tx.QueryRow(ctx, `
				INSERT INTO material_lots
				 (business_id,outlet_id,material_id,location_id,lot_code,supplier_name,supplier_lot_code,
				  received_qty,on_hand_qty,unit_cost,parent_lot_id,note,created_by)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$10,$11,$12) RETURNING id
			`, c.BusinessID, c.OutletID, materialID, srcLoc, lotCode, a.Supplier, a.SupplierLot,
				decimalString(returned), decimalString(cost), a.SourceLot, "Pengembalian sisa bahan dari batch", userID).Scan(&returnedLotID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
				VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
			`, c.BusinessID, c.OutletID, srcLoc, materialID); err != nil {
				return err
			}
			var rawQtyRaw, rawCostRaw string
			if err := tx.QueryRow(ctx, `
				SELECT on_hand_qty::text,average_unit_cost::text FROM material_stock_balances
				WHERE outlet_id=$1 AND location_id=$2 AND material_id=$3 FOR UPDATE
			`, c.OutletID, srcLoc, materialID).Scan(&rawQtyRaw, &rawCostRaw); err != nil {
				return err
			}
			rawQty, _ := decimal.NewFromString(rawQtyRaw)
			rawCost, _ := decimal.NewFromString(rawCostRaw)
			returnedQty := rawQty.Add(returned)
			returnedCost := rawCost
			if returnedQty.IsPositive() {
				returnedCost = rawQty.Mul(rawCost).Add(returned.Mul(cost)).Div(returnedQty)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE material_stock_balances SET on_hand_qty=$1,average_unit_cost=$2,updated_at=NOW()
				WHERE outlet_id=$3 AND location_id=$4 AND material_id=$5
			`, decimalString(returnedQty), decimalString(returnedCost), c.OutletID, srcLoc, materialID); err != nil {
				return err
			}
			if err := manufacturingAddMovement(ctx, tx, c, materialID, c.WIPLocID, srcLoc, returnedLotID, "RETURN_FROM_BATCH", returned, cost, returned.Mul(cost).Round(0).IntPart(),
				"PRODUCTION_BATCH", batchID, "Sisa bahan dikembalikan ke persediaan", "", userID); err != nil {
				return err
			}
		}
	}
	if consumeRemain.IsPositive() || wasteRemain.IsPositive() {
		return fmt.Errorf("alokasi bahan batch tidak konsisten")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=on_hand_qty-$1,updated_at=NOW()
		WHERE outlet_id=$2 AND location_id=$3 AND material_id=$4 AND on_hand_qty >= $1
	`, decimalString(issuedTotal), c.OutletID, c.WIPLocID, materialID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE production_batch_materials
		SET actual_qty_base=$1,actual_qty=$1,waste_qty_base=$2,returned_qty_base=$3
		WHERE id=$4 AND batch_id=$5
	`, decimalString(needed), decimalString(waste), decimalString(returnedTotal), batchMaterialID, batchID)
	return err
}

func ManufacturingCompleteBatch(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req manufacturingBatchCompleteInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data penyelesaian batch tidak valid")
		return
	}
	// The operator's only mandatory input is the weighed saleable bulk output.
	// Basis and material consumption default to quantities already snapshotted
	// and issued to this batch; explicit overrides are only for real deviations.
	good, err := parseQty(req.GoodOutputGrams, false)
	if err != nil {
		Err(w, http.StatusBadRequest, "Hasil produk layak jual dalam gram wajib diisi")
		return
	}
	rejected := decimal.Zero
	if strings.TrimSpace(req.RejectedOutputGrams) != "" {
		rejected, err = parseQty(req.RejectedOutputGrams, true)
		if err != nil {
			Err(w, http.StatusBadRequest, "Berat produk ditolak tidak valid")
			return
		}
	}
	crumb := decimal.Zero
	if strings.TrimSpace(req.CrumbOutputGrams) != "" {
		crumb, err = parseQty(req.CrumbOutputGrams, true)
		if err != nil {
			Err(w, http.StatusBadRequest, "Berat remah tidak valid")
			return
		}
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat menyelesaikan batch")
		return
	}
	defer tx.Rollback(ctx)
	var status, basisWeightBasis string
	var basisMaterial int64
	var plannedBasisBaseRaw string
	if err := tx.QueryRow(ctx, `
		SELECT b.status,b.basis_material_id,COALESCE(b.planned_basis_quantity_base,0)::text,r.basis_weight_basis
		FROM production_batches b
		JOIN production_recipes r ON r.id=b.recipe_id AND r.business_id=b.business_id
		WHERE b.id=$1 AND b.business_id=$2 AND b.outlet_id=$3 FOR UPDATE OF b
	`, id, c.BusinessID, c.OutletID).Scan(&status, &basisMaterial, &plannedBasisBaseRaw, &basisWeightBasis); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	if status != "IN_PROGRESS" {
		Err(w, http.StatusConflict, "Batch belum berjalan atau sudah diselesaikan")
		return
	}
	var processStepCount, processStepCompleted int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE sequence_no <= $4),
		       COUNT(*) FILTER (WHERE sequence_no <= $4 AND status='COMPLETED')
		FROM production_batch_process_steps
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3
	`, id, c.BusinessID, c.OutletID, manufacturingKitchenProcessStepCount).Scan(&processStepCount, &processStepCompleted); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa tahapan produksi")
		return
	}
	if processStepCount != manufacturingKitchenProcessStepCount || processStepCompleted != manufacturingKitchenProcessStepCount {
		Err(w, http.StatusConflict, "Selesaikan seluruh 11 tahap dapur sampai tahap Selesai sebelum mencatat hasil aktual")
		return
	}
	plannedBasisBase, parseErr := decimal.NewFromString(plannedBasisBaseRaw)
	if parseErr != nil || !plannedBasisBase.IsPositive() {
		Err(w, http.StatusConflict, "Basis resep batch tidak valid; periksa kembali resep dan jumlah batch")
		return
	}
	// A missing sorting measurement stays NULL in actual_basis_quantity_base.
	// The planned recipe basis may be used as an explicitly labelled estimate,
	// but must never be presented or persisted as an actual measurement.
	actualBasisBase := decimal.Zero
	hasActualBasisMeasurement := false
	if basisWeightBasis == "DRY_SOYBEAN_INPUT" && strings.TrimSpace(req.ActualBasisQuantity) == "" && strings.TrimSpace(req.ActualBasisUnitCode) == "" {
		var sortedRaw string
		measureErr := tx.QueryRow(ctx, `
			SELECT measured_value_base::text
			FROM production_batch_measurements
			WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3
			  AND measurement_code='SOYBEAN_DRY_SORTED'
			ORDER BY measured_at DESC,id DESC LIMIT 1
		`, id, c.BusinessID, c.OutletID).Scan(&sortedRaw)
		if measureErr == nil {
			sortedSoybeanBasis, parseErr := decimal.NewFromString(sortedRaw)
			if parseErr == nil && sortedSoybeanBasis.IsPositive() {
				actualBasisBase = sortedSoybeanBasis
				hasActualBasisMeasurement = true
			}
		} else if measureErr != pgx.ErrNoRows {
			Err(w, http.StatusInternalServerError, "Gagal membaca pengukuran kedelai kering setelah sortasi")
			return
		}
	}
	if strings.TrimSpace(req.ActualBasisQuantity) != "" || strings.TrimSpace(req.ActualBasisUnitCode) != "" {
		actualBasis, basisErr := parseQty(req.ActualBasisQuantity, false)
		if basisErr != nil || strings.TrimSpace(req.ActualBasisUnitCode) == "" {
			Err(w, http.StatusBadRequest, "Penyesuaian basis aktual tidak valid")
			return
		}
		unit, unitErr := resolveMaterialUnit(ctx, tx, c.BusinessID, basisMaterial, req.ActualBasisUnitCode)
		if unitErr != nil {
			Err(w, http.StatusBadRequest, unitErr.Error())
			return
		}
		actualBasisBase = actualBasis.Mul(unit.Factor)
		hasActualBasisMeasurement = true
	}

	overrides := make(map[int64]manufacturingActualMaterial, len(req.Materials))
	for _, input := range req.Materials {
		if input.MaterialID <= 0 {
			Err(w, http.StatusBadRequest, "Daftar penyesuaian bahan tidak valid")
			return
		}
		if _, exists := overrides[input.MaterialID]; exists {
			Err(w, http.StatusBadRequest, "Bahan yang sama tidak boleh disesuaikan lebih dari sekali")
			return
		}
		overrides[input.MaterialID] = input
	}

	materialRows, err := tx.Query(ctx, `
		SELECT bm.id,bm.material_id,COALESCE(SUM(a.issued_qty),0)::text
		FROM production_batch_materials bm
		LEFT JOIN production_batch_material_allocations a
		  ON a.batch_material_id=bm.id AND a.batch_id=bm.batch_id
		WHERE bm.batch_id=$1 AND bm.business_id=$2
		GROUP BY bm.id,bm.material_id
		ORDER BY bm.material_id
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca bahan yang dikeluarkan ke batch")
		return
	}
	type issuedMaterial struct {
		BatchMaterialID, MaterialID int64
		Issued                      string
	}
	issuedMaterials := []issuedMaterial{}
	for materialRows.Next() {
		var row issuedMaterial
		if err := materialRows.Scan(&row.BatchMaterialID, &row.MaterialID, &row.Issued); err != nil {
			materialRows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca alokasi bahan batch")
			return
		}
		issuedMaterials = append(issuedMaterials, row)
	}
	if err := materialRows.Err(); err != nil {
		materialRows.Close()
		Err(w, http.StatusInternalServerError, "Gagal membaca alokasi bahan batch")
		return
	}
	materialRows.Close()
	if len(issuedMaterials) == 0 {
		Err(w, http.StatusConflict, "Batch tidak memiliki bahan yang dikeluarkan")
		return
	}
	seenOverrides := map[int64]bool{}
	for _, row := range issuedMaterials {
		issued, e := decimal.NewFromString(row.Issued)
		if e != nil || !issued.IsPositive() {
			Err(w, http.StatusConflict, "Jumlah bahan yang dikeluarkan belum lengkap")
			return
		}
		consumed := issued
		waste := decimal.Zero
		if row.MaterialID == basisMaterial && hasActualBasisMeasurement {
			if actualBasisBase.GreaterThan(issued) {
				Err(w, http.StatusConflict, "Basis aktual melebihi jumlah bahan acuan yang dikeluarkan ke batch")
				return
			}
			consumed = actualBasisBase
			// Any unconsumed amount is returned to stock by reconciliation.
			// It is not automatically labelled as sorting waste; waste is an
			// explicit optional correction when the operator confirms it.
			waste = decimal.Zero
		}
		if input, exists := overrides[row.MaterialID]; exists {
			seenOverrides[row.MaterialID] = true
			if strings.TrimSpace(input.ConsumedQuantity) != "" {
				consumed, e = parseQty(input.ConsumedQuantity, true)
				if e != nil {
					Err(w, http.StatusBadRequest, "Jumlah bahan terpakai tidak valid")
					return
				}
			}
			if strings.TrimSpace(input.WasteQuantity) != "" {
				waste, e = parseQty(input.WasteQuantity, true)
				if e != nil {
					Err(w, http.StatusBadRequest, "Jumlah bahan terbuang tidak valid")
					return
				}
			}
		}
		if err := reconcileBatchWIP(ctx, tx, c, id, row.MaterialID, row.BatchMaterialID, consumed, waste, manufacturingUserID(r)); err != nil {
			Err(w, http.StatusConflict, err.Error())
			return
		}
	}
	for materialID := range overrides {
		if !seenOverrides[materialID] {
			Err(w, http.StatusBadRequest, "Penyesuaian mengacu pada bahan yang tidak termasuk dalam batch")
			return
		}
	}
	var actualBasisValue interface{}
	if hasActualBasisMeasurement {
		actualBasisValue = decimalString(actualBasisBase)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_batches
		SET actual_basis_quantity_base=$1,bulk_good_output_g=$2,bulk_rejected_output_g=$3,bulk_crumb_output_g=$4,
		    status='COMPLETED_PENDING_QC',completed_at=NOW(),notes=CASE WHEN $5='' THEN notes ELSE notes || E'\\n' || $5 END,
		    updated_at=NOW()
		WHERE id=$6 AND business_id=$7 AND outlet_id=$8
	`, actualBasisValue, decimalString(good), decimalString(rejected), decimalString(crumb),
		strings.TrimSpace(req.Notes), id, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan hasil aktual batch")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Hasil batch gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_COMPLETE", "production_batch", id, "hasil aktual dicatat; menunggu QC")
	OK(w, map[string]interface{}{"completed": true, "status": "COMPLETED_PENDING_QC", "good_output_grams": decimalString(good),
		"rejected_output_grams": decimalString(rejected), "crumb_output_grams": decimalString(crumb)})
}

func ManufacturingReleaseBatch(w http.ResponseWriter, r *http.Request) {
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
		Err(w, http.StatusInternalServerError, "Tidak dapat merilis batch")
		return
	}
	defer tx.Rollback(ctx)
	var code, status string
	var productID int64
	var goodRaw string
	if err := tx.QueryRow(ctx, `
		SELECT batch_code,status,business_product_id,COALESCE(bulk_good_output_g,0)::text
		FROM production_batches WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&code, &status, &productID, &goodRaw); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	if status != "COMPLETED_PENDING_QC" && status != "QUALITY_HOLD" {
		Err(w, http.StatusConflict, "Batch belum selesai atau tidak dapat dirilis")
		return
	}
	good, _ := decimal.NewFromString(goodRaw)
	if !good.IsPositive() {
		Err(w, http.StatusConflict, "Tidak ada produk curah layak jual pada batch")
		return
	}
	checkRows, err := tx.Query(ctx, `
		SELECT DISTINCT ON(check_code) check_code,result
		FROM production_batch_checks WHERE batch_id=$1 AND outlet_id=$2
		ORDER BY check_code,checked_at DESC,id DESC
	`, id, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca hasil QC")
		return
	}
	latest := map[string]string{}
	for checkRows.Next() {
		var k, v string
		if err := checkRows.Scan(&k, &v); err != nil {
			checkRows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca hasil QC")
			return
		}
		latest[k] = v
	}
	checkRows.Close()
	for _, required := range productionRequiredChecks {
		if latest[required] != "PASS" {
			_, _ = tx.Exec(ctx, `UPDATE production_batches SET status='QUALITY_HOLD',updated_at=NOW() WHERE id=$1`, id)
			if err := tx.Commit(ctx); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal menyimpan status tahan mutu")
				return
			}
			Err(w, http.StatusConflict, "Batch ditahan: seluruh enam pemeriksaan harus memiliki hasil PASS terbaru")
			return
		}
	}
	var materialCost int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(ROUND(SUM((a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot)),0)::bigint
		FROM production_batch_material_allocations a WHERE a.batch_id=$1 AND a.business_id=$2
	`, id, c.BusinessID).Scan(&materialCost); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghitung biaya bahan batch")
		return
	}
	var conversionCost int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount),0)::bigint FROM production_batch_costs
		WHERE batch_id=$1 AND outlet_id=$2
	`, id, c.OutletID).Scan(&conversionCost); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghitung biaya proses batch")
		return
	}
	totalCost := materialCost + conversionCost
	costPerGram := decimal.NewFromInt(totalCost).Div(good)
	unitCostInt := decimal.NewFromInt(totalCost).Div(good).Round(0).IntPart()
	lotCode := fmt.Sprintf("BULK-%s", code)
	var lotID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO bulk_inventory_lots
		 (business_id,outlet_id,business_product_id,batch_id,lot_code,produced_qty_g,available_qty_g,
		  unit_cost_per_g,total_cost,status)
		VALUES($1,$2,$3,$4,$5,$6,$6,$7,$8,'AVAILABLE') RETURNING id
	`, c.BusinessID, c.OutletID, productID, id, lotCode, decimalString(good), decimalString(costPerGram), totalCost).Scan(&lotID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membuat lot produk curah")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE production_batches SET status='AVAILABLE_FOR_PACKAGING',material_cost=$1,conversion_cost=$2,
		  total_cost=$3,unit_cost=$4,bulk_unit_cost_per_g=$5,released_bulk_at=NOW(),released_at=NOW(),
		  released_by=$6,updated_at=NOW()
		WHERE id=$7 AND business_id=$8 AND outlet_id=$9
	`, materialCost, conversionCost, totalCost, unitCostInt, decimalString(costPerGram), manufacturingUserID(r), id, c.BusinessID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyelesaikan rilis batch")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Rilis produk curah gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_RELEASE", "bulk_inventory_lot", lotID, lotCode)
	manufacturingOKWithCostPolicy(w, r, c, map[string]interface{}{"status": "AVAILABLE_FOR_PACKAGING", "bulk_lot_id": lotID, "lot_code": lotCode,
		"good_output_grams": decimalString(good), "material_cost": materialCost, "conversion_cost": conversionCost,
		"total_cost": totalCost, "unit_cost_per_gram": decimalString(costPerGram)})
}

func nullableDecimal(known bool, value decimal.Decimal) interface{} {
	if !known {
		return nil
	}
	return decimalString(value)
}

func ManufacturingBatchDetailV2(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var batch struct {
		ID                  int64      `json:"id"`
		Code                string     `json:"batch_code"`
		Status              string     `json:"status"`
		RecipeID            int64      `json:"recipe_id"`
		RecipeName          string     `json:"recipe_name"`
		RecipeVersion       int        `json:"recipe_version"`
		ProductName         string     `json:"bulk_product_name"`
		BasisMaterialID     int64      `json:"basis_material_id"`
		BasisMaterial       string     `json:"basis_material_name"`
		BasisWeightBasis    string     `json:"basis_weight_basis"`
		PlannedQty          string     `json:"planned_basis_quantity"`
		PlannedUnit         string     `json:"planned_basis_unit_code"`
		PlannedBase         string     `json:"planned_basis_quantity_base"`
		ActualBase          *string    `json:"actual_basis_quantity_base"`
		Good                string     `json:"bulk_good_output_g"`
		Rejected            string     `json:"bulk_rejected_output_g"`
		Crumb               string     `json:"bulk_crumb_output_g"`
		MaterialCost        int64      `json:"material_cost"`
		ConversionCost      int64      `json:"conversion_cost"`
		TotalCost           int64      `json:"total_cost"`
		UnitCost            int64      `json:"unit_cost"`
		BulkUnitCostPerGram string     `json:"bulk_unit_cost_per_gram"`
		Notes               string     `json:"notes"`
		CreatedAt           time.Time  `json:"created_at"`
		StartedAt           *time.Time `json:"started_at"`
		CompletedAt         *time.Time `json:"completed_at"`
	}
	err = db.Pool.QueryRow(r.Context(), `
		SELECT b.id,b.batch_code,b.status,b.recipe_id,r.name,r.version,bp.name,b.basis_material_id,COALESCE(basis.name,''),r.basis_weight_basis,
		       b.planned_basis_quantity::text,b.planned_basis_unit_code,b.planned_basis_quantity_base::text,
		       b.actual_basis_quantity_base::text,COALESCE(b.bulk_good_output_g,0)::text,
		       COALESCE(b.bulk_rejected_output_g,0)::text,COALESCE(b.bulk_crumb_output_g,0)::text,
		       COALESCE(b.material_cost,0),COALESCE(b.conversion_cost,0),COALESCE(b.total_cost,0),
		       COALESCE(b.unit_cost,0),COALESCE(b.bulk_unit_cost_per_g,0)::text,
		       COALESCE(b.notes,''),b.created_at,b.started_at,b.completed_at
		FROM production_batches b JOIN production_recipes r ON r.id=b.recipe_id
		JOIN business_products bp ON bp.id=b.business_product_id
		LEFT JOIN raw_materials basis ON basis.id=b.basis_material_id AND basis.business_id=b.business_id
		WHERE b.id=$1 AND b.business_id=$2 AND b.outlet_id=$3
	`, id, c.BusinessID, c.OutletID).Scan(&batch.ID, &batch.Code, &batch.Status, &batch.RecipeID, &batch.RecipeName,
		&batch.RecipeVersion, &batch.ProductName, &batch.BasisMaterialID, &batch.BasisMaterial, &batch.BasisWeightBasis,
		&batch.PlannedQty, &batch.PlannedUnit, &batch.PlannedBase,
		&batch.ActualBase, &batch.Good, &batch.Rejected, &batch.Crumb, &batch.MaterialCost, &batch.ConversionCost,
		&batch.TotalCost, &batch.UnitCost, &batch.BulkUnitCostPerGram, &batch.Notes,
		&batch.CreatedAt, &batch.StartedAt, &batch.CompletedAt)
	if err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT bm.material_id,rm.name,bm.planned_qty_base::text,bm.issued_qty_base::text,
		       bm.actual_qty_base::text,bm.waste_qty_base::text,bm.returned_qty_base::text,rm.base_unit_code,bm.stage_code,
		       COALESCE(costs.total_cost,0),COALESCE(costs.unit_cost::text,'0'),COALESCE(costs.cost_available,FALSE)
		FROM production_batch_materials bm
		JOIN raw_materials rm ON rm.id=bm.material_id AND rm.business_id=bm.business_id
		LEFT JOIN LATERAL (
		  SELECT
		    ROUND(SUM((a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot))::bigint AS total_cost,
		    SUM((a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot)/NULLIF(SUM(a.consumed_qty+a.waste_qty),0) AS unit_cost,
		    COUNT(*)>0 AS cost_available
		  FROM production_batch_material_allocations a
		  WHERE a.batch_id=bm.batch_id AND a.batch_material_id=bm.id
		    AND a.material_id=bm.material_id AND a.business_id=bm.business_id AND a.outlet_id=bm.outlet_id
		) costs ON TRUE
		WHERE bm.batch_id=$1 AND bm.business_id=$2 AND bm.outlet_id=$3 ORDER BY rm.name
	`, id, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat rincian bahan batch")
		return
	}
	defer rows.Close()
	type material struct {
		ID            int64   `json:"material_id"`
		Name          string  `json:"name"`
		Planned       string  `json:"planned_qty"`
		Issued        string  `json:"issued_qty"`
		Actual        *string `json:"actual_qty"`
		Waste         string  `json:"waste_qty"`
		Returned      string  `json:"returned_qty"`
		Unit          string  `json:"base_unit_code"`
		Stage         string  `json:"stage_code"`
		TotalCost     int64   `json:"actual_cost"`
		UnitCost      string  `json:"unit_cost_snapshot"`
		CostAvailable bool    `json:"cost_available"`
	}
	materials := []material{}
	for rows.Next() {
		var m material
		if err := rows.Scan(&m.ID, &m.Name, &m.Planned, &m.Issued, &m.Actual, &m.Waste, &m.Returned, &m.Unit, &m.Stage,
			&m.TotalCost, &m.UnitCost, &m.CostAvailable); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca rincian bahan batch")
			return
		}
		materials = append(materials, m)
	}
	var calculation interface{}
	if batch.Status == "DRAFT" {
		plannedQty, parseErr := decimal.NewFromString(batch.PlannedQty)
		if parseErr == nil {
			preflight, calcErr := calculateManufacturingRecipe(r.Context(), c, batch.RecipeID, plannedQty, batch.PlannedUnit, true)
			if calcErr == nil {
				calculation = preflight
			}
		}
	}
	var yieldEstimate interface{}
	if batch.BasisWeightBasis == "DRY_SOYBEAN_INPUT" {
		basisGrams, basisErr := decimal.NewFromString(batch.PlannedBase)
		if basisErr != nil || !basisGrams.IsPositive() {
			Err(w, http.StatusInternalServerError, "Basis resep batch tidak valid untuk estimasi hasil")
			return
		}
		basisSource := "PLANNED_RECIPE_BASIS"
		if batch.ActualBase != nil {
			if actual, e := decimal.NewFromString(*batch.ActualBase); e == nil && actual.IsPositive() {
				basisGrams = actual
				basisSource = "MEASURED_CLEAN_DRY_SOYBEAN"
			}
		} else {
			var sortedRaw string
			e := db.Pool.QueryRow(r.Context(), `
				SELECT measured_value_base::text FROM production_batch_measurements
				WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3
				  AND measurement_code='SOYBEAN_DRY_SORTED'
				ORDER BY measured_at DESC,id DESC LIMIT 1
			`, id, c.BusinessID, c.OutletID).Scan(&sortedRaw)
			if e == nil {
				if actual, parse := decimal.NewFromString(sortedRaw); parse == nil && actual.IsPositive() {
					basisGrams = actual
					basisSource = "MEASURED_CLEAN_DRY_SOYBEAN"
				}
			} else if e != pgx.ErrNoRows {
				Err(w, http.StatusInternalServerError, "Gagal membaca basis timbang setelah sortasi")
				return
			}
		}

		var cookedMinRatioRaw, cookedMaxRatioRaw, bulkMinRatioRaw, bulkMaxRatioRaw, yieldSource, yieldNotes string
		profileErr := db.Pool.QueryRow(r.Context(), `
			SELECT expected_cooked_soybean_yield_min_ratio::text,
			       expected_cooked_soybean_yield_max_ratio::text,
			       expected_bulk_output_yield_min_ratio::text,
			       expected_bulk_output_yield_max_ratio::text,source_type,source_notes
			FROM production_recipe_yield_profiles
			WHERE recipe_id=$1 AND business_id=$2
		`, batch.RecipeID, c.BusinessID).Scan(&cookedMinRatioRaw, &cookedMaxRatioRaw, &bulkMinRatioRaw, &bulkMaxRatioRaw, &yieldSource, &yieldNotes)
		hasOwnerProfile := profileErr == nil
		if profileErr != nil && profileErr != pgx.ErrNoRows {
			Err(w, http.StatusInternalServerError, "Gagal membaca parameter estimasi hasil resep")
			return
		}

		var historicalSamples, measuredBasisSamples, plannedBasisProxySamples int
		var historicalMedian, historicalP25, historicalP75, historicalMin, historicalMax string
		if err := db.Pool.QueryRow(r.Context(), `
			SELECT COUNT(*)::int,
			       COUNT(*) FILTER (WHERE b.actual_basis_quantity_base>0)::int,
			       COUNT(*) FILTER (WHERE b.actual_basis_quantity_base IS NULL OR b.actual_basis_quantity_base<=0)::int,
			       COALESCE(PERCENTILE_CONT(0.50) WITHIN GROUP (ORDER BY (b.bulk_good_output_g/COALESCE(NULLIF(b.actual_basis_quantity_base,0),b.planned_basis_quantity_base))::double precision)::numeric(20,10)::text,'0'),
			       COALESCE(PERCENTILE_CONT(0.25) WITHIN GROUP (ORDER BY (b.bulk_good_output_g/COALESCE(NULLIF(b.actual_basis_quantity_base,0),b.planned_basis_quantity_base))::double precision)::numeric(20,10)::text,'0'),
			       COALESCE(PERCENTILE_CONT(0.75) WITHIN GROUP (ORDER BY (b.bulk_good_output_g/COALESCE(NULLIF(b.actual_basis_quantity_base,0),b.planned_basis_quantity_base))::double precision)::numeric(20,10)::text,'0'),
			       COALESCE(MIN(b.bulk_good_output_g/COALESCE(NULLIF(b.actual_basis_quantity_base,0),b.planned_basis_quantity_base))::numeric(20,10)::text,'0'),
			       COALESCE(MAX(b.bulk_good_output_g/COALESCE(NULLIF(b.actual_basis_quantity_base,0),b.planned_basis_quantity_base))::numeric(20,10)::text,'0')
			FROM production_batches b
			JOIN raw_materials rm ON rm.id=b.basis_material_id AND rm.business_id=b.business_id
			WHERE b.business_id=$1 AND b.outlet_id=$2 AND b.recipe_id=$3 AND b.id<>$4
			  AND b.status='AVAILABLE_FOR_PACKAGING'
			  AND b.bulk_good_output_g>0 AND COALESCE(NULLIF(b.actual_basis_quantity_base,0),b.planned_basis_quantity_base)>0
			  AND rm.unit_dimension='MASS' AND rm.base_unit_code='g'
		`, c.BusinessID, c.OutletID, batch.RecipeID, id).Scan(
			&historicalSamples, &measuredBasisSamples, &plannedBasisProxySamples,
			&historicalMedian, &historicalP25, &historicalP75, &historicalMin, &historicalMax); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menghitung estimasi dari batch historis")
			return
		}

		// Recipe ingredients added during preparation and up to fermentation are
		// included in the estimated pre-fermentation mix mass. All calculations
		// scale from the immutable recipe basis and never masquerade as measurements.
		var additionsPerRecipeRaw, recipeBasisRaw string
		if err := db.Pool.QueryRow(r.Context(), `
			SELECT COALESCE(SUM(ri.quantity_base),0)::text,r.basis_quantity_base::text
			FROM production_recipes r
			LEFT JOIN production_recipe_items ri ON ri.recipe_id=r.id AND ri.business_id=r.business_id
			LEFT JOIN raw_materials rm ON rm.id=ri.material_id AND rm.business_id=ri.business_id
			  AND rm.unit_dimension='MASS' AND rm.base_unit_code='g'
			WHERE r.id=$1 AND r.business_id=$2
			  AND ri.material_id IS NOT NULL AND ri.material_id<>r.basis_material_id
			  AND ri.stage_code IN ('PREPARATION','BEFORE_FERMENTATION')
			  AND rm.id IS NOT NULL
			GROUP BY r.id,r.basis_quantity_base
		`, batch.RecipeID, c.BusinessID).Scan(&additionsPerRecipeRaw, &recipeBasisRaw); err != nil && err != pgx.ErrNoRows {
			Err(w, http.StatusInternalServerError, "Gagal menghitung komposisi adonan resep")
			return
		}
		additionsPerRecipe := decimal.Zero
		recipeBasis := decimal.Zero
		if additionsPerRecipeRaw != "" {
			additionsPerRecipe, _ = decimal.NewFromString(additionsPerRecipeRaw)
		}
		if recipeBasisRaw != "" {
			recipeBasis, _ = decimal.NewFromString(recipeBasisRaw)
		}
		if recipeBasis.IsPositive() {
			additionsPerRecipe = additionsPerRecipe.Mul(basisGrams).Div(recipeBasis)
		}

		var cookedMin, cookedMax, bulkMin, bulkMax, estimatedMixMin, estimatedMixMax decimal.Decimal
		var ownerBulkMin, ownerBulkMax, estimated decimal.Decimal
		var source, confidence, rangeMethod string
		if hasOwnerProfile {
			cookedMinRatio, _ := decimal.NewFromString(cookedMinRatioRaw)
			cookedMaxRatio, _ := decimal.NewFromString(cookedMaxRatioRaw)
			bulkMinRatio, _ := decimal.NewFromString(bulkMinRatioRaw)
			bulkMaxRatio, _ := decimal.NewFromString(bulkMaxRatioRaw)
			cookedMin = cookedMinRatio.Mul(basisGrams).Round(3)
			cookedMax = cookedMaxRatio.Mul(basisGrams).Round(3)
			ownerBulkMin = bulkMinRatio.Mul(basisGrams).Round(3)
			ownerBulkMax = bulkMaxRatio.Mul(basisGrams).Round(3)
			bulkMin, bulkMax = ownerBulkMin, ownerBulkMax
			estimated = bulkMin.Add(bulkMax).Div(decimal.NewFromInt(2)).Round(3)
			estimatedMixMin = cookedMin.Add(additionsPerRecipe).Round(3)
			estimatedMixMax = cookedMax.Add(additionsPerRecipe).Round(3)
			source = yieldSource
			confidence = "Hipotesis pemilik · belum tervalidasi"
			rangeMethod = "Rentang estimasi resep per kg kedelai kering"
		}

		if historicalSamples >= 5 {
			medianRatio, _ := decimal.NewFromString(historicalMedian)
			p25Ratio, _ := decimal.NewFromString(historicalP25)
			p75Ratio, _ := decimal.NewFromString(historicalP75)
			bulkMin = p25Ratio.Mul(basisGrams).Round(3)
			bulkMax = p75Ratio.Mul(basisGrams).Round(3)
			estimated = medianRatio.Mul(basisGrams).Round(3)
			source = "HISTORICAL_BATCHES"
			confidence = "Berdasarkan minimal 5 batch lolos QC"
			rangeMethod = "Rentang historis kuartil 25–75"
		} else if !hasOwnerProfile && historicalSamples > 0 {
			medianRatio, _ := decimal.NewFromString(historicalMedian)
			minRatio, _ := decimal.NewFromString(historicalMin)
			maxRatio, _ := decimal.NewFromString(historicalMax)
			bulkMin = minRatio.Mul(basisGrams).Round(3)
			bulkMax = maxRatio.Mul(basisGrams).Round(3)
			estimated = medianRatio.Mul(basisGrams).Round(3)
			confidence = "Data historis awal · sampel masih terbatas"
			rangeMethod = "Rentang aktual minimum–maksimum"
			source = "HISTORICAL_BATCHES"
		} else if hasOwnerProfile && historicalSamples > 0 {
			confidence = "Hipotesis pemilik · dibandingkan dengan data historis awal"
		}

		if hasOwnerProfile || historicalSamples > 0 {
			basisMethod := "PLANNED_BASIS_PROXY"
			if basisSource == "MEASURED_CLEAN_DRY_SOYBEAN" {
				basisMethod = "MEASURED_SORTED_BASIS"
			}
			var cookedMinValue, cookedMaxValue, mixMinValue, mixMaxValue interface{}
			if hasOwnerProfile {
				cookedMinValue, cookedMaxValue = decimalString(cookedMin), decimalString(cookedMax)
				mixMinValue, mixMaxValue = decimalString(estimatedMixMin), decimalString(estimatedMixMax)
			}
			historicalBasisMethod := "MEASURED_AND_PLANNED_MIXED"
			if measuredBasisSamples == historicalSamples {
				historicalBasisMethod = "MEASURED_SORTED_BASIS"
			}
			if measuredBasisSamples == 0 {
				historicalBasisMethod = "PLANNED_BASIS_PROXY"
			}
			yieldEstimate = map[string]interface{}{
				"source": source, "source_notes": yieldNotes,
				"confidence_label": confidence, "range_method": rangeMethod,
				"sample_count": historicalSamples, "measured_basis_samples": measuredBasisSamples,
				"planned_basis_proxy_samples": plannedBasisProxySamples,
				"basis_method":                basisMethod, "historical_basis_method": historicalBasisMethod,
				"estimated_output_grams":                   decimalString(estimated),
				"range_min_output_grams":                   decimalString(bulkMin),
				"range_max_output_grams":                   decimalString(bulkMax),
				"owner_hypothesis_min_output_grams":        decimalString(ownerBulkMin),
				"owner_hypothesis_max_output_grams":        decimalString(ownerBulkMax),
				"expected_cooked_soybean_min_grams":        cookedMinValue,
				"expected_cooked_soybean_max_grams":        cookedMaxValue,
				"estimated_pre_fermentation_mix_min_grams": mixMinValue,
				"estimated_pre_fermentation_mix_max_grams": mixMaxValue,
				"basis_quantity_grams":                     decimalString(basisGrams),
				"basis_source":                             basisSource,
				"historical_median_output_grams": func() string {
					ratio, _ := decimal.NewFromString(historicalMedian)
					return decimalString(ratio.Mul(basisGrams).Round(3))
				}(),
			}
		}

	}
	costRows, err := db.Pool.Query(r.Context(), `
		SELECT category,description,amount,created_at
		FROM production_batch_costs
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3
		ORDER BY created_at,id
	`, id, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat biaya tambahan batch")
		return
	}
	defer costRows.Close()
	type batchCostItem struct {
		Category    string    `json:"category"`
		Description string    `json:"description"`
		AmountCost  int64     `json:"amount_cost"`
		CreatedAt   time.Time `json:"created_at"`
	}
	costItems := []batchCostItem{}
	for costRows.Next() {
		var item batchCostItem
		if err := costRows.Scan(&item.Category, &item.Description, &item.AmountCost, &item.CreatedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca biaya tambahan batch")
			return
		}
		costItems = append(costItems, item)
	}
	if err := costRows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca biaya tambahan batch")
		return
	}
	var wipMaterialCost int64
	if batch.Status == "IN_PROGRESS" {
		if err := db.Pool.QueryRow(r.Context(), `
			SELECT COALESCE(SUM(ROUND(a.issued_qty * a.unit_cost_snapshot)),0)::bigint
			FROM production_batch_material_allocations a
			WHERE a.batch_id=$1 AND a.business_id=$2 AND a.outlet_id=$3
		`, id, c.BusinessID, c.OutletID).Scan(&wipMaterialCost); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menghitung biaya bahan batch")
			return
		}
	}
	var bulkLot interface{}
	var bulkLotID int64
	var bulkLotCode, bulkLotAvailable, bulkLotStatus string
	err = db.Pool.QueryRow(r.Context(), `
		SELECT id,lot_code,available_qty_g::text,status
		FROM bulk_inventory_lots
		WHERE batch_id=$1 AND business_id=$2 AND outlet_id=$3
		ORDER BY id DESC LIMIT 1
	`, id, c.BusinessID, c.OutletID).Scan(&bulkLotID, &bulkLotCode, &bulkLotAvailable, &bulkLotStatus)
	if err != nil && err != pgx.ErrNoRows {
		Err(w, http.StatusInternalServerError, "Gagal memuat lot produk curah batch")
		return
	}
	if err == nil {
		bulkLot = map[string]interface{}{
			"id": bulkLotID, "lot_code": bulkLotCode,
			"available_grams": bulkLotAvailable, "status": bulkLotStatus,
		}
	}
	manufacturingOKWithCostPolicy(w, r, c, map[string]interface{}{
		"batch": batch, "materials": materials, "calculation": calculation,
		"yield_estimate":   yieldEstimate,
		"additional_costs": costItems, "issued_material_cost_estimate": wipMaterialCost,
		"bulk_lot": bulkLot,
	})
}

// -----------------------------------------------------------------------------
// Packaging profiles, BOM, packaging runs and finished-good stock lots.
// -----------------------------------------------------------------------------

type packagingProfileItemInput struct {
	MaterialID      int64  `json:"material_id"`
	ComponentType   string `json:"component_type"`
	QuantityPerPack string `json:"quantity_per_pack"`
	UnitCode        string `json:"unit_code"`
	Note            string `json:"note"`
}
type packagingProfileInput struct {
	Code                      string                      `json:"code"`
	Name                      string                      `json:"name"`
	SourceBusinessProductID   int64                       `json:"source_business_product_id"`
	PackagedBusinessProductID int64                       `json:"packaged_business_product_id"`
	PackageType               string                      `json:"package_type"`
	NetWeightGrams            string                      `json:"net_weight_grams"`
	Items                     []packagingProfileItemInput `json:"items"`
}

func ManufacturingCreatePackagingProfile(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req packagingProfileInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data profil kemasan tidak valid")
		return
	}
	req.Code = strings.TrimSpace(req.Code)
	req.Name = strings.TrimSpace(req.Name)
	req.PackageType = strings.TrimSpace(req.PackageType)
	netWeight, err := parseQty(req.NetWeightGrams, false)
	if err != nil || req.Code == "" || req.Name == "" || req.PackageType == "" ||
		req.SourceBusinessProductID <= 0 || req.PackagedBusinessProductID <= 0 || len(req.Items) == 0 || len(req.Items) > 50 {
		Err(w, http.StatusBadRequest, "Kode, nama, jenis kemasan, berat netto, produk sumber, produk kemasan, dan BOM wajib diisi")
		return
	}

	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat membuat profil kemasan")
		return
	}
	defer tx.Rollback(ctx)

	var sourceKind, packKind string
	if err := tx.QueryRow(ctx, `
		SELECT product_kind FROM business_products WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
	`, req.SourceBusinessProductID, c.BusinessID).Scan(&sourceKind); err != nil || sourceKind != "BULK" {
		Err(w, http.StatusBadRequest, "Produk sumber harus produk curah pada bisnis ini")
		return
	}
	if err := tx.QueryRow(ctx, `
		SELECT product_kind FROM business_products WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
	`, req.PackagedBusinessProductID, c.BusinessID).Scan(&packKind); err != nil || packKind != "PACKAGED" {
		Err(w, http.StatusBadRequest, "Produk hasil harus produk kemasan pada bisnis ini")
		return
	}

	type normalizedProfileItem struct {
		MaterialID int64
		Type       string
		Quantity   decimal.Decimal
		BaseUnit   string
		Note       string
	}
	items := make([]normalizedProfileItem, 0, len(req.Items))
	seen := make(map[int64]bool, len(req.Items))
	bulkProductQty := netWeight
	for _, input := range req.Items {
		if input.MaterialID <= 0 || seen[input.MaterialID] || strings.TrimSpace(input.UnitCode) == "" {
			Err(w, http.StatusBadRequest, "BOM kemasan tidak valid atau memiliki bahan berulang")
			return
		}
		seen[input.MaterialID] = true
		qty, e := parseQty(input.QuantityPerPack, false)
		if e != nil {
			Err(w, http.StatusBadRequest, "Jumlah bahan pada BOM tidak valid")
			return
		}
		componentType := strings.ToUpper(strings.TrimSpace(input.ComponentType))
		if componentType == "" {
			componentType = "PACKAGING_COMPONENT"
		}
		if componentType != "PRODUCT_INGREDIENT" && componentType != "PACKAGING_COMPONENT" {
			Err(w, http.StatusBadRequest, "Jenis komponen BOM tidak valid")
			return
		}
		unit, e := resolveMaterialUnit(ctx, tx, c.BusinessID, input.MaterialID, strings.TrimSpace(input.UnitCode))
		if e != nil {
			Err(w, http.StatusBadRequest, e.Error())
			return
		}
		var baseUnit, dimension string
		var packaging bool
		if err := tx.QueryRow(ctx, `
			SELECT base_unit_code,unit_dimension,is_packaging_material FROM raw_materials
			WHERE id=$1 AND business_id=$2 AND is_active=TRUE
		`, input.MaterialID, c.BusinessID).Scan(&baseUnit, &dimension, &packaging); err != nil {
			Err(w, http.StatusBadRequest, "Bahan BOM tidak ditemukan atau nonaktif")
			return
		}
		if unit.BaseUnit != baseUnit || unit.Dimension != dimension {
			Err(w, http.StatusBadRequest, "Satuan BOM tidak cocok dengan master bahan")
			return
		}
		baseQty := qty.Mul(unit.Factor)
		switch componentType {
		case "PACKAGING_COMPONENT":
			if !packaging {
				Err(w, http.StatusBadRequest, "Komponen kemasan harus ditandai sebagai bahan kemasan pada master bahan")
				return
			}
		case "PRODUCT_INGREDIENT":
			if packaging || dimension != "MASS" || strings.ToLower(baseUnit) != "g" {
				Err(w, http.StatusBadRequest, "Bahan isi seperti bumbu harus berupa bahan non-kemasan dengan satuan dasar gram")
				return
			}
			bulkProductQty = bulkProductQty.Sub(baseQty)
		}
		items = append(items, normalizedProfileItem{
			MaterialID: input.MaterialID, Type: componentType, Quantity: baseQty,
			BaseUnit: baseUnit, Note: strings.TrimSpace(input.Note),
		})
	}
	if !bulkProductQty.IsPositive() {
		Err(w, http.StatusBadRequest, "Total bumbu/bahan isi harus lebih kecil dari berat netto kemasan")
		return
	}

	var version int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version),0)+1 FROM packaging_profiles WHERE business_id=$1 AND code=$2
	`, c.BusinessID, req.Code).Scan(&version); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menentukan versi profil kemasan")
		return
	}
	var profileID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO packaging_profiles
		 (business_id,code,name,source_business_product_id,packaged_business_product_id,
		  package_type,net_weight_g,bulk_product_qty_per_pack_g,version,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id
	`, c.BusinessID, req.Code, req.Name, req.SourceBusinessProductID, req.PackagedBusinessProductID,
		req.PackageType, decimalString(netWeight), decimalString(bulkProductQty), version, manufacturingUserID(r)).Scan(&profileID); err != nil {
		Err(w, http.StatusConflict, "Profil kemasan gagal dibuat. Periksa kode profil.")
		return
	}
	for _, item := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO packaging_profile_items
			 (business_id,profile_id,material_id,component_type,quantity_per_pack_base,unit_code,note)
			VALUES($1,$2,$3,$4,$5,$6,$7)
		`, c.BusinessID, profileID, item.MaterialID, item.Type, decimalString(item.Quantity), item.BaseUnit, item.Note); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan bahan BOM")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Profil kemasan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_PROFILE_CREATE", "packaging_profile", profileID, req.Name)
	Created(w, map[string]interface{}{
		"id": profileID, "version": version, "status": "ACTIVE",
		"net_weight_grams":                     decimalString(netWeight),
		"bulk_product_quantity_per_pack_grams": decimalString(bulkProductQty),
	})
}

func ManufacturingListPackagingProfiles(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT p.id,p.code,p.name,p.source_business_product_id,s.name,
		       p.packaged_business_product_id,d.name,p.package_type,p.net_weight_g::text,
		       p.bulk_product_qty_per_pack_g::text,p.version,p.is_active,
		       (current_map.product_id IS NOT NULL) AS is_current,
		       COALESCE(current_map.product_id,historical.product_id,current_sku.product_id),
		       COALESCE(pos.sku,''),COALESCE(pos.price,0),COALESCE(pos.min_stock,0)
		FROM packaging_profiles p
		JOIN business_products s ON s.id=p.source_business_product_id
		JOIN business_products d ON d.id=p.packaged_business_product_id
		LEFT JOIN packaging_profile_outlets current_map ON current_map.profile_id=p.id
		  AND current_map.business_id=p.business_id AND current_map.outlet_id=$2 AND current_map.is_active=TRUE
		LEFT JOIN LATERAL (
		  SELECT pr.product_id FROM packaging_runs pr
		  WHERE pr.profile_id=p.id AND pr.business_id=p.business_id AND pr.outlet_id=$2
		  ORDER BY pr.created_at DESC,pr.id DESC LIMIT 1
		) historical ON TRUE
		LEFT JOIN LATERAL (
		  SELECT mapped_outlet.product_id
		  FROM packaging_profiles mapped_profile
		  JOIN packaging_profile_outlets mapped_outlet ON mapped_outlet.profile_id=mapped_profile.id
		    AND mapped_outlet.business_id=mapped_profile.business_id
		    AND mapped_outlet.outlet_id=$2 AND mapped_outlet.is_active=TRUE
		  WHERE mapped_profile.business_id=p.business_id
		    AND mapped_profile.code=p.code
		    AND mapped_profile.packaged_business_product_id=p.packaged_business_product_id
		    AND mapped_profile.is_active=TRUE
		  ORDER BY mapped_profile.version DESC LIMIT 1
		) current_sku ON TRUE
		LEFT JOIN products pos ON pos.id=COALESCE(current_map.product_id,historical.product_id,current_sku.product_id) AND pos.outlet_id=$2
		WHERE p.business_id=$1 AND (current_map.product_id IS NOT NULL OR historical.product_id IS NOT NULL OR current_sku.product_id IS NOT NULL)
		ORDER BY (current_map.product_id IS NOT NULL) DESC,p.is_active DESC,p.name,p.version DESC
	`, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat konfigurasi kemasan")
		return
	}
	defer rows.Close()
	type item struct {
		ID           int64                    `json:"id"`
		Code         string                   `json:"code"`
		Name         string                   `json:"name"`
		SourceID     int64                    `json:"source_business_product_id"`
		SourceName   string                   `json:"source_product_name"`
		PackagedID   int64                    `json:"packaged_business_product_id"`
		PackagedName string                   `json:"packaged_product_name"`
		PackageType  string                   `json:"package_type"`
		NetWeight    string                   `json:"net_weight_grams"`
		BulkPerPack  string                   `json:"bulk_product_quantity_per_pack_grams"`
		Version      int                      `json:"version"`
		Active       bool                     `json:"is_active"`
		Current      bool                     `json:"is_current"`
		ProductID    int64                    `json:"product_id"`
		SKU          string                   `json:"sku"`
		SellingPrice int64                    `json:"selling_price"`
		MinStock     int                      `json:"min_stock"`
		Items        []map[string]interface{} `json:"items"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		x.Items = []map[string]interface{}{}
		if err := rows.Scan(&x.ID, &x.Code, &x.Name, &x.SourceID, &x.SourceName,
			&x.PackagedID, &x.PackagedName, &x.PackageType, &x.NetWeight, &x.BulkPerPack,
			&x.Version, &x.Active, &x.Current, &x.ProductID, &x.SKU, &x.SellingPrice, &x.MinStock); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca konfigurasi kemasan")
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca konfigurasi kemasan")
		return
	}
	for i := range items {
		itemRows, e := db.Pool.Query(r.Context(), `
			SELECT pi.material_id,rm.name,pi.component_type,pi.quantity_per_pack_base::text,rm.base_unit_code,pi.note
			FROM packaging_profile_items pi
			JOIN raw_materials rm ON rm.id=pi.material_id AND rm.business_id=pi.business_id
			WHERE pi.profile_id=$1 AND pi.business_id=$2
			ORDER BY pi.component_type,rm.name
		`, items[i].ID, c.BusinessID)
		if e != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca BOM kemasan")
			return
		}
		for itemRows.Next() {
			var id int64
			var name, componentType, qty, unit, note string
			if e := itemRows.Scan(&id, &name, &componentType, &qty, &unit, &note); e != nil {
				itemRows.Close()
				Err(w, http.StatusInternalServerError, "Gagal membaca BOM kemasan")
				return
			}
			items[i].Items = append(items[i].Items, map[string]interface{}{
				"material_id": id, "name": name, "component_type": componentType,
				"quantity_per_pack": qty, "base_unit_code": unit, "note": note,
			})
		}
		itemRows.Close()
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

type packagingOutletMapInput struct {
	ProductID    int64  `json:"product_id"`
	SKU          string `json:"sku"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	SellingPrice int64  `json:"selling_price"`
	MinStock     int    `json:"min_stock"`
}

func ManufacturingMapPackagingProfileOutlet(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	profileID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || profileID <= 0 {
		Err(w, http.StatusBadRequest, "ID profil kemasan tidak valid")
		return
	}
	var req packagingOutletMapInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data pemetaan outlet tidak valid")
		return
	}
	var packagedBusinessProductID int64
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT packaged_business_product_id FROM packaging_profiles
		WHERE id=$1 AND business_id=$2 AND is_active=TRUE
	`, profileID, c.BusinessID).Scan(&packagedBusinessProductID); err != nil {
		Err(w, http.StatusNotFound, "Profil kemasan tidak ditemukan")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memetakan produk outlet")
		return
	}
	defer tx.Rollback(ctx)
	productID := req.ProductID
	if productID > 0 {
		var bpID int64
		if err := tx.QueryRow(ctx, `
			SELECT business_product_id FROM products WHERE id=$1 AND outlet_id=$2 AND is_active=TRUE FOR UPDATE
		`, productID, c.OutletID).Scan(&bpID); err != nil || bpID != packagedBusinessProductID {
			Err(w, http.StatusBadRequest, "Produk POS tidak cocok dengan produk kemasan bisnis")
			return
		}
	} else {
		req.SKU = strings.TrimSpace(req.SKU)
		req.Name = strings.TrimSpace(req.Name)
		if req.SKU == "" || req.Name == "" || req.SellingPrice < 0 {
			Err(w, http.StatusBadRequest, "SKU, nama produk, dan harga jual wajib diisi")
			return
		}
		if req.MinStock < 0 {
			Err(w, http.StatusBadRequest, "Batas stok minimum tidak boleh negatif")
			return
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO products(name,sku,category,price,cost,stock,min_stock,unit,outlet_id,business_product_id)
			VALUES($1,NULLIF($2,''),COALESCE(NULLIF($3,''),'Produk kemasan'),$4,0,0,$5,'pcs',$6,$7)
			RETURNING id
		`, req.Name, req.SKU, req.Category, req.SellingPrice, req.MinStock, c.OutletID, packagedBusinessProductID).Scan(&productID); err != nil {
			Err(w, http.StatusConflict, "Produk POS gagal dibuat. Periksa SKU.")
			return
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO packaging_profile_outlets(business_id,profile_id,outlet_id,product_id)
		VALUES($1,$2,$3,$4)
	`, c.BusinessID, profileID, c.OutletID, productID); err != nil {
		Err(w, http.StatusConflict, "Profil ini sudah dipetakan atau produk sudah digunakan oleh profil lain")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products SET packaging_profile_id=$1,business_product_id=$2
		WHERE id=$3 AND outlet_id=$4
	`, profileID, packagedBusinessProductID, productID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghubungkan produk POS ke profil kemasan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pemetaan produk gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_PROFILE_MAP", "product", productID, "profil "+strconv.FormatInt(profileID, 10))
	Created(w, map[string]interface{}{"profile_id": profileID, "product_id": productID, "outlet_id": c.OutletID})
}

type packagingRunCreateInput struct {
	BulkLotID       int64  `json:"bulk_lot_id"`
	ProfileID       int64  `json:"profile_id"`
	TargetPackCount int    `json:"target_pack_count"`
	Notes           string `json:"notes"`
}

func ManufacturingCreatePackagingRun(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req packagingRunCreateInput
	if Decode(r, &req) != nil || req.BulkLotID <= 0 || req.ProfileID <= 0 || req.TargetPackCount <= 0 || req.TargetPackCount > 1000000 {
		Err(w, http.StatusBadRequest, "Lot produk curah, profil kemasan, dan jumlah kemasan wajib dipilih")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat membuat rencana pengemasan")
		return
	}
	defer tx.Rollback(ctx)
	var sourceProductID int64
	var bulkPerPackRaw string
	var packedBusinessProductID int64
	if err := tx.QueryRow(ctx, `
		SELECT source_business_product_id,bulk_product_qty_per_pack_g::text,packaged_business_product_id
		FROM packaging_profiles WHERE id=$1 AND business_id=$2 AND is_active=TRUE FOR SHARE
	`, req.ProfileID, c.BusinessID).Scan(&sourceProductID, &bulkPerPackRaw, &packedBusinessProductID); err != nil {
		Err(w, http.StatusNotFound, "Profil kemasan tidak ditemukan")
		return
	}
	var bulkProductID int64
	var bulkAvailableRaw, bulkReservedRaw string
	if err := tx.QueryRow(ctx, `
		SELECT business_product_id,available_qty_g::text,reserved_qty_g::text
		FROM bulk_inventory_lots WHERE id=$1 AND business_id=$2 AND outlet_id=$3 AND status='AVAILABLE' FOR UPDATE
	`, req.BulkLotID, c.BusinessID, c.OutletID).Scan(&bulkProductID, &bulkAvailableRaw, &bulkReservedRaw); err != nil || bulkProductID != sourceProductID {
		Err(w, http.StatusBadRequest, "Lot curah tidak cocok dengan profil kemasan atau tidak tersedia di outlet")
		return
	}
	bulkPerPack, _ := decimal.NewFromString(bulkPerPackRaw)
	plannedBulk := bulkPerPack.Mul(decimal.NewFromInt(int64(req.TargetPackCount)))
	bulkAvailable, _ := decimal.NewFromString(bulkAvailableRaw)
	bulkReserved, _ := decimal.NewFromString(bulkReservedRaw)
	if bulkAvailable.Sub(bulkReserved).LessThan(plannedBulk) {
		Err(w, http.StatusConflict, "Stok produk curah tidak cukup untuk jumlah kemasan yang direncanakan")
		return
	}
	var productID int64
	if err := tx.QueryRow(ctx, `
		SELECT product_id FROM packaging_profile_outlets
		WHERE profile_id=$1 AND outlet_id=$2 AND business_id=$3 AND is_active=TRUE
	`, req.ProfileID, c.OutletID, c.BusinessID).Scan(&productID); err != nil {
		Err(w, http.StatusConflict, "Profil kemasan belum dipetakan ke produk POS outlet ini")
		return
	}
	code := fmt.Sprintf("PACK-%d-%s", c.OutletID, time.Now().Format("20060102-150405.000000"))
	var runID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO packaging_runs
		 (business_id,outlet_id,run_code,bulk_lot_id,profile_id,product_id,target_pack_count,planned_bulk_qty_g,notes,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id
	`, c.BusinessID, c.OutletID, code, req.BulkLotID, req.ProfileID, productID, req.TargetPackCount,
		decimalString(plannedBulk), strings.TrimSpace(req.Notes), manufacturingUserID(r)).Scan(&runID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membuat draft pengemasan")
		return
	}
	itemRows, err := tx.Query(ctx, `
		SELECT material_id,quantity_per_pack_base::text,unit_code
		FROM packaging_profile_items WHERE profile_id=$1 AND business_id=$2 ORDER BY material_id
	`, req.ProfileID, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca BOM kemasan")
		return
	}
	type packLine struct {
		ID        int64
		Qty, Unit string
	}
	lines := []packLine{}
	for itemRows.Next() {
		var x packLine
		if err := itemRows.Scan(&x.ID, &x.Qty, &x.Unit); err != nil {
			itemRows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca BOM kemasan")
			return
		}
		lines = append(lines, x)
	}
	itemRows.Close()
	for _, line := range lines {
		perPack, _ := decimal.NewFromString(line.Qty)
		planned := perPack.Mul(decimal.NewFromInt(int64(req.TargetPackCount)))
		if _, err := tx.Exec(ctx, `
			INSERT INTO packaging_run_materials
			 (business_id,outlet_id,packaging_run_id,material_id,planned_qty_base,unit_code)
			VALUES($1,$2,$3,$4,$5,$6)
		`, c.BusinessID, c.OutletID, runID, line.ID, decimalString(planned), line.Unit); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan kebutuhan bahan kemasan")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Draft pengemasan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_RUN_CREATE", "packaging_run", runID, code)
	Created(w, map[string]interface{}{"id": runID, "run_code": code, "status": "DRAFT", "planned_bulk_grams": decimalString(plannedBulk),
		"target_pack_count": req.TargetPackCount})
}

func manufacturingIssuePackagingToWIP(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	runID, runMaterialID, materialID int64, qty decimal.Decimal, userID int64) error {
	if !qty.IsPositive() {
		return fmt.Errorf("jumlah bahan kemasan tidak valid")
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, c.BusinessID, c.OutletID, c.RawLocID, materialID); err != nil {
		return err
	}
	var onHandRaw, reservedRaw string
	if err := tx.QueryRow(ctx, `
		SELECT on_hand_qty::text,reserved_qty::text FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=$2 AND material_id=$3 FOR UPDATE
	`, c.OutletID, c.RawLocID, materialID).Scan(&onHandRaw, &reservedRaw); err != nil {
		return err
	}
	onHand, _ := decimal.NewFromString(onHandRaw)
	reserved, _ := decimal.NewFromString(reservedRaw)
	if onHand.Sub(reserved).LessThan(qty) {
		return fmt.Errorf("stok bahan kemasan ID %d tidak mencukupi", materialID)
	}
	rows, err := tx.Query(ctx, `
		SELECT id,lot_code,COALESCE(supplier_name,''),COALESCE(supplier_lot_code,''),on_hand_qty::text,unit_cost::text
		FROM material_lots WHERE business_id=$1 AND outlet_id=$2 AND material_id=$3 AND location_id=$4 AND on_hand_qty>0
		ORDER BY expires_at ASC NULLS LAST,received_at,id FOR UPDATE
	`, c.BusinessID, c.OutletID, materialID, c.RawLocID)
	if err != nil {
		return err
	}
	type sourceLot struct {
		ID                                     int64
		Code, Supplier, SupplierLot, Qty, Cost string
	}
	lots := []sourceLot{}
	for rows.Next() {
		var x sourceLot
		if err := rows.Scan(&x.ID, &x.Code, &x.Supplier, &x.SupplierLot, &x.Qty, &x.Cost); err != nil {
			rows.Close()
			return err
		}
		lots = append(lots, x)
	}
	rows.Close()
	need := qty
	for _, lot := range lots {
		if need.IsZero() {
			break
		}
		avail, _ := decimal.NewFromString(lot.Qty)
		cost, _ := decimal.NewFromString(lot.Cost)
		portion := decimal.Min(avail, need)
		if !portion.IsPositive() {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE material_lots SET on_hand_qty=on_hand_qty-$1 WHERE id=$2`, decimalString(portion), lot.ID); err != nil {
			return err
		}
		wipCode := fmt.Sprintf("WIP-PACK-%d-%d-%d", runID, materialID, lot.ID)
		var wipLotID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO material_lots
			 (business_id,outlet_id,material_id,location_id,lot_code,supplier_name,supplier_lot_code,
			  received_qty,on_hand_qty,unit_cost,parent_lot_id,note,created_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$10,$11,$12) RETURNING id
		`, c.BusinessID, c.OutletID, materialID, c.WIPLocID, wipCode, lot.Supplier, lot.Code,
			decimalString(portion), decimalString(cost), lot.ID, "WIP untuk pengemasan", userID).Scan(&wipLotID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO packaging_run_material_allocations
			 (business_id,outlet_id,packaging_run_id,run_material_id,material_id,material_lot_id,
			  source_location_id,wip_location_id,issued_qty,unit_cost_snapshot)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		`, c.BusinessID, c.OutletID, runID, runMaterialID, materialID, wipLotID, c.RawLocID, c.WIPLocID,
			decimalString(portion), decimalString(cost)); err != nil {
			return err
		}
		need = need.Sub(portion)
	}
	if need.IsPositive() {
		return fmt.Errorf("lot stok bahan kemasan kurang %s", decimalString(need))
	}
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=on_hand_qty-$1,updated_at=NOW()
		WHERE outlet_id=$2 AND location_id=$3 AND material_id=$4 AND on_hand_qty-reserved_qty >= $1
	`, decimalString(qty), c.OutletID, c.RawLocID, materialID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, c.BusinessID, c.OutletID, c.WIPLocID, materialID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=on_hand_qty+$1,updated_at=NOW()
		WHERE outlet_id=$2 AND location_id=$3 AND material_id=$4
	`, decimalString(qty), c.OutletID, c.WIPLocID, materialID); err != nil {
		return err
	}
	return manufacturingAddMovement(ctx, tx, c, materialID, c.RawLocID, c.WIPLocID, 0, "PACKAGING_ISSUE", qty, decimal.Zero, 0,
		"PACKAGING_RUN", runID, "Pengeluaran bahan kemasan", "", userID)
}

func ManufacturingStartPackagingRun(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID pengemasan tidak valid")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai pengemasan")
		return
	}
	defer tx.Rollback(ctx)
	var status, plannedRaw string
	var bulkLotID int64
	if err := tx.QueryRow(ctx, `
		SELECT status,planned_bulk_qty_g::text,bulk_lot_id FROM packaging_runs
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&status, &plannedRaw, &bulkLotID); err != nil {
		Err(w, http.StatusNotFound, "Rencana pengemasan tidak ditemukan")
		return
	}
	if status != "DRAFT" {
		Err(w, http.StatusConflict, "Pengemasan hanya dapat dimulai dari Draft")
		return
	}
	planned, _ := decimal.NewFromString(plannedRaw)
	var availableRaw, reservedRaw string
	if err := tx.QueryRow(ctx, `
		SELECT available_qty_g::text,reserved_qty_g::text FROM bulk_inventory_lots
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 AND status='AVAILABLE' FOR UPDATE
	`, bulkLotID, c.BusinessID, c.OutletID).Scan(&availableRaw, &reservedRaw); err != nil {
		Err(w, http.StatusNotFound, "Lot curah tidak tersedia")
		return
	}
	available, _ := decimal.NewFromString(availableRaw)
	reserved, _ := decimal.NewFromString(reservedRaw)
	if available.Sub(reserved).LessThan(planned) {
		Err(w, http.StatusConflict, "Stok curah tidak cukup untuk pengemasan")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE bulk_inventory_lots SET reserved_qty_g=reserved_qty_g+$1 WHERE id=$2
	`, decimalString(planned), bulkLotID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mencadangkan stok curah")
		return
	}
	rows, err := tx.Query(ctx, `
		SELECT id,material_id,planned_qty_base::text
		FROM packaging_run_materials WHERE packaging_run_id=$1 AND business_id=$2 ORDER BY material_id
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat kebutuhan bahan kemasan")
		return
	}
	type line struct {
		ID, MaterialID int64
		Qty            string
	}
	lines := []line{}
	for rows.Next() {
		var x line
		if err := rows.Scan(&x.ID, &x.MaterialID, &x.Qty); err != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca kebutuhan bahan kemasan")
			return
		}
		lines = append(lines, x)
	}
	rows.Close()
	for _, line := range lines {
		qty, _ := decimal.NewFromString(line.Qty)
		if err := manufacturingIssuePackagingToWIP(ctx, tx, c, id, line.ID, line.MaterialID, qty, manufacturingUserID(r)); err != nil {
			Err(w, http.StatusConflict, err.Error())
			return
		}
		if _, err := tx.Exec(ctx, `
			UPDATE packaging_run_materials SET issued_qty_base=$1 WHERE id=$2
		`, decimalString(qty), line.ID); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan pengeluaran kemasan")
			return
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE packaging_runs SET status='IN_PROGRESS',issued_bulk_qty_g=$1,started_at=NOW(),updated_at=NOW()
		WHERE id=$2
	`, decimalString(planned), id); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memulai pengemasan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pengeluaran bahan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_RUN_START", "packaging_run", id, "pengemasan dimulai")
	OK(w, map[string]interface{}{"started": true, "status": "IN_PROGRESS", "issued_bulk_grams": decimalString(planned)})
}

type packagingRunActualMaterial struct {
	MaterialID       int64  `json:"material_id"`
	ConsumedQuantity string `json:"consumed_quantity"`
	WasteQuantity    string `json:"waste_quantity"`
}
type packagingRunCompleteInput struct {
	ActualBulkUsedGrams string                       `json:"actual_bulk_used_grams"`
	GoodPackCount       int                          `json:"good_pack_count"`
	RejectedPackCount   int                          `json:"rejected_pack_count"`
	Materials           []packagingRunActualMaterial `json:"materials"`
	Notes               string                       `json:"notes"`
}

func reconcilePackagingWIP(ctx context.Context, tx pgx.Tx, c *manufacturingContext, runID, materialID, runMaterialID int64,
	consumed, waste decimal.Decimal, userID int64) error {
	rows, err := tx.Query(ctx, `
		SELECT a.id,a.material_lot_id,a.issued_qty::text,a.unit_cost_snapshot::text,
		       ml.lot_code,ml.supplier_name,ml.supplier_lot_code
		FROM packaging_run_material_allocations a JOIN material_lots ml ON ml.id=a.material_lot_id
		WHERE a.packaging_run_id=$1 AND a.material_id=$2 AND a.run_material_id=$3
		ORDER BY a.id FOR UPDATE OF a,ml
	`, runID, materialID, runMaterialID)
	if err != nil {
		return err
	}
	type alloc struct {
		ID, WIPLot                                int64
		Issued, Cost, Code, Supplier, SupplierLot string
	}
	allocs := []alloc{}
	var issuedTotal decimal.Decimal
	for rows.Next() {
		var x alloc
		if err := rows.Scan(&x.ID, &x.WIPLot, &x.Issued, &x.Cost, &x.Code, &x.Supplier, &x.SupplierLot); err != nil {
			rows.Close()
			return err
		}
		q, _ := decimal.NewFromString(x.Issued)
		issuedTotal = issuedTotal.Add(q)
		allocs = append(allocs, x)
	}
	rows.Close()
	needed := consumed.Add(waste)
	if len(allocs) == 0 || needed.GreaterThan(issuedTotal) {
		return fmt.Errorf("pemakaian bahan kemasan ID %d melebihi stok yang dikeluarkan", materialID)
	}
	consumeRemain := consumed
	wasteRemain := waste
	var returnedTotal decimal.Decimal
	for _, a := range allocs {
		issued, _ := decimal.NewFromString(a.Issued)
		cost, _ := decimal.NewFromString(a.Cost)
		consumePart := decimal.Min(issued, consumeRemain)
		consumeRemain = consumeRemain.Sub(consumePart)
		wastePart := decimal.Min(issued.Sub(consumePart), wasteRemain)
		wasteRemain = wasteRemain.Sub(wastePart)
		returned := issued.Sub(consumePart).Sub(wastePart)
		returnedTotal = returnedTotal.Add(returned)
		if _, err := tx.Exec(ctx, `
			UPDATE packaging_run_material_allocations SET consumed_qty=$1,returned_qty=$2,waste_qty=$3 WHERE id=$4
		`, decimalString(consumePart), decimalString(returned), decimalString(wastePart), a.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE material_lots SET on_hand_qty=0 WHERE id=$1`, a.WIPLot); err != nil {
			return err
		}
		if consumePart.IsPositive() {
			if err := manufacturingAddMovement(ctx, tx, c, materialID, c.WIPLocID, 0, a.WIPLot, "CONSUME", consumePart, cost,
				consumePart.Mul(cost).Round(0).IntPart(), "PACKAGING_RUN", runID, "Bahan kemasan digunakan", "", userID); err != nil {
				return err
			}
		}
		if wastePart.IsPositive() {
			if err := manufacturingAddMovement(ctx, tx, c, materialID, c.WIPLocID, 0, a.WIPLot, "WASTE", wastePart, cost,
				wastePart.Mul(cost).Round(0).IntPart(), "PACKAGING_RUN", runID, "Bahan kemasan rusak atau terbuang", "", userID); err != nil {
				return err
			}
		}
		if returned.IsPositive() {
			var srcLocation int64
			if err := tx.QueryRow(ctx, `
				SELECT source_location_id FROM packaging_run_material_allocations WHERE id=$1
			`, a.ID).Scan(&srcLocation); err != nil {
				return err
			}
			code := fmt.Sprintf("RET-PACK-%d-%d", runID, a.ID)
			var lotID int64
			if err := tx.QueryRow(ctx, `
				INSERT INTO material_lots
				 (business_id,outlet_id,material_id,location_id,lot_code,supplier_name,supplier_lot_code,
				  received_qty,on_hand_qty,unit_cost,parent_lot_id,note,created_by)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,
				  (SELECT parent_lot_id FROM material_lots WHERE id=$10),
				  'Sisa bahan kemasan dikembalikan', $11) RETURNING id
			`, c.BusinessID, c.OutletID, materialID, srcLocation, code, a.Supplier, a.SupplierLot,
				decimalString(returned), decimalString(cost), a.WIPLot, userID).Scan(&lotID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE material_stock_balances SET on_hand_qty=on_hand_qty+$1,updated_at=NOW()
				WHERE outlet_id=$2 AND location_id=$3 AND material_id=$4
			`, decimalString(returned), c.OutletID, srcLocation, materialID); err != nil {
				return err
			}
			if err := manufacturingAddMovement(ctx, tx, c, materialID, c.WIPLocID, srcLocation, lotID, "RETURN_FROM_BATCH", returned, cost,
				returned.Mul(cost).Round(0).IntPart(), "PACKAGING_RUN", runID, "Sisa bahan kemasan dikembalikan", "", userID); err != nil {
				return err
			}
		}
	}
	if consumeRemain.IsPositive() || wasteRemain.IsPositive() {
		return fmt.Errorf("alokasi bahan kemasan tidak konsisten")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE material_stock_balances SET on_hand_qty=on_hand_qty-$1,updated_at=NOW()
		WHERE outlet_id=$2 AND location_id=$3 AND material_id=$4 AND on_hand_qty >= $1
	`, decimalString(issuedTotal), c.OutletID, c.WIPLocID, materialID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE packaging_run_materials SET actual_qty_base=$1,waste_qty_base=$2 WHERE id=$3
	`, decimalString(needed), decimalString(waste), runMaterialID)
	_ = returnedTotal
	return err
}

func ManufacturingCompletePackagingRun(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID pengemasan tidak valid")
		return
	}
	var req packagingRunCompleteInput
	if Decode(r, &req) != nil || req.GoodPackCount < 0 || req.RejectedPackCount < 0 ||
		req.GoodPackCount+req.RejectedPackCount == 0 || req.GoodPackCount+req.RejectedPackCount > 1000000 {
		Err(w, http.StatusBadRequest, "Jumlah kemasan layak dan ditolak tidak valid")
		return
	}
	actualBulkOverride := strings.TrimSpace(req.ActualBulkUsedGrams)
	var requestedBulk decimal.Decimal
	if actualBulkOverride != "" {
		requestedBulk, err = parseQty(actualBulkOverride, false)
		if err != nil {
			Err(w, http.StatusBadRequest, "Pemakaian produk curah tidak valid")
			return
		}
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat menyelesaikan pengemasan")
		return
	}
	defer tx.Rollback(ctx)
	var status, issuedRaw string
	var profileID int64
	var targetPackCount int
	if err := tx.QueryRow(ctx, `
		SELECT status,issued_bulk_qty_g::text,profile_id,target_pack_count FROM packaging_runs
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&status, &issuedRaw, &profileID, &targetPackCount); err != nil {
		Err(w, http.StatusNotFound, "Rencana pengemasan tidak ditemukan")
		return
	}
	if status != "IN_PROGRESS" {
		Err(w, http.StatusConflict, "Pengemasan belum berjalan atau sudah selesai")
		return
	}
	if req.GoodPackCount+req.RejectedPackCount > targetPackCount {
		Err(w, http.StatusBadRequest, "Jumlah kemasan layak dan ditolak melebihi target pekerjaan")
		return
	}
	issued, _ := decimal.NewFromString(issuedRaw)
	var bulkPerPackRaw string
	if err := tx.QueryRow(ctx, `SELECT bulk_product_qty_per_pack_g::text FROM packaging_profiles WHERE id=$1 AND business_id=$2`, profileID, c.BusinessID).Scan(&bulkPerPackRaw); err != nil {
		Err(w, http.StatusInternalServerError, "Profil kemasan tidak ditemukan")
		return
	}
	bulkPerPack, parseErr := decimal.NewFromString(bulkPerPackRaw)
	if parseErr != nil || !bulkPerPack.IsPositive() {
		Err(w, http.StatusConflict, "Komposisi keripik pada profil kemasan tidak valid")
		return
	}
	packedCount := decimal.NewFromInt(int64(req.GoodPackCount + req.RejectedPackCount))
	formulaBulk := bulkPerPack.Mul(packedCount)
	actualBulk := formulaBulk
	if actualBulkOverride != "" {
		actualBulk = requestedBulk
	}
	if actualBulk.LessThan(formulaBulk) {
		Err(w, http.StatusBadRequest, "Pemakaian curah tidak boleh lebih kecil dari kebutuhan komposisi kemasan")
		return
	}
	if actualBulk.GreaterThan(issued) {
		Err(w, http.StatusConflict, "Pemakaian produk curah melebihi jumlah yang dikeluarkan")
		return
	}

	overrides := make(map[int64]packagingRunActualMaterial, len(req.Materials))
	for _, input := range req.Materials {
		if input.MaterialID <= 0 {
			Err(w, http.StatusBadRequest, "Bahan aktual kemasan tidak valid")
			return
		}
		if _, exists := overrides[input.MaterialID]; exists {
			Err(w, http.StatusBadRequest, "Bahan yang sama tidak boleh disesuaikan lebih dari sekali")
			return
		}
		overrides[input.MaterialID] = input
	}

	materialRows, err := tx.Query(ctx, `
		SELECT id,material_id,planned_qty_base::text
		FROM packaging_run_materials
		WHERE packaging_run_id=$1 AND business_id=$2 AND outlet_id=$3
		ORDER BY material_id
	`, id, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca kebutuhan bahan pengemasan")
		return
	}
	type issuedPackMaterial struct {
		RunMaterialID, MaterialID int64
		Planned                   string
	}
	packMaterials := []issuedPackMaterial{}
	for materialRows.Next() {
		var row issuedPackMaterial
		if err := materialRows.Scan(&row.RunMaterialID, &row.MaterialID, &row.Planned); err != nil {
			materialRows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca kebutuhan bahan pengemasan")
			return
		}
		packMaterials = append(packMaterials, row)
	}
	if err := materialRows.Err(); err != nil {
		materialRows.Close()
		Err(w, http.StatusInternalServerError, "Gagal membaca kebutuhan bahan pengemasan")
		return
	}
	materialRows.Close()
	seenOverrides := map[int64]bool{}
	for _, row := range packMaterials {
		plannedPerPack, e := decimal.NewFromString(row.Planned)
		if e != nil || !plannedPerPack.IsPositive() {
			Err(w, http.StatusConflict, "Kebutuhan bahan pada profil kemasan tidak valid")
			return
		}
		// A full run consumes the BOM amount for each pouch actually produced,
		// not necessarily every item issued for the original target count.
		consumed := plannedPerPack.Mul(packedCount).Div(decimal.NewFromInt(int64(targetPackCount)))
		waste := decimal.Zero
		if input, exists := overrides[row.MaterialID]; exists {
			seenOverrides[row.MaterialID] = true
			if strings.TrimSpace(input.ConsumedQuantity) != "" {
				consumed, e = parseQty(input.ConsumedQuantity, true)
				if e != nil {
					Err(w, http.StatusBadRequest, "Pemakaian bahan pengemasan tidak valid")
					return
				}
			}
			if strings.TrimSpace(input.WasteQuantity) != "" {
				waste, e = parseQty(input.WasteQuantity, true)
				if e != nil {
					Err(w, http.StatusBadRequest, "Susut bahan pengemasan tidak valid")
					return
				}
			}
		}
		if err := reconcilePackagingWIP(ctx, tx, c, id, row.MaterialID, row.RunMaterialID, consumed, waste, manufacturingUserID(r)); err != nil {
			Err(w, http.StatusConflict, err.Error())
			return
		}
	}
	for materialID := range overrides {
		if !seenOverrides[materialID] {
			Err(w, http.StatusBadRequest, "Penyesuaian mengacu pada bahan yang tidak termasuk dalam BOM kemasan")
			return
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE packaging_runs SET actual_bulk_used_g=$1,returned_bulk_qty_g=issued_bulk_qty_g-$1,
		  good_pack_count=$2,rejected_pack_count=$3,status='COMPLETED_PENDING_QC',
		  completed_at=NOW(),notes=CASE WHEN $4='' THEN notes ELSE notes || E'\\n' || $4 END,updated_at=NOW()
		WHERE id=$5
	`, decimalString(actualBulk), req.GoodPackCount, req.RejectedPackCount, strings.TrimSpace(req.Notes), id); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan hasil pengemasan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Hasil pengemasan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_RUN_COMPLETE", "packaging_run", id, "jumlah kemasan dan pemakaian aktual disimpan")
	OK(w, map[string]interface{}{"status": "COMPLETED_PENDING_QC", "actual_bulk_used_grams": decimalString(actualBulk),
		"good_pack_count": req.GoodPackCount, "rejected_pack_count": req.RejectedPackCount})
}

type packagingRunCheckInput struct {
	CheckCode string `json:"check_code"`
	Observed  string `json:"observed"`
	Result    string `json:"result"`
	Notes     string `json:"notes"`
}

func ManufacturingAddPackagingCheck(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID pengemasan tidak valid")
		return
	}
	var req packagingRunCheckInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Pemeriksaan pengemasan tidak valid")
		return
	}
	req.CheckCode = strings.ToUpper(strings.TrimSpace(req.CheckCode))
	req.Observed = strings.TrimSpace(req.Observed)
	req.Result = strings.ToUpper(strings.TrimSpace(req.Result))
	switch req.CheckCode {
	case "NET_WEIGHT", "SEAL", "LABEL", "PACKAGE_CONDITION", "COUNT":
	default:
		Err(w, http.StatusBadRequest, "Tahap pemeriksaan pengemasan tidak valid")
		return
	}
	if req.Observed == "" || (req.Result != "PASS" && req.Result != "WARN" && req.Result != "FAIL") {
		Err(w, http.StatusBadRequest, "Pengamatan dan hasil pemeriksaan wajib diisi")
		return
	}
	tag, err := db.Pool.Exec(r.Context(), `
		INSERT INTO packaging_run_checks(business_id,outlet_id,packaging_run_id,check_code,observed,result,notes,checked_by)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8
		WHERE EXISTS(SELECT 1 FROM packaging_runs WHERE id=$3 AND business_id=$1 AND outlet_id=$2 AND status IN ('IN_PROGRESS','COMPLETED_PENDING_QC','QUALITY_HOLD'))
	`, c.BusinessID, c.OutletID, id, req.CheckCode, req.Observed, req.Result, strings.TrimSpace(req.Notes), manufacturingUserID(r))
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan pemeriksaan kemasan")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusConflict, "Rencana pengemasan tidak ditemukan atau tidak menerima pemeriksaan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_QC", "packaging_run", id, req.CheckCode+" "+req.Result)
	OK(w, map[string]bool{"saved": true})
}

func ManufacturingReleasePackagingRun(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID pengemasan tidak valid")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat merilis hasil pengemasan")
		return
	}
	defer tx.Rollback(ctx)
	var code, status, actualBulkRaw, issuedBulkRaw string
	var bulkLotID, profileID, productID int64
	var goodCount, rejectedCount int
	if err := tx.QueryRow(ctx, `
		SELECT run_code,status,bulk_lot_id,profile_id,product_id,
		       COALESCE(actual_bulk_used_g,0)::text,issued_bulk_qty_g::text,good_pack_count,rejected_pack_count
		FROM packaging_runs WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, id, c.BusinessID, c.OutletID).Scan(&code, &status, &bulkLotID, &profileID, &productID, &actualBulkRaw, &issuedBulkRaw, &goodCount, &rejectedCount); err != nil {
		Err(w, http.StatusNotFound, "Rencana pengemasan tidak ditemukan")
		return
	}
	if status != "COMPLETED_PENDING_QC" && status != "QUALITY_HOLD" {
		Err(w, http.StatusConflict, "Pengemasan belum siap dirilis")
		return
	}
	if goodCount <= 0 {
		Err(w, http.StatusConflict, "Tidak ada kemasan layak jual")
		return
	}
	checkRows, err := tx.Query(ctx, `
		SELECT DISTINCT ON(check_code) check_code,result FROM packaging_run_checks
		WHERE packaging_run_id=$1 AND business_id=$2
		ORDER BY check_code,checked_at DESC,id DESC
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca QC pengemasan")
		return
	}
	latest := map[string]string{}
	for checkRows.Next() {
		var k, v string
		if err := checkRows.Scan(&k, &v); err != nil {
			checkRows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca QC")
			return
		}
		latest[k] = v
	}
	checkRows.Close()
	required := []string{"NET_WEIGHT", "SEAL", "LABEL", "PACKAGE_CONDITION", "COUNT"}
	for _, key := range required {
		if latest[key] != "PASS" {
			_, _ = tx.Exec(ctx, `UPDATE packaging_runs SET status='QUALITY_HOLD' WHERE id=$1`, id)
			if err := tx.Commit(ctx); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal menyimpan status tahan mutu")
				return
			}
			Err(w, http.StatusConflict, "Pengemasan ditahan: semua lima pemeriksaan wajib memiliki hasil PASS terbaru")
			return
		}
	}
	actualBulk, _ := decimal.NewFromString(actualBulkRaw)
	issuedBulk, _ := decimal.NewFromString(issuedBulkRaw)
	var bulkOnHandRaw, bulkReservedRaw, bulkCostRaw string
	if err := tx.QueryRow(ctx, `
		SELECT available_qty_g::text,reserved_qty_g::text,unit_cost_per_g::text
		FROM bulk_inventory_lots WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE
	`, bulkLotID, c.BusinessID, c.OutletID).Scan(&bulkOnHandRaw, &bulkReservedRaw, &bulkCostRaw); err != nil {
		Err(w, http.StatusConflict, "Lot curah asal tidak ditemukan")
		return
	}
	bulkOnHand, _ := decimal.NewFromString(bulkOnHandRaw)
	bulkReserved, _ := decimal.NewFromString(bulkReservedRaw)
	bulkCostPerG, _ := decimal.NewFromString(bulkCostRaw)
	if bulkReserved.LessThan(issuedBulk) || bulkOnHand.LessThan(actualBulk) {
		Err(w, http.StatusConflict, "Saldo lot curah tidak konsisten dengan pemakaian pengemasan")
		return
	}
	bulkCost := actualBulk.Mul(bulkCostPerG).Round(0).IntPart()
	var packagingMaterialCost int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(ROUND(SUM((a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot)),0)::bigint
		FROM packaging_run_material_allocations a WHERE a.packaging_run_id=$1 AND a.business_id=$2
	`, id, c.BusinessID).Scan(&packagingMaterialCost); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghitung biaya bahan kemasan")
		return
	}
	var conversionCost int64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount),0)::bigint FROM packaging_run_costs
		WHERE packaging_run_id=$1 AND business_id=$2
	`, id, c.BusinessID).Scan(&conversionCost); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menghitung biaya pengemasan")
		return
	}
	totalCost := bulkCost + packagingMaterialCost + conversionCost
	unitCost := decimal.NewFromInt(totalCost).Div(decimal.NewFromInt(int64(goodCount))).Round(0).IntPart()
	if _, err := tx.Exec(ctx, `
		UPDATE bulk_inventory_lots SET available_qty_g=available_qty_g-$1,reserved_qty_g=reserved_qty_g-$2,
		  status=CASE WHEN available_qty_g-$1<=0 THEN 'DEPLETED' ELSE status END
		WHERE id=$3
	`, decimalString(actualBulk), decimalString(issuedBulk), bulkLotID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mengurangi stok produk curah")
		return
	}
	var oldStock int
	var oldCost int64
	if err := tx.QueryRow(ctx, `
		SELECT stock,cost FROM products WHERE id=$1 AND outlet_id=$2 AND is_active=TRUE FOR UPDATE
	`, productID, c.OutletID).Scan(&oldStock, &oldCost); err != nil {
		Err(w, http.StatusConflict, "Produk kemasan POS tidak ditemukan atau nonaktif")
		return
	}
	newStock := oldStock + goodCount
	newCost := unitCost
	if newStock > 0 {
		newCost = int64(decimal.NewFromInt(int64(oldStock)).Mul(decimal.NewFromInt(oldCost)).
			Add(decimal.NewFromInt(int64(goodCount)).Mul(decimal.NewFromInt(unitCost))).
			Div(decimal.NewFromInt(int64(newStock))).Round(0).IntPart())
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products SET stock=$1,cost=$2,updated_at=NOW() WHERE id=$3 AND outlet_id=$4
	`, newStock, newCost, productID, c.OutletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menambahkan stok kemasan ke POS")
		return
	}
	var batchID int64
	if err := tx.QueryRow(ctx, `SELECT batch_id FROM bulk_inventory_lots WHERE id=$1`, bulkLotID).Scan(&batchID); err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat melacak batch produk asal")
		return
	}
	var lotCode string
	lotCode = fmt.Sprintf("FG-%s", code)
	var fgLotID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO finished_goods_lots
		 (business_id,outlet_id,product_id,packaged_business_product_id,packaging_profile_id,
		  packaging_run_id,bulk_lot_id,batch_id,lot_code,total_qty,available_qty,unit_cost,total_cost,status)
		SELECT $1,$2,$3,p.packaged_business_product_id,$4,$5,$6,$7,$8,$9,$9,$10,$11,'AVAILABLE'
		FROM packaging_profiles p WHERE p.id=$4 AND p.business_id=$1
		RETURNING id
	`, c.BusinessID, c.OutletID, productID, profileID, id, bulkLotID, batchID, lotCode, goodCount, unitCost, totalCost).Scan(&fgLotID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membuat lot produk kemasan")
		return
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO stock_movements(product_id,type,qty,unit_cost,note,user_id,finished_goods_lot_id)
		VALUES($1,'IN',$2,$3,$4,$5,$6)
	`, productID, goodCount, unitCost, "Hasil pengemasan "+code, manufacturingUserID(r), fgLotID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mencatat stok produk kemasan")
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE packaging_runs SET status='RELEASED',total_packaging_cost=$1,total_cost=$2,unit_cost=$3,
		  released_at=NOW(),updated_at=NOW() WHERE id=$4
	`, packagingMaterialCost+conversionCost, totalCost, unitCost, id); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyelesaikan rilis pengemasan")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Rilis stok kemasan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_PACKAGING_RELEASE", "finished_goods_lot", fgLotID, lotCode)
	manufacturingOKWithCostPolicy(w, r, c, map[string]interface{}{"status": "RELEASED", "finished_goods_lot_id": fgLotID, "lot_code": lotCode,
		"good_pack_count": goodCount, "stock_before": oldStock, "stock_after": newStock,
		"bulk_cost": bulkCost, "packaging_material_cost": packagingMaterialCost, "conversion_cost": conversionCost,
		"total_cost": totalCost, "unit_cost_per_pack": unitCost})
}

func ManufacturingListBulkLots(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT l.id,l.lot_code,bp.name,l.produced_qty_g::text,l.available_qty_g::text,
		       l.reserved_qty_g::text,l.unit_cost_per_g::text,l.total_cost,l.status,l.produced_at,
		       l.batch_id,pb.batch_code,l.business_product_id
		FROM bulk_inventory_lots l
		JOIN business_products bp ON bp.id=l.business_product_id
		JOIN production_batches pb ON pb.id=l.batch_id AND pb.business_id=l.business_id AND pb.outlet_id=l.outlet_id
		WHERE l.business_id=$1 AND l.outlet_id=$2
		ORDER BY l.produced_at DESC,l.id DESC LIMIT 200
	`, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat stok curah")
		return
	}
	defer rows.Close()
	type item struct {
		ID                int64     `json:"id"`
		Code              string    `json:"lot_code"`
		ProductName       string    `json:"product_name"`
		Produced          string    `json:"produced_grams"`
		Available         string    `json:"available_grams"`
		Reserved          string    `json:"reserved_grams"`
		CostPerGram       string    `json:"unit_cost_per_gram"`
		TotalCost         int64     `json:"total_cost"`
		Status            string    `json:"status"`
		ProducedAt        time.Time `json:"produced_at"`
		BatchID           int64     `json:"batch_id"`
		BatchCode         string    `json:"batch_code"`
		BusinessProductID int64     `json:"business_product_id"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.ID, &x.Code, &x.ProductName, &x.Produced, &x.Available, &x.Reserved, &x.CostPerGram, &x.TotalCost, &x.Status, &x.ProducedAt, &x.BatchID, &x.BatchCode, &x.BusinessProductID); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca lot curah")
			return
		}
		items = append(items, x)
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

func ManufacturingListPackagingBatchOptions(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	fromDate := strings.TrimSpace(r.URL.Query().Get("date_from"))
	toDate := strings.TrimSpace(r.URL.Query().Get("date_to"))
	productID := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("product_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			Err(w, http.StatusBadRequest, "Filter produk tidak valid")
			return
		}
		productID = parsed
	}
	for label, raw := range map[string]string{"date_from": fromDate, "date_to": toDate} {
		if raw == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", raw); err != nil {
			Err(w, http.StatusBadRequest, "Format tanggal "+label+" harus YYYY-MM-DD")
			return
		}
	}
	if fromDate != "" && toDate != "" && fromDate > toDate {
		Err(w, http.StatusBadRequest, "Tanggal awal tidak boleh melewati tanggal akhir")
		return
	}

	page := 1
	if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100000 {
			Err(w, http.StatusBadRequest, "Halaman penelusuran batch tidak valid")
			return
		}
		page = parsed
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			Err(w, http.StatusBadRequest, "Jumlah baris per halaman tidak valid")
			return
		}
		if parsed > 100 {
			parsed = 100
		}
		limit = parsed
	}
	offset := (page - 1) * limit

	rows, err := db.Pool.Query(r.Context(), `
		SELECT l.id,l.batch_id,pb.batch_code,bp.name,l.lot_code,
		       l.produced_qty_g::text,l.available_qty_g::text,l.reserved_qty_g::text,
		       (l.available_qty_g-l.reserved_qty_g)::text,l.unit_cost_per_g::text,
		       l.status,l.produced_at,l.business_product_id,COUNT(*) OVER()::bigint
		FROM bulk_inventory_lots l
		JOIN production_batches pb ON pb.id=l.batch_id
		  AND pb.business_id=l.business_id AND pb.outlet_id=l.outlet_id
		JOIN business_products bp ON bp.id=l.business_product_id
		  AND bp.business_id=l.business_id
		WHERE l.business_id=$1 AND l.outlet_id=$2
		  AND l.status='AVAILABLE'
		  AND l.available_qty_g-l.reserved_qty_g>0
		  AND pb.status IN ('AVAILABLE_FOR_PACKAGING','PARTIALLY_PACKAGED')
		  AND ($3='' OR pb.batch_code ILIKE '%'||$3||'%'
		    OR bp.name ILIKE '%'||$3||'%' OR l.lot_code ILIKE '%'||$3||'%')
		  AND (NULLIF($4,'') IS NULL OR l.produced_at >= (NULLIF($4,'')::date::timestamp AT TIME ZONE 'Asia/Jakarta'))
		  AND (NULLIF($5,'') IS NULL OR l.produced_at < ((NULLIF($5,'')::date + 1)::timestamp AT TIME ZONE 'Asia/Jakarta'))
		  AND ($6::bigint=0 OR l.business_product_id=$6)
		ORDER BY l.produced_at DESC,l.id DESC
		LIMIT $7 OFFSET $8
	`, c.BusinessID, c.OutletID, query, fromDate, toDate, productID, limit, offset)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal mencari batch produksi untuk pengemasan")
		return
	}
	defer rows.Close()

	items := []map[string]interface{}{}
	var total int64
	for rows.Next() {
		var lotID, batchID, businessProductID int64
		var batchCode, productName, lotCode, produced, available, reserved, free, unitCost, status string
		var producedAt time.Time
		if err := rows.Scan(&lotID, &batchID, &batchCode, &productName, &lotCode,
			&produced, &available, &reserved, &free, &unitCost, &status, &producedAt, &businessProductID, &total); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca pilihan batch produksi")
			return
		}
		items = append(items, map[string]interface{}{
			"id": lotID, "batch_id": batchID, "batch_code": batchCode, "product_name": productName,
			"lot_code": lotCode, "produced_grams": produced, "available_grams": available,
			"reserved_grams": reserved, "free_grams": free, "unit_cost_per_gram": unitCost,
			"status": status, "produced_at": producedAt, "business_product_id": businessProductID,
		})
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca pilihan batch produksi")
		return
	}
	manufacturingOKWithCostPolicy(w, r, c, map[string]interface{}{
		"items": items, "total": total, "page": page, "limit": limit,
		"has_next": int64(offset+len(items)) < total,
	})
}

func ManufacturingListPackagingRuns(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	runIDFilter := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("run_id")); raw != "" {
		parsed, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || parsed <= 0 {
			Err(w, http.StatusBadRequest, "Nomor pekerjaan pengemasan tidak valid")
			return
		}
		runIDFilter = parsed
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT pr.id,pr.run_code,pr.status,bp.name,pp.name,pr.target_pack_count,
		       pr.planned_bulk_qty_g::text,COALESCE(pr.actual_bulk_used_g,0)::text,
		       pr.good_pack_count,pr.rejected_pack_count,pr.total_cost,pr.unit_cost,pr.selling_price_snapshot,pr.gross_profit_per_pack_snapshot,pr.gross_margin_percentage_snapshot::text,pr.bulk_waste_qty_g::text,pr.atomic_recorded,COALESCE(fg.id,0),COALESCE(fg.lot_code,''),COALESCE(fg.total_qty,0),COALESCE(fg.available_qty,0),COALESCE(fg.status,''),pr.created_at,
		       pr.bulk_lot_id,pr.profile_id,pr.product_id,bl.batch_id,pb.batch_code,
	       COALESCE(ROUND(COALESCE(pr.actual_bulk_used_g,0)*bl.unit_cost_per_g),0)::bigint,
	       COALESCE(component_costs.ingredient_cost,0),COALESCE(component_costs.packaging_component_cost,0),
	       COALESCE(conversion.total_cost,0), COALESCE(material_lines.breakdown,'[]'::json)::text
		FROM packaging_runs pr
		JOIN bulk_inventory_lots bl ON bl.id=pr.bulk_lot_id AND bl.business_id=pr.business_id AND bl.outlet_id=pr.outlet_id
		JOIN production_batches pb ON pb.id=bl.batch_id AND pb.business_id=pr.business_id AND pb.outlet_id=pr.outlet_id
		JOIN business_products bp ON bp.id=bl.business_product_id AND bp.business_id=pr.business_id
		JOIN packaging_profiles pp ON pp.id=pr.profile_id AND pp.business_id=pr.business_id
		LEFT JOIN finished_goods_lots fg ON fg.packaging_run_id=pr.id
		  AND fg.business_id=pr.business_id AND fg.outlet_id=pr.outlet_id
		LEFT JOIN LATERAL (
		  SELECT
		    COALESCE(ROUND(SUM(CASE WHEN ppi.component_type='PRODUCT_INGREDIENT'
		      THEN (a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot ELSE 0 END)),0)::bigint AS ingredient_cost,
		    COALESCE(ROUND(SUM(CASE WHEN ppi.component_type='PACKAGING_COMPONENT'
		      THEN (a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot ELSE 0 END)),0)::bigint AS packaging_component_cost
		  FROM packaging_run_material_allocations a
		  JOIN packaging_run_materials prm ON prm.id=a.run_material_id AND prm.packaging_run_id=a.packaging_run_id
		  LEFT JOIN packaging_profile_items ppi ON ppi.profile_id=pr.profile_id
		    AND ppi.material_id=prm.material_id AND ppi.business_id=pr.business_id
		  WHERE a.packaging_run_id=pr.id AND a.business_id=pr.business_id AND a.outlet_id=pr.outlet_id
		) component_costs ON TRUE
		LEFT JOIN LATERAL (
		  SELECT COALESCE(SUM(amount),0)::bigint AS total_cost
		  FROM packaging_run_costs WHERE packaging_run_id=pr.id AND business_id=pr.business_id AND outlet_id=pr.outlet_id
		) conversion ON TRUE
		LEFT JOIN LATERAL (
		  SELECT COALESCE(json_agg(json_build_object(
		    'material_id',lines.material_id,
		    'name',lines.material_name,
		    'component_type',lines.component_type,
		    'consumed_quantity',lines.consumed_qty,
		    'waste_quantity',lines.waste_qty,
		    'base_unit_code',lines.base_unit_code,
		    'unit_cost_snapshot',lines.unit_cost,
		    'total_cost',lines.total_cost
		  ) ORDER BY lines.component_type,lines.material_name),'[]'::json) AS breakdown
		  FROM (
		    SELECT prm.material_id,rm.name AS material_name,
		           COALESCE(ppi.component_type,'PACKAGING_COMPONENT') AS component_type,
		           rm.base_unit_code,
		           SUM(a.consumed_qty)::text AS consumed_qty,
		           SUM(a.waste_qty)::text AS waste_qty,
		           COALESCE(SUM((a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot)/NULLIF(SUM(a.consumed_qty+a.waste_qty),0),0)::text AS unit_cost,
		           ROUND(SUM((a.consumed_qty+a.waste_qty)*a.unit_cost_snapshot))::bigint AS total_cost
		    FROM packaging_run_material_allocations a
		    JOIN packaging_run_materials prm ON prm.id=a.run_material_id AND prm.packaging_run_id=a.packaging_run_id
		    JOIN raw_materials rm ON rm.id=prm.material_id AND rm.business_id=prm.business_id
		    LEFT JOIN packaging_profile_items ppi ON ppi.profile_id=pr.profile_id
		      AND ppi.material_id=prm.material_id AND ppi.business_id=pr.business_id
		    WHERE a.packaging_run_id=pr.id AND a.business_id=pr.business_id AND a.outlet_id=pr.outlet_id
		    GROUP BY prm.material_id,rm.name,ppi.component_type,rm.base_unit_code
		  ) lines
		) material_lines ON TRUE
		WHERE pr.business_id=$1 AND pr.outlet_id=$2
		  AND ($3::bigint=0 OR pr.id=$3)
		ORDER BY pr.created_at DESC,pr.id DESC
		LIMIT CASE WHEN $3::bigint=0 THEN 200 ELSE 1 END
	`, c.BusinessID, c.OutletID, runIDFilter)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat pekerjaan pengemasan")
		return
	}
	defer rows.Close()
	type item struct {
		ID                     int64           `json:"id"`
		Code                   string          `json:"run_code"`
		Status                 string          `json:"status"`
		BulkProduct            string          `json:"bulk_product"`
		Profile                string          `json:"profile"`
		TargetCount            int             `json:"target_pack_count"`
		PlannedBulk            string          `json:"planned_bulk_grams"`
		ActualBulk             string          `json:"actual_bulk_grams"`
		Good                   int             `json:"good_pack_count"`
		Rejected               int             `json:"rejected_pack_count"`
		TotalCost              int64           `json:"total_cost"`
		UnitCost               int64           `json:"unit_cost"`
		SellingPrice           int64           `json:"selling_price_snapshot"`
		GrossProfit            int64           `json:"gross_profit_per_pack"`
		GrossMargin            string          `json:"gross_margin_percentage"`
		BulkWaste              string          `json:"bulk_waste_grams"`
		AtomicRecorded         bool            `json:"atomic_recorded"`
		FinishedGoodsLotID     int64           `json:"finished_goods_lot_id"`
		FinishedGoodsLotCode   string          `json:"finished_goods_lot_code"`
		FinishedGoodsTotal     int             `json:"finished_goods_total_qty"`
		FinishedGoodsAvailable int             `json:"finished_goods_available_qty"`
		FinishedGoodsStatus    string          `json:"finished_goods_status"`
		CreatedAt              time.Time       `json:"created_at"`
		BulkLotID              int64           `json:"bulk_lot_id"`
		ProfileID              int64           `json:"profile_id"`
		ProductID              int64           `json:"product_id"`
		BatchID                int64           `json:"batch_id"`
		BatchCode              string          `json:"batch_code"`
		BulkCost               int64           `json:"bulk_cost"`
		IngredientCost         int64           `json:"ingredient_cost"`
		PackagingComponentCost int64           `json:"packaging_component_cost"`
		ConversionCost         int64           `json:"conversion_cost"`
		MaterialBreakdown      json.RawMessage `json:"material_breakdown"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.ID, &x.Code, &x.Status, &x.BulkProduct, &x.Profile, &x.TargetCount, &x.PlannedBulk, &x.ActualBulk,
			&x.Good, &x.Rejected, &x.TotalCost, &x.UnitCost, &x.SellingPrice, &x.GrossProfit, &x.GrossMargin, &x.BulkWaste, &x.AtomicRecorded, &x.FinishedGoodsLotID, &x.FinishedGoodsLotCode, &x.FinishedGoodsTotal, &x.FinishedGoodsAvailable, &x.FinishedGoodsStatus, &x.CreatedAt, &x.BulkLotID, &x.ProfileID, &x.ProductID, &x.BatchID, &x.BatchCode,
			&x.BulkCost, &x.IngredientCost, &x.PackagingComponentCost, &x.ConversionCost, &x.MaterialBreakdown); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca pekerjaan pengemasan")
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca pekerjaan pengemasan")
		return
	}
	manufacturingOKWithCostPolicy(w, r, c, items)
}

// -----------------------------------------------------------------------------
// Packaging overhead and outlet-to-outlet inventory transfers.
// -----------------------------------------------------------------------------

type packagingRunCostInput struct {
	Category    string `json:"category"`
	Description string `json:"description"`
	Amount      int64  `json:"amount"`
}

func ManufacturingAddPackagingCost(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID pengemasan tidak valid")
		return
	}
	var req packagingRunCostInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Biaya pengemasan tidak valid")
		return
	}
	req.Category = strings.ToUpper(strings.TrimSpace(req.Category))
	req.Description = strings.TrimSpace(req.Description)
	switch req.Category {
	case "LABOUR", "ENERGY", "LABEL_PRINT", "OTHER":
	default:
		Err(w, http.StatusBadRequest, "Kategori biaya pengemasan tidak valid")
		return
	}
	if req.Description == "" || req.Amount <= 0 || req.Amount > 1_000_000_000 {
		Err(w, http.StatusBadRequest, "Keterangan dan nominal biaya harus diisi")
		return
	}
	tag, err := db.Pool.Exec(r.Context(), `
		INSERT INTO packaging_run_costs(business_id,outlet_id,packaging_run_id,category,description,amount,created_by)
		SELECT $1,$2,$3,$4,$5,$6,$7
		WHERE EXISTS(SELECT 1 FROM packaging_runs WHERE id=$3 AND business_id=$1 AND outlet_id=$2 AND status='IN_PROGRESS')
	`, c.BusinessID, c.OutletID, id, req.Category, req.Description, req.Amount, manufacturingUserID(r))
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan biaya pengemasan")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusConflict, "Biaya hanya dapat dicatat pada pengemasan yang sedang berjalan")
		return
	}
	OK(w, map[string]bool{"saved": true})
}

type manufacturingTransferItemInput struct {
	Type                 string `json:"item_type"`
	MaterialLotID        int64  `json:"material_lot_id"`
	BulkLotID            int64  `json:"bulk_lot_id"`
	FinishedGoodsLotID   int64  `json:"finished_goods_lot_id"`
	DestinationProductID int64  `json:"destination_product_id"`
	Quantity             string `json:"quantity"`
}
type manufacturingTransferCreateInput struct {
	DestinationOutletID int64                            `json:"destination_outlet_id"`
	Note                string                           `json:"note"`
	Items               []manufacturingTransferItemInput `json:"items"`
}

func ManufacturingListTransfers(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT t.id,t.transfer_code,t.source_outlet_id,so.name,t.destination_outlet_id,do.name,
		       t.status,t.note,t.created_at,t.shipped_at,t.received_at
		FROM inventory_transfers t
		JOIN outlets so ON so.id=t.source_outlet_id
		JOIN outlets do ON do.id=t.destination_outlet_id
		WHERE t.business_id=$1 AND (t.source_outlet_id=$2 OR t.destination_outlet_id=$2)
		ORDER BY t.created_at DESC,t.id DESC LIMIT 200
	`, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat perpindahan persediaan")
		return
	}
	defer rows.Close()
	type item struct {
		ID              int64      `json:"id"`
		Code            string     `json:"transfer_code"`
		SourceID        int64      `json:"source_outlet_id"`
		SourceName      string     `json:"source_outlet_name"`
		DestinationID   int64      `json:"destination_outlet_id"`
		DestinationName string     `json:"destination_outlet_name"`
		Status          string     `json:"status"`
		Note            string     `json:"note"`
		CreatedAt       time.Time  `json:"created_at"`
		ShippedAt       *time.Time `json:"shipped_at"`
		ReceivedAt      *time.Time `json:"received_at"`
	}
	items := []item{}
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.ID, &x.Code, &x.SourceID, &x.SourceName, &x.DestinationID, &x.DestinationName,
			&x.Status, &x.Note, &x.CreatedAt, &x.ShippedAt, &x.ReceivedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca transfer")
			return
		}
		items = append(items, x)
	}
	OK(w, items)
}

func ManufacturingCreateTransfer(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	var req manufacturingTransferCreateInput
	if Decode(r, &req) != nil || req.DestinationOutletID <= 0 || req.DestinationOutletID == c.OutletID || len(req.Items) == 0 || len(req.Items) > 100 {
		Err(w, http.StatusBadRequest, "Outlet tujuan dan minimal satu barang yang dipindahkan wajib diisi")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat membuat transfer")
		return
	}
	defer tx.Rollback(ctx)
	var destBusiness int64
	if err := tx.QueryRow(ctx, `
		SELECT business_id FROM outlets WHERE id=$1 AND is_active=TRUE
	`, req.DestinationOutletID).Scan(&destBusiness); err != nil || destBusiness != c.BusinessID {
		Err(w, http.StatusForbidden, "Outlet tujuan harus berada dalam bisnis yang sama")
		return
	}
	var version int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)+1 FROM inventory_transfers WHERE business_id=$1 AND created_at::date=CURRENT_DATE
	`, c.BusinessID).Scan(&version); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membuat nomor transfer")
		return
	}
	code := fmt.Sprintf("TRF-%d-%s-%03d", c.OutletID, time.Now().Format("20060102"), version)
	var transferID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO inventory_transfers(business_id,transfer_code,source_outlet_id,destination_outlet_id,note,created_by)
		VALUES($1,$2,$3,$4,$5,$6) RETURNING id
	`, c.BusinessID, code, c.OutletID, req.DestinationOutletID, strings.TrimSpace(req.Note), manufacturingUserID(r)).Scan(&transferID); err != nil {
		Err(w, http.StatusConflict, "Nomor transfer tidak dapat dibuat")
		return
	}
	for _, input := range req.Items {
		typ := strings.ToUpper(strings.TrimSpace(input.Type))
		qty, e := parseQty(input.Quantity, false)
		if e != nil {
			Err(w, http.StatusBadRequest, "Kuantitas barang transfer tidak valid")
			return
		}
		var unitCost decimal.Decimal
		var destinationLocation int64
		switch typ {
		case "MATERIAL":
			var sourceOutlet int64
			var costRaw string
			if e := tx.QueryRow(ctx, `
				SELECT outlet_id,unit_cost::text FROM material_lots
				WHERE id=$1 AND business_id=$2 AND on_hand_qty>0
			`, input.MaterialLotID, c.BusinessID).Scan(&sourceOutlet, &costRaw); e != nil || sourceOutlet != c.OutletID {
				Err(w, http.StatusBadRequest, "Lot bahan baku tidak berada di outlet asal")
				return
			}
			unitCost, _ = decimal.NewFromString(costRaw)
			if e := tx.QueryRow(ctx, `
				SELECT id FROM inventory_locations
				WHERE outlet_id=$1 AND business_id=$2 AND location_type='RAW_MATERIAL' AND is_active
				ORDER BY is_default DESC,id LIMIT 1
			`, req.DestinationOutletID, c.BusinessID).Scan(&destinationLocation); e != nil {
				Err(w, http.StatusConflict, "Lokasi bahan baku outlet tujuan tidak tersedia")
				return
			}
		case "BULK":
			var sourceOutlet int64
			var costRaw string
			if e := tx.QueryRow(ctx, `
				SELECT outlet_id,unit_cost_per_g::text FROM bulk_inventory_lots
				WHERE id=$1 AND business_id=$2 AND status='AVAILABLE'
			`, input.BulkLotID, c.BusinessID).Scan(&sourceOutlet, &costRaw); e != nil || sourceOutlet != c.OutletID {
				Err(w, http.StatusBadRequest, "Lot curah tidak berada di outlet asal")
				return
			}
			unitCost, _ = decimal.NewFromString(costRaw)
		case "FINISHED_GOOD":
			if input.DestinationProductID <= 0 {
				Err(w, http.StatusBadRequest, "Produk POS tujuan wajib dipilih untuk transfer barang kemasan")
				return
			}
			var sourceOutlet, targetOutlet int64
			var sourceBP, targetBP int64
			var cost int64
			if e := tx.QueryRow(ctx, `
				SELECT outlet_id,packaged_business_product_id,unit_cost FROM finished_goods_lots
				WHERE id=$1 AND business_id=$2 AND status='AVAILABLE'
			`, input.FinishedGoodsLotID, c.BusinessID).Scan(&sourceOutlet, &sourceBP, &cost); e != nil || sourceOutlet != c.OutletID {
				Err(w, http.StatusBadRequest, "Lot barang jadi tidak berada di outlet asal")
				return
			}
			if e := tx.QueryRow(ctx, `
				SELECT outlet_id,business_product_id FROM products WHERE id=$1 AND is_active=TRUE
			`, input.DestinationProductID).Scan(&targetOutlet, &targetBP); e != nil || targetOutlet != req.DestinationOutletID || targetBP != sourceBP {
				Err(w, http.StatusBadRequest, "Produk POS tujuan tidak cocok dengan varian kemasan")
				return
			}
			if !qty.Equal(qty.Truncate(0)) {
				Err(w, http.StatusBadRequest, "Jumlah barang kemasan harus berupa bilangan bulat")
				return
			}
			unitCost = decimal.NewFromInt(cost)
		default:
			Err(w, http.StatusBadRequest, "Jenis barang transfer tidak valid")
			return
		}
		if typ == "MATERIAL" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO inventory_transfer_items(business_id,transfer_id,item_type,material_lot_id,destination_location_id,planned_qty,unit_cost_snapshot)
				VALUES($1,$2,'MATERIAL',$3,$4,$5,$6)
			`, c.BusinessID, transferID, input.MaterialLotID, destinationLocation, decimalString(qty), decimalString(unitCost)); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal menyimpan item transfer bahan")
				return
			}
		} else if typ == "BULK" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO inventory_transfer_items(business_id,transfer_id,item_type,bulk_lot_id,planned_qty,unit_cost_snapshot)
				VALUES($1,$2,'BULK',$3,$4,$5)
			`, c.BusinessID, transferID, input.BulkLotID, decimalString(qty), decimalString(unitCost)); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal menyimpan item transfer curah")
				return
			}
		} else {
			if _, err := tx.Exec(ctx, `
				INSERT INTO inventory_transfer_items(business_id,transfer_id,item_type,finished_goods_lot_id,destination_product_id,planned_qty,unit_cost_snapshot)
				VALUES($1,$2,'FINISHED_GOOD',$3,$4,$5,$6)
			`, c.BusinessID, transferID, input.FinishedGoodsLotID, input.DestinationProductID, decimalString(qty), decimalString(unitCost)); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal menyimpan item transfer barang jadi")
				return
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Draft transfer gagal disimpan")
		return
	}
	manufacturingAudit(r, "INVENTORY_TRANSFER_CREATE", "inventory_transfer", transferID, code)
	Created(w, map[string]interface{}{"id": transferID, "transfer_code": code, "status": "DRAFT"})
}

func ManufacturingShipTransfer(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID transfer tidak valid")
		return
	}
	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat mengirim transfer")
		return
	}
	defer tx.Rollback(ctx)
	var status, code string
	var source, dest int64
	if err := tx.QueryRow(ctx, `
		SELECT status,transfer_code,source_outlet_id,destination_outlet_id FROM inventory_transfers
		WHERE id=$1 AND business_id=$2 FOR UPDATE
	`, id, c.BusinessID).Scan(&status, &code, &source, &dest); err != nil {
		Err(w, http.StatusNotFound, "Transfer tidak ditemukan")
		return
	}
	if source != c.OutletID {
		Err(w, http.StatusForbidden, "Hanya outlet asal yang dapat mengirim transfer")
		return
	}
	if status != "DRAFT" {
		Err(w, http.StatusConflict, "Transfer hanya dapat dikirim dari Draft")
		return
	}
	rows, err := tx.Query(ctx, `
		SELECT id,item_type,material_lot_id,bulk_lot_id,finished_goods_lot_id,destination_product_id,planned_qty::text
		FROM inventory_transfer_items WHERE transfer_id=$1 AND business_id=$2 ORDER BY id
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca item transfer")
		return
	}
	type line struct {
		ID                                                    int64
		Type                                                  string
		MaterialLot, BulkLot, FinishedLot, DestinationProduct *int64
		Qty                                                   string
	}
	lines := []line{}
	for rows.Next() {
		var x line
		if err := rows.Scan(&x.ID, &x.Type, &x.MaterialLot, &x.BulkLot, &x.FinishedLot, &x.DestinationProduct, &x.Qty); err != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca item transfer")
			return
		}
		lines = append(lines, x)
	}
	rows.Close()
	if len(lines) == 0 {
		Err(w, http.StatusConflict, "Transfer tidak memiliki barang")
		return
	}
	for _, line := range lines {
		qty, _ := decimal.NewFromString(line.Qty)
		switch line.Type {
		case "MATERIAL":
			var materialID, locationID int64
			if err := tx.QueryRow(ctx, `
				SELECT material_id,location_id FROM material_lots
				WHERE id=$1 AND outlet_id=$2 FOR UPDATE
			`, *line.MaterialLot, source).Scan(&materialID, &locationID); err != nil {
				Err(w, http.StatusConflict, "Lot bahan transfer tidak ditemukan")
				return
			}
			var onHandRaw string
			if err := tx.QueryRow(ctx, `
				SELECT on_hand_qty::text FROM material_lots WHERE id=$1
			`, *line.MaterialLot).Scan(&onHandRaw); err != nil {
				Err(w, http.StatusConflict, "Lot bahan tidak dapat dibaca")
				return
			}
			onHand, _ := decimal.NewFromString(onHandRaw)
			if onHand.LessThan(qty) {
				Err(w, http.StatusConflict, "Stok lot bahan tidak cukup untuk dikirim")
				return
			}
			if _, err := tx.Exec(ctx, `UPDATE material_lots SET on_hand_qty=on_hand_qty-$1 WHERE id=$2`, decimalString(qty), *line.MaterialLot); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal mengurangi lot bahan asal")
				return
			}
			balanceTag, balanceErr := tx.Exec(ctx, `
				UPDATE material_stock_balances SET on_hand_qty=on_hand_qty-$1,updated_at=NOW()
				WHERE outlet_id=$2 AND location_id=$3 AND material_id=$4 AND on_hand_qty-reserved_qty >= $1
			`, decimalString(qty), source, locationID, materialID)
			if balanceErr != nil || balanceTag.RowsAffected() != 1 {
				Err(w, http.StatusConflict, "Saldo bahan asal tidak mencukupi")
				return
			}
			var costRaw string
			_ = tx.QueryRow(ctx, `SELECT unit_cost::text FROM material_lots WHERE id=$1`, *line.MaterialLot).Scan(&costRaw)
			cost, _ := decimal.NewFromString(costRaw)
			if err := manufacturingAddMovement(ctx, tx, c, materialID, locationID, 0, *line.MaterialLot, "TRANSFER_OUT", qty, cost,
				qty.Mul(cost).Round(0).IntPart(), "INVENTORY_TRANSFER", id, code+" dikirim ke outlet tujuan", "", manufacturingUserID(r)); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal mencatat pengiriman bahan")
				return
			}
		case "BULK":
			var availableRaw, reservedRaw string
			if err := tx.QueryRow(ctx, `
				SELECT available_qty_g::text,reserved_qty_g::text FROM bulk_inventory_lots WHERE id=$1 AND outlet_id=$2 FOR UPDATE
			`, *line.BulkLot, source).Scan(&availableRaw, &reservedRaw); err != nil {
				Err(w, http.StatusConflict, "Lot curah tidak ditemukan")
				return
			}
			available, _ := decimal.NewFromString(availableRaw)
			reserved, _ := decimal.NewFromString(reservedRaw)
			if available.Sub(reserved).LessThan(qty) {
				Err(w, http.StatusConflict, "Stok curah tidak cukup untuk dikirim")
				return
			}
			bulkTag, bulkErr := tx.Exec(ctx, `
				UPDATE bulk_inventory_lots SET available_qty_g=available_qty_g-$1,
				  status=CASE WHEN available_qty_g-$1<=0 THEN 'DEPLETED' ELSE status END
				WHERE id=$2 AND available_qty_g-reserved_qty_g >= $1
			`, decimalString(qty), *line.BulkLot)
			if bulkErr != nil || bulkTag.RowsAffected() != 1 {
				Err(w, http.StatusConflict, "Stok curah berubah atau tidak mencukupi")
				return
			}
		case "FINISHED_GOOD":
			var productID int64
			if err := tx.QueryRow(ctx, `
				SELECT product_id FROM finished_goods_lots WHERE id=$1 AND outlet_id=$2 FOR UPDATE
			`, *line.FinishedLot, source).Scan(&productID); err != nil {
				Err(w, http.StatusConflict, "Lot barang jadi tidak ditemukan")
				return
			}
			lotTag, lotErr := tx.Exec(ctx, `
				UPDATE finished_goods_lots SET available_qty=available_qty-$1,
				  status=CASE WHEN available_qty-$1<=0 THEN 'DEPLETED' ELSE status END
				WHERE id=$2 AND available_qty >= $1
			`, qty.IntPart(), *line.FinishedLot)
			if lotErr != nil || lotTag.RowsAffected() != 1 {
				Err(w, http.StatusConflict, "Stok lot barang jadi tidak cukup")
				return
			}
			productTag, productErr := tx.Exec(ctx, `UPDATE products SET stock=stock-$1 WHERE id=$2 AND outlet_id=$3 AND stock >= $1`, qty.IntPart(), productID, source)
			if productErr != nil || productTag.RowsAffected() != 1 {
				Err(w, http.StatusConflict, "Stok produk POS asal tidak cukup")
				return
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO stock_movements(product_id,type,qty,note,user_id,finished_goods_lot_id)
				VALUES($1,'OUT',$2,$3,$4,$5)
			`, productID, qty.IntPart(), code+" dikirim ke outlet tujuan", manufacturingUserID(r), *line.FinishedLot); err != nil {
				Err(w, http.StatusInternalServerError, "Gagal mencatat perpindahan stok barang jadi")
				return
			}
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE inventory_transfers SET status='IN_TRANSIT',shipped_by=$1,shipped_at=NOW()
		WHERE id=$2 AND status='DRAFT'
	`, manufacturingUserID(r), id); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memperbarui status transfer")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pengiriman transfer gagal disimpan")
		return
	}
	manufacturingAudit(r, "INVENTORY_TRANSFER_SHIP", "inventory_transfer", id, code)
	OK(w, map[string]interface{}{"status": "IN_TRANSIT", "transfer_code": code, "destination_outlet_id": dest})
}

func ManufacturingReceiveTransfer(w http.ResponseWriter, r *http.Request) {
	receiveManufacturingTransfer(w, r)
}

// Backend-only multi-outlet management and operational endpoints.
type manufacturingOutletInput struct {
	Name       string `json:"name"`
	Address    string `json:"address"`
	Phone      string `json:"phone"`
	BusinessID int64  `json:"business_id"`
}

func manufacturingOwnerBusinessID(ctx context.Context, userID int64) (int64, error) {
	var id int64
	err := db.Pool.QueryRow(ctx, `SELECT b.id FROM businesses b
		JOIN business_members bm ON bm.business_id=b.id AND bm.user_id=b.owner_user_id AND bm.is_active=TRUE
		WHERE b.owner_user_id=$1 AND b.status='ACTIVE'`, userID).Scan(&id)
	return id, err
}

func ManufacturingCreateOutlet(w http.ResponseWriter, r *http.Request) {
	user := middleware.User(r)
	if user == nil {
		Err(w, http.StatusUnauthorized, "Tidak terautentikasi")
		return
	}
	var req manufacturingOutletInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Data outlet tidak valid")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Address = strings.TrimSpace(req.Address)
	req.Phone = strings.TrimSpace(req.Phone)
	if len(req.Name) < 2 || len(req.Name) > 60 || len(req.Address) > 120 || len(req.Phone) > 32 {
		Err(w, http.StatusBadRequest, "Nama outlet harus 2–60 karakter; alamat maksimal 120 dan telepon 32 karakter")
		return
	}
	businessID := req.BusinessID
	ctx := r.Context()
	if user.Role == "OWNER" {
		var err error
		businessID, err = manufacturingOwnerBusinessID(ctx, user.UserID)
		if err != nil {
			Err(w, http.StatusForbidden, "Bisnis aktif owner tidak ditemukan")
			return
		}
	} else if user.Role != "DEVELOPER" {
		Err(w, http.StatusForbidden, "Hanya owner atau developer yang dapat membuat outlet")
		return
	} else if businessID <= 0 {
		Err(w, http.StatusBadRequest, "Developer harus memilih business_id")
		return
	}
	var exists bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM businesses WHERE id=$1 AND status='ACTIVE')`, businessID).Scan(&exists); err != nil || !exists {
		Err(w, http.StatusNotFound, "Bisnis tujuan tidak ditemukan atau tidak aktif")
		return
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat membuat outlet")
		return
	}
	defer tx.Rollback(ctx)
	var duplicate bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM outlets WHERE business_id=$1 AND lower(name)=lower($2))`, businessID, req.Name).Scan(&duplicate); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memeriksa nama outlet")
		return
	}
	if duplicate {
		Err(w, http.StatusConflict, "Nama outlet sudah digunakan pada bisnis ini")
		return
	}
	var outletID int64
	if err := tx.QueryRow(ctx, `INSERT INTO outlets(business_id,name,address,phone)
		VALUES($1,$2,$3,$4) RETURNING id`, businessID, req.Name, req.Address, req.Phone).Scan(&outletID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan outlet")
		return
	}
	locations := []struct {
		Code, Name, Kind string
		Default          bool
	}{
		{"RAW", "Gudang Bahan Baku", "RAW_MATERIAL", true}, {"PRODUCTION", "Area Produksi", "PRODUCTION", false},
		{"WIP", "Bahan Dalam Proses", "WIP", false}, {"BULK", "Produk Curah", "BULK_FINISHED", false},
		{"FINISHED", "Produk Siap Jual", "PACKAGED_FINISHED", false}, {"HOLD", "Karantina Mutu", "QUARANTINE", false},
	}
	for _, loc := range locations {
		if _, err := tx.Exec(ctx, `INSERT INTO inventory_locations(business_id,outlet_id,code,name,location_type,is_default)
			VALUES($1,$2,$3,$4,$5,$6)`, businessID, outletID, loc.Code, loc.Name, loc.Kind, loc.Default); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyiapkan lokasi persediaan outlet")
			return
		}
	}
	accounts := []struct{ Code, Name, Method string }{{"CASH", "Kas Tunai", "CASH"}, {"QRIS", "QRIS", "QRIS"}, {"DEBIT", "Kartu Debit", "DEBIT"}}
	for _, account := range accounts {
		if _, err := tx.Exec(ctx, `INSERT INTO business_financial_accounts(business_id,outlet_id,code,name,payment_method)
			VALUES($1,$2,$3,$4,$5)`, businessID, outletID, account.Code, account.Name, account.Method); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyiapkan akun keuangan outlet")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pembuatan outlet gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_OUTLET_CREATE", "outlet", outletID, req.Name)
	Created(w, map[string]interface{}{"id": outletID, "business_id": businessID, "name": req.Name, "status": "ACTIVE"})
}

type outletMemberInput struct {
	UserID int64  `json:"user_id"`
	Role   string `json:"role"`
}

func outletBusinessForManager(w http.ResponseWriter, r *http.Request, outletID int64) (int64, bool) {
	user := middleware.User(r)
	if user == nil {
		return 0, false
	}
	if user.Role == "OWNER" {
		businessID, err := manufacturingOwnerBusinessID(r.Context(), user.UserID)
		if err != nil {
			Err(w, http.StatusForbidden, "Bisnis owner tidak ditemukan")
			return 0, false
		}
		var actual int64
		if err := db.Pool.QueryRow(r.Context(), `SELECT business_id FROM outlets WHERE id=$1 AND is_active=TRUE`, outletID).Scan(&actual); err != nil || actual != businessID {
			Err(w, http.StatusForbidden, "Outlet tidak berada di bisnis Anda")
			return 0, false
		}
		return businessID, true
	}
	if user.Role == "DEVELOPER" {
		var businessID int64
		if err := db.Pool.QueryRow(r.Context(), `SELECT business_id FROM outlets WHERE id=$1 AND is_active=TRUE`, outletID).Scan(&businessID); err != nil {
			Err(w, http.StatusNotFound, "Outlet tidak ditemukan")
			return 0, false
		}
		return businessID, true
	}
	Err(w, http.StatusForbidden, "Tidak memiliki akses")
	return 0, false
}

func ManufacturingListOutletMembers(w http.ResponseWriter, r *http.Request) {
	outletID, ok := outletIDFromURL(w, r)
	if !ok {
		return
	}
	if _, ok := outletBusinessForManager(w, r, outletID); !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT om.user_id,u.name,u.username,u.role,om.role,om.is_active
		FROM outlet_members om JOIN users u ON u.id=om.user_id
		WHERE om.outlet_id=$1 ORDER BY om.is_active DESC,u.name`, outletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat anggota outlet")
		return
	}
	defer rows.Close()
	type member struct {
		UserID      int64  `json:"user_id"`
		Name        string `json:"name"`
		Username    string `json:"username"`
		AccountRole string `json:"account_role"`
		OutletRole  string `json:"outlet_role"`
		Active      bool   `json:"is_active"`
	}
	items := []member{}
	for rows.Next() {
		var m member
		if err := rows.Scan(&m.UserID, &m.Name, &m.Username, &m.AccountRole, &m.OutletRole, &m.Active); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca anggota outlet")
			return
		}
		items = append(items, m)
	}
	OK(w, items)
}

func ManufacturingAddOutletMember(w http.ResponseWriter, r *http.Request) {
	outletID, ok := outletIDFromURL(w, r)
	if !ok {
		return
	}
	if _, ok := outletBusinessForManager(w, r, outletID); !ok {
		return
	}
	var req outletMemberInput
	if Decode(r, &req) != nil || req.UserID <= 0 {
		Err(w, http.StatusBadRequest, "ID kasir/staf wajib diisi")
		return
	}
	req.Role = strings.ToUpper(strings.TrimSpace(req.Role))
	switch req.Role {
	case "CASHIER", "MANAGER", "PRODUCTION":
	default:
		Err(w, http.StatusBadRequest, "Peran outlet tidak valid")
		return
	}
	tx, err := db.Pool.Begin(r.Context())
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat mengubah anggota outlet")
		return
	}
	defer tx.Rollback(r.Context())
	var role string
	if err := tx.QueryRow(r.Context(), `SELECT role FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, req.UserID).Scan(&role); err != nil {
		Err(w, http.StatusNotFound, "Akun pengguna tidak ditemukan")
		return
	}
	if role == "OWNER" || role == "DEVELOPER" {
		Err(w, http.StatusBadRequest, "Akun owner/developer tidak ditugaskan sebagai kasir outlet")
		return
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO outlet_members(outlet_id,user_id,role,is_active)
		VALUES($1,$2,$3,TRUE)
		ON CONFLICT(outlet_id,user_id) DO UPDATE SET role=EXCLUDED.role,is_active=TRUE`, outletID, req.UserID, req.Role); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan penugasan outlet")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		Err(w, http.StatusInternalServerError, "Penugasan outlet gagal disimpan")
		return
	}
	manufacturingAudit(r, "OUTLET_MEMBER_ASSIGN", "outlet_member", req.UserID, fmt.Sprintf("outlet %d role %s", outletID, req.Role))
	OK(w, map[string]interface{}{"outlet_id": outletID, "user_id": req.UserID, "role": req.Role, "is_active": true})
}

func ManufacturingRemoveOutletMember(w http.ResponseWriter, r *http.Request) {
	outletID, ok := outletIDFromURL(w, r)
	if !ok {
		return
	}
	businessID, ok := outletBusinessForManager(w, r, outletID)
	if !ok {
		return
	}
	memberID, err := strconv.ParseInt(chi.URLParam(r, "user_id"), 10, 64)
	if err != nil || memberID <= 0 {
		Err(w, http.StatusBadRequest, "ID pengguna tidak valid")
		return
	}
	tag, err := db.Pool.Exec(r.Context(), `UPDATE outlet_members om SET is_active=FALSE
		FROM outlets o WHERE om.outlet_id=o.id AND om.outlet_id=$1 AND om.user_id=$2 AND o.business_id=$3`, outletID, memberID, businessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menonaktifkan anggota outlet")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusNotFound, "Penugasan anggota outlet tidak ditemukan")
		return
	}
	manufacturingAudit(r, "OUTLET_MEMBER_REMOVE", "outlet_member", memberID, fmt.Sprintf("outlet %d", outletID))
	OK(w, map[string]bool{"removed": true})
}

func ManufacturingAddBatchCost(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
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
		Err(w, http.StatusBadRequest, "Biaya produksi tidak valid")
		return
	}
	req.Category = strings.ToUpper(strings.TrimSpace(req.Category))
	req.Description = strings.TrimSpace(req.Description)
	switch req.Category {
	case "LABOUR", "ENERGY", "FRYING_OIL", "OTHER":
	default:
		Err(w, http.StatusBadRequest, "Kategori biaya produksi tidak valid")
		return
	}
	if req.Description == "" || req.Amount <= 0 || req.Amount > 1_000_000_000 {
		Err(w, http.StatusBadRequest, "Keterangan dan nominal biaya wajib diisi")
		return
	}
	tag, err := db.Pool.Exec(r.Context(), `INSERT INTO production_batch_costs(outlet_id,business_id,batch_id,category,description,amount,created_by)
		SELECT $1,$2,$3,$4,$5,$6,$7 WHERE EXISTS(
		  SELECT 1 FROM production_batches WHERE id=$3 AND outlet_id=$1 AND business_id=$2 AND status='IN_PROGRESS'
		)`, c.OutletID, c.BusinessID, id, req.Category, req.Description, req.Amount, manufacturingUserID(r))
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal menyimpan biaya batch")
		return
	}
	if tag.RowsAffected() == 0 {
		Err(w, http.StatusConflict, "Biaya hanya dapat dicatat pada batch yang sedang berjalan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_COST", "production_batch", id, req.Category+" Rp"+strconv.FormatInt(req.Amount, 10))
	OK(w, map[string]bool{"saved": true})
}

type additionalBatchIssueInput struct {
	Quantity string `json:"quantity"`
	UnitCode string `json:"unit_code"`
}

func ManufacturingAddBatchMaterialIssue(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	batchID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || batchID <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	materialID, err := strconv.ParseInt(chi.URLParam(r, "material_id"), 10, 64)
	if err != nil || materialID <= 0 {
		Err(w, http.StatusBadRequest, "ID bahan tidak valid")
		return
	}
	var req additionalBatchIssueInput
	if Decode(r, &req) != nil {
		Err(w, http.StatusBadRequest, "Jumlah bahan tambahan tidak valid")
		return
	}
	qty, err := parseQty(req.Quantity, false)
	if err != nil {
		Err(w, http.StatusBadRequest, "Jumlah bahan harus lebih besar dari nol")
		return
	}
	unit, err := resolveMaterialUnit(r.Context(), db.Pool, c.BusinessID, materialID, strings.TrimSpace(req.UnitCode))
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	baseQty := qty.Mul(unit.Factor)
	tx, err := db.Pool.Begin(r.Context())
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat mengeluarkan bahan tambahan")
		return
	}
	defer tx.Rollback(r.Context())
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT status FROM production_batches
		WHERE id=$1 AND business_id=$2 AND outlet_id=$3 FOR UPDATE`, batchID, c.BusinessID, c.OutletID).Scan(&status); err != nil || status != "IN_PROGRESS" {
		Err(w, http.StatusConflict, "Bahan tambahan hanya dapat dikeluarkan untuk batch yang sedang berjalan")
		return
	}
	var batchMaterialID int64
	if err := tx.QueryRow(r.Context(), `SELECT id FROM production_batch_materials WHERE batch_id=$1 AND material_id=$2 AND business_id=$3`, batchID, materialID, c.BusinessID).Scan(&batchMaterialID); err != nil {
		Err(w, http.StatusBadRequest, "Bahan tidak termasuk resep batch")
		return
	}
	if err := manufacturingIssueToWIP(r.Context(), tx, c, batchID, batchMaterialID, materialID, baseQty, manufacturingUserID(r)); err != nil {
		Err(w, http.StatusConflict, err.Error())
		return
	}
	if _, err := tx.Exec(r.Context(), `UPDATE production_batch_materials
		SET issued_qty_base=issued_qty_base+$1 WHERE id=$2 AND batch_id=$3`, decimalString(baseQty), batchMaterialID, batchID); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memperbarui jumlah bahan yang dikeluarkan")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		Err(w, http.StatusInternalServerError, "Pengeluaran bahan tambahan gagal disimpan")
		return
	}
	manufacturingAudit(r, "MANUFACTURING_BATCH_ADDITIONAL_ISSUE", "production_batch", batchID, fmt.Sprintf("material %d +%s %s", materialID, qty.String(), req.UnitCode))
	OK(w, map[string]interface{}{"issued": true, "base_quantity": decimalString(baseQty), "base_unit": unit.BaseUnit})
}

func canViewManufacturingCost(role string) bool {
	return role == "OWNER" || role == "DEVELOPER"
}

func ManufacturingListFinishedGoodsLots(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	productID := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("product_id")); raw != "" {
		var err error
		productID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || productID <= 0 {
			Err(w, http.StatusBadRequest, "product_id tidak valid")
			return
		}
	}
	rows, err := db.Pool.Query(r.Context(), `SELECT l.id,l.lot_code,l.product_id,l.packaged_business_product_id,p.name,l.batch_id,b.batch_code,l.packaging_run_id,
		       l.total_qty,l.available_qty,l.unit_cost,l.total_cost,l.packed_at,l.expires_at,l.status
		FROM finished_goods_lots l
		JOIN products p ON p.id=l.product_id AND p.outlet_id=l.outlet_id
		JOIN production_batches b ON b.id=l.batch_id
		WHERE l.business_id=$1 AND l.outlet_id=$2 AND l.status='AVAILABLE' AND l.available_qty>0
		  AND ($3=0 OR l.product_id=$3)
		ORDER BY l.packed_at DESC,l.id DESC LIMIT 500`, c.BusinessID, c.OutletID, productID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat batch produk siap jual")
		return
	}
	defer rows.Close()
	type lot struct {
		ID                int64      `json:"id"`
		Code              string     `json:"lot_code"`
		ProductID         int64      `json:"product_id"`
		BusinessProductID int64      `json:"packaged_business_product_id"`
		ProductName       string     `json:"product_name"`
		BatchID           int64      `json:"production_batch_id"`
		BatchCode         string     `json:"batch_code"`
		PackagingRunID    int64      `json:"packaging_run_id"`
		Total             int        `json:"total_qty"`
		Available         int        `json:"available_qty"`
		UnitCost          *int64     `json:"unit_cost,omitempty"`
		TotalCost         *int64     `json:"total_cost,omitempty"`
		PackedAt          time.Time  `json:"packed_at"`
		ExpiresAt         *time.Time `json:"expires_at"`
		Status            string     `json:"status"`
	}
	items := []lot{}
	for rows.Next() {
		var x lot
		var unitCost, totalCost int64
		if err := rows.Scan(&x.ID, &x.Code, &x.ProductID, &x.BusinessProductID, &x.ProductName, &x.BatchID, &x.BatchCode, &x.PackagingRunID,
			&x.Total, &x.Available, &unitCost, &totalCost, &x.PackedAt, &x.ExpiresAt, &x.Status); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca batch barang jadi")
			return
		}
		if user := middleware.User(r); user != nil {
			canViewCost := canViewManufacturingCost(user.Role)
			if !canViewCost {
				var permissionErr error
				canViewCost, permissionErr = userHasBusinessPermission(r.Context(), user.UserID, user.Role, c.OutletID, "sales.view_cost")
				if permissionErr != nil {
					Err(w, http.StatusInternalServerError, "Gagal memverifikasi izin melihat HPP")
					return
				}
			}
			if canViewCost {
				x.UnitCost = &unitCost
				x.TotalCost = &totalCost
			}
		}
		items = append(items, x)
	}
	OK(w, items)
}

// ManufacturingListBatchChecks returns the immutable QC log for an outlet-scoped batch.
func ManufacturingListBatchChecks(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT qc.id,qc.check_code,qc.observed,qc.result,qc.notes,qc.checked_at,
		       COALESCE(u.name,'') AS checked_by_name
		FROM production_batch_checks qc
		JOIN production_batches b ON b.id=qc.batch_id AND b.outlet_id=qc.outlet_id
		LEFT JOIN users u ON u.id=qc.checked_by
		WHERE qc.batch_id=$1 AND qc.outlet_id=$2
		ORDER BY qc.checked_at DESC,qc.id DESC
	`, id, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat riwayat pemeriksaan batch")
		return
	}
	defer rows.Close()
	type check struct {
		ID            int64     `json:"id"`
		Code          string    `json:"check_code"`
		Observed      string    `json:"observed"`
		Result        string    `json:"result"`
		Notes         string    `json:"notes"`
		CheckedAt     time.Time `json:"checked_at"`
		CheckedByName string    `json:"checked_by_name"`
	}
	items := make([]check, 0)
	for rows.Next() {
		var item check
		if err := rows.Scan(&item.ID, &item.Code, &item.Observed, &item.Result, &item.Notes, &item.CheckedAt, &item.CheckedByName); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca riwayat pemeriksaan batch")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca riwayat pemeriksaan batch")
		return
	}
	OK(w, items)
}

// ManufacturingListPackagingChecks returns the immutable QC log for a packaging run.
func ManufacturingListPackagingChecks(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID pengemasan tidak valid")
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT qc.id,qc.check_code,qc.observed,qc.result,qc.notes,qc.checked_at,
		       COALESCE(u.name,'') AS checked_by_name
		FROM packaging_run_checks qc
		JOIN packaging_runs pr ON pr.id=qc.packaging_run_id
		LEFT JOIN users u ON u.id=qc.checked_by
		WHERE qc.packaging_run_id=$1 AND qc.business_id=$2 AND qc.outlet_id=$3 AND pr.outlet_id=$3
		ORDER BY qc.checked_at DESC,qc.id DESC
	`, id, c.BusinessID, c.OutletID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat riwayat pemeriksaan kemasan")
		return
	}
	defer rows.Close()
	type check struct {
		ID            int64     `json:"id"`
		Code          string    `json:"check_code"`
		Observed      string    `json:"observed"`
		Result        string    `json:"result"`
		Notes         string    `json:"notes"`
		CheckedAt     time.Time `json:"checked_at"`
		CheckedByName string    `json:"checked_by_name"`
	}
	items := make([]check, 0)
	for rows.Next() {
		var item check
		if err := rows.Scan(&item.ID, &item.Code, &item.Observed, &item.Result, &item.Notes, &item.CheckedAt, &item.CheckedByName); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca riwayat pemeriksaan kemasan")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca riwayat pemeriksaan kemasan")
		return
	}
	OK(w, items)
}

// ManufacturingListOutletPackagedProducts returns POS items at another outlet
// that match a packaged business product. It is used only for transfer mapping.
func ManufacturingListOutletPackagedProducts(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	outletID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || outletID <= 0 || outletID == c.OutletID {
		Err(w, http.StatusBadRequest, "Outlet tujuan tidak valid")
		return
	}
	var businessID int64
	if err := db.Pool.QueryRow(r.Context(), `SELECT business_id FROM outlets WHERE id=$1 AND is_active=TRUE`, outletID).Scan(&businessID); err != nil || businessID != c.BusinessID {
		Err(w, http.StatusForbidden, "Outlet tujuan harus berada dalam bisnis yang sama")
		return
	}
	// Cross-outlet stock/catalog visibility is reserved for business owners
	// and developers, or staff who are explicitly assigned to the target.
	if user := middleware.User(r); user != nil && user.Role != "OWNER" && user.Role != "DEVELOPER" {
		var assigned bool
		if err := db.Pool.QueryRow(r.Context(), `
			SELECT EXISTS(SELECT 1 FROM outlet_members WHERE outlet_id=$1 AND user_id=$2 AND is_active=TRUE)
		`, outletID, user.UserID).Scan(&assigned); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal memverifikasi akses outlet tujuan")
			return
		}
		if !assigned {
			Err(w, http.StatusForbidden, "Anda tidak memiliki akses ke outlet tujuan")
			return
		}
	}
	var businessProductID int64
	if raw := strings.TrimSpace(r.URL.Query().Get("business_product_id")); raw != "" {
		businessProductID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || businessProductID <= 0 {
			Err(w, http.StatusBadRequest, "Produk bisnis tidak valid")
			return
		}
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT p.id,COALESCE(p.sku,''),p.name,p.business_product_id,p.stock,p.unit
		FROM products p JOIN business_products bp ON bp.id=p.business_product_id
		WHERE p.outlet_id=$1 AND bp.business_id=$2 AND p.is_active=TRUE
		  AND bp.product_kind='PACKAGED' AND ($3=0 OR p.business_product_id=$3)
		ORDER BY p.name,p.id
	`, outletID, c.BusinessID, businessProductID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat produk outlet tujuan")
		return
	}
	defer rows.Close()
	type product struct {
		ID                int64  `json:"id"`
		SKU               string `json:"sku"`
		Name              string `json:"name"`
		BusinessProductID int64  `json:"business_product_id"`
		Stock             int    `json:"stock"`
		Unit              string `json:"unit"`
	}
	items := make([]product, 0)
	for rows.Next() {
		var item product
		if err := rows.Scan(&item.ID, &item.SKU, &item.Name, &item.BusinessProductID, &item.Stock, &item.Unit); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca produk outlet tujuan")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca produk outlet tujuan")
		return
	}
	OK(w, items)
}

// ManufacturingListMaterialLots lists transferable raw-material lots at the current outlet.
func ManufacturingListMaterialLots(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT ml.id,ml.lot_code,rm.id,rm.name,rm.base_unit_code,ml.on_hand_qty::text,
		       ml.supplier_name,ml.expires_at,ml.received_at
		FROM material_lots ml JOIN raw_materials rm ON rm.id=ml.material_id
		WHERE ml.business_id=$1 AND ml.outlet_id=$2 AND ml.location_id=$3 AND ml.on_hand_qty>0
		ORDER BY ml.expires_at ASC NULLS LAST,ml.received_at,ml.id
		LIMIT 500
	`, c.BusinessID, c.OutletID, c.RawLocID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat lot bahan baku")
		return
	}
	defer rows.Close()
	type lot struct {
		ID           int64      `json:"id"`
		Code         string     `json:"lot_code"`
		MaterialID   int64      `json:"material_id"`
		MaterialName string     `json:"material_name"`
		UnitCode     string     `json:"unit_code"`
		OnHand       string     `json:"on_hand_qty"`
		Supplier     string     `json:"supplier_name"`
		ExpiresAt    *time.Time `json:"expires_at"`
		ReceivedAt   time.Time  `json:"received_at"`
	}
	items := make([]lot, 0)
	for rows.Next() {
		var item lot
		if err := rows.Scan(&item.ID, &item.Code, &item.MaterialID, &item.MaterialName, &item.UnitCode, &item.OnHand, &item.Supplier, &item.ExpiresAt, &item.ReceivedAt); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca lot bahan baku")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca lot bahan baku")
		return
	}
	OK(w, items)
}
