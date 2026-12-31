ALTER TABLE public.production_recipe_items
  ADD COLUMN IF NOT EXISTS business_id BIGINT;

UPDATE public.production_recipe_items ri
SET business_id = r.business_id
FROM public.production_recipes r
WHERE r.id = ri.recipe_id
  AND ri.business_id IS NULL;

DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM public.production_recipe_items
    WHERE business_id IS NULL
  ) THEN
    RAISE EXCEPTION 'production_recipe_items contains rows without a business scope';
  END IF;
END $$;

ALTER TABLE public.production_recipe_items
  ALTER COLUMN business_id SET NOT NULL;

ALTER TABLE public.production_recipe_items
  ADD CONSTRAINT production_recipe_items_business_id_fkey
  FOREIGN KEY (business_id) REFERENCES public.businesses(id);

CREATE INDEX IF NOT EXISTS idx_production_recipe_items_business_recipe
  ON public.production_recipe_items(business_id, recipe_id);

ALTER TABLE public.production_recipe_items ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON TABLE public.production_recipe_items
  FROM anon, authenticated, service_role;