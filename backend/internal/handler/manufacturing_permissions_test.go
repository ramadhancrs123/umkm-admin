package handler

import "testing"

func TestDefaultBusinessPermissionsAreRoleScoped(t *testing.T) {
	cases := []struct {
		role, permission string
		want             bool
	}{
		{"MANAGER", "inventory.receive", true},
		{"MANAGER", "packaging.release", true},
		{"MANAGER", "pos.refund", false},
		{"MANAGER", "recipe.approve", true},
		{"MANAGER", "sales.view_cost", false},
		{"MANAGER", "future.unregistered", false},
		{"PRODUCTION", "production.start", true},
		{"PRODUCTION", "production.release", false},
		{"PRODUCTION", "packaging.release", false},
		{"PRODUCTION", "recipe.manage", false},
		{"PRODUCTION", "sales.view_cost", false},
		{"PRODUCTION", "inventory.receive", false},
		{"CASHIER", "pos.discount", false},
		{"CASHIER", "pos.refund", false},
		{"CASHIER", "pos.sell", true},
		{"CASHIER", "sales.view_lots", true},
		{"CASHIER", "sales.select_batch", false},
		{"CASHIER", "packaging.view", false},
		{"CASHIER", "sales.view_cost", false},
		{"UNKNOWN", "pos.sell", false},
	}
	for _, tc := range cases {
		t.Run(tc.role+"/"+tc.permission, func(t *testing.T) {
			if got := defaultBusinessPermission(tc.role, tc.permission); got != tc.want {
				t.Fatalf("defaultBusinessPermission(%q,%q)=%v, want %v", tc.role, tc.permission, got, tc.want)
			}
		})
	}
}

func TestOnlyExplicitManufacturingPermissionKeysAreAssignable(t *testing.T) {
	for _, key := range manufacturingPermissionKeys {
		if !isAssignableManufacturingPermission(key) {
			t.Fatalf("declared permission %q is not assignable", key)
		}
	}
	for _, key := range []string{"", "future.unregistered", "business.unknown", "permission.root"} {
		if isAssignableManufacturingPermission(key) {
			t.Fatalf("unexpected assignable permission %q", key)
		}
	}
}
