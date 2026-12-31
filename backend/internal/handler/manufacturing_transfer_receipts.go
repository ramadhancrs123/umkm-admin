package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/neuralforgeio/internal/db"
)

type manufacturingTransferReceiptItemInput struct {
	TransferItemID int64  `json:"transfer_item_id"`
	ReceivedQty    string `json:"received_qty"`
	DamagedQty     string `json:"damaged_qty"`
	Note           string `json:"note"`
}

type manufacturingTransferReceiveInput struct {
	Items []manufacturingTransferReceiptItemInput `json:"items"`
}

type manufacturingTransferReceipt struct {
	Accepted decimal.Decimal
	Damaged  decimal.Decimal
	Short    decimal.Decimal
	Note     string
}

type manufacturingTransferLine struct {
	ID                                                           int64
	Type                                                         string
	MaterialLot, BulkLot, FinishedLot, DestProduct, DestLocation *int64
	PlannedQty, Cost                                             string
	Receipt                                                      manufacturingTransferReceipt
}

func parseTransferReceiptQuantity(raw string) (decimal.Decimal, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return decimal.Zero, nil
	}
	value, err := decimal.NewFromString(raw)
	if err != nil || value.IsNegative() {
		return decimal.Zero, fmt.Errorf("kuantitas penerimaan harus angka desimal non-negatif")
	}
	return value, nil
}

func buildTransferReceipts(lines []manufacturingTransferLine, inputs []manufacturingTransferReceiptItemInput) (map[int64]manufacturingTransferReceipt, error) {
	explicit := len(inputs) > 0
	inputByID := make(map[int64]manufacturingTransferReceiptItemInput, len(inputs))
	for _, input := range inputs {
		if input.TransferItemID <= 0 {
			return nil, fmt.Errorf("transfer_item_id wajib diisi")
		}
		if _, exists := inputByID[input.TransferItemID]; exists {
			return nil, fmt.Errorf("item transfer dikirim lebih dari sekali")
		}
		inputByID[input.TransferItemID] = input
	}
	if explicit && len(inputByID) != len(lines) {
		return nil, fmt.Errorf("setiap item transfer wajib memiliki hasil pemeriksaan penerimaan")
	}

	result := make(map[int64]manufacturingTransferReceipt, len(lines))
	for _, line := range lines {
		planned, err := decimal.NewFromString(line.PlannedQty)
		if err != nil || !planned.IsPositive() {
			return nil, fmt.Errorf("kuantitas rencana item transfer tidak valid")
		}
		receipt := manufacturingTransferReceipt{Accepted: planned}
		if explicit {
			input, exists := inputByID[line.ID]
			if !exists {
				return nil, fmt.Errorf("hasil penerimaan untuk item transfer %d belum diisi", line.ID)
			}
			accepted, err := parseTransferReceiptQuantity(input.ReceivedQty)
			if err != nil {
				return nil, err
			}
			damaged, err := parseTransferReceiptQuantity(input.DamagedQty)
			if err != nil {
				return nil, err
			}
			total := accepted.Add(damaged)
			if total.GreaterThan(planned) {
				return nil, fmt.Errorf("jumlah baik dan rusak melebihi kuantitas yang dikirim")
			}
			receipt.Accepted = accepted
			receipt.Damaged = damaged
			receipt.Short = planned.Sub(total)
			receipt.Note = strings.TrimSpace(input.Note)
			if (receipt.Damaged.IsPositive() || receipt.Short.IsPositive()) && receipt.Note == "" {
				return nil, fmt.Errorf("catatan wajib diisi bila ada barang rusak atau kurang")
			}
			if len(receipt.Note) > 1000 {
				return nil, fmt.Errorf("catatan penerimaan maksimal 1000 karakter")
			}
			delete(inputByID, line.ID)
		}
		if line.Type == "FINISHED_GOOD" {
			for _, quantity := range []decimal.Decimal{receipt.Accepted, receipt.Damaged} {
				if !quantity.Equal(quantity.Truncate(0)) {
					return nil, fmt.Errorf("jumlah kemasan harus berupa bilangan bulat")
				}
			}
		}
		result[line.ID] = receipt
	}
	if explicit && len(inputByID) != 0 {
		return nil, fmt.Errorf("item penerimaan bukan bagian dari transfer ini")
	}
	return result, nil
}

