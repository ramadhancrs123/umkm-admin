-- Manufacturing v2 foundation: business tenancy, dimensional units, inventory,
-- recipe basis, WIP, packaging, finished-good lots, POS provenance and cash ledger.
-- Additive migration: preserve legacy POS/product tables and old production rows.

BEGIN;

-- 1. Business tenancy: one owner can manage many outlets; outlet membership
--    is explicit. DEVELOPER remains a platform-level role outside tenant data.
CREATE TABLE IF NOT EXISTS public.businesses (
  id BIGSERIAL PRIMARY KEY,
  name TEXT NOT NULL,
  owner_user_id BIGINT NOT NULL REFERENCES public.users(id),
  status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','SUSPENDED','ARCHIVED')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(owner_user_id),
  CHECK (length(btrim(name)) > 0)
);

CREATE TABLE IF NOT EXISTS public.business_members (
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  user_id BIGINT NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
  role TEXT NOT NULL DEFAULT 'OWNER' CHECK (role IN ('OWNER','MANAGER','PRODUCTION','FINANCE')),
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (business_id, user_id)
);

INSERT INTO public.businesses (name, owner_user_id)
SELECT CASE WHEN NULLIF(btrim(u.name),'') IS NULL THEN 'Usaha Utama' ELSE 'Usaha ' || btrim(u.name) END, u.id
FROM public.users u
WHERE u.role='OWNER'
ON CONFLICT (owner_user_id) DO NOTHING;

INSERT INTO public.business_members (business_id, user_id, role)
SELECT b.id, b.owner_user_id, 'OWNER'
FROM public.businesses b
ON CONFLICT (business_id, user_id) DO NOTHING;

ALTER TABLE public.outlets
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id);

UPDATE public.outlets o
SET business_id = COALESCE(
  (
    SELECT bm.business_id
    FROM public.business_members bm
    JOIN public.users u ON u.id=bm.user_id
    WHERE u.role='OWNER' AND u.outlet_id=o.id
    ORDER BY bm.business_id
    LIMIT 1
  ),
  (
    SELECT b.id FROM public.businesses b ORDER BY b.id LIMIT 1
  )
)
WHERE o.business_id IS NULL;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.outlets WHERE business_id IS NULL) THEN
    RAISE EXCEPTION 'Tenant mapping failed: one or more outlets have no owning business';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM public.businesses) AND EXISTS (SELECT 1 FROM public.outlets) THEN
    RAISE EXCEPTION 'Tenant mapping failed: outlets exist but no OWNER account exists';
  END IF;
END $$;

ALTER TABLE public.outlets ALTER COLUMN business_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_outlets_business_active ON public.outlets(business_id, is_active, id);

CREATE TABLE IF NOT EXISTS public.outlet_members (
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id) ON DELETE CASCADE,
  user_id BIGINT NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
  role TEXT NOT NULL DEFAULT 'CASHIER' CHECK (role IN ('MANAGER','PRODUCTION','CASHIER')),
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (outlet_id, user_id)
);

INSERT INTO public.outlet_members (outlet_id, user_id, role)
SELECT u.outlet_id, u.id,
       CASE WHEN u.role='CASHIER' THEN 'CASHIER' ELSE 'MANAGER' END
FROM public.users u
WHERE u.outlet_id IS NOT NULL AND u.deleted_at IS NULL AND u.role IN ('OWNER','CASHIER')
ON CONFLICT (outlet_id, user_id) DO NOTHING;

-- 2. Canonical dimensional units. Mass, volume and count are not cross-convertible.
CREATE TABLE IF NOT EXISTS public.measurement_units (
  code TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  dimension TEXT NOT NULL CHECK (dimension IN ('MASS','VOLUME','COUNT')),
  base_unit_code TEXT NOT NULL,
  factor_to_base NUMERIC(20,10) NOT NULL CHECK (factor_to_base > 0),
  is_active BOOLEAN NOT NULL DEFAULT TRUE
);

INSERT INTO public.measurement_units (code,name,dimension,base_unit_code,factor_to_base) VALUES
 ('mg','Miligram','MASS','g',0.001),
 ('g','Gram','MASS','g',1),
 ('kg','Kilogram','MASS','g',1000),
 ('ml','Mililiter','VOLUME','ml',1),
 ('L','Liter','VOLUME','ml',1000),
 ('pcs','Buah','COUNT','pcs',1),
 ('dozen','Lusin','COUNT','pcs',12)
ON CONFLICT (code) DO UPDATE SET
 name=EXCLUDED.name, dimension=EXCLUDED.dimension,
 base_unit_code=EXCLUDED.base_unit_code, factor_to_base=EXCLUDED.factor_to_base;

-- 3. Outlet inventory locations. Stock is held by outlet + location, not on a
--    single business-wide material master.
CREATE TABLE IF NOT EXISTS public.inventory_locations (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  location_type TEXT NOT NULL CHECK (location_type IN ('RAW_MATERIAL','PRODUCTION','WIP','BULK_FINISHED','PACKAGED_FINISHED','QUARANTINE')),
  is_default BOOLEAN NOT NULL DEFAULT FALSE,
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id, code),
  UNIQUE(id, outlet_id, business_id)
);

INSERT INTO public.inventory_locations (business_id,outlet_id,code,name,location_type,is_default)
SELECT o.business_id,o.id,v.code,v.name,v.location_type,v.is_default
FROM public.outlets o
CROSS JOIN (VALUES
 ('RAW','Gudang Bahan Baku','RAW_MATERIAL',TRUE),
 ('PRODUCTION','Area Produksi','PRODUCTION',FALSE),
 ('WIP','Bahan Dalam Proses','WIP',FALSE),
 ('BULK','Produk Curah','BULK_FINISHED',FALSE),
 ('FINISHED','Produk Siap Jual','PACKAGED_FINISHED',FALSE),
 ('HOLD','Karantina Mutu','QUARANTINE',FALSE)
) AS v(code,name,location_type,is_default)
ON CONFLICT (outlet_id,code) DO NOTHING;
CREATE UNIQUE INDEX IF NOT EXISTS idx_inventory_locations_one_default
  ON public.inventory_locations(outlet_id) WHERE is_default;

