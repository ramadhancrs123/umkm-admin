BEGIN;

-- Only migrate batches where the former system had auto-started the first
-- step and no operator has completed any step. Leave genuine history intact.
CREATE TEMP TABLE eligible_kitchen_batches ON COMMIT DROP AS
SELECT b.id AS batch_id, b.business_id, b.outlet_id
FROM public.production_batches b
WHERE b.status = 'IN_PROGRESS'
  AND (
    SELECT COUNT(*)
    FROM public.production_batch_process_steps s
    WHERE s.batch_id = b.id AND s.business_id = b.business_id AND s.outlet_id = b.outlet_id
  ) = 11
  AND (
    SELECT COUNT(*) FILTER (WHERE s.status = 'COMPLETED')
    FROM public.production_batch_process_steps s
    WHERE s.batch_id = b.id AND s.business_id = b.business_id AND s.outlet_id = b.outlet_id
  ) = 0
  AND (
    SELECT COUNT(*) FILTER (WHERE s.status = 'IN_PROGRESS' AND s.step_code = 'SORTING_WEIGHING')
    FROM public.production_batch_process_steps s
    WHERE s.batch_id = b.id AND s.business_id = b.business_id AND s.outlet_id = b.outlet_id
  ) = 1
  AND (
    SELECT COUNT(*) FILTER (WHERE s.status = 'PENDING')
    FROM public.production_batch_process_steps s
    WHERE s.batch_id = b.id AND s.business_id = b.business_id AND s.outlet_id = b.outlet_id
  ) = 10;

DELETE FROM public.production_batch_process_steps old
USING eligible_kitchen_batches eligible
WHERE old.batch_id = eligible.batch_id
  AND old.business_id = eligible.business_id
  AND old.outlet_id = eligible.outlet_id;

INSERT INTO public.production_batch_process_steps
  (business_id, outlet_id, batch_id, step_code, step_name, sequence_no, status)
SELECT
  eligible.business_id,
  eligible.outlet_id,
  eligible.batch_id,
  plan.step_code,
  plan.step_name,
  plan.sequence_no,
  'PENDING'
FROM eligible_kitchen_batches eligible
CROSS JOIN (VALUES
  ('SORTING_WEIGHING', 'Sortir dan penimbangan', 1),
  ('SOAKING_1', 'Perendaman I', 2),
  ('INITIAL_BOILING', 'Perebusan awal', 3),
  ('SOAKING_2', 'Perendaman II', 4),
  ('CLEANING', 'Pembersihan', 5),
  ('SOAKING_3', 'Perendaman III', 6),
  ('DRAINING_MIXING', 'Penirisan dan pencampuran bahan', 7),
  ('FERMENTATION', 'Fermentasi', 8),
  ('SLICING', 'Pengirisan', 9),
  ('FRYING', 'Penggorengan', 10),
  ('PACKAGING', 'Pengemasan', 11),
  ('FINISHED', 'Selesai', 12)
) AS plan(step_code, step_name, sequence_no);

COMMIT;
