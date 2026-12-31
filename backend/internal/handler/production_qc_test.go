package handler

import (
	"strings"
	"testing"
)

func passingProductionChecks() []ProductionCheckInput {
	checks := make([]ProductionCheckInput, 0, len(productionRequiredChecks))
	for _, code := range productionRequiredChecks {
		checks = append(checks, ProductionCheckInput{CheckCode: code, Result: "PASS"})
	}
	return checks
}

func TestNormalizeProductionBatchChecksAllowsBlankObservationForPass(t *testing.T) {
	checks, err := normalizeProductionBatchChecks(passingProductionChecks())
	if err != nil {
		t.Fatalf("all-pass assessment without optional observations should be valid: %v", err)
	}
	if len(checks) != 6 {
		t.Fatalf("expected six normalized checks, got %d", len(checks))
	}
	for _, check := range checks {
		if check.Observed != "" || check.Notes != "" || check.Result != "PASS" {
			t.Fatalf("optional PASS fields should remain empty: %+v", check)
		}
	}
}

func TestNormalizeProductionBatchChecksRequiresFindingForNonPass(t *testing.T) {
	checks := passingProductionChecks()
	checks[2].Result = "FAIL"
	if _, err := normalizeProductionBatchChecks(checks); err == nil || !strings.Contains(err.Error(), "Temuan wajib") {
		t.Fatalf("non-pass result must require an observation, got %v", err)
	}
	checks[2].Observed = "Warna terlalu gelap"
	if _, err := normalizeProductionBatchChecks(checks); err != nil {
		t.Fatalf("non-pass result with finding should be valid: %v", err)
	}
}

func TestNormalizeProductionBatchChecksRequiresEachUniqueCheck(t *testing.T) {
	checks := passingProductionChecks()
	checks[5] = checks[0]
	if _, err := normalizeProductionBatchChecks(checks); err == nil || !strings.Contains(err.Error(), "lebih dari satu kali") {
		t.Fatalf("duplicate check must be rejected, got %v", err)
	}

	checks = passingProductionChecks()[:5]
	if _, err := normalizeProductionBatchChecks(checks); err == nil || !strings.Contains(err.Error(), "Enam") {
		t.Fatalf("incomplete assessment must be rejected, got %v", err)
	}
}
