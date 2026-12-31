import { notFound } from "next/navigation";
import { OwnerManufacturingShell } from "../../_manufacturing-shell";
import { ProductionBatchDetailClient } from "./production-batch-detail-client";

export default async function ProductionBatchDetailPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  if (!/^\d+$/.test(id)) notFound();

  return (
    <OwnerManufacturingShell title="Detail Produksi">
      <ProductionBatchDetailClient batchId={id} />
    </OwnerManufacturingShell>
  );
}
