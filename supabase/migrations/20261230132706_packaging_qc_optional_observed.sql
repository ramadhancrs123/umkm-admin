BEGIN;
ALTER TABLE public.packaging_run_checks
  DROP CONSTRAINT IF EXISTS packaging_run_checks_observed_check;
ALTER TABLE public.packaging_run_checks
  ADD CONSTRAINT packaging_run_checks_observed_when_not_pass
  CHECK (result = 'PASS' OR length(btrim(observed)) > 0);
COMMIT;
