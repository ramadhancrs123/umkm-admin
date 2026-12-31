package handler

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestScaleRecipeQuantityForFourKilogramBatch(t *testing.T) {
	// Locked recipe basis: 1,000 g dry soybean; starter: 2.5 g.
	starter, _ := decimal.NewFromString("2.5")
	recipeBasis, _ := decimal.NewFromString("1000")
	targetBasis, _ := decimal.NewFromString("4000")

	got, err := scaleRecipeQuantity(starter, targetBasis, recipeBasis)
	if err != nil {
		t.Fatalf("unexpected calculation error: %v", err)
	}
	if !got.Equal(decimal.NewFromInt(10)) {
		t.Fatalf("expected 10 g starter for 4 kg soybean basis, got %s", got)
	}
}

func TestScaleRecipeQuantityPreservesFractionalPrecision(t *testing.T) {
	ingredient, _ := decimal.NewFromString("0.125")
	recipeBasis, _ := decimal.NewFromString("1000")
	targetBasis, _ := decimal.NewFromString("2500")

	got, err := scaleRecipeQuantity(ingredient, targetBasis, recipeBasis)
	if err != nil {
		t.Fatalf("unexpected calculation error: %v", err)
	}
	if got.StringFixed(6) != "0.312500" {
		t.Fatalf("expected 0.312500 g, got %s", got.StringFixed(6))
	}
}

func TestParseQtyUsesDecimalAndRejectsExcessScale(t *testing.T) {
	got, err := parseQty("2.5", false)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if decimalString(got) != "2.500000" {
		t.Fatalf("expected canonical decimal 2.500000, got %s", decimalString(got))
	}
	if _, err := parseQty("0.0000001", false); err == nil {
		t.Fatal("expected more than six decimal places to be rejected")
	}
}

func TestScaleRecipeQuantityRejectsInvalidBasis(t *testing.T) {
	qty, _ := decimal.NewFromString("2.5")
	zero := decimal.Zero
	one := decimal.NewFromInt(1)
	if _, err := scaleRecipeQuantity(qty, one, zero); err == nil {
		t.Fatal("expected zero recipe basis to be rejected")
	}
}

func TestManufacturingCostPermissionDefaultsToOwnerOnly(t *testing.T) {
	if !canViewManufacturingCost("OWNER") {
		t.Fatal("owner must see manufacturing cost")
	}
	if !canViewManufacturingCost("DEVELOPER") {
		t.Fatal("developer must see manufacturing cost")
	}
	for _, role := range []string{"CASHIER", "PRODUCTION", "MANAGER", "STAFF", ""} {
		if canViewManufacturingCost(role) {
			t.Fatalf("role %q must not see manufacturing cost without explicit permission", role)
		}
	}
}

func TestRedactManufacturingCostFieldsRecursively(t *testing.T) {
	input := map[string]interface{}{
		"id": int64(12),
		"materials": []interface{}{
			map[string]interface{}{
				"material_id":       int64(8),
				"average_unit_cost": "1250.50",
				"estimated_cost":    int64(2501),
			},
		},
		"total_cost": int64(9223372036854775000),
		"status":     "DRAFT",
	}
	got, err := redactManufacturingCostFields(input)
	if err != nil {
		t.Fatalf("redactManufacturingCostFields returned error: %v", err)
	}
	payload, ok := got.(map[string]interface{})
	if !ok {
		t.Fatalf("expected map response, got %T", got)
	}
	if _, exists := payload["total_cost"]; exists {
		t.Fatal("top-level total_cost must be removed")
	}
	if payload["id"] != json.Number("12") || payload["status"] != "DRAFT" {
		t.Fatalf("non-cost values must be retained exactly, got %#v", payload)
	}
	materials, ok := payload["materials"].([]interface{})
	if !ok || len(materials) != 1 {
		t.Fatalf("nested material payload missing: %#v", payload["materials"])
	}
	row := materials[0].(map[string]interface{})
	if _, exists := row["average_unit_cost"]; exists {
		t.Fatal("nested average_unit_cost must be removed")
	}
	if _, exists := row["estimated_cost"]; exists {
		t.Fatal("nested estimated_cost must be removed")
	}
}

func TestIsManufacturingCostField(t *testing.T) {
	for _, key := range []string{"unit_cost", "average_unit_cost", "total_cost", "estimated_cost", "hpp_per_pack", "gross_margin"} {
		if !isManufacturingCostField(key) {
			t.Errorf("%q should be considered a cost field", key)
		}
	}
	for _, key := range []string{"id", "status", "available_grams", "quantity"} {
		if isManufacturingCostField(key) {
			t.Errorf("%q should not be considered a cost field", key)
		}
	}
}

func TestFormatProductionBatchCodeUsesReadableWIBDate(t *testing.T) {
	utc, err := time.Parse(time.RFC3339, "2026-12-29T19:30:00Z")
	if err != nil {
		t.Fatal(err)
	}
	got := formatProductionBatchCode(7, utc)
	if got != "BATCH-007-30-12-2026" {
		t.Fatalf("expected WIB date and readable sequence, got %q", got)
	}
}
