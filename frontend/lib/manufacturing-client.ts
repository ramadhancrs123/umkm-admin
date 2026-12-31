"use client";

export type ApiEnvelope<T> = {
  success: boolean;
  data?: T;
  error?: { message?: string };
};

export async function manufacturingApi<T>(
  path: string,
  method = "GET",
  body?: unknown,
): Promise<T> {
  let response: Response;
  try {
    response = await fetch(`/api/go/${path.replace(/^\/+/, "")}`, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
      cache: "no-store",
    });
  } catch {
    throw new Error("Koneksi ke layanan manufaktur gagal. Periksa koneksi dan status server.");
  }

  const responseText = await response.text();
  let envelope: ApiEnvelope<T> | null = null;
  try {
    envelope = JSON.parse(responseText) as ApiEnvelope<T>;
  } catch {
    const reason = response.status === 404
      ? "Alamat layanan tidak ditemukan (404)."
      : `Respons layanan tidak valid (HTTP ${response.status}).`;
    throw new Error(reason);
  }
  if (!response.ok || !envelope?.success) {
    throw new Error(envelope?.error?.message ?? `Permintaan tidak dapat diproses (HTTP ${response.status}).`);
  }
  return envelope.data as T;
}

export const formatQuantity = (value: string | number | null | undefined) => {
  const parsed = typeof value === "number" ? value : Number(value ?? 0);
  if (!Number.isFinite(parsed)) return "—";
  return new Intl.NumberFormat("id-ID", { maximumFractionDigits: 3 }).format(parsed);
};

export const formatRupiah = (value: number | string | null | undefined) => {
  const parsed = Number(value ?? 0);
  if (!Number.isFinite(parsed)) return "—";
  return new Intl.NumberFormat("id-ID", {
    style: "currency", currency: "IDR", maximumFractionDigits: 0,
  }).format(parsed);
};

export const dateTimeLabel = (value: string | null | undefined) => {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat("id-ID", {
    timeZone: "Asia/Jakarta", dateStyle: "medium", timeStyle: "short",
  }).format(date);
};
