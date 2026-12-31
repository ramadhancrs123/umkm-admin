const READABLE_BATCH = /^BATCH-[0-9]{3,}-[0-9]{2}-[0-9]{2}-[0-9]{4}$/;
const LEGACY_BATCH = /^BATCH-[0-9]+-[0-9]{8}-[0-9]{6}\.[0-9]+$/;

/**
 * Present old server-generated batch codes in the new readable UI format.
 * The original persisted value stays unchanged for audit and existing lot links.
 */
export function productionBatchLabel(
  code: string,
  id: number,
  createdAt: string,
): string {
  if (READABLE_BATCH.test(code)) return code;
  if (!LEGACY_BATCH.test(code) || !Number.isInteger(id) || id <= 0) return code;

  const date = new Date(createdAt);
  if (!Number.isFinite(date.getTime())) return code;
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: "Asia/Jakarta",
    day: "2-digit",
    month: "2-digit",
    year: "numeric",
  }).formatToParts(date);
  const values = Object.fromEntries(parts.map((part) => [part.type, part.value]));
  if (!values.day || !values.month || !values.year) return code;
  return "BATCH-" + String(id).padStart(3, "0") + "-" +
    values.day + "-" + values.month + "-" + values.year;
}
