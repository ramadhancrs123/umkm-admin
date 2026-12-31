"use client";

import Link from "next/link";
import { useCallback, useEffect, useMemo, useState } from "react";
import { ArrowLeft, CheckCircle2, RefreshCw, Save } from "lucide-react";
import { manufacturingApi, formatQuantity, formatRupiah, dateTimeLabel } from "@/lib/manufacturing-client";
import { Field, Help, inputClass, LoadingState, Notice, Panel, primaryButton, secondaryButton, StatusBadge } from "@/components/manufacturing/ui";

type Run = {
  id: number; run_code: string; status: string; bulk_product: string; profile: string; target_pack_count: number;
  planned_bulk_grams: string; actual_bulk_grams: string; good_pack_count: number; rejected_pack_count: number;
  bulk_cost: number; ingredient_cost: number; packaging_component_cost: number; conversion_cost: number;
  total_cost: number; unit_cost: number; selling_price_snapshot: number; gross_profit_per_pack: number;
  gross_margin_percentage: string; bulk_waste_grams: string; atomic_recorded: boolean; finished_goods_lot_id: number; finished_goods_lot_code: string; finished_goods_total_qty: number; finished_goods_available_qty: number; finished_goods_status: string;
  material_breakdown?: Array<{ material_id: number; name: string; component_type: string; consumed_quantity: string; waste_quantity: string; base_unit_code: string; unit_cost_snapshot: string; total_cost: number }>;
  created_at: string; bulk_lot_id: number; profile_id: number; product_id: number; batch_id: number; batch_code: string;
};
type ProfileItem = { material_id: number; name: string; component_type: string; quantity_per_pack: string; base_unit_code: string; note: string };
type Profile = { id: number; name: string; package_type: string; net_weight_grams: string; bulk_product_quantity_per_pack_grams: string; items: ProfileItem[] };
type BatchMaterial = {
  material_id: number; name: string; planned_qty: string; issued_qty: string; actual_qty: string | null;
  waste_qty: string; returned_qty: string; base_unit_code: string; stage_code: string; actual_cost: number;
  unit_cost_snapshot: string; cost_available: boolean;
};
type Batch = {
  id: number; batch_code: string; status: string; recipe_name: string; recipe_version: number;
  bulk_product_name: string; bulk_good_output_g: string; bulk_rejected_output_g: string;
  material_cost: number; conversion_cost: number; total_cost: number; unit_cost: number;
  bulk_unit_cost_per_gram: string; created_at: string; completed_at: string | null;
};
type BatchDetail = { batch: Batch; materials: BatchMaterial[]; additional_costs?: Array<{ category: string; description: string; amount_cost: number; created_at: string }>; bulk_lot?: { id: number; lot_code: string; available_grams: string; status: string } };
type QcEntry = { id: number; check_code: string; observed: string; result: string; notes: string; checked_at: string; checked_by_name: string };
type QcValue = { result: "" | "PASS" | "FAIL"; observed: string; notes: string };
const QC_CHECKS = [
  { code: "NET_WEIGHT", label: "Berat netto" },
  { code: "SEAL", label: "Segel" },
  { code: "LABEL", label: "Label" },
  { code: "PACKAGE_CONDITION", label: "Kondisi kemasan" },
  { code: "COUNT", label: "Jumlah" },
];
const RUN_STATUS: Record<string, string> = { DRAFT: "Draf", IN_PROGRESS: "Berjalan", COMPLETED_PENDING_QC: "Menunggu QC", QUALITY_HOLD: "Ditahan", RELEASED: "Siap dijual" };
const emptyChecks = (): Record<string, QcValue> => Object.fromEntries(QC_CHECKS.map((item) => [item.code, { result: "", observed: "", notes: "" }]));

