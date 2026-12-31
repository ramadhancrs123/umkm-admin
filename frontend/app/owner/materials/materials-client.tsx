"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { Boxes, CircleDollarSign, Plus, RefreshCw, Search, Tag, Truck } from "lucide-react";
import { manufacturingApi, formatQuantity, formatRupiah, dateTimeLabel } from "@/lib/manufacturing-client";
import { generateNameCode } from "@/lib/manufacturing-code";
import {
  fromBaseStockQuantity,
  pricePerPurchaseUnit,
  purchaseUnitsForMaterial,
  preferredPurchaseUnit,
  stockDisplayUnit,
  toBaseStockQuantity,
  totalPurchaseCost,
  type ManufacturingUnit,
} from "@/lib/manufacturing-units";
import {
  Dialog, EmptyState, Field, inputClass, LoadingState, Notice, PageIntro, Panel,
  primaryButton, secondaryButton, StatusBadge,
} from "@/components/manufacturing/ui";

type MaterialCategory = { id: number; name: string; material_count: number };
type Material = {
  id: number; code: string; name: string; category: string; category_id: number;
  dimension: string; base_unit_code: string; is_packaging_material: boolean;
  brand: string; specification: string; on_hand: string; reserved: string;
  available: string; average_unit_cost?: string; min_stock: string;
  latest_purchase_unit_cost?: string; latest_purchase_at?: string | null;
  latest_supplier_name?: string;
};
type MaterialPriceHistory = {
  id: number; lot_code: string; quantity_base: string; base_unit_code: string;
  unit_cost_per_base?: string; total_cost?: number; supplier_name: string; received_at: string;
};

type MaterialForm = {
  name: string;
  category_id: string;
  dimension: string;
  base_unit_code: string;
  min_stock: string;
  is_packaging_material: boolean;
  brand: string;
  specification: string;
};

type ReceiptForm = {
  material_id: string;
  unit_code: string;
  quantity: string;
  unit_price: string;
  supplier_name: string;
  supplier_lot_code: string;
  lot_code: string;
  expires_at: string;
  note: string;
};

const DIMENSIONS = [
  { value: "MASS", label: "Berat", baseUnit: "g" },
  { value: "VOLUME", label: "Volume", baseUnit: "ml" },
  { value: "COUNT", label: "Jumlah", baseUnit: "pcs" },
];

const emptyReceipt: ReceiptForm = {
  material_id: "", unit_code: "", quantity: "", unit_price: "", supplier_name: "",
  supplier_lot_code: "", lot_code: "", expires_at: "", note: "",
};

