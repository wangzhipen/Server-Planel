-- Add owner-scoped SSH credentials for self-service VM provisioning.
-- Existing rows stay owner_id NULL and remain administrator-managed.
BEGIN;
DO $$ BEGIN
 IF (SELECT COALESCE(MAX(version),0) FROM schema_version) NOT IN (25,26) THEN
  RAISE EXCEPTION 'Expected schema 25 or 26';
 END IF;
END $$;
ALTER TABLE credentials ADD COLUMN IF NOT EXISTS owner_id text;
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='credentials_owner_id_fkey' AND conrelid='credentials'::regclass) THEN
  ALTER TABLE credentials ADD CONSTRAINT credentials_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE RESTRICT;
 END IF;
END $$;
CREATE INDEX IF NOT EXISTS credentials_owner_id ON credentials(owner_id);
INSERT INTO schema_version(version,applied_at) VALUES (26,now()) ON CONFLICT(version) DO NOTHING;
COMMIT;
