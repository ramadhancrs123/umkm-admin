"use client";

import { useState } from "react";
import { X } from "lucide-react";

export const inputClass =
  "mt-1 min-h-10 w-full min-w-0 max-w-full rounded-xl border border-slate-300 bg-white px-3 py-2 text-sm text-slate-900 outline-none transition placeholder:text-slate-400 focus:border-amber-500 focus:ring-2 focus:ring-amber-100 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:focus:ring-amber-500/15";
export const labelClass = "flex items-center gap-1.5 text-xs font-semibold text-slate-600 dark:text-slate-400";
export const primaryButton =
  "inline-flex min-h-10 items-center justify-center gap-2 rounded-xl bg-amber-600 px-3.5 py-2 text-xs font-bold text-white transition hover:bg-amber-700 disabled:cursor-not-allowed disabled:opacity-50";
export const secondaryButton =
  "inline-flex min-h-10 items-center justify-center gap-2 rounded-xl border border-slate-300 bg-white px-3 py-2 text-xs font-semibold text-slate-700 transition hover:bg-slate-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300 dark:hover:bg-slate-800";
export const dangerButton =
  "inline-flex min-h-9 items-center justify-center gap-2 rounded-xl border border-red-200 px-3 py-2 text-xs font-semibold text-red-700 transition hover:bg-red-50 disabled:opacity-50 dark:border-red-900 dark:text-red-300 dark:hover:bg-red-950/40";

export function Help({ children, label = "Informasi" }: { children: React.ReactNode; label?: string }) {
  const [open, setOpen] = useState(false);
  return (
    <span className="relative inline-flex shrink-0 align-middle">
      <button
        type="button"
        aria-label={label}
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className="inline-flex h-[18px] w-[18px] items-center justify-center rounded-full border border-slate-400 text-[10px] font-extrabold text-slate-500 hover:border-amber-500 hover:text-amber-600 dark:border-slate-600 dark:text-slate-400"
      >!
      </button>
      {open && (
        <span
          role="note"
          className="absolute left-0 top-6 z-50 w-64 max-w-[min(80vw,20rem)] rounded-xl border border-slate-200 bg-white p-3 text-xs font-normal leading-relaxed text-slate-600 shadow-xl dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300"
        >
          {children}
        </span>
      )}
    </span>
  );
}

export function PageIntro({ title, action, children }: {
  title: string; action?: React.ReactNode; children?: React.ReactNode;
}) {
  return (
    <div className="mb-4 flex min-w-0 flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
      <div className="min-w-0">
        <h2 className="text-lg font-bold tracking-tight text-slate-900 dark:text-slate-100 sm:text-xl">{title}</h2>
        {children ? <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">{children}</div> : null}
      </div>
      {action ? <div className="flex w-full min-w-0 flex-wrap gap-2 sm:w-auto sm:shrink-0">{action}</div> : null}
    </div>
  );
}

export function Panel({ title, action, children, className = "" }: {
  title: string; action?: React.ReactNode; children: React.ReactNode; className?: string;
}) {
  return (
    <section className={`min-w-0 rounded-2xl border border-slate-200 bg-white p-3 shadow-sm dark:border-slate-800 dark:bg-slate-950/60 sm:p-4 ${className}`}>
      <div className="mb-3 flex items-center justify-between gap-2">
        <h3 className="text-sm font-bold text-slate-900 dark:text-slate-100">{title}</h3>
        {action}
      </div>
      {children}
    </section>
  );
}

export function Field({ label, help, children, className = "" }: {
  label: string; help?: React.ReactNode; children: React.ReactNode; className?: string;
}) {
  return (
    <label className={`block min-w-0 ${className}`}>
      <span className={labelClass}>{label}{help ? <Help>{help}</Help> : null}</span>
      {children}
    </label>
  );
}

export function StatusBadge({ value, labels = {} }: { value: string; labels?: Record<string, string> }) {
  const positive = ["APPROVED", "RELEASED", "AVAILABLE", "PASS", "COMPLETED", "RECEIVED"].includes(value);
  const warning = ["DRAFT", "IN_PROGRESS", "IN_TRANSIT", "COMPLETED_PENDING_QC", "QUALITY_HOLD", "WARN"].includes(value);
  const tone = positive
    ? "bg-emerald-50 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300"
    : warning
      ? "bg-amber-50 text-amber-700 dark:bg-amber-950/40 dark:text-amber-300"
      : value === "FAIL" || value === "REJECTED" || value === "CANCELLED"
        ? "bg-red-50 text-red-700 dark:bg-red-950/40 dark:text-red-300"
        : "bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300";
  return <span className={`inline-flex whitespace-nowrap rounded-full px-2.5 py-1 text-[10px] font-bold ${tone}`}>{labels[value] ?? value.replaceAll("_", " ")}</span>;
}

export function Notice({ kind = "error", children }: { kind?: "error" | "success" | "info"; children: React.ReactNode }) {
  const tone = kind === "success"
    ? "border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-200"
    : kind === "info"
      ? "border-sky-200 bg-sky-50 text-sky-800 dark:border-sky-900 dark:bg-sky-950/30 dark:text-sky-200"
      : "border-red-200 bg-red-50 text-red-800 dark:border-red-900 dark:bg-red-950/30 dark:text-red-200";
  return <div role="status" className={`rounded-xl border px-3 py-2.5 text-xs leading-relaxed ${tone}`}>{children}</div>;
}

export function Dialog({ title, onClose, children, width = "max-w-2xl" }: {
  title: string; onClose: () => void; children: React.ReactNode; width?: string;
}) {
  return (
    <div className="fixed inset-0 z-[80] flex items-end justify-center bg-slate-950/55 p-0 backdrop-blur-[2px] sm:items-center sm:p-4" role="presentation" onMouseDown={(event) => { if (event.target === event.currentTarget) onClose(); }}>
      <section role="dialog" aria-modal="true" aria-label={title} className={`box-border max-h-[92dvh] w-full min-w-0 ${width} overflow-x-hidden overflow-y-auto overscroll-contain rounded-t-2xl border border-slate-200 bg-white p-4 shadow-2xl dark:border-slate-800 dark:bg-slate-950 sm:rounded-2xl sm:p-5`}>
        <div className="mb-4 flex items-center justify-between gap-3">
          <h3 className="text-base font-bold text-slate-900 dark:text-slate-100">{title}</h3>
          <button type="button" onClick={onClose} aria-label="Tutup" className="rounded-lg p-1.5 text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800"><X className="h-4 w-4" /></button>
        </div>
        {children}
      </section>
    </div>
  );
}

export function EmptyState({ children }: { children: React.ReactNode }) {
  return <div className="rounded-xl border border-dashed border-slate-300 px-4 py-8 text-center text-xs text-slate-500 dark:border-slate-700 dark:text-slate-400">{children}</div>;
}

export function LoadingState() {
  return <div className="rounded-xl border border-slate-200 px-4 py-8 text-center text-xs text-slate-500 dark:border-slate-800 dark:text-slate-400">Memuat data…</div>;
}
