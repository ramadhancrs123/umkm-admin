-- Manufacturing / production management for multi-outlet UMKM OS.
-- The backend Go API is the only writer; exposed Supabase API roles stay revoked.
ALTER TABLE public.products ADD COLUMN IF NOT EXISTS barcode TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_products_outlet_barcode
  ON public.products(outlet_id, barcode)
  WHERE barcode IS NOT NULL AND btrim(barcode) <> '';
ALTER TABLE public.transaction_items ADD COLUMN IF NOT EXISTS unit_cost_snapshot BIGINT;

CREATE TABLE IF NOT EXISTS public.raw_materials (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  code TEXT NOT NULL,
  name TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT 'Bahan baku',
  unit TEXT NOT NULL,
  stock_qty NUMERIC(14,3) NOT NULL DEFAULT 0 CHECK (stock_qty >= 0),
  min_stock_qty NUMERIC(14,3) NOT NULL DEFAULT 0 CHECK (min_stock_qty >= 0),
  average_unit_cost BIGINT NOT NULL DEFAULT 0 CHECK (average_unit_cost >= 0),
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id, code),
  CHECK (length(btrim(name)) > 0),
  CHECK (length(btrim(unit)) > 0)
);
CREATE INDEX IF NOT EXISTS idx_raw_materials_outlet_active ON public.raw_materials(outlet_id, is_active, name);

CREATE TABLE IF NOT EXISTS public.material_stock_movements (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  movement_type TEXT NOT NULL CHECK (movement_type IN ('RECEIVE','CONSUME','ADJUST')),
  quantity NUMERIC(14,3) NOT NULL CHECK (quantity > 0),
  unit_cost BIGINT CHECK (unit_cost >= 0),
  total_cost BIGINT CHECK (total_cost >= 0),
  source_type TEXT NOT NULL DEFAULT 'MANUAL',
  source_id BIGINT,
  supplier_name TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  user_id BIGINT NOT NULL REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_material_movements_outlet_time ON public.material_stock_movements(outlet_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_material_movements_material_time ON public.material_stock_movements(material_id, created_at DESC);

CREATE TABLE IF NOT EXISTS public.production_experiments (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  code TEXT NOT NULL,
  objective TEXT NOT NULL,
  hypothesis TEXT NOT NULL DEFAULT '',
  formula_note TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'PLANNED' CHECK (status IN ('PLANNED','TESTING','EVALUATED','APPROVED','REJECTED','ARCHIVED')),
  conclusion TEXT NOT NULL DEFAULT '',
  decision TEXT NOT NULL DEFAULT '',
  experiment_date DATE NOT NULL DEFAULT CURRENT_DATE,
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id, code),
  CHECK (length(btrim(objective)) > 0)
);
CREATE INDEX IF NOT EXISTS idx_production_experiments_outlet_date ON public.production_experiments(outlet_id, experiment_date DESC);

CREATE TABLE IF NOT EXISTS public.production_recipes (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  product_id BIGINT NOT NULL REFERENCES public.products(id),
  name TEXT NOT NULL,
  version INTEGER NOT NULL CHECK (version > 0),
  basis_output_qty INTEGER NOT NULL CHECK (basis_output_qty > 0),
  instructions TEXT NOT NULL DEFAULT '',
  experiment_id BIGINT REFERENCES public.production_experiments(id),
  is_active BOOLEAN NOT NULL DEFAULT TRUE,
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id, product_id, version),
  CHECK (length(btrim(name)) > 0)
);
CREATE INDEX IF NOT EXISTS idx_production_recipes_outlet_active ON public.production_recipes(outlet_id, is_active, product_id);

CREATE TABLE IF NOT EXISTS public.production_recipe_items (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  recipe_id BIGINT NOT NULL REFERENCES public.production_recipes(id) ON DELETE CASCADE,
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  quantity NUMERIC(14,3) NOT NULL CHECK (quantity > 0),
  unit TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  UNIQUE(recipe_id, material_id)
);
CREATE INDEX IF NOT EXISTS idx_production_recipe_items_recipe ON public.production_recipe_items(recipe_id);

