BEGIN;
CREATE TABLE IF NOT EXISTS public.business_product_categories (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (id, business_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_business_product_categories_business_name
  ON public.business_product_categories (business_id, lower(btrim(name)));
INSERT INTO public.business_product_categories (business_id, name)
SELECT DISTINCT business_id, COALESCE(NULLIF(btrim(category), ''), 'Produk')
FROM public.business_products ON CONFLICT DO NOTHING;
INSERT INTO public.business_product_categories (business_id, name)
SELECT b.id, 'Produk curah'
FROM public.businesses b
WHERE b.status = 'ACTIVE'
  AND NOT EXISTS (
    SELECT 1 FROM public.business_product_categories c WHERE c.business_id = b.id
  )
ON CONFLICT DO NOTHING;
ALTER TABLE public.business_product_categories ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON TABLE public.business_product_categories FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.business_product_categories_id_seq FROM anon, authenticated, service_role;
COMMIT;