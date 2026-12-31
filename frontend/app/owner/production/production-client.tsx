"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useRouter } from "next/navigation";
import { Plus, RefreshCw, Search, ChevronRight, Factory } from "lucide-react";
import { manufacturingApi, formatQuantity, dateTimeLabel } from "@/lib/manufacturing-client";
import { productionBatchLabel } from "@/lib/production-batch-label";
import { Dialog, EmptyState, Field, inputClass, LoadingState, Notice, PageIntro, Panel, primaryButton, secondaryButton, StatusBadge } from "@/components/manufacturing/ui";

type Recipe = { id:number; product_name:string; name:string; version:number; basis_material_name:string; basis_unit_code:string; status:string; is_active:boolean };
type Experiment = { id:number; code:string; status:string };
type Batch = { id:number; batch_code:string; recipe_name:string; recipe_version:number; product_name:string; status:string; planned_basis_quantity:string; planned_basis_unit_code:string; created_at:string };

function defaultBatchQuantity(unitCode:string):string {
  return ["g","gram","ml","milliliter","millilitre"].includes(unitCode.toLowerCase()) ? "3000" : "3";
}

const STATUS:Record<string,string> = {
  DRAFT:"Draf", IN_PROGRESS:"Berjalan", COMPLETED_PENDING_QC:"Menunggu QC",
  QUALITY_HOLD:"Tahan mutu", RELEASED:"Dirilis", AVAILABLE_FOR_PACKAGING:"Stok curah tersedia",
  PARTIALLY_PACKAGED:"Sebagian dikemas", PACKAGED:"Selesai dikemas",
  REJECTED:"Ditolak", CANCELLED:"Dibatalkan",
};
const FILTERS = [
  ["ALL","Semua"],["DRAFT","Draf"],["IN_PROGRESS","Berjalan"],
  ["QC_PENDING","Menunggu QC"],["QUALITY_HOLD","Tahan mutu"],
  ["AVAILABLE_FOR_PACKAGING","Stok curah tersedia"],["CANCELLED","Dibatalkan"],
] as const;

