import { OwnerManufacturingShell } from "../_manufacturing-shell";
import { ManufacturingStockClient } from "./stock-client";

export default async function OwnerManufacturingStockPage() {
  return <OwnerManufacturingShell title="Stok Produksi"><ManufacturingStockClient /></OwnerManufacturingShell>;
}
