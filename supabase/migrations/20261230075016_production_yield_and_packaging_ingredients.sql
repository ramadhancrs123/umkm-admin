BEGIN;

-- Packaging BOM distinguishes product ingredients (e.g. seasoning) from
-- physical packaging materials (pouch, label, seal). Existing BOM rows remain
-- packaging components for backward compatibility.
ALTER TABLE public.packaging_profile_items
  ADD COLUMN IF NOT EXISTS component_type TEXT NOT NULL DEFAULT 'PACKAGING_COMPONENT';

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname='packaging_profile_items_component_type_check'
      AND conrelid='public.packaging_profile_items'::regclass
  ) THEN
    ALTER TABLE public.packaging_profile_items
      ADD CONSTRAINT packaging_profile_items_component_type_check
      CHECK (component_type IN ('PRODUCT_INGREDIENT','PACKAGING_COMPONENT'));
  END IF;
END $$;

-- The profile net weight includes product ingredients. This field stores only
-- the amount drawn from the bulk lot, preventing seasoning from being added on
-- top of the declared net weight.
ALTER TABLE public.packaging_profiles
  ADD COLUMN IF NOT EXISTS bulk_product_qty_per_pack_g NUMERIC(20,6);

UPDATE public.packaging_profiles p
SET bulk_product_qty_per_pack_g = p.net_weight_g - COALESCE((
  SELECT SUM(i.quantity_per_pack_base)
  FROM public.packaging_profile_items i
  JOIN public.raw_materials m ON m.id=i.material_id AND m.business_id=i.business_id
  WHERE i.profile_id=p.id
    AND i.business_id=p.business_id
    AND i.component_type='PRODUCT_INGREDIENT'
    AND m.unit_dimension='MASS'
    AND m.base_unit_code='g'
),0)
WHERE p.bulk_product_qty_per_pack_g IS NULL;

ALTER TABLE public.packaging_profiles
  ALTER COLUMN bulk_product_qty_per_pack_g SET NOT NULL;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname='packaging_profiles_bulk_product_qty_positive_check'
      AND conrelid='public.packaging_profiles'::regclass
  ) THEN
    ALTER TABLE public.packaging_profiles
      ADD CONSTRAINT packaging_profiles_bulk_product_qty_positive_check
      CHECK (bulk_product_qty_per_pack_g > 0 AND bulk_product_qty_per_pack_g <= net_weight_g);
  END IF;
END $$;

-- Optional stage measurements are append-only observations. Missing values are
-- not represented as zero; estimates are computed separately from recipe and
-- validated historical batches.
CREATE TABLE IF NOT EXISTS public.production_batch_measurements (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id) ON DELETE CASCADE,
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id) ON DELETE CASCADE,
  step_code TEXT NOT NULL,
  measurement_code TEXT NOT NULL,
  measured_value NUMERIC(20,6) NOT NULL CHECK (measured_value >= 0),
  input_unit_code TEXT NOT NULL REFERENCES public.measurement_units(code),
  measured_value_base NUMERIC(20,6) NOT NULL CHECK (measured_value_base >= 0),
  unit_code TEXT NOT NULL REFERENCES public.measurement_units(code),
  scale_resolution_base NUMERIC(20,6) CHECK (scale_resolution_base IS NULL OR scale_resolution_base > 0),
  notes TEXT NOT NULL DEFAULT '',
  measured_by BIGINT REFERENCES public.users(id),
  measured_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  supersedes_measurement_id BIGINT REFERENCES public.production_batch_measurements(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (length(btrim(step_code)) > 0),
  CHECK (length(btrim(measurement_code)) > 0),
  CHECK (supersedes_measurement_id IS NULL OR supersedes_measurement_id <> id)
);