export function ProductionClient() {
  const router=useRouter();
  const [recipes,setRecipes]=useState<Recipe[]>([]);
  const [experiments,setExperiments]=useState<Experiment[]>([]);
  const [batches,setBatches]=useState<Batch[]>([]);
  const [loading,setLoading]=useState(true);
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  const [notice,setNotice]=useState("");
  const [createOpen,setCreateOpen]=useState(false);
  const [filter,setFilter]=useState("ALL");
  const [search,setSearch]=useState("");
  const [form,setForm]=useState({recipe_id:"",planned_basis_quantity:"3",experiment_id:"",notes:""});

  const load=useCallback(async()=>{
    setError("");
    try {
      const [recipeRows,expRows,batchRows]=await Promise.all([
        manufacturingApi<Recipe[]>("manufacturing/recipes"),
        manufacturingApi<Experiment[]>("production/experiments"),
        manufacturingApi<Batch[]>("manufacturing/batches"),
      ]);
      const approved=recipeRows.filter(x=>x.is_active&&x.status==="APPROVED");
      setRecipes(approved);setExperiments(expRows);setBatches(batchRows);
      setForm(current=>{
        const stillValid=approved.some(x=>String(x.id)===current.recipe_id);
        const nextRecipe=approved.find(x=>String(x.id)===(stillValid?current.recipe_id:String(approved[0]?.id??"")));
        return {
          ...current,
          recipe_id:stillValid?current.recipe_id:String(approved[0]?.id??""),
          planned_basis_quantity:stillValid?current.planned_basis_quantity:(nextRecipe?defaultBatchQuantity(nextRecipe.basis_unit_code):"3"),
        };
      });
    } catch(err){setError(err instanceof Error?err.message:"Data produksi gagal dimuat.");}
    finally{setLoading(false);}
  },[]);
  // eslint-disable-next-line react-hooks/set-state-in-effect
  useEffect(()=>{void load();},[load]);

  const selectedRecipe=recipes.find(x=>String(x.id)===form.recipe_id);
  const filtered=useMemo(()=>{
    const q=search.trim().toLocaleLowerCase("id-ID");
    return batches.filter(row=>{
      const statusOK=filter==="ALL" ||
        (filter==="QC_PENDING" ? ["COMPLETED_PENDING_QC","READY_FOR_QC"].includes(row.status) :
          row.status===filter || (filter==="AVAILABLE_FOR_PACKAGING"&&["RELEASED","PARTIALLY_PACKAGED"].includes(row.status)));
      const searchOK=!q||[row.batch_code,row.product_name,row.recipe_name].some(x=>x.toLocaleLowerCase("id-ID").includes(q));
      return statusOK&&searchOK;
    });
  },[batches,filter,search]);
  const counts={
    draft:batches.filter(x=>x.status==="DRAFT").length,
    running:batches.filter(x=>x.status==="IN_PROGRESS").length,
    qc:batches.filter(x=>x.status==="COMPLETED_PENDING_QC"||x.status==="QUALITY_HOLD").length,
    available:batches.filter(x=>["AVAILABLE_FOR_PACKAGING","RELEASED","PARTIALLY_PACKAGED"].includes(x.status)).length,
  };

  const createBatch=async(event:React.FormEvent<HTMLFormElement>)=>{
    event.preventDefault();setBusy(true);setError("");setNotice("");
    if(!selectedRecipe){setError("Pilih resep yang sudah disetujui.");setBusy(false);return;}
    try{
      const result=await manufacturingApi<{id:number}>("manufacturing/batches","POST",{
        recipe_id:selectedRecipe.id,planned_basis_quantity:form.planned_basis_quantity,
        planned_basis_unit_code:selectedRecipe.basis_unit_code,
        experiment_id:form.experiment_id?Number(form.experiment_id):null,notes:form.notes,
      });
      setCreateOpen(false);setForm(current=>({...current,notes:""}));
      setNotice("Rencana batch dibuat. Periksa ketersediaan bahan sebelum memulai.");
      await load();router.push("/owner/production/"+result.id);
    }catch(err){setError(err instanceof Error?err.message:"Rencana produksi gagal dibuat.");}
    finally{setBusy(false);}
  };

  return <div className="min-w-0">
    <PageIntro title="Produksi Batch" action={<>
      <button type="button" className={secondaryButton} onClick={()=>void load()} aria-label="Muat ulang"><RefreshCw className="h-3.5 w-3.5"/></button>
      <button type="button" className={primaryButton} onClick={()=>setCreateOpen(true)}><Plus className="h-4 w-4"/> Rencana produksi</button>
    </>}>Dari resep disetujui sampai produk curah siap dikemas.</PageIntro>
    {error?<div className="mb-3"><Notice>{error}</Notice></div>:null}
    {notice?<div className="mb-3"><Notice kind="success">{notice}</Notice></div>:null}
    <div className="mb-4 grid grid-cols-2 gap-2 sm:grid-cols-4">
      {[{label:"Draf",value:counts.draft},{label:"Berjalan",value:counts.running},{label:"Menunggu QC",value:counts.qc},{label:"Tersedia",value:counts.available}].map(x=>
        <div key={x.label} className="rounded-xl border border-slate-200 bg-white p-3 dark:border-slate-800 dark:bg-slate-950/50">
          <p className="text-[10px] text-slate-500">{x.label}</p><p className="mt-1 text-xl font-bold tabular-nums">{x.value}</p>
        </div>)}
    </div>
    <Panel title="Daftar batch">
      <div className="mb-3 space-y-2">
        <div className="relative"><Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-400"/>
          <input className={inputClass+" pl-9"} value={search} onChange={e=>setSearch(e.target.value)} placeholder="Cari nomor batch, produk, atau resep…" aria-label="Cari batch"/>
        </div>
        <div className="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-1">
          {FILTERS.map(([value,label])=>{
            const active=filter===value;
            const count=value==="ALL"?batches.length:batches.filter(x=>
              (value==="QC_PENDING"?["COMPLETED_PENDING_QC","READY_FOR_QC"].includes(x.status):x.status===value) ||
              (value==="AVAILABLE_FOR_PACKAGING"&&["RELEASED","PARTIALLY_PACKAGED"].includes(x.status))
            ).length;
            return <button key={value} type="button" onClick={()=>setFilter(value)}
              className={(active?"border-amber-600 bg-amber-600 text-white":"border-slate-200 bg-white text-slate-600 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300")+" inline-flex min-h-9 shrink-0 items-center gap-1.5 rounded-full border px-3 text-[11px] font-semibold"}>
              {label}<span className={active?"rounded-full bg-white/20 px-1.5":"rounded-full bg-slate-100 px-1.5 dark:bg-slate-800"}>{count}</span>
            </button>;
          })}
        </div>
      </div>
      {loading?<LoadingState/>:filtered.length===0?<EmptyState>{batches.length===0?"Belum ada batch produksi. Buat rencana dari resep yang telah disetujui.":"Tidak ada batch yang cocok dengan filter atau pencarian."}</EmptyState>:
        <div className="overflow-x-auto"><table className="w-full min-w-[680px] text-left text-xs">
          <thead><tr className="border-b border-slate-200 text-[10px] uppercase tracking-wide text-slate-400 dark:border-slate-800">
            <th className="pb-2">Batch / Produk</th><th className="pb-2">Rencana basis</th><th className="pb-2">Status</th><th className="pb-2">Dibuat</th><th className="pb-2 text-right">Detail</th>
          </tr></thead>
          <tbody>{filtered.map(row=><tr key={row.id} className="border-b border-slate-100 last:border-0 dark:border-slate-900">
            <td className="py-3 pr-3"><p className="font-bold tracking-tight">{productionBatchLabel(row.batch_code,row.id,row.created_at)}</p><p className="mt-0.5 text-slate-600 dark:text-slate-300">{row.product_name}</p><p className="text-[10px] text-slate-400">{row.recipe_name} · v{row.recipe_version}</p></td>
            <td className="py-3 tabular-nums">{formatQuantity(row.planned_basis_quantity)} {row.planned_basis_unit_code}</td>
            <td className="py-3"><StatusBadge value={row.status} labels={STATUS}/></td>
            <td className="whitespace-nowrap py-3 text-slate-500">{dateTimeLabel(row.created_at)}</td>
            <td className="py-3 text-right"><button type="button" onClick={()=>router.push("/owner/production/"+row.id)} className={secondaryButton+" min-h-8 px-2"}>Buka <ChevronRight className="h-3.5 w-3.5"/></button></td>
          </tr>)}</tbody>
        </table></div>}
    </Panel>
    {createOpen?<Dialog title="Rencana produksi" onClose={()=>setCreateOpen(false)}>
      <form onSubmit={createBatch} className="space-y-3">
        <Field label="Resep disetujui"><select required className={inputClass} value={form.recipe_id} onChange={e=>{
          const next=recipes.find(x=>String(x.id)===e.target.value);
          setForm({...form,recipe_id:e.target.value,planned_basis_quantity:next?defaultBatchQuantity(next.basis_unit_code):"3"});
        }}>
          <option value="">Pilih resep</option>{recipes.map(row=><option key={row.id} value={row.id}>{row.product_name} · {row.name} v{row.version}</option>)}
        </select></Field>
        <Field label={"Jumlah basis "+(selectedRecipe?"("+selectedRecipe.basis_material_name+" · "+selectedRecipe.basis_unit_code+")":"")} help="Draf tidak mengurangi stok. Kebutuhan bahan akan dikeluarkan saat produksi dimulai.">
          <input required type="number" min="0.000001" step="any" className={inputClass} value={form.planned_basis_quantity} onChange={e=>setForm({...form,planned_basis_quantity:e.target.value})}/>
        </Field>
        <Field label="Tautkan eksperimen"><select className={inputClass} value={form.experiment_id} onChange={e=>setForm({...form,experiment_id:e.target.value})}>
          <option value="">Tanpa eksperimen</option>{experiments.map(row=><option key={row.id} value={row.id}>{row.code} · {row.status}</option>)}
        </select></Field>
        <Field label="Catatan rencana"><textarea rows={2} className={inputClass} value={form.notes} onChange={e=>setForm({...form,notes:e.target.value})}/></Field>
        <div className="flex justify-end gap-2"><button type="button" className={secondaryButton} onClick={()=>setCreateOpen(false)}>Batal</button><button disabled={busy||recipes.length===0} className={primaryButton}>{busy?"Menyimpan…":"Buat rencana"}</button></div>
        {recipes.length===0?<Notice kind="info">Belum ada resep disetujui. Selesaikan BOM dan persetujuan resep terlebih dahulu.</Notice>:null}
      </form>
    </Dialog>:null}
    <div className="mt-3 flex items-start gap-2 rounded-xl bg-slate-50 p-3 text-[11px] leading-relaxed text-slate-500 dark:bg-slate-900/60">
      <Factory className="mt-0.5 h-4 w-4 shrink-0 text-amber-600"/><p>Nomor batch menggunakan urutan dan tanggal pembuatan. Buka detail untuk memeriksa stok, biaya bahan, dan mencatat tiap tahap proses.</p>
    </div>
  </div>;
}
