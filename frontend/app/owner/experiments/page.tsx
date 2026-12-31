import { OwnerManufacturingShell } from "../_manufacturing-shell";
import { ExperimentsClient } from "./experiments-client";

export default async function OwnerExperimentsPage() {
  return <OwnerManufacturingShell title="Eksperimen"><ExperimentsClient /></OwnerManufacturingShell>;
}