-- 4. Material master is business-scoped. Balances and lots are outlet/location-scoped.
ALTER TABLE public.raw_materials
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id),
  ADD COLUMN IF NOT EXISTS unit_dimension TEXT NOT NULL DEFAULT 'MASS',
  ADD COLUMN IF NOT EXISTS base_unit_code TEXT NOT NULL DEFAULT 'g',
  ADD COLUMN IF NOT EXISTS is_packaging_material BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN IF NOT EXISTS brand TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS specification TEXT NOT NULL DEFAULT '';

-- Material categories are managed per business. Keep raw_materials.category
-- as a readable legacy snapshot while category_id provides referential integrity.
CREATE TABLE IF NOT EXISTS public.material_categories (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(id,business_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_material_categories_business_name
  ON public.material_categories(business_id, lower(btrim(name)));
ALTER TABLE public.raw_materials ADD COLUMN IF NOT EXISTS category_id BIGINT;
ALTER TABLE public.raw_materials
  DROP CONSTRAINT IF EXISTS raw_materials_category_id_fkey;
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname='raw_materials_category_business_fkey'
      AND conrelid='public.raw_materials'::regclass
  ) THEN
    ALTER TABLE public.raw_materials
      ADD CONSTRAINT raw_materials_category_business_fkey
      FOREIGN KEY (category_id,business_id)
      REFERENCES public.material_categories(id,business_id);
  END IF;
END $$;

UPDATE public.raw_materials rm
SET business_id=o.business_id
FROM public.outlets o
WHERE rm.outlet_id=o.id AND rm.business_id IS NULL;

-- Preserve every existing category name before creating starter categories.
INSERT INTO public.material_categories(business_id,name)
SELECT DISTINCT rm.business_id,COALESCE(NULLIF(btrim(rm.category),''),'Bahan utama')
FROM public.raw_materials rm
WHERE rm.business_id IS NOT NULL
ON CONFLICT DO NOTHING;
UPDATE public.raw_materials rm
SET category_id=mc.id
FROM public.material_categories mc
WHERE rm.category_id IS NULL AND mc.business_id=rm.business_id
  AND lower(btrim(mc.name))=lower(btrim(COALESCE(NULLIF(btrim(rm.category),''),'Bahan utama')));

ALTER TABLE public.raw_materials ALTER COLUMN category_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_raw_materials_category_business
  ON public.raw_materials(category_id,business_id);


DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM public.raw_materials
    WHERE lower(btrim(unit)) NOT IN ('kg','g','mg','gram','kilogram','l','liter','litre','ml','pcs','pc','unit','buah')
  ) THEN
    RAISE EXCEPTION 'Migration dihentikan: ada satuan bahan lama yang memerlukan faktor konversi khusus. Normalisasi master bahan tersebut sebelum migrasi.';
  END IF;
END $$;

UPDATE public.raw_materials
SET stock_qty = CASE
      WHEN lower(btrim(unit)) IN ('kg','kilogram','l','liter','litre') THEN stock_qty * 1000
      WHEN lower(btrim(unit))='mg' THEN stock_qty / 1000
      ELSE stock_qty
    END,
    min_stock_qty = CASE
      WHEN lower(btrim(unit)) IN ('kg','kilogram','l','liter','litre') THEN min_stock_qty * 1000
      WHEN lower(btrim(unit))='mg' THEN min_stock_qty / 1000
      ELSE min_stock_qty
    END,
    average_unit_cost = CASE
      WHEN lower(btrim(unit)) IN ('kg','kilogram','l','liter','litre') THEN ROUND(average_unit_cost::numeric / 1000)::bigint
      WHEN lower(btrim(unit))='mg' THEN ROUND(average_unit_cost::numeric * 1000)::bigint
      ELSE average_unit_cost
    END,
    unit_dimension=CASE
      WHEN lower(btrim(unit)) IN ('kg','g','mg','gram','kilogram') THEN 'MASS'
      WHEN lower(btrim(unit)) IN ('l','liter','litre','ml') THEN 'VOLUME'
      ELSE 'COUNT'
    END,
    base_unit_code=CASE
      WHEN lower(btrim(unit)) IN ('kg','g','mg','gram','kilogram') THEN 'g'
      WHEN lower(btrim(unit)) IN ('l','liter','litre','ml') THEN 'ml'
      ELSE 'pcs'
    END,
    unit=CASE
      WHEN lower(btrim(unit)) IN ('kg','g','mg','gram','kilogram') THEN 'g'
      WHEN lower(btrim(unit)) IN ('l','liter','litre','ml') THEN 'ml'
      ELSE 'pcs'
    END;

ALTER TABLE public.raw_materials
  ALTER COLUMN stock_qty TYPE NUMERIC(20,6),
  ALTER COLUMN min_stock_qty TYPE NUMERIC(20,6),
  ALTER COLUMN average_unit_cost TYPE NUMERIC(20,8);

ALTER TABLE public.raw_materials ALTER COLUMN business_id SET NOT NULL;
ALTER TABLE public.raw_materials ALTER COLUMN outlet_id DROP NOT NULL;
ALTER TABLE public.raw_materials DROP CONSTRAINT IF EXISTS raw_materials_outlet_id_code_key;
CREATE UNIQUE INDEX IF NOT EXISTS idx_raw_materials_business_code ON public.raw_materials(business_id,code);
CREATE INDEX IF NOT EXISTS idx_raw_materials_business_active ON public.raw_materials(business_id,is_active,name);

CREATE TABLE IF NOT EXISTS public.material_unit_conversions (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id) ON DELETE CASCADE,
  unit_code TEXT NOT NULL REFERENCES public.measurement_units(code),
  quantity_in_base NUMERIC(20,10) NOT NULL CHECK (quantity_in_base > 0),
  conversion_label TEXT NOT NULL DEFAULT '',
  is_purchase_unit BOOLEAN NOT NULL DEFAULT TRUE,
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(material_id,unit_code)
);

