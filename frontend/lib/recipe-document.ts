export type RecipeDocumentItem = {
  material_id: number;
  material_name: string;
  material_category: string;
  quantity: string;
  unit_code: string;
  base_quantity: string;
  base_unit_code: string;
  stage_code: string;
  note: string;
};

export type RecipeDocument = {
  id: number;
  business_product_id: number;
  product_code: string;
  product_name: string;
  product_category: string;
  name: string;
  version: number;
  basis_material_id: number;
  basis_material_name: string;
  basis_quantity: string;
  basis_unit_code: string;
  basis_quantity_base: string;
  basis_weight_basis: string;
  source_reference: string;
  status: string;
  is_active: boolean;
  instructions: string;
  experiment_code: string;
  created_at: string;
  business: { name: string; address: string; phone: string };
  items: RecipeDocumentItem[];
};

const BASIS_LABELS: Record<string, string> = {
  DRY_SOYBEAN_INPUT: "Kedelai kering",
  COOKED_DRAINED_SOYBEAN: "Kedelai matang dan tiris",
  AFTER_FERMENTATION_MIX: "Campuran setelah fermentasi",
  CUSTOM: "Basis khusus",
};

const STAGE_LABELS: Record<string, string> = {
  PREPARATION: "Persiapan",
  BEFORE_FERMENTATION: "Sebelum fermentasi",
  AFTER_FERMENTATION: "Setelah fermentasi",
  DRYING: "Pengeringan",
  SLICING: "Pengirisan",
  FRYING: "Penggorengan",
  SEASONING: "Pembumbuan",
  PACKAGING: "Pengemasan",
};

export function recipeStageLabel(code: string): string {
  return STAGE_LABELS[code] ?? code.replaceAll("_", " ").toLocaleLowerCase("id-ID");
}

export function recipeBasisLabel(code: string): string {
  return BASIS_LABELS[code] ?? "Basis khusus";
}

function escapeHtml(value: unknown): string {
  return String(value ?? "").replace(/[&<>"']/g, (character) => {
    const entities: Record<string, string> = {
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    };
    return entities[character];
  });
}

function quantity(value: string): string {
  const parsed = Number(value);
  if (!Number.isFinite(parsed)) return escapeHtml(value);
  return new Intl.NumberFormat("id-ID", { maximumFractionDigits: 3 }).format(parsed);
}

function processSteps(value: string): string[] {
  return value.split(/\r?\n/).map((line) => line.trim()).filter(Boolean)
    .map((line) => line.replace(/^\s*(?:\d+[.)]|[-•])\s*/, ""));
}

