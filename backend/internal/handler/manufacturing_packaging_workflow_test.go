package handler

import "testing"

func validPackagingChecks() []packagingRecordCheckInput {
	return []packagingRecordCheckInput{
		{CheckCode: "NET_WEIGHT", Result: "PASS"},
		{CheckCode: "SEAL", Result: "PASS"},
		{CheckCode: "LABEL", Result: "PASS"},
		{CheckCode: "PACKAGE_CONDITION", Result: "PASS"},
		{CheckCode: "COUNT", Result: "PASS"},
	}
}

func TestValidatePackagingRecordChecksAllowsBlankObservationWhenPass(t *testing.T) {
	allPass, err := validatePackagingRecordChecks(validPackagingChecks())
	if err != nil {
		t.Fatalf("valid all-pass assessment should be accepted: %v", err)
	}
	if !allPass {
		t.Fatal("all-pass assessment must be marked releasable")
	}
}

func TestValidatePackagingRecordChecksRequiresFindingOnFail(t *testing.T) {
	checks := validPackagingChecks()
	checks[1].Result = "FAIL"
	if _, err := validatePackagingRecordChecks(checks); err == nil {
		t.Fatal("failure without a finding must be rejected")
	}
	checks[1].Observed = "Segel terbuka"
	allPass, err := validatePackagingRecordChecks(checks)
	if err != nil {
		t.Fatalf("failure with a finding should be accepted as a quality hold: %v", err)
	}
	if allPass {
		t.Fatal("assessment with a failed criterion must not be releasable")
	}
}

func TestValidatePackagingRecordChecksRequiresEveryUniqueCriterion(t *testing.T) {
	checks := validPackagingChecks()
	checks = checks[:4]
	if _, err := validatePackagingRecordChecks(checks); err == nil {
		t.Fatal("assessment missing a criterion must be rejected")
	}
	checks = validPackagingChecks()
	checks[4].CheckCode = checks[0].CheckCode
	if _, err := validatePackagingRecordChecks(checks); err == nil {
		t.Fatal("duplicate criterion must be rejected")
	}
}

func TestValidatePackagingRecordChecksRejectsWarnAndOversizedFinding(t *testing.T) {
	checks := validPackagingChecks()
	checks[0].Result = "WARN"
	if _, err := validatePackagingRecordChecks(checks); err == nil {
		t.Fatal("binary packaging QC must reject WARN")
	}
	checks = validPackagingChecks()
	checks[0].Result = "FAIL"
	checks[0].Observed = string(make([]byte, 2001))
	if _, err := validatePackagingRecordChecks(checks); err == nil {
		t.Fatal("finding above 2000 characters must be rejected")
	}
}
