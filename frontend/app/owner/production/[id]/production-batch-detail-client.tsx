"use client";
import Link from "next/link";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  ArrowLeft, Check, CheckCircle2, ClipboardCheck,
  LoaderCircle, Play, RefreshCw, Timer, ListChecks, Boxes,
} from "lucide-react";
import {
  manufacturingApi, formatRupiah, dateTimeLabel,
} from "@/lib/manufacturing-client";
import { productionBatchLabel } from "@/lib/production-batch-label";
import { deriveProductionYieldSummary } from "@/lib/production-yield-summary";
import {
  formatOperationalQuantity, fromBaseOperationalQuantity, operationalUnitCode, toBaseOperationalQuantity,
} from "@/lib/manufacturing-units";
import {
  Field, Help, inputClass, LoadingState, Notice, Panel,
  primaryButton, secondaryButton, StatusBadge,
} from "@/components/manufacturing/ui";

type Batch = {
  id: number;
  batch_code: string;
  status: string;
  recipe_id: number;
  recipe_name: string;
  recipe_version: number;
  bulk_product_name: string;
  basis_material_id: number;
  basis_material_name: string;
  basis_weight_basis: string;
  planned_basis_quantity: string;
  planned_basis_unit_code: string;
  planned_basis_quantity_base: string;
  actual_basis_quantity_base: string | null;
  bulk_good_output_g: string;
  bulk_rejected_output_g: string;
  bulk_crumb_output_g: string;
  material_cost?: number;
  conversion_cost?: number;
  total_cost?: number;
  unit_cost?: number;
  bulk_unit_cost_per_gram?: string;
  notes: string;
  created_at: string;
  started_at: string | null;
  completed_at: string | null;
};
type BatchMaterial = {
  material_id: number;
  name: string;
  planned_qty: string;
  issued_qty: string;
  actual_qty: string | null;
  waste_qty: string;
  returned_qty: string;
  base_unit_code: string;
  stage_code: string;
  actual_cost?: number;
  unit_cost_snapshot?: string;
  cost_available?: boolean;
};
type CalculationMaterial = {
  material_id: number;
  name: string;
  required_quantity: string;
  on_hand: string;
  reserved: string;
  available: string;
  shortage: string;
  average_unit_cost?: string;
  estimated_cost?: number;
  price_missing?: boolean;
  base_unit_code: string;
  stage_code: string;
};
type RecipeCalculation = {
  recipe_name: string;
  recipe_version: number;
  target_quantity: string;
  target_unit_code: string;
  materials: CalculationMaterial[];
  estimated_material_cost?: number;
  costs_complete?: boolean;
  cost_reference_at?: string;
  stock_sufficient: boolean;
};
type AdditionalCost = {
  category: string;
  description: string;
  amount_cost?: number;
  created_at: string;
};
type BatchBulkLot = {
  id: number;
  lot_code: string;
  available_grams: string;
  status: string;
};
type YieldEstimate = {
  basis_quantity_grams: string;
  estimated_output_grams: string;
  expected_cooked_soybean_min_grams: string | null;
  expected_cooked_soybean_max_grams: string | null;
  estimated_pre_fermentation_mix_min_grams: string | null;
  estimated_pre_fermentation_mix_max_grams: string | null;
};

type BatchDetail = {
  batch: Batch;
  materials: BatchMaterial[];
  calculation: RecipeCalculation | null;
  additional_costs: AdditionalCost[];
  issued_material_cost_estimate?: number;
  bulk_lot: BatchBulkLot | null;
  yield_estimate?: YieldEstimate | null;
};
type ProcessStep = {
  step_code: string;
  step_name: string;
  sequence_no: number;
  status: "PENDING" | "IN_PROGRESS" | "COMPLETED";
  started_at: string | null;
  completed_at: string | null;
  note: string;
};
type QcEntry = {
  id: number;
  check_code: string;
  observed: string;
  result: "PASS" | "WARN" | "FAIL";
  notes: string;
  checked_at: string;
  checked_by_name: string;
};
type ActualRow = { material_id: number; consumed_quantity: string; waste_quantity: string };
type QcForm = { observed: string; result: "" | "PASS" | "FAIL"; notes: string };

const STATUS: Record<string, string> = {
  DRAFT: "Draf",
  IN_PROGRESS: "Berjalan",
  COMPLETED_PENDING_QC: "Menunggu QC",
  QUALITY_HOLD: "Tahan mutu",
  RELEASED: "Dirilis",
  AVAILABLE_FOR_PACKAGING: "Stok curah tersedia",
  PARTIALLY_PACKAGED: "Sebagian dikemas",
  PACKAGED: "Selesai dikemas",
  REJECTED: "Ditolak",
  CANCELLED: "Dibatalkan",
};
const CHECKS = [
  { code: "OIL_DRAINING", label: "Kadar minyak & penirisan" },
  { code: "TEXTURE_MOISTURE", label: "Tekstur & kadar air" },
  { code: "COLOR_DONENESS", label: "Warna & tingkat kematangan" },
  { code: "AROMA_TASTE", label: "Aroma dan rasa" },
  { code: "PHYSICAL_INTEGRITY", label: "Keutuhan fisik & kebersihan" },
  { code: "PREPACK_TEMP", label: "Suhu produk sebelum dikemas" },
];

const COST_LABELS: Record<string, string> = {
  LABOUR: "Tenaga kerja", ENERGY: "Energi", FRYING_OIL: "Minyak goreng",
  PACKAGING: "Kemasan (riwayat)", OTHER: "Lainnya",
};
const COST_FORM_OPTIONS = Object.entries(COST_LABELS).filter(([code]) => code !== "PACKAGING");
const LIFECYCLE = [
  { status: "DRAFT", label: "Rencana dibuat" },
  { status: "IN_PROGRESS", label: "Produksi berjalan" },
  { status: "COMPLETED_PENDING_QC", label: "Menunggu pemeriksaan mutu" },
  { status: "AVAILABLE_FOR_PACKAGING", label: "Tersedia sebagai produk curah" },
  { status: "PARTIALLY_PACKAGED", label: "Sebagian produk curah dikemas" },
  { status: "PACKAGED", label: "Seluruh produk curah dikemas" },
];
const INITIAL_QC: Record<string, QcForm> = Object.fromEntries(
  CHECKS.map((item) => [item.code, { observed: "", result: "", notes: "" }]),
);


function elapsedLabel(startedAt: string | null, now: number): string {
  if (!startedAt) return "Belum dimulai";
  const seconds = Math.max(0, Math.floor((now - new Date(startedAt).getTime()) / 1000));
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return days + " hari " + hours + " jam";
  if (hours > 0) return hours + " jam " + minutes + " menit";
  if (minutes > 0) return minutes + " menit berjalan";
  return seconds + " detik berjalan";
}

function durationLabel(startedAt: string | null, completedAt: string | null): string {
  if (!startedAt) return "Belum dimulai";
  if (!completedAt) return "Sedang berlangsung";
  const minutes = Math.max(0, Math.round(
    (new Date(completedAt).getTime() - new Date(startedAt).getTime()) / 60000
  ));
  if (minutes < 60) return minutes + " menit";
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  if (days > 0) return days + " hari " + hours + " jam";
  return Math.floor(minutes / 60) + " jam " + (minutes % 60) + " menit";
}

function lifecycleIndex(status: string): number {
  if (status === "DRAFT") return 0;
  if (status === "IN_PROGRESS") return 1;
  if (status === "COMPLETED_PENDING_QC" || status === "READY_FOR_QC" || status === "QUALITY_HOLD") return 2;
  if (status === "AVAILABLE_FOR_PACKAGING" || status === "RELEASED") return 3;
  if (status === "PARTIALLY_PACKAGED") return 4;
  if (status === "PACKAGED") return 5;
  return -1;
}

