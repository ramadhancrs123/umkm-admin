"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Calculator, CheckCircle2, FileText, Plus, Printer, Tag, Trash2,
} from "lucide-react";
import {
  manufacturingApi, formatQuantity, formatRupiah, dateTimeLabel,
} from "@/lib/manufacturing-client";
import { generateNameCode } from "@/lib/manufacturing-code";
import { preferredRecipeUnit } from "@/lib/manufacturing-units";
import {
  buildRecipePrintHtml, recipeDocumentMarkup,
  type RecipeDocument,
} from "@/lib/recipe-document";
import {
  Dialog, EmptyState, Field, inputClass, LoadingState, Notice, PageIntro,
  Panel, primaryButton, secondaryButton, StatusBadge,
} from "@/components/manufacturing/ui";

type Material = {
  id: number; code: string; name: string; category: string; dimension: string;
  base_unit_code: string; is_packaging_material: boolean; available: string;
};
type Unit = {
  code: string; name: string; dimension: string; base_unit_code: string;
  factor_to_base: string;
};
type ProductCategory = { id: number; name: string; product_count: number };
type BusinessProduct = {
  id: number; code: string; name: string; category: string;
  product_kind: string; unit: string; is_active: boolean;
};
type Experiment = { id: number; code: string; status: string };
type Recipe = {
  id: number; business_product_id: number; product_code: string; product_name: string;
  name: string; version: number; basis_material_id: number; basis_material_name: string;
  basis_quantity: string; basis_unit_code: string; basis_quantity_base: string;
  basis_weight_basis: string; starch_addition_stage: string; source_reference: string;
  status: string; is_active: boolean; instructions: string; experiment_code: string;
  created_at: string;
  estimated_material_cost?: number;
  unpriced_material_count?: number;
  cost_reference_at?: string;
};
type IngredientForm = {
  material_id: string; quantity: string; unit_code: string;
  stage_code: string; note: string;
};
type RecipeForm = {
  business_product_id: string; name: string; basis_material_id: string;
  basis_quantity: string; basis_unit_code: string; basis_weight_basis: string;
  starch_addition_stage: string;
  expected_cooked_soybean_min_g_per_kg: string; expected_cooked_soybean_max_g_per_kg: string;
  expected_bulk_output_min_g_per_kg: string; expected_bulk_output_max_g_per_kg: string;
  expected_yield_notes: string;
  source_reference: string; experiment_id: string; instructions: string;
};
type Calculation = {
  recipe_name: string; recipe_version: number; target_quantity: string;
  target_unit_code: string; materials: {
    material_id: number; name: string; required_quantity: string;
    available: string; shortage: string; base_unit_code: string;
    estimated_cost?: number; average_unit_cost?: string; price_missing?: boolean;
  }[]; estimated_material_cost: number; stock_sufficient: boolean;
  costs_complete?: boolean; cost_reference_at?: string;
};

const BASIS: Record<string, string> = {
  DRY_SOYBEAN_INPUT: "Kedelai kering bersih setelah sortasi (sebelum perendaman)",
  COOKED_DRAINED_SOYBEAN: "Kedelai matang dan tiris",
  AFTER_FERMENTATION_MIX: "Campuran setelah fermentasi",
  CUSTOM: "Basis khusus",
};
const STAGES = [
  { code: "PREPARATION", label: "Persiapan" },
  { code: "BEFORE_FERMENTATION", label: "Sebelum fermentasi" },
  { code: "AFTER_FERMENTATION", label: "Setelah fermentasi" },
  { code: "DRYING", label: "Pengeringan" },
  { code: "SLICING", label: "Pengirisan" },
  { code: "FRYING", label: "Penggorengan" },
  { code: "SEASONING", label: "Pembumbuan" },
  { code: "PACKAGING", label: "Pengemasan" },
];

function unitsForMaterial(units: Unit[], material?: Material): Unit[] {
  if (!material) return [];
  return units.filter((unit) =>
    unit.dimension === material.dimension &&
    unit.base_unit_code === material.base_unit_code
  );
}

function displayUnit(unit: Unit): string {
  return unit.name + " (" + unit.code + ")";
}

const initialForm: RecipeForm = {
  business_product_id: "",
  name: "",
  basis_material_id: "",
  basis_quantity: "1",
  basis_unit_code: "kg",
  basis_weight_basis: "CUSTOM",
  starch_addition_stage: "NOT_APPLICABLE",
  expected_cooked_soybean_min_g_per_kg: "",
  expected_cooked_soybean_max_g_per_kg: "",
  expected_bulk_output_min_g_per_kg: "",
  expected_bulk_output_max_g_per_kg: "",
  expected_yield_notes: "",
  source_reference: "",
  experiment_id: "",
  instructions: "",
};

