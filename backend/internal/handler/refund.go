package handler

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/neuralforgeio/internal/db"
	"github.com/neuralforgeio/internal/middleware"
	"github.com/neuralforgeio/internal/textutil"
)

type RefundPayload struct {
	Reason string                  `json:"reason"`
	Items  []RefundItemDisposition `json:"items,omitempty"`
}

type RefundItemDisposition struct {
	TransactionItemID int64  `json:"transaction_item_id"`
	Disposition       string `json:"disposition"`
}

type refundTransactionItem struct {
	ID        int64
	ProductID int64
	Qty       int
	LotID     *int64
}

// POST /api/v1/transactions/{id}/refund (OWNER / DEVELOPER)
// Refund finansial dan pencatatan retur diposting atomik. Barang lot produksi
// tidak otomatis menjadi stok jual: default-nya masuk karantina; owner harus
// menyatakan RESTOCK setelah pemeriksaan mutu fisik.
func RefundTransaction(w http.ResponseWriter, r *http.Request) {
	actor := middleware.User(r)
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Err(w, 400, "ID transaksi tidak valid")
		return
	}
	var req RefundPayload
	if r.Body != nil {
		_ = Decode(r, &req)
	}
	reason := textutil.PotongRune(strings.TrimSpace(req.Reason), 120)

	outletID, ok := resolveScopeOutlet(w, r)
	if !ok {
		return
	}

	tx, err := db.Pool.Begin(r.Context())
	if err != nil {
		Err(w, 500, "Gagal memulai transaksi refund")
		return
	}
	defer tx.Rollback(r.Context())

	var receiptNo, status string
	var total int64
	var handoverStatus *string
	err = tx.QueryRow(r.Context(), "SELECT receipt_no,status,total,handover_status FROM transactions WHERE id=$1 AND outlet_id=$2 FOR UPDATE", id, outletID).
		Scan(&receiptNo, &status, &total, &handoverStatus)
	if err != nil {
		Err(w, 404, "Transaksi tidak ditemukan")
		return
	}
	if status != "COMPLETED" {
		Err(w, 409, "Transaksi sudah diproses atau sudah direfund")
		return
	}
	if handoverStatus != nil && *handoverStatus == "SERVED" && reason == "" {
		Err(w, 400, "Struk yang sudah disajikan wajib menyertakan alasan refund")
		return
	}

	rows, err := tx.Query(r.Context(), "SELECT id,product_id,qty,finished_goods_lot_id FROM transaction_items WHERE transaction_id=$1 ORDER BY id", id)
	if err != nil {
		Err(w, 500, "Gagal membaca item transaksi")
		return
	}
	items := make([]refundTransactionItem, 0)
	for rows.Next() {
		var item refundTransactionItem
		if err = rows.Scan(&item.ID, &item.ProductID, &item.Qty, &item.LotID); err != nil {
			rows.Close()
			Err(w, 500, "Gagal membaca item transaksi")
			return
		}
		items = append(items, item)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		Err(w, 500, "Gagal membaca item transaksi")
		return
	}
	if len(items) == 0 {
		Err(w, 409, "Transaksi tidak memiliki item untuk direfund")
		return
	}

	dispositionByItem := map[int64]string{}
	for _, entry := range req.Items {
		if entry.TransactionItemID <= 0 {
			Err(w, 400, "ID item retur tidak valid")
			return
		}
		disposition := strings.ToUpper(strings.TrimSpace(entry.Disposition))
		switch disposition {
		case "NOT_RETURNED", "RESTOCK", "QUARANTINE", "WASTE":
		default:
			Err(w, 400, "Disposisi retur tidak valid")
			return
		}
		if _, exists := dispositionByItem[entry.TransactionItemID]; exists {
			Err(w, 400, "Disposisi item dikirim berulang")
			return
		}
		dispositionByItem[entry.TransactionItemID] = disposition
	}
	if len(dispositionByItem) > len(items) {
		Err(w, 400, "Terdapat item retur yang tidak ada di transaksi")
		return
	}
	itemIDs := map[int64]bool{}
	for _, item := range items {
		itemIDs[item.ID] = true
	}
	for itemID := range dispositionByItem {
		if !itemIDs[itemID] {
			Err(w, 400, "Item retur tidak cocok dengan transaksi")
			return
		}
	}

	tag, err := tx.Exec(r.Context(), "UPDATE transactions SET status='REFUNDED' WHERE id=$1 AND outlet_id=$2 AND status='COMPLETED'", id, outletID)
	if err != nil {
		Err(w, 500, "Gagal mengubah status transaksi")
		return
	}
	if tag.RowsAffected() != 1 {
		Err(w, 409, "Transaksi sudah direfund sebelumnya")
		return
	}

	var businessID int64
	if err = tx.QueryRow(r.Context(), "SELECT business_id FROM outlets WHERE id=$1", outletID).Scan(&businessID); err != nil {
		Err(w, 500, "Gagal menentukan bisnis transaksi")
		return
	}
	var returnID int64
	if err = tx.QueryRow(r.Context(), `INSERT INTO transaction_returns
  (business_id,outlet_id,transaction_id,reason,refunded_amount,processed_by)
  VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, businessID, outletID, id, reason, total, actor.UserID).Scan(&returnID); err != nil {
		Err(w, 500, "Gagal mencatat retur transaksi")
		return
	}

	movementNote := "Refund " + receiptNo
	if reason != "" {
		movementNote += " — " + reason
	}
	restocked := 0
	for _, item := range items {
		disposition, provided := dispositionByItem[item.ID]
		if !provided {
			if item.LotID != nil {
				disposition = "QUARANTINE"
			} else {
				disposition = "RESTOCK"
			}
		}

		if disposition == "RESTOCK" {
			if item.LotID != nil {
				tag, err = tx.Exec(r.Context(), `UPDATE finished_goods_lots
      SET available_qty=available_qty+$1,status='AVAILABLE'
      WHERE id=$2 AND product_id=$3 AND outlet_id=$4
        AND status IN ('AVAILABLE','DEPLETED')
        AND available_qty+$1<=total_qty`, item.Qty, *item.LotID, item.ProductID, outletID)
				if err != nil || tag.RowsAffected() != 1 {
					Err(w, 409, "Lot asal tidak dapat direstok. Periksa status lot dan lakukan retur karantina.")
					return
				}
			}
			tag, err = tx.Exec(r.Context(), "UPDATE products SET stock=stock+$1,updated_at=NOW() WHERE id=$2 AND outlet_id=$3", item.Qty, item.ProductID, outletID)
			if err != nil || tag.RowsAffected() != 1 {
				Err(w, 409, "Produk pada retur tidak ditemukan di outlet transaksi")
				return
			}
			if _, err = tx.Exec(r.Context(), `INSERT INTO stock_movements
    (product_id,type,qty,note,user_id,transaction_id,finished_goods_lot_id)
    VALUES($1,'IN',$2,$3,$4,$5,$6)`, item.ProductID, item.Qty, movementNote, actor.UserID, id, item.LotID); err != nil {
				Err(w, 500, "Gagal mencatat stok retur")
				return
			}
			restocked++
		}

		if _, err = tx.Exec(r.Context(), `INSERT INTO transaction_return_items
   (transaction_return_id,transaction_item_id,product_id,finished_goods_lot_id,quantity,disposition)
   VALUES($1,$2,$3,$4,$5,$6)`, returnID, item.ID, item.ProductID, item.LotID, item.Qty, disposition); err != nil {
			Err(w, 500, "Gagal menyimpan rincian retur")
			return
		}
	}

	// Penjualan baru memiliki ledger finansial sejak modul manufaktur aktif.
	// Transaksi lama tanpa POS_SALE tetap dapat direfund tanpa memalsukan ledger.
	type originalPayment struct{ AccountID, BusinessID, OutletID, Amount int64 }
	paymentRows, err := tx.Query(r.Context(), `SELECT account_id,business_id,outlet_id,amount
   FROM business_financial_movements
   WHERE source_type='TRANSACTION' AND source_id=$1 AND movement_type='POS_SALE' AND direction='IN'
   FOR UPDATE`, id)
	if err != nil {
		Err(w, 500, "Gagal membaca pembayaran asli")
		return
	}
	payments := make([]originalPayment, 0, 1)
	for paymentRows.Next() {
		var payment originalPayment
		if err = paymentRows.Scan(&payment.AccountID, &payment.BusinessID, &payment.OutletID, &payment.Amount); err != nil {
			paymentRows.Close()
			Err(w, 500, "Gagal membaca pembayaran asli")
			return
		}
		payments = append(payments, payment)
	}
	paymentRows.Close()
	if err = paymentRows.Err(); err != nil {
		Err(w, 500, "Gagal membaca pembayaran asli")
		return
	}
	if len(payments) > 1 {
		Err(w, 409, "Pembayaran asli tidak konsisten; refund dihentikan untuk mencegah saldo ganda")
		return
	}
	financeReversed := false
	if len(payments) == 1 && total > 0 {
		payment := payments[0]
		if payment.BusinessID != businessID || payment.OutletID != outletID || payment.Amount != total {
			Err(w, 409, "Nilai atau outlet pembayaran asli tidak cocok dengan struk")
			return
		}
		if _, err = tx.Exec(r.Context(), "UPDATE business_financial_accounts SET current_balance=current_balance-$1 WHERE id=$2 AND outlet_id=$3", total, payment.AccountID, outletID); err != nil {
			Err(w, 500, "Gagal mengurangi saldo akun pembayaran refund")
			return
		}
		if _, err = tx.Exec(r.Context(), `INSERT INTO business_financial_movements
   (business_id,outlet_id,account_id,direction,movement_type,amount,source_type,source_id,reference,note,user_id)
   VALUES($1,$2,$3,'OUT','POS_REFUND',$4,'TRANSACTION',$5,$6,$7,$8)`,
			businessID, outletID, payment.AccountID, total, id, receiptNo, movementNote, actor.UserID); err != nil {
			Err(w, 500, "Gagal mencatat arus kas refund")
			return
		}
		financeReversed = true
	}

	if err = tx.Commit(r.Context()); err != nil {
		Err(w, 500, "Gagal menyelesaikan refund")
		return
	}
	detail := fmt.Sprintf("Refund %s — Rp %d (%d item; %d direstok)", receiptNo, total, len(items), restocked)
	if reason != "" {
		detail += " — alasan: " + reason
	}
	LogAudit(r, actor.UserID, "REFUND_TRANSACTION", "transaction", id, detail)
	message := "Refund selesai; kondisi setiap item retur tercatat."
	if financeReversed {
		message += " Arus kas akun pembayaran asli juga sudah dibalik."
	} else {
		message += " Transaksi lama ini tidak memiliki ledger POS; saldo akun tidak diubah otomatis."
	}
	OK(w, map[string]interface{}{
		"message":          message,
		"receipt_no":       receiptNo,
		"returned_items":   len(items),
		"restocked_items":  restocked,
		"finance_reversed": financeReversed,
		"return_id":        returnID,
	})
}
