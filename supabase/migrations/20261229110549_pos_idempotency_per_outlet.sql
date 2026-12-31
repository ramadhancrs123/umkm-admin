BEGIN;
DROP INDEX IF EXISTS public.idx_transactions_idempotency;
CREATE UNIQUE INDEX idx_transactions_idempotency
  ON public.transactions(cashier_id,outlet_id,idempotency_key)
  WHERE idempotency_key IS NOT NULL;
COMMIT;