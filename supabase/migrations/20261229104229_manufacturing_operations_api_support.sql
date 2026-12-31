BEGIN;

ALTER TABLE public.material_lots
  ADD COLUMN IF NOT EXISTS parent_lot_id BIGINT REFERENCES public.material_lots(id);
ALTER TABLE public.production_batch_material_allocations
  ADD COLUMN IF NOT EXISTS source_material_lot_id BIGINT REFERENCES public.material_lots(id);

ALTER TABLE public.bulk_inventory_lots
  DROP CONSTRAINT IF EXISTS bulk_inventory_lots_batch_id_key;
CREATE INDEX IF NOT EXISTS idx_bulk_inventory_batch ON public.bulk_inventory_lots(batch_id,outlet_id);

ALTER TABLE public.finished_goods_lots
  DROP CONSTRAINT IF EXISTS finished_goods_lots_packaging_run_id_key;
CREATE INDEX IF NOT EXISTS idx_finished_goods_packaging_run ON public.finished_goods_lots(packaging_run_id,outlet_id);

CREATE TABLE IF NOT EXISTS public.packaging_run_checks (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  packaging_run_id BIGINT NOT NULL REFERENCES public.packaging_runs(id) ON DELETE CASCADE,
  check_code TEXT NOT NULL CHECK (check_code IN ('NET_WEIGHT','SEAL','LABEL','PACKAGE_CONDITION','COUNT')),
  observed TEXT NOT NULL,
  result TEXT NOT NULL CHECK (result IN ('PASS','WARN','FAIL')),
  notes TEXT NOT NULL DEFAULT '',
  checked_by BIGINT REFERENCES public.users(id),
  checked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (length(btrim(observed))>0)
);
CREATE INDEX IF NOT EXISTS idx_packaging_run_checks_latest
  ON public.packaging_run_checks(packaging_run_id,check_code,checked_at DESC,id DESC);

CREATE TABLE IF NOT EXISTS public.packaging_run_costs (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  packaging_run_id BIGINT NOT NULL REFERENCES public.packaging_runs(id) ON DELETE CASCADE,
  category TEXT NOT NULL CHECK (category IN ('LABOUR','ENERGY','LABEL_PRINT','OTHER')),
  description TEXT NOT NULL,
  amount BIGINT NOT NULL CHECK (amount>0),
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (length(btrim(description))>0)
);

CREATE TABLE IF NOT EXISTS public.inventory_transfers (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  transfer_code TEXT NOT NULL,
  source_outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  destination_outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  status TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','IN_TRANSIT','RECEIVED','CANCELLED')),
  note TEXT NOT NULL DEFAULT '',
  created_by BIGINT REFERENCES public.users(id),
  shipped_by BIGINT REFERENCES public.users(id),
  received_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  shipped_at TIMESTAMPTZ,
  received_at TIMESTAMPTZ,
  UNIQUE(business_id,transfer_code),
  CHECK (source_outlet_id<>destination_outlet_id)
);

CREATE TABLE IF NOT EXISTS public.inventory_transfer_items (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  transfer_id BIGINT NOT NULL REFERENCES public.inventory_transfers(id) ON DELETE CASCADE,
  item_type TEXT NOT NULL CHECK (item_type IN ('MATERIAL','BULK','FINISHED_GOOD')),
  material_lot_id BIGINT REFERENCES public.material_lots(id),
  bulk_lot_id BIGINT REFERENCES public.bulk_inventory_lots(id),
  finished_goods_lot_id BIGINT REFERENCES public.finished_goods_lots(id),
  destination_product_id BIGINT REFERENCES public.products(id),
  destination_location_id BIGINT REFERENCES public.inventory_locations(id),
  planned_qty NUMERIC(20,6) NOT NULL CHECK (planned_qty>0),
  received_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (received_qty>=0),
  unit_cost_snapshot NUMERIC(20,8) NOT NULL CHECK (unit_cost_snapshot>=0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (received_qty<=planned_qty),
  CHECK (
    (item_type='MATERIAL' AND material_lot_id IS NOT NULL AND bulk_lot_id IS NULL AND finished_goods_lot_id IS NULL)
    OR (item_type='BULK' AND material_lot_id IS NULL AND bulk_lot_id IS NOT NULL AND finished_goods_lot_id IS NULL)
    OR (item_type='FINISHED_GOOD' AND material_lot_id IS NULL AND bulk_lot_id IS NULL AND finished_goods_lot_id IS NOT NULL AND destination_product_id IS NOT NULL)
  )
);
CREATE INDEX IF NOT EXISTS idx_inventory_transfer_items_transfer
  ON public.inventory_transfer_items(transfer_id,id);

ALTER TABLE public.packaging_run_checks ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.packaging_run_costs ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.inventory_transfers ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.inventory_transfer_items ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE
 public.packaging_run_checks, public.packaging_run_costs,
 public.inventory_transfers, public.inventory_transfer_items
FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE
 public.packaging_run_checks_id_seq, public.packaging_run_costs_id_seq,
 public.inventory_transfers_id_seq, public.inventory_transfer_items_id_seq
FROM anon, authenticated, service_role;

COMMIT;