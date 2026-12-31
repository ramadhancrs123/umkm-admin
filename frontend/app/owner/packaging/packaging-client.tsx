"use client";

import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { ChevronLeft, ChevronRight, Eye, PackageCheck, Pencil, Plus, RefreshCw, Save, Search, Settings2, X } from "lucide-react";
import { manufacturingApi, formatQuantity, formatRupiah, dateTimeLabel } from "@/lib/manufacturing-client";
import { generateNameCode, makePackagingSku, makePosName } from "@/lib/manufacturing-code";
import { productionBatchLabel } from "@/lib/production-batch-label";
import { Dialog, EmptyState, Field, Help, inputClass, LoadingState, Notice, PageIntro, Panel, primaryButton, secondaryButton, StatusBadge } from "@/components/manufacturing/ui";

type BusinessProduct = { id: number; code: string; name: string; product_kind: string; unit: string; is_active: boolean };
type Material = { id: number; name: string; code: string; base_unit_code: string; dimension: string; is_packaging_material: boolean; available: string; average_unit_cost?: string };
type BulkLot = { id: number; lot_code: string; product_name: string; produced_grams: string; available_grams: string; reserved_grams: string; unit_cost_per_gram: string; status: string; batch_id: number; batch_code: string; business_product_id: number; produced_at: string; free_grams?: string };
type BatchPickerResponse = { items: BulkLot[]; total: number; page: number; limit: number; has_next: boolean };
type ProfileItem = { material_id: number; name: string; component_type: "PRODUCT_INGREDIENT" | "PACKAGING_COMPONENT"; quantity_per_pack: string; base_unit_code: string; note: string };
type Profile = {
  id: number; code: string; name: string; source_business_product_id: number; source_product_name: string;
  packaged_business_product_id: number; packaged_product_name: string; package_type: string; net_weight_grams: string;
  bulk_product_quantity_per_pack_grams: string; version: number; is_active: boolean; is_current: boolean; product_id: number;
  sku: string; selling_price: number; min_stock: number; items: ProfileItem[];
};
type Run = {
  id: number; run_code: string; status: string; bulk_product: string; profile: string; target_pack_count: number;
  planned_bulk_grams: string; actual_bulk_grams: string; good_pack_count: number; rejected_pack_count: number;
  bulk_cost: number; ingredient_cost: number; packaging_component_cost: number; conversion_cost: number;
  total_cost: number; unit_cost: number; selling_price_snapshot: number; gross_profit_per_pack: number;
  gross_margin_percentage: string; bulk_waste_grams: string; atomic_recorded: boolean; finished_goods_lot_id: number; finished_goods_lot_code: string; finished_goods_total_qty: number; finished_goods_available_qty: number; finished_goods_status: string;
  material_breakdown?: Array<{ material_id: number; name: string; component_type: string; consumed_quantity: string; waste_quantity: string; base_unit_code: string; unit_cost_snapshot: string; total_cost: number }>;
  created_at: string; bulk_lot_id: number; profile_id: number; product_id: number; batch_id: number; batch_code: string;
};
type ProfileItemForm = { material_id: string; component_type: "PRODUCT_INGREDIENT" | "PACKAGING_COMPONENT"; quantity_per_pack: string };
type QcValue = { result: "" | "PASS" | "FAIL"; observed: string; notes: string };
const PACK_CHECKS = [
  { code: "NET_WEIGHT", label: "Berat netto" },
  { code: "SEAL", label: "Segel" },
  { code: "LABEL", label: "Label" },
  { code: "PACKAGE_CONDITION", label: "Kondisi kemasan" },
  { code: "COUNT", label: "Jumlah" },
];
const RUN_STATUS: Record<string, string> = {
  DRAFT: "Draf", IN_PROGRESS: "Berjalan", COMPLETED_PENDING_QC: "Menunggu QC",
  QUALITY_HOLD: "Ditahan", RELEASED: "Siap dijual",
};
const createEmptyChecks = (): Record<string, QcValue> => Object.fromEntries(
  PACK_CHECKS.map((item) => [item.code, { result: "", observed: "", notes: "" }]),
);
const tabClass = (active: boolean) =>
  "inline-flex min-h-10 flex-1 items-center justify-center gap-2 rounded-xl px-3 text-xs font-bold transition " +
  (active ? "bg-slate-900 text-white dark:bg-amber-500 dark:text-slate-950" : "text-slate-500 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-900");
const simpleBatchLabel = (row: Pick<BulkLot, "batch_code" | "batch_id" | "produced_at">) =>
  productionBatchLabel(row.batch_code, row.batch_id, row.produced_at)
    .replace(/^BATCH-/i, "Batch ")
    .replace(/-(\d{2})-(\d{2})-(\d{4})$/, " · $1/$2/$3");
const batchDateLabel = (value: string) => {
  const date = new Date(value);
  return Number.isNaN(date.getTime())
    ? "—"
    : new Intl.DateTimeFormat("id-ID", { timeZone: "Asia/Jakarta", dateStyle: "medium" }).format(date);
};

