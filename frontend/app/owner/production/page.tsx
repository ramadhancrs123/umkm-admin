import { OwnerManufacturingShell } from "../_manufacturing-shell";
import { ProductionClient } from "./production-client";

export default async function OwnerProductionPage() {
  return <OwnerManufacturingShell title="Produksi"><ProductionClient /></OwnerManufacturingShell>;
}