func receiveManufacturingTransfer(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID transfer tidak valid")
		return
	}

	var request manufacturingTransferReceiveInput
	if r.Body != nil {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			Err(w, http.StatusBadRequest, "Data penerimaan transfer tidak dapat dibaca")
			return
		}
		if strings.TrimSpace(string(body)) != "" {
			if err := json.Unmarshal(body, &request); err != nil {
				Err(w, http.StatusBadRequest, "Format data penerimaan transfer tidak valid")
				return
			}
		}
	}

	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat menerima transfer")
		return
	}
	defer tx.Rollback(ctx)

	var status, code string
	var source, destination int64
	if err := tx.QueryRow(ctx, `
		SELECT status,transfer_code,source_outlet_id,destination_outlet_id
		FROM inventory_transfers
		WHERE id=$1 AND business_id=$2
		FOR UPDATE
	`, id, c.BusinessID).Scan(&status, &code, &source, &destination); err != nil {
		Err(w, http.StatusNotFound, "Transfer tidak ditemukan")
		return
	}
	if destination != c.OutletID {
		Err(w, http.StatusForbidden, "Hanya outlet tujuan yang dapat menerima transfer")
		return
	}
	if status != "IN_TRANSIT" {
		Err(w, http.StatusConflict, "Transfer belum dikirim atau sudah diterima")
		return
	}

	rows, err := tx.Query(ctx, `
		SELECT i.id,i.item_type,i.material_lot_id,i.bulk_lot_id,i.finished_goods_lot_id,
		       i.destination_product_id,i.destination_location_id,
		       i.planned_qty::text,i.unit_cost_snapshot::text
		FROM inventory_transfer_items i
		WHERE i.transfer_id=$1 AND i.business_id=$2
		ORDER BY i.id
		FOR UPDATE
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca isi transfer")
		return
	}
	lines := make([]manufacturingTransferLine, 0)
	for rows.Next() {
		var line manufacturingTransferLine
		if err := rows.Scan(&line.ID, &line.Type, &line.MaterialLot, &line.BulkLot, &line.FinishedLot,
			&line.DestProduct, &line.DestLocation, &line.PlannedQty, &line.Cost); err != nil {
			rows.Close()
			Err(w, http.StatusInternalServerError, "Gagal membaca item transfer")
			return
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		Err(w, http.StatusInternalServerError, "Gagal membaca item transfer")
		return
	}
	rows.Close()
	if len(lines) == 0 {
		Err(w, http.StatusConflict, "Transfer tidak memiliki barang")
		return
	}

	receipts, err := buildTransferReceipts(lines, request.Items)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}
	receiptItems := make([]map[string]interface{}, 0, len(lines))
	for index := range lines {
		line := &lines[index]
		line.Receipt = receipts[line.ID]
		unitCost, parseCostErr := decimal.NewFromString(line.Cost)
		if parseCostErr != nil || unitCost.IsNegative() {
			Err(w, http.StatusConflict, "Snapshot biaya transfer tidak valid")
			return
		}

		switch line.Type {
		case "MATERIAL":
			if line.MaterialLot == nil || line.DestLocation == nil {
				Err(w, http.StatusConflict, "Referensi lot bahan atau lokasi tujuan tidak lengkap")
				return
			}
			var materialID int64
			var supplier, supplierLot string
			if err := tx.QueryRow(ctx, `
				SELECT material_id,supplier_name,lot_code
				FROM material_lots
				WHERE id=$1 AND business_id=$2 AND outlet_id=$3
			`, *line.MaterialLot, c.BusinessID, source).Scan(&materialID, &supplier, &supplierLot); err != nil {
				Err(w, http.StatusConflict, "Lot bahan asal tidak ditemukan")
				return
			}
			if line.Receipt.Accepted.IsPositive() {
				if err := receiveTransferredMaterialLot(ctx, tx, c, id, manufacturingUserID(r), materialID, *line.DestLocation,
					*line.MaterialLot, supplier, supplierLot, line.Receipt.Accepted, unitCost,
					fmt.Sprintf("TRF-%d-M%d", id, line.ID), "Penerimaan transfer "+code); err != nil {
					Err(w, http.StatusInternalServerError, "Gagal mencatat bahan baik di outlet tujuan")
					return
				}
			}
			if line.Receipt.Damaged.IsPositive() {
				if c.HoldLocID <= 0 {
					Err(w, http.StatusConflict, "Lokasi karantina outlet tujuan tidak tersedia")
					return
				}
				quarantineNote := "Rusak saat transfer " + code + ": " + line.Receipt.Note
				if err := receiveTransferredMaterialLot(ctx, tx, c, id, manufacturingUserID(r), materialID, c.HoldLocID,
					*line.MaterialLot, supplier, supplierLot, line.Receipt.Damaged, unitCost,
					fmt.Sprintf("TRF-%d-M%d-DAMAGED", id, line.ID), quarantineNote); err != nil {
					Err(w, http.StatusInternalServerError, "Gagal mencatat bahan rusak ke karantina")
					return
				}
			}

		case "BULK":
			if line.BulkLot == nil {
				Err(w, http.StatusConflict, "Referensi lot curah tidak lengkap")
				return
			}
			var businessProductID, batchID int64
			if err := tx.QueryRow(ctx, `
				SELECT business_product_id,batch_id
				FROM bulk_inventory_lots
				WHERE id=$1 AND business_id=$2 AND outlet_id=$3
			`, *line.BulkLot, c.BusinessID, source).Scan(&businessProductID, &batchID); err != nil {
				Err(w, http.StatusConflict, "Lot curah asal tidak ditemukan")
				return
			}
			if line.Receipt.Accepted.IsPositive() {
				if err := receiveTransferredBulkLot(ctx, tx, c, businessProductID, batchID,
					line.Receipt.Accepted, unitCost, "AVAILABLE", fmt.Sprintf("TRF-BULK-%d-%d", id, line.ID)); err != nil {
					Err(w, http.StatusInternalServerError, "Gagal mencatat lot curah baik di outlet tujuan")
					return
				}
			}
			if line.Receipt.Damaged.IsPositive() {
				if err := receiveTransferredBulkLot(ctx, tx, c, businessProductID, batchID,
					line.Receipt.Damaged, unitCost, "HOLD", fmt.Sprintf("TRF-BULK-%d-%d-DAMAGED", id, line.ID)); err != nil {
					Err(w, http.StatusInternalServerError, "Gagal mencatat lot curah rusak ke karantina")
					return
				}
			}

		case "FINISHED_GOOD":
			if line.FinishedLot == nil || line.DestProduct == nil {
				Err(w, http.StatusConflict, "Referensi lot atau produk tujuan tidak lengkap")
				return
			}
			var packagedBusinessProductID, profileID, packagingRunID, bulkLotID, batchID int64
			if err := tx.QueryRow(ctx, `
				SELECT packaged_business_product_id,packaging_profile_id,packaging_run_id,bulk_lot_id,batch_id
				FROM finished_goods_lots
				WHERE id=$1 AND business_id=$2 AND outlet_id=$3
			`, *line.FinishedLot, c.BusinessID, source).Scan(
				&packagedBusinessProductID, &profileID, &packagingRunID, &bulkLotID, &batchID); err != nil {
				Err(w, http.StatusConflict, "Lot barang jadi asal tidak ditemukan")
				return
			}
			if line.Receipt.Accepted.IsPositive() {
				if err := receiveTransferredFinishedGoods(ctx, tx, c, *line.DestProduct,
					packagedBusinessProductID, profileID, packagingRunID, bulkLotID, batchID,
					line.Receipt.Accepted, unitCost, "AVAILABLE", fmt.Sprintf("TRF-FG-%d-%d", id, line.ID),
					"Transfer diterima "+code, manufacturingUserID(r)); err != nil {
					Err(w, http.StatusConflict, "Gagal mencatat produk baik di outlet tujuan")
					return
				}
			}
			if line.Receipt.Damaged.IsPositive() {
				if err := receiveTransferredFinishedGoods(ctx, tx, c, *line.DestProduct,
					packagedBusinessProductID, profileID, packagingRunID, bulkLotID, batchID,
					line.Receipt.Damaged, unitCost, "HOLD", fmt.Sprintf("TRF-FG-%d-%d-DAMAGED", id, line.ID),
					"Rusak saat transfer "+code+": "+line.Receipt.Note, manufacturingUserID(r)); err != nil {
					Err(w, http.StatusConflict, "Gagal mencatat produk rusak ke karantina")
					return
				}
			}

		default:
			Err(w, http.StatusConflict, "Jenis barang transfer tidak dikenal")
			return
		}

		if _, err := tx.Exec(ctx, `
			UPDATE inventory_transfer_items
			SET received_qty=$1,damaged_qty=$2,short_qty=$3,received_note=$4
			WHERE id=$5 AND transfer_id=$6
		`, decimalString(line.Receipt.Accepted), decimalString(line.Receipt.Damaged),
			decimalString(line.Receipt.Short), line.Receipt.Note, line.ID, id); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menyimpan hasil pemeriksaan transfer")
			return
		}
		receiptItems = append(receiptItems, map[string]interface{}{
			"transfer_item_id": line.ID,
			"item_type":        line.Type,
			"received_qty":     decimalString(line.Receipt.Accepted),
			"damaged_qty":      decimalString(line.Receipt.Damaged),
			"short_qty":        decimalString(line.Receipt.Short),
			"note":             line.Receipt.Note,
		})
	}

	transferTag, transferErr := tx.Exec(ctx, `
		UPDATE inventory_transfers
		SET status='RECEIVED',received_by=$1,received_at=NOW()
		WHERE id=$2 AND status='IN_TRANSIT' AND destination_outlet_id=$3
	`, manufacturingUserID(r), id, c.OutletID)
	if transferErr != nil || transferTag.RowsAffected() != 1 {
		Err(w, http.StatusConflict, "Status transfer berubah; muat ulang sebelum menerima")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Penerimaan transfer gagal disimpan")
		return
	}
	manufacturingAudit(r, "INVENTORY_TRANSFER_RECEIVE", "inventory_transfer", id,
		fmt.Sprintf("%s; %d item diperiksa", code, len(receiptItems)))
	OK(w, map[string]interface{}{
		"status": "RECEIVED", "transfer_code": code,
		"items": receiptItems,
	})
}

func receiveTransferredMaterialLot(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	transferID, userID, materialID, destinationLocationID, sourceLotID int64, supplier, supplierLot string,
	quantity, unitCost decimal.Decimal, lotCode, note string) error {
	if !quantity.IsPositive() {
		return nil
	}
	var newLotID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO material_lots
		 (business_id,outlet_id,material_id,location_id,lot_code,supplier_name,supplier_lot_code,
		  received_qty,on_hand_qty,unit_cost,parent_lot_id,note,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$10,$11,$12) RETURNING id
	`, c.BusinessID, c.OutletID, materialID, destinationLocationID, lotCode, supplier, supplierLot,
		decimalString(quantity), decimalString(unitCost), sourceLotID, note, userID).Scan(&newLotID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO material_stock_balances(business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
		VALUES($1,$2,$3,$4,0,0,0) ON CONFLICT(outlet_id,location_id,material_id) DO NOTHING
	`, c.BusinessID, c.OutletID, destinationLocationID, materialID); err != nil {
		return err
	}
	var oldQtyRaw, oldCostRaw string
	if err := tx.QueryRow(ctx, `
		SELECT on_hand_qty::text,average_unit_cost::text
		FROM material_stock_balances
		WHERE outlet_id=$1 AND location_id=$2 AND material_id=$3
		FOR UPDATE
	`, c.OutletID, destinationLocationID, materialID).Scan(&oldQtyRaw, &oldCostRaw); err != nil {
		return err
	}
	oldQty, err := decimal.NewFromString(oldQtyRaw)
	if err != nil {
		return err
	}
	oldCost, err := decimal.NewFromString(oldCostRaw)
	if err != nil {
		return err
	}
	newQty := oldQty.Add(quantity)
	newCost := unitCost
	if oldQty.IsPositive() {
		newCost = oldQty.Mul(oldCost).Add(quantity.Mul(unitCost)).Div(newQty)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE material_stock_balances
		SET on_hand_qty=$1,average_unit_cost=$2,updated_at=NOW()
		WHERE outlet_id=$3 AND location_id=$4 AND material_id=$5
	`, decimalString(newQty), decimalString(newCost), c.OutletID, destinationLocationID, materialID)
	if err != nil || tag.RowsAffected() != 1 {
		if err != nil {
			return err
		}
		return fmt.Errorf("saldo bahan tujuan tidak berubah")
	}
	return manufacturingAddMovement(ctx, tx, c, materialID, destinationLocationID, 0, newLotID,
		"TRANSFER_IN", quantity, unitCost, quantity.Mul(unitCost).Round(0).IntPart(),
		"INVENTORY_TRANSFER", transferID, note, "", userID)
}

