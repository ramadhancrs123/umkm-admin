import { afterEach, describe, expect, it, vi } from "vitest";
import { manufacturingApi } from "@/lib/manufacturing-client";

afterEach(() => vi.unstubAllGlobals());

describe("manufacturingApi proxy", () => {
  it("mendelegasikan prefiks /api/v1 ke route proxy /api/go", async () => {
    const fetchMock = vi.fn(async () => new Response(
      JSON.stringify({ success: true, data: [{ code: "g" }] }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    ));
    vi.stubGlobal("fetch", fetchMock);

    const rows = await manufacturingApi<{ code: string }[]>("manufacturing/units");

    expect(rows).toEqual([{ code: "g" }]);
    expect(fetchMock).toHaveBeenCalledWith("/api/go/manufacturing/units", expect.objectContaining({ cache: "no-store" }));
  });

  it("menampilkan endpoint 404 secara eksplisit ketika upstream bukan JSON", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("Not Found", { status: 404 })));

    await expect(manufacturingApi("manufacturing/units")).rejects.toThrow("Alamat layanan tidak ditemukan (404)");
  });

  it("membedakan kegagalan koneksi dari respons HTTP", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => { throw new Error("ECONNREFUSED"); }));

    await expect(manufacturingApi("manufacturing/units")).rejects.toThrow("Koneksi ke layanan manufaktur gagal");
  });
});
