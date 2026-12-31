-- Food-manufacturing traceability metrics for tempeh-sago chips.
ALTER TABLE public.production_experiments
  ADD COLUMN IF NOT EXISTS soybean_weight_basis TEXT NOT NULL DEFAULT 'DRY_SOYBEAN_INPUT',
  ADD COLUMN IF NOT EXISTS starch_addition_stage TEXT NOT NULL DEFAULT 'AFTER_FERMENTATION',
  ADD COLUMN IF NOT EXISTS source_reference TEXT NOT NULL DEFAULT '';

ALTER TABLE public.production_batches
  ADD COLUMN IF NOT EXISTS soybean_dry_weight_g NUMERIC(14,3) CHECK (soybean_dry_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS soybean_cooked_drained_weight_g NUMERIC(14,3) CHECK (soybean_cooked_drained_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS soybean_after_fermentation_weight_g NUMERIC(14,3) CHECK (soybean_after_fermentation_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS sago_flour_weight_g NUMERIC(14,3) CHECK (sago_flour_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS tapioca_flour_weight_g NUMERIC(14,3) CHECK (tapioca_flour_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS starter_weight_g NUMERIC(14,3) CHECK (starter_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS sliced_mix_weight_g NUMERIC(14,3) CHECK (sliced_mix_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS fried_gross_weight_g NUMERIC(14,3) CHECK (fried_gross_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS saleable_weight_g NUMERIC(14,3) CHECK (saleable_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS rejected_weight_g NUMERIC(14,3) CHECK (rejected_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS crumb_weight_g NUMERIC(14,3) CHECK (crumb_weight_g >= 0),
  ADD COLUMN IF NOT EXISTS package_net_weight_g NUMERIC(14,3) CHECK (package_net_weight_g >= 0);

CREATE TABLE IF NOT EXISTS public.production_experiment_measurements (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  experiment_id BIGINT NOT NULL REFERENCES public.production_experiments(id) ON DELETE CASCADE,
  process_stage TEXT NOT NULL CHECK (process_stage IN (
    'PREPARATION','SOAKING','BOILING','FERMENTATION','DRYING',
    'SLICING','FRYING','COOLING','PACKAGING','FINAL'
  )),
  parameter TEXT NOT NULL,
  measured_value NUMERIC(14,3) NOT NULL,
  unit TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  measured_by BIGINT REFERENCES public.users(id),
  measured_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (length(btrim(parameter)) > 0),
  CHECK (length(btrim(unit)) > 0)
);

CREATE INDEX IF NOT EXISTS idx_production_experiment_measurements
  ON public.production_experiment_measurements(experiment_id, measured_at DESC, id DESC);

ALTER TABLE public.production_experiment_measurements ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.production_experiment_measurements
  FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.production_experiment_measurements_id_seq
  FROM anon, authenticated, service_role;