function documentStyles(): string {
  return [
    ".recipe-document{--ink:#29251f;--muted:#777064;--gold:#a77b37;--line:#e8dfcf;--paper:#fffdf8;color:var(--ink);background:var(--paper);font-family:Inter,Arial,sans-serif;}",
    ".recipe-document *{box-sizing:border-box}.recipe-document .sheet{max-width:820px;margin:0 auto;padding:34px 30px 30px;background:var(--paper);}",
    ".recipe-document .topline{height:4px;background:linear-gradient(90deg,#7d5b2d,#d6b36c,#7d5b2d);margin-bottom:25px}",
    ".recipe-document .eyebrow{font-size:10px;letter-spacing:.24em;text-transform:uppercase;color:var(--gold);font-weight:800}",
    ".recipe-document .brand{font-family:Georgia,serif;font-size:25px;line-height:1.15;font-weight:600;letter-spacing:.01em;margin:8px 0 5px}",
    ".recipe-document .contact{font-size:11px;color:var(--muted);line-height:1.65}",
    ".recipe-document .rule{border:0;border-top:1px solid var(--line);margin:23px 0}",
    ".recipe-document .hero{padding:10px 0 2px}.recipe-document h1{font-family:Georgia,serif;font-size:34px;line-height:1.1;font-weight:500;letter-spacing:-.025em;margin:8px 0 12px}",
    ".recipe-document .subtitle{font-size:12px;color:var(--muted)}.recipe-document .chips{display:flex;flex-wrap:wrap;gap:7px;margin-top:15px}",
    ".recipe-document .chip{border:1px solid var(--line);border-radius:99px;padding:6px 10px;font-size:10px;color:#655943;background:#fffaf0}",
    ".recipe-document .basis{display:grid;grid-template-columns:1fr 1fr;gap:10px;margin:18px 0 4px}",
    ".recipe-document .basis-card{border:1px solid var(--line);border-radius:12px;padding:12px 14px}.recipe-document .kicker{font-size:9px;letter-spacing:.15em;text-transform:uppercase;color:var(--muted);font-weight:800}",
    ".recipe-document .basis-value{font-family:Georgia,serif;font-size:21px;margin-top:5px}.recipe-document h2{font-family:Georgia,serif;font-size:21px;font-weight:500;margin:0 0 13px}",
    ".recipe-document .section{margin-top:25px}.recipe-document table{width:100%;border-collapse:collapse;font-size:11px}.recipe-document th{text-align:left;color:#766c5b;font-size:9px;letter-spacing:.12em;text-transform:uppercase;border-bottom:1px solid #d9cdb9;padding:10px 8px}",
    ".recipe-document td{vertical-align:top;padding:11px 8px;border-bottom:1px solid #eee8dd}.recipe-document td.num{text-align:right;white-space:nowrap;font-weight:700;font-variant-numeric:tabular-nums}.recipe-document .material{font-weight:700}.recipe-document .meta{font-size:9px;color:var(--muted);margin-top:3px}",
    ".recipe-document .steps{counter-reset:step;display:grid;gap:10px}.recipe-document .step{display:grid;grid-template-columns:28px 1fr;gap:11px;align-items:start;font-size:12px;line-height:1.7;white-space:pre-wrap}.recipe-document .step:before{counter-increment:step;content:counter(step,decimal-leading-zero);font-family:Georgia,serif;color:var(--gold);font-size:15px;border-top:1px solid var(--gold);padding-top:2px}",
    ".recipe-document .empty{font-size:11px;color:var(--muted);font-style:italic}.recipe-document .footer{margin-top:32px;padding-top:14px;border-top:1px solid var(--line);display:flex;justify-content:space-between;gap:12px;color:var(--muted);font-size:9px}",
    "@media(max-width:560px){.recipe-document .sheet{padding:24px 16px}.recipe-document h1{font-size:29px}.recipe-document .basis{grid-template-columns:1fr}.recipe-document table{font-size:10px}.recipe-document th,.recipe-document td{padding:9px 5px}}",
    "@media print{body{background:#fff!important}.recipe-document .sheet{max-width:none;padding:0}.recipe-document .topline,.recipe-document .chip,.recipe-document .basis-card{-webkit-print-color-adjust:exact;print-color-adjust:exact}}",
  ].join("");
}

