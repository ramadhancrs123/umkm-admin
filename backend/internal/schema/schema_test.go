package schema

import "testing"

func TestTabelSetBerisiSeluruhTabelAplikasi(t *testing.T) {
	set := TabelSet()

	mau := []string{
		"users",
		"products",
		"transactions",
		"transaction_items",
		"stock_movements",
		"audit_logs",
		"product_images",
		"handover_events",
		"outlets",
		"chat_history",
		"dbheartbeat",
		"sessions",
		"flags",
		"settings",
		"user_identities",
		"raw_materials",
		"material_stock_movements",
		"production_experiments",
		"production_recipes",
		"production_recipe_items",
		"production_batches",
		"production_batch_materials",
		"production_batch_costs",
		"production_batch_checks",
		"production_experiment_measurements",
		"businesses",
		"business_members",
		"outlet_members",
		"outlet_member_permissions",
		"measurement_units",
		"inventory_locations",
		"material_categories",
		"material_unit_conversions",
		"material_lots",
		"material_stock_balances",
		"business_products",
		"business_product_categories",
		"production_batch_process_steps",
		"production_batch_measurements",
		"production_recipe_yield_profiles",
		"production_batch_material_allocations",
		"bulk_inventory_lots",
		"packaging_profiles",
		"packaging_profile_items",
		"packaging_profile_outlets",
		"packaging_runs",
		"packaging_run_materials",
		"packaging_run_material_allocations",
		"finished_goods_lots",
		"business_financial_accounts",
		"business_financial_movements",
		"inventory_transfers",
		"inventory_transfer_items",
		"packaging_run_checks",
		"packaging_run_costs",
		"transaction_returns",
		"transaction_return_items",
	}

	for _, n := range mau {
		if !set[n] {
			t.Errorf(
				"tabel aplikasi %q tidak terdeteksi dari sumber DDL",
				n,
			)
		}
	}

	if len(set) != len(mau) {
		t.Fatalf(
			"jumlah tabel = %d, mau %d (ada nama liar?) %v",
			len(set),
			len(mau),
			set,
		)
	}
}

func TestTabelSetMenolakTabelLegacy(t *testing.T) {
	set := TabelSet()

	if set["_prisma_migrations"] {
		t.Fatal(
			"tabel legacy _prisma_migrations tidak boleh masuk set aplikasi",
		)
	}
}
