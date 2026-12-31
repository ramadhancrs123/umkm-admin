export type ManufacturingUnit = {
  code: string;
  name: string;
  dimension: string;
  base_unit_code: string;
  factor_to_base: string;
};

const STOCK_DISPLAY: Record<string, { code: string; factor: number }> = {
  MASS: { code: "kg", factor: 1000 },
  VOLUME: { code: "L", factor: 1000 },
  COUNT: { code: "pcs", factor: 1 },
};

const PURCHASE_PRIORITY: Record<string, string[]> = {
  MASS: ["kg"],
  VOLUME: ["L"],
  COUNT: ["pcs", "dozen"],
};

export function stockDisplayUnit(dimension: string): string {
  return STOCK_DISPLAY[dimension]?.code ?? "unit";
}

export function fromBaseStockQuantity(value: string | number | null | undefined, dimension: string): number {
  const quantity = Number(value ?? 0);
  const factor = STOCK_DISPLAY[dimension]?.factor ?? 1;
  return Number.isFinite(quantity) ? quantity / factor : 0;
}

export function toBaseStockQuantity(value: string | number, dimension: string): string {
  const quantity = Number(value);
  const factor = STOCK_DISPLAY[dimension]?.factor ?? 1;
  if (!Number.isFinite(quantity) || quantity < 0) return "0";
  return (quantity * factor).toFixed(6).replace(/\.?0+$/, "") || "0";
}

export function purchaseUnitsForMaterial(
  units: ManufacturingUnit[],
  dimension: string,
  baseUnitCode: string,
): ManufacturingUnit[] {
  const priority = PURCHASE_PRIORITY[dimension] ?? [];
  return units
    .filter((unit) => unit.dimension === dimension && unit.base_unit_code === baseUnitCode && priority.includes(unit.code))
    .sort((a, b) => priority.indexOf(a.code) - priority.indexOf(b.code));
}

export function preferredPurchaseUnit(units: ManufacturingUnit[], dimension: string, baseUnitCode: string): string {
  return purchaseUnitsForMaterial(units, dimension, baseUnitCode)[0]?.code ?? "";
}

export function purchaseCostPerUnit(quantity: string | number, totalCost: string | number): number | null {
  const qty = Number(quantity);
  const total = Number(totalCost);
  if (!Number.isFinite(qty) || !Number.isFinite(total) || qty <= 0 || total <= 0) return null;
  return total / qty;
}

export function preferredRecipeUnit(
  units: ManufacturingUnit[],
  dimension: string,
  baseUnitCode: string,
): string {
  const preferred: Record<string, string> = { MASS: "kg", VOLUME: "L", COUNT: "pcs" };
  const compatible = units.filter(
    (unit) => unit.dimension === dimension && unit.base_unit_code === baseUnitCode,
  );
  return compatible.find((unit) => unit.code === preferred[dimension])?.code
    ?? compatible.find((unit) => unit.code === baseUnitCode)?.code
    ?? compatible[0]?.code
    ?? baseUnitCode;
}

const OPERATIONAL_DISPLAY: Record<string, { code: string; factor: number }> = {
  g: { code: "kg", factor: 1000 },
  ml: { code: "L", factor: 1000 },
};

function baseUnitKey(baseUnitCode: string): string {
  return baseUnitCode.trim().toLowerCase();
}

/** Convert a stored base-unit quantity to the compact unit used by operators. */
export function fromBaseOperationalQuantity(
  value: string | number | null | undefined,
  baseUnitCode: string,
): number {
  const quantity = Number(value ?? 0);
  const factor = OPERATIONAL_DISPLAY[baseUnitKey(baseUnitCode)]?.factor ?? 1;
  return Number.isFinite(quantity) ? quantity / factor : 0;
}

/** Convert an operator-entered kg/L value back to the immutable stock base unit. */
export function toBaseOperationalQuantity(value: string | number, baseUnitCode: string): string {
  const raw = String(value);
  if (raw.trim() === "") return "";
  const quantity = Number(raw);
  if (!Number.isFinite(quantity)) return "";
  const factor = OPERATIONAL_DISPLAY[baseUnitKey(baseUnitCode)]?.factor ?? 1;
  return (quantity * factor).toFixed(6).replace(/\.?0+$/, "") || "0";
}

export function operationalUnitCode(baseUnitCode: string): string {
  return OPERATIONAL_DISPLAY[baseUnitKey(baseUnitCode)]?.code ?? baseUnitCode;
}

export function formatOperationalQuantity(
  value: string | number | null | undefined,
  baseUnitCode: string,
): string {
  const quantity = fromBaseOperationalQuantity(value, baseUnitCode);
  return new Intl.NumberFormat("id-ID", { maximumFractionDigits: 3 }).format(quantity);
}

/** Convert a normalized base-unit cost to the selected supplier purchase unit. */
export function pricePerPurchaseUnit(
  baseUnitCost: string | number | null | undefined,
  unit: ManufacturingUnit | undefined,
): number | null {
  const cost = Number(baseUnitCost ?? 0);
  const factor = Number(unit?.factor_to_base ?? 0);
  if (!Number.isFinite(cost) || cost <= 0 || !Number.isFinite(factor) || factor <= 0) return null;
  return Math.round(cost * factor);
}

/** Compute the whole-rupiah receipt value from the operator's price per purchase unit. */
export function totalPurchaseCost(
  quantity: string | number,
  unitPrice: string | number,
): number {
  const qty = Number(quantity);
  const price = Number(unitPrice);
  if (!Number.isFinite(qty) || qty <= 0 || !Number.isFinite(price) || price <= 0) return 0;
  return Math.round(qty * price);
}