CREATE TABLE IF NOT EXISTS public.material_lots (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  location_id BIGINT NOT NULL REFERENCES public.inventory_locations(id),
  lot_code TEXT NOT NULL,
  supplier_name TEXT NOT NULL DEFAULT '',
  supplier_lot_code TEXT NOT NULL DEFAULT '',
  received_qty NUMERIC(20,6) NOT NULL CHECK (received_qty > 0),
  on_hand_qty NUMERIC(20,6) NOT NULL CHECK (on_hand_qty >= 0),
  unit_cost NUMERIC(20,8) NOT NULL CHECK (unit_cost >= 0),
  received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  expires_at DATE,
  note TEXT NOT NULL DEFAULT '',
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,lot_code),
  FOREIGN KEY (location_id,outlet_id,business_id)
    REFERENCES public.inventory_locations(id,outlet_id,business_id),
  FOREIGN KEY (material_id) REFERENCES public.raw_materials(id)
);
CREATE INDEX IF NOT EXISTS idx_material_lots_fefo
  ON public.material_lots(outlet_id,material_id,expires_at,received_at,id)
  WHERE on_hand_qty > 0;

CREATE TABLE IF NOT EXISTS public.material_stock_balances (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  location_id BIGINT NOT NULL REFERENCES public.inventory_locations(id),
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  on_hand_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (on_hand_qty >= 0),
  reserved_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (reserved_qty >= 0),
  average_unit_cost NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (average_unit_cost >= 0),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,location_id,material_id),
  FOREIGN KEY (location_id,outlet_id,business_id)
    REFERENCES public.inventory_locations(id,outlet_id,business_id),
  FOREIGN KEY (material_id) REFERENCES public.raw_materials(id),
  CHECK (reserved_qty <= on_hand_qty)
);
CREATE INDEX IF NOT EXISTS idx_material_balances_available
  ON public.material_stock_balances(outlet_id,material_id,location_id);

ALTER TABLE public.material_stock_movements
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id),
  ADD COLUMN IF NOT EXISTS location_id BIGINT REFERENCES public.inventory_locations(id),
  ADD COLUMN IF NOT EXISTS to_location_id BIGINT REFERENCES public.inventory_locations(id),
  ADD COLUMN IF NOT EXISTS lot_id BIGINT REFERENCES public.material_lots(id),
  ADD COLUMN IF NOT EXISTS payment_account_id BIGINT,
  ADD COLUMN IF NOT EXISTS paid_amount BIGINT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS idempotency_key TEXT;
ALTER TABLE public.material_stock_movements
  ALTER COLUMN quantity TYPE NUMERIC(20,6),
  ALTER COLUMN unit_cost TYPE NUMERIC(20,8);
ALTER TABLE public.material_stock_movements
  DROP CONSTRAINT IF EXISTS material_stock_movements_movement_type_check;
ALTER TABLE public.material_stock_movements
  ADD CONSTRAINT material_stock_movements_movement_type_check
  CHECK (movement_type IN ('RECEIVE','CONSUME','ADJUST','TRANSFER_IN','TRANSFER_OUT',
    'ISSUE_TO_BATCH','RETURN_FROM_BATCH','PACKAGING_ISSUE','ADJUSTMENT_IN','ADJUSTMENT_OUT','WASTE'));
UPDATE public.material_stock_movements m
SET business_id=o.business_id
FROM public.outlets o
WHERE m.outlet_id=o.id AND m.business_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_material_movements_idempotency
  ON public.material_stock_movements(outlet_id,idempotency_key)
  WHERE idempotency_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_material_movements_lot_time
  ON public.material_stock_movements(lot_id,created_at DESC);

-- Existing material master rows (if any) receive zero balances in the new ledger.
INSERT INTO public.material_stock_balances (business_id,outlet_id,location_id,material_id,on_hand_qty,reserved_qty,average_unit_cost)
SELECT rm.business_id,rm.outlet_id,loc.id,rm.id,0,0,rm.average_unit_cost
FROM public.raw_materials rm
JOIN LATERAL (
  SELECT id FROM public.inventory_locations
  WHERE outlet_id=rm.outlet_id AND location_type='RAW_MATERIAL'
  ORDER BY is_default DESC,id LIMIT 1
) loc ON TRUE
WHERE rm.outlet_id IS NOT NULL
ON CONFLICT (outlet_id,location_id,material_id) DO NOTHING;

-- 5. Business product catalog; outlet products remain the POS/SKU stock records.
CREATE TABLE IF NOT EXISTS public.business_products (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT 'Produk',
  product_kind TEXT NOT NULL CHECK (product_kind IN ('BULK','PACKAGED')),
  unit TEXT NOT NULL DEFAULT 'g',
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(business_id,code),
  CHECK (length(btrim(name))>0)
);

CREATE TABLE IF NOT EXISTS public.business_product_categories (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (id, business_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_business_product_categories_business_name
  ON public.business_product_categories (business_id, lower(btrim(name)));
INSERT INTO public.business_product_categories (business_id, name)
SELECT DISTINCT business_id, COALESCE(NULLIF(btrim(category), ''), 'Produk')
FROM public.business_products ON CONFLICT DO NOTHING;
INSERT INTO public.business_product_categories (business_id, name)
SELECT b.id, 'Produk curah'
FROM public.businesses b
WHERE b.status = 'ACTIVE'
  AND NOT EXISTS (
    SELECT 1 FROM public.business_product_categories c WHERE c.business_id = b.id
  )
ON CONFLICT DO NOTHING;

ALTER TABLE public.products
  ADD COLUMN IF NOT EXISTS business_product_id BIGINT REFERENCES public.business_products(id);
INSERT INTO public.business_products (business_id,code,name,category,product_kind,unit)
SELECT o.business_id,
       COALESCE(NULLIF(btrim(p.sku),''),'LEGACY-'||p.id::text),
       p.name,p.category,'PACKAGED',COALESCE(NULLIF(p.unit,''),'pcs')
FROM public.products p
JOIN public.outlets o ON o.id=p.outlet_id
WHERE p.business_product_id IS NULL
ON CONFLICT (business_id,code) DO NOTHING;
UPDATE public.products p
SET business_product_id=bp.id
FROM public.outlets o
JOIN public.business_products bp ON bp.business_id=o.business_id
WHERE p.outlet_id=o.id AND p.business_product_id IS NULL
  AND bp.code=COALESCE(NULLIF(btrim(p.sku),''),'LEGACY-'||p.id::text);
CREATE INDEX IF NOT EXISTS idx_products_business_product ON public.products(business_product_id,outlet_id);

-- 6. Versioned recipe basis and normalized ingredient quantities.
ALTER TABLE public.production_experiments
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id);
UPDATE public.production_experiments e SET business_id=o.business_id
FROM public.outlets o WHERE e.outlet_id=o.id AND e.business_id IS NULL;

ALTER TABLE public.production_recipes
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id),
  ADD COLUMN IF NOT EXISTS business_product_id BIGINT REFERENCES public.business_products(id),
  ADD COLUMN IF NOT EXISTS basis_material_id BIGINT REFERENCES public.raw_materials(id),
  ADD COLUMN IF NOT EXISTS basis_quantity NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS basis_unit_code TEXT,
  ADD COLUMN IF NOT EXISTS basis_quantity_base NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS basis_weight_basis TEXT NOT NULL DEFAULT 'CUSTOM',
  ADD COLUMN IF NOT EXISTS recipe_status TEXT NOT NULL DEFAULT 'DRAFT',
  ADD COLUMN IF NOT EXISTS approved_by BIGINT REFERENCES public.users(id),
  ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;