export function recipeDocumentMarkup(recipe: RecipeDocument): string {
  const steps = processSteps(recipe.instructions);
  const ingredients = recipe.items.map((item) =>
    "<tr><td><div class=\"material\">" + escapeHtml(item.material_name) + "</div>" +
    "<div class=\"meta\">" + escapeHtml(item.material_category) + "</div></td>" +
    "<td class=\"num\">" + quantity(item.quantity) + " " + escapeHtml(item.unit_code) + "</td>" +
    "<td>" + escapeHtml(recipeStageLabel(item.stage_code)) +
    (item.note ? "<div class=\"meta\">" + escapeHtml(item.note) + "</div>" : "") +
    "</td></tr>",
  ).join("");
  const stepMarkup = steps.length
    ? steps.map((step) => "<div class=\"step\"><span>" + escapeHtml(step) + "</span></div>").join("")
    : "<p class=\"empty\">Langkah proses belum dicatat.</p>";
  const phone = recipe.business.phone ? "Tel. " + escapeHtml(recipe.business.phone) : "";
  const address = recipe.business.address ? escapeHtml(recipe.business.address) : "";
  const reference = recipe.source_reference ? escapeHtml(recipe.source_reference) : "—";
  const experiment = recipe.experiment_code ? " · Eksperimen " + escapeHtml(recipe.experiment_code) : "";
  return "<style>" + documentStyles() + "</style>" +
    "<article class=\"recipe-document\"><div class=\"sheet\"><div class=\"topline\"></div>" +
    "<header><div class=\"eyebrow\">Buku resep · Dokumentasi produksi</div>" +
    "<div class=\"brand\">" + escapeHtml(recipe.business.name || "Usaha") + "</div>" +
    "<div class=\"contact\">" + address + (address && phone ? " &nbsp;·&nbsp; " : "") + phone + "</div></header>" +
    "<hr class=\"rule\"/><section class=\"hero\"><div class=\"eyebrow\">Formula produksi / " + escapeHtml(recipe.product_category || "Produk") + "</div>" +
    "<h1>" + escapeHtml(recipe.name) + "</h1><div class=\"subtitle\">" + escapeHtml(recipe.product_name) +
    " · " + escapeHtml(recipe.product_code) + " · Versi " + escapeHtml(recipe.version) + "</div>" +
    "<div class=\"chips\"><span class=\"chip\">" + escapeHtml(recipe.status === "APPROVED" ? "Disetujui" : recipe.status === "ARCHIVED" ? "Arsip" : "Draf") + "</span>" +
    "<span class=\"chip\">Basis " + escapeHtml(recipeBasisLabel(recipe.basis_weight_basis)) + "</span>" +
    "<span class=\"chip\">" + escapeHtml(new Date(recipe.created_at).toLocaleDateString("id-ID", { day: "numeric", month: "long", year: "numeric" })) + "</span></div></section>" +
    "<div class=\"basis\"><div class=\"basis-card\"><div class=\"kicker\">Bahan acuan</div><div class=\"basis-value\">" +
    escapeHtml(recipe.basis_material_name) + "</div><div class=\"meta\">" + escapeHtml(recipeBasisLabel(recipe.basis_weight_basis)) + "</div></div>" +
    "<div class=\"basis-card\"><div class=\"kicker\">Takaran basis</div><div class=\"basis-value\">" +
    quantity(recipe.basis_quantity) + " " + escapeHtml(recipe.basis_unit_code) + "</div><div class=\"meta\">Acuan penggandaan komposisi</div></div></div>" +
    "<section class=\"section\"><h2>Komposisi bahan</h2><table><thead><tr><th>Bahan</th><th>Jumlah</th><th>Tahap penggunaan</th></tr></thead><tbody>" +
    (ingredients || "<tr><td colspan=\"3\" class=\"empty\">Belum ada komposisi.</td></tr>") +
    "</tbody></table></section><section class=\"section\"><h2>Langkah proses</h2><div class=\"steps\">" + stepMarkup + "</div></section>" +
    "<section class=\"section\"><div class=\"kicker\">Rujukan & catatan</div><p class=\"subtitle\">" + reference + experiment + "</p></section>" +
    "<footer class=\"footer\"><span>Dokumen resep · v" + escapeHtml(recipe.version) + "</span><span>" +
    escapeHtml(recipe.business.name || "Dokumen produksi") + "</span></footer></div></article>";
}

export function buildRecipePrintHtml(recipe: RecipeDocument): string {
  return "<!doctype html><html lang=\"id\"><head><meta charset=\"utf-8\"/>" +
    "<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"/>" +
    "<title>" + escapeHtml(recipe.name) + " · " + escapeHtml(recipe.business.name) + "</title>" +
    "<style>@page{size:A4;margin:14mm}html,body{margin:0;padding:0;background:#fff}" +
    "body{font-family:Arial,sans-serif;-webkit-print-color-adjust:exact;print-color-adjust:exact}" +
    ".recipe-document{width:100%}</style></head><body>" + recipeDocumentMarkup(recipe) + "</body></html>";
}