export function MaterialsClient() {
  const [units, setUnits] = useState<ManufacturingUnit[]>([]);
  const [categories, setCategories] = useState<MaterialCategory[]>([]);
  const [materials, setMaterials] = useState<Material[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [dialogError, setDialogError] = useState("");
  const [notice, setNotice] = useState("");
  const [activeTab, setActiveTab] = useState<"stok" | "harga">("stok");
  const [dialog, setDialog] = useState<"create" | "receive" | null>(null);
  const [categoryOpen, setCategoryOpen] = useState(false);
  const [historyMaterial, setHistoryMaterial] = useState<Material | null>(null);
  const [priceHistory, setPriceHistory] = useState<MaterialPriceHistory[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [historyError, setHistoryError] = useState("");
  const [categoryName, setCategoryName] = useState("");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [materialSearch, setMaterialSearch] = useState("");
  const [materialCategoryFilter, setMaterialCategoryFilter] = useState("all");
  const [form, setForm] = useState<MaterialForm>({
    name: "", category_id: "", dimension: "MASS", base_unit_code: "g", min_stock: "0",
    is_packaging_material: false, brand: "", specification: "",
  });
  const [receive, setReceive] = useState<ReceiptForm>(emptyReceipt);

  const load = useCallback(async () => {
    try {
      const [unitRows, categoryRows, materialRows] = await Promise.all([
        manufacturingApi<ManufacturingUnit[]>("manufacturing/units"),
        manufacturingApi<MaterialCategory[]>("manufacturing/material-categories"),
        manufacturingApi<Material[]>("manufacturing/materials"),
      ]);
      setUnits(unitRows);
      setCategories(categoryRows);
      setMaterials(materialRows);
      setForm((current) => ({
        ...current,
        category_id: current.category_id || String(categoryRows[0]?.id ?? ""),
        base_unit_code: unitRows.find((unit) => unit.dimension === current.dimension && unit.code === unit.base_unit_code)?.code
          ?? current.base_unit_code,
      }));
      setReceive((current) => {
        const selected = materialRows.find((row) => String(row.id) === current.material_id) ?? materialRows[0];
        if (!selected) return { ...current, material_id: "", unit_code: "", unit_price: "" };
        const availableUnits = purchaseUnitsForMaterial(unitRows, selected.dimension, selected.base_unit_code);
        const currentUnitIsValid = availableUnits.some((unit) => unit.code === current.unit_code);
        const unitCode = currentUnitIsValid ? current.unit_code : preferredPurchaseUnit(unitRows, selected.dimension, selected.base_unit_code);
        const purchaseUnit = availableUnits.find((unit) => unit.code === unitCode);
        const sameSelection = current.material_id === String(selected.id) && current.unit_code === unitCode;
        const referenceBaseCost = Number(selected.latest_purchase_unit_cost || 0) > 0
          ? selected.latest_purchase_unit_cost : selected.average_unit_cost;
        const suggestedPrice = pricePerPurchaseUnit(referenceBaseCost, purchaseUnit);
        return {
          ...current,
          material_id: String(selected.id),
          unit_code: unitCode,
          unit_price: sameSelection && current.unit_price !== ""
            ? current.unit_price : suggestedPrice === null ? "" : String(suggestedPrice),
        };
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "Bahan dan kategori gagal dimuat.");
    } finally {
      setLoading(false);
    }
  }, []);
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);

  const materialCode = useMemo(
    () => generateNameCode(form.name, materials.map((row) => row.code)),
    [form.name, materials],
  );
  const selectedMaterial = materials.find((row) => String(row.id) === receive.material_id);
  const purchaseUnits = selectedMaterial
    ? purchaseUnitsForMaterial(units, selectedMaterial.dimension, selectedMaterial.base_unit_code)
    : [];
  const receiptTotalCost = totalPurchaseCost(receive.quantity, receive.unit_price);
  const priceReference = selectedMaterial && Number(selectedMaterial.latest_purchase_unit_cost || 0) > 0
    ? "Harga pembelian terakhir"
    : selectedMaterial && Number(selectedMaterial.average_unit_cost || 0) > 0
      ? "Biaya rata-rata berjalan" : "Belum ada referensi harga";
  const costsHiddenByPermission = materials.length > 0 && materials.every(
    (material) => material.average_unit_cost === undefined && material.latest_purchase_unit_cost === undefined,
  );
  const visibleMaterials = useMemo(() => {
    const needle = materialSearch.trim().toLocaleLowerCase("id-ID");
    return materials.filter((material) => {
      const matchesCategory = materialCategoryFilter === "all" || String(material.category_id) === materialCategoryFilter;
      const matchesSearch = !needle || [material.name, material.code, material.brand, material.specification]
        .some((value) => value.toLocaleLowerCase("id-ID").includes(needle));
      return matchesCategory && matchesSearch;
    });
  }, [materials, materialSearch, materialCategoryFilter]);

  const saveMaterial = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!form.category_id) { setDialogError("Pilih kategori bahan terlebih dahulu."); return; }
    setBusy(true); setDialogError(""); setNotice("");
    try {
      await manufacturingApi("manufacturing/materials", "POST", {
        ...form,
        category_id: Number(form.category_id),
        code: materialCode,
        min_stock: toBaseStockQuantity(form.min_stock || "0", form.dimension),
      });
      setNotice("Bahan berhasil ditambahkan.");
      setDialog(null);
      setForm((current) => ({
        ...current, name: "", min_stock: "0", brand: "", specification: "", is_packaging_material: false,
      }));
      await load();
    } catch (err) {
      setDialogError(err instanceof Error ? err.message : "Bahan gagal disimpan.");
    } finally { setBusy(false); }
  };

  const saveCategory = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true); setDialogError("");
    try {
      const created = await manufacturingApi<{ id: number; name: string }>(
        "manufacturing/material-categories", "POST", { name: categoryName },
      );
      const updated = await manufacturingApi<MaterialCategory[]>("manufacturing/material-categories");
      setCategories(updated);
      setForm((current) => ({ ...current, category_id: String(created.id) }));
      setCategoryName(""); setCategoryOpen(false);
    } catch (err) {
      setDialogError(err instanceof Error ? err.message : "Kategori baru gagal disimpan.");
    } finally { setBusy(false); }
  };

  const openPriceHistory = async (material: Material) => {
    setHistoryMaterial(material);
    setPriceHistory([]);
    setHistoryError("");
    setHistoryLoading(true);
    try {
      const rows = await manufacturingApi<MaterialPriceHistory[]>(`manufacturing/materials/${material.id}/price-history`);
      setPriceHistory(rows);
    } catch (err) {
      setHistoryError(err instanceof Error ? err.message : "Riwayat harga gagal dimuat.");
    } finally {
      setHistoryLoading(false);
    }
  };

  const selectMaterial = (material: Material) => {
    const unitCode = preferredPurchaseUnit(units, material.dimension, material.base_unit_code);
    const unit = purchaseUnitsForMaterial(units, material.dimension, material.base_unit_code)
      .find((candidate) => candidate.code === unitCode);
    const referenceBaseCost = Number(material.latest_purchase_unit_cost || 0) > 0
      ? material.latest_purchase_unit_cost : material.average_unit_cost;
    const suggestedPrice = pricePerPurchaseUnit(referenceBaseCost, unit);
    setReceive((current) => ({
      ...current,
      material_id: String(material.id),
      unit_code: unitCode,
      quantity: "",
      unit_price: suggestedPrice === null ? "" : String(suggestedPrice),
    }));
    setPickerOpen(false);
    setMaterialSearch("");
    setMaterialCategoryFilter("all");
  };

  const saveReceipt = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!selectedMaterial) { setError("Pilih bahan yang akan diterima."); return; }
    if (!receive.unit_code) { setError("Pilih satuan pembelian."); return; }
    if (receiptTotalCost <= 0) { setDialogError("Masukkan harga pembelian lebih dari nol agar HPP bahan dapat dihitung."); return; }
    setBusy(true); setDialogError(""); setNotice("");
    try {
      await manufacturingApi(`manufacturing/materials/${selectedMaterial.id}/receive`, "POST", {
        quantity: receive.quantity,
        unit_code: receive.unit_code,
        total_cost: receiptTotalCost,
        supplier_name: receive.supplier_name,
        supplier_lot_code: receive.supplier_lot_code,
        lot_code: receive.lot_code,
        expires_at: receive.expires_at,
        note: receive.note,
        paid_amount: 0,
      });
      setNotice("Penerimaan bahan berhasil dicatat.");
      setDialog(null);
      setReceive((current) => ({ ...emptyReceipt, material_id: current.material_id, unit_code: "" }));
      await load();
    } catch (err) {
      setDialogError(err instanceof Error ? err.message : "Penerimaan bahan gagal disimpan.");
    } finally { setBusy(false); }
  };

  return (
    <div className="min-w-0">
      <PageIntro title="Bahan & Penerimaan" action={
        <>
          <button type="button" className={secondaryButton} onClick={() => void load()} aria-label="Muat ulang"><RefreshCw className="h-3.5 w-3.5" /></button>
          <button type="button" className={secondaryButton} onClick={() => { setError(""); setDialogError(""); setDialog("receive"); }}><Truck className="h-4 w-4" /> Terima bahan</button>
          <button type="button" className={primaryButton} onClick={() => { setError(""); setDialogError(""); setDialog("create"); }}><Plus className="h-4 w-4" /> Bahan baru</button>
        </>
      } />
      <div role="group" aria-label="Bagian bahan dan harga" className="mb-3 grid grid-cols-2 gap-1 rounded-xl border border-slate-200 bg-slate-100 p-1 dark:border-slate-800 dark:bg-slate-900">
        <button type="button" aria-pressed={activeTab === "stok"} onClick={() => setActiveTab("stok")} className={"inline-flex min-h-10 items-center justify-center gap-2 rounded-lg px-3 text-xs font-bold transition " + (activeTab === "stok" ? "bg-white text-slate-900 shadow-sm dark:bg-slate-800 dark:text-white" : "text-slate-500 dark:text-slate-400")}>
          <Boxes className="h-4 w-4" /> Bahan & Stok
        </button>
        <button type="button" aria-pressed={activeTab === "harga"} onClick={() => setActiveTab("harga")} className={"inline-flex min-h-10 items-center justify-center gap-2 rounded-lg px-3 text-xs font-bold transition " + (activeTab === "harga" ? "bg-white text-slate-900 shadow-sm dark:bg-slate-800 dark:text-white" : "text-slate-500 dark:text-slate-400")}>
          <CircleDollarSign className="h-4 w-4" /> Harga Bahan
        </button>
      </div>
      {error ? <div className="mb-3"><Notice>{error}</Notice></div> : null}
      {notice ? <div className="mb-3"><Notice kind="success">{notice}</Notice></div> : null}
      {activeTab === "stok" ? <>
      <div className="mb-3 grid grid-cols-2 gap-2 sm:grid-cols-3">
        <div className="rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50"><p className="text-[11px] text-slate-500">Jenis bahan</p><p className="mt-1 text-xl font-bold tabular-nums">{materials.length}</p></div>
        <div className="rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50"><p className="text-[11px] text-slate-500">Stok menipis</p><p className="mt-1 text-xl font-bold tabular-nums">{materials.filter((row) => Number(row.available) <= Number(row.min_stock)).length}</p></div>
        <div className="col-span-2 rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50 sm:col-span-1"><p className="text-[11px] text-slate-500">Bahan kemasan</p><p className="mt-1 text-xl font-bold tabular-nums">{materials.filter((row) => row.is_packaging_material).length}</p></div>
      </div>
      <Panel title="Daftar bahan" action={<span className="text-[10px] text-slate-400">{categories.length} kategori</span>}>
        {loading ? <LoadingState /> : materials.length === 0 ? <EmptyState>Belum ada bahan. Tambahkan bahan pertama untuk mulai mencatat stok.</EmptyState> : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[620px] text-left text-xs">
              <thead><tr className="border-b border-slate-200 text-[10px] uppercase tracking-wide text-slate-400 dark:border-slate-800"><th className="pb-2 pr-3">Bahan</th><th className="pb-2 pr-3">Kategori</th><th className="pb-2 pr-3">Stok tersedia</th><th className="pb-2 pr-3">Batas minimum</th><th className="pb-2">Jenis</th></tr></thead>
              <tbody>{materials.map((row) => {
                const available = fromBaseStockQuantity(row.available, row.dimension);
                const minimum = fromBaseStockQuantity(row.min_stock, row.dimension);
                const unit = stockDisplayUnit(row.dimension);
                const low = available <= minimum;
                return <tr key={row.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900">
                  <td className="py-3 pr-3"><p className="font-semibold text-slate-900 dark:text-slate-100">{row.name}</p><p className="mt-0.5 text-[10px] text-slate-400">{row.code} · {unit}</p></td>
                  <td className="py-3 pr-3 text-slate-600 dark:text-slate-300">{row.category}</td>
                  <td className={`py-3 pr-3 font-bold tabular-nums ${low ? "text-amber-600 dark:text-amber-400" : "text-slate-800 dark:text-slate-200"}`}>{formatQuantity(available)} {unit}</td>
                  <td className="py-3 pr-3 text-slate-600 dark:text-slate-300">{formatQuantity(minimum)} {unit}</td>
                  <td className="py-3">{row.is_packaging_material ? <StatusBadge value="PACKAGING" labels={{ PACKAGING: "Kemasan" }} /> : <span className="text-slate-500">Bahan produksi</span>}</td>
                </tr>;
              })}</tbody>
            </table>
          </div>
        )}
      </Panel>
      </> : (
        <Panel title="Harga bahan" action={<span className="text-[10px] text-slate-400">{materials.length} bahan</span>}>
          <div className="mb-3 rounded-lg border border-amber-200 bg-amber-50/70 px-3 py-2 text-[10px] leading-relaxed text-amber-900 dark:border-amber-900/60 dark:bg-amber-950/20 dark:text-amber-200">
            Harga pembelian terakhir menjadi referensi saat menerima bahan. Biaya rata-rata berjalan digunakan untuk estimasi BOM dan batch. Perubahan harga dicatat melalui transaksi penerimaan, bukan diedit langsung.
          </div>
          {costsHiddenByPermission ? <div className="mb-3"><Notice kind="info">Rincian harga hanya terlihat bagi pengguna yang memiliki izin melihat biaya/HPP. Anda tetap dapat mencatat harga sesuai nota saat menerima bahan.</Notice></div> : null}
          {loading ? <LoadingState /> : materials.length === 0 ? <EmptyState>Belum ada bahan yang memiliki informasi harga.</EmptyState> : (
            <>
              <div className="space-y-2 sm:hidden">
                {materials.map((material) => {
                  const unitCode = preferredPurchaseUnit(units, material.dimension, material.base_unit_code);
                  const unit = purchaseUnitsForMaterial(units, material.dimension, material.base_unit_code).find((item) => item.code === unitCode);
                  const latest = pricePerPurchaseUnit(material.latest_purchase_unit_cost, unit);
                  const average = pricePerPurchaseUnit(material.average_unit_cost, unit);
                  return <div key={material.id} className="rounded-xl border border-slate-200 p-3 dark:border-slate-800">
                    <div className="flex items-start justify-between gap-3">
                      <div className="min-w-0"><p className="truncate text-xs font-bold">{material.name}</p><p className="mt-0.5 text-[10px] text-slate-500">{material.code} · {unitCode || stockDisplayUnit(material.dimension)}</p></div>
                      <div className="flex shrink-0 gap-1.5">
                        <button type="button" className={secondaryButton + " min-h-8 px-2"} onClick={() => void openPriceHistory(material)}>Riwayat</button>
                        <button type="button" className={secondaryButton + " min-h-8 px-2"} onClick={() => { setReceive({ ...emptyReceipt, material_id: String(material.id), unit_code: unitCode, unit_price: latest === null ? average === null ? "" : String(average) : String(latest) }); setDialogError(""); setDialog("receive"); }}>Terima</button>
                      </div>
                    </div>
                    <div className="mt-3 grid grid-cols-2 gap-2">
                      <div><p className="text-[9px] text-slate-500">Harga terakhir</p><p className="mt-0.5 text-xs font-bold tabular-nums">{latest === null ? "—" : formatRupiah(latest)} <span className="font-normal text-slate-500">/{unitCode}</span></p></div>
                      <div><p className="text-[9px] text-slate-500">Rata-rata berjalan</p><p className="mt-0.5 text-xs font-bold tabular-nums">{average === null ? "—" : formatRupiah(average)} <span className="font-normal text-slate-500">/{unitCode}</span></p></div>
                    </div>
                    <p className="mt-2 text-[9px] text-slate-400">{material.latest_purchase_at ? dateTimeLabel(material.latest_purchase_at) : "Belum ada transaksi pembelian"}{material.latest_supplier_name ? " · " + material.latest_supplier_name : ""}</p>
                  </div>;
                })}
              </div>
              <div className="hidden overflow-x-auto sm:block">
                <table className="w-full min-w-[680px] text-left text-xs">
                  <thead><tr className="border-b border-slate-200 text-[10px] uppercase tracking-wide text-slate-400 dark:border-slate-800"><th className="pb-2 pr-3">Bahan</th><th className="pb-2 pr-3">Harga terakhir</th><th className="pb-2 pr-3">Rata-rata berjalan</th><th className="pb-2 pr-3">Pembelian terakhir</th><th className="pb-2">Aksi</th></tr></thead>
                  <tbody>{materials.map((material) => {
                    const unitCode = preferredPurchaseUnit(units, material.dimension, material.base_unit_code);
                    const unit = purchaseUnitsForMaterial(units, material.dimension, material.base_unit_code).find((item) => item.code === unitCode);
                    const latest = pricePerPurchaseUnit(material.latest_purchase_unit_cost, unit);
                    const average = pricePerPurchaseUnit(material.average_unit_cost, unit);
                    return <tr key={material.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900">
                      <td className="py-3 pr-3"><p className="font-semibold">{material.name}</p><p className="text-[10px] text-slate-400">{material.code}</p></td>
                      <td className="py-3 pr-3"><p className="font-bold tabular-nums">{latest === null ? "—" : formatRupiah(latest)}</p><p className="text-[10px] text-slate-400">per {unitCode || stockDisplayUnit(material.dimension)}</p></td>
                      <td className="py-3 pr-3"><p className="font-bold tabular-nums">{average === null ? "—" : formatRupiah(average)}</p><p className="text-[10px] text-slate-400">per {unitCode || stockDisplayUnit(material.dimension)}</p></td>
                      <td className="py-3 pr-3"><p className="text-[10px] text-slate-600 dark:text-slate-300">{material.latest_purchase_at ? dateTimeLabel(material.latest_purchase_at) : "Belum ada pembelian"}</p><p className="text-[10px] text-slate-400">{material.latest_supplier_name || "Pemasok belum dicatat"}</p></td>
                      <td className="py-3"><div className="flex gap-1.5"><button type="button" className={secondaryButton + " min-h-8 px-2"} onClick={() => void openPriceHistory(material)}>Riwayat</button><button type="button" className={secondaryButton + " min-h-8 px-2"} onClick={() => { setReceive({ ...emptyReceipt, material_id: String(material.id), unit_code: unitCode, unit_price: latest === null ? average === null ? "" : String(average) : String(latest) }); setDialogError(""); setDialog("receive"); }}>Terima bahan</button></div></td>
                    </tr>;
                  })}</tbody>
                </table>
              </div>
            </>
          )}
        </Panel>
      )}

      {historyMaterial ? <Dialog title={`Riwayat harga · ${historyMaterial.name}`} onClose={() => setHistoryMaterial(null)} width="max-w-2xl">
        <div className="space-y-3">
          <div className="rounded-lg border border-amber-200 bg-amber-50/70 px-3 py-2 text-[10px] leading-relaxed text-amber-900 dark:border-amber-900/60 dark:bg-amber-950/20 dark:text-amber-200">
            Riwayat ini diambil dari transaksi penerimaan bahan. Harga lama tetap tersimpan walaupun lot pembeliannya sudah habis.
          </div>
          {historyLoading ? <LoadingState /> : historyError ? <Notice>{historyError}</Notice> : priceHistory.length === 0 ? (
            <EmptyState>Belum ada transaksi penerimaan untuk bahan ini.</EmptyState>
          ) : (
            <div className="max-h-[60vh] space-y-2 overflow-y-auto pr-1">
              {priceHistory.map((entry) => {
                const purchaseUnitCode = preferredPurchaseUnit(units, historyMaterial.dimension, historyMaterial.base_unit_code);
                const purchaseUnit = purchaseUnitsForMaterial(units, historyMaterial.dimension, historyMaterial.base_unit_code)
                  .find((unit) => unit.code === purchaseUnitCode);
                const unitPrice = pricePerPurchaseUnit(entry.unit_cost_per_base, purchaseUnit);
                const quantity = fromBaseStockQuantity(entry.quantity_base, historyMaterial.dimension);
                return <div key={entry.id} className="rounded-xl border border-slate-200 p-3 dark:border-slate-800">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div><p className="text-xs font-bold">{dateTimeLabel(entry.received_at)}</p><p className="mt-0.5 text-[10px] text-slate-500">{entry.supplier_name || "Pemasok tidak dicatat"} · {entry.lot_code || "Tanpa kode lot"}</p></div>
                    <span className="rounded-full bg-slate-100 px-2 py-1 text-[9px] font-semibold text-slate-600 dark:bg-slate-800 dark:text-slate-300">Penerimaan</span>
                  </div>
                  <div className="mt-3 grid grid-cols-2 gap-3 sm:grid-cols-3">
                    <div><p className="text-[9px] text-slate-500">Jumlah diterima</p><p className="mt-0.5 text-xs font-bold tabular-nums">{formatQuantity(quantity)} {stockDisplayUnit(historyMaterial.dimension)}</p></div>
                    <div><p className="text-[9px] text-slate-500">Harga satuan</p><p className="mt-0.5 text-xs font-bold tabular-nums">{unitPrice === null ? "—" : formatRupiah(unitPrice)} <span className="font-normal text-slate-500">/{purchaseUnitCode}</span></p></div>
                    <div className="col-span-2 sm:col-span-1"><p className="text-[9px] text-slate-500">Total pembelian</p><p className="mt-0.5 text-xs font-bold tabular-nums">{entry.total_cost === undefined ? "—" : formatRupiah(entry.total_cost)}</p></div>
                  </div>
                </div>;
              })}
            </div>
          )}
          <div className="flex justify-end"><button type="button" className={secondaryButton} onClick={() => setHistoryMaterial(null)}>Tutup</button></div>
        </div>
      </Dialog> : null}

      {dialog === "create" && <Dialog title="Tambah bahan" onClose={() => setDialog(null)}>
        <form onSubmit={saveMaterial} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label="Nama bahan"><input required maxLength={150} className={inputClass} value={form.name} onChange={(event) => setForm({ ...form, name: event.target.value })} placeholder="Kedelai" /></Field>
          <Field label="Kode otomatis"><input readOnly className={`${inputClass} bg-slate-50 text-slate-500 dark:bg-slate-800`} value={form.name.trim() ? materialCode : "Terisi setelah nama diisi"} /></Field>
          <div className="min-w-0 sm:col-span-2">
            <div className="mb-1 flex items-center justify-between gap-2"><span className="text-xs font-semibold text-slate-600 dark:text-slate-400">Kategori</span><button type="button" className="text-[11px] font-bold text-amber-700 hover:underline dark:text-amber-400" onClick={() => { setDialogError(""); setCategoryOpen(true); }}><Plus className="mr-1 inline h-3 w-3" /> Kategori baru</button></div>
            <select required className={inputClass} value={form.category_id} onChange={(event) => setForm({ ...form, category_id: event.target.value })}><option value="">Pilih kategori bahan</option>{categories.map((category) => <option key={category.id} value={category.id}>{category.name}</option>)}</select>
          </div>
          <Field label="Kelompok satuan"><select className={inputClass} value={form.dimension} onChange={(event) => { const dimension = event.target.value; const baseUnit = DIMENSIONS.find((item) => item.value === dimension)?.baseUnit ?? "g"; setForm({ ...form, dimension, base_unit_code: baseUnit, min_stock: "0" }); }}>{DIMENSIONS.map((item) => <option key={item.value} value={item.value}>{item.label}</option>)}</select></Field>
          <Field label={`Satuan stok (${stockDisplayUnit(form.dimension)})`} help="Angka stok tetap dikelola sistem secara konsisten. Admin melihat satuan kerja yang umum: kg, liter, atau pcs."><input readOnly className={`${inputClass} bg-slate-50 text-slate-500 dark:bg-slate-800`} value={form.dimension === "MASS" ? "Kilogram (kg)" : form.dimension === "VOLUME" ? "Liter (L)" : "Buah (pcs)"} /></Field>
          <Field label={`Batas stok minimum (${stockDisplayUnit(form.dimension)})`}><input type="number" min="0" step="any" className={inputClass} value={form.min_stock} onChange={(event) => setForm({ ...form, min_stock: event.target.value })} /></Field>
          <Field label="Merek (opsional)"><input className={inputClass} value={form.brand} onChange={(event) => setForm({ ...form, brand: event.target.value })} /></Field>
          <Field label="Spesifikasi (opsional)"><input className={inputClass} value={form.specification} onChange={(event) => setForm({ ...form, specification: event.target.value })} /></Field>
          <label className="sm:col-span-2 flex min-h-10 items-center gap-2 rounded-xl border border-slate-200 px-3 text-xs font-medium dark:border-slate-800"><input type="checkbox" checked={form.is_packaging_material} onChange={(event) => setForm({ ...form, is_packaging_material: event.target.checked })} className="h-4 w-4 accent-amber-600" /> Bahan kemasan (untuk BOM pengemasan)</label>
          {dialogError ? <div className="sm:col-span-2"><Notice>{dialogError}</Notice></div> : null}
          <div className="sm:col-span-2 flex flex-wrap justify-end gap-2 pt-1"><button type="button" className={secondaryButton} onClick={() => setDialog(null)}>Batal</button><button disabled={busy || !form.base_unit_code || !form.category_id || !form.name.trim()} className={primaryButton}>{busy ? "Menyimpan…" : "Simpan bahan"}</button></div>
        </form>
      </Dialog>}

      {dialog === "receive" && <Dialog title="Penerimaan bahan" onClose={() => setDialog(null)} width="max-w-xl">
        <form onSubmit={saveReceipt} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="sm:col-span-2">
            <Field label="Bahan yang diterima">
              <button type="button" onClick={() => { setMaterialSearch(""); setMaterialCategoryFilter("all"); setPickerOpen(true); }} className={`${inputClass} flex items-center justify-between gap-3 text-left`}>
                <span className="min-w-0">{selectedMaterial ? <><span className="block truncate font-semibold">{selectedMaterial.name}</span><span className="mt-0.5 block text-[10px] text-slate-500">{selectedMaterial.category} · {formatQuantity(fromBaseStockQuantity(selectedMaterial.available, selectedMaterial.dimension))} {stockDisplayUnit(selectedMaterial.dimension)} tersedia</span></> : <span className="text-slate-500">Pilih bahan dari daftar</span>}</span>
                <Search className="h-4 w-4 shrink-0 text-slate-400" />
              </button>
            </Field>
          </div>
          <Field label="Satuan pembelian" help="Mengikuti satuan pada nota atau kemasan pemasok."><select required className={inputClass} value={receive.unit_code} onChange={(event) => {
            const unitCode = event.target.value;
            const nextUnit = purchaseUnits.find((unit) => unit.code === unitCode);
            const referenceBaseCost = Number(selectedMaterial?.latest_purchase_unit_cost || 0) > 0
              ? selectedMaterial?.latest_purchase_unit_cost : selectedMaterial?.average_unit_cost;
            const suggested = pricePerPurchaseUnit(referenceBaseCost, nextUnit);
            setReceive({ ...receive, unit_code: unitCode, unit_price: suggested === null ? "" : String(suggested) });
          }}><option value="">Pilih satuan</option>{purchaseUnits.map((unit) => <option key={unit.code} value={unit.code}>{unit.name} ({unit.code})</option>)}</select></Field>
          <Field label={`Jumlah (${receive.unit_code || "satuan"})`}><input required type="number" min="0.000001" step="any" className={inputClass} value={receive.quantity} onChange={(event) => setReceive({ ...receive, quantity: event.target.value })} placeholder="Contoh: 2.5" /></Field>
          <Field label={`Harga per ${receive.unit_code || "satuan"} (Rp)`} help={priceReference + ". Harga dapat disesuaikan mengikuti nota pembelian terbaru."}><input required type="number" min="1" step="1" className={inputClass} value={receive.unit_price} onChange={(event) => setReceive({ ...receive, unit_price: event.target.value })} placeholder="Masukkan harga satuan" /></Field>
          <Field label="Total nilai pembelian (Rp)" help="Dihitung otomatis dari jumlah × harga satuan."><input readOnly className={`${inputClass} bg-slate-50 font-bold dark:bg-slate-800`} value={receiptTotalCost > 0 ? String(receiptTotalCost) : ""} placeholder="Terhitung otomatis" /></Field>
          <div className="sm:col-span-2">
            <div className="rounded-xl border border-amber-200 bg-amber-50 p-3 dark:border-amber-900/60 dark:bg-amber-950/20">
              <p className="text-[10px] font-semibold uppercase tracking-wide text-amber-800 dark:text-amber-300">Referensi untuk pembelian ini</p>
              <div className="mt-1 flex flex-wrap items-baseline justify-between gap-2"><p className="text-sm font-extrabold tabular-nums text-slate-900 dark:text-slate-100">{receive.unit_code ? "1 " + receive.unit_code + " = " + (receive.unit_price ? formatRupiah(Number(receive.unit_price)) : "Belum diisi") : "Pilih satuan pembelian"}</p><p className="text-[10px] text-slate-600 dark:text-slate-400">Total: {receiptTotalCost > 0 ? formatRupiah(receiptTotalCost) : "—"}</p></div>
              <p className="mt-1 text-[10px] text-slate-600 dark:text-slate-400">{priceReference}. Nilai ini menjadi riwayat pembelian baru setelah penerimaan disimpan.</p>
            </div>
          </div>
          <Field label="Pemasok (opsional)"><input className={inputClass} value={receive.supplier_name} onChange={(event) => setReceive({ ...receive, supplier_name: event.target.value })} placeholder="Nama toko / pemasok" /></Field>
          <Field label="Kode lot pemasok (opsional)"><input className={inputClass} value={receive.supplier_lot_code} onChange={(event) => setReceive({ ...receive, supplier_lot_code: event.target.value })} placeholder="Bila tercantum pada kemasan" /></Field>
          <Field label="Kode lot internal (opsional)"><input className={inputClass} value={receive.lot_code} onChange={(event) => setReceive({ ...receive, lot_code: event.target.value })} placeholder="Dibuat otomatis bila kosong" /></Field>
          <Field label="Kedaluwarsa (opsional)"><input type="date" className={inputClass} value={receive.expires_at} onChange={(event) => setReceive({ ...receive, expires_at: event.target.value })} /></Field>
          <Field label="Catatan (opsional)" className="sm:col-span-2"><input className={inputClass} value={receive.note} onChange={(event) => setReceive({ ...receive, note: event.target.value })} placeholder="Informasi tambahan bila diperlukan" /></Field>
          {dialogError ? <div className="sm:col-span-2"><Notice>{dialogError}</Notice></div> : null}
          <div className="sm:col-span-2 flex flex-wrap justify-end gap-2 pt-1"><button type="button" className={secondaryButton} onClick={() => setDialog(null)}>Batal</button><button disabled={busy || !selectedMaterial || !receive.unit_code || receiptTotalCost <= 0} className={primaryButton}>{busy ? "Menyimpan…" : "Catat penerimaan"}</button></div>
        </form>
      </Dialog>}

      {pickerOpen && <Dialog title="Pilih bahan" onClose={() => setPickerOpen(false)} width="max-w-xl">
        <div className="space-y-3">
          <div className="relative"><Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400" /><input autoFocus className={`${inputClass} pl-9`} value={materialSearch} onChange={(event) => setMaterialSearch(event.target.value)} placeholder="Cari nama bahan, kode, atau merek…" /></div>
          <Field label="Filter kategori"><select className={inputClass} value={materialCategoryFilter} onChange={(event) => setMaterialCategoryFilter(event.target.value)}><option value="all">Semua kategori</option>{categories.map((category) => <option key={category.id} value={category.id}>{category.name} ({category.material_count})</option>)}</select></Field>
          <div className="max-h-[48dvh] space-y-2 overflow-y-auto overscroll-contain pr-1">
            {visibleMaterials.length === 0 ? <EmptyState>Tidak ada bahan yang cocok. Ubah kata pencarian atau kategori.</EmptyState> : visibleMaterials.map((material) => {
              const selected = String(material.id) === receive.material_id;
              return <button key={material.id} type="button" onClick={() => selectMaterial(material)} className={`flex w-full items-center justify-between gap-3 rounded-xl border p-3 text-left transition ${selected ? "border-amber-500 bg-amber-50/70 dark:bg-amber-950/20" : "border-slate-200 hover:border-amber-300 dark:border-slate-800"}`}>
                <span className="min-w-0"><span className="block truncate text-xs font-bold text-slate-900 dark:text-slate-100">{material.name}</span><span className="mt-1 block truncate text-[10px] text-slate-500">{material.category} · {material.code}</span></span>
                <span className="shrink-0 text-right"><span className="block text-xs font-bold tabular-nums">{formatQuantity(fromBaseStockQuantity(material.available, material.dimension))} {stockDisplayUnit(material.dimension)}</span><span className="text-[10px] text-slate-400">tersedia</span></span>
              </button>;
            })}
          </div>
          <div className="flex justify-end"><button type="button" className={secondaryButton} onClick={() => setPickerOpen(false)}>Tutup</button></div>
        </div>
      </Dialog>}

      {categoryOpen && <Dialog title="Kategori bahan baru" onClose={() => setCategoryOpen(false)} width="max-w-sm">
        <form onSubmit={saveCategory} className="space-y-3"><Field label="Nama kategori"><input required maxLength={80} autoFocus className={inputClass} value={categoryName} onChange={(event) => setCategoryName(event.target.value)} placeholder="Contoh: Bahan penolong" /></Field>{dialogError ? <Notice>{dialogError}</Notice> : null}<div className="flex justify-end gap-2"><button type="button" className={secondaryButton} onClick={() => setCategoryOpen(false)}>Batal</button><button disabled={busy || !categoryName.trim()} className={primaryButton}><Tag className="h-3.5 w-3.5" /> Simpan kategori</button></div></form>
      </Dialog>}
    </div>
  );
}