export function PackagingRunDetailClient({ runId }: { runId: number }) {
  const [runs, setRuns] = useState<Run[]>([]);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [batchDetail, setBatchDetail] = useState<BatchDetail | null>(null);
  const [qcHistory, setQcHistory] = useState<QcEntry[]>([]);
  const [qc, setQc] = useState<Record<string, QcValue>>(emptyChecks);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  const load = useCallback(async () => {
    if (!runId) { setError("Nomor pekerjaan pengemasan tidak valid."); setLoading(false); return; }
    setError("");
    try {
      const [runRows, profileRows] = await Promise.all([
        manufacturingApi<Run[]>("manufacturing/packaging-runs"),
        manufacturingApi<Profile[]>("manufacturing/packaging-profiles"),
      ]);
      const selected = runRows.find((row) => row.id === runId);
      if (!selected) throw new Error("Hasil pengemasan tidak ditemukan.");
      const [batch, checks] = await Promise.all([
        manufacturingApi<BatchDetail>("manufacturing/batches/" + selected.batch_id),
        manufacturingApi<QcEntry[]>("manufacturing/packaging-runs/" + runId + "/checks"),
      ]);
      setRuns(runRows);
      setProfiles(profileRows);
      setBatchDetail(batch);
      setQcHistory(checks);
      const latest: Record<string, QcEntry> = {};
      for (const entry of checks) if (!latest[entry.check_code]) latest[entry.check_code] = entry;
      setQc(Object.fromEntries(QC_CHECKS.map((item) => {
        const entry = latest[item.code];
        return [item.code, entry
          ? { result: entry.result === "PASS" ? "PASS" : "FAIL", observed: entry.observed ?? "", notes: entry.notes ?? "" }
          : { result: "", observed: "", notes: "" }];
      })));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Detail hasil pengemasan gagal dimuat.");
    } finally {
      setLoading(false);
    }
  }, [runId]);
  // Fetch detail after page mounts.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);

  const run = useMemo(() => runs.find((row) => row.id === runId) ?? null, [runs, runId]);
  const profile = useMemo(() => run ? profiles.find((row) => row.id === run.profile_id) : undefined, [profiles, run]);
  const allSelected = QC_CHECKS.every((item) => qc[item.code]?.result === "PASS" || qc[item.code]?.result === "FAIL");
  const missingFinding = QC_CHECKS.some((item) => qc[item.code]?.result === "FAIL" && !qc[item.code]?.observed.trim());
  const netWeight = Number(profile?.net_weight_grams || 0);
  const totalNetGrams = netWeight * Number(run?.good_pack_count || 0);
  const totalOutputPerGram = netWeight > 0 && run ? run.unit_cost / netWeight : 0;
  const totalValue = run ? run.selling_price_snapshot * run.good_pack_count : 0;
  const grossTotal = run ? run.gross_profit_per_pack * run.good_pack_count : 0;
  const runMaterialMap = new Map((run?.material_breakdown ?? []).map((item) => [item.material_id, item]));
  const processedPackCount = Math.max(1, (run?.good_pack_count ?? 0) + (run?.rejected_pack_count ?? 0));
  const isHeldAtomic = !!run?.atomic_recorded && run.status === "QUALITY_HOLD";

  const saveRecheck = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!run || !allSelected || missingFinding) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const result = await manufacturingApi<{ status: string }>("manufacturing/packaging-runs/" + run.id + "/checks/bulk", "POST", {
        checks: QC_CHECKS.map((item) => ({ check_code: item.code, ...qc[item.code] })),
      });
      setNotice(result.status === "RELEASED" ? "Pemeriksaan lulus. Produk masuk stok penjualan." : "Pemeriksaan tersimpan. Produk masih ditahan.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Pemeriksaan ulang gagal disimpan.");
    } finally { setBusy(false); }
  };

  if (loading) return <LoadingState />;
  if (!run) return <div className="space-y-3"><Notice>{error || "Hasil pengemasan tidak ditemukan."}</Notice><Link href="/owner/packaging" className={secondaryButton}><ArrowLeft className="h-3.5 w-3.5" /> Kembali ke pengemasan</Link></div>;

  return (
    <div className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Link href="/owner/packaging" className={secondaryButton}><ArrowLeft className="h-3.5 w-3.5" /> Pengemasan</Link>
        <button type="button" className={secondaryButton} onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" /> Perbarui</button>
      </div>
      <Panel title="Ringkasan hasil" action={<StatusBadge value={run.status} labels={RUN_STATUS} />}>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0"><h3 className="text-base font-bold">{run.profile}</h3><p className="mt-1 text-[10px] text-slate-500">{run.run_code} · Batch {run.batch_code} · {dateTimeLabel(run.created_at)}</p></div>
          <span className="rounded-lg bg-slate-50 px-2 py-1 text-[10px] text-slate-500 dark:bg-slate-900">{profile?.package_type ?? "Produk kemasan"}</span>
        </div>
        <div className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
          <div className="rounded-xl bg-slate-50 p-2.5 dark:bg-slate-900"><p className="text-[9px] text-slate-500">Kemasan layak</p><p className="text-lg font-bold">{formatQuantity(run.good_pack_count)} <small className="text-[10px] font-medium">pcs</small></p></div>
          <div className="rounded-xl bg-slate-50 p-2.5 dark:bg-slate-900"><p className="text-[9px] text-slate-500">Total netto</p><p className="text-lg font-bold">{formatQuantity(totalNetGrams)} <small className="text-[10px] font-medium">g</small></p></div>
          <div className="rounded-xl bg-slate-50 p-2.5 dark:bg-slate-900"><p className="text-[9px] text-slate-500">HPP / kemasan</p><p className="text-lg font-bold">{formatRupiah(run.unit_cost)}</p></div>
          <div className="rounded-xl bg-slate-50 p-2.5 dark:bg-slate-900"><p className="text-[9px] text-slate-500">Harga jual / kemasan</p><p className="text-lg font-bold">{formatRupiah(run.selling_price_snapshot)}</p></div>
        </div>
        {run.status === "RELEASED" ? <div className="mt-3 rounded-xl border border-emerald-200 bg-emerald-50 p-3 text-xs text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-200"><div className="flex items-center gap-2 font-semibold"><CheckCircle2 className="h-4 w-4" /> {run.good_pack_count} kemasan siap dijual dan telah masuk stok POS.</div><div className="mt-2 grid grid-cols-2 gap-2 text-[10px]"><div><p className="text-emerald-700/70 dark:text-emerald-300/70">Lot barang jadi</p><strong>{run.finished_goods_lot_code || "Tercatat"}</strong></div><div><p className="text-emerald-700/70 dark:text-emerald-300/70">Stok tersedia</p><strong>{formatQuantity(run.finished_goods_available_qty)} pcs</strong></div></div></div> : null}
      </Panel>

      {error ? <Notice>{error}</Notice> : null}
      {notice ? <Notice kind="success">{notice}</Notice> : null}

      <Panel title="Komposisi per kemasan dan pemakaian aktual" action={<Help>Konfigurasi berisi takaran standar per kemasan. Pemakaian aktual adalah hasil transaksi bahan pada pekerjaan ini, termasuk koreksi dan bahan terbuang.</Help>}>
        <div className="grid grid-cols-[minmax(0,1fr)_76px_76px_90px] gap-2 border-b border-slate-100 pb-2 text-[9px] font-bold uppercase tracking-wide text-slate-400 dark:border-slate-800">
          <span>Komponen</span><span className="text-right">Standar / pack</span><span className="text-right">Aktual / pack</span><span className="text-right">Biaya total</span>
        </div>
        <div className="divide-y divide-slate-100 dark:divide-slate-800">
          <div className="grid grid-cols-[minmax(0,1fr)_76px_76px_90px] gap-2 py-2 text-[10px]">
            <span><strong>Keripik curah</strong><small className="mt-0.5 block text-slate-400">Dari {run.bulk_product}</small></span>
            <span className="text-right">{formatQuantity(profile?.bulk_product_quantity_per_pack_grams)} g</span>
            <span className="text-right">{formatQuantity(Number(run.actual_bulk_grams) / processedPackCount)} g</span>
            <strong className="text-right">{formatRupiah(run.bulk_cost)}</strong>
          </div>
          {(profile?.items ?? []).map((item) => {
            const actual = runMaterialMap.get(item.material_id);
            const standard = Number(item.quantity_per_pack);
            return (
              <div key={item.material_id} className="grid grid-cols-[minmax(0,1fr)_76px_76px_90px] gap-2 py-2 text-[10px]">
                <span><strong>{item.name}</strong><small className="mt-0.5 block text-slate-400">{item.component_type === "PRODUCT_INGREDIENT" ? "Bumbu / bahan isi" : "Komponen kemasan"}</small></span>
                <span className="text-right">{formatQuantity(standard)} {item.base_unit_code}</span>
                <span className="text-right">{actual ? formatQuantity((Number(actual.consumed_quantity) + Number(actual.waste_quantity)) / processedPackCount) : "—"} {item.base_unit_code}</span>
                <strong className="text-right">{formatRupiah(actual?.total_cost ?? 0)}</strong>
              </div>
            );
          })}
        </div>
        <div className="mt-3 grid grid-cols-2 gap-2 rounded-xl bg-slate-50 p-3 text-[10px] dark:bg-slate-900">
          <div><p className="text-slate-500">Curah standar total</p><strong>{formatQuantity(run.planned_bulk_grams)} g</strong></div>
          <div><p className="text-slate-500">Curah aktual total</p><strong>{formatQuantity(run.actual_bulk_grams)} g</strong></div>
          <div><p className="text-slate-500">Tambahan / susut curah</p><strong>{formatQuantity(run.bulk_waste_grams)} g</strong></div>
          <div><p className="text-slate-500">Curah tersisa di batch</p><strong>{formatQuantity(batchDetail?.bulk_lot?.available_grams)} g</strong></div>
        </div>
      </Panel>

      <Panel title="Asal bahan produksi">
        {batchDetail ? (
          <>
            <div className="mb-3 rounded-xl bg-slate-50 p-3 text-[10px] dark:bg-slate-900">
              <div className="flex flex-wrap items-center justify-between gap-2"><strong>{batchDetail.batch.batch_code}</strong><span className="text-slate-400">{batchDetail.batch.recipe_name} · v{batchDetail.batch.recipe_version}</span></div>
              <div className="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4">
                <div><p className="text-slate-500">Curah layak</p><strong>{formatQuantity(batchDetail.batch.bulk_good_output_g)} g</strong></div>
                <div><p className="text-slate-500">Total biaya batch</p><strong>{formatRupiah(batchDetail.batch.total_cost)}</strong></div>
                <div><p className="text-slate-500">HPP curah / gram</p><strong>{formatRupiah(batchDetail.batch.bulk_unit_cost_per_gram)}</strong></div>
                <div><p className="text-slate-500">HPP total curah</p><strong>{formatRupiah(batchDetail.batch.unit_cost)}</strong></div>
              </div>
            </div>
            <details>
              <summary className="cursor-pointer text-xs font-semibold">Lihat seluruh bahan dan biaya batch</summary>
              <div className="mt-2 overflow-x-auto">
                <table className="w-full min-w-[520px] text-left text-[10px]">
                  <thead><tr className="border-b border-slate-100 text-slate-400 dark:border-slate-800"><th className="py-2">Bahan</th><th className="text-right">Aktual</th><th className="text-right">Susut</th><th className="text-right">Biaya</th></tr></thead>
                  <tbody>{batchDetail.materials.map((material) => (
                    <tr key={material.material_id} className="border-b border-slate-50 dark:border-slate-900">
                      <td className="py-2"><strong>{material.name}</strong><small className="block text-slate-400">{material.stage_code}</small></td>
                      <td className="text-right">{formatQuantity(material.actual_qty ?? material.issued_qty)} {material.base_unit_code}</td>
                      <td className="text-right">{formatQuantity(material.waste_qty)} {material.base_unit_code}</td>
                      <td className="text-right">{formatRupiah(material.actual_cost)}</td>
                    </tr>
                  ))}</tbody>
                </table>
              </div>
              {batchDetail.additional_costs?.length ? <div className="mt-3 space-y-1 border-t border-slate-100 pt-2 dark:border-slate-800">{batchDetail.additional_costs.map((cost, index) => <div key={index} className="flex justify-between gap-2 text-[10px]"><span>{cost.description}</span><strong>{formatRupiah(cost.amount_cost)}</strong></div>)}</div> : null}
            </details>
          </>
        ) : <LoadingState />}
      </Panel>

      <Panel title="HPP dan ringkasan keuangan" action={<Help>HPP pengemasan mencakup alokasi curah, bumbu, komponen fisik, dan biaya proses. Laba kotor adalah potensi sebelum biaya penjualan, biaya operasional, pajak, dan diskon.</Help>}>
        <div className="space-y-2 text-xs">
          {[
            ["Keripik curah", run.bulk_cost],
            ["Bumbu / bahan isi", run.ingredient_cost],
            ["Pouch, label, segel", run.packaging_component_cost],
            ["Tenaga kerja dan biaya proses", run.conversion_cost],
          ].map(([label, cost]) => <div key={String(label)} className="flex items-center justify-between gap-3"><span className="text-slate-500">{String(label)}</span><strong>{formatRupiah(Number(cost))}</strong></div>)}
        </div>
        <div className="mt-3 grid grid-cols-2 gap-2 border-t border-slate-100 pt-3 dark:border-slate-800 sm:grid-cols-4">
          <div><p className="text-[9px] text-slate-500">Total HPP pekerjaan</p><p className="text-sm font-bold">{formatRupiah(run.total_cost)}</p></div>
          <div><p className="text-[9px] text-slate-500">HPP / pack</p><p className="text-sm font-bold">{formatRupiah(run.unit_cost)}</p></div>
          <div><p className="text-[9px] text-slate-500">HPP / gram netto</p><p className="text-sm font-bold">{formatRupiah(totalOutputPerGram)}</p></div>
          <div><p className="text-[9px] text-slate-500">Margin kotor</p><p className="text-sm font-bold">{formatQuantity(run.gross_margin_percentage)}%</p></div>
        </div>
        <div className="mt-3 rounded-xl bg-slate-50 p-3 dark:bg-slate-900">
          <div className="grid grid-cols-2 gap-3">
            <div><p className="text-[9px] text-slate-500">Potensi nilai penjualan</p><p className="text-sm font-bold">{formatRupiah(totalValue)}</p></div>
            <div><p className="text-[9px] text-slate-500">Potensi laba kotor</p><p className={grossTotal >= 0 ? "text-sm font-bold text-emerald-700 dark:text-emerald-300" : "text-sm font-bold text-red-600"}>{formatRupiah(grossTotal)}</p></div>
          </div>
        </div>
      </Panel>

      <Panel title="Pemeriksaan mutu" action={<span className="text-[10px] text-slate-400">{qcHistory.length} catatan</span>}>
        <div className="space-y-2">
          {QC_CHECKS.map((item) => {
            const entries = qcHistory.filter((entry) => entry.check_code === item.code);
            const latest = entries[0];
            return (
              <div key={item.code} className="flex items-start justify-between gap-3 rounded-xl border border-slate-100 p-2.5 dark:border-slate-800">
                <div className="min-w-0"><p className="text-xs font-semibold">{item.label}</p>{latest ? <p className="mt-1 text-[10px] text-slate-500">{latest.observed || "Tanpa temuan"}{latest.notes ? " · " + latest.notes : ""}</p> : <p className="mt-1 text-[10px] text-slate-400">Belum dicatat</p>}</div>
                <StatusBadge value={latest?.result ?? "PENDING"} labels={{ PENDING: "Belum", PASS: "Lulus", FAIL: "Tidak lulus", WARN: "Peringatan" }} />
              </div>
            );
          })}
        </div>
      </Panel>

      {isHeldAtomic ? (
        <Panel title="Pemeriksaan ulang" action={<Help>Setelah semua pemeriksaan lulus, sistem otomatis merilis lot barang jadi dan menambahkan stok ke POS. Jika masih ada yang tidak lulus, produk tetap ditahan.</Help>}>
          <form onSubmit={saveRecheck} className="space-y-2">
            {QC_CHECKS.map((item) => {
              const value = qc[item.code];
              const failed = value.result === "FAIL";
              return (
                <div key={item.code} className="rounded-xl border border-slate-200 p-2 dark:border-slate-800">
                  <div className="flex flex-wrap items-center justify-between gap-2"><p className="text-xs font-semibold">{item.label}</p><div className="flex gap-1">
                    <label className="flex items-center gap-1 text-[10px]"><input type="checkbox" checked={value.result === "PASS"} onChange={(event) => setQc((current) => ({ ...current, [item.code]: { ...current[item.code], result: event.target.checked ? "PASS" : "", observed: "", notes: "" } }))} /> Lulus</label>
                    <label className="flex items-center gap-1 text-[10px]"><input type="checkbox" checked={failed} onChange={(event) => setQc((current) => ({ ...current, [item.code]: { ...current[item.code], result: event.target.checked ? "FAIL" : "", observed: "", notes: "" } }))} /> Tidak lulus</label>
                  </div></div>
                  {failed ? <div className="mt-2 grid gap-2 sm:grid-cols-2"><Field label="Temuan (wajib)"><input required className={inputClass} value={value.observed} onChange={(event) => setQc((current) => ({ ...current, [item.code]: { ...current[item.code], observed: event.target.value } }))} /></Field><Field label="Catatan (opsional)"><input className={inputClass} value={value.notes} onChange={(event) => setQc((current) => ({ ...current, [item.code]: { ...current[item.code], notes: event.target.value } }))} /></Field></div> : null}
                </div>
              );
            })}
            <div className="flex justify-end"><button disabled={busy || !allSelected || missingFinding} className={primaryButton}><Save className="h-3.5 w-3.5" /> {busy ? "Menyimpan…" : "Simpan pemeriksaan"}</button></div>
          </form>
        </Panel>
      ) : null}
    </div>
  );
}