UPDATE public.production_recipes r
SET business_id=o.business_id,
    business_product_id=(SELECT p.business_product_id FROM public.products p WHERE p.id=r.product_id),
    basis_weight_basis=COALESCE(
      (SELECT e.soybean_weight_basis FROM public.production_experiments e WHERE e.id=r.experiment_id),
      'CUSTOM'
    )
FROM public.outlets o
WHERE r.outlet_id=o.id AND r.business_id IS NULL;
ALTER TABLE public.production_recipes ALTER COLUMN product_id DROP NOT NULL;
CREATE INDEX IF NOT EXISTS idx_production_recipes_business_status
  ON public.production_recipes(business_id,recipe_status,created_at DESC);

ALTER TABLE public.production_recipe_items
  ADD COLUMN IF NOT EXISTS input_quantity NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS input_unit_code TEXT,
  ADD COLUMN IF NOT EXISTS quantity_base NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS stage_code TEXT NOT NULL DEFAULT 'PREPARATION',
  ADD COLUMN IF NOT EXISTS unit_dimension TEXT;
UPDATE public.production_recipe_items
SET input_quantity=quantity,
    input_unit_code=unit,
    quantity_base=quantity,
    unit_dimension='MASS'
WHERE quantity_base IS NULL;
ALTER TABLE public.production_recipe_items
  ALTER COLUMN quantity TYPE NUMERIC(20,6),
  ALTER COLUMN input_quantity TYPE NUMERIC(20,6),
  ALTER COLUMN quantity_base TYPE NUMERIC(20,6);
CREATE INDEX IF NOT EXISTS idx_recipe_items_material ON public.production_recipe_items(material_id,recipe_id);

-- 7. Batch basis, immutable recipe snapshot, WIP allocations and bulk output.
ALTER TABLE public.production_batches
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id),
  ADD COLUMN IF NOT EXISTS business_product_id BIGINT REFERENCES public.business_products(id),
  ADD COLUMN IF NOT EXISTS basis_material_id BIGINT REFERENCES public.raw_materials(id),
  ADD COLUMN IF NOT EXISTS planned_basis_quantity NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS planned_basis_unit_code TEXT,
  ADD COLUMN IF NOT EXISTS planned_basis_quantity_base NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS actual_basis_quantity_base NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS recipe_snapshot JSONB,
  ADD COLUMN IF NOT EXISTS bulk_good_output_g NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS bulk_rejected_output_g NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS bulk_crumb_output_g NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS bulk_unit_cost_per_g NUMERIC(20,8),
  ADD COLUMN IF NOT EXISTS released_bulk_at TIMESTAMPTZ;
UPDATE public.production_batches b
SET business_id=o.business_id,
    business_product_id=(SELECT p.business_product_id FROM public.products p WHERE p.id=b.product_id)
FROM public.outlets o
WHERE b.outlet_id=o.id AND b.business_id IS NULL;
ALTER TABLE public.production_batches ALTER COLUMN product_id DROP NOT NULL;
ALTER TABLE public.production_batches ALTER COLUMN planned_output_qty SET DEFAULT 0;
ALTER TABLE public.production_batches DROP CONSTRAINT IF EXISTS production_batches_planned_output_qty_check;
ALTER TABLE public.production_batches ADD CONSTRAINT production_batches_planned_output_qty_check CHECK (planned_output_qty>=0);
ALTER TABLE public.production_batches DROP CONSTRAINT IF EXISTS production_batches_status_check;
ALTER TABLE public.production_batches ADD CONSTRAINT production_batches_status_check
  CHECK (status IN ('DRAFT','IN_PROGRESS','READY_FOR_QC','QUALITY_HOLD','RELEASED','REJECTED','CANCELLED',
    'COMPLETED_PENDING_QC','AVAILABLE_FOR_PACKAGING','PARTIALLY_PACKAGED','PACKAGED'));
CREATE INDEX IF NOT EXISTS idx_production_batches_business_status
  ON public.production_batches(business_id,outlet_id,status,created_at DESC);

ALTER TABLE public.production_batch_materials
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id),
  ADD COLUMN IF NOT EXISTS input_unit_code TEXT,
  ADD COLUMN IF NOT EXISTS planned_qty_base NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS issued_qty_base NUMERIC(20,6) NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS actual_qty_base NUMERIC(20,6),
  ADD COLUMN IF NOT EXISTS waste_qty_base NUMERIC(20,6) NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS returned_qty_base NUMERIC(20,6) NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS stage_code TEXT NOT NULL DEFAULT 'PREPARATION';
UPDATE public.production_batch_materials bm
SET business_id=o.business_id,
    input_unit_code=COALESCE(bm.unit,'g'),
    planned_qty_base=bm.planned_qty
FROM public.outlets o
WHERE bm.outlet_id=o.id AND bm.business_id IS NULL;
ALTER TABLE public.production_batch_materials ALTER COLUMN planned_qty TYPE NUMERIC(20,6);
ALTER TABLE public.production_batch_materials ALTER COLUMN actual_qty TYPE NUMERIC(20,6);
ALTER TABLE public.production_batch_materials ALTER COLUMN unit_cost_snapshot TYPE NUMERIC(20,8);

