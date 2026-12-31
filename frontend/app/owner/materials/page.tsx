import { OwnerManufacturingShell } from "../_manufacturing-shell";
import { MaterialsClient } from "./materials-client";

export default async function OwnerMaterialsPage() {
  return <OwnerManufacturingShell title="Bahan & Logistik"><MaterialsClient /></OwnerManufacturingShell>;
}
