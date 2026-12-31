"use client";

import { useCallback, useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";
import { manufacturingApi, formatQuantity, dateTimeLabel } from "@/lib/manufacturing-client";
import { EmptyState, LoadingState, Notice, PageIntro, Panel, secondaryButton, StatusBadge } from "@/components/manufacturing/ui";

type Material = { id: number; code: string; name: string; category: string; base_unit_code: string; on_hand: string; reserved: string; available: string; min_stock: string };
type BulkLot = { id: number; lot_code: string; product_name: string; produced_grams: string; available_grams: string; reserved_grams: string; unit_cost_per_gram?: string; total_cost?: number; status: string; produced_at: string };
type FinishedLot = { id: number; lot_code: string; product_name: string; batch_code: string; total_qty: number; available_qty: number; unit_cost?: number; total_cost?: number; packed_at: string; expires_at: string | null; status: string };
type Tab = "materials" | "bulk" | "finished";

export function ManufacturingStockClient() {
  const [tab, setTab] = useState<Tab>("materials");
  const [materials, setMaterials] = useState<Material[]>([]);
  const [bulkLots, setBulkLots] = useState<BulkLot[]>([]);
  const [finishedLots, setFinishedLots] = useState<FinishedLot[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [errors, setErrors] = useState<string[]>([]);

  const load = useCallback(async (quiet = false) => {
    if (quiet) setRefreshing(true);
    const [materialsResult, bulkResult, finishedResult] = await Promise.allSettled([
      manufacturingApi<Material[]>("manufacturing/materials"),
      manufacturingApi<BulkLot[]>("manufacturing/bulk-lots"),
      manufacturingApi<FinishedLot[]>("pos/finished-goods-lots"),
    ]);
    const failures: string[] = [];
    if (materialsResult.status === "fulfilled") setMaterials(materialsResult.value);
    else failures.push(`Bahan: ${materialsResult.reason instanceof Error ? materialsResult.reason.message : "gagal dimuat"}`);
    if (bulkResult.status === "fulfilled") setBulkLots(bulkResult.value);
    else failures.push(`Produk curah: ${bulkResult.reason instanceof Error ? bulkResult.reason.message : "gagal dimuat"}`);
    if (finishedResult.status === "fulfilled") setFinishedLots(finishedResult.value);
    else failures.push(`Barang jadi: ${finishedResult.reason instanceof Error ? finishedResult.reason.message : "gagal dimuat"}`);
    setErrors(failures); setLoading(false); setRefreshing(false);
  }, []);
  // Fetch data after mount; state updates occur only after the network request resolves.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);

  const tabs: { key: Tab; label: string; count: number }[] = [
    { key: "materials", label: "Bahan baku", count: materials.length },
    { key: "bulk", label: "Produk curah", count: bulkLots.length },
    { key: "finished", label: "Barang jadi", count: finishedLots.length },
  ];
  return (
    <div>
      <PageIntro title="Stok Produksi" action={<button type="button" onClick={() => void load(true)} className={secondaryButton}><RefreshCw className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} /> Perbarui</button>}>
        Persediaan manufaktur per outlet.
      </PageIntro>
      {errors.length > 0 ? <div className="mb-3 space-y-2">{errors.map((error) => <Notice key={error}>{error}</Notice>)}</div> : null}
      <div className="mb-3 flex gap-1 overflow-x-auto rounded-xl border border-slate-200 bg-slate-100 p-1 dark:border-slate-800 dark:bg-slate-900">
        {tabs.map((item) => <button key={item.key} type="button" onClick={() => setTab(item.key)} className={`flex min-h-9 shrink-0 items-center gap-2 rounded-lg px-3 text-xs font-semibold transition ${tab === item.key ? "bg-white text-slate-900 shadow-sm dark:bg-slate-800 dark:text-white" : "text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-100"}`}>
          {item.label}<span className="rounded-full bg-slate-100 px-1.5 py-0.5 text-[10px] dark:bg-slate-700">{item.count}</span>
        </button>)}
      </div>
      {loading ? <LoadingState /> : null}
      {!loading && tab === "materials" ? <Panel title="Saldo bahan baku">
        {materials.length === 0 ? <EmptyState>Belum ada bahan baku tercatat.</EmptyState> : <div className="overflow-x-auto"><table className="w-full min-w-[560px] text-left text-xs"><thead><tr className="border-b border-slate-200 text-[10px] uppercase text-slate-400 dark:border-slate-800"><th className="pb-2">Bahan</th><th className="pb-2">Fisik</th><th className="pb-2">Dipesan</th><th className="pb-2">Tersedia</th><th className="pb-2">Status</th></tr></thead><tbody>{materials.map((row) => { const low = Number(row.available) <= Number(row.min_stock); return <tr key={row.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900"><td className="py-3 pr-3"><p className="font-semibold">{row.name}</p><p className="text-[10px] text-slate-400">{row.code}</p></td><td className="py-3 tabular-nums">{formatQuantity(row.on_hand)} {row.base_unit_code}</td><td className="py-3 tabular-nums">{formatQuantity(row.reserved)} {row.base_unit_code}</td><td className="py-3 font-bold tabular-nums">{formatQuantity(row.available)} {row.base_unit_code}</td><td className="py-3">{low ? <StatusBadge value="LOW" labels={{ LOW: "Menipis" }} /> : <StatusBadge value="AVAILABLE" labels={{ AVAILABLE: "Cukup" }} />}</td></tr>; })}</tbody></table></div>}
      </Panel> : null}
      {!loading && tab === "bulk" ? <Panel title="Lot produk curah">
        {bulkLots.length === 0 ? <EmptyState>Belum ada hasil produksi curah yang dirilis.</EmptyState> : <div className="overflow-x-auto"><table className="w-full min-w-[600px] text-left text-xs"><thead><tr className="border-b border-slate-200 text-[10px] uppercase text-slate-400 dark:border-slate-800"><th className="pb-2">Lot / Produk</th><th className="pb-2">Dihasilkan</th><th className="pb-2">Tersedia</th><th className="pb-2">Dicadangkan</th><th className="pb-2">Status</th><th className="pb-2">Tanggal</th></tr></thead><tbody>{bulkLots.map((row) => <tr key={row.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900"><td className="py-3 pr-3"><p className="font-semibold">{row.product_name}</p><p className="text-[10px] text-slate-400">{row.lot_code}</p></td><td className="py-3 tabular-nums">{formatQuantity(row.produced_grams)} g</td><td className="py-3 font-bold tabular-nums">{formatQuantity(row.available_grams)} g</td><td className="py-3 tabular-nums">{formatQuantity(row.reserved_grams)} g</td><td className="py-3"><StatusBadge value={row.status} labels={{ AVAILABLE: "Tersedia", DEPLETED: "Habis", HOLD: "Karantina" }} /></td><td className="py-3 whitespace-nowrap text-slate-500">{dateTimeLabel(row.produced_at)}</td></tr>)}</tbody></table></div>}
      </Panel> : null}
      {!loading && tab === "finished" ? <Panel title="Lot barang jadi">
        {finishedLots.length === 0 ? <EmptyState>Belum ada barang kemasan yang siap dijual.</EmptyState> : <div className="overflow-x-auto"><table className="w-full min-w-[600px] text-left text-xs"><thead><tr className="border-b border-slate-200 text-[10px] uppercase text-slate-400 dark:border-slate-800"><th className="pb-2">Produk / Lot</th><th className="pb-2">Dibuat</th><th className="pb-2">Tersedia</th><th className="pb-2">Batch</th><th className="pb-2">Kedaluwarsa</th></tr></thead><tbody>{finishedLots.map((row) => <tr key={row.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900"><td className="py-3 pr-3"><p className="font-semibold">{row.product_name}</p><p className="text-[10px] text-slate-400">{row.lot_code}</p></td><td className="py-3 tabular-nums">{row.total_qty} pcs</td><td className="py-3 font-bold tabular-nums">{row.available_qty} pcs</td><td className="py-3">{row.batch_code}</td><td className="py-3 whitespace-nowrap text-slate-500">{row.expires_at ? dateTimeLabel(row.expires_at) : "—"}</td></tr>)}</tbody></table></div>}
      </Panel> : null}
    </div>
  );
}