CREATE TABLE IF NOT EXISTS public.production_batch_process_steps (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id) ON DELETE CASCADE,
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id) ON DELETE CASCADE,
  step_code TEXT NOT NULL,
  step_name TEXT NOT NULL,
  sequence_no SMALLINT NOT NULL CHECK (sequence_no > 0),
  status TEXT NOT NULL DEFAULT 'PENDING'
    CHECK (status IN ('PENDING','IN_PROGRESS','COMPLETED')),
  started_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,
  started_by BIGINT REFERENCES public.users(id),
  completed_by BIGINT REFERENCES public.users(id),
  note TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (batch_id, step_code),
  UNIQUE (batch_id, sequence_no),
  CHECK (
    (status = 'PENDING' AND completed_at IS NULL) OR
    (status = 'IN_PROGRESS' AND completed_at IS NULL) OR
    (status = 'COMPLETED' AND completed_at IS NOT NULL)
  )
);
CREATE INDEX IF NOT EXISTS idx_production_batch_process_steps_timeline
  ON public.production_batch_process_steps (business_id, outlet_id, batch_id, sequence_no);

CREATE TABLE IF NOT EXISTS public.production_batch_measurements (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id) ON DELETE CASCADE,
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id) ON DELETE CASCADE,
  step_code TEXT NOT NULL,
  measurement_code TEXT NOT NULL,
  measured_value NUMERIC(20,6) NOT NULL CHECK (measured_value>=0),
  input_unit_code TEXT NOT NULL REFERENCES public.measurement_units(code),
  measured_value_base NUMERIC(20,6) NOT NULL CHECK (measured_value_base>=0),
  unit_code TEXT NOT NULL REFERENCES public.measurement_units(code),
  scale_resolution_base NUMERIC(20,6) CHECK (scale_resolution_base IS NULL OR scale_resolution_base>0),
  notes TEXT NOT NULL DEFAULT '',
  measured_by BIGINT REFERENCES public.users(id),
  measured_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  supersedes_measurement_id BIGINT REFERENCES public.production_batch_measurements(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (length(btrim(step_code))>0),
  CHECK (length(btrim(measurement_code))>0),
  CHECK (supersedes_measurement_id IS NULL OR supersedes_measurement_id<>id)
);
CREATE INDEX IF NOT EXISTS idx_production_batch_measurements_history
  ON public.production_batch_measurements(batch_id,measurement_code,measured_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS idx_production_batch_measurements_tenant
  ON public.production_batch_measurements(business_id,outlet_id,batch_id);

CREATE TABLE IF NOT EXISTS public.production_recipe_yield_profiles (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  recipe_id BIGINT NOT NULL REFERENCES public.production_recipes(id) ON DELETE CASCADE,
  expected_cooked_soybean_yield_min_ratio NUMERIC(20,10) NOT NULL CHECK (expected_cooked_soybean_yield_min_ratio>0),
  expected_cooked_soybean_yield_max_ratio NUMERIC(20,10) NOT NULL CHECK (expected_cooked_soybean_yield_max_ratio>=expected_cooked_soybean_yield_min_ratio),
  expected_bulk_output_yield_min_ratio NUMERIC(20,10) NOT NULL CHECK (expected_bulk_output_yield_min_ratio>0),
  expected_bulk_output_yield_max_ratio NUMERIC(20,10) NOT NULL CHECK (expected_bulk_output_yield_max_ratio>=expected_bulk_output_yield_min_ratio),
  source_type TEXT NOT NULL DEFAULT 'OWNER_HYPOTHESIS'
    CHECK (source_type IN ('OWNER_HYPOTHESIS','VALIDATED_PROCESS_STANDARD')),
  source_notes TEXT NOT NULL DEFAULT '',
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(recipe_id)
);
CREATE INDEX IF NOT EXISTS idx_production_recipe_yield_profiles_tenant
  ON public.production_recipe_yield_profiles(business_id,recipe_id);

CREATE TABLE IF NOT EXISTS public.production_batch_material_allocations (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id),
  batch_material_id BIGINT NOT NULL REFERENCES public.production_batch_materials(id),
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  material_lot_id BIGINT NOT NULL REFERENCES public.material_lots(id),
  source_location_id BIGINT NOT NULL REFERENCES public.inventory_locations(id),
  wip_location_id BIGINT NOT NULL REFERENCES public.inventory_locations(id),
  issued_qty NUMERIC(20,6) NOT NULL CHECK (issued_qty>0),
  consumed_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (consumed_qty>=0),
  returned_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (returned_qty>=0),
  waste_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (waste_qty>=0),
  unit_cost_snapshot NUMERIC(20,8) NOT NULL CHECK (unit_cost_snapshot>=0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (consumed_qty+returned_qty+waste_qty<=issued_qty)
);
CREATE INDEX IF NOT EXISTS idx_batch_material_allocations_batch
  ON public.production_batch_material_allocations(batch_id,batch_material_id);

CREATE TABLE IF NOT EXISTS public.bulk_inventory_lots (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  business_product_id BIGINT NOT NULL REFERENCES public.business_products(id),
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id),
  lot_code TEXT NOT NULL,
  produced_qty_g NUMERIC(20,6) NOT NULL CHECK (produced_qty_g>=0),
  available_qty_g NUMERIC(20,6) NOT NULL CHECK (available_qty_g>=0),
  reserved_qty_g NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (reserved_qty_g>=0),
  unit_cost_per_g NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (unit_cost_per_g>=0),
  total_cost BIGINT NOT NULL DEFAULT 0 CHECK (total_cost>=0),
  status TEXT NOT NULL DEFAULT 'AVAILABLE' CHECK (status IN ('AVAILABLE','HOLD','DEPLETED','REJECTED')),
  produced_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,lot_code),
  UNIQUE(batch_id),
  CHECK (reserved_qty_g<=available_qty_g)
);
CREATE INDEX IF NOT EXISTS idx_bulk_inventory_available
  ON public.bulk_inventory_lots(outlet_id,business_product_id,produced_at,id)
  WHERE status='AVAILABLE' AND available_qty_g>0;

