BEGIN;
CREATE TABLE IF NOT EXISTS public.production_batch_process_steps (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id) ON DELETE CASCADE,
  batch_id BIGINT NOT NULL REFERENCES public.production_batches(id) ON DELETE CASCADE,
  step_code TEXT NOT NULL,
  step_name TEXT NOT NULL,
  sequence_no SMALLINT NOT NULL CHECK (sequence_no > 0),
  status TEXT NOT NULL DEFAULT 'PENDING'
    CHECK (status IN ('PENDING','IN_PROGRESS','COMPLETED')),
  started_at TIMESTAMPTZ,
  completed_at TIMESTAMPTZ,
  started_by BIGINT REFERENCES public.users(id),
  completed_by BIGINT REFERENCES public.users(id),
  note TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (batch_id, step_code),
  UNIQUE (batch_id, sequence_no),
  CHECK (
    (status = 'PENDING' AND completed_at IS NULL) OR
    (status = 'IN_PROGRESS' AND completed_at IS NULL) OR
    (status = 'COMPLETED' AND completed_at IS NOT NULL)
  )
);
CREATE INDEX IF NOT EXISTS idx_production_batch_process_steps_timeline
  ON public.production_batch_process_steps (business_id, outlet_id, batch_id, sequence_no);
ALTER TABLE public.production_batch_process_steps ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.production_batch_process_steps FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.production_batch_process_steps_id_seq FROM anon, authenticated, service_role;
INSERT INTO public.production_batch_process_steps
  (business_id, outlet_id, batch_id, step_code, step_name, sequence_no, status, started_at)
SELECT
  b.business_id, b.outlet_id, b.id, s.step_code, s.step_name, s.sequence_no,
  CASE WHEN s.sequence_no = 1 THEN 'IN_PROGRESS' ELSE 'PENDING' END,
  CASE WHEN s.sequence_no = 1 THEN COALESCE(b.started_at, NOW()) ELSE NULL END
FROM public.production_batches b
CROSS JOIN (VALUES
  ('SORTING_WEIGHING', 'Sortasi dan penimbangan', 1),
  ('BOILING', 'Perebusan awal', 2),
  ('SOAKING', 'Perendaman', 3),
  ('WASHING_DRAINING', 'Pencucian dan penirisan', 4),
  ('COOLING_INOCULATION', 'Pendinginan dan pemberian ragi', 5),
  ('FERMENTATION', 'Fermentasi', 6),
  ('STARCH_MIXING_MOLDING', 'Pencampuran pati dan pencetakan', 7),
  ('DRYING', 'Pengeringan', 8),
  ('SLICING', 'Pengirisan', 9),
  ('FRYING', 'Penggorengan', 10),
  ('DRAINING_COOLING', 'Penirisan dan pendinginan akhir', 11)
) AS s(step_code, step_name, sequence_no)
WHERE b.status = 'IN_PROGRESS'
ON CONFLICT (batch_id, step_code) DO NOTHING;
COMMIT;