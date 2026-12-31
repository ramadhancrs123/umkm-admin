CREATE TABLE IF NOT EXISTS users (
        id BIGSERIAL PRIMARY KEY,
        name TEXT NOT NULL,
        email TEXT NOT NULL UNIQUE,
        password_hash TEXT NOT NULL,
        role TEXT NOT NULL DEFAULT 'CASHIER' CHECK (role IN ('OWNER','CASHIER','DEVELOPER')),
        is_active BOOLEAN NOT NULL DEFAULT TRUE,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE TABLE IF NOT EXISTS products (
        id BIGSERIAL PRIMARY KEY,
        name TEXT NOT NULL,
        sku TEXT UNIQUE,
        category TEXT NOT NULL DEFAULT 'Umum',
        price BIGINT NOT NULL DEFAULT 0 CHECK (price >= 0),
        cost BIGINT NOT NULL DEFAULT 0 CHECK (cost >= 0),
        stock INT NOT NULL DEFAULT 0 CHECK (stock >= 0),
        min_stock INT NOT NULL DEFAULT 5 CHECK (min_stock >= 0),
        unit TEXT NOT NULL DEFAULT 'pcs',
        is_active BOOLEAN NOT NULL DEFAULT TRUE,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE TABLE IF NOT EXISTS transactions (
        id BIGSERIAL PRIMARY KEY,
        receipt_no TEXT NOT NULL UNIQUE,
        cashier_id BIGINT NOT NULL REFERENCES users(id),
        subtotal BIGINT NOT NULL DEFAULT 0,
        discount BIGINT NOT NULL DEFAULT 0,
        total BIGINT NOT NULL DEFAULT 0,
        payment_method TEXT NOT NULL DEFAULT 'CASH' CHECK (payment_method IN ('CASH','QRIS','DEBIT')),
        paid_amount BIGINT NOT NULL DEFAULT 0,
        change_amount BIGINT NOT NULL DEFAULT 0,
        status TEXT NOT NULL DEFAULT 'COMPLETED',
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE TABLE IF NOT EXISTS transaction_items (
        id BIGSERIAL PRIMARY KEY,
        transaction_id BIGINT NOT NULL REFERENCES transactions(id) ON DELETE CASCADE,
        product_id BIGINT NOT NULL REFERENCES products(id),
        product_name TEXT NOT NULL,
        price BIGINT NOT NULL,
        qty INT NOT NULL CHECK (qty > 0),
        subtotal BIGINT NOT NULL
    );

CREATE TABLE IF NOT EXISTS stock_movements (
        id BIGSERIAL PRIMARY KEY,
        product_id BIGINT NOT NULL REFERENCES products(id),
        type TEXT NOT NULL CHECK (type IN ('IN','OUT','ADJUST')),
        qty INT NOT NULL,
        unit_cost BIGINT,
        note TEXT NOT NULL DEFAULT '',
        user_id BIGINT NOT NULL REFERENCES users(id),
        transaction_id BIGINT REFERENCES transactions(id),
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE TABLE IF NOT EXISTS audit_logs (
        id BIGSERIAL PRIMARY KEY,
        user_id BIGINT REFERENCES users(id),
        action TEXT NOT NULL,
        entity TEXT NOT NULL DEFAULT '',
        entity_id TEXT NOT NULL DEFAULT '',
        detail TEXT NOT NULL DEFAULT '',
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE TABLE IF NOT EXISTS product_images (
        id BIGSERIAL PRIMARY KEY,
        product_id BIGINT NOT NULL REFERENCES products(id) ON DELETE CASCADE,
        mime_type TEXT NOT NULL DEFAULT 'image/jpeg',
        data BYTEA NOT NULL,
        is_thumb BOOLEAN NOT NULL DEFAULT FALSE,
        sort_order INT NOT NULL DEFAULT 0,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE SEQUENCE IF NOT EXISTS receipt_seq START 1;

ALTER TABLE products ADD COLUMN IF NOT EXISTS unit TEXT NOT NULL DEFAULT 'pcs';

ALTER TABLE stock_movements ADD COLUMN IF NOT EXISTS unit_cost BIGINT;

ALTER TABLE stock_movements ADD COLUMN IF NOT EXISTS transaction_id BIGINT REFERENCES transactions(id);

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_role_check;

ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('OWNER','CASHIER','DEVELOPER'));

CREATE INDEX IF NOT EXISTS idx_products_name ON products(name);

CREATE INDEX IF NOT EXISTS idx_transactions_created ON transactions(created_at DESC);

CREATE INDEX IF NOT EXISTS idx_tx_items_tx ON transaction_items(transaction_id);

CREATE INDEX IF NOT EXISTS idx_stock_movements_product ON stock_movements(product_id);

CREATE INDEX IF NOT EXISTS idx_stock_movements_tx ON stock_movements(transaction_id);

CREATE INDEX IF NOT EXISTS idx_product_images_product ON product_images(product_id);

CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_logs(created_at DESC);

ALTER TABLE transactions ADD COLUMN IF NOT EXISTS claim_code TEXT;

ALTER TABLE transactions ADD COLUMN IF NOT EXISTS handover_status TEXT;

ALTER TABLE transactions ADD COLUMN IF NOT EXISTS handover_confirmed_at TIMESTAMPTZ;

ALTER TABLE transactions ADD COLUMN IF NOT EXISTS handover_confirmed_by BIGINT REFERENCES users(id);

ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;

CREATE UNIQUE INDEX IF NOT EXISTS idx_transactions_claim_code
        ON transactions(claim_code) WHERE claim_code IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_transactions_handover_status
        ON transactions(handover_status) WHERE handover_status IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_transactions_cashier ON transactions(cashier_id);

CREATE TABLE IF NOT EXISTS handover_events (
        id BIGSERIAL PRIMARY KEY,
        transaction_id BIGINT NOT NULL REFERENCES transactions(id) ON DELETE CASCADE,
        kind TEXT NOT NULL CHECK (kind IN ('STAFF_SERVE','BUYER_CONFIRM','COURIER_CLAIM','BUYER_DISPUTE')),
        method TEXT NOT NULL DEFAULT 'IN_APP' CHECK (method IN ('IN_APP','PUBLIC')),
        actor_role TEXT,
        actor_id BIGINT REFERENCES users(id),
        buyer_name TEXT,
        signature_data TEXT,
        note TEXT,
        user_agent TEXT,
        ip TEXT,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE INDEX IF NOT EXISTS idx_handover_events_tx
        ON handover_events(transaction_id, created_at);

CREATE TABLE IF NOT EXISTS outlets (
        id BIGSERIAL PRIMARY KEY,
        name TEXT NOT NULL,
        address TEXT NOT NULL DEFAULT '',
        phone TEXT NOT NULL DEFAULT '',
        logo_mime_type TEXT,
        logo_data BYTEA,
        logo_version INT NOT NULL DEFAULT 0,
        is_active BOOLEAN NOT NULL DEFAULT TRUE,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

ALTER TABLE users ADD COLUMN IF NOT EXISTS outlet_id BIGINT REFERENCES outlets(id);

CREATE INDEX IF NOT EXISTS idx_users_outlet ON users(outlet_id);

CREATE INDEX IF NOT EXISTS idx_outlets_name ON outlets(name);

ALTER TABLE products ADD COLUMN IF NOT EXISTS outlet_id BIGINT REFERENCES outlets(id);

ALTER TABLE transactions ADD COLUMN IF NOT EXISTS outlet_id BIGINT REFERENCES outlets(id);

UPDATE products SET outlet_id = (
            SELECT id FROM outlets ORDER BY created_at ASC, id ASC LIMIT 1
        ) WHERE outlet_id IS NULL;

UPDATE transactions SET outlet_id = (
            SELECT id FROM outlets ORDER BY created_at ASC, id ASC LIMIT 1
        ) WHERE outlet_id IS NULL;

CREATE INDEX IF NOT EXISTS idx_products_outlet ON products(outlet_id);

CREATE INDEX IF NOT EXISTS idx_transactions_outlet ON transactions(outlet_id);

ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS outlet_id BIGINT REFERENCES outlets(id);

UPDATE audit_logs a SET outlet_id = u.outlet_id
        FROM users u
        WHERE a.user_id = u.id AND a.outlet_id IS NULL AND u.outlet_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_audit_outlet ON audit_logs(outlet_id);

-- Legacy Prisma tables are intentionally preserved by this baseline migration.

ALTER TABLE users ADD COLUMN IF NOT EXISTS photo_mime_type TEXT;

ALTER TABLE users ADD COLUMN IF NOT EXISTS photo_data BYTEA;

ALTER TABLE users ADD COLUMN IF NOT EXISTS photo_version INT NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS chat_history (
        id BIGSERIAL PRIMARY KEY,
        user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        outlet_id BIGINT REFERENCES outlets(id),
        role TEXT NOT NULL CHECK (role IN ('USER','ASSISTANT')),
        content TEXT NOT NULL,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE INDEX IF NOT EXISTS idx_chat_history_user_time ON chat_history(user_id, created_at DESC);

ALTER TABLE products DROP CONSTRAINT IF EXISTS products_sku_key;

DROP INDEX IF EXISTS idx_products_sku;

CREATE UNIQUE INDEX IF NOT EXISTS idx_products_outlet_sku
        ON products(outlet_id, sku) WHERE sku IS NOT NULL;

ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS ip TEXT;

CREATE TABLE IF NOT EXISTS dbheartbeat (
        id BIGSERIAL PRIMARY KEY,
        waktu TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        ke TEXT NOT NULL,
        sebab TEXT NOT NULL,
        gagal INT NOT NULL DEFAULT 0,
        baris INT NOT NULL DEFAULT 0
    );

CREATE TABLE IF NOT EXISTS sessions (
        id TEXT PRIMARY KEY,
        user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        token_id TEXT NOT NULL DEFAULT '',
        ip TEXT NOT NULL DEFAULT '',
        user_agent TEXT NOT NULL DEFAULT '',
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        revoked_at TIMESTAMPTZ,
        expires_at TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '24 hours'
    );

CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);

CREATE INDEX IF NOT EXISTS idx_sessions_active ON sessions(expires_at) WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS flags (
        key TEXT PRIMARY KEY,
        value BOOLEAN NOT NULL DEFAULT FALSE,
        updated_by BIGINT REFERENCES users(id),
        updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE TABLE IF NOT EXISTS settings (
        key TEXT PRIMARY KEY,
        value TEXT NOT NULL,
        updated_by BIGINT REFERENCES users(id),
        updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
    );

CREATE TABLE IF NOT EXISTS user_identities (
        user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
        provider TEXT NOT NULL CHECK (provider IN ('google', 'apple')),
        subject TEXT NOT NULL,
        email TEXT NOT NULL DEFAULT '',
        email_verified BOOLEAN NOT NULL DEFAULT FALSE,
        created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
        PRIMARY KEY (provider, subject),
        UNIQUE (user_id, provider)
    );

ALTER TABLE user_identities
        ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';

ALTER TABLE user_identities
        ADD COLUMN IF NOT EXISTS picture_url TEXT NOT NULL DEFAULT '';

-- Security model: only the private Go backend connects using the PostgreSQL owner role.
-- Do not expose these application tables through Supabase Data API.
REVOKE ALL ON SCHEMA public FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.users FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.products FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.transactions FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.transaction_items FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.stock_movements FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.audit_logs FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.product_images FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.handover_events FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.outlets FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.chat_history FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.dbheartbeat FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.sessions FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.flags FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.settings FROM anon, authenticated, service_role;
REVOKE ALL ON TABLE public.user_identities FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.users_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.products_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.transactions_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.transaction_items_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.stock_movements_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.audit_logs_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.product_images_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.handover_events_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.outlets_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.chat_history_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.dbheartbeat_id_seq FROM anon, authenticated, service_role;
REVOKE ALL ON SEQUENCE public.receipt_seq FROM anon, authenticated, service_role;

ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public
  REVOKE ALL ON TABLES FROM anon, authenticated, service_role;
ALTER DEFAULT PRIVILEGES FOR ROLE postgres IN SCHEMA public
  REVOKE ALL ON SEQUENCES FROM anon, authenticated, service_role;

-- RLS is enabled as defense-in-depth. Go connects server-side as postgres;
-- direct SQL access remains governed by Go authentication and authorization.
ALTER TABLE public.users ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.products ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.transactions ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.transaction_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.stock_movements ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.audit_logs ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.product_images ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.handover_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.outlets ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.chat_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.dbheartbeat ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.flags ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.settings ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.user_identities ENABLE ROW LEVEL SECURITY;
