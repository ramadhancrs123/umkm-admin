"use client";

import { useCallback, useEffect, useState } from "react";
import { ArrowLeftRight, Plus, RefreshCw, Send, PackageCheck, Trash2 } from "lucide-react";
import { manufacturingApi, formatQuantity, dateTimeLabel } from "@/lib/manufacturing-client";
import { Dialog, EmptyState, Field, inputClass, LoadingState, Notice, PageIntro, Panel, primaryButton, secondaryButton, StatusBadge } from "@/components/manufacturing/ui";

type Outlet = { id: number; name: string; is_active?: boolean };
type CurrentOutlet = { id: number; name: string };
type MaterialLot = { id: number; lot_code: string; material_id: number; material_name: string; unit_code: string; on_hand_qty: string; supplier_name: string; expires_at: string | null };
type BulkLot = { id: number; lot_code: string; product_name: string; available_grams: string; status: string };
type FinishedLot = { id: number; lot_code: string; product_id: number; packaged_business_product_id: number; product_name: string; batch_code: string; available_qty: number; status: string };
type DestinationProduct = { id: number; sku: string; name: string; business_product_id: number; stock: number; unit: string };
type Transfer = { id: number; transfer_code: string; source_outlet_id: number; source_outlet_name: string; destination_outlet_id: number; destination_outlet_name: string; status: string; note: string; created_at: string; shipped_at: string | null; received_at: string | null };
type TransferLine = { id: number; item_type: string; material_lot_id: number | null; bulk_lot_id: number | null; finished_goods_lot_id: number | null; destination_product_id: number | null; destination_product_name: string; source_lot_code: string; material_name: string; unit_code: string; planned_qty: string; received_qty: string; damaged_qty: string; short_qty: string; received_note: string };
type TransferDetail = { transfer: Transfer; items: TransferLine[] };
type ReceiptForm = { transfer_item_id: number; received_qty: string; damaged_qty: string; note: string };
type DraftLine = { item_type: "MATERIAL" | "BULK" | "FINISHED_GOOD"; lot_id: string; destination_product_id: string; quantity: string };
const TRANSFER_STATUS: Record<string, string> = { DRAFT: "Draf", IN_TRANSIT: "Dalam perjalanan", RECEIVED: "Diterima", PARTIALLY_RECEIVED: "Diterima sebagian", CANCELLED: "Dibatalkan" };
const TYPE_LABEL: Record<string, string> = { MATERIAL: "Bahan baku", BULK: "Produk curah", FINISHED_GOOD: "Barang jadi" };