export function PackagingClient({ initialBatchId, initialBulkLotId }: { initialBatchId?: number; initialBulkLotId?: number }) {
  const router = useRouter();
  const [tab, setTab] = useState<"runs" | "config">("runs");
  const [products, setProducts] = useState<BusinessProduct[]>([]);
  const [materials, setMaterials] = useState<Material[]>([]);
  const [bulkLots, setBulkLots] = useState<BulkLot[]>([]);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [runs, setRuns] = useState<Run[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [profileOpen, setProfileOpen] = useState(false);
  const [profileDetail, setProfileDetail] = useState<Profile | null>(null);
  const [runOpen, setRunOpen] = useState(false);
  const [batchPickerOpen, setBatchPickerOpen] = useState(false);
  const [batchPickerLoading, setBatchPickerLoading] = useState(false);
  const [batchPickerError, setBatchPickerError] = useState("");
  const [batchPickerItems, setBatchPickerItems] = useState<BulkLot[]>([]);
  const [batchPickerTotal, setBatchPickerTotal] = useState(0);
  const [batchPickerPage, setBatchPickerPage] = useState(1);
  const [batchPickerHasNext, setBatchPickerHasNext] = useState(false);
  const [batchPickerQuery, setBatchPickerQuery] = useState("");
  const [batchDateFrom, setBatchDateFrom] = useState("");
  const [batchDateTo, setBatchDateTo] = useState("");
  const [batchProductFilter, setBatchProductFilter] = useState("");
  const [selectedBatchOption, setSelectedBatchOption] = useState<BulkLot | null>(null);
  const [editingProfile, setEditingProfile] = useState<Profile | null>(null);
  const [profileForm, setProfileForm] = useState({
    source_business_product_id: "", packaged_business_product_id: "", new_product_name: "",
    package_type: "Standing pouch", net_weight_grams: "100",
  });
  const [profileItems, setProfileItems] = useState<ProfileItemForm[]>([]);
  const [runForm, setRunForm] = useState({
    batch_id: "", profile_id: "", good_pack_count: "", rejected_pack_count: "0", selling_price: "",
    actual_bulk_used_grams: "", labour_cost: "", energy_cost: "", other_cost: "",
  });
  const [checks, setChecks] = useState<Record<string, QcValue>>(createEmptyChecks);
  const [materialAdjustments, setMaterialAdjustments] = useState<Record<string, { consumed: string; waste: string }>>({});
  const [runFilter, setRunFilter] = useState("ALL");
  const initialContextHandled = useRef(false);

  const load = useCallback(async () => {
    setError("");
    try {
      const [productRows, materialRows, bulkRows, profileRows, runRows] = await Promise.all([
        manufacturingApi<BusinessProduct[]>("manufacturing/products"),
        manufacturingApi<Material[]>("manufacturing/materials"),
        manufacturingApi<BulkLot[]>("manufacturing/bulk-lots"),
        manufacturingApi<Profile[]>("manufacturing/packaging-profiles"),
        manufacturingApi<Run[]>("manufacturing/packaging-runs"),
      ]);
      setProducts(productRows);
      setMaterials(materialRows);
      setBulkLots(bulkRows);
      setProfiles(profileRows);
      setRuns(runRows);
      setProfileForm((current) => ({
        ...current,
        source_business_product_id: current.source_business_product_id || String(productRows.find((row) => row.product_kind === "BULK" && row.is_active)?.id ?? ""),
      }));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Data pengemasan gagal dimuat.");
    } finally {
      setLoading(false);
    }
  }, []);
  // Initial data load.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);

  const bulkProducts = products.filter((row) => row.product_kind === "BULK" && row.is_active);
  const packagedProducts = products.filter((row) => row.product_kind === "PACKAGED" && row.is_active);
  const packMaterials = materials.filter((row) => row.is_packaging_material);
  const ingredientMaterials = materials.filter((row) =>
    !row.is_packaging_material && row.dimension === "MASS" && row.base_unit_code.toLowerCase() === "g"
  );
  const selectedParent = packagedProducts.find((row) => String(row.id) === profileForm.packaged_business_product_id);
  const profileIngredientGrams = profileItems.reduce((sum, item) => {
    if (item.component_type !== "PRODUCT_INGREDIENT") return sum;
    const material = materials.find((row) => String(row.id) === item.material_id);
    return sum + (material?.base_unit_code.toLowerCase() === "g" ? Number(item.quantity_per_pack || 0) : 0);
  }, 0);
  const profileBulkPerPack = Math.max(0, Number(profileForm.net_weight_grams || 0) - profileIngredientGrams);
  const profileEstimatedMaterialCost = profileItems.reduce((sum, item) => {
    const material = materials.find((row) => String(row.id) === item.material_id);
    return sum + Number(item.quantity_per_pack || 0) * Number(material?.average_unit_cost || 0);
  }, 0);
  const parentName = editingProfile?.packaged_product_name || selectedParent?.name || profileForm.new_product_name;
  const parentCode = editingProfile
    ? (packagedProducts.find((row) => row.id === editingProfile.packaged_business_product_id)?.code ?? "")
    : selectedParent?.code ?? generateNameCode(profileForm.new_product_name, packagedProducts.map((row) => row.code));
  const packageToken = generateNameCode(profileForm.package_type).replaceAll("-", "");
  const posSku = parentCode ? makePackagingSku(parentCode, profileForm.net_weight_grams) + "-" + packageToken : "—";
  const posName = parentName ? makePosName(parentName, profileForm.net_weight_grams) + " · " + profileForm.package_type : "—";
  const profileCode = editingProfile?.code ?? (parentCode ? generateNameCode(posSku + " " + profileForm.package_type, profiles.map((row) => row.code)) : "Terisi otomatis");
  const profileName = posName;

  const selectableLots = bulkLots.filter((row) =>
    row.status === "AVAILABLE" && Number(row.available_grams) - Number(row.reserved_grams || 0) > 0
  );
  const selectedLot = selectedBatchOption?.batch_id.toString() === runForm.batch_id
    ? selectedBatchOption
    : selectableLots.find((row) => String(row.batch_id) === runForm.batch_id);
  const selectedProfile = profiles.find((row) => String(row.id) === runForm.profile_id);
  const goodCount = Math.max(0, Number(runForm.good_pack_count || 0));
  const rejectedCount = Math.max(0, Number(runForm.rejected_pack_count || 0));
  const totalPackCount = goodCount + rejectedCount;
  const bulkNeed = Number(selectedProfile?.bulk_product_quantity_per_pack_grams || 0) * totalPackCount;
  const bulkAvailable = Math.max(0, Number(selectedLot?.available_grams || 0) - Number(selectedLot?.reserved_grams || 0));
  const expectedMaterialLines = (selectedProfile?.items ?? []).map((item) => {
    const material = materials.find((row) => row.id === item.material_id);
    return {
      ...item,
      needed: Number(item.quantity_per_pack) * totalPackCount,
      estimatedCost: Number(item.quantity_per_pack) * totalPackCount * Number(material?.average_unit_cost || 0),
    };
  });
  const estimatedTotalCost = bulkNeed * Number(selectedLot?.unit_cost_per_gram || 0)
    + expectedMaterialLines.reduce((sum, item) => sum + item.estimatedCost, 0)
    + Number(runForm.labour_cost || 0) + Number(runForm.energy_cost || 0) + Number(runForm.other_cost || 0);
  const estimatedUnitCost = goodCount > 0 ? estimatedTotalCost / goodCount : 0;
  const sellingPrice = Number(runForm.selling_price || 0);
  const estimatedGross = sellingPrice - estimatedUnitCost;
  const allChecksSelected = PACK_CHECKS.every((item) => checks[item.code]?.result === "PASS" || checks[item.code]?.result === "FAIL");
  const failedCheckMissingFinding = PACK_CHECKS.some((item) =>
    checks[item.code]?.result === "FAIL" && !checks[item.code]?.observed.trim()
  );

  const resetProfileForm = (profile?: Profile) => {
    setEditingProfile(profile ?? null);
    setProfileForm({
      source_business_product_id: String(profile?.source_business_product_id ?? bulkProducts[0]?.id ?? ""),
      packaged_business_product_id: String(profile?.packaged_business_product_id ?? ""),
      new_product_name: "",
      package_type: profile?.package_type ?? "Standing pouch",
      net_weight_grams: profile?.net_weight_grams ?? "100",
    });
    setProfileItems(profile
      ? profile.items.map((item) => ({
        material_id: String(item.material_id),
        component_type: item.component_type,
        quantity_per_pack: item.quantity_per_pack,
      }))
      : packMaterials[0]
        ? [{ material_id: String(packMaterials[0].id), component_type: "PACKAGING_COMPONENT", quantity_per_pack: "1" }]
        : []);
    setProfileDetail(null);
    setProfileOpen(true);
  };

  const resetRunForm = (batchID?: number) => {
    const lot = batchID ? selectableLots.find((row) => row.batch_id === batchID &&
      (!initialBulkLotId || row.id === initialBulkLotId)) : undefined;
    setRunForm({
      batch_id: batchID ? String(batchID) : "",
      profile_id: "",
      good_pack_count: "",
      rejected_pack_count: "0",
      selling_price: "",
      actual_bulk_used_grams: "",
      labour_cost: "",
      energy_cost: "",
      other_cost: "",
    });
    setChecks(createEmptyChecks());
    setMaterialAdjustments({});
    setSelectedBatchOption(lot ?? null);
    setRunOpen(true);
    if (batchID && lot) setNotice(simpleBatchLabel(lot) + " sudah dipilih.");
  };

  // Open directly from a production batch when its bulk lot is available.
  useEffect(() => {
    if (initialContextHandled.current || !initialBatchId || loading) return;
    const timer = window.setTimeout(() => {
      if (initialContextHandled.current) return;
      initialContextHandled.current = true;
      const linked = selectableLots.find((row) => row.batch_id === initialBatchId &&
        (!initialBulkLotId || row.id === initialBulkLotId));
      if (linked && profiles.some((row) => row.is_active && row.is_current)) {
        resetRunForm(initialBatchId);
        setSelectedBatchOption(linked);
      } else if (!linked) {
        setError("Stok curah untuk batch ini tidak tersedia atau sudah habis.");
      }
    }, 0);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialBatchId, initialBulkLotId, loading, profiles.length, bulkLots.length]);

  const saveConfiguration = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true); setError(""); setNotice("");
    const source = bulkProducts.find((row) => String(row.id) === profileForm.source_business_product_id);
    if (!source || !profileItems.length || profileItems.some((row) => !row.material_id || Number(row.quantity_per_pack) <= 0)) {
      setError("Pilih produk curah dan lengkapi komposisi kemasan.");
      setBusy(false);
      return;
    }
    if (!profileItems.some((item) => item.component_type === "PACKAGING_COMPONENT")) {
      setError("Tambahkan minimal satu komponen fisik kemasan, misalnya pouch atau plastik.");
      setBusy(false);
      return;
    }
    if (profileBulkPerPack <= 0 || profileIngredientGrams >= Number(profileForm.net_weight_grams)) {
      setError("Total bumbu/bahan isi harus lebih kecil dari berat netto.");
      setBusy(false);
      return;
    }
    if (!editingProfile && !selectedParent && !profileForm.new_product_name.trim()) {
      setError("Masukkan nama produk atau pilih produk kemasan induk.");
      setBusy(false);
      return;
    }
    try {
      const result = await manufacturingApi<{ id: number; version: number }>("manufacturing/packaging-configurations", "POST", {
        profile_id: editingProfile?.id ?? 0,
        source_business_product_id: Number(profileForm.source_business_product_id),
        packaged_business_product_id: editingProfile?.packaged_business_product_id ?? (selectedParent?.id ?? 0),
        business_product_code: !editingProfile && !selectedParent ? parentCode : "",
        business_product_name: !editingProfile && !selectedParent ? profileForm.new_product_name.trim() : "",
        business_product_category: "Keripik Tempe Sagu",
        profile_code: profileCode,
        profile_name: profileName,
        package_type: profileForm.package_type,
        net_weight_grams: profileForm.net_weight_grams,
        sku: editingProfile?.sku ?? posSku,
        pos_name: posName,
        category: "Keripik Tempe Sagu",
        initial_selling_price: editingProfile?.selling_price ?? 0,
        min_stock: editingProfile?.min_stock ?? 0,
        items: profileItems.map((row) => ({
          material_id: Number(row.material_id),
          component_type: row.component_type,
          quantity_per_pack: row.quantity_per_pack,
          unit_code: materials.find((material) => String(material.id) === row.material_id)?.base_unit_code ?? "pcs",
          note: "",
        })),
      });
      setNotice("Konfigurasi tersimpan sebagai versi " + result.version + ".");
      setProfileOpen(false);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Konfigurasi kemasan gagal disimpan.");
    } finally { setBusy(false); }
  };

  const loadBatchOptions = async (page = 1, overrides?: {
    query?: string; dateFrom?: string; dateTo?: string; productID?: string;
  }) => {
    setBatchPickerLoading(true);
    setBatchPickerError("");
    const query = overrides?.query ?? batchPickerQuery;
    const dateFrom = overrides?.dateFrom ?? batchDateFrom;
    const dateTo = overrides?.dateTo ?? batchDateTo;
    const productID = overrides?.productID ?? batchProductFilter;
    const params = new URLSearchParams({ page: String(page), limit: "20" });
    if (query.trim()) params.set("q", query.trim());
    if (dateFrom) params.set("date_from", dateFrom);
    if (dateTo) params.set("date_to", dateTo);
    if (productID) params.set("product_id", productID);
    try {
      const result = await manufacturingApi<BatchPickerResponse>(
        "manufacturing/packaging-batch-options?" + params.toString()
      );
      setBatchPickerItems(result.items);
      setBatchPickerTotal(result.total);
      setBatchPickerPage(result.page);
      setBatchPickerHasNext(result.has_next);
    } catch (err) {
      setBatchPickerItems([]);
      setBatchPickerTotal(0);
      setBatchPickerHasNext(false);
      setBatchPickerError(err instanceof Error ? err.message : "Daftar batch gagal dimuat.");
    } finally {
      setBatchPickerLoading(false);
    }
  };

  const openBatchPicker = () => {
    setBatchPickerOpen(true);
    void loadBatchOptions(1);
  };

  const applyBatchFilters = (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    void loadBatchOptions(1);
  };

  const chooseBatchOption = (lot: BulkLot) => {
    setSelectedBatchOption(lot);
    setRunForm((current) => ({ ...current, batch_id: String(lot.batch_id), profile_id: "" }));
    setBatchPickerOpen(false);
    setNotice(simpleBatchLabel(lot) + " dipilih · sisa curah " + formatQuantity(lot.free_grams ?? (Number(lot.available_grams) - Number(lot.reserved_grams))) + " g.");
  };

  const selectRunProfile = (value: string) => {
    const profile = profiles.find((row) => String(row.id) === value);
    setRunForm((current) => ({
      ...current,
      profile_id: value,
      selling_price: String(profile?.selling_price ?? 0),
    }));
  };

  const savePackagingRecord = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true); setError(""); setNotice("");
    if (!selectedLot || !selectedProfile || goodCount <= 0 || totalPackCount > 1000000 || !allChecksSelected || failedCheckMissingFinding) {
      setError("Periksa kembali batch, jumlah kemasan, konfigurasi, dan lima pemeriksaan mutu.");
      setBusy(false);
      return;
    }
    if (bulkNeed > bulkAvailable) {
      setError("Stok curah bebas hanya " + formatQuantity(bulkAvailable) + " g, sedangkan kebutuhan " + formatQuantity(bulkNeed) + " g.");
      setBusy(false);
      return;
    }
    if (sellingPrice < 0 || !Number.isFinite(sellingPrice)) {
      setError("Harga jual tidak valid.");
      setBusy(false);
      return;
    }
    const materialsAdjustment = Object.entries(materialAdjustments)
      .filter(([, value]) => value.consumed.trim() || value.waste.trim())
      .map(([materialID, value]) => ({
        material_id: Number(materialID),
        consumed_quantity: value.consumed,
        waste_quantity: value.waste,
      }));
    const costs = [
      { category: "LABOUR", description: "Tenaga kerja pengemasan", amount: Number(runForm.labour_cost || 0) },
      { category: "ENERGY", description: "Energi pengemasan", amount: Number(runForm.energy_cost || 0) },
      { category: "OTHER", description: "Biaya proses lain", amount: Number(runForm.other_cost || 0) },
    ].filter((item) => item.amount > 0);
    try {
      const result = await manufacturingApi<{ id: number; status: string }>("manufacturing/packaging-records", "POST", {
        batch_id: selectedLot.batch_id,
        profile_id: selectedProfile.id,
        good_pack_count: goodCount,
        rejected_pack_count: rejectedCount,
        selling_price: sellingPrice,
        actual_bulk_used_grams: runForm.actual_bulk_used_grams,
        materials: materialsAdjustment,
        costs,
        checks: PACK_CHECKS.map((item) => ({ check_code: item.code, ...checks[item.code] })),
      });
      setRunOpen(false);
      await load();
      router.push("/owner/packaging/runs/" + result.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Hasil pengemasan gagal disimpan.");
    } finally { setBusy(false); }
  };

  const visibleRuns = runs.filter((run) => runFilter === "ALL" || run.status === runFilter);
  const activeProfiles = profiles.filter((row) => row.is_active && row.is_current);

  return (
    <div className="min-w-0">
      <PageIntro title="Pengemasan" action={
        <>
          <button type="button" className={secondaryButton} onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" /> Perbarui</button>
          {tab === "runs"
            ? <button type="button" className={primaryButton} onClick={() => resetRunForm(initialBatchId)} disabled={!selectableLots.length || !activeProfiles.length}><PackageCheck className="h-4 w-4" /> Pengemasan baru</button>
            : <button type="button" className={primaryButton} onClick={() => resetProfileForm()}><Plus className="h-4 w-4" /> Konfigurasi baru</button>}
        </>
      } />
      <div className="mb-3 flex gap-1 rounded-2xl bg-slate-100 p-1 dark:bg-slate-900">
        <button type="button" className={tabClass(tab === "runs")} onClick={() => setTab("runs")}><PackageCheck className="h-3.5 w-3.5" /> Pengemasan</button>
        <button type="button" className={tabClass(tab === "config")} onClick={() => setTab("config")}><Settings2 className="h-3.5 w-3.5" /> Konfigurasi kemasan <span className="rounded-full bg-white/15 px-1.5 py-0.5 text-[9px]">{activeProfiles.length}</span></button>
      </div>
      {error ? <div className="mb-3"><Notice>{error}</Notice></div> : null}
      {notice ? <div className="mb-3"><Notice kind="success">{notice}</Notice></div> : null}

      {tab === "runs" ? (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap gap-1">
              {[
                ["ALL", "Semua"], ["RELEASED", "Siap dijual"], ["QUALITY_HOLD", "Ditahan"], ["COMPLETED_PENDING_QC", "Perlu QC"],
              ].map(([value, label]) => <button key={value} type="button" onClick={() => setRunFilter(value)} className={"rounded-lg px-3 py-2 text-[10px] font-bold " + (runFilter === value ? "bg-amber-100 text-amber-800 dark:bg-amber-500/15 dark:text-amber-300" : "text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-900")}>{label}</button>)}
            </div>
            <span className="text-[10px] text-slate-400">{visibleRuns.length} pekerjaan</span>
          </div>
          {loading ? <LoadingState /> : visibleRuns.length === 0 ? <EmptyState>{activeProfiles.length ? "Belum ada hasil pengemasan. Mulai dari batch yang tersedia." : "Buat konfigurasi kemasan terlebih dahulu."}</EmptyState> : (
            <div className="overflow-hidden rounded-2xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-950/60">
              <div className="hidden grid-cols-[minmax(0,1.7fr)_minmax(0,1fr)_90px_100px_84px] gap-3 border-b border-slate-100 px-4 py-2 text-[9px] font-bold uppercase tracking-wide text-slate-400 dark:border-slate-800 md:grid">
                <span>Produk / batch</span><span>Hasil</span><span>HPP / pcs</span><span>Harga / pcs</span><span>Status</span>
              </div>
              {visibleRuns.map((run) => (
                <Link key={run.id} href={"/owner/packaging/runs/" + run.id} className="grid grid-cols-1 gap-2 border-b border-slate-100 px-3 py-3 transition hover:bg-slate-50 last:border-b-0 dark:border-slate-800 dark:hover:bg-slate-900/60 md:grid-cols-[minmax(0,1.7fr)_minmax(0,1fr)_90px_100px_84px] md:items-center md:gap-3 md:px-4">
                  <span className="min-w-0">
                    <span className="flex items-center gap-2"><strong className="truncate text-xs">{run.profile}</strong><span className="text-[9px] text-slate-400">{run.run_code}</span></span>
                    <span className="mt-1 block text-[10px] text-slate-500">Batch {run.batch_code} · {dateTimeLabel(run.created_at)}</span>
                  </span>
                  <span className="flex items-center justify-between gap-2 text-[11px] md:block">
                    <span><strong>{formatQuantity(run.good_pack_count)}</strong> layak · {formatQuantity(run.rejected_pack_count)} gagal</span>
                    <span className="md:hidden"><StatusBadge value={run.status} labels={RUN_STATUS} /></span>
                  </span>
                  <span className="flex justify-between text-[10px] text-slate-500 md:block"><span className="md:hidden">HPP / pcs</span><strong className="text-xs text-slate-800 dark:text-slate-200">{formatRupiah(run.unit_cost)}</strong></span>
                  <span className="flex justify-between text-[10px] text-slate-500 md:block"><span className="md:hidden">Harga / pcs</span><strong className="text-xs text-slate-800 dark:text-slate-200">{formatRupiah(run.selling_price_snapshot)}</strong></span>
                  <span className="hidden md:block"><StatusBadge value={run.status} labels={RUN_STATUS} /></span>
                </Link>
              ))}
            </div>
          )}
        </div>
      ) : (
        <div className="space-y-3">
          {loading ? <LoadingState /> : activeProfiles.length === 0 ? <EmptyState>Belum ada konfigurasi. Buat ukuran kemasan dan komposisi sekali; admin tidak perlu mengatur ulang saat pengemasan.</EmptyState> : (
            <div className="overflow-hidden rounded-2xl border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-950/60">
              <div className="hidden grid-cols-[minmax(0,1.6fr)_90px_100px_110px_110px] gap-3 border-b border-slate-100 px-4 py-2 text-[9px] font-bold uppercase tracking-wide text-slate-400 dark:border-slate-800 md:grid">
                <span>Produk / SKU</span><span>Netto</span><span>Curah / pack</span><span>Harga aktif</span><span>Aksi</span>
              </div>
              {activeProfiles.map((profile) => (
                <div key={profile.id} className="grid grid-cols-1 gap-2 border-b border-slate-100 px-3 py-3 last:border-b-0 dark:border-slate-800 md:grid-cols-[minmax(0,1.6fr)_90px_100px_110px_110px] md:items-center md:gap-3 md:px-4">
                  <div className="min-w-0">
                    <p className="truncate text-xs font-bold">{profile.name}</p>
                    <p className="mt-0.5 truncate text-[10px] text-slate-500">{profile.sku} · {profile.package_type} · v{profile.version}</p>
                  </div>
                  <p className="flex justify-between text-[10px] text-slate-500 md:block"><span className="md:hidden">Netto</span><strong>{formatQuantity(profile.net_weight_grams)} g</strong></p>
                  <p className="flex justify-between text-[10px] text-slate-500 md:block"><span className="md:hidden">Curah / pack</span><strong>{formatQuantity(profile.bulk_product_quantity_per_pack_grams)} g</strong></p>
                  <p className="flex justify-between text-[10px] text-slate-500 md:block"><span className="md:hidden">Harga aktif</span><strong>{formatRupiah(profile.selling_price)}</strong></p>
                  <div className="flex gap-1">
                    <button type="button" className={secondaryButton} onClick={() => setProfileDetail(profile)}><Eye className="h-3.5 w-3.5" /> Detail</button>
                    <button type="button" className={secondaryButton} onClick={() => resetProfileForm(profile)} aria-label="Buat versi konfigurasi"><Pencil className="h-3.5 w-3.5" /></button>
                  </div>
                </div>
              ))}
            </div>
          )}
          <div className="flex items-start gap-2 rounded-xl bg-slate-50 p-3 text-[10px] text-slate-500 dark:bg-slate-900">
            <Help label="Informasi konfigurasi"><span>Konfigurasi yang sudah dipakai tidak ditimpa. Perubahan membuat versi baru agar riwayat batch dan HPP lama tetap konsisten. Harga jual aktif diperbarui saat admin menyimpan pekerjaan pengemasan.</span></Help>
            <span>Berat netto mencakup keripik dan bumbu. Harga bahan mengikuti nilai penerimaan dan snapshot lot saat dipakai.</span>
          </div>
        </div>
      )}

      {profileOpen ? (
        <Dialog title={editingProfile ? "Versi konfigurasi kemasan" : "Konfigurasi kemasan baru"} onClose={() => setProfileOpen(false)} width="max-w-3xl">
          <form onSubmit={saveConfiguration} className="space-y-3">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Field label="Produk curah sumber"><select required className={inputClass} disabled={!!editingProfile} value={profileForm.source_business_product_id} onChange={(event) => setProfileForm({ ...profileForm, source_business_product_id: event.target.value })}><option value="">Pilih produk curah</option>{bulkProducts.map((row) => <option key={row.id} value={row.id}>{row.name}</option>)}</select></Field>
              <Field label="Produk induk kemasan" help="Ukuran 100 g dan 250 g dapat menggunakan produk induk yang sama; masing-masing membentuk SKU tersendiri."><select disabled={!!editingProfile} className={inputClass} value={profileForm.packaged_business_product_id} onChange={(event) => setProfileForm({ ...profileForm, packaged_business_product_id: event.target.value, new_product_name: "" })}><option value="">Buat produk induk baru</option>{packagedProducts.map((row) => <option key={row.id} value={row.id}>{row.name}</option>)}</select></Field>
              {!selectedParent && !editingProfile ? <Field label="Nama produk induk"><input required className={inputClass} value={profileForm.new_product_name} onChange={(event) => setProfileForm({ ...profileForm, new_product_name: event.target.value })} placeholder="Keripik Tempe Sagu Original" /></Field> : null}
              <Field label="Jenis kemasan"><input required readOnly={!!editingProfile} maxLength={80} className={inputClass} value={profileForm.package_type} onChange={(event) => setProfileForm({ ...profileForm, package_type: event.target.value })} placeholder="Standing pouch" /></Field>
              <Field label="Berat netto (gram)" help="Berat seluruh isi makanan; tidak termasuk berat pouch. Bumbu termasuk ke dalam netto."><input required readOnly={!!editingProfile} type="number" min="0.01" step="any" className={inputClass} value={profileForm.net_weight_grams} onChange={(event) => setProfileForm({ ...profileForm, net_weight_grams: event.target.value })} /></Field>
            </div>
            <div className="rounded-xl bg-slate-50 p-3 text-[10px] dark:bg-slate-900">
              <div className="flex flex-wrap items-center justify-between gap-2"><strong>Identitas otomatis</strong><span className="text-slate-400">Dibuat sistem</span></div>
              <div className="mt-2 grid grid-cols-2 gap-2">
                <div><p className="text-slate-500">SKU</p><p className="break-all font-bold">{editingProfile?.sku ?? posSku}</p></div>
                <div><p className="text-slate-500">Nama produk jual</p><p className="break-words font-bold">{posName}</p></div>
              </div>
            </div>
            <Panel title="Isi dan bahan kemasan" action={<Help label="Bantuan komposisi">Tambahkan hanya bahan yang benar-benar menjadi isi atau komponen fisik. Bumbu harus memakai satuan dasar gram, sedangkan pouch, label dan segel memakai satuan material masing-masing.</Help>}>
              <div className="space-y-2">
                {profileItems.map((item, index) => {
                  const candidates = item.component_type === "PRODUCT_INGREDIENT" ? ingredientMaterials : packMaterials;
                  const material = materials.find((row) => String(row.id) === item.material_id);
                  const lineCost = Number(item.quantity_per_pack || 0) * Number(material?.average_unit_cost || 0);
                  return (
                    <div key={index} className="grid grid-cols-[1fr_1.4fr_88px_32px] items-end gap-1.5 rounded-xl bg-slate-50 p-2 dark:bg-slate-900">
                      <Field label="Jenis"><select className={inputClass} value={item.component_type} onChange={(event) => setProfileItems((rows) => rows.map((row, i) => i === index ? { ...row, component_type: event.target.value as ProfileItemForm["component_type"], material_id: "" } : row))}><option value="PACKAGING_COMPONENT">Kemasan</option><option value="PRODUCT_INGREDIENT">Bumbu / isi</option></select></Field>
                      <Field label={item.component_type === "PRODUCT_INGREDIENT" ? "Bahan isi" : "Bahan kemasan"}><select required className={inputClass} value={item.material_id} onChange={(event) => setProfileItems((rows) => rows.map((row, i) => i === index ? { ...row, material_id: event.target.value } : row))}><option value="">Pilih bahan</option>{candidates.map((row) => <option key={row.id} value={row.id}>{row.name} ({row.base_unit_code})</option>)}</select></Field>
                      <Field label={material ? "Jumlah (" + material.base_unit_code + ")" : "Jumlah"}><input required type="number" min="0.000001" step="any" className={inputClass} value={item.quantity_per_pack} onChange={(event) => setProfileItems((rows) => rows.map((row, i) => i === index ? { ...row, quantity_per_pack: event.target.value } : row))} /></Field>
                      <button type="button" disabled={profileItems.length <= 1} onClick={() => setProfileItems((rows) => rows.filter((_, i) => i !== index))} className="mb-1 rounded-lg p-2 text-slate-400 hover:text-red-600 disabled:opacity-30" aria-label="Hapus bahan"><X className="h-4 w-4" /></button>
                      <p className="col-span-4 -mt-1 text-right text-[9px] text-slate-400">Estimasi {formatRupiah(lineCost)} / kemasan</p>
                    </div>
                  );
                })}
              </div>
              <div className="mt-2 flex flex-wrap gap-2">
                <button type="button" disabled={!ingredientMaterials.some((row) => !profileItems.some((item) => item.component_type === "PRODUCT_INGREDIENT" && item.material_id === String(row.id)))} className={secondaryButton} onClick={() => { const row = ingredientMaterials.find((material) => !profileItems.some((item) => item.component_type === "PRODUCT_INGREDIENT" && item.material_id === String(material.id))); if (row) setProfileItems((items) => [...items, { material_id: String(row.id), component_type: "PRODUCT_INGREDIENT", quantity_per_pack: "1" }]); }}><Plus className="h-3.5 w-3.5" /> Bumbu / isi</button>
                <button type="button" disabled={!packMaterials.some((row) => !profileItems.some((item) => item.component_type === "PACKAGING_COMPONENT" && item.material_id === String(row.id)))} className={secondaryButton} onClick={() => { const row = packMaterials.find((material) => !profileItems.some((item) => item.component_type === "PACKAGING_COMPONENT" && item.material_id === String(material.id))); if (row) setProfileItems((items) => [...items, { material_id: String(row.id), component_type: "PACKAGING_COMPONENT", quantity_per_pack: "1" }]); }}><Plus className="h-3.5 w-3.5" /> Komponen kemasan</button>
              </div>
              <div className="mt-3 grid grid-cols-3 gap-2 rounded-xl border border-amber-200 bg-amber-50 p-3 text-center dark:border-amber-900 dark:bg-amber-950/20">
                <div><p className="text-[9px] text-slate-500">Keripik curah</p><p className="text-sm font-bold">{formatQuantity(profileBulkPerPack)} g</p></div>
                <div><p className="text-[9px] text-slate-500">Bumbu / isi</p><p className="text-sm font-bold">{formatQuantity(profileIngredientGrams)} g</p></div>
                <div><p className="text-[9px] text-slate-500">Netto</p><p className="text-sm font-bold">{formatQuantity(profileForm.net_weight_grams)} g</p></div>
              </div>
              <p className="mt-2 text-right text-[9px] text-slate-500">Estimasi bahan isi dan kemasan: {formatRupiah(profileEstimatedMaterialCost)} / pack</p>
              {!packMaterials.length ? <Notice kind="info">Belum ada bahan kemasan di logistik. Tandai pouch, label, dan segel sebagai bahan kemasan terlebih dahulu.</Notice> : null}
            </Panel>
            <div className="flex justify-end gap-2"><button type="button" className={secondaryButton} onClick={() => setProfileOpen(false)}>Batal</button><button disabled={busy || !profileItems.some((row) => row.component_type === "PACKAGING_COMPONENT" && row.material_id) || profileItems.some((row) => !row.material_id) || profileBulkPerPack <= 0 || !profileForm.source_business_product_id} className={primaryButton}>{busy ? "Menyimpan…" : "Simpan konfigurasi"}</button></div>
          </form>
        </Dialog>
      ) : null}

      {profileDetail ? (
        <Dialog title="Detail konfigurasi" onClose={() => setProfileDetail(null)}>
          <div className="space-y-3">
            <div className="rounded-xl bg-slate-50 p-3 dark:bg-slate-900">
              <p className="text-sm font-bold">{profileDetail.name}</p>
              <p className="mt-1 text-[10px] text-slate-500">{profileDetail.sku} · Versi {profileDetail.version} · {profileDetail.package_type}</p>
              <div className="mt-3 grid grid-cols-3 gap-2 text-center">
                <div><p className="text-[9px] text-slate-500">Netto</p><p className="text-sm font-bold">{formatQuantity(profileDetail.net_weight_grams)} g</p></div>
                <div><p className="text-[9px] text-slate-500">Curah</p><p className="text-sm font-bold">{formatQuantity(profileDetail.bulk_product_quantity_per_pack_grams)} g</p></div>
                <div><p className="text-[9px] text-slate-500">Harga</p><p className="text-sm font-bold">{formatRupiah(profileDetail.selling_price)}</p></div>
              </div>
            </div>
            <div className="space-y-2">
              {profileDetail.items.map((item) => <div key={item.material_id} className="flex items-center justify-between gap-3 border-b border-slate-100 py-2 text-xs last:border-0 dark:border-slate-800"><span>{item.name}<span className="ml-2 text-[9px] text-slate-400">{item.component_type === "PRODUCT_INGREDIENT" ? "Isi" : "Kemasan"}</span></span><strong>{formatQuantity(item.quantity_per_pack)} {item.base_unit_code}</strong></div>)}
            </div>
            {profiles.filter((item) => item.code === profileDetail.code).length > 1 ? <div className="border-t border-slate-100 pt-3 dark:border-slate-800"><p className="mb-2 text-[10px] font-bold">Riwayat versi konfigurasi</p><div className="space-y-1">{profiles.filter((item) => item.code === profileDetail.code).sort((a, b) => b.version - a.version).map((item) => <div key={item.id} className="flex items-center justify-between gap-2 text-[10px]"><span>Versi {item.version}</span><span className="text-slate-500">{item.is_current ? "Aktif" : "Riwayat"}</span></div>)}</div></div> : null}
            <div className="flex justify-end"><button type="button" className={primaryButton} onClick={() => resetProfileForm(profileDetail)}><Pencil className="h-3.5 w-3.5" /> Buat versi baru</button></div>
          </div>
        </Dialog>
      ) : null}

      {runOpen ? (
        <Dialog title="Pengemasan baru" onClose={() => setRunOpen(false)} width="max-w-3xl">
          <form onSubmit={savePackagingRecord} className="space-y-3">
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Field label="Batch produksi" help="Telusuri batch berdasarkan nomor, produk curah, atau tanggal produksi. Hanya batch dengan sisa curah yang dapat dipilih.">
                <button type="button" onClick={openBatchPicker} className={inputClass + " flex items-center justify-between gap-2 text-left"}>
                  <span className="min-w-0">
                    <span className="block truncate font-semibold">{selectedLot ? simpleBatchLabel(selectedLot) : "Pilih batch produksi"}</span>
                    <span className="mt-0.5 block truncate text-[10px] font-normal text-slate-500">{selectedLot ? selectedLot.product_name + " · sisa " + formatQuantity(Number(selectedLot.available_grams) - Number(selectedLot.reserved_grams || 0)) + " g" : "Cari dari daftar batch yang tersedia"}</span>
                  </span>
                  <Search className="h-4 w-4 shrink-0 text-slate-400" />
                </button>
              </Field>
              <Field label="Konfigurasi kemasan"><select required className={inputClass} value={runForm.profile_id} onChange={(event) => selectRunProfile(event.target.value)}><option value="">Pilih ukuran / SKU</option>{profiles.filter((row) => row.is_active && row.is_current && (!selectedLot || row.source_business_product_id === selectedLot.business_product_id)).map((row) => <option key={row.id} value={row.id}>{row.name} · {formatQuantity(row.net_weight_grams)} g</option>)}</select></Field>
            </div>
            <div className="grid grid-cols-2 gap-2">
              <Field label="Jumlah berhasil dikemas"><input required type="number" min="1" step="1" className={inputClass} value={runForm.good_pack_count} onChange={(event) => setRunForm({ ...runForm, good_pack_count: event.target.value })} /></Field>
              <Field label="Harga jual / pack" help="Harga aktif SKU akan diperbarui dari angka ini. Harga pekerjaan dan transaksi lama tetap memakai snapshot masing-masing."><input required type="number" min="0" step="1" className={inputClass} value={runForm.selling_price} onChange={(event) => setRunForm({ ...runForm, selling_price: event.target.value })} /></Field>
            </div>
            {selectedProfile && selectedLot && totalPackCount > 0 ? (
              <div className="rounded-xl border border-slate-200 bg-slate-50 p-3 dark:border-slate-800 dark:bg-slate-900">
                <div className="flex items-center justify-between gap-2"><strong className="text-xs">Perhitungan otomatis</strong><Help>Jumlah kebutuhan mengikuti BOM per kemasan. Jumlah kemasan gagal ikut memakai bahan sesuai realisasi. HPP dan sisa curah dihitung kembali oleh backend saat disimpan.</Help></div>
                <div className="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4">
                  <div><p className="text-[9px] text-slate-500">Kemasan diproses</p><p className="text-sm font-bold">{formatQuantity(totalPackCount)} pcs</p></div>
                  <div><p className="text-[9px] text-slate-500">Isi netto</p><p className="text-sm font-bold">{formatQuantity(Number(selectedProfile.net_weight_grams) * totalPackCount)} g</p></div>
                  <div><p className="text-[9px] text-slate-500">Curah dibutuhkan</p><p className="text-sm font-bold">{formatQuantity(bulkNeed)} g</p></div>
                  <div><p className="text-[9px] text-slate-500">Curah tersisa</p><p className="text-sm font-bold">{formatQuantity(bulkAvailable - bulkNeed)} g</p></div>
                </div>
                <div className="mt-2 space-y-1 border-t border-slate-200 pt-2 dark:border-slate-700">
                  {expectedMaterialLines.map((line) => <div key={line.material_id} className="flex justify-between gap-2 text-[10px]"><span>{line.name}</span><strong>{formatQuantity(line.needed)} {line.base_unit_code}</strong></div>)}
                </div>
                <div className="mt-3 grid grid-cols-2 gap-2 border-t border-slate-200 pt-2 dark:border-slate-700">
                  <div><p className="text-[9px] text-slate-500">Estimasi HPP / pack</p><p className="text-sm font-bold">{formatRupiah(estimatedUnitCost)}</p></div>
                  <div><p className="text-[9px] text-slate-500">Estimasi laba kotor / pack</p><p className={estimatedGross >= 0 ? "text-sm font-bold text-emerald-700 dark:text-emerald-300" : "text-sm font-bold text-red-600"}>{formatRupiah(estimatedGross)}</p></div>
                </div>
                {bulkNeed > bulkAvailable ? <p className="mt-2 text-[10px] font-semibold text-red-600">Stok curah tidak mencukupi.</p> : null}
              </div>
            ) : null}
            <details className="rounded-xl border border-slate-200 dark:border-slate-800">
              <summary className="cursor-pointer px-3 py-2.5 text-xs font-semibold">Penyesuaian dan biaya (opsional)</summary>
              <div className="space-y-3 border-t border-slate-200 p-3 dark:border-slate-800">
                <Field label="Total keripik curah aktual (gram)" help="Kosongkan bila pemakaian sesuai komposisi standar. Isi total gram aktual hanya jika ada pemakaian tambahan atau susut."><input type="number" min={bulkNeed} step="0.001" className={inputClass} value={runForm.actual_bulk_used_grams} onChange={(event) => setRunForm({ ...runForm, actual_bulk_used_grams: event.target.value })} placeholder={bulkNeed ? formatQuantity(bulkNeed) : "Otomatis"} /></Field>
                <div className="grid grid-cols-2 gap-2">
                  <Field label="Kemasan gagal (pcs)"><input type="number" min="0" step="1" className={inputClass} value={runForm.rejected_pack_count} onChange={(event) => setRunForm({ ...runForm, rejected_pack_count: event.target.value })} /></Field>
                  <Field label="Biaya tenaga kerja (Rp)"><input type="number" min="0" step="1" className={inputClass} value={runForm.labour_cost} onChange={(event) => setRunForm({ ...runForm, labour_cost: event.target.value })} /></Field>
                  <Field label="Biaya energi (Rp)"><input type="number" min="0" step="1" className={inputClass} value={runForm.energy_cost} onChange={(event) => setRunForm({ ...runForm, energy_cost: event.target.value })} /></Field>
                  <Field label="Biaya lain (Rp)"><input type="number" min="0" step="1" className={inputClass} value={runForm.other_cost} onChange={(event) => setRunForm({ ...runForm, other_cost: event.target.value })} /></Field>
                </div>
                {selectedProfile ? <div className="space-y-2 border-t border-slate-200 pt-2 dark:border-slate-700"><p className="text-[10px] font-bold">Koreksi pemakaian bahan jika ada selisih</p>{selectedProfile.items.map((item) => <div key={item.material_id} className="grid grid-cols-2 gap-2"><p className="col-span-2 text-[10px] text-slate-500">{item.name} · standar {formatQuantity(Number(item.quantity_per_pack) * totalPackCount)} {item.base_unit_code}</p><Field label="Terpakai"><input type="number" min="0" step="any" className={inputClass} value={materialAdjustments[String(item.material_id)]?.consumed ?? ""} onChange={(event) => setMaterialAdjustments((current) => ({ ...current, [String(item.material_id)]: { consumed: event.target.value, waste: current[String(item.material_id)]?.waste ?? "" } }))} /></Field><Field label="Terbuang"><input type="number" min="0" step="any" className={inputClass} value={materialAdjustments[String(item.material_id)]?.waste ?? ""} onChange={(event) => setMaterialAdjustments((current) => ({ ...current, [String(item.material_id)]: { consumed: current[String(item.material_id)]?.consumed ?? "", waste: event.target.value } }))} /></Field></div>)}</div> : null}
              </div>
            </details>
            <Panel title="Pemeriksaan mutu" action={<Help>Centang Lulus atau Tidak Lulus untuk setiap pemeriksaan. Temuan wajib diisi jika Tidak Lulus. Jika ada yang tidak lulus, hasil ditahan dan belum masuk stok penjualan.</Help>}>
              <div className="space-y-2">
                {PACK_CHECKS.map((item) => {
                  const value = checks[item.code];
                  const failed = value.result === "FAIL";
                  return (
                    <div key={item.code} className="rounded-xl border border-slate-200 p-2.5 dark:border-slate-800">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <p className="min-w-0 flex-1 text-xs font-semibold">{item.label}</p>
                        <div className="flex shrink-0 gap-1">
                          <label className={"inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[10px] font-semibold " + (value.result === "PASS" ? "border-emerald-300 bg-emerald-50 text-emerald-700 dark:border-emerald-800 dark:bg-emerald-950/30 dark:text-emerald-300" : "border-slate-200 text-slate-500 dark:border-slate-700")}>
                            <input type="checkbox" checked={value.result === "PASS"} onChange={(event) => setChecks((current) => ({ ...current, [item.code]: { ...current[item.code], result: event.target.checked ? "PASS" : "", observed: "", notes: "" } }))} /> Lulus
                          </label>
                          <label className={"inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[10px] font-semibold " + (failed ? "border-red-300 bg-red-50 text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-300" : "border-slate-200 text-slate-500 dark:border-slate-700")}>
                            <input type="checkbox" checked={failed} onChange={(event) => setChecks((current) => ({ ...current, [item.code]: { ...current[item.code], result: event.target.checked ? "FAIL" : "", observed: "", notes: "" } }))} /> Tidak lulus
                          </label>
                        </div>
                      </div>
                      {failed ? <details open className="mt-2 border-t border-slate-100 pt-2 dark:border-slate-800"><summary className="cursor-pointer text-[10px] font-semibold text-red-600">Temuan dan catatan</summary><div className="mt-2 grid gap-2 sm:grid-cols-2"><Field label="Temuan (wajib)"><input required className={inputClass} value={value.observed} onChange={(event) => setChecks((current) => ({ ...current, [item.code]: { ...current[item.code], observed: event.target.value } }))} /></Field><Field label="Catatan (opsional)"><input className={inputClass} value={value.notes} onChange={(event) => setChecks((current) => ({ ...current, [item.code]: { ...current[item.code], notes: event.target.value } }))} /></Field></div></details> : null}
                    </div>
                  );
                })}
              </div>
            </Panel>
            <div className="flex justify-end gap-2 border-t border-slate-100 pt-3 dark:border-slate-800">
              <button type="button" className={secondaryButton} onClick={() => setRunOpen(false)}>Batal</button>
              <button disabled={busy || !selectedLot || !selectedProfile || goodCount <= 0 || !allChecksSelected || failedCheckMissingFinding || bulkNeed > bulkAvailable} className={primaryButton}><Save className="h-3.5 w-3.5" /> {busy ? "Menyimpan…" : "Simpan hasil pengemasan"}</button>
            </div>
          </form>
        </Dialog>
      ) : null}

      {batchPickerOpen ? (
        <Dialog title="Pilih batch produksi" onClose={() => setBatchPickerOpen(false)} width="max-w-5xl">
          <div className="space-y-3">
            <form onSubmit={applyBatchFilters} className="grid grid-cols-1 gap-2 rounded-xl bg-slate-50 p-3 dark:bg-slate-900 sm:grid-cols-2 lg:grid-cols-4">
              <Field label="Cari batch / produk">
                <div className="relative">
                  <Search className="pointer-events-none absolute left-3 top-3 h-3.5 w-3.5 text-slate-400" />
                  <input className={inputClass + " pl-9"} value={batchPickerQuery} onChange={(event) => setBatchPickerQuery(event.target.value)} placeholder="Nomor batch, produk, lot…" />
                </div>
              </Field>
              <Field label="Tanggal produksi mulai">
                <input type="date" className={inputClass} value={batchDateFrom} onChange={(event) => setBatchDateFrom(event.target.value)} />
              </Field>
              <Field label="Tanggal produksi sampai">
                <input type="date" className={inputClass} value={batchDateTo} onChange={(event) => setBatchDateTo(event.target.value)} />
              </Field>
              <Field label="Produk curah">
                <select className={inputClass} value={batchProductFilter} onChange={(event) => setBatchProductFilter(event.target.value)}>
                  <option value="">Semua produk curah</option>
                  {bulkProducts.map((product) => <option key={product.id} value={product.id}>{product.name}</option>)}
                </select>
              </Field>
              <div className="flex flex-wrap items-end gap-2 sm:col-span-2 lg:col-span-4">
                <button type="submit" disabled={batchPickerLoading} className={primaryButton}><Search className="h-3.5 w-3.5" /> Cari batch</button>
                <button type="button" className={secondaryButton} onClick={() => {
                  setBatchPickerQuery("");
                  setBatchDateFrom("");
                  setBatchDateTo("");
                  setBatchProductFilter("");
                  void loadBatchOptions(1, { query: "", dateFrom: "", dateTo: "", productID: "" });
                }}>Reset filter</button>
                <span className="ml-auto text-[10px] text-slate-500">Hanya batch dengan stok curah tersisa</span>
              </div>
            </form>

            {batchPickerError ? <Notice>{batchPickerError}</Notice> : null}
            <div className="flex items-center justify-between gap-2">
              <p className="text-xs font-semibold">{batchPickerTotal} batch ditemukan</p>
              <p className="text-[10px] text-slate-400">20 baris per halaman</p>
            </div>
            <div className="overflow-hidden rounded-xl border border-slate-200 dark:border-slate-800">
              <div className="max-h-[min(52vh,470px)] overflow-auto">
                <table className="w-full min-w-[760px] text-left text-xs">
                  <thead className="sticky top-0 z-10 bg-slate-100 text-[9px] font-bold uppercase tracking-wide text-slate-500 dark:bg-slate-900 dark:text-slate-400">
                    <tr>
                      <th className="px-3 py-2.5">Tanggal</th>
                      <th className="px-3 py-2.5">Batch produksi</th>
                      <th className="px-3 py-2.5">Produk curah</th>
                      <th className="px-3 py-2.5">Kode lot</th>
                      <th className="px-3 py-2.5 text-right">Stok tersedia</th>
                      <th className="px-3 py-2.5 text-right">Aksi</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {batchPickerLoading ? (
                      <tr><td colSpan={6} className="px-3 py-8"><LoadingState /></td></tr>
                    ) : batchPickerItems.length === 0 ? (
                      <tr><td colSpan={6} className="px-3 py-8 text-center text-xs text-slate-500">Batch tidak ditemukan untuk filter ini atau stok curah sudah habis.</td></tr>
                    ) : batchPickerItems.map((lot) => (
                      <tr key={lot.id} className="hover:bg-slate-50 dark:hover:bg-slate-900/60">
                        <td className="whitespace-nowrap px-3 py-2.5 text-[10px] text-slate-500">{batchDateLabel(lot.produced_at)}</td>
                        <td className="px-3 py-2.5">
                          <strong className="block text-xs">{simpleBatchLabel(lot)}</strong>
                          <span className="text-[9px] text-slate-400">ID batch {lot.batch_id}</span>
                        </td>
                        <td className="px-3 py-2.5 text-xs">{lot.product_name}</td>
                        <td className="px-3 py-2.5 text-[10px] text-slate-500">{lot.lot_code}</td>
                        <td className="whitespace-nowrap px-3 py-2.5 text-right">
                          <strong>{formatQuantity(lot.free_grams ?? (Number(lot.available_grams) - Number(lot.reserved_grams)))} g</strong>
                          <span className="block text-[9px] text-slate-400">dari {formatQuantity(lot.produced_grams)} g</span>
                        </td>
                        <td className="px-3 py-2.5 text-right">
                          <button type="button" className={primaryButton} onClick={() => chooseBatchOption(lot)}>Pilih</button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <div className="flex items-center justify-between gap-2 border-t border-slate-200 bg-white px-3 py-2 dark:border-slate-800 dark:bg-slate-950">
                <span className="text-[10px] text-slate-500">Halaman {batchPickerPage} · {batchPickerTotal} hasil</span>
                <div className="flex gap-1">
                  <button type="button" disabled={batchPickerLoading || batchPickerPage <= 1} className={secondaryButton} onClick={() => void loadBatchOptions(batchPickerPage - 1)}><ChevronLeft className="h-3.5 w-3.5" /> Sebelumnya</button>
                  <button type="button" disabled={batchPickerLoading || !batchPickerHasNext} className={secondaryButton} onClick={() => void loadBatchOptions(batchPickerPage + 1)}>Berikutnya <ChevronRight className="h-3.5 w-3.5" /></button>
                </div>
              </div>
            </div>
          </div>
        </Dialog>
      ) : null}
    </div>
  );
}