CREATE TABLE IF NOT EXISTS public.production_batches (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  batch_code TEXT NOT NULL,
  recipe_id BIGINT NOT NULL REFERENCES public.production_recipes(id),
  product_id BIGINT NOT NULL REFERENCES public.products(id),
  experiment_id BIGINT REFERENCES public.production_experiments(id),
  planned_output_qty INTEGER NOT NULL CHECK (planned_output_qty > 0),
  good_output_qty INTEGER NOT NULL DEFAULT 0 CHECK (good_output_qty >= 0),
  rejected_output_qty INTEGER NOT NULL DEFAULT 0 CHECK (rejected_output_qty >= 0),
  status TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','IN_PROGRESS','READY_FOR_QC','QUALITY_HOLD','RELEASED','REJECTED','CANCELLED')),
  started_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,
  released_at TIMESTAMPTZ,
  material_cost BIGINT NOT NULL DEFAULT 0 CHECK (material_cost >= 0),
  conversion_cost BIGINT NOT NULL DEFAULT 0 CHECK (conversion_cost >= 0),
  total_cost BIGINT NOT NULL DEFAULT 0 CHECK (total_cost >= 0),
  unit_cost BIGINT NOT NULL DEFAULT 0 CHECK (unit_cost >= 0),
  notes TEXT NOT NULL DEFAULT '',
  created_by BIGINT REFERENCES public.users(id),
  released_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id, batch_code)
);
CREATE INDEX IF NOT EXISTS idx_production_batches_outlet_date ON public.production_batches(outlet_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_production_batches_outlet_status ON public.production_batches(outlet_id, status);

CREATE TABLE IF NOT EXISTS public.production_batch_materials (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id) ON DELETE CASCADE,
  material_id BIGINT NOT NULL REFERENCES public.raw_materials(id),
  planned_qty NUMERIC(14,3) NOT NULL CHECK (planned_qty > 0),
  actual_qty NUMERIC(14,3) CHECK (actual_qty > 0),
  unit TEXT NOT NULL,
  unit_cost_snapshot BIGINT CHECK (unit_cost_snapshot >= 0),
  total_cost_snapshot BIGINT CHECK (total_cost_snapshot >= 0),
  UNIQUE(batch_id, material_id)
);

CREATE TABLE IF NOT EXISTS public.production_batch_costs (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id) ON DELETE CASCADE,
  category TEXT NOT NULL CHECK (category IN ('LABOUR','ENERGY','FRYING_OIL','PACKAGING','OTHER')),
  description TEXT NOT NULL,
  amount BIGINT NOT NULL CHECK (amount > 0),
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (length(btrim(description)) > 0)
);
CREATE INDEX IF NOT EXISTS idx_production_batch_costs_batch ON public.production_batch_costs(batch_id);

CREATE TABLE IF NOT EXISTS public.production_batch_checks (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id) ON DELETE CASCADE,
  check_code TEXT NOT NULL CHECK (check_code IN ('RAW_MATERIAL','FERMENTATION','SLICING','FRYING','COOLING','PACKAGING')),
  observed TEXT NOT NULL,
  result TEXT NOT NULL CHECK (result IN ('PASS','WARN','FAIL')),
  notes TEXT NOT NULL DEFAULT '',
  checked_by BIGINT REFERENCES public.users(id),
  checked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (length(btrim(observed)) > 0)
);
CREATE INDEX IF NOT EXISTS idx_production_batch_checks_latest ON public.production_batch_checks(batch_id, check_code, checked_at DESC, id DESC);

ALTER TABLE public.raw_materials ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.material_stock_movements ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_experiments ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_recipes ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_recipe_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_batches ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_batch_materials ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_batch_costs ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.production_batch_checks ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON TABLE public.raw_materials, public.material_stock_movements, public.production_experiments, public.production_recipes, public.production_recipe_items, public.production_batches, public.production_batch_materials, public.production_batch_costs, public.production_batch_checks FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.raw_materials_id_seq, public.material_stock_movements_id_seq, public.production_experiments_id_seq, public.production_recipes_id_seq, public.production_recipe_items_id_seq, public.production_batches_id_seq, public.production_batch_materials_id_seq, public.production_batch_costs_id_seq, public.production_batch_checks_id_seq FROM anon, authenticated, service_role;