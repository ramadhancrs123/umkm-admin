"use client";

import { useCallback, useEffect, useState } from "react";
import { Plus, RefreshCw } from "lucide-react";
import { manufacturingApi, dateTimeLabel, formatQuantity } from "@/lib/manufacturing-client";
import { Dialog, EmptyState, Field, inputClass, LoadingState, Notice, PageIntro, Panel, primaryButton, secondaryButton, StatusBadge } from "@/components/manufacturing/ui";

type Experiment = {
  id: number; code: string; objective: string; hypothesis: string; formula_note: string;
  soybean_weight_basis: string; starch_addition_stage: string; source_reference: string; status: string;
  conclusion: string; decision: string; experiment_date: string; created_at: string;
};
type Measurement = { id: number; experiment_id: number; process_stage: string; parameter: string; measured_value: number; unit: string; note: string; measured_at: string };
const BASIS: Record<string, string> = {
  DRY_SOYBEAN_INPUT: "Kedelai kering sebelum perendaman",
  COOKED_DRAINED_SOYBEAN: "Kedelai matang dan ditiriskan",
  AFTER_FERMENTATION_MIX: "Campuran setelah fermentasi",
};
const STARCH: Record<string, string> = {
  BEFORE_FERMENTATION: "Sebelum fermentasi",
  AFTER_FERMENTATION: "Setelah fermentasi",
  COATING_AFTER_TEMPEH: "Sebagai pelapis setelah tempe terbentuk",
};
const STAGES = ["PREPARATION", "SOAKING", "BOILING", "FERMENTATION", "DRYING", "SLICING", "FRYING", "COOLING", "PACKAGING", "FINAL"];
const STATUS: Record<string, string> = { PLANNED: "Direncanakan", TESTING: "Diuji", EVALUATED: "Dievaluasi", APPROVED: "Disetujui", REJECTED: "Ditolak", ARCHIVED: "Arsip" };