export function ProductionBatchDetailClient({ batchId }: { batchId: string }) {
  const [detail, setDetail] = useState<BatchDetail | null>(null);
  const [steps, setSteps] = useState<ProcessStep[]>([]);
  const [checks, setChecks] = useState<QcEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [activeTab, setActiveTab] = useState<"proses" | "kebutuhan">("proses");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [now, setNow] = useState(0);
  const [stepNote, setStepNote] = useState("");
  const [costForm, setCostForm] = useState({ category: "LABOUR", description: "", amount: "" });
  const [goodGrams, setGoodGrams] = useState("");
  const [rejectedGrams, setRejectedGrams] = useState("0");
  const [crumbGrams, setCrumbGrams] = useState("0");
  const [actuals, setActuals] = useState<ActualRow[]>([]);
  const [qcForms, setQcForms] = useState(INITIAL_QC);

  const load = useCallback(async () => {
    setError("");
    try {
      const [batchResult, processRows, qcRows] = await Promise.all([
        manufacturingApi<BatchDetail>("manufacturing/batches/" + batchId),
        manufacturingApi<ProcessStep[]>("manufacturing/batches/" + batchId + "/process-steps"),
        manufacturingApi<QcEntry[]>("manufacturing/batches/" + batchId + "/checks"),
      ]);
      setDetail(batchResult);
      setSteps(processRows);
      setChecks(qcRows);
      const latestQc: Record<string, QcEntry> = {};
      for (const entry of qcRows) if (!latestQc[entry.check_code]) latestQc[entry.check_code] = entry;
      setQcForms(Object.fromEntries(CHECKS.map((item) => {
        const entry = latestQc[item.code];
        return [item.code, entry
          ? { result: entry.result === "PASS" ? "PASS" : "FAIL", observed: entry.observed ?? "", notes: entry.notes ?? "" }
          : { result: "", observed: "", notes: "" }];
      })));
      setGoodGrams(batchResult.batch.bulk_good_output_g && batchResult.batch.bulk_good_output_g !== "0"
        ? batchResult.batch.bulk_good_output_g : "");
      setRejectedGrams(batchResult.batch.bulk_rejected_output_g || "0");
      setCrumbGrams(batchResult.batch.bulk_crumb_output_g || "0");
      setActuals(batchResult.materials.map((row) => ({
        material_id: row.material_id,
        consumed_quantity: row.actual_qty ?? row.issued_qty ?? row.planned_qty,
        waste_quantity: row.waste_qty || "0",
      })));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Detail batch gagal dimuat.");
    } finally {
      setLoading(false);
    }
  }, [batchId]);

  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);

  const batch = detail?.batch;
  const calculation = detail?.calculation;
  const yieldSummary = useMemo(
    () => deriveProductionYieldSummary(goodGrams, detail?.yield_estimate),
    [goodGrams, detail?.yield_estimate],
  );
  const shortages = calculation?.materials.filter((item) => Number(item.shortage) > 0) ?? [];
  const currentStep = steps.find((step) => step.status === "IN_PROGRESS");
  const stepsDone = steps.filter((step) => step.status === "COMPLETED").length;
  const allStepsDone = steps.length === 11 && steps.every((step) => step.status === "COMPLETED");
  const bulkLotReady = (batch?.status === "AVAILABLE_FOR_PACKAGING" || batch?.status === "PARTIALLY_PACKAGED") && detail?.bulk_lot?.status === "AVAILABLE" && Number(detail.bulk_lot.available_grams) > 0;
  const qcByCode = useMemo(() => {
    const latest: Record<string, QcEntry> = {};
    for (const entry of checks) if (!latest[entry.check_code]) latest[entry.check_code] = entry;
    return latest;
  }, [checks]);
  const allQcPass = CHECKS.every((item) => qcByCode[item.code]?.result === "PASS");
  const qcDraftPassCount = CHECKS.filter((item) => qcForms[item.code]?.result === "PASS").length;
  const qcDraftReady = CHECKS.every((item) => {
    const value = qcForms[item.code];
    return Boolean(value?.result) && (value.result === "PASS" || value.observed.trim().length > 0);
  });
  const qcDraftDirty = CHECKS.some((item) => {
    const draft = qcForms[item.code];
    const saved = qcByCode[item.code];
    return draft.result !== (saved?.result ?? "") ||
      draft.observed !== (saved?.observed ?? "") ||
      draft.notes !== (saved?.notes ?? "");
  });
  const canReleaseQc = allQcPass && !qcDraftDirty;
  const activeLifecycle = batch ? lifecycleIndex(batch.status) : -1;

  const startBatch = async () => {
    if (!batch) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await manufacturingApi("manufacturing/batches/" + batch.id + "/start", "PUT", {});
      setNotice("Bahan telah masuk ke area proses. Operator dapat menekan Mulai pada tahap Sortir dan penimbangan saat pekerjaan benar-benar dimulai.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Batch gagal dimulai.");
      await load();
    } finally { setBusy(false); }
  };

  const startStep = async (step: ProcessStep) => {
    if (!batch || busy) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await manufacturingApi(
        "manufacturing/batches/" + batch.id + "/process-steps/" + step.step_code + "/start",
        "POST",
        {},
      );
      setStepNote("");
      setNotice("Tahap " + step.step_name + " mulai dicatat oleh operator.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Tahap proses gagal dimulai.");
      await load();
    } finally { setBusy(false); }
  };

  const finishStep = async (step: ProcessStep) => {
    if (!batch || busy) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await manufacturingApi(
        "manufacturing/batches/" + batch.id + "/process-steps/" + step.step_code + "/complete",
        "POST",
        { note: stepNote.trim() },
      );
      setStepNote("");
      setNotice("Tahap " + step.step_name + " berhasil dicatat selesai. Mulai tahap berikutnya secara manual saat pekerjaan siap.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Tahap proses gagal diperbarui.");
      await load();
    } finally { setBusy(false); }
  };

  const updateActual = (id: number, patch: Partial<ActualRow>) => {
    setActuals((rows) => rows.map((row) => row.material_id === id ? { ...row, ...patch } : row));
  };

  const completeBatch = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!batch || !allStepsDone) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const materialOverrides = actuals.filter((row) => {
        const issued = detail.materials.find((item) => item.material_id === row.material_id)?.issued_qty;
        return issued !== undefined && (
          Math.abs(Number(row.consumed_quantity) - Number(issued)) > 0.000001 ||
          Math.abs(Number(row.waste_quantity)) > 0.000001
        );
      }).map((row) => ({
        material_id: row.material_id,
        consumed_quantity: row.consumed_quantity,
        waste_quantity: row.waste_quantity,
      }));
      await manufacturingApi("manufacturing/batches/" + batch.id + "/complete", "PUT", {
        good_output_grams: goodGrams,
        rejected_output_grams: Number(rejectedGrams) > 0 ? rejectedGrams : "",
        crumb_output_grams: Number(crumbGrams) > 0 ? crumbGrams : "",
        materials: materialOverrides,
        notes: "",
      });
      setNotice("Hasil produksi tersimpan. Lanjutkan pemeriksaan mutu.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Hasil produksi gagal disimpan.");
    } finally { setBusy(false); }
  };


  const addCost = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!batch) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await manufacturingApi("manufacturing/batches/" + batch.id + "/costs", "POST", {
        category: costForm.category,
        description: costForm.description,
        amount: Number(costForm.amount),
      });
      setCostForm({ category: "LABOUR", description: "", amount: "" });
      setNotice("Biaya tambahan produksi berhasil dicatat.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Biaya gagal dicatat.");
    } finally { setBusy(false); }
  };

  const updateQcForm = (checkCode: string, patch: Partial<QcForm>) => {
    setQcForms((current) => ({
      ...current,
      [checkCode]: { ...current[checkCode], ...patch },
    }));
  };

  const saveChecks = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!batch || busy) return;
    const missingStatus = CHECKS.find((item) => !qcForms[item.code]?.result);
    if (missingStatus) {
      setError(`Pilih status untuk pemeriksaan ${missingStatus.label.toLowerCase()}.`);
      return;
    }
    const missingFinding = CHECKS.find((item) => {
      const value = qcForms[item.code];
      return value.result !== "PASS" && !value.observed.trim();
    });
    if (missingFinding) {
      setError(`Temuan wajib diisi untuk pemeriksaan ${missingFinding.label.toLowerCase()} yang belum lulus.`);
      return;
    }

    setBusy(true); setError(""); setNotice("");
    try {
      const payload = CHECKS.map((item) => ({
        check_code: item.code,
        result: qcForms[item.code].result,
        observed: qcForms[item.code].observed.trim(),
        notes: qcForms[item.code].notes.trim(),
      }));
      const result = await manufacturingApi<{ saved_count: number; passed_count: number }>(
        "manufacturing/batches/" + batch.id + "/checks/bulk",
        "POST",
        { checks: payload },
      );
      setNotice(`${result.saved_count} pemeriksaan mutu tersimpan sekaligus · ${result.passed_count} lulus.`);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Pemeriksaan mutu gagal disimpan.");
    } finally { setBusy(false); }
  };

  const releaseBatch = async () => {
    if (!batch || !canReleaseQc) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await manufacturingApi("manufacturing/batches/" + batch.id + "/release", "PUT", {});
      setNotice("Batch lolos seluruh pemeriksaan dan masuk ke stok produk curah.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Batch belum dapat dirilis.");
    } finally { setBusy(false); }
  };

  if (loading) return <LoadingState />;
  if (!detail || !batch) return <div className="space-y-3">
    <Link href="/owner/production" className={secondaryButton}><ArrowLeft className="h-4 w-4"/> Kembali ke produksi</Link>
    <Notice>{error || "Batch tidak ditemukan atau tidak dapat dibuka."}</Notice>
  </div>;

  const preflightReady = Boolean(calculation && Array.isArray(calculation.materials));
  const canStart = batch.status === "DRAFT" && preflightReady && calculation?.stock_sufficient === true &&
    calculation?.costs_complete === true && shortages.length === 0;

  return (
    <div className="mx-auto min-w-0 max-w-6xl space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Link href="/owner/production" className={secondaryButton}>
          <ArrowLeft className="h-3.5 w-3.5"/> Daftar produksi
        </Link>
        <button type="button" className={secondaryButton} onClick={() => void load()}>
          <RefreshCw className="h-3.5 w-3.5"/> Muat ulang
        </button>
      </div>

      <section className="overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-950">
        <div className="bg-gradient-to-br from-slate-950 via-slate-900 to-amber-950 px-4 py-5 text-white sm:px-6 sm:py-7">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <p className="text-[10px] font-bold uppercase tracking-[0.22em] text-amber-300">Detail batch produksi</p>
              <h1 className="mt-2 break-all text-2xl font-bold tracking-tight sm:text-3xl">{productionBatchLabel(batch.batch_code,batch.id,batch.created_at)}</h1>
              <p className="mt-2 text-sm text-slate-200">{batch.bulk_product_name}</p>
              <p className="mt-1 text-xs text-slate-400">{batch.recipe_name} · Versi {batch.recipe_version}</p>
            </div>
            <StatusBadge value={batch.status} labels={STATUS}/>
          </div>
          <div className="mt-5 grid grid-cols-2 gap-2 sm:grid-cols-4">
            {[
              ["Bahan acuan", batch.basis_material_name || "—"],
              ["Basis resep", formatOperationalQuantity(batch.planned_basis_quantity,batch.planned_basis_unit_code) + " " + operationalUnitCode(batch.planned_basis_unit_code) + (batch.basis_weight_basis === "DRY_SOYBEAN_INPUT" ? " kedelai kering bersih setelah sortasi" : "")],
              ["Dibuat", dateTimeLabel(batch.created_at)],
              ["Tahap selesai", steps.length ? stepsDone + " / " + steps.length : "Belum dimulai"],
            ].map(([label,value])=>(
              <div key={label} className="rounded-xl border border-white/10 bg-white/5 p-3">
                <p className="text-[10px] text-slate-400">{label}</p>
                <p className="mt-1 break-words text-xs font-semibold">{value}</p>
              </div>
            ))}
          </div>
        </div>
      </section>

      {batch.status==="DRAFT"?(
        <section className="flex min-w-0 flex-col gap-2 rounded-xl border border-slate-200 bg-white px-3 py-2.5 shadow-sm dark:border-slate-800 dark:bg-slate-950/70 sm:flex-row sm:items-center sm:justify-between">
          <p className={"text-[11px] font-semibold "+(canStart?"text-emerald-700 dark:text-emerald-300":shortages.length>0?"text-red-700 dark:text-red-300":"text-amber-700 dark:text-amber-300")}>
            {!preflightReady ? "Pemeriksaan kebutuhan belum tersedia · mulai produksi dinonaktifkan"
              : shortages.length > 0 || calculation?.stock_sufficient !== true ? "Bahan belum mencukupi · periksa tab Kebutuhan"
              : calculation?.costs_complete !== true ? "Harga pokok bahan belum lengkap · periksa tab Kebutuhan"
              : "Bahan dan harga pokok lengkap · batch siap dimulai"}
          </p>
          <button type="button" disabled={!canStart||busy} onClick={()=>void startBatch()} className={primaryButton+" w-full shrink-0 sm:w-auto"}>
            {busy?<LoaderCircle className="h-4 w-4 animate-spin"/>:<Play className="h-4 w-4"/>} Mulai produksi
          </button>
        </section>
      ):null}

      <section aria-label="Tahapan status batch" className="overflow-hidden rounded-xl border border-slate-200 bg-white px-2.5 py-3 shadow-sm dark:border-slate-800 dark:bg-slate-950/70 sm:px-4">
        <div className="relative grid grid-cols-4 gap-1">
          <div className="pointer-events-none absolute left-[12.5%] right-[12.5%] top-[13px] h-[2px] rounded-full bg-slate-200 dark:bg-slate-800">
            <div className="h-full rounded-full bg-amber-500 transition-all duration-500" style={{width:(activeLifecycle<0?0:activeLifecycle/3*100)+"%"}}/>
          </div>
          {LIFECYCLE.map((item,index)=>{
            const done=activeLifecycle>=index;
            const current=activeLifecycle===index;
            return <div key={item.status} className="relative z-10 flex min-w-0 flex-col items-center text-center">
              <span className={"flex h-7 w-7 items-center justify-center rounded-full border text-[10px] font-bold shadow-sm "+(done?"border-amber-600 bg-amber-600 text-white":"border-slate-200 bg-white text-slate-400 dark:border-slate-700 dark:bg-slate-950")+(current?" ring-4 ring-amber-100 dark:ring-amber-900/40":"")}>
                {done&&index<activeLifecycle?<Check className="h-3.5 w-3.5"/>:index+1}
              </span>
              <p className={"mt-2 max-w-[8rem] text-[9px] font-semibold leading-tight sm:max-w-none sm:text-[11px] "+(current?"text-amber-700 dark:text-amber-300":done?"text-slate-700 dark:text-slate-300":"text-slate-400")}>{item.label}</p>
              <p className={"mt-1 text-[8px] leading-tight sm:text-[9px] "+(current?"font-bold text-amber-700 dark:text-amber-300":"text-slate-400")}>{current?"Tahap saat ini":done?"Selesai":"Berikutnya"}</p>
            </div>;
          })}
        </div>
      </section>

      <div role="group" aria-label="Bagian detail produksi" className="grid grid-cols-2 gap-1 rounded-xl border border-slate-200 bg-slate-100 p-1 dark:border-slate-800 dark:bg-slate-900">
        <button type="button" aria-pressed={activeTab==="proses"} onClick={()=>setActiveTab("proses")} className={"inline-flex min-h-10 items-center justify-center gap-2 rounded-lg px-3 text-xs font-bold transition "+(activeTab==="proses"?"bg-white text-slate-900 shadow-sm dark:bg-slate-800 dark:text-white":"text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200")}>
          <ListChecks className="h-4 w-4"/> Proses
        </button>
        <button type="button" aria-pressed={activeTab==="kebutuhan"} onClick={()=>setActiveTab("kebutuhan")} className={"inline-flex min-h-10 items-center justify-center gap-2 rounded-lg px-3 text-xs font-bold transition "+(activeTab==="kebutuhan"?"bg-white text-slate-900 shadow-sm dark:bg-slate-800 dark:text-white":"text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200")}>
          <Boxes className="h-4 w-4"/> Kebutuhan
          {shortages.length>0&&batch.status==="DRAFT"?<span className="h-2 w-2 rounded-full bg-red-500"/>:null}
        </button>
      </div>

      {error?<Notice>{error}</Notice>:null}
      {notice?<Notice kind="success">{notice}</Notice>:null}

      {batch.status==="DRAFT"&&activeTab==="kebutuhan"?(
        <section className="grid min-w-0 grid-cols-1 gap-3 lg:grid-cols-[1.45fr_.8fr]">
          <Panel title="Rencana kebutuhan bahan" action={<span className="text-[10px] text-slate-500">{calculation?.materials.length??0} bahan</span>}>
            {!preflightReady?<Notice kind="info">Rincian kebutuhan belum berhasil dihitung. Produksi tetap terkunci sampai sistem dapat memverifikasi resep dan stok.</Notice>:null}
            {shortages.length > 0 ? (
              <div className="mb-3 rounded-lg border border-red-200 bg-red-50/70 px-3 py-2 dark:border-red-900/60 dark:bg-red-950/20">
                <p className="text-[11px] font-bold text-red-800 dark:text-red-200">Kekurangan bahan · {shortages.length} item</p>
                <p className="mt-0.5 text-[10px] text-red-700 dark:text-red-300">Lengkapi kekurangan berikut sebelum batch dapat dimulai.</p>
              </div>
            ) : null}
            {calculation?.costs_complete === false ? (
              <div className="mb-3 rounded-lg border border-amber-200 bg-amber-50/70 px-3 py-2 dark:border-amber-900/60 dark:bg-amber-950/20">
                <p className="text-[11px] font-bold text-amber-900 dark:text-amber-200">Harga pokok belum lengkap</p>
                <p className="mt-0.5 text-[10px] text-amber-800 dark:text-amber-300">Lengkapi harga penerimaan bahan yang belum tercatat. Batch tidak dapat dimulai dengan biaya bahan bernilai nol.</p>
              </div>
            ) : null}
            {calculation?.materials?.length?(
              <div className="space-y-2">
                {calculation.materials.map((item)=>{
                  const shortage=Number(item.shortage)>0;
                  const shortageCost=Number(item.average_unit_cost)>0?Number(item.shortage)*Number(item.average_unit_cost):null;
                  return <div key={item.material_id} className={"min-w-0 rounded-xl border p-2.5 sm:p-3 "+(shortage?"border-red-200 bg-red-50/50 dark:border-red-900/60 dark:bg-red-950/10":"border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900/40")}>
                    <div className="flex min-w-0 items-start justify-between gap-2">
                      <div className="min-w-0"><p className="break-words text-xs font-bold">{item.name}</p><p className="mt-0.5 text-[9px] text-slate-500">Tahap: {stageName(item.stage_code)}</p></div>
                      <span className={"shrink-0 rounded-full px-2 py-1 text-[9px] font-bold "+(shortage?"bg-red-100 text-red-700 dark:bg-red-950 dark:text-red-300":"bg-emerald-100 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300")}>{shortage?"Kurang":"Cukup"}</span>
                    </div>
                    <div className="mt-2.5 grid grid-cols-2 gap-x-2 gap-y-2 sm:grid-cols-4">
                      <QuantityBlock label="Dibutuhkan" value={item.required_quantity} unit={item.base_unit_code}/>
                      <QuantityBlock label="Tersedia" value={item.available} unit={item.base_unit_code}/>
                      <QuantityBlock label="Dipesan" value={item.reserved} unit={item.base_unit_code}/>
                      <QuantityBlock label="Kurang" value={item.shortage} unit={item.base_unit_code} danger={shortage}/>
                    </div>
                    <div className="mt-2 flex flex-wrap justify-between gap-x-3 gap-y-1 border-t border-slate-200/70 pt-2 text-[10px] dark:border-slate-800">
                      {item.price_missing ? <span className="font-semibold text-amber-700 dark:text-amber-300">Harga pokok belum tercatat</span>
                        : item.estimated_cost !== undefined ? <span className="text-slate-600 dark:text-slate-300">Estimasi kebutuhan: <strong>{formatRupiah(item.estimated_cost)}</strong></span> : null}
                      {shortageCost!==null?<span className="font-semibold text-red-700 dark:text-red-300">Estimasi tambahan: {formatRupiah(shortageCost)}</span>:null}
                    </div>
                  </div>;
                })}
              </div>
            ):<Notice kind="info">Belum ada komposisi bahan yang dapat ditampilkan.</Notice>}
          </Panel>
          <div className="space-y-3">
            <Panel title="Estimasi produksi">
              <div className="grid grid-cols-2 gap-3">
                <div><p className="text-[9px] text-slate-500">Target basis</p><p className="mt-1 text-base font-bold">{formatOperationalQuantity(calculation?.target_quantity??batch.planned_basis_quantity,calculation?.target_unit_code??batch.planned_basis_unit_code)} <span className="text-xs font-semibold text-slate-500">{operationalUnitCode(calculation?.target_unit_code??batch.planned_basis_unit_code)}</span></p></div>
                <div><p className="text-[9px] text-slate-500">Versi resep</p><p className="mt-1 text-base font-bold">v{batch.recipe_version}</p></div>
              </div>
              <div className="mt-3 border-t border-slate-100 pt-3 dark:border-slate-800">
                <p className="text-[10px] text-slate-500">Estimasi biaya bahan</p>
                <p className="mt-1 text-xl font-bold tracking-tight">{calculation?.estimated_material_cost!==undefined?formatRupiah(calculation.estimated_material_cost):"—"}</p>
              </div>
              {shortages.length>0?(
                <div className="mt-3 rounded-lg bg-red-50 px-3 py-2 dark:bg-red-950/20">
                  <p className="text-[10px] font-bold text-red-800 dark:text-red-200">Estimasi biaya pemenuhan kekurangan</p>
                  <p className="mt-1 text-sm font-bold text-red-800 dark:text-red-200">{shortages.every(item=>Number(item.average_unit_cost)>0)?formatRupiah(shortages.reduce((total,item)=>total+Number(item.shortage)*Number(item.average_unit_cost),0)):"Belum dapat dihitung"}</p>
                  <p className="mt-1 text-[9px] leading-relaxed text-red-700 dark:text-red-300">Dihitung dari jumlah kekurangan × biaya rata-rata satuan yang tersedia. Nilai ini bukan pesanan pembelian.</p>
                </div>
              ):null}
              <p className="mt-3 text-[9px] leading-relaxed text-slate-500">Biaya bahan menggunakan rata-rata biaya persediaan saat ini. Belum termasuk tenaga kerja, gas/listrik, minyak goreng, dan overhead yang belum dicatat.</p>
            </Panel>
          </div>
        </section>
      ):null}

      {activeTab==="proses"?(
        <Panel title="Alur kerja dapur" action={<span className="text-[10px] font-semibold text-amber-700 dark:text-amber-300">{stepsDone} / 11 tahap selesai</span>}>
          <div className="mb-4 rounded-xl border border-slate-200 bg-slate-50 p-3 dark:border-slate-800 dark:bg-slate-900/60">
            <div className="flex items-start justify-between gap-3">
              <div className="min-w-0">
                <p className="text-[10px] font-bold uppercase tracking-wider text-slate-500">{currentStep ? "Tahap yang sedang berjalan" : allStepsDone ? "Alur dapur selesai" : "Tahap berikutnya"}</p>
                <p className="mt-1 text-base font-bold">{currentStep?.step_name ?? (allStepsDone ? "Seluruh tahapan telah dicatat" : steps.find((step) => step.status === "PENDING")?.step_name ?? "Menunggu persiapan" )}</p>
                <p className="mt-1 text-[10px] leading-relaxed text-slate-500">
                  {batch.status === "DRAFT" ? "Timeline akan aktif setelah batch dimulai. Setiap waktu mulai dan selesai dicatat dari tombol operator." :
                    batch.status === "IN_PROGRESS" && allStepsDone ? "Alur dapur selesai. Simpan hasil aktual dan selesaikan pemeriksaan mutu batch sebelum melanjutkan pengemasan." :
                    batch.status === "IN_PROGRESS" ? "Tahap tidak berjalan otomatis. Operator harus memulai dan menyelesaikan setiap pekerjaan secara manual." :
                      batch.status === "COMPLETED_PENDING_QC" || batch.status === "QUALITY_HOLD" ? "Alur dapur selesai. Selesaikan pemeriksaan mutu batch sebelum melanjutkan pengemasan." :
                        "Produk curah telah melewati pemeriksaan mutu. Pengemasan dilanjutkan melalui modul tersendiri dengan batch dan lot curah ini."}
                </p>
              </div>
              <div className={"flex h-10 w-10 shrink-0 items-center justify-center rounded-full " + (allStepsDone ? "bg-emerald-100 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300" : currentStep ? "bg-amber-100 text-amber-700 dark:bg-amber-950/50 dark:text-amber-300" : "bg-slate-200 text-slate-500 dark:bg-slate-800")}>
                {allStepsDone ? <CheckCircle2 className="h-5 w-5" /> : currentStep ? <Timer className="h-5 w-5" /> : <ListChecks className="h-5 w-5" />}
              </div>
            </div>
            <div className="mt-3 h-2 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800">
              <div className="h-full rounded-full bg-amber-500 transition-all duration-500" style={{ width: (steps.length ? Math.round(stepsDone / 11 * 100) : 0) + "%" }} />
            </div>
            <div className="mt-1.5 flex justify-between text-[9px] text-slate-500"><span>{stepsDone} tahap selesai</span><span>{Math.round(stepsDone / 11 * 100)}%</span></div>
            {currentStep?.started_at ? <p className="mt-2 flex items-center gap-1.5 text-[10px] font-medium text-amber-800 dark:text-amber-200"><Timer className="h-3.5 w-3.5"/> {elapsedLabel(currentStep.started_at, now)}</p> : null}
          </div>

          <div className="space-y-2">
            {steps.map((step, index) => {
              const completed = step.status === "COMPLETED";
              const current = step.status === "IN_PROGRESS";
              const previousDone = steps.filter((item) => item.sequence_no < step.sequence_no).every((item) => item.status === "COMPLETED");
              const phaseAllowed = batch.status === "IN_PROGRESS";
              const canStartStep = step.status === "PENDING" && previousDone && !currentStep && phaseAllowed;
              const canFinishStep = current && phaseAllowed;
              let waitingReason = "Menunggu tahap sebelumnya";
              if (batch.status === "DRAFT") waitingReason = "Mulai batch terlebih dahulu";
              else if (batch.status !== "IN_PROGRESS" && !completed) waitingReason = "Menunggu proses dapur";
              else if (currentStep && !current) waitingReason = "Selesaikan " + currentStep.step_name + " terlebih dahulu";
              else if (!previousDone) waitingReason = "Menunggu tahap sebelumnya selesai";
              return (
                <div key={step.step_code} className={"rounded-xl border p-3 transition-colors " + (completed ? "border-emerald-200 bg-emerald-50/50 dark:border-emerald-900/60 dark:bg-emerald-950/10" : current ? "border-amber-300 bg-amber-50/70 dark:border-amber-900/60 dark:bg-amber-950/20" : "border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-950/40")}>
                  <div className="flex items-start gap-3">
                    <span className={"flex h-8 w-8 shrink-0 items-center justify-center rounded-full border text-[11px] font-bold " + (completed ? "border-emerald-600 bg-emerald-600 text-white" : current ? "border-amber-600 bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-200" : "border-slate-200 bg-white text-slate-400 dark:border-slate-700 dark:bg-slate-950")}>
                      {completed ? <Check className="h-4 w-4" /> : index + 1}
                    </span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <p className="text-xs font-bold">{step.step_name}</p>
                        <StatusBadge value={step.status} labels={{ PENDING: "Menunggu", IN_PROGRESS: "Berjalan", COMPLETED: "Selesai" }} />
                      </div>
                      <p className="mt-1 text-[10px] text-slate-500">
                        {completed ? "Mulai " + dateTimeLabel(step.started_at) + " · Selesai " + dateTimeLabel(step.completed_at) + " · Durasi " + durationLabel(step.started_at, step.completed_at) :
                          step.started_at ? "Mulai " + dateTimeLabel(step.started_at) + " · " + elapsedLabel(step.started_at, now) : waitingReason}
                      </p>
                      {step.note ? <p className="mt-1 whitespace-pre-wrap text-[10px] text-slate-600 dark:text-slate-300">Catatan: {step.note}</p> : null}
                      {current ? (
                        <div className="mt-3 space-y-2">
                          <Field label="Catatan tahap (opsional)">
                            <textarea rows={2} className={inputClass} value={stepNote} onChange={(event) => setStepNote(event.target.value)} placeholder="Catat kondisi bahan, hasil pengamatan, suhu, atau perubahan proses…" />
                          </Field>
                          <button type="button" disabled={!canFinishStep || busy} onClick={() => void finishStep(step)} className={primaryButton + " min-h-9 w-full sm:w-auto"}>
                            {busy ? <LoaderCircle className="h-4 w-4 animate-spin" /> : <CheckCircle2 className="h-4 w-4" />} Selesaikan tahap
                          </button>
                        </div>
                      ) : canStartStep ? (
                        <button type="button" disabled={!canStartStep || busy} onClick={() => void startStep(step)} className={primaryButton + " mt-3 min-h-9 w-full sm:w-auto"}>
                          {busy ? <LoaderCircle className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />} Mulai tahap
                        </button>
                      ) : null}
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
          {allStepsDone ? (
            <section className="mt-4 rounded-xl border border-amber-200 bg-amber-50/70 p-3 dark:border-amber-900/60 dark:bg-amber-950/20">
              <div className="flex items-start gap-2">
                <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-amber-700 dark:text-amber-300" />
                <div className="min-w-0 flex-1">
                  <p className="text-xs font-bold text-amber-900 dark:text-amber-200">Alur dapur selesai</p>
                  <p className="mt-1 text-[10px] leading-relaxed text-amber-800 dark:text-amber-300">
                    {bulkLotReady
                      ? `Batch ${batch.batch_code} memiliki sisa curah ${formatOperationalQuantity(detail.bulk_lot?.available_grams ?? "0", "g")} g. Lanjutkan pekerjaan di modul Pengemasan.`
                      : batch.status === "IN_PROGRESS"
                        ? "Catat berat hasil aktual, pemakaian bahan, lalu selesaikan pemeriksaan mutu dan rilis produk curah."
                        : batch.status === "COMPLETED_PENDING_QC" || batch.status === "QUALITY_HOLD"
                          ? "Selesaikan seluruh pemeriksaan mutu dan rilis produk curah untuk mengaktifkan pengemasan."
                          : "Belum ada stok curah tersedia untuk dikemas dari batch ini."}
                  </p>
                  {bulkLotReady && detail.bulk_lot ? (
                    <Link
                      href={`/owner/packaging?batch_id=${batch.id}&bulk_lot_id=${detail.bulk_lot.id}`}
                      className={primaryButton + " mt-3 min-h-10 w-full sm:w-auto"}
                    >
                      <Boxes className="h-4 w-4" /> Lanjut Pengemasan
                    </Link>
                  ) : (
                    <button type="button" disabled className={primaryButton + " mt-3 min-h-10 w-full cursor-not-allowed opacity-50 sm:w-auto"}>
                      Lanjut Pengemasan
                    </button>
                  )}
                </div>
              </div>
            </section>
          ) : null}
        </Panel>
      ) : null}

      {batch.status==="IN_PROGRESS"?(
        <>
          {activeTab==="kebutuhan"?<Panel title="Kebutuhan dan pemakaian bahan">
            <div className="space-y-2">{detail.materials.map(item=><div key={item.material_id} className="grid grid-cols-2 gap-2 rounded-xl bg-slate-50 p-3 dark:bg-slate-900 sm:grid-cols-4">
              <div className="col-span-2 min-w-0 sm:col-span-1"><p className="text-xs font-bold">{item.name}</p><p className="text-[10px] text-slate-500">{stageName(item.stage_code)}</p></div>
              <QuantityBlock label="Rencana" value={item.planned_qty} unit={item.base_unit_code}/>
              <QuantityBlock label="Dikeluarkan" value={item.issued_qty} unit={item.base_unit_code}/>
              <QuantityBlock label="Sisa dikembalikan" value={item.returned_qty} unit={item.base_unit_code}/>
            </div>)}</div>
          </Panel>:null}

          {activeTab==="kebutuhan"?<Panel title="Biaya yang sudah dicatat">
            {typeof detail.issued_material_cost_estimate === "number" ? (
              <div className="mb-3 rounded-xl bg-slate-50 p-3 dark:bg-slate-900">
                <p className="text-[10px] text-slate-500">Nilai bahan yang sudah masuk proses</p>
                <p className="mt-1 text-lg font-bold">{formatRupiah(detail.issued_material_cost_estimate)}</p>
              </div>
            ) : null}
            {detail.additional_costs.length?(
              <div className="space-y-2">{detail.additional_costs.map((cost,index)=><div key={index} className="flex items-center justify-between gap-3 border-b border-slate-100 py-2 last:border-0 dark:border-slate-800">
                <div><p className="text-xs font-semibold">{COST_LABELS[cost.category]??cost.category}</p><p className="text-[10px] text-slate-500">{cost.description}</p></div>
                <strong className="shrink-0 text-xs">{typeof cost.amount_cost === "number" ? formatRupiah(cost.amount_cost) : "Nominal terbatas"}</strong>
              </div>)}</div>
            ):<p className="text-xs text-slate-500">Belum ada biaya tambahan yang dicatat.</p>}
            <form onSubmit={addCost} className="mt-3 grid grid-cols-1 gap-2 rounded-xl bg-slate-50 p-3 dark:bg-slate-900 sm:grid-cols-4">
              <Field label="Jenis"><select className={inputClass} value={costForm.category} onChange={e=>setCostForm({...costForm,category:e.target.value})}>
                {COST_FORM_OPTIONS.map(([value,label])=><option key={value} value={value}>{label}</option>)}
              </select></Field>
              <Field label="Keterangan"><input required className={inputClass} value={costForm.description} onChange={e=>setCostForm({...costForm,description:e.target.value})}/></Field>
              <Field label="Nominal (Rp)"><input required type="number" min="1" step="1" className={inputClass} value={costForm.amount} onChange={e=>setCostForm({...costForm,amount:e.target.value})}/></Field>
              <div className="flex items-end"><button disabled={busy} className={secondaryButton}>Catat biaya</button></div>
            </form>
          </Panel>:null}

          {activeTab==="proses"&&allStepsDone&&batch.status==="IN_PROGRESS"?(
            <Panel title="Hasil aktual produksi" action={<Help label="Basis perhitungan">Berat tahap dihitung dari rasio resep × (berat curah layak ÷ estimasi curah resep). Masukkan berat setelah penggorengan, penirisan, dan pendinginan.</Help>}>
              <form onSubmit={completeBatch} className="space-y-3">
                <Field label="Produk curah layak (kg)">
                  <input
                    required
                    type="number"
                    min="0.001"
                    step="0.001"
                    className={inputClass + " text-base font-semibold"}
                    value={goodGrams === "" ? "" : fromBaseOperationalQuantity(goodGrams, "g")}
                    onChange={e => setGoodGrams(toBaseOperationalQuantity(e.target.value, "g"))}
                    placeholder="Contoh: 4.85"
                  />
                </Field>

                {goodGrams.trim() !== "" ? (
                  yieldSummary ? (
                    <section className="rounded-xl border border-slate-200 bg-slate-50 p-3 dark:border-slate-800 dark:bg-slate-900">
                      <div className="mb-2 flex items-center justify-between gap-2">
                        <h4 className="text-xs font-bold text-slate-700 dark:text-slate-200">Perkiraan otomatis</h4>
                      </div>
                      <dl className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                        <div className="flex items-center justify-between gap-3 border-b border-slate-200 pb-2 dark:border-slate-700 sm:block sm:border-0 sm:pb-0">
                          <dt className="text-[10px] text-slate-500">Kedelai kering bersih</dt>
                          <dd className="text-sm font-bold tabular-nums text-slate-800 dark:text-slate-100">{formatOperationalQuantity(yieldSummary.drySoybeanGrams, "g")} kg</dd>
                        </div>
                        <div className="flex items-center justify-between gap-3 border-b border-slate-200 pb-2 dark:border-slate-700 sm:block sm:border-0 sm:pb-0">
                          <dt className="text-[10px] text-slate-500">Kedelai matang & tiris</dt>
                          <dd className="text-sm font-bold tabular-nums text-slate-800 dark:text-slate-100">{formatOperationalQuantity(yieldSummary.cookedDrainedSoybeanGrams, "g")} kg</dd>
                        </div>
                        <div className="flex items-center justify-between gap-3 sm:block">
                          <dt className="text-[10px] text-slate-500">Campuran sebelum fermentasi</dt>
                          <dd className="text-sm font-bold tabular-nums text-slate-800 dark:text-slate-100">{formatOperationalQuantity(yieldSummary.preFermentationMixGrams, "g")} kg</dd>
                        </div>
                      </dl>
                    </section>
                  ) : (
                    <p className="text-[10px] text-slate-500">Estimasi tahapan belum tersedia untuk resep ini.</p>
                  )
                ) : null}

                <details className="group rounded-xl border border-slate-200 dark:border-slate-800">
                  <summary className="flex cursor-pointer list-none items-center justify-between gap-3 p-3 [&::-webkit-details-marker]:hidden">
                    <span className="text-xs font-semibold text-slate-700 dark:text-slate-200">Penyesuaian</span>
                    <span className="shrink-0 text-xs font-semibold text-amber-700 group-open:hidden dark:text-amber-300">Ubah</span>
                    <span className="hidden shrink-0 text-xs font-semibold text-slate-500 group-open:inline">Tutup</span>
                  </summary>
                  <div className="space-y-3 border-t border-slate-200 p-3 dark:border-slate-800">
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <Field label="Produk ditolak (kg)">
                        <input type="number" min="0" step="0.001" className={inputClass}
                          value={fromBaseOperationalQuantity(rejectedGrams, "g")}
                          onChange={e => setRejectedGrams(toBaseOperationalQuantity(e.target.value, "g"))} />
                      </Field>
                      <Field label="Remah (kg)">
                        <input type="number" min="0" step="0.001" className={inputClass}
                          value={fromBaseOperationalQuantity(crumbGrams, "g")}
                          onChange={e => setCrumbGrams(toBaseOperationalQuantity(e.target.value, "g"))} />
                      </Field>
                    </div>
                    <div>
                      <div className="mb-2 flex items-center gap-1.5">
                        <p className="text-xs font-semibold text-slate-700 dark:text-slate-200">Pemakaian bahan</p>
                        <Help label="Pemakaian bahan">Nilai awal mengikuti seluruh bahan yang dikeluarkan ke batch. Ubah hanya bila ada bahan tersisa atau terbuang.</Help>
                      </div>
                      <div className="space-y-2">
                        {detail.materials.map(item => {
                          const row = actuals.find(x => x.material_id === item.material_id);
                          if (!row) return null;
                          return (
                            <div key={item.material_id} className="grid grid-cols-1 gap-2 rounded-lg bg-slate-50 p-3 dark:bg-slate-900 sm:grid-cols-3">
                              <div className="sm:col-span-1">
                                <p className="text-xs font-bold">{item.name}</p>
                                <p className="mt-0.5 text-[10px] text-slate-500">Keluar: {formatOperationalQuantity(item.issued_qty, item.base_unit_code)} {operationalUnitCode(item.base_unit_code)}</p>
                              </div>
                              <Field label={"Terpakai (" + operationalUnitCode(item.base_unit_code) + ")"}>
                                <input type="number" min="0" step="0.001" className={inputClass}
                                  value={fromBaseOperationalQuantity(row.consumed_quantity, item.base_unit_code)}
                                  onChange={e => updateActual(item.material_id, { consumed_quantity: toBaseOperationalQuantity(e.target.value, item.base_unit_code) })} />
                              </Field>
                              <Field label={"Terbuang (" + operationalUnitCode(item.base_unit_code) + ")"}>
                                <input type="number" min="0" step="0.001" className={inputClass}
                                  value={fromBaseOperationalQuantity(row.waste_quantity, item.base_unit_code)}
                                  onChange={e => updateActual(item.material_id, { waste_quantity: toBaseOperationalQuantity(e.target.value, item.base_unit_code) })} />
                              </Field>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  </div>
                </details>
                <button disabled={busy || Number(goodGrams) <= 0} className={primaryButton + " min-h-10 w-full sm:w-auto"}>
                  {busy ? "Menyimpan…" : "Simpan hasil produksi"}
                </button>
              </form>
            </Panel>
          ):null}
        </>
      ):null}

      {activeTab==="kebutuhan"&&batch.status!=="DRAFT"&&batch.status!=="IN_PROGRESS"?(
        <section className="grid min-w-0 grid-cols-1 gap-3 lg:grid-cols-2">
          <Panel title="Realisasi bahan">
            <div className="space-y-2">{detail.materials.map(item=><div key={item.material_id} className="rounded-xl border border-slate-200 p-2.5 dark:border-slate-800">
              <p className="text-xs font-bold">{item.name}</p>
              <div className="mt-2 grid grid-cols-2 gap-x-3 gap-y-2 sm:grid-cols-4">
                <QuantityBlock label="Rencana" value={item.planned_qty} unit={item.base_unit_code}/>
                <QuantityBlock label="Dikeluarkan" value={item.issued_qty} unit={item.base_unit_code}/>
                <QuantityBlock label="Terpakai" value={item.actual_qty??"0"} unit={item.base_unit_code}/>
                <QuantityBlock label="Dikembalikan" value={item.returned_qty} unit={item.base_unit_code}/>
              </div>
              {typeof item.actual_cost === "number" ? <div className="mt-2 flex flex-wrap items-center justify-between gap-2 border-t border-slate-100 pt-2 text-[10px] dark:border-slate-800"><span className="text-slate-500">Biaya aktual berdasarkan harga saat bahan dikeluarkan</span><strong className="text-xs tabular-nums">{formatRupiah(item.actual_cost)}</strong></div> : null}
            </div>)}</div>
          </Panel>
          <Panel title="Realisasi biaya">
            {typeof detail.issued_material_cost_estimate==="number"?<div className="rounded-lg bg-slate-50 p-3 dark:bg-slate-900"><p className="text-[10px] text-slate-500">Nilai bahan yang dikeluarkan</p><p className="mt-1 text-lg font-bold">{formatRupiah(detail.issued_material_cost_estimate)}</p></div>:null}
            {detail.additional_costs.length?<div className="mt-2 space-y-2">{detail.additional_costs.map((cost,index)=><div key={index} className="flex items-start justify-between gap-3 border-b border-slate-100 py-2 last:border-0 dark:border-slate-800"><div><p className="text-xs font-semibold">{COST_LABELS[cost.category]??cost.category}</p><p className="text-[10px] text-slate-500">{cost.description}</p></div><strong className="shrink-0 text-xs">{typeof cost.amount_cost==="number"?formatRupiah(cost.amount_cost):"Nominal terbatas"}</strong></div>)}</div>:<p className="mt-2 text-xs text-slate-500">Belum ada biaya tambahan yang dicatat.</p>}
          </Panel>
        </section>
      ):null}

      {activeTab==="proses"&&(batch.status==="COMPLETED_PENDING_QC"||batch.status==="QUALITY_HOLD")?(
        <Panel
          title="Pemeriksaan mutu"
          action={<span className="text-[10px] font-semibold text-slate-500">{qcDraftPassCount} / 6 lulus</span>}
        >
          <form onSubmit={saveChecks} className="space-y-3">
            <div className="space-y-2">
              {CHECKS.map((check) => {
                const value = qcForms[check.code];
                const isPass = value.result === "PASS";
                const isFail = value.result === "FAIL";
                return (
                  <section key={check.code} className="rounded-xl border border-slate-200 px-3 py-2.5 dark:border-slate-800">
                    <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1.5">
                      <p className="min-w-0 flex-1 text-xs font-semibold text-slate-800 dark:text-slate-100">{check.label}</p>
                      <div role="group" aria-label={"Status " + check.label} className="flex shrink-0 items-center gap-1.5">
                        <label className={"flex min-h-8 cursor-pointer items-center gap-1 rounded-lg border px-2 text-[10px] font-semibold transition-colors " +
                          (isPass
                            ? "border-emerald-500 bg-emerald-50 text-emerald-800 dark:bg-emerald-950/30 dark:text-emerald-200"
                            : "border-slate-200 text-slate-600 dark:border-slate-700 dark:text-slate-300")}>
                          <input
                            type="checkbox"
                            checked={isPass}
                            onChange={(event) => updateQcForm(check.code, event.target.checked
                              ? { result: "PASS", observed: "", notes: "" }
                              : { result: "" })}
                            className="h-3.5 w-3.5 accent-emerald-600"
                            aria-label={check.label + ": Lulus"}
                          />
                          Lulus
                        </label>
                        <label className={"flex min-h-8 cursor-pointer items-center gap-1 rounded-lg border px-2 text-[10px] font-semibold transition-colors " +
                          (isFail
                            ? "border-rose-500 bg-rose-50 text-rose-800 dark:bg-rose-950/30 dark:text-rose-200"
                            : "border-slate-200 text-slate-600 dark:border-slate-700 dark:text-slate-300")}>
                          <input
                            type="checkbox"
                            checked={isFail}
                            onChange={(event) => updateQcForm(check.code, event.target.checked
                              ? { result: "FAIL", observed: "", notes: "" }
                              : { result: "" })}
                            className="h-3.5 w-3.5 accent-rose-600"
                            aria-label={check.label + ": Tidak lulus"}
                          />
                          Tidak lulus
                        </label>
                      </div>
                    </div>

                    {isFail ? (
                      <details open className="group mt-2 border-t border-rose-100 pt-2 dark:border-rose-950/60">
                        <summary className="flex cursor-pointer list-none items-center justify-between gap-2 text-[10px] font-semibold text-rose-700 dark:text-rose-300 [&::-webkit-details-marker]:hidden">
                          <span>Temuan & catatan</span>
                          <span className="text-slate-400 group-open:hidden">Tampilkan</span>
                          <span className="hidden text-slate-400 group-open:inline">Sembunyikan</span>
                        </summary>
                        <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-2">
                          <Field label="Temuan (wajib)">
                            <textarea
                              required
                              rows={2}
                              className={inputClass + " resize-none"}
                              value={value.observed}
                              onChange={(event) => updateQcForm(check.code, { observed: event.target.value })}
                              placeholder="Jelaskan kondisi yang tidak sesuai"
                            />
                          </Field>
                          <Field label="Catatan (opsional)">
                            <textarea
                              rows={2}
                              className={inputClass + " resize-none"}
                              value={value.notes}
                              onChange={(event) => updateQcForm(check.code, { notes: event.target.value })}
                              placeholder="Tindakan koreksi / informasi tambahan"
                            />
                          </Field>
                        </div>
                      </details>
                    ) : null}

                    {qcByCode[check.code] ? (
                      <p className="mt-1 text-[9px] text-slate-400">
                        Terakhir disimpan: {qcByCode[check.code].result === "PASS" ? "Lulus" : qcByCode[check.code].result === "WARN" ? "Perhatian" : "Tidak lulus"} · {dateTimeLabel(qcByCode[check.code].checked_at)}
                      </p>
                    ) : null}
                  </section>
                );
              })}
            </div>

            <div className="flex flex-col gap-2 border-t border-slate-100 pt-3 dark:border-slate-800 sm:flex-row sm:items-center sm:justify-between">
              <button disabled={busy || !qcDraftReady} className={primaryButton + " min-h-10 w-full sm:w-auto"}>
                <ClipboardCheck className="h-4 w-4"/>
                {busy ? "Menyimpan…" : "Simpan 6 pemeriksaan"}
              </button>
              <button
                type="button"
                disabled={busy || !canReleaseQc}
                onClick={() => void releaseBatch()}
                className={secondaryButton + " min-h-10 w-full sm:w-auto"}
              >
                <CheckCircle2 className="h-4 w-4"/> Rilis ke stok curah
              </button>
            </div>
            {!qcDraftReady ? (
              <p className="text-[10px] text-slate-500">Pilih Lulus atau Tidak Lulus pada setiap poin. Temuan wajib diisi untuk poin yang Tidak Lulus.</p>
            ) : qcDraftPassCount < 6 ? (
              <p className="text-[10px] text-amber-700 dark:text-amber-300">Batch belum dapat dirilis. Semua enam poin harus berstatus Lulus.</p>
            ) : qcDraftDirty ? (
              <p className="text-[10px] text-slate-500">Simpan perubahan pemeriksaan terlebih dahulu sebelum merilis batch.</p>
            ) : (
              <p className="text-[10px] text-emerald-700 dark:text-emerald-300">Semua pemeriksaan tersimpan dan lulus. Batch siap dirilis ke stok curah.</p>
            )}
          </form>
        </Panel>
      ):null}

      {activeTab==="proses"&&(batch.status==="AVAILABLE_FOR_PACKAGING"||batch.status==="PARTIALLY_PACKAGED"||batch.status==="PACKAGED"||batch.status==="RELEASED")?(
        <section className="rounded-2xl border border-emerald-200 bg-emerald-50 p-4 dark:border-emerald-900 dark:bg-emerald-950/20">
          <div className="flex items-center gap-2 text-emerald-800 dark:text-emerald-200"><CheckCircle2 className="h-5 w-5"/><h2 className="text-sm font-bold">{batch.status==="PACKAGED"?"Seluruh produk curah selesai dikemas":batch.status==="PARTIALLY_PACKAGED"?"Sebagian produk curah sudah dikemas":"Produksi selesai dan lolos QC"}</h2></div>
          <p className="mt-1 text-xs text-emerald-700 dark:text-emerald-300">{bulkLotReady?"Sisa produk curah masih dapat dikemas. Hasil yang sudah lulus QC telah masuk stok penjualan.":"Tidak ada sisa produk curah yang perlu dikemas."}</p>
          <div className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-3">
            <QuantityBlock label="Hasil layak" value={batch.bulk_good_output_g} unit="g"/>
            <QuantityBlock label="Produk ditolak" value={batch.bulk_rejected_output_g} unit="g"/>
            <QuantityBlock label="Remah" value={batch.bulk_crumb_output_g} unit="g"/>
          </div>
          {typeof batch.total_cost === "number" && batch.bulk_unit_cost_per_gram ? <div className="mt-3 rounded-xl border border-emerald-200 bg-white/70 p-3 dark:border-emerald-900 dark:bg-slate-950/40"><p className="text-[9px] font-bold uppercase tracking-wide text-slate-500">HPP produk curah</p><div className="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4"><div><p className="text-[9px] text-slate-500">Bahan</p><p className="text-xs font-bold">{formatRupiah(batch.material_cost ?? 0)}</p></div><div><p className="text-[9px] text-slate-500">Proses</p><p className="text-xs font-bold">{formatRupiah(batch.conversion_cost ?? 0)}</p></div><div><p className="text-[9px] text-slate-500">Total biaya</p><p className="text-xs font-bold">{formatRupiah(batch.total_cost)}</p></div><div><p className="text-[9px] text-slate-500">HPP per gram</p><p className="text-xs font-bold">{formatRupiah(Number(batch.bulk_unit_cost_per_gram))}</p></div></div><div className="mt-3 border-t border-emerald-200 pt-2 dark:border-emerald-900"><p className="mb-1 text-[9px] font-bold uppercase tracking-wide text-slate-500">Rincian biaya bahan</p>{detail.materials.filter((item) => typeof item.actual_cost === "number" && item.actual_cost > 0).map((item) => <div key={item.material_id} className="flex items-center justify-between gap-2 py-1 text-[10px]"><span className="text-slate-600 dark:text-slate-300">{item.name}</span><strong className="tabular-nums">{formatRupiah(item.actual_cost ?? 0)}</strong></div>)}</div><p className="mt-2 text-[9px] text-slate-500">HPP curah dihitung dari seluruh bahan yang digunakan/terbuang dan biaya proses, dibagi berat produk curah layak. Nilai ini menjadi dasar biaya produk pada pekerjaan pengemasan.</p></div> : null}
        </section>
      ):null}

      <Panel title="Catatan rencana">
        <p className="whitespace-pre-wrap text-xs leading-relaxed text-slate-600 dark:text-slate-300">{batch.notes||"Tidak ada catatan tambahan."}</p>
        <p className="mt-3 text-[10px] text-slate-400">Dibuat {dateTimeLabel(batch.created_at)}{batch.started_at?" · Dimulai "+dateTimeLabel(batch.started_at):""}{batch.completed_at?" · Selesai "+dateTimeLabel(batch.completed_at):""}</p>
      </Panel>
    </div>
  );
}

function QuantityBlock({ label, value, unit, danger = false }: {
  label:string; value:string; unit:string; danger?:boolean;
}) {
  return <div className="min-w-0"><p className="text-[9px] uppercase tracking-wide text-slate-400">{label}</p><p className={"mt-1 break-words text-xs font-bold tabular-nums "+(danger?"text-red-700 dark:text-red-300":"text-slate-800 dark:text-slate-200")}>{formatOperationalQuantity(value,unit)} <span className="font-normal text-slate-500">{operationalUnitCode(unit)}</span></p></div>;
}

function stageName(code:string):string {
  const labels:Record<string,string>={
    PREPARATION:"Persiapan",BEFORE_FERMENTATION:"Sebelum fermentasi",
    AFTER_FERMENTATION:"Setelah fermentasi",DRYING:"Pengeringan",
    SLICING:"Pengirisan",FRYING:"Penggorengan",SEASONING:"Pembumbuan",
    PACKAGING:"Pengemasan",
  };
  return labels[code]??code.replaceAll("_"," ").toLocaleLowerCase("id-ID");
}
