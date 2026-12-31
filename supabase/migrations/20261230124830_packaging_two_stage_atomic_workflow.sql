BEGIN;

ALTER TABLE public.packaging_runs
  ADD COLUMN IF NOT EXISTS atomic_recorded BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN IF NOT EXISTS selling_price_snapshot BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS gross_profit_per_pack_snapshot BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS gross_margin_percentage_snapshot NUMERIC(12,4) NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS bulk_waste_qty_g NUMERIC(20,6) NOT NULL DEFAULT 0;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname='packaging_runs_selling_price_snapshot_check'
      AND conrelid='public.packaging_runs'::regclass
  ) THEN
    ALTER TABLE public.packaging_runs
      ADD CONSTRAINT packaging_runs_selling_price_snapshot_check
      CHECK (selling_price_snapshot >= 0);
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname='packaging_runs_bulk_waste_nonnegative_check'
      AND conrelid='public.packaging_runs'::regclass
  ) THEN
    ALTER TABLE public.packaging_runs
      ADD CONSTRAINT packaging_runs_bulk_waste_nonnegative_check
      CHECK (bulk_waste_qty_g >= 0);
  END IF;
END $$;

ALTER TABLE public.production_batches
  DROP CONSTRAINT IF EXISTS production_batches_status_check;
ALTER TABLE public.production_batches
  ADD CONSTRAINT production_batches_status_check
  CHECK (status IN (
    'DRAFT','IN_PROGRESS','READY_FOR_QC','QUALITY_HOLD','RELEASED','REJECTED','CANCELLED',
    'COMPLETED_PENDING_QC','AVAILABLE_FOR_PACKAGING','PARTIALLY_PACKAGED','PACKAGED'
  ));

CREATE INDEX IF NOT EXISTS idx_packaging_runs_atomic_status
  ON public.packaging_runs(business_id,outlet_id,status,created_at DESC)
  WHERE atomic_recorded=TRUE;

COMMIT;