-- 8. Packaging recipe/BOM and packaging run.
CREATE TABLE IF NOT EXISTS public.packaging_profiles (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  source_business_product_id BIGINT NOT NULL REFERENCES public.business_products(id),
  packaged_business_product_id BIGINT NOT NULL REFERENCES public.business_products(id),
  package_type TEXT NOT NULL,
  net_weight_g NUMERIC(20,6) NOT NULL CHECK (net_weight_g>0),
  bulk_product_qty_per_pack_g NUMERIC(20,6) NOT NULL CHECK (bulk_product_qty_per_pack_g>0 AND bulk_product_qty_per_pack_g<=net_weight_g),
  version INTEGER NOT NULL DEFAULT 1 CHECK (version>0),
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(business_id,code,version),
  CHECK (length(btrim(name))>0)
);
CREATE INDEX IF NOT EXISTS idx_packaging_profiles_business_active
  ON public.packaging_profiles(business_id,is_active,source_business_product_id);

CREATE TABLE IF NOT EXISTS public.packaging_profile_items (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  profile_id BIGINT NOT NULL REFERENCES public.packaging_profiles(id) ON DELETE CASCADE,
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  component_type TEXT NOT NULL DEFAULT 'PACKAGING_COMPONENT'
    CHECK (component_type IN ('PRODUCT_INGREDIENT','PACKAGING_COMPONENT')),
  quantity_per_pack_base NUMERIC(20,6) NOT NULL CHECK (quantity_per_pack_base>0),
  unit_code TEXT NOT NULL REFERENCES public.measurement_units(code),
  note TEXT NOT NULL DEFAULT '',
  UNIQUE(profile_id,material_id)
);

CREATE TABLE IF NOT EXISTS public.packaging_profile_outlets (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  profile_id BIGINT NOT NULL REFERENCES public.packaging_profiles(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  product_id BIGINT NOT NULL REFERENCES public.products(id),
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(profile_id,outlet_id),
  UNIQUE(product_id)
);

ALTER TABLE public.products
  ADD COLUMN IF NOT EXISTS packaging_profile_id BIGINT REFERENCES public.packaging_profiles(id);

CREATE TABLE IF NOT EXISTS public.packaging_runs (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  run_code TEXT NOT NULL,
  bulk_lot_id BIGINT NOT NULL REFERENCES public.bulk_inventory_lots(id),
  profile_id BIGINT NOT NULL REFERENCES public.packaging_profiles(id),
  product_id BIGINT NOT NULL REFERENCES public.products(id),
  status TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','IN_PROGRESS','COMPLETED_PENDING_QC','QUALITY_HOLD','RELEASED','CANCELLED')),
  target_pack_count INTEGER NOT NULL CHECK (target_pack_count>0),
  planned_bulk_qty_g NUMERIC(20,6) NOT NULL CHECK (planned_bulk_qty_g>0),
  issued_bulk_qty_g NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (issued_bulk_qty_g>=0),
  actual_bulk_used_g NUMERIC(20,6),
  returned_bulk_qty_g NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (returned_bulk_qty_g>=0),
  good_pack_count INTEGER NOT NULL DEFAULT 0 CHECK (good_pack_count>=0),
  rejected_pack_count INTEGER NOT NULL DEFAULT 0 CHECK (rejected_pack_count>=0),
  total_packaging_cost BIGINT NOT NULL DEFAULT 0 CHECK (total_packaging_cost>=0),
  total_cost BIGINT NOT NULL DEFAULT 0 CHECK (total_cost>=0),
  unit_cost BIGINT NOT NULL DEFAULT 0 CHECK (unit_cost>=0),
  atomic_recorded BOOLEAN NOT NULL DEFAULT FALSE,
  selling_price_snapshot BIGINT NOT NULL DEFAULT 0 CHECK (selling_price_snapshot>=0),
  gross_profit_per_pack_snapshot BIGINT NOT NULL DEFAULT 0,
  gross_margin_percentage_snapshot NUMERIC(12,4) NOT NULL DEFAULT 0,
  bulk_waste_qty_g NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (bulk_waste_qty_g>=0),
  notes TEXT NOT NULL DEFAULT '',
  created_by BIGINT REFERENCES public.users(id),
  started_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,
  released_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,run_code)
);

CREATE TABLE IF NOT EXISTS public.packaging_run_materials (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  packaging_run_id BIGINT NOT NULL REFERENCES public.packaging_runs(id) ON DELETE CASCADE,
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  planned_qty_base NUMERIC(20,6) NOT NULL CHECK (planned_qty_base>0),
  issued_qty_base NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (issued_qty_base>=0),
  actual_qty_base NUMERIC(20,6),
  waste_qty_base NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (waste_qty_base>=0),
  unit_code TEXT NOT NULL REFERENCES public.measurement_units(code),
  unit_cost_snapshot NUMERIC(20,8),
  total_cost_snapshot BIGINT,
  UNIQUE(packaging_run_id,material_id)
);

CREATE TABLE IF NOT EXISTS public.packaging_run_material_allocations (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  packaging_run_id BIGINT NOT NULL REFERENCES public.packaging_runs(id),
  run_material_id BIGINT NOT NULL REFERENCES public.packaging_run_materials(id),
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  material_lot_id BIGINT NOT NULL REFERENCES public.material_lots(id),
  source_location_id BIGINT NOT NULL REFERENCES public.inventory_locations(id),
  wip_location_id BIGINT NOT NULL REFERENCES public.inventory_locations(id),
  issued_qty NUMERIC(20,6) NOT NULL CHECK (issued_qty>0),
  consumed_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (consumed_qty>=0),
  returned_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (returned_qty>=0),
  waste_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (waste_qty>=0),
  unit_cost_snapshot NUMERIC(20,8) NOT NULL CHECK (unit_cost_snapshot>=0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (consumed_qty+returned_qty+waste_qty<=issued_qty)
);

CREATE TABLE IF NOT EXISTS public.finished_goods_lots (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  product_id BIGINT NOT NULL REFERENCES public.products(id),
  packaged_business_product_id BIGINT NOT NULL REFERENCES public.business_products(id),
  packaging_profile_id BIGINT NOT NULL REFERENCES public.packaging_profiles(id),
  packaging_run_id BIGINT NOT NULL REFERENCES public.packaging_runs(id),
  bulk_lot_id BIGINT NOT NULL REFERENCES public.bulk_inventory_lots(id),
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id),
  lot_code TEXT NOT NULL,
  total_qty INTEGER NOT NULL CHECK (total_qty>=0),
  available_qty INTEGER NOT NULL CHECK (available_qty>=0),
  unit_cost BIGINT NOT NULL CHECK (unit_cost>=0),
  total_cost BIGINT NOT NULL CHECK (total_cost>=0),
  packed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  expires_at DATE,
  status TEXT NOT NULL DEFAULT 'AVAILABLE' CHECK (status IN ('AVAILABLE','HOLD','DEPLETED','REJECTED')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,lot_code),
  UNIQUE(packaging_run_id),
  CHECK (available_qty<=total_qty)
);
CREATE INDEX IF NOT EXISTS idx_finished_goods_lots_fefo
  ON public.finished_goods_lots(outlet_id,product_id,expires_at,packed_at,id)
  WHERE status='AVAILABLE' AND available_qty>0;

