package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/neuralforgeio/internal/db"
)

// ProductionBatchChecksInput represents one complete QC assessment. The
// handler persists all six checks in a single transaction and keeps prior
// assessments as an append-only history.
type ProductionBatchChecksInput struct {
	Checks []ProductionCheckInput `json:"checks"`
}

func normalizeProductionBatchChecks(checks []ProductionCheckInput) ([]ProductionCheckInput, error) {
	if len(checks) != len(productionRequiredChecks) {
		return nil, errors.New("Enam pemeriksaan mutu harus dikirim sekaligus")
	}

	byCode := make(map[string]ProductionCheckInput, len(checks))
	allowed := make(map[string]struct{}, len(productionRequiredChecks))
	for _, code := range productionRequiredChecks {
		allowed[code] = struct{}{}
	}
	for _, item := range checks {
		item.CheckCode = strings.ToUpper(strings.TrimSpace(item.CheckCode))
		item.Result = strings.ToUpper(strings.TrimSpace(item.Result))
		item.Observed = strings.TrimSpace(item.Observed)
		item.Notes = strings.TrimSpace(item.Notes)
		if _, ok := allowed[item.CheckCode]; !ok {
			return nil, errors.New("Terdapat jenis pemeriksaan mutu yang tidak dikenal")
		}
		if _, duplicate := byCode[item.CheckCode]; duplicate {
			return nil, errors.New("Jenis pemeriksaan mutu tidak boleh dikirim lebih dari satu kali")
		}
		if item.Result != "PASS" && item.Result != "WARN" && item.Result != "FAIL" {
			return nil, errors.New("Status setiap pemeriksaan harus dipilih")
		}
		if item.Result != "PASS" && item.Observed == "" {
			return nil, errors.New("Temuan wajib diisi untuk pemeriksaan yang belum lulus")
		}
		if len(item.Observed) > 2000 || len(item.Notes) > 2000 {
			return nil, errors.New("Pengamatan dan catatan maksimal 2.000 karakter")
		}
		byCode[item.CheckCode] = item
	}

	normalized := make([]ProductionCheckInput, 0, len(productionRequiredChecks))
	for _, code := range productionRequiredChecks {
		item, ok := byCode[code]
		if !ok {
			return nil, errors.New("Semua enam pemeriksaan mutu harus dilengkapi")
		}
		normalized = append(normalized, item)
	}
	return normalized, nil
}

// ProductionSaveBatchChecksBulk saves the six production quality checks
// atomically. A failed insert rolls back the entire assessment.
func ProductionSaveBatchChecksBulk(w http.ResponseWriter, r *http.Request) {
	outletID, ok := productionScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		Err(w, http.StatusBadRequest, "ID batch tidak valid")
		return
	}
	var req ProductionBatchChecksInput
	if err := Decode(r, &req); err != nil {
		Err(w, http.StatusBadRequest, "Data pemeriksaan mutu tidak valid")
		return
	}
	checks, err := normalizeProductionBatchChecks(req.Checks)
	if err != nil {
		Err(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		Err(w, http.StatusInternalServerError, "Tidak dapat memulai penyimpanan pemeriksaan mutu")
		return
	}
	defer tx.Rollback(ctx)

	var status string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM production_batches
		WHERE id=$1 AND outlet_id=$2 FOR UPDATE
	`, id, outletID).Scan(&status); err != nil {
		Err(w, http.StatusNotFound, "Batch tidak ditemukan")
		return
	}
	if status != "READY_FOR_QC" && status != "COMPLETED_PENDING_QC" && status != "QUALITY_HOLD" {
		Err(w, http.StatusConflict, "Batch tidak berada pada tahap pemeriksaan mutu")
		return
	}

	userID := productionUserID(r)
	passed := 0
	for _, item := range checks {
		if item.Result == "PASS" {
			passed++
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO production_batch_checks
			(outlet_id,batch_id,check_code,observed,result,notes,checked_by)
			VALUES($1,$2,$3,$4,$5,$6,$7)
		`, outletID, id, item.CheckCode, item.Observed, item.Result, item.Notes, userID); err != nil {
			Err(w, http.StatusInternalServerError, "Pemeriksaan mutu gagal disimpan; tidak ada status yang diubah")
			return
		}
	}
	if passed < len(checks) {
		if _, err := tx.Exec(ctx, `UPDATE production_batches SET status='QUALITY_HOLD',updated_at=NOW() WHERE id=$1 AND outlet_id=$2`, id, outletID); err != nil {
			Err(w, http.StatusInternalServerError, "Gagal menahan batch yang belum lulus pemeriksaan mutu")
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		Err(w, http.StatusInternalServerError, "Pemeriksaan mutu gagal disimpan")
		return
	}

	LogAudit(r, userID, "PRODUCTION_BATCH_QC_BULK", "production_batch", id, strconv.Itoa(passed)+" dari 6 pemeriksaan lulus")
	OK(w, map[string]interface{}{"saved": true, "saved_count": len(checks), "passed_count": passed})
}
