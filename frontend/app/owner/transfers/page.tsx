import { OwnerManufacturingShell } from "../_manufacturing-shell";
import { TransfersClient } from "./transfers-client";

export default async function OwnerTransfersPage() {
  return <OwnerManufacturingShell title="Transfer Stok"><TransfersClient /></OwnerManufacturingShell>;
}
