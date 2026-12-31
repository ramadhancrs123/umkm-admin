package handler

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestBuildTransferReceiptsBackwardCompatibleFullReceipt(t *testing.T) {
	lines := []manufacturingTransferLine{{ID: 17, Type: "MATERIAL", PlannedQty: "100"}}
	got, err := buildTransferReceipts(lines, nil)
	if err != nil {
		t.Fatalf("legacy full receipt should remain supported: %v", err)
	}
	receipt := got[17]
	if !receipt.Accepted.Equal(decimal.NewFromInt(100)) ||
		!receipt.Damaged.IsZero() || !receipt.Short.IsZero() {
		t.Fatalf("unexpected legacy receipt values: accepted=%s damaged=%s short=%s",
			receipt.Accepted, receipt.Damaged, receipt.Short)
	}
}

func TestBuildTransferReceiptsTracksGoodDamagedAndShort(t *testing.T) {
	lines := []manufacturingTransferLine{{ID: 21, Type: "MATERIAL", PlannedQty: "100"}}
	got, err := buildTransferReceipts(lines, []manufacturingTransferReceiptItemInput{{
		TransferItemID: 21, ReceivedQty: "80", DamagedQty: "10",
		Note: "10 g rusak dan 10 g tidak diterima",
	}})
	if err != nil {
		t.Fatalf("valid discrepancy receipt rejected: %v", err)
	}
	receipt := got[21]
	if !receipt.Accepted.Equal(decimal.NewFromInt(80)) ||
		!receipt.Damaged.Equal(decimal.NewFromInt(10)) ||
		!receipt.Short.Equal(decimal.NewFromInt(10)) {
		t.Fatalf("discrepancy split incorrect: accepted=%s damaged=%s short=%s",
			receipt.Accepted, receipt.Damaged, receipt.Short)
	}
}

func TestBuildTransferReceiptsRejectsInvalidDiscrepancies(t *testing.T) {
	tests := []struct {
		name  string
		lines []manufacturingTransferLine
		input []manufacturingTransferReceiptItemInput
	}{
		{
			name:  "accepted plus damaged exceeds planned",
			lines: []manufacturingTransferLine{{ID: 1, Type: "MATERIAL", PlannedQty: "100"}},
			input: []manufacturingTransferReceiptItemInput{{TransferItemID: 1, ReceivedQty: "90", DamagedQty: "20", Note: "lebih"}},
		},
		{
			name:  "discrepancy requires note",
			lines: []manufacturingTransferLine{{ID: 2, Type: "MATERIAL", PlannedQty: "100"}},
			input: []manufacturingTransferReceiptItemInput{{TransferItemID: 2, ReceivedQty: "90"}},
		},
		{
			name:  "finished goods quantity must be integer",
			lines: []manufacturingTransferLine{{ID: 3, Type: "FINISHED_GOOD", PlannedQty: "2"}},
			input: []manufacturingTransferReceiptItemInput{{TransferItemID: 3, ReceivedQty: "1.5", DamagedQty: "0.5", Note: "fractional"}},
		},
		{
			name: "all items must be represented",
			lines: []manufacturingTransferLine{
				{ID: 4, Type: "MATERIAL", PlannedQty: "10"},
				{ID: 5, Type: "BULK", PlannedQty: "5"},
			},
			input: []manufacturingTransferReceiptItemInput{{TransferItemID: 4, ReceivedQty: "10"}},
		},
		{
			name:  "duplicate transfer item id",
			lines: []manufacturingTransferLine{{ID: 6, Type: "MATERIAL", PlannedQty: "10"}},
			input: []manufacturingTransferReceiptItemInput{
				{TransferItemID: 6, ReceivedQty: "5", Note: "short"},
				{TransferItemID: 6, ReceivedQty: "5", Note: "duplicate"},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := buildTransferReceipts(test.lines, test.input); err == nil {
				t.Fatal("expected invalid receipt input to be rejected")
			}
		})
	}
}