func receiveTransferredBulkLot(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	businessProductID, batchID int64, quantity, unitCost decimal.Decimal, status, lotCode string) error {
	if !quantity.IsPositive() {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO bulk_inventory_lots
		 (business_id,outlet_id,business_product_id,batch_id,lot_code,produced_qty_g,available_qty_g,
		  reserved_qty_g,unit_cost_per_g,total_cost,status)
		VALUES($1,$2,$3,$4,$5,$6,$6,0,$7,$8,$9)
	`, c.BusinessID, c.OutletID, businessProductID, batchID, lotCode,
		decimalString(quantity), decimalString(unitCost), quantity.Mul(unitCost).Round(0).IntPart(), status)
	return err
}

func receiveTransferredFinishedGoods(ctx context.Context, tx pgx.Tx, c *manufacturingContext,
	destinationProductID, packagedBusinessProductID, profileID, packagingRunID, bulkLotID, batchID int64,
	quantity, unitCost decimal.Decimal, status, lotCode, note string, userID int64) error {
	if !quantity.IsPositive() {
		return nil
	}
	if !quantity.Equal(quantity.Truncate(0)) {
		return fmt.Errorf("jumlah kemasan harus bulat")
	}
	packCount := int(quantity.IntPart())
	unitCostInt := unitCost.Round(0).IntPart()
	if status == "AVAILABLE" {
		var oldStock int
		var oldCost int64
		if err := tx.QueryRow(ctx, `
			SELECT stock,cost FROM products
			WHERE id=$1 AND outlet_id=$2 AND business_product_id=$3 AND is_active=TRUE
			FOR UPDATE
		`, destinationProductID, c.OutletID, packagedBusinessProductID).Scan(&oldStock, &oldCost); err != nil {
			return err
		}
		newStock := oldStock + packCount
		newCost := unitCostInt
		if newStock > 0 {
			newCost = decimal.NewFromInt(int64(oldStock)).Mul(decimal.NewFromInt(oldCost)).
				Add(decimal.NewFromInt(int64(packCount)).Mul(decimal.NewFromInt(unitCostInt))).
				Div(decimal.NewFromInt(int64(newStock))).Round(0).IntPart()
		}
		tag, err := tx.Exec(ctx, `
			UPDATE products SET stock=$1,cost=$2
			WHERE id=$3 AND outlet_id=$4
		`, newStock, newCost, destinationProductID, c.OutletID)
		if err != nil || tag.RowsAffected() != 1 {
			if err != nil {
				return err
			}
			return fmt.Errorf("stok produk tujuan tidak berubah")
		}
	}
	var newLotID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO finished_goods_lots
		 (business_id,outlet_id,product_id,packaged_business_product_id,packaging_profile_id,
		  packaging_run_id,bulk_lot_id,batch_id,lot_code,total_qty,available_qty,unit_cost,total_cost,status)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10,$11,$12,$13)
		RETURNING id
	`, c.BusinessID, c.OutletID, destinationProductID, packagedBusinessProductID,
		profileID, packagingRunID, bulkLotID, batchID, lotCode, packCount,
		unitCostInt, unitCostInt*int64(packCount), status).Scan(&newLotID); err != nil {
		return err
	}
	if status == "AVAILABLE" {
		_, err := tx.Exec(ctx, `
			INSERT INTO stock_movements(product_id,type,qty,unit_cost,note,user_id,finished_goods_lot_id)
			VALUES($1,'IN',$2,$3,$4,$5,$6)
		`, destinationProductID, packCount, unitCostInt, note, userID, newLotID)
		return err
	}
	return nil
}

