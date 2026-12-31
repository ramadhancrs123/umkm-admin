BEGIN;

-- Keep previously captured packaging timeline data for audit, but remove it
-- from the active kitchen sequence. The packaging module is linked by bulk_lot_id.
UPDATE public.production_batch_process_steps
SET sequence_no = 99,
    step_code = 'PACKAGING_ARCHIVED',
    step_name = 'Pengemasan (riwayat sebelumnya)',
    updated_at = NOW()
WHERE step_code = 'PACKAGING';

-- Replace the third soaking step with the second boiling step, preserving
-- the operator's actual status, timestamps, user IDs, and notes.
UPDATE public.production_batch_process_steps
SET step_code = 'SECOND_BOILING',
    step_name = 'Perebusan II',
    updated_at = NOW()
WHERE step_code = 'SOAKING_3';

-- The final kitchen step follows frying directly; packaging is handled by
-- packaging_runs and is not part of this timeline.
UPDATE public.production_batch_process_steps
SET sequence_no = 11,
    step_name = 'Selesai',
    updated_at = NOW()
WHERE step_code = 'FINISHED';

COMMIT;
