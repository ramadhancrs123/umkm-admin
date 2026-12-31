BEGIN;

CREATE TABLE IF NOT EXISTS public.outlet_member_permissions (
  id BIGSERIAL PRIMARY KEY,
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id) ON DELETE CASCADE,
  user_id BIGINT NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
  permission_key TEXT NOT NULL,
  is_allowed BOOLEAN NOT NULL,
  granted_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(outlet_id,user_id,permission_key),
  CHECK (length(permission_key) BETWEEN 3 AND 80)
);
CREATE INDEX IF NOT EXISTS idx_outlet_member_permissions_user
  ON public.outlet_member_permissions(outlet_id,user_id);

CREATE TABLE IF NOT EXISTS public.transaction_returns (
  id BIGSERIAL PRIMARY KEY,
  business_id BIGINT NOT NULL REFERENCES public.businesses(id),
  outlet_id BIGINT NOT NULL REFERENCES public.outlets(id),
  transaction_id BIGINT NOT NULL UNIQUE REFERENCES public.transactions(id),
  reason TEXT NOT NULL DEFAULT '',
  refunded_amount BIGINT NOT NULL CHECK (refunded_amount >= 0),
  processed_by BIGINT REFERENCES public.users(id),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_transaction_returns_outlet_time
  ON public.transaction_returns(outlet_id,created_at DESC);

CREATE TABLE IF NOT EXISTS public.transaction_return_items (
  id BIGSERIAL PRIMARY KEY,
  transaction_return_id BIGINT NOT NULL REFERENCES public.transaction_returns(id) ON DELETE CASCADE,
  transaction_item_id BIGINT NOT NULL REFERENCES public.transaction_items(id),
  product_id BIGINT NOT NULL REFERENCES public.products(id),
  finished_goods_lot_id BIGINT REFERENCES public.finished_goods_lots(id),
  quantity INTEGER NOT NULL CHECK (quantity > 0),
  disposition TEXT NOT NULL CHECK (disposition IN ('NOT_RETURNED','RESTOCK','QUARANTINE','WASTE')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE(transaction_return_id,transaction_item_id)
);

ALTER TABLE public.outlet_member_permissions ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.transaction_returns ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.transaction_return_items ENABLE ROW LEVEL SECURITY;

REVOKE ALL ON TABLE
  public.outlet_member_permissions,
  public.transaction_returns,
  public.transaction_return_items
FROM anon, authenticated, service_role;

COMMIT;