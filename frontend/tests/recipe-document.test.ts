import { describe, expect, it } from "vitest";
import {
  buildRecipePrintHtml,
  recipeBasisLabel,
  recipeDocumentMarkup,
  recipeStageLabel,
  type RecipeDocument,
} from "@/lib/recipe-document";

const recipe: RecipeDocument = {
  id: 7,
  business_product_id: 3,
  product_code: "KTS-001",
  product_name: "Keripik Tempe Sagu Curah",
  product_category: "Produk kripik",
  name: "Formula <Utama>",
  version: 2,
  basis_material_id: 1,
  basis_material_name: "Kedelai",
  basis_quantity: "1",
  basis_unit_code: "kg",
  basis_quantity_base: "1000",
  basis_weight_basis: "DRY_SOYBEAN_INPUT",
  source_reference: "Catatan <internal>",
  status: "APPROVED",
  is_active: true,
  instructions: "1. Timbang bahan.\n2. Campurkan secara merata.",
  experiment_code: "EXP-001",
  created_at: "2026-12-30T01:00:00Z",
  business: {
    name: "Warung Uji",
    address: "Jl. Contoh No. 1",
    phone: "081234567890",
  },
  items: [{
    material_id: 1,
    material_name: "Kedelai <pilihan>",
    material_category: "Bahan utama",
    quantity: "1",
    unit_code: "kg",
    base_quantity: "1000",
    base_unit_code: "g",
    stage_code: "PREPARATION",
    note: "Bersihkan & tiriskan",
  }],
};

describe("dokumen resep", () => {
  it("menerjemahkan tahap dan basis menjadi istilah Indonesia", () => {
    expect(recipeStageLabel("AFTER_FERMENTATION")).toBe("Setelah fermentasi");
    expect(recipeBasisLabel("DRY_SOYBEAN_INPUT")).toBe("Kedelai kering");
  });

  it("menyusun dokumen profesional dengan identitas usaha dan komposisi", () => {
    const html = recipeDocumentMarkup(recipe);
    expect(html).toContain("Warung Uji");
    expect(html).toContain("Jl. Contoh No. 1");
    expect(html).toContain("081234567890");
    expect(html).toContain("Komposisi bahan");
    expect(html).toContain("Persiapan");
    expect(html).toContain("Timbang bahan.");
    expect(html).toContain("Formula &lt;Utama&gt;");
    expect(html).not.toContain("<Utama>");
    expect(html).not.toContain("<pilihan>");
  });

  it("membungkus dokumen untuk dialog cetak A4 dan escape metadata", () => {
    const html = buildRecipePrintHtml(recipe);
    expect(html).toContain("@page{size:A4");
    expect(html).toContain('<html lang="id">');
    expect(html).toContain("<title>Formula &lt;Utama&gt;");
  });
});