CREATE INDEX IF NOT EXISTS idx_production_batch_measurements_history
  ON public.production_batch_measurements(batch_id,measurement_code,measured_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS idx_production_batch_measurements_tenant
  ON public.production_batch_measurements(business_id,outlet_id,batch_id);

ALTER TABLE public.production_batch_measurements ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.production_batch_measurements FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.production_batch_measurements_id_seq FROM anon, authenticated, service_role;


-- Yield assumptions are version-scoped to an immutable recipe version.
-- Ratios are grams of output per gram of clean dry soybean basis. The source
-- explicitly distinguishes owner hypotheses from validated production data.
CREATE TABLE IF NOT EXISTS public.production_recipe_yield_profiles (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  recipe_id BIGINT NOT NULL REFERENCES public.production_recipes(id) ON DELETE CASCADE,
  expected_cooked_soybean_yield_min_ratio NUMERIC(20,10) NOT NULL CHECK (expected_cooked_soybean_yield_min_ratio > 0),
  expected_cooked_soybean_yield_max_ratio NUMERIC(20,10) NOT NULL CHECK (expected_cooked_soybean_yield_max_ratio >= expected_cooked_soybean_yield_min_ratio),
  expected_bulk_output_yield_min_ratio NUMERIC(20,10) NOT NULL CHECK (expected_bulk_output_yield_min_ratio > 0),
  expected_bulk_output_yield_max_ratio NUMERIC(20,10) NOT NULL CHECK (expected_bulk_output_yield_max_ratio >= expected_bulk_output_yield_min_ratio),
  source_type TEXT NOT NULL DEFAULT 'OWNER_HYPOTHESIS' CHECK (source_type IN ('OWNER_HYPOTHESIS','VALIDATED_PROCESS_STANDARD')),
  source_notes TEXT NOT NULL DEFAULT '',
  created_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(recipe_id)
);
CREATE INDEX IF NOT EXISTS idx_production_recipe_yield_profiles_tenant
  ON public.production_recipe_yield_profiles(business_id,recipe_id);
ALTER TABLE public.production_recipe_yield_profiles ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.production_recipe_yield_profiles FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.production_recipe_yield_profiles_id_seq FROM anon, authenticated, service_role;

-- Seed the explicitly supplied starting hypothesis only for the existing
-- 1:1 dry-soybean/tapioca tempe-sago recipe pattern. The numbers remain
-- labelled OWNER_HYPOTHESIS until confirmed by actual batch measurements.
INSERT INTO public.production_recipe_yield_profiles
  (business_id,recipe_id,expected_cooked_soybean_yield_min_ratio,
   expected_cooked_soybean_yield_max_ratio,expected_bulk_output_yield_min_ratio,
   expected_bulk_output_yield_max_ratio,source_type,source_notes)
SELECT r.business_id,r.id,1.6000000000,1.7000000000,1.5000000000,1.7333333333,
       'OWNER_HYPOTHESIS',
       'Hipotesis awal pemilik: kedelai matang dan tiris 1,60–1,70 kali kedelai kering bersih; hasil curah 1,50–1,733333 kali basis. Contoh 3 kg kedelai kering + 3 kg tapioka diperkirakan menghasilkan 4,5–5,2 kg produk curah. Belum tervalidasi melalui batch.'
FROM public.production_recipes r
JOIN public.raw_materials basis ON basis.id=r.basis_material_id AND basis.business_id=r.business_id
WHERE r.basis_weight_basis='DRY_SOYBEAN_INPUT'
  AND basis.unit_dimension='MASS' AND basis.base_unit_code='g'
  AND EXISTS (
    SELECT 1
    FROM public.production_recipe_items ri
    JOIN public.raw_materials starch ON starch.id=ri.material_id AND starch.business_id=ri.business_id
    WHERE ri.recipe_id=r.id AND ri.business_id=r.business_id
      AND LOWER(starch.name) LIKE '%tapioka%'
      AND ABS(ri.quantity_base-r.basis_quantity_base) <= 0.000001
  )
ON CONFLICT(recipe_id) DO NOTHING;

-- Correct the process metadata for the recorded 1:1 tapioca formula to reflect
-- the owner's documented order: starter is mixed first, tapioca is added before
-- fermentation. Existing batch snapshots and issued material allocations are
-- intentionally untouched.
UPDATE public.production_recipes r
SET starch_addition_stage='BEFORE_FERMENTATION'
WHERE r.basis_weight_basis='DRY_SOYBEAN_INPUT'
  AND r.starch_addition_stage='NOT_APPLICABLE'
  AND EXISTS (
    SELECT 1 FROM public.production_recipe_items ri
    JOIN public.raw_materials starch ON starch.id=ri.material_id AND starch.business_id=ri.business_id
    WHERE ri.recipe_id=r.id AND ri.business_id=r.business_id AND LOWER(starch.name) LIKE '%tapioka%'
  );
UPDATE public.production_recipe_items ri
SET stage_code='BEFORE_FERMENTATION'
FROM public.production_recipes r, public.raw_materials starch
WHERE ri.recipe_id=r.id AND ri.business_id=r.business_id
  AND starch.id=ri.material_id AND starch.business_id=ri.business_id
  AND r.basis_weight_basis='DRY_SOYBEAN_INPUT'
  AND r.starch_addition_stage='BEFORE_FERMENTATION'
  AND LOWER(starch.name) LIKE '%tapioka%'
  AND ri.stage_code='PREPARATION';

COMMIT;
