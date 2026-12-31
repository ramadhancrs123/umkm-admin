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