export function RecipesClient() {
  const [materials, setMaterials] = useState<Material[]>([]);
  const [products, setProducts] = useState<BusinessProduct[]>([]);
  const [categories, setCategories] = useState<ProductCategory[]>([]);
  const [units, setUnits] = useState<Unit[]>([]);
  const [experiments, setExperiments] = useState<Experiment[]>([]);
  const [recipes, setRecipes] = useState<Recipe[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [dialogError, setDialogError] = useState("");
  const [notice, setNotice] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [productOpen, setProductOpen] = useState(false);
  const [categoryOpen, setCategoryOpen] = useState(false);
  const [processOpen, setProcessOpen] = useState(false);
  const [categoryName, setCategoryName] = useState("");
  const [productForm, setProductForm] = useState({ name: "", category_id: "" });
  const [form, setForm] = useState<RecipeForm>(initialForm);
  const [ingredients, setIngredients] = useState<IngredientForm[]>([
    { material_id: "", quantity: "", unit_code: "", stage_code: "PREPARATION", note: "" },
  ]);
  const [calculatorOpen, setCalculatorOpen] = useState(false);
  const [calculation, setCalculation] = useState<Calculation | null>(null);
  const [selectedRecipe, setSelectedRecipe] = useState("");
  const [targetQty, setTargetQty] = useState("1");
  const [detailOpen, setDetailOpen] = useState(false);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState("");
  const [detail, setDetail] = useState<RecipeDocument | null>(null);

  const load = useCallback(async () => {
    try {
      const [mat, prod, categoryRows, unitRows, exp, recipeRows] = await Promise.all([
        manufacturingApi<Material[]>("manufacturing/materials"),
        manufacturingApi<BusinessProduct[]>("manufacturing/products"),
        manufacturingApi<ProductCategory[]>("manufacturing/product-categories"),
        manufacturingApi<Unit[]>("manufacturing/units"),
        manufacturingApi<Experiment[]>("production/experiments"),
        manufacturingApi<Recipe[]>("manufacturing/recipes"),
      ]);
      setMaterials(mat);
      setProducts(prod);
      setCategories(categoryRows);
      setUnits(unitRows);
      setExperiments(exp);
      setRecipes(recipeRows);

      const defaultBasis = mat.find((item) =>
        item.dimension === "MASS" && item.name.toLocaleLowerCase("id-ID").includes("kedelai")
      ) ?? mat.find((item) => item.dimension === "MASS") ?? mat[0];
      setForm((current) => {
        const basis = mat.find((item) => String(item.id) === current.basis_material_id) ?? defaultBasis;
        return {
          ...current,
          business_product_id: current.business_product_id || String(
            prod.find((item) => item.product_kind === "BULK" && item.is_active)?.id ?? ""
          ),
          basis_material_id: current.basis_material_id || String(defaultBasis?.id ?? ""),
          basis_unit_code: current.basis_material_id
            ? current.basis_unit_code
            : basis ? preferredRecipeUnit(unitRows, basis.dimension, basis.base_unit_code) : "kg",
          basis_weight_basis: basis?.dimension === "MASS" &&
            basis.name.toLocaleLowerCase("id-ID").includes("kedelai")
            ? "DRY_SOYBEAN_INPUT" : "CUSTOM",
          starch_addition_stage: current.starch_addition_stage === "NOT_APPLICABLE" && basis?.name.toLocaleLowerCase("id-ID").includes("kedelai")
            ? "BEFORE_FERMENTATION" : current.starch_addition_stage,
          expected_cooked_soybean_min_g_per_kg: current.expected_cooked_soybean_min_g_per_kg || (basis?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1600" : ""),
          expected_cooked_soybean_max_g_per_kg: current.expected_cooked_soybean_max_g_per_kg || (basis?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1700" : ""),
          expected_bulk_output_min_g_per_kg: current.expected_bulk_output_min_g_per_kg || (basis?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1500" : ""),
          expected_bulk_output_max_g_per_kg: current.expected_bulk_output_max_g_per_kg || (basis?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1733.333" : ""),
          expected_yield_notes: current.expected_yield_notes || (basis?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "Hipotesis awal pemilik untuk formula 1:1 kedelai kering dan tapioka; belum tervalidasi melalui batch." : ""),
        };
      });
      setProductForm((current) => ({
        ...current,
        category_id: current.category_id || String(categoryRows[0]?.id ?? ""),
      }));
      setSelectedRecipe((current) =>
        current || String(recipeRows.find((row) => row.is_active)?.id ?? "")
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "Data BOM dan resep gagal dimuat.");
    } finally {
      setLoading(false);
    }
  }, []);

  // Load the current business master data on page entry.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);

  const bulkProducts = products.filter((item) =>
    item.product_kind === "BULK" && item.is_active
  );
  const basisMaterial = materials.find((item) =>
    String(item.id) === form.basis_material_id
  );
  const basisUnits = unitsForMaterial(units, basisMaterial);
  const bulkProductCode = useMemo(
    () => generateNameCode(productForm.name, products.map((item) => item.code)),
    [productForm.name, products],
  );

  const addBulkProduct = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!productForm.category_id) {
      setDialogError("Pilih kategori produk terlebih dahulu.");
      return;
    }
    if (!productForm.name.trim()) {
      setDialogError("Nama produk wajib diisi.");
      return;
    }
    setBusy(true);
    setDialogError("");
    setError("");
    try {
      await manufacturingApi("manufacturing/products", "POST", {
        code: bulkProductCode,
        name: productForm.name.trim(),
        category_id: Number(productForm.category_id),
        product_kind: "BULK",
        unit: "g",
      });
      setNotice("Produk curah berhasil dibuat.");
      setProductOpen(false);
      setProductForm((current) => ({ ...current, name: "" }));
      await load();
    } catch (err) {
      setDialogError(err instanceof Error ? err.message : "Produk curah gagal dibuat.");
    } finally {
      setBusy(false);
    }
  };

  const addProductCategory = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!categoryName.trim()) return;
    setBusy(true);
    setDialogError("");
    try {
      const created = await manufacturingApi<{ id: number; name: string }>(
        "manufacturing/product-categories", "POST", { name: categoryName.trim() }
      );
      const updated = await manufacturingApi<ProductCategory[]>("manufacturing/product-categories");
      setCategories(updated);
      setProductForm((current) => ({ ...current, category_id: String(created.id) }));
      setCategoryName("");
      setCategoryOpen(false);
    } catch (err) {
      setDialogError(err instanceof Error ? err.message : "Kategori produk gagal disimpan.");
    } finally {
      setBusy(false);
    }
  };

  const resetRecipeForm = () => {
    setForm((current) => ({
      ...initialForm,
      business_product_id: current.business_product_id || String(bulkProducts[0]?.id ?? ""),
      basis_material_id: current.basis_material_id,
      basis_unit_code: current.basis_unit_code,
      basis_weight_basis: current.basis_weight_basis,
      starch_addition_stage: current.starch_addition_stage,
      expected_cooked_soybean_min_g_per_kg: current.basis_weight_basis === "DRY_SOYBEAN_INPUT" ? "1600" : "",
      expected_cooked_soybean_max_g_per_kg: current.basis_weight_basis === "DRY_SOYBEAN_INPUT" ? "1700" : "",
      expected_bulk_output_min_g_per_kg: current.basis_weight_basis === "DRY_SOYBEAN_INPUT" ? "1500" : "",
      expected_bulk_output_max_g_per_kg: current.basis_weight_basis === "DRY_SOYBEAN_INPUT" ? "1733.333" : "",
      expected_yield_notes: current.basis_weight_basis === "DRY_SOYBEAN_INPUT" ? "Hipotesis awal pemilik; belum tervalidasi melalui batch." : "",
    }));
    setIngredients([
      { material_id: "", quantity: "", unit_code: "", stage_code: "PREPARATION", note: "" },
    ]);
  };

  const saveRecipe = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true);
    setDialogError("");
    setError("");
    setNotice("");
    const rows = ingredients.map((item) => ({
      ...item,
      material_id: Number(item.material_id),
      quantity: item.quantity.trim(),
    }));
    if (
      rows.some((item) =>
        item.material_id <= 0 || !Number.isFinite(Number(item.quantity)) ||
        Number(item.quantity) <= 0 || !item.unit_code
      ) ||
      !rows.some((item) => item.material_id === Number(form.basis_material_id))
    ) {
      setDialogError("Lengkapi bahan, jumlah, satuan. Bahan acuan juga harus masuk komposisi.");
      setBusy(false);
      return;
    }
    const hasStarch = rows.some((row) => {
      const material = materials.find((item) => item.id === row.material_id);
      const name = material?.name.toLocaleLowerCase("id-ID") ?? "";
      return name.includes("tapioka") || name.includes("sagu") || name.includes("pati");
    });
    if (hasStarch && form.starch_addition_stage === "NOT_APPLICABLE") {
      setDialogError("Tentukan kapan tapioka/sagu ditambahkan: sebelum atau setelah fermentasi.");
      setBusy(false);
      return;
    }
    if (form.basis_weight_basis === "DRY_SOYBEAN_INPUT" && (
      [form.expected_cooked_soybean_min_g_per_kg, form.expected_cooked_soybean_max_g_per_kg,
        form.expected_bulk_output_min_g_per_kg, form.expected_bulk_output_max_g_per_kg].some((value) => !value.trim() || Number(value) <= 0) ||
      Number(form.expected_cooked_soybean_max_g_per_kg) < Number(form.expected_cooked_soybean_min_g_per_kg) ||
      Number(form.expected_bulk_output_max_g_per_kg) < Number(form.expected_bulk_output_min_g_per_kg)
    )) {
      setDialogError("Lengkapi rentang estimasi hasil kedelai matang dan produk curah dengan angka yang valid.");
      setBusy(false);
      return;
    }
    try {
      await manufacturingApi("manufacturing/recipes", "POST", {
        ...form,
        business_product_id: Number(form.business_product_id),
        basis_material_id: Number(form.basis_material_id),
        basis_weight_basis: basisMaterial?.dimension === "MASS"
          ? form.basis_weight_basis : "CUSTOM",
        starch_addition_stage: form.starch_addition_stage,
        experiment_id: form.experiment_id ? Number(form.experiment_id) : null,
        items: rows.map((row) => {
          const material = materials.find((item) => item.id === row.material_id);
          const name = material?.name.toLocaleLowerCase("id-ID") ?? "";
          const isStarch = name.includes("tapioka") || name.includes("sagu") || name.includes("pati");
          const starchStage = form.starch_addition_stage === "BEFORE_FERMENTATION" ? "BEFORE_FERMENTATION" : "AFTER_FERMENTATION";
          return {
            material_id: row.material_id,
            quantity: row.quantity,
            unit_code: row.unit_code,
            stage_code: isStarch ? starchStage : row.stage_code,
            note: row.note,
          };
        }),
      });
      setNotice("Versi resep baru tersimpan sebagai draf.");
      setCreateOpen(false);
      resetRecipeForm();
      await load();
    } catch (err) {
      setDialogError(err instanceof Error ? err.message : "Resep gagal disimpan.");
    } finally {
      setBusy(false);
    }
  };

  const approve = async (id: number) => {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await manufacturingApi("manufacturing/recipes/" + id + "/approve", "POST", {});
      setNotice("Versi resep disetujui dan menjadi versi aktif.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Persetujuan resep gagal.");
    } finally {
      setBusy(false);
    }
  };

  const openRecipeDetail = async (id: number) => {
    setDetailOpen(true);
    setDetailLoading(true);
    setDetailError("");
    setDetail(null);
    try {
      const result = await manufacturingApi<RecipeDocument>("manufacturing/recipes/" + id);
      setDetail(result);
    } catch (err) {
      setDetailError(err instanceof Error ? err.message : "Detail resep gagal dimuat.");
    } finally {
      setDetailLoading(false);
    }
  };

  const exportRecipePdf = () => {
    if (!detail) return;
    const printWindow = window.open("", "_blank");
    if (!printWindow) {
      setDetailError("Jendela cetak diblokir browser. Izinkan pop-up untuk mengekspor PDF.");
      return;
    }
    printWindow.document.open();
    printWindow.document.write(buildRecipePrintHtml(detail));
    printWindow.document.close();
    printWindow.focus();
    window.setTimeout(() => printWindow.print(), 450);
  };

  const calculate = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true);
    setError("");
    setCalculation(null);
    const recipe = recipes.find((row) => String(row.id) === selectedRecipe);
    if (!recipe) {
      setError("Pilih resep aktif yang telah disetujui.");
      setBusy(false);
      return;
    }
    try {
      const result = await manufacturingApi<Calculation>(
        "manufacturing/recipes/calculate", "POST",
        {
          recipe_id: recipe.id,
          target_quantity: targetQty,
          target_unit_code: recipe.basis_unit_code,
        }
      );
      setCalculation(result);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Perhitungan resep gagal.");
    } finally {
      setBusy(false);
    }
  };

  const changeIngredient = (index: number, patch: Partial<IngredientForm>) => {
    setIngredients((rows) => rows.map((row, i) =>
      i === index ? { ...row, ...patch } : row
    ));
  };

  const setIngredientMaterial = (index: number, materialId: string) => {
    const material = materials.find((item) => String(item.id) === materialId);
    changeIngredient(index, {
      material_id: materialId,
      unit_code: material
        ? preferredRecipeUnit(units, material.dimension, material.base_unit_code)
        : "",
    });
  };

  return (
    <div className="min-w-0">
      <PageIntro
        title="BOM & Resep"
        action={
          <>
            <button type="button" className={secondaryButton} onClick={() => {
              setDialogError("");
              setProductOpen(true);
            }}>
              <Plus className="h-3.5 w-3.5" /> Produk curah
            </button>
            <button type="button" className={secondaryButton} onClick={() => {
              setTargetQty("1");
              setCalculation(null);
              setCalculatorOpen(true);
            }}>
              <Calculator className="h-3.5 w-3.5" /> Hitung kebutuhan
            </button>
            <button type="button" className={primaryButton} onClick={() => {
              setDialogError("");
              resetRecipeForm();
              setCreateOpen(true);
            }}>
              <Plus className="h-4 w-4" /> Resep baru
            </button>
          </>
        }
      >
        Komposisi bahan dan versi resep produksi.
      </PageIntro>
      {error ? <div className="mb-3"><Notice>{error}</Notice></div> : null}
      {notice ? <div className="mb-3"><Notice kind="success">{notice}</Notice></div> : null}

      <div className="mb-3 grid grid-cols-2 gap-2 sm:grid-cols-3">
        <div className="rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50">
          <p className="text-[10px] text-slate-500">Produk curah</p>
          <p className="mt-1 text-xl font-bold">{bulkProducts.length}</p>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50">
          <p className="text-[10px] text-slate-500">Versi resep</p>
          <p className="mt-1 text-xl font-bold">{recipes.length}</p>
        </div>
        <div className="col-span-2 rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50 sm:col-span-1">
          <p className="text-[10px] text-slate-500">Resep aktif</p>
          <p className="mt-1 text-xl font-bold">{recipes.filter((row) => row.is_active).length}</p>
        </div>
      </div>

      <Panel title="Versi resep">
        {loading ? <LoadingState /> : recipes.length === 0 ? (
          <EmptyState>Belum ada resep. Buat produk curah lalu simpan komposisi pertamanya.</EmptyState>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[880px] text-left text-xs">
              <thead>
                <tr className="border-b border-slate-200 text-[10px] uppercase text-slate-400 dark:border-slate-800">
                  <th className="pb-2">Produk / resep</th>
                  <th className="pb-2">Basis</th>
                  <th className="pb-2">Estimasi biaya / basis</th>
                  <th className="pb-2">Status</th>
                  <th className="pb-2">Dibuat</th>
                  <th className="pb-2">Aksi</th>
                </tr>
              </thead>
              <tbody>
                {recipes.map((row) => (
                  <tr key={row.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900">
                    <td className="py-3 pr-3">
                      <p className="font-semibold">{row.product_name}</p>
                      <p className="text-[10px] text-slate-500">{row.name} · v{row.version}</p>
                      <p className="text-[10px] text-slate-400">{row.product_code}</p>
                    </td>
                    <td className="py-3">
                      {formatQuantity(row.basis_quantity)} {row.basis_unit_code}
                      <p className="text-[10px] text-slate-400">
                        {BASIS[row.basis_weight_basis] ?? "Basis khusus"}
                      </p>
                    </td>
                    <td className="py-3 pr-3">
                      {row.estimated_material_cost !== undefined ? (
                        <><p className="font-bold tabular-nums">{formatRupiah(row.estimated_material_cost)}</p>
                          <p className="text-[10px] text-slate-400">{row.unpriced_material_count ? `${row.unpriced_material_count} bahan belum punya harga` : `Rata-rata berjalan${row.cost_reference_at ? " · " + dateTimeLabel(row.cost_reference_at) : ""}`}</p></>
                      ) : <span className="text-[10px] text-slate-400">Tidak tersedia</span>}
                    </td>
                    <td className="py-3">
                      <StatusBadge value={row.status} labels={{
                        DRAFT: "Draf", APPROVED: "Disetujui", ARCHIVED: "Arsip",
                      }} />
                    </td>
                    <td className="whitespace-nowrap py-3 text-slate-500">
                      {dateTimeLabel(row.created_at)}
                    </td>
                    <td className="py-3">
                      <div className="flex flex-wrap gap-1.5">
                        <button type="button" className={secondaryButton + " min-h-8 px-2"}
                          onClick={() => void openRecipeDetail(row.id)}>
                          <FileText className="h-3.5 w-3.5" /> Detail
                        </button>
                        {row.status === "DRAFT" ? (
                          <button type="button" disabled={busy}
                            onClick={() => void approve(row.id)}
                            className={secondaryButton + " min-h-8 px-2"}>
                            <CheckCircle2 className="h-3.5 w-3.5" /> Setujui
                          </button>
                        ) : row.is_active ? (
                          <span className="self-center text-[10px] font-bold text-emerald-600">Versi aktif</span>
                        ) : null}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      {createOpen && (
        <Dialog title="Buat versi resep" onClose={() => setCreateOpen(false)} width="max-w-4xl">
          <form onSubmit={saveRecipe} className="space-y-3">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Field label="Produk curah">
                <select required className={inputClass} value={form.business_product_id}
                  onChange={(event) => setForm({ ...form, business_product_id: event.target.value })}>
                  <option value="">Pilih produk</option>
                  {bulkProducts.map((item) => (
                    <option key={item.id} value={item.id}>{item.name}</option>
                  ))}
                </select>
              </Field>
              <Field label="Nama resep">
                <input required className={inputClass} value={form.name}
                  onChange={(event) => setForm({ ...form, name: event.target.value })}
                  placeholder="Contoh: Formula utama" />
              </Field>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
              <Field label="Bahan acuan">
                <select required className={inputClass} value={form.basis_material_id}
                  onChange={(event) => {
                    const material = materials.find((row) => String(row.id) === event.target.value);
                    setForm({
                      ...form,
                      basis_material_id: event.target.value,
                      basis_unit_code: material
                        ? preferredRecipeUnit(units, material.dimension, material.base_unit_code)
                        : "",
                      basis_weight_basis: material?.dimension === "MASS"
                        ? (material.name.toLocaleLowerCase("id-ID").includes("kedelai")
                          ? "DRY_SOYBEAN_INPUT" : "CUSTOM")
                        : "CUSTOM",
                      starch_addition_stage: material?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "BEFORE_FERMENTATION" : "NOT_APPLICABLE",
                      expected_cooked_soybean_min_g_per_kg: material?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1600" : "",
                      expected_cooked_soybean_max_g_per_kg: material?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1700" : "",
                      expected_bulk_output_min_g_per_kg: material?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1500" : "",
                      expected_bulk_output_max_g_per_kg: material?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "1733.333" : "",
                      expected_yield_notes: material?.name.toLocaleLowerCase("id-ID").includes("kedelai") ? "Hipotesis awal pemilik; belum tervalidasi melalui batch." : "",
                    });
                  }}>
                  <option value="">Pilih bahan acuan</option>
                  {materials.map((row) => (
                    <option key={row.id} value={row.id}>
                      {row.name} · {row.dimension === "MASS" ? "Berat" : row.dimension === "VOLUME" ? "Volume" : "Jumlah"}
                    </option>
                  ))}
                </select>
              </Field>
              <Field label="Takaran basis">
                <div className="flex gap-1">
                  <input required type="number" min="0.000001" step="any"
                    className={inputClass} value={form.basis_quantity}
                    onChange={(event) => setForm({ ...form, basis_quantity: event.target.value })} />
                  <select required className={inputClass + " w-32 shrink-0"}
                    value={form.basis_unit_code}
                    onChange={(event) => setForm({ ...form, basis_unit_code: event.target.value })}>
                    {basisUnits.map((unit) => (
                      <option key={unit.code} value={unit.code}>{displayUnit(unit)}</option>
                    ))}
                  </select>
                </div>
              </Field>
              <Field label="Makna basis resep">
                {basisMaterial?.dimension === "MASS" && basisMaterial.name.toLocaleLowerCase("id-ID").includes("kedelai")
                  ? <div className={inputClass + " flex min-h-10 items-center bg-slate-50 text-xs text-slate-700 dark:bg-slate-900 dark:text-slate-200"}>Kedelai kering bersih setelah sortasi, sebelum perendaman</div>
                  : <select className={inputClass} value={form.basis_weight_basis} onChange={(event) => setForm({ ...form, basis_weight_basis: event.target.value })}>{Object.entries(BASIS).filter(([value]) => value === "CUSTOM").map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select>}
              </Field>
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[10px] text-slate-500">
              <span>Takaran basis adalah berat kedelai kering bersih yang sudah lolos sortasi, sebelum perendaman pertama.</span>
              <span>Berat setelah perebusan, pencampuran, dan fermentasi merupakan hasil proses, bukan basis resep.</span>
            </div>

            {form.basis_weight_basis === "DRY_SOYBEAN_INPUT" ? (
              <Panel title="Tahap penambahan pati & perkiraan hasil">
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <Field label="Tahap penambahan tapioka / sagu">
                    <select className={inputClass} value={form.starch_addition_stage} onChange={(event) => setForm({ ...form, starch_addition_stage: event.target.value })}>
                      <option value="BEFORE_FERMENTATION">Sebelum fermentasi</option>
                      <option value="AFTER_FERMENTATION">Setelah fermentasi</option>
                      <option value="COATING_AFTER_TEMPEH">Pelapisan setelah tempe terbentuk</option>
                    </select>
                  </Field>
                  <div className="rounded-lg bg-slate-50 p-3 text-[10px] leading-relaxed text-slate-600 dark:bg-slate-900 dark:text-slate-300">
                    Pilihan ini menentukan urutan bahan pati pada resep. Sistem tidak akan menganggap penambahan sebelum dan setelah fermentasi sebagai proses yang sama.
                  </div>
                </div>
                <p className="mb-2 mt-3 text-[10px] leading-relaxed text-slate-500">Estimasi per 1 kg kedelai kering bersih. Nilai awal mengikuti hipotesis pemilik dan akan dibandingkan dengan hasil timbang batch.</p>
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                  <Field label="Kedelai matang min (g)"><input required type="number" min="0.001" step="0.001" className={inputClass} value={form.expected_cooked_soybean_min_g_per_kg} onChange={(event) => setForm({ ...form, expected_cooked_soybean_min_g_per_kg: event.target.value })} /></Field>
                  <Field label="Kedelai matang maks (g)"><input required type="number" min="0.001" step="0.001" className={inputClass} value={form.expected_cooked_soybean_max_g_per_kg} onChange={(event) => setForm({ ...form, expected_cooked_soybean_max_g_per_kg: event.target.value })} /></Field>
                  <Field label="Hasil curah min (g)"><input required type="number" min="0.001" step="0.001" className={inputClass} value={form.expected_bulk_output_min_g_per_kg} onChange={(event) => setForm({ ...form, expected_bulk_output_min_g_per_kg: event.target.value })} /></Field>
                  <Field label="Hasil curah maks (g)"><input required type="number" min="0.001" step="0.001" className={inputClass} value={form.expected_bulk_output_max_g_per_kg} onChange={(event) => setForm({ ...form, expected_bulk_output_max_g_per_kg: event.target.value })} /></Field>
                </div>
                <Field label="Sumber / catatan estimasi (opsional)"><input className={inputClass} value={form.expected_yield_notes} onChange={(event) => setForm({ ...form, expected_yield_notes: event.target.value })} placeholder="Contoh: hipotesis awal pemilik, belum tervalidasi" /></Field>
                <div className="mt-2 rounded-lg border border-amber-200 bg-amber-50 p-2 text-[10px] leading-relaxed text-amber-900 dark:border-amber-900/60 dark:bg-amber-950/20 dark:text-amber-200">
                  Nilai ini adalah perkiraan, bukan hasil aktual. Untuk formula 1:1, nilai awalnya setara 1,6–1,7 kg kedelai matang dan 1,5–1,733 kg keripik curah per kg kedelai kering.
                </div>
              </Panel>
            ) : null}

            <Field label="Tautkan eksperimen">
              <select className={inputClass} value={form.experiment_id}
                onChange={(event) => setForm({ ...form, experiment_id: event.target.value })}>
                <option value="">Tidak ditautkan</option>
                {experiments.map((row) => (
                  <option key={row.id} value={row.id}>{row.code} · {row.status}</option>
                ))}
              </select>
            </Field>

            <Panel title="Komposisi bahan">
              <div className="space-y-2">
                {ingredients.map((item, index) => {
                  const material = materials.find((row) => String(row.id) === item.material_id);
                  const availableUnits = unitsForMaterial(units, material);
                  return (
                    <div key={index} className="grid grid-cols-1 gap-2 rounded-xl bg-slate-50 p-2 dark:bg-slate-900 sm:grid-cols-12 sm:items-end">
                      <div className="min-w-0 sm:col-span-4">
                        <Field label="Bahan">
                          <select required className={inputClass} value={item.material_id}
                            onChange={(event) => setIngredientMaterial(index, event.target.value)}>
                            <option value="">Pilih bahan</option>
                            {materials.map((row) => (
                              <option key={row.id} value={row.id}>{row.name}</option>
                            ))}
                          </select>
                        </Field>
                      </div>
                      <div className="min-w-0 sm:col-span-2">
                        <Field label="Jumlah">
                          <input required type="number" min="0.000001" step="any"
                            className={inputClass} value={item.quantity}
                            onChange={(event) => changeIngredient(index, { quantity: event.target.value })} />
                        </Field>
                      </div>
                      <div className="min-w-0 sm:col-span-3">
                        <Field label="Satuan">
                          <select required className={inputClass} value={item.unit_code}
                            onChange={(event) => changeIngredient(index, { unit_code: event.target.value })}>
                            <option value="">Pilih satuan</option>
                            {availableUnits.map((unit) => (
                              <option key={unit.code} value={unit.code}>{displayUnit(unit)}</option>
                            ))}
                          </select>
                        </Field>
                      </div>
                      <div className="min-w-0 sm:col-span-2">
                        <Field label="Tahap">
                          <select className={inputClass} value={item.stage_code}
                            onChange={(event) => changeIngredient(index, { stage_code: event.target.value })}>
                            {STAGES.map((stage) => (
                              <option key={stage.code} value={stage.code}>{stage.label}</option>
                            ))}
                          </select>
                        </Field>
                      </div>
                      <div className="flex items-center justify-between sm:col-span-1 sm:justify-end">
                        <span className="max-w-20 truncate text-[10px] text-slate-400">{material?.category ?? ""}</span>
                        <button type="button" disabled={ingredients.length === 1}
                          onClick={() => setIngredients((rows) => rows.filter((_, i) => i !== index))}
                          aria-label="Hapus bahan"
                          className="rounded-lg p-2 text-slate-400 hover:bg-red-50 hover:text-red-600 disabled:opacity-30 dark:hover:bg-red-950/30">
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                      <div className="sm:col-span-12">
                        <input aria-label="Catatan bahan (opsional)" className={inputClass}
                          value={item.note}
                          onChange={(event) => changeIngredient(index, { note: event.target.value })}
                          placeholder="Catatan bahan (opsional)" />
                      </div>
                    </div>
                  );
                })}
              </div>
              <button type="button" className={secondaryButton + " mt-2"}
                onClick={() => setIngredients((rows) => [...rows, {
                  material_id: "", quantity: "", unit_code: "", stage_code: "PREPARATION", note: "",
                }])}>
                <Plus className="h-3.5 w-3.5" /> Tambah bahan
              </button>
            </Panel>

            <Field label="Langkah proses">
              <button type="button" className={secondaryButton + " w-full justify-between"}
                onClick={() => setProcessOpen(true)}>
                <span className="flex min-w-0 items-center gap-2">
                  <FileText className="h-4 w-4 shrink-0" />
                  <span className="truncate text-left">
                    {form.instructions.trim()
                      ? "Edit langkah proses (" + form.instructions.split(/\r?\n/).filter(Boolean).length + " baris)"
                      : "Buka editor langkah proses"}
                  </span>
                </span>
                <span className="text-[10px] text-slate-400">Buka</span>
              </button>
            </Field>
            <Field label="Rujukan formula">
              <input className={inputClass} value={form.source_reference}
                onChange={(event) => setForm({ ...form, source_reference: event.target.value })}
                placeholder="Sumber formula / eksperimen" />
            </Field>

            {dialogError ? <Notice>{dialogError}</Notice> : null}
            <div className="flex justify-end gap-2">
              <button type="button" className={secondaryButton} onClick={() => setCreateOpen(false)}>Batal</button>
              <button disabled={busy || !bulkProducts.length || !materials.length} className={primaryButton}>
                {busy ? "Menyimpan…" : "Simpan draf resep"}
              </button>
            </div>
            {(!bulkProducts.length || !materials.length) ? (
              <Notice kind="info">Tambahkan satu produk curah dan minimal satu bahan terlebih dahulu.</Notice>
            ) : null}
          </form>
        </Dialog>
      )}

      {productOpen && (
        <Dialog title="Produk curah baru" onClose={() => setProductOpen(false)} width="max-w-lg">
          <form onSubmit={addBulkProduct} className="space-y-3">
            <Field label="Kode otomatis">
              <input readOnly className={inputClass + " bg-slate-100 font-mono uppercase dark:bg-slate-800"}
                value={bulkProductCode} />
            </Field>
            <Field label="Nama produk">
              <input required autoFocus className={inputClass} value={productForm.name}
                onChange={(event) => setProductForm({ ...productForm, name: event.target.value })}
                placeholder="Contoh: Keripik Tempe Sagu Curah" />
            </Field>
            <Field label="Kategori">
              <div className="flex gap-2">
                <select required className={inputClass} value={productForm.category_id}
                  onChange={(event) => setProductForm({ ...productForm, category_id: event.target.value })}>
                  <option value="">Pilih kategori</option>
                  {categories.map((category) => (
                    <option key={category.id} value={category.id}>
                      {category.name} ({category.product_count})
                    </option>
                  ))}
                </select>
                <button type="button" className={secondaryButton + " mt-1 shrink-0"}
                  onClick={() => { setDialogError(""); setCategoryOpen(true); }}>
                  <Tag className="h-3.5 w-3.5" /> Tambah
                </button>
              </div>
            </Field>
            {dialogError ? <Notice>{dialogError}</Notice> : null}
            <div className="flex justify-end gap-2">
              <button type="button" className={secondaryButton} onClick={() => setProductOpen(false)}>Batal</button>
              <button disabled={busy || !productForm.name.trim() || !productForm.category_id} className={primaryButton}>
                {busy ? "Menyimpan…" : "Simpan produk"}
              </button>
            </div>
          </form>
        </Dialog>
      )}

      {categoryOpen && (
        <Dialog title="Kategori produk baru" onClose={() => setCategoryOpen(false)} width="max-w-sm">
          <form onSubmit={addProductCategory} className="space-y-3">
            <Field label="Nama kategori">
              <input required maxLength={80} autoFocus className={inputClass}
                value={categoryName} onChange={(event) => setCategoryName(event.target.value)}
                placeholder="Contoh: Produk curah" />
            </Field>
            {dialogError ? <Notice>{dialogError}</Notice> : null}
            <div className="flex justify-end gap-2">
              <button type="button" className={secondaryButton} onClick={() => setCategoryOpen(false)}>Batal</button>
              <button disabled={busy || !categoryName.trim()} className={primaryButton}>Simpan kategori</button>
            </div>
          </form>
        </Dialog>
      )}

      {processOpen && (
        <Dialog title="Editor langkah proses" onClose={() => setProcessOpen(false)} width="max-w-4xl">
          <div className="space-y-3">
            <p className="text-xs text-slate-500">
              Tulis satu langkah pada setiap baris. Catat urutan, waktu, suhu, kondisi, dan parameter yang benar-benar digunakan.
            </p>
            <textarea autoFocus rows={15} className={inputClass + " min-h-[340px] resize-y leading-7"}
              value={form.instructions}
              onChange={(event) => setForm({ ...form, instructions: event.target.value })}
              placeholder={"1. Persiapkan bahan dan timbang sesuai komposisi.\n2. Campurkan bahan sesuai tahap penggunaan.\n3. Catat waktu dan kondisi proses."} />
            <div className="flex justify-end gap-2">
              <button type="button" className={secondaryButton} onClick={() => setProcessOpen(false)}>Tutup</button>
              <button type="button" className={primaryButton} onClick={() => setProcessOpen(false)}>Simpan langkah</button>
            </div>
          </div>
        </Dialog>
      )}

      {detailOpen && (
        <Dialog title="Detail resep" onClose={() => setDetailOpen(false)} width="max-w-5xl">
          {detailLoading ? <LoadingState /> : detailError ? (
            <Notice>{detailError}</Notice>
          ) : detail ? (
            <div className="space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <p className="text-xs font-bold">{detail.name} · v{detail.version}</p>
                  <p className="text-[10px] text-slate-500">Pratinjau dokumen resep</p>
                </div>
                <button type="button" className={primaryButton} onClick={exportRecipePdf}>
                  <Printer className="h-3.5 w-3.5" /> Ekspor PDF
                </button>
              </div>
              <div className="max-h-[68dvh] overflow-y-auto rounded-xl border border-[#e8dfcf] bg-[#fffdf8]">
                <div dangerouslySetInnerHTML={{ __html: recipeDocumentMarkup(detail) }} />
              </div>
              <p className="text-[10px] text-slate-500">
                PDF dibuat melalui dialog cetak browser. Pilih “Simpan sebagai PDF”.
              </p>
            </div>
          ) : null}
        </Dialog>
      )}

      {calculatorOpen && (
        <Dialog title="Hitung kebutuhan resep" onClose={() => {
          setCalculatorOpen(false);
          setCalculation(null);
        }} width="max-w-2xl">
          <form onSubmit={calculate} className="grid grid-cols-2 gap-2">
            <Field label="Resep aktif" className="col-span-2">
              <select required className={inputClass} value={selectedRecipe}
                onChange={(event) => setSelectedRecipe(event.target.value)}>
                <option value="">Pilih resep</option>
                {recipes.filter((row) => row.is_active).map((row) => (
                  <option key={row.id} value={row.id}>
                    {row.product_name} · {row.name} v{row.version}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Jumlah basis">
              <input required type="number" min="0.000001" step="any"
                className={inputClass} value={targetQty}
                onChange={(event) => setTargetQty(event.target.value)} />
            </Field>
            <div className="flex items-end">
              <button disabled={busy} className={primaryButton}>
                <Calculator className="h-3.5 w-3.5" /> Hitung
              </button>
            </div>
          </form>
          {calculation ? (
            <div className="mt-4 space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-slate-50 p-3 dark:bg-slate-900">
                <div>
                  <p className="text-xs font-bold">
                    {calculation.recipe_name} · v{calculation.recipe_version}
                  </p>
                  <p className="text-[10px] text-slate-500">
                    Target {formatQuantity(calculation.target_quantity)} {calculation.target_unit_code}
                  </p>
                </div>
                <StatusBadge value={calculation.stock_sufficient ? "AVAILABLE" : "LOW"}
                  labels={{ AVAILABLE: "Stok cukup", LOW: "Stok kurang" }} />
              </div>
              <div className="overflow-x-auto">
                <table className="w-full min-w-[450px] text-left text-xs">
                  <thead>
                    <tr className="border-b text-[10px] text-slate-400">
                      <th className="pb-2">Bahan</th><th className="pb-2">Perlu</th>
                      <th className="pb-2">Tersedia</th><th className="pb-2">Kurang</th><th className="pb-2">Estimasi biaya</th>
                    </tr>
                  </thead>
                  <tbody>
                    {calculation.materials.map((row) => (
                      <tr key={row.material_id} className="border-b border-slate-100 dark:border-slate-900">
                        <td className="py-2 font-medium">{row.name}</td>
                        <td className="py-2 tabular-nums">{formatQuantity(row.required_quantity)} {row.base_unit_code}</td>
                        <td className="py-2 tabular-nums">{formatQuantity(row.available)} {row.base_unit_code}</td>
                        <td className="py-2 font-bold tabular-nums">{formatQuantity(row.shortage)} {row.base_unit_code}</td>
                        <td className="py-2 font-semibold tabular-nums">{row.price_missing ? "Belum ada harga" : row.estimated_cost === undefined ? "—" : formatRupiah(row.estimated_cost)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              {!calculation.costs_complete ? <Notice kind="info">Ada bahan yang belum memiliki biaya persediaan. Lengkapi harganya melalui penerimaan bahan sebelum menggunakan estimasi ini untuk produksi.</Notice> : null}
              <div className="flex flex-wrap items-end justify-between gap-2 border-t border-slate-100 pt-3 dark:border-slate-800">
                <p className="text-[10px] text-slate-500">Biaya rata-rata berjalan{calculation.cost_reference_at ? " · " + dateTimeLabel(calculation.cost_reference_at) : ""}</p>
                <p className="text-right text-xs font-bold">Perkiraan biaya bahan: {formatRupiah(calculation.estimated_material_cost)}</p>
              </div>
            </div>
          ) : null}
          {error ? <div className="mt-3"><Notice>{error}</Notice></div> : null}
        </Dialog>
      )}
    </div>
  );
}