export function TransfersClient() {
  const [rows, setRows] = useState<Transfer[]>([]);
  const [outlets, setOutlets] = useState<Outlet[]>([]);
  const [materialLots, setMaterialLots] = useState<MaterialLot[]>([]);
  const [bulkLots, setBulkLots] = useState<BulkLot[]>([]);
  const [finishedLots, setFinishedLots] = useState<FinishedLot[]>([]);
  const [destinationProducts, setDestinationProducts] = useState<DestinationProduct[]>([]);
  const [currentOutlet, setCurrentOutlet] = useState<CurrentOutlet | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [selected, setSelected] = useState<TransferDetail | null>(null);
  const [form, setForm] = useState({ destination_outlet_id: "", note: "" });
  const [draftLines, setDraftLines] = useState<DraftLine[]>([{ item_type: "BULK", lot_id: "", destination_product_id: "", quantity: "" }]);
  const [receipts, setReceipts] = useState<ReceiptForm[]>([]);

  const load = useCallback(async () => {
    setError("");
    try {
      const [transferRows, outletRows, materialRows, bulkRows, finishedRows, outlet] = await Promise.all([
        manufacturingApi<Transfer[]>("manufacturing/transfers"),
        manufacturingApi<Outlet[]>("outlets"),
        manufacturingApi<MaterialLot[]>("manufacturing/material-lots"),
        manufacturingApi<BulkLot[]>("manufacturing/bulk-lots"),
        manufacturingApi<FinishedLot[]>("pos/finished-goods-lots"),
        manufacturingApi<CurrentOutlet>("my/outlet"),
      ]);
      setRows(transferRows); setOutlets(outletRows.filter((row) => row.is_active !== false));
      setMaterialLots(materialRows); setBulkLots(bulkRows); setFinishedLots(finishedRows); setCurrentOutlet(outlet);
      setForm((current) => ({ ...current, destination_outlet_id: current.destination_outlet_id || String(outletRows.find((row) => row.id !== outlet.id && row.is_active !== false)?.id ?? "") }));
    } catch (err) { setError(err instanceof Error ? err.message : "Data transfer gagal dimuat."); }
    finally { setLoading(false); }
  }, []);
  // Fetch data after mount; state updates occur only after the network request resolves.
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(() => { void load(); }, [load]);

  const loadDestinationProducts = async (outletID: string) => {
    if (!outletID) { setDestinationProducts([]); return; }
    try {
      const result = await manufacturingApi<DestinationProduct[]>(`manufacturing/outlets/${outletID}/packaged-products`);
      setDestinationProducts(result);
    } catch (err) {
      setDestinationProducts([]);
      setError(err instanceof Error ? err.message : "Produk outlet tujuan gagal dimuat.");
    }
  };

  const createTransfer = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setBusy(true); setError(""); setNotice("");
    if (!draftLines.length || draftLines.some((line) => !line.lot_id || Number(line.quantity) <= 0 || (line.item_type === "FINISHED_GOOD" && !line.destination_product_id))) {
      setError("Lengkapi lot, jumlah, dan produk tujuan untuk setiap barang."); setBusy(false); return;
    }
    for (const line of draftLines) {
      const quantity = Number(line.quantity);
      const available = line.item_type === "MATERIAL"
        ? Number(materialLots.find((row) => String(row.id) === line.lot_id)?.on_hand_qty ?? 0)
        : line.item_type === "BULK"
          ? Number(bulkLots.find((row) => String(row.id) === line.lot_id)?.available_grams ?? 0)
          : Number(finishedLots.find((row) => String(row.id) === line.lot_id)?.available_qty ?? 0);
      if (quantity > available) {
        setError(`Jumlah ${selectedLotLabel(line)} melebihi stok lot yang tersedia (${formatQuantity(available)}).`);
        setBusy(false); return;
      }
      if (line.item_type === "FINISHED_GOOD" && !Number.isInteger(quantity)) {
        setError("Jumlah barang jadi harus berupa bilangan bulat."); setBusy(false); return;
      }
    }
    const payload = draftLines.map((line) => ({
      item_type: line.item_type,
      material_lot_id: line.item_type === "MATERIAL" ? Number(line.lot_id) : 0,
      bulk_lot_id: line.item_type === "BULK" ? Number(line.lot_id) : 0,
      finished_goods_lot_id: line.item_type === "FINISHED_GOOD" ? Number(line.lot_id) : 0,
      destination_product_id: line.item_type === "FINISHED_GOOD" ? Number(line.destination_product_id) : 0,
      quantity: line.quantity,
    }));
    try {
      await manufacturingApi("manufacturing/transfers", "POST", {
        destination_outlet_id: Number(form.destination_outlet_id), note: form.note, items: payload,
      });
      setNotice("Draft perpindahan stok dibuat. Stok baru berkurang setelah dikirim."); setCreateOpen(false);
      setForm((current) => ({ ...current, note: "" }));
      setDraftLines([{ item_type: "BULK", lot_id: "", destination_product_id: "", quantity: "" }]);
      await load();
    } catch (err) { setError(err instanceof Error ? err.message : "Transfer gagal dibuat."); }
    finally { setBusy(false); }
  };

  const openTransfer = async (id: number) => {
    setBusy(true); setError("");
    try {
      const detail = await manufacturingApi<TransferDetail>(`manufacturing/transfers/${id}`);
      setSelected(detail);
      setReceipts(detail.items.map((item) => ({ transfer_item_id: item.id, received_qty: item.planned_qty, damaged_qty: "0", note: "" })));
    } catch (err) { setError(err instanceof Error ? err.message : "Rincian transfer gagal dimuat."); }
    finally { setBusy(false); }
  };

  const shipTransfer = async () => {
    if (!selected) return;
    setBusy(true); setError("");
    try {
      await manufacturingApi(`manufacturing/transfers/${selected.transfer.id}/ship`, "PUT", {});
      setNotice("Barang telah dikirim. Outlet tujuan dapat mencatat penerimaan."); setSelected(null); await load();
    } catch (err) { setError(err instanceof Error ? err.message : "Transfer gagal dikirim."); }
    finally { setBusy(false); }
  };

  const receiveTransfer = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault(); if (!selected) return;
    setBusy(true); setError("");
    try {
      await manufacturingApi(`manufacturing/transfers/${selected.transfer.id}/receive`, "PUT", { items: receipts });
      setNotice("Penerimaan dicatat. Barang rusak masuk karantina dan jumlah kurang tersimpan sebagai selisih."); setSelected(null); await load();
    } catch (err) { setError(err instanceof Error ? err.message : "Penerimaan transfer gagal dicatat."); }
    finally { setBusy(false); }
  };

  const updateReceipt = (itemID: number, patch: Partial<ReceiptForm>) => setReceipts((items) => items.map((row) => row.transfer_item_id === itemID ? { ...row, ...patch } : row));
  const updateDraftLine = (index: number, patch: Partial<DraftLine>) => setDraftLines((items) => items.map((row, i) => i === index ? { ...row, ...patch } : row));
  const destinationOptions = outlets.filter((row) => row.id !== currentOutlet?.id);
  const materialOptions = materialLots.filter((row) => Number(row.on_hand_qty) > 0);
  const bulkOptions = bulkLots.filter((row) => row.status === "AVAILABLE" && Number(row.available_grams) > 0);
  const finishedOptions = finishedLots.filter((row) => row.status === "AVAILABLE" && row.available_qty > 0);

  const selectedLotLabel = (line: DraftLine) => {
    if (line.item_type === "MATERIAL") return materialLots.find((row) => String(row.id) === line.lot_id)?.material_name ?? "";
    if (line.item_type === "BULK") return bulkLots.find((row) => String(row.id) === line.lot_id)?.product_name ?? "";
    return finishedLots.find((row) => String(row.id) === line.lot_id)?.product_name ?? "";
  };

  return (
    <div>
      <PageIntro title="Transfer Antar Outlet" action={<><button type="button" className={secondaryButton} onClick={() => void load()} aria-label="Muat ulang"><RefreshCw className="h-3.5 w-3.5" /></button><button type="button" className={primaryButton} onClick={() => { setCreateOpen(true); void loadDestinationProducts(form.destination_outlet_id); }}><Plus className="h-4 w-4" /> Transfer baru</button></>}>
        Perpindahan bahan baku, produk curah, dan barang jadi.
      </PageIntro>
      {error ? <div className="mb-3"><Notice>{error}</Notice></div> : null}{notice ? <div className="mb-3"><Notice kind="success">{notice}</Notice></div> : null}
      <div className="mb-3 grid grid-cols-2 gap-2 sm:grid-cols-3">{[{ label: "Draf", count: rows.filter((row) => row.status === "DRAFT").length }, { label: "Dikirim", count: rows.filter((row) => row.status === "IN_TRANSIT").length }, { label: "Diterima", count: rows.filter((row) => ["RECEIVED", "PARTIALLY_RECEIVED"].includes(row.status)).length }].map((item) => <div key={item.label} className="rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50"><p className="text-[10px] text-slate-500">{item.label}</p><p className="mt-1 text-xl font-bold tabular-nums">{item.count}</p></div>)}</div>
      <Panel title="Riwayat perpindahan">
        {loading ? <LoadingState /> : rows.length === 0 ? <EmptyState>Belum ada perpindahan stok antar outlet.</EmptyState> : <div className="divide-y divide-slate-100 dark:divide-slate-900">{rows.map((row) => <div key={row.id} className="flex items-center justify-between gap-3 py-3"><div className="min-w-0"><div className="flex flex-wrap items-center gap-2"><p className="text-xs font-bold">{row.transfer_code}</p><StatusBadge value={row.status} labels={TRANSFER_STATUS} /></div><p className="mt-1 text-[11px] text-slate-600 dark:text-slate-300">{row.source_outlet_name} <span className="mx-1 text-slate-400">→</span> {row.destination_outlet_name}</p><p className="mt-1 text-[10px] text-slate-400">{dateTimeLabel(row.created_at)}</p></div><button type="button" disabled={busy} onClick={() => void openTransfer(row.id)} className={`${secondaryButton} min-h-8 shrink-0 px-2`}>Rincian</button></div>)}</div>}
      </Panel>
      <div className="mt-3 rounded-xl border border-slate-200 bg-slate-50 p-3 text-[11px] text-slate-500 dark:border-slate-800 dark:bg-slate-900/60"><p className="flex items-center gap-1.5 font-semibold text-slate-700 dark:text-slate-300"><ArrowLeftRight className="h-3.5 w-3.5" /> Alur transfer</p><p className="mt-1">Outlet asal membuat draf dan mengirim. Outlet tujuan memeriksa jumlah baik, rusak, dan kurang sebelum mencatat penerimaan.</p></div>

      {createOpen && <Dialog title="Transfer stok" onClose={() => setCreateOpen(false)} width="max-w-3xl"><form onSubmit={createTransfer} className="space-y-3">
        <Field label="Outlet tujuan"><select required className={inputClass} value={form.destination_outlet_id} onChange={(event) => { setForm({ ...form, destination_outlet_id: event.target.value }); setDraftLines((items) => items.map((line) => ({ ...line, destination_product_id: "" }))); void loadDestinationProducts(event.target.value); }}><option value="">Pilih outlet</option>{destinationOptions.map((row) => <option key={row.id} value={row.id}>{row.name}</option>)}</select></Field>
        <div className="space-y-2">{draftLines.map((line, index) => {
          const materialLot = materialLots.find((row) => String(row.id) === line.lot_id);
          const finishedLot = finishedLots.find((row) => String(row.id) === line.lot_id);
          const unit = line.item_type === "MATERIAL" ? materialLot?.unit_code ?? "satuan" : line.item_type === "BULK" ? "g" : "pcs";
          const matchingProducts = destinationProducts.filter((row) => row.business_product_id === finishedLot?.packaged_business_product_id);
          return <div key={index} className="rounded-xl border border-slate-200 p-3 dark:border-slate-800">
            <div className="mb-2 flex items-center justify-between"><span className="text-xs font-bold">Barang {index + 1}</span><button type="button" aria-label="Hapus barang" disabled={draftLines.length === 1} onClick={() => setDraftLines((items) => items.filter((_, i) => i !== index))} className="rounded-lg p-1.5 text-slate-400 hover:bg-red-50 hover:text-red-600 disabled:opacity-30 dark:hover:bg-red-950/30"><Trash2 className="h-3.5 w-3.5" /></button></div>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2"><Field label="Jenis barang"><select className={inputClass} value={line.item_type} onChange={(event) => updateDraftLine(index, { item_type: event.target.value as DraftLine["item_type"], lot_id: "", destination_product_id: "", quantity: "" })}><option value="MATERIAL">Bahan baku</option><option value="BULK">Produk curah</option><option value="FINISHED_GOOD">Barang jadi</option></select></Field><Field label="Jumlah"><input required type="number" min="0.001" step={line.item_type === "FINISHED_GOOD" ? "1" : "any"} className={inputClass} value={line.quantity} onChange={(event) => updateDraftLine(index, { quantity: event.target.value })} /></Field></div>
            <Field label={line.item_type === "MATERIAL" ? "Lot bahan baku" : line.item_type === "BULK" ? "Lot produk curah" : "Lot barang jadi"}>
              <select required className={inputClass} value={line.lot_id} onChange={(event) => updateDraftLine(index, { lot_id: event.target.value, destination_product_id: "" })}>
                <option value="">Pilih lot</option>
                {line.item_type === "MATERIAL" ? materialOptions.map((row) => <option key={row.id} value={row.id}>{row.material_name} · {row.lot_code} · {formatQuantity(row.on_hand_qty)} {row.unit_code}</option>) : null}
                {line.item_type === "BULK" ? bulkOptions.map((row) => <option key={row.id} value={row.id}>{row.product_name} · {row.lot_code} · {formatQuantity(row.available_grams)} g</option>) : null}
                {line.item_type === "FINISHED_GOOD" ? finishedOptions.map((row) => <option key={row.id} value={row.id}>{row.product_name} · {row.lot_code} · {row.available_qty} pcs</option>) : null}
              </select>
            </Field>
            {line.item_type === "FINISHED_GOOD" ? <Field label="Produk POS di outlet tujuan"><select required className={inputClass} value={line.destination_product_id} onChange={(event) => updateDraftLine(index, { destination_product_id: event.target.value })}><option value="">Pilih produk tujuan</option>{matchingProducts.map((row) => <option key={row.id} value={row.id}>{row.name} · {row.sku}</option>)}</select>{finishedLot && matchingProducts.length === 0 ? <span className="mt-1 block text-[10px] text-amber-600">Produk varian ini belum tersedia di outlet tujuan.</span> : null}</Field> : null}
            {line.lot_id ? <p className="mt-1 text-[10px] text-slate-500">{selectedLotLabel(line)} · satuan {unit}</p> : null}
          </div>;
        })}</div>
        <button type="button" className={secondaryButton} onClick={() => setDraftLines((items) => [...items, { item_type: "BULK", lot_id: "", destination_product_id: "", quantity: "" }])}><Plus className="h-3.5 w-3.5" /> Tambah barang</button>
        <Field label="Catatan"><input className={inputClass} value={form.note} onChange={(event) => setForm({ ...form, note: event.target.value })} /></Field>
        <div className="flex justify-end gap-2"><button type="button" className={secondaryButton} onClick={() => setCreateOpen(false)}>Batal</button><button disabled={busy || !destinationOptions.length} className={primaryButton}>Buat draf transfer</button></div>
        {!destinationOptions.length ? <Notice kind="info">Belum tersedia outlet tujuan lain dalam bisnis ini.</Notice> : null}
      </form></Dialog>}

      {selected && <Dialog title={`Transfer ${selected.transfer.transfer_code}`} onClose={() => setSelected(null)} width="max-w-2xl"><div className="space-y-3"><div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-slate-50 p-3 dark:bg-slate-900"><div><p className="text-xs font-bold">{selected.transfer.source_outlet_name} → {selected.transfer.destination_outlet_name}</p><p className="mt-1 text-[10px] text-slate-400">{dateTimeLabel(selected.transfer.created_at)}</p></div><StatusBadge value={selected.transfer.status} labels={TRANSFER_STATUS} /></div>
        {selected.transfer.status === "DRAFT" && selected.transfer.source_outlet_id === currentOutlet?.id ? <><Panel title="Barang yang dikirim">{selected.items.map((item) => <div key={item.id} className="flex justify-between gap-2 border-b border-slate-100 py-2 text-xs last:border-0 dark:border-slate-900"><span><span className="font-semibold">{item.material_name || item.destination_product_name || item.source_lot_code}</span><span className="block text-[10px] text-slate-500">{TYPE_LABEL[item.item_type] ?? item.item_type} · Lot {item.source_lot_code}</span></span><span className="font-bold tabular-nums">{formatQuantity(item.planned_qty)} {item.unit_code}</span></div>)}</Panel><button type="button" disabled={busy} onClick={() => void shipTransfer()} className={primaryButton}><Send className="h-3.5 w-3.5" /> Kirim barang</button></> : null}
        {selected.transfer.status === "IN_TRANSIT" && selected.transfer.destination_outlet_id === currentOutlet?.id ? <Panel title="Pemeriksaan penerimaan"><form onSubmit={receiveTransfer} className="space-y-3">{selected.items.map((item) => { const receipt = receipts.find((row) => row.transfer_item_id === item.id); if (!receipt) return null; return <div key={item.id} className="rounded-xl border border-slate-200 p-3 dark:border-slate-800"><div className="mb-2 flex items-start justify-between gap-2"><div><p className="text-xs font-semibold">{item.material_name || item.destination_product_name || item.source_lot_code}</p><p className="text-[10px] text-slate-400">{TYPE_LABEL[item.item_type] ?? item.item_type} · Rencana {formatQuantity(item.planned_qty)} {item.unit_code}</p></div><span className="text-[10px] font-bold text-slate-500">{item.source_lot_code}</span></div><div className="grid grid-cols-1 gap-2 sm:grid-cols-2"><Field label={`Jumlah baik (${item.unit_code})`}><input type="number" min="0" step={item.item_type === "FINISHED_GOOD" ? "1" : "any"} className={inputClass} value={receipt.received_qty} onChange={(event) => updateReceipt(item.id, { received_qty: event.target.value })} /></Field><Field label={`Jumlah rusak (${item.unit_code})`}><input type="number" min="0" step={item.item_type === "FINISHED_GOOD" ? "1" : "any"} className={inputClass} value={receipt.damaged_qty} onChange={(event) => updateReceipt(item.id, { damaged_qty: event.target.value })} /></Field><Field label="Catatan selisih" className="sm:col-span-2"><input className={inputClass} value={receipt.note} onChange={(event) => updateReceipt(item.id, { note: event.target.value })} placeholder="Wajib bila ada barang rusak atau kurang" /></Field></div></div>; })}<button disabled={busy} className={primaryButton}><PackageCheck className="h-3.5 w-3.5" /> Catat penerimaan</button></form></Panel> : null}
        {!["DRAFT", "IN_TRANSIT"].includes(selected.transfer.status) ? <Panel title="Hasil penerimaan">{selected.items.map((item) => <div key={item.id} className="flex items-center justify-between gap-2 border-b border-slate-100 py-2 text-xs last:border-0 dark:border-slate-900"><div><p className="font-semibold">{item.material_name || item.destination_product_name || item.source_lot_code}</p><p className="text-[10px] text-slate-500">Baik {formatQuantity(item.received_qty)} · Rusak {formatQuantity(item.damaged_qty)} · Kurang {formatQuantity(item.short_qty)} {item.unit_code}</p></div><StatusBadge value={Number(item.damaged_qty) > 0 || Number(item.short_qty) > 0 ? "WARN" : "PASS"} labels={{ WARN: "Ada selisih", PASS: "Sesuai" }} /></div>)}</Panel> : null}
        {selected.transfer.status === "DRAFT" && selected.transfer.source_outlet_id !== currentOutlet?.id ? <Notice kind="info">Draf ini hanya dapat dikirim dari outlet asal.</Notice> : null}
        {selected.transfer.status === "IN_TRANSIT" && selected.transfer.destination_outlet_id !== currentOutlet?.id ? <Notice kind="info">Penerimaan hanya dapat dicatat oleh outlet tujuan.</Notice> : null}
        {error ? <Notice>{error}</Notice> : null}
      </div></Dialog>}
    </div>
  );
}
