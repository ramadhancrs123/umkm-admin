import { OwnerManufacturingShell } from "../../../_manufacturing-shell";
import { PackagingRunDetailClient } from "./packaging-run-detail-client";

export default async function PackagingRunDetailPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  const parsed = /^[1-9]\d*$/.test(id) ? Number(id) : 0;
  return (
    <OwnerManufacturingShell title="Detail hasil pengemasan">
      <PackagingRunDetailClient runId={parsed} />
    </OwnerManufacturingShell>
  );
}
