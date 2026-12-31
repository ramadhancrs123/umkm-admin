-- Business-scoped material category master.
-- Existing raw_materials.category values are preserved and linked to IDs.
BEGIN;

CREATE TABLE IF NOT EXISTS public.material_categories (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(id,business_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_material_categories_business_name
  ON public.material_categories(business_id, lower(btrim(name)));

ALTER TABLE public.raw_materials
  ADD COLUMN IF NOT EXISTS category_id BIGINT;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname='raw_materials_category_business_fkey'
      AND conrelid='public.raw_materials'::regclass
  ) THEN
    ALTER TABLE public.raw_materials
      ADD CONSTRAINT raw_materials_category_business_fkey
      FOREIGN KEY (category_id,business_id)
      REFERENCES public.material_categories(id,business_id);
  END IF;
END $$;

-- Preserve existing category labels and assign one category per business.
INSERT INTO public.material_categories(business_id,name)
SELECT DISTINCT rm.business_id,
       COALESCE(NULLIF(btrim(rm.category),''),'Bahan utama')
FROM public.raw_materials rm
WHERE rm.business_id IS NOT NULL
ON CONFLICT DO NOTHING;

UPDATE public.raw_materials rm
SET category_id=mc.id
FROM public.material_categories mc
WHERE rm.category_id IS NULL
  AND mc.business_id=rm.business_id
  AND lower(btrim(mc.name))=lower(btrim(COALESCE(NULLIF(btrim(rm.category),''),'Bahan utama')));

ALTER TABLE public.raw_materials ALTER COLUMN category_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_raw_materials_category_business
  ON public.raw_materials(category_id,business_id);

ALTER TABLE public.material_categories ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.material_categories FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.material_categories_id_seq FROM anon, authenticated, service_role;

COMMIT;