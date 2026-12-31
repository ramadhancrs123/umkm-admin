-- Adopt the Keripik Tempe Sagu production QC standard and permit blank
-- observations for PASS results. Existing legacy check codes and their rows
-- remain intact for historical/legacy production records.
BEGIN;

DO $$
DECLARE
  constraint_row RECORD;
BEGIN
  FOR constraint_row IN
    SELECT conname
    FROM pg_constraint
    WHERE conrelid = 'public.production_batch_checks'::regclass
      AND contype = 'c'
      AND (
        pg_get_constraintdef(oid) ILIKE '%check_code%'
        OR pg_get_constraintdef(oid) ILIKE '%btrim(observed)%'
      )
  LOOP
    EXECUTE format(
      'ALTER TABLE public.production_batch_checks DROP CONSTRAINT %I',
      constraint_row.conname
    );
  END LOOP;
END $$;

ALTER TABLE public.production_batch_checks
  ADD CONSTRAINT production_batch_checks_code_allowed
  CHECK (check_code IN (
    'RAW_MATERIAL','FERMENTATION','SLICING','FRYING','COOLING','PACKAGING',
    'OIL_DRAINING','TEXTURE_MOISTURE','COLOR_DONENESS','AROMA_TASTE',
    'PHYSICAL_INTEGRITY','PREPACK_TEMP'
  ));

ALTER TABLE public.production_batch_checks
  ADD CONSTRAINT production_batch_checks_observed_when_not_pass
  CHECK (result = 'PASS' OR length(btrim(observed)) > 0);

COMMIT;
