const normalizedTokens = (value: string) =>
  value.normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toUpperCase()
    .split(/[^A-Z0-9]+/)
    .filter(Boolean);

export function generateNameCode(name: string, existingCodes: string[] = []): string {
  const tokens = normalizedTokens(name);
  const prefix = (tokens.length ? tokens.slice(0, 3).map((token) => token.slice(0, 3)) : ["ITEM"])
    .join("-")
    .slice(0, 38);
  const used = new Set(existingCodes.map((code) => code.trim().toUpperCase()));
  let sequence = 1;
  let candidate = `${prefix}-${String(sequence).padStart(3, "0")}`;
  while (used.has(candidate)) {
    sequence += 1;
    candidate = `${prefix}-${String(sequence).padStart(3, "0")}`;
  }
  return candidate;
}

const weightToken = (weight: string | number) => {
  const value = String(weight).trim().replace(/\s+/g, "").replace(/,/g, ".");
  const numeric = Number(value);
  if (!Number.isFinite(numeric) || numeric <= 0) return "";
  return `${String(numeric).replace(/\./g, "P")}G`;
};

export function makePackagingSku(productCode: string, netWeight: string | number): string {
  const base = productCode.normalize("NFKD").replace(/[\u0300-\u036f]/g, "")
    .toUpperCase().replace(/[^A-Z0-9-]+/g, "-").replace(/-+/g, "-").replace(/^-|-$/g, "") || "PRODUK";
  const weight = weightToken(netWeight);
  return `${base}-${weight || "PACK"}`.slice(0, 80);
}

export function makePosName(productName: string, netWeight: string | number): string {
  const name = productName.trim();
  const weight = String(netWeight).trim().replace(/,/g, ".");
  if (!name || !weight) return name;
  const alreadyHasWeight = new RegExp(`(?:^|\\D)${weight.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\s*(?:g|gram)(?:$|\\D)`, "i").test(name);
  return alreadyHasWeight ? name : `${name} ${weight} g`;
}