-- 9. POS item-level lineage and request idempotency.
ALTER TABLE public.transactions
  ADD COLUMN IF NOT EXISTS idempotency_key TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_transactions_idempotency
  ON public.transactions(cashier_id,idempotency_key)
  WHERE idempotency_key IS NOT NULL;

ALTER TABLE public.transaction_items
  ADD COLUMN IF NOT EXISTS finished_goods_lot_id BIGINT REFERENCES public.finished_goods_lots(id),
  ADD COLUMN IF NOT EXISTS production_batch_id BIGINT REFERENCES public.production_batches(id),
  ADD COLUMN IF NOT EXISTS packaging_run_id BIGINT REFERENCES public.packaging_runs(id),
  ADD COLUMN IF NOT EXISTS total_cost_snapshot BIGINT;

ALTER TABLE public.stock_movements
  ADD COLUMN IF NOT EXISTS finished_goods_lot_id BIGINT REFERENCES public.finished_goods_lots(id);

-- 10. Simple business finance ledger: payment flows only. Inventory purchases
--     remain assets; production cost moves into inventory/COGS and is not
--     duplicated as an operating expense.
CREATE TABLE IF NOT EXISTS public.business_financial_accounts (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  payment_method TEXT CHECK (payment_method IN ('CASH','QRIS','DEBIT')),
  current_balance BIGINT NOT NULL DEFAULT 0,
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,code)
);

INSERT INTO public.business_financial_accounts (business_id,outlet_id,code,name,payment_method)
SELECT o.business_id,o.id,v.code,v.name,v.method
FROM public.outlets o
CROSS JOIN (VALUES ('CASH','Kas Tunai','CASH'),('QRIS','QRIS','QRIS'),('DEBIT','Kartu Debit','DEBIT')) v(code,name,method)
ON CONFLICT (outlet_id,code) DO NOTHING;

ALTER TABLE public.material_stock_movements
  DROP CONSTRAINT IF EXISTS material_movements_payment_account_fkey;
ALTER TABLE public.material_stock_movements
  ADD CONSTRAINT material_movements_payment_account_fkey
  FOREIGN KEY (payment_account_id) REFERENCES public.business_financial_accounts(id);

CREATE TABLE IF NOT EXISTS public.business_financial_movements (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  account_id BIGINT NOT NULL REFERENCES public.business_financial_accounts(id),
  direction TEXT NOT NULL CHECK (direction IN ('IN','OUT')),
  movement_type TEXT NOT NULL CHECK (movement_type IN ('POS_SALE','POS_REFUND','MATERIAL_PURCHASE','ADJUSTMENT','TRANSFER')),
  amount BIGINT NOT NULL CHECK (amount>0),
  source_type TEXT NOT NULL,
  source_id BIGINT NOT NULL,
  reference TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  user_id BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(account_id,movement_type,source_type,source_id,direction)
);
CREATE INDEX IF NOT EXISTS idx_financial_movements_outlet_time
  ON public.business_financial_movements(outlet_id,created_at DESC);

-- 11. Harden tenant boundaries on business-scoped operational data.
ALTER TABLE public.production_recipes ALTER COLUMN business_id SET NOT NULL;
ALTER TABLE public.production_batches ALTER COLUMN business_id SET NOT NULL;
ALTER TABLE public.production_experiments ALTER COLUMN business_id SET NOT NULL;
ALTER TABLE public.production_batch_materials ALTER COLUMN business_id SET NOT NULL;

-- 12. RLS + no browser Data API grants; only the trusted Go backend uses DB access.
ALTER TABLE public.businesses ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.business_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.outlet_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.measurement_units ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.material_categories ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.inventory_locations ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.material_unit_conversions ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.material_lots ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.material_stock_balances ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.business_products ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.business_product_categories ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_batch_process_steps ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_batch_measurements ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_recipe_yield_profiles ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_batch_material_allocations ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.bulk_inventory_lots ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.packaging_profiles ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.packaging_profile_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.packaging_profile_outlets ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.packaging_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.packaging_run_materials ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.packaging_run_material_allocations ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.finished_goods_lots ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.business_financial_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.business_financial_movements ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON TABLE
 public.businesses, public.business_members, public.outlet_members,
 public.measurement_units, public.material_categories, public.inventory_locations, public.material_unit_conversions,
 public.material_lots, public.material_stock_balances, public.business_products, public.business_product_categories,
 public.production_batch_material_allocations, public.bulk_inventory_lots,
 public.packaging_profiles, public.packaging_profile_items, public.packaging_profile_outlets,
 public.packaging_runs, public.packaging_run_materials, public.packaging_run_material_allocations,
 public.finished_goods_lots, public.business_financial_accounts, public.business_financial_movements,
 public.production_batch_process_steps, public.production_batch_measurements,
 public.production_recipe_yield_profiles
FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.business_product_categories_id_seq, public.production_batch_process_steps_id_seq,
 public.production_batch_measurements_id_seq, public.production_recipe_yield_profiles_id_seq
FROM anon, authenticated, service_role;

