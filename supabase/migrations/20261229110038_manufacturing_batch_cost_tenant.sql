BEGIN;
ALTER TABLE public.production_batch_costs
  ADD COLUMN IF NOT EXISTS business_id BIGINT REFERENCES public.businesses(id);

UPDATE public.production_batch_costs c
SET business_id=o.business_id
FROM public.outlets o
WHERE c.outlet_id=o.id AND c.business_id IS NULL;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.production_batch_costs WHERE business_id IS NULL) THEN
    RAISE EXCEPTION 'Production batch cost rows could not be mapped to business tenant';
  END IF;
END $$;

ALTER TABLE public.production_batch_costs ALTER COLUMN business_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_production_batch_costs_business
  ON public.production_batch_costs(business_id,outlet_id,batch_id);

ALTER TABLE public.production_batch_costs ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.production_batch_costs FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.production_batch_costs_id_seq FROM anon, authenticated, service_role;
COMMIT;