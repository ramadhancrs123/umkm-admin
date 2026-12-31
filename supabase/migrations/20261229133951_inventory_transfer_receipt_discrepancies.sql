BEGIN;

ALTER TABLE public.inventory_transfer_items
  ADD COLUMN IF NOT EXISTS damaged_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (damaged_qty>=0),
  ADD COLUMN IF NOT EXISTS short_qty NUMERIC(20,6) NOT NULL DEFAULT 0 CHECK (short_qty>=0),
  ADD COLUMN IF NOT EXISTS received_note TEXT NOT NULL DEFAULT '';

ALTER TABLE public.inventory_transfer_items
  DROP CONSTRAINT IF EXISTS inventory_transfer_items_receipt_total_check;
ALTER TABLE public.inventory_transfer_items
  ADD CONSTRAINT inventory_transfer_items_receipt_total_check
  CHECK (received_qty+damaged_qty+short_qty<=planned_qty);

COMMENT ON COLUMN public.inventory_transfer_items.received_qty IS
  'Jumlah baik yang disetujui penerima dan masuk saldo yang dapat digunakan/dijual.';
COMMENT ON COLUMN public.inventory_transfer_items.damaged_qty IS
  'Jumlah fisik diterima tetapi rusak; dicatat pada lokasi/lot karantina, bukan stok tersedia.';
COMMENT ON COLUMN public.inventory_transfer_items.short_qty IS
  'Jumlah barang yang direncanakan dikirim tetapi tidak diterima (selisih/hilang).';
COMMENT ON COLUMN public.inventory_transfer_items.received_note IS
  'Alasan/catatan penerimaan untuk menjelaskan selisih atau kerusakan.';

COMMIT;