COMMIT;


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
  CHECK (result='PASS' OR length(btrim(observed))>0)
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
  damaged_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (damaged_qty>=0),
  short_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (short_qty>=0),
  received_note TEXT NOT NULL DEFAULT '',
  unit_cost_snapshot NUMERIC(20,8) NOT NULL CHECK (unit_cost_snapshot>=0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT inventory_transfer_items_receipt_total_check
    CHECK (received_qty+damaged_qty+short_qty<=planned_qty),
  CHECK (
    (item_type='MATERIAL' AND material_lot_id IS NOT NULL AND bulk_lot_id IS NULL AND finished_goods_lot_id IS NULL)
    OR (item_type='BULK' AND material_lot_id IS NULL AND bulk_lot_id IS NOT NULL AND finished_goods_lot_id IS NULL)
    OR (item_type='FINISHED_GOOD' AND material_lot_id IS NULL AND bulk_lot_id IS NULL AND finished_goods_lot_id IS NOT NULL AND destination_product_id IS NOT NULL)
  )
);
ALTER TABLE public.inventory_transfer_items
  ADD COLUMN IF NOT EXISTS damaged_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (damaged_qty>=0),
  ADD COLUMN IF NOT EXISTS short_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (short_qty>=0),
  ADD COLUMN IF NOT EXISTS received_note TEXT NOT NULL DEFAULT '';
ALTER TABLE public.inventory_transfer_items
  DROP CONSTRAINT IF EXISTS inventory_transfer_items_receipt_total_check;
ALTER TABLE public.inventory_transfer_items
  ADD CONSTRAINT inventory_transfer_items_receipt_total_check
  CHECK (received_qty+damaged_qty+short_qty<=planned_qty);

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


BEGIN;
ALTER TABLE public.production_recipes
  ADD COLUMN IF NOT EXISTS starch_addition_stage TEXT NOT NULL DEFAULT 'AFTER_FERMENTATION',
  ADD COLUMN IF NOT EXISTS source_reference TEXT NOT NULL DEFAULT '';
ALTER TABLE public.production_recipes
  DROP CONSTRAINT IF EXISTS production_recipes_recipe_status_check;
ALTER TABLE public.production_recipes
  ADD CONSTRAINT production_recipes_recipe_status_check
  CHECK (recipe_status IN ('DRAFT','APPROVED','ARCHIVED'));
COMMIT;


BEGIN;
ALTER TABLE public.production_batch_costs
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id);

UPDATE public.production_batch_costs c
SET business_id=o.business_id
FROM public.outlets o
WHERE c.outlet_id=o.id AND c.business_id IS NULL;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.production_batch_costs WHERE business_id IS NULL) THEN
    RAISE EXCEPTION 'Production batch cost rows could not be mapped to business tenant';
  END IF;
END $$;

ALTER TABLE public.production_batch_costs ALTER COLUMN business_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_production_batch_costs_business
  ON public.production_batch_costs(business_id,outlet_id,batch_id);

ALTER TABLE public.production_batch_costs ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.production_batch_costs FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.production_batch_costs_id_seq FROM anon, authenticated, service_role;
COMMIT;


BEGIN;
DROP INDEX IF EXISTS public.idx_transactions_idempotency;
CREATE UNIQUE INDEX idx_transactions_idempotency
  ON public.transactions(cashier_id,outlet_id,idempotency_key)
  WHERE idempotency_key IS NOT NULL;
COMMIT;


-- 13. Permission overrides and immutable transaction return traceability.
BEGIN;

CREATE TABLE IF NOT EXISTS public.outlet_member_permissions (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id) ON DELETE CASCADE,
  user_id BIGINT NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
  permission_key TEXT NOT NULL,
  is_allowed BOOLEAN NOT NULL,
  granted_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,user_id,permission_key),
  CHECK (length(permission_key) BETWEEN 3 AND 80)
);
CREATE INDEX IF NOT EXISTS idx_outlet_member_permissions_user
  ON public.outlet_member_permissions(outlet_id,user_id);

CREATE TABLE IF NOT EXISTS public.transaction_returns (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  transaction_id BIGINT NOT NULL UNIQUE REFERENCES public.transactions(id),
  reason TEXT NOT NULL DEFAULT '',
  refunded_amount BIGINT NOT NULL CHECK (refunded_amount >= 0),
  processed_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_transaction_returns_outlet_time
  ON public.transaction_returns(outlet_id,created_at DESC);

CREATE TABLE IF NOT EXISTS public.transaction_return_items (
  id BIGSERIAL PRIMARY KEY,
  transaction_return_id BIGINT NOT NULL REFERENCES public.transaction_returns(id) ON DELETE CASCADE,
  transaction_item_id BIGINT NOT NULL REFERENCES public.transaction_items(id),
  product_id BIGINT NOT NULL REFERENCES public.products(id),
  finished_goods_lot_id BIGINT REFERENCES public.finished_goods_lots(id),
  quantity INTEGER NOT NULL CHECK (quantity > 0),
  disposition TEXT NOT NULL CHECK (disposition IN ('NOT_RETURNED','RESTOCK','QUARANTINE','WASTE')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(transaction_return_id,transaction_item_id)
);

ALTER TABLE public.outlet_member_permissions ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.transaction_returns ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.transaction_return_items ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON TABLE
  public.outlet_member_permissions,
  public.transaction_returns,
  public.transaction_return_items
FROM anon, authenticated, service_role;

COMMIT;


-- Ensure recipe ingredient rows inherit and enforce the parent tenant boundary.
ALTER TABLE public.production_recipe_items
  ADD COLUMN IF NOT EXISTS business_id BIGINT;

UPDATE public.production_recipe_items ri
SET business_id = r.business_id
FROM public.production_recipes r
WHERE r.id = ri.recipe_id
  AND ri.business_id IS NULL;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.production_recipe_items WHERE business_id IS NULL) THEN
    RAISE EXCEPTION 'production_recipe_items contains rows without a business scope';
  END IF;
END $$;

ALTER TABLE public.production_recipe_items
  ALTER COLUMN business_id SET NOT NULL;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid='public.production_recipe_items'::regclass
      AND conname='production_recipe_items_business_id_fkey'
  ) THEN
    ALTER TABLE public.production_recipe_items
      ADD CONSTRAINT production_recipe_items_business_id_fkey
      FOREIGN KEY (business_id) REFERENCES public.businesses(id);
  END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_production_recipe_items_business_recipe
  ON public.production_recipe_items(business_id, recipe_id);

ALTER TABLE public.production_recipe_items ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.production_recipe_items FROM anon, authenticated, service_role;
