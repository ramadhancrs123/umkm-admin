import { describe, expect, it } from "vitest";
import { generateNameCode, makePackagingSku, makePosName } from "@/lib/manufacturing-code";

describe("kode otomatis manufaktur", () => {
  it("membuat kode dari nama bahan", () => {
    expect(generateNameCode("Kedelai")).toBe("KED-001");
    expect(generateNameCode("Tepung Sagu")).toBe("TEP-SAG-001");
  });

  it("menghapus aksen dan memberi urutan baru saat kode sudah dipakai", () => {
    expect(generateNameCode("Tepung Ságú", ["TEP-SAG-001"])).toBe("TEP-SAG-002");
  });

  it("tetap menghasilkan kode untuk nama kosong", () => {
    expect(generateNameCode(" ")).toBe("ITEM-001");
  });

  it("membuat SKU produk kemasan dari kode produk dan berat netto", () => {
    expect(makePackagingSku("KTS-001", "100")).toBe("KTS-001-100G");
    expect(makePackagingSku("KTS-001", "100,5")).toBe("KTS-001-100P5G");
  });

  it("menambahkan berat netto ke nama POS tanpa mengulang berat yang sudah ada", () => {
    expect(makePosName("Keripik Tempe Sagu", "100")).toBe("Keripik Tempe Sagu 100 g");
    expect(makePosName("Keripik Tempe Sagu 100g", "100")).toBe("Keripik Tempe Sagu 100g");
  });
});