export function ExperimentsClient() {
  const [rows, setRows] = useState<Experiment[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [selected, setSelected] = useState<Experiment | null>(null);
  const [measurements, setMeasurements] = useState<Measurement[]>([]);
  const [form, setForm] = useState({ code: "", objective: "", hypothesis: "", formula_note: "", soybean_weight_basis: "DRY_SOYBEAN_INPUT", starch_addition_stage: "AFTER_FERMENTATION", source_reference: "", experiment_date: new Date().toLocaleDateString("en-CA") });
  const [measurement, setMeasurement] = useState({ process_stage: "FERMENTATION", parameter: "Suhu", measured_value: "", unit: "°C", note: "" });
  const [evaluation, setEvaluation] = useState({ status: "TESTING", conclusion: "", decision: "" });

  const load = useCallback(async () => {
    try { setRows(await manufacturingApi<Experiment[]>("production/experiments")); }
    catch (err) { setError(err instanceof Error ? err.message : "Eksperimen gagal dimuat."); }
    finally { setLoading(false); }
  }, []);
  // Fetch data after mount; state updates occur only after the network request resolves.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);

  const createExperiment = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setBusy(true); setError(""); setNotice("");
    try {
      await manufacturingApi("production/experiments", "POST", form);
      setNotice("Eksperimen berhasil dibuat."); setCreateOpen(false);
      setForm({ code: "", objective: "", hypothesis: "", formula_note: "", soybean_weight_basis: "DRY_SOYBEAN_INPUT", starch_addition_stage: "AFTER_FERMENTATION", source_reference: "", experiment_date: new Date().toLocaleDateString("en-CA") });
      await load();
    } catch (err) { setError(err instanceof Error ? err.message : "Eksperimen gagal disimpan."); }
    finally { setBusy(false); }
  };

  const openDetail = async (row: Experiment) => {
    setSelected(row); setError(""); setMeasurements([]);
    setEvaluation({ status: row.status === "PLANNED" ? "TESTING" : row.status, conclusion: row.conclusion, decision: row.decision });
    try { setMeasurements(await manufacturingApi<Measurement[]>(`production/experiments/${row.id}/measurements`)); }
    catch (err) { setError(err instanceof Error ? err.message : "Pengukuran gagal dimuat."); }
  };

  const addMeasurement = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault(); if (!selected) return;
    const value = Number(measurement.measured_value);
    if (!Number.isFinite(value) || value < 0) { setError("Nilai ukur harus angka nol atau lebih."); return; }
    setBusy(true); setError("");
    try {
      await manufacturingApi(`production/experiments/${selected.id}/measurements`, "POST", { ...measurement, measured_value: value });
      setMeasurements(await manufacturingApi<Measurement[]>(`production/experiments/${selected.id}/measurements`));
      setMeasurement((current) => ({ ...current, parameter: "", measured_value: "", note: "" }));
      setNotice("Pengukuran berhasil dicatat.");
    } catch (err) { setError(err instanceof Error ? err.message : "Pengukuran gagal disimpan."); }
    finally { setBusy(false); }
  };

  const saveEvaluation = async () => {
    if (!selected) return;
    setBusy(true); setError(""); setNotice("");
    try {
      await manufacturingApi(`production/experiments/${selected.id}`, "PUT", evaluation);
      setNotice("Evaluasi berhasil diperbarui."); setSelected(null); await load();
    } catch (err) { setError(err instanceof Error ? err.message : "Evaluasi gagal disimpan."); }
    finally { setBusy(false); }
  };

  return (
    <div>
      <PageIntro title="Eksperimen & Pengujian" action={<><button type="button" className={secondaryButton} onClick={() => void load()} aria-label="Muat ulang"><RefreshCw className="h-3.5 w-3.5" /></button><button type="button" className={primaryButton} onClick={() => setCreateOpen(true)}><Plus className="h-4 w-4" /> Eksperimen baru</button></>} />
      <div className="mb-3 grid grid-cols-2 gap-2 sm:grid-cols-3">
        {[{ label: "Direncanakan", count: rows.filter((row) => row.status === "PLANNED").length }, { label: "Sedang diuji", count: rows.filter((row) => row.status === "TESTING").length }, { label: "Disetujui", count: rows.filter((row) => row.status === "APPROVED").length }].map((item) => <div key={item.label} className="rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50"><p className="text-[10px] text-slate-500">{item.label}</p><p className="mt-1 text-xl font-bold tabular-nums">{item.count}</p></div>)}
      </div>
      {error ? <div className="mb-3"><Notice>{error}</Notice></div> : null}
      {notice ? <div className="mb-3"><Notice kind="success">{notice}</Notice></div> : null}
      <Panel title="Daftar eksperimen">
        {loading ? <LoadingState /> : rows.length === 0 ? <EmptyState>Belum ada eksperimen. Catat uji komposisi atau proses pertama.</EmptyState> : <div className="divide-y divide-slate-100 dark:divide-slate-900">{rows.map((row) => <button key={row.id} type="button" onClick={() => void openDetail(row)} className="flex w-full items-center justify-between gap-3 py-3 text-left first:pt-0 last:pb-0">
          <span className="min-w-0"><span className="flex flex-wrap items-center gap-2"><span className="text-xs font-bold text-slate-900 dark:text-slate-100">{row.code}</span><StatusBadge value={row.status} labels={STATUS} /></span><span className="mt-1 block truncate text-xs text-slate-600 dark:text-slate-300">{row.objective}</span><span className="mt-1 block text-[10px] text-slate-400">{dateTimeLabel(row.experiment_date)}</span></span><span className="shrink-0 rounded-lg border border-slate-200 px-2.5 py-1.5 text-[10px] font-semibold dark:border-slate-700">Rincian</span>
        </button>)}</div>}
      </Panel>

      {createOpen && <Dialog title="Eksperimen baru" onClose={() => setCreateOpen(false)}>
        <form onSubmit={createExperiment} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label="Kode"><input required maxLength={40} className={inputClass} value={form.code} onChange={(event) => setForm({ ...form, code: event.target.value.toUpperCase() })} placeholder="EXP-001" /></Field>
          <Field label="Tanggal uji"><input type="date" className={inputClass} value={form.experiment_date} onChange={(event) => setForm({ ...form, experiment_date: event.target.value })} /></Field>
          <Field label="Tujuan uji" className="sm:col-span-2"><input required className={inputClass} value={form.objective} onChange={(event) => setForm({ ...form, objective: event.target.value })} placeholder="Menilai pengaruh kadar pati terhadap kerenyahan" /></Field>
          <Field label="Hipotesis" className="sm:col-span-2"><textarea rows={2} className={inputClass} value={form.hypothesis} onChange={(event) => setForm({ ...form, hypothesis: event.target.value })} /></Field>
          <Field label="Catatan formula" className="sm:col-span-2"><textarea rows={2} className={inputClass} value={form.formula_note} onChange={(event) => setForm({ ...form, formula_note: event.target.value })} /></Field>
          <Field label="Basis berat kedelai" help="Pilih dasar timbang dengan jelas. 1 kg kedelai kering tidak sama dengan 1 kg kedelai matang atau campuran fermentasi."><select className={inputClass} value={form.soybean_weight_basis} onChange={(event) => setForm({ ...form, soybean_weight_basis: event.target.value })}>{Object.entries(BASIS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></Field>
          <Field label="Tahap penambahan pati" help="Tentukan kapan sagu atau tapioka dimasukkan. Jangan menyamakan sagu dan tapioka saat mencatat formula."><select className={inputClass} value={form.starch_addition_stage} onChange={(event) => setForm({ ...form, starch_addition_stage: event.target.value })}>{Object.entries(STARCH).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></Field>
          <Field label="Rujukan sumber" className="sm:col-span-2"><input className={inputClass} value={form.source_reference} onChange={(event) => setForm({ ...form, source_reference: event.target.value })} placeholder="Jurnal, tautan, atau catatan internal" /></Field>
          <div className="flex flex-wrap justify-end gap-2 sm:col-span-2"><button type="button" className={secondaryButton} onClick={() => setCreateOpen(false)}>Batal</button><button disabled={busy} className={primaryButton}>{busy ? "Menyimpan…" : "Simpan eksperimen"}</button></div>
        </form>
      </Dialog>}

      {selected && <Dialog title={`Eksperimen ${selected.code}`} onClose={() => setSelected(null)} width="max-w-3xl">
        <div className="space-y-4">
          <div className="grid grid-cols-2 gap-2 rounded-xl bg-slate-50 p-3 text-xs dark:bg-slate-900 sm:grid-cols-3"><div><p className="text-[10px] text-slate-400">Basis kedelai</p><p className="mt-1 font-semibold">{BASIS[selected.soybean_weight_basis] ?? selected.soybean_weight_basis}</p></div><div><p className="text-[10px] text-slate-400">Tahap penambahan pati</p><p className="mt-1 font-semibold">{STARCH[selected.starch_addition_stage] ?? selected.starch_addition_stage}</p></div><div><p className="text-[10px] text-slate-400">Status</p><div className="mt-1"><StatusBadge value={selected.status} labels={STATUS} /></div></div></div>
          {selected.hypothesis ? <p className="text-xs text-slate-600 dark:text-slate-300"><span className="font-bold">Hipotesis:</span> {selected.hypothesis}</p> : null}
          {selected.formula_note ? <p className="text-xs text-slate-600 dark:text-slate-300"><span className="font-bold">Formula:</span> {selected.formula_note}</p> : null}
          <Panel title="Pengukuran" action={<span className="text-[10px] text-slate-400">{measurements.length} catatan</span>}>
            <form onSubmit={addMeasurement} className="mb-3 grid grid-cols-2 gap-2 sm:grid-cols-5">
              <Field label="Tahap" className="col-span-2 sm:col-span-1"><select className={inputClass} value={measurement.process_stage} onChange={(event) => setMeasurement({ ...measurement, process_stage: event.target.value })}>{STAGES.map((stage) => <option key={stage} value={stage}>{stage.replaceAll("_", " ")}</option>)}</select></Field>
              <Field label="Parameter" className="col-span-2 sm:col-span-1"><input required className={inputClass} value={measurement.parameter} onChange={(event) => setMeasurement({ ...measurement, parameter: event.target.value })} placeholder="Suhu" /></Field>
              <Field label="Nilai"><input required type="number" min="0" step="any" className={inputClass} value={measurement.measured_value} onChange={(event) => setMeasurement({ ...measurement, measured_value: event.target.value })} /></Field>
              <Field label="Satuan"><input required className={inputClass} value={measurement.unit} onChange={(event) => setMeasurement({ ...measurement, unit: event.target.value })} placeholder="°C" /></Field>
              <div className="col-span-2 flex items-end gap-2 sm:col-span-5"><input className={`${inputClass} mt-0`} value={measurement.note} onChange={(event) => setMeasurement({ ...measurement, note: event.target.value })} placeholder="Catatan" /><button disabled={busy} className={primaryButton}><Plus className="h-3.5 w-3.5" /> Catat</button></div>
            </form>
            {measurements.length === 0 ? <EmptyState>Belum ada pengukuran.</EmptyState> : <div className="max-h-48 overflow-auto"><table className="w-full text-left text-[11px]"><tbody>{measurements.map((item) => <tr key={item.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900"><td className="py-2 pr-2 text-slate-500">{item.process_stage.replaceAll("_", " ")}</td><td className="py-2 pr-2 font-semibold">{item.parameter}</td><td className="py-2 pr-2 tabular-nums">{formatQuantity(item.measured_value)} {item.unit}</td><td className="py-2 text-right text-slate-400">{dateTimeLabel(item.measured_at)}</td></tr>)}</tbody></table></div>}
          </Panel>
          <Panel title="Evaluasi & keputusan">
            <div className="grid grid-cols-2 gap-2"><Field label="Status"><select className={inputClass} value={evaluation.status} onChange={(event) => setEvaluation({ ...evaluation, status: event.target.value })}>{Object.entries(STATUS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></Field><Field label="Keputusan"><input className={inputClass} value={evaluation.decision} onChange={(event) => setEvaluation({ ...evaluation, decision: event.target.value })} placeholder="Lanjutkan / ulangi / hentikan" /></Field><Field label="Kesimpulan" className="sm:col-span-2"><textarea rows={2} className={inputClass} value={evaluation.conclusion} onChange={(event) => setEvaluation({ ...evaluation, conclusion: event.target.value })} /></Field></div>
            <div className="mt-3 flex justify-end"><button disabled={busy} type="button" className={primaryButton} onClick={() => void saveEvaluation()}>{busy ? "Menyimpan…" : "Simpan evaluasi"}</button></div>
          </Panel>
          {error ? <Notice>{error}</Notice> : null}
        </div>
      </Dialog>}
    </div>
  );
}
