import { describe, expect, it } from "vitest";
import { productionBatchLabel } from "@/lib/production-batch-label";

describe("nomor batch yang mudah dibaca admin", () => {
  it("mempertahankan format baru", () => {
    expect(productionBatchLabel("BATCH-007-30-12-2026", 7, "2026-12-30T02:00:00Z"))
      .toBe("BATCH-007-30-12-2026");
  });

  it("menampilkan batch lama dalam format urutan-tanggal tanpa mengubah kode tersimpan", () => {
    expect(productionBatchLabel(
      "BATCH-1-20261230-095637.177344",
      12,
      "2026-12-30T02:56:37.177Z",
    )).toBe("BATCH-012-30-12-2026");
  });

  it("tidak mengubah kode yang tidak dikenal", () => {
    expect(productionBatchLabel("PROD-LEGACY-12", 12, "2026-12-30T02:00:00Z"))
      .toBe("PROD-LEGACY-12");
  });
});
