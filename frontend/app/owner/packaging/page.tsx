import { OwnerManufacturingShell } from "../_manufacturing-shell";
import { PackagingClient } from "./packaging-client";

type PackagingSearchParams = {
  batch_id?: string | string[];
  bulk_lot_id?: string | string[];
};

function positiveId(value: string | string[] | undefined): number | undefined {
  const candidate = Array.isArray(value) ? value[0] : value;
  if (!candidate || !/^\d+$/.test(candidate)) return undefined;
  const parsed = Number(candidate);
  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : undefined;
}

export default async function OwnerPackagingPage({
  searchParams,
}: {
  searchParams: Promise<PackagingSearchParams>;
}) {
  const params = await searchParams;
  return (
    <OwnerManufacturingShell title="Pengemasan">
      <PackagingClient
        initialBatchId={positiveId(params.batch_id)}
        initialBulkLotId={positiveId(params.bulk_lot_id)}
      />
    </OwnerManufacturingShell>
  );
}
