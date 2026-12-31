import { describe, expect, it } from "vitest";
import {
  fromBaseStockQuantity,
  fromBaseOperationalQuantity,
  formatOperationalQuantity,
  operationalUnitCode,
  toBaseOperationalQuantity,
  preferredPurchaseUnit,
  purchaseCostPerUnit,
  pricePerPurchaseUnit,
  totalPurchaseCost,
  purchaseUnitsForMaterial,
  stockDisplayUnit,
  toBaseStockQuantity,
  type ManufacturingUnit,
} from "@/lib/manufacturing-units";

const units: ManufacturingUnit[] = [
  { code: "g", name: "Gram", dimension: "MASS", base_unit_code: "g", factor_to_base: "1" },
  { code: "kg", name: "Kilogram", dimension: "MASS", base_unit_code: "g", factor_to_base: "1000" },
  { code: "ml", name: "Mililiter", dimension: "VOLUME", base_unit_code: "ml", factor_to_base: "1" },
  { code: "L", name: "Liter", dimension: "VOLUME", base_unit_code: "ml", factor_to_base: "1000" },
  { code: "pcs", name: "Buah", dimension: "COUNT", base_unit_code: "pcs", factor_to_base: "1" },
  { code: "dozen", name: "Lusin", dimension: "COUNT", base_unit_code: "pcs", factor_to_base: "12" },
];

describe("satuan operasional bahan", () => {
  it("menampilkan stok massa dan volume dalam satuan kerja umum", () => {
    expect(stockDisplayUnit("MASS")).toBe("kg");
    expect(stockDisplayUnit("VOLUME")).toBe("L");
    expect(stockDisplayUnit("COUNT")).toBe("pcs");
    expect(fromBaseStockQuantity("2500", "MASS")).toBe(2.5);
    expect(fromBaseStockQuantity("3500", "VOLUME")).toBe(3.5);
    expect(fromBaseStockQuantity("12", "COUNT")).toBe(12);
  });

  it("menyimpan batas stok sesuai satuan internal tanpa mengubah input admin", () => {
    expect(toBaseStockQuantity("2.5", "MASS")).toBe("2500");
    expect(toBaseStockQuantity("1.25", "VOLUME")).toBe("1250");
    expect(toBaseStockQuantity("0", "COUNT")).toBe("0");
    expect(toBaseStockQuantity("3", "COUNT")).toBe("3");
  });

  it("menawarkan kg, L, pcs/lusin tanpa menampilkan gram atau mililiter", () => {
    expect(purchaseUnitsForMaterial(units, "MASS", "g").map((unit) => unit.code)).toEqual(["kg"]);
    expect(purchaseUnitsForMaterial(units, "VOLUME", "ml").map((unit) => unit.code)).toEqual(["L"]);
    expect(purchaseUnitsForMaterial(units, "COUNT", "pcs").map((unit) => unit.code)).toEqual(["pcs", "dozen"]);
    expect(preferredPurchaseUnit(units, "MASS", "g")).toBe("kg");
  });

  it("menghitung biaya per satuan pembelian berdasarkan total dan kuantitas", () => {
    expect(purchaseCostPerUnit("4", "80000")).toBe(20000);
    expect(purchaseCostPerUnit("2.5", "62500")).toBe(25000);
    expect(purchaseCostPerUnit("0", "80000")).toBeNull();
    expect(purchaseCostPerUnit("4", "0")).toBeNull();
  });
});

describe("satuan resep yang mudah dipahami", () => {
  const units = [
    { code: "g", name: "Gram", dimension: "MASS", base_unit_code: "g", factor_to_base: "1" },
    { code: "kg", name: "Kilogram", dimension: "MASS", base_unit_code: "g", factor_to_base: "1000" },
    { code: "ml", name: "Mililiter", dimension: "VOLUME", base_unit_code: "ml", factor_to_base: "1" },
    { code: "L", name: "Liter", dimension: "VOLUME", base_unit_code: "ml", factor_to_base: "1000" },
    { code: "pcs", name: "Buah", dimension: "COUNT", base_unit_code: "pcs", factor_to_base: "1" },
  ];

  it("memilih kg, liter, dan buah sebagai satuan input yang utama", async () => {
    const { preferredRecipeUnit } = await import("@/lib/manufacturing-units");
    expect(preferredRecipeUnit(units, "MASS", "g")).toBe("kg");
    expect(preferredRecipeUnit(units, "VOLUME", "ml")).toBe("L");
    expect(preferredRecipeUnit(units, "COUNT", "pcs")).toBe("pcs");
  });
});


describe("satuan ringkas untuk operator produksi", () => {
  it("menampilkan kuantitas basis gram dan mililiter dalam kg dan liter", () => {
    expect(fromBaseOperationalQuantity("1000", "g")).toBe(1);
    expect(fromBaseOperationalQuantity("1250", "g")).toBe(1.25);
    expect(fromBaseOperationalQuantity("2500", "ml")).toBe(2.5);
    expect(formatOperationalQuantity("1000", "g")).toBe("1");
    expect(operationalUnitCode("g")).toBe("kg");
    expect(operationalUnitCode("ml")).toBe("L");
  });

  it("mengembalikan input kg dan liter ke satuan basis secara presisi", () => {
    expect(toBaseOperationalQuantity("1.25", "g")).toBe("1250");
    expect(toBaseOperationalQuantity("0.75", "ml")).toBe("750");
    expect(toBaseOperationalQuantity("2", "pcs")).toBe("2");
    expect(toBaseOperationalQuantity("", "g")).toBe("");
  });
});


describe("referensi harga penerimaan bahan", () => {
  const kg = { code: "kg", name: "Kilogram", dimension: "MASS", base_unit_code: "g", factor_to_base: "1000" };
  const liter = { code: "L", name: "Liter", dimension: "VOLUME", base_unit_code: "ml", factor_to_base: "1000" };
  it("mengubah biaya rata-rata per satuan dasar menjadi harga satuan pembelian", () => {
    expect(pricePerPurchaseUnit("15", kg)).toBe(15000);
    expect(pricePerPurchaseUnit("20", liter)).toBe(20000);
    expect(pricePerPurchaseUnit("500", { code: "pcs", name: "Buah", dimension: "COUNT", base_unit_code: "pcs", factor_to_base: "1" })).toBe(500);
    expect(pricePerPurchaseUnit("0", kg)).toBeNull();
  });

  it("menghitung total transaksi berdasarkan jumlah dan harga per satuan", () => {
    expect(totalPurchaseCost("2", "18000")).toBe(36000);
    expect(totalPurchaseCost("2.5", "17500")).toBe(43750);
    expect(totalPurchaseCost("1", "0")).toBe(0);
  });
});
