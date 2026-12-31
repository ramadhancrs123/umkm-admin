import { describe, expect, it } from "vitest";
import { deriveProductionYieldSummary } from "@/lib/production-yield-summary";

const estimate = {
  basis_quantity_grams: "3000",
  estimated_output_grams: "4850",
  expected_cooked_soybean_min_grams: "4800",
  expected_cooked_soybean_max_grams: "5100",
  estimated_pre_fermentation_mix_min_grams: "7800",
  estimated_pre_fermentation_mix_max_grams: "8100",
};

describe("estimasi tahapan dari berat produk curah layak", () => {
  it("mengisi nilai kedelai kering, kedelai matang tiris, dan adonan secara proporsional", () => {
    const result = deriveProductionYieldSummary("5000", estimate);

    expect(result).not.toBeNull();
    expect(result?.drySoybeanGrams).toBeCloseTo(3092.7835, 3);
    expect(result?.cookedDrainedSoybeanGrams).toBeCloseTo(5103.0928, 3);
    expect(result?.preFermentationMixGrams).toBeCloseTo(8195.8763, 3);
  });

  it("menghasilkan nilai dasar resep ketika berat aktual sama dengan titik acuan", () => {
    const result = deriveProductionYieldSummary("4850", estimate);

    expect(result).toEqual({
      drySoybeanGrams: 3000,
      cookedDrainedSoybeanGrams: 4950,
      preFermentationMixGrams: 7950,
    });
  });

  it("tidak menampilkan estimasi jika input kosong atau data resep tidak lengkap", () => {
    expect(deriveProductionYieldSummary("", estimate)).toBeNull();
    expect(deriveProductionYieldSummary("5000", null)).toBeNull();
    expect(deriveProductionYieldSummary("5000", {
      ...estimate,
      expected_cooked_soybean_min_grams: null,
    })).toBeNull();
  });
});