func ManufacturingGetTransfer(w http.ResponseWriter, r *http.Request) {
	c, ok := manufacturingScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, http.StatusBadRequest, "ID transfer tidak valid")
		return
	}
	type transferHeader struct {
		ID                    int64      `json:"id"`
		Code                  string     `json:"transfer_code"`
		SourceOutletID        int64      `json:"source_outlet_id"`
		SourceOutletName      string     `json:"source_outlet_name"`
		DestinationOutletID   int64      `json:"destination_outlet_id"`
		DestinationOutletName string     `json:"destination_outlet_name"`
		Status                string     `json:"status"`
		Note                  string     `json:"note"`
		CreatedAt             time.Time  `json:"created_at"`
		ShippedAt             *time.Time `json:"shipped_at"`
		ReceivedAt            *time.Time `json:"received_at"`
	}
	var header transferHeader
	if err := db.Pool.QueryRow(r.Context(), `
		SELECT t.id,t.transfer_code,t.source_outlet_id,so.name,t.destination_outlet_id,destination_o.name,
		       t.status,t.note,t.created_at,t.shipped_at,t.received_at
		FROM inventory_transfers t
		JOIN outlets so ON so.id=t.source_outlet_id
		JOIN outlets destination_o ON destination_o.id=t.destination_outlet_id
		WHERE t.id=$1 AND t.business_id=$2
		  AND (t.source_outlet_id=$3 OR t.destination_outlet_id=$3)
	`, id, c.BusinessID, c.OutletID).Scan(
		&header.ID, &header.Code, &header.SourceOutletID, &header.SourceOutletName,
		&header.DestinationOutletID, &header.DestinationOutletName, &header.Status,
		&header.Note, &header.CreatedAt, &header.ShippedAt, &header.ReceivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			Err(w, http.StatusNotFound, "Transfer tidak ditemukan")
		} else {
			Err(w, http.StatusInternalServerError, "Gagal memuat rincian transfer")
		}
		return
	}
	type transferLineResponse struct {
		ID                     int64  `json:"id"`
		ItemType               string `json:"item_type"`
		MaterialLotID          *int64 `json:"material_lot_id"`
		BulkLotID              *int64 `json:"bulk_lot_id"`
		FinishedGoodsLotID     *int64 `json:"finished_goods_lot_id"`
		DestinationProductID   *int64 `json:"destination_product_id"`
		DestinationProductName string `json:"destination_product_name"`
		SourceLotCode          string `json:"source_lot_code"`
		MaterialName           string `json:"material_name"`
		UnitCode               string `json:"unit_code"`
		PlannedQty             string `json:"planned_qty"`
		ReceivedQty            string `json:"received_qty"`
		DamagedQty             string `json:"damaged_qty"`
		ShortQty               string `json:"short_qty"`
		ReceivedNote           string `json:"received_note"`
		UnitCostSnapshot       string `json:"unit_cost_snapshot"`
	}
	rows, err := db.Pool.Query(r.Context(), `
		SELECT i.id,i.item_type,i.material_lot_id,i.bulk_lot_id,i.finished_goods_lot_id,
		       i.destination_product_id,COALESCE(p.name,''),
		       COALESCE(ml.lot_code,bl.lot_code,fg.lot_code,''),
		       COALESCE(m.name,''),COALESCE(m.base_unit_code,CASE WHEN i.item_type='BULK' THEN 'g' ELSE 'pcs' END),
		       i.planned_qty::text,i.received_qty::text,i.damaged_qty::text,i.short_qty::text,
		       i.received_note,i.unit_cost_snapshot::text
		FROM inventory_transfer_items i
		LEFT JOIN material_lots ml ON ml.id=i.material_lot_id
		LEFT JOIN raw_materials m ON m.id=ml.material_id
		LEFT JOIN bulk_inventory_lots bl ON bl.id=i.bulk_lot_id
		LEFT JOIN finished_goods_lots fg ON fg.id=i.finished_goods_lot_id
		LEFT JOIN products p ON p.id=i.destination_product_id
		WHERE i.transfer_id=$1 AND i.business_id=$2
		ORDER BY i.id
	`, id, c.BusinessID)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Gagal memuat item transfer")
		return
	}
	defer rows.Close()
	items := make([]transferLineResponse, 0)
	for rows.Next() {
		var item transferLineResponse
		if err := rows.Scan(&item.ID, &item.ItemType, &item.MaterialLotID, &item.BulkLotID,
			&item.FinishedGoodsLotID, &item.DestinationProductID, &item.DestinationProductName,
			&item.SourceLotCode, &item.MaterialName, &item.UnitCode, &item.PlannedQty, &item.ReceivedQty,
			&item.DamagedQty, &item.ShortQty, &item.ReceivedNote, &item.UnitCostSnapshot); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal membaca item transfer")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		Err(w, http.StatusInternalServerError, "Gagal membaca item transfer")
		return
	}
	manufacturingOKWithCostPolicy(w, r, c, map[string]interface{}{"transfer": header, "items": items})
}
