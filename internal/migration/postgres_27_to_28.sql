-- Preserve message ownership and cascade deletion; attachments are bounded by the AI service.
BEGIN;
DO $$ BEGIN
 IF (SELECT COALESCE(MAX(version),0) FROM schema_version) NOT IN (27,28) THEN
  RAISE EXCEPTION 'Expected schema 27 or 28';
 END IF;
END $$;
ALTER TABLE ai_messages ADD COLUMN IF NOT EXISTS images_json text NOT NULL DEFAULT '[]';
INSERT INTO schema_version(version,applied_at) VALUES (28,now()) ON CONFLICT(version) DO UPDATE SET applied_at=EXCLUDED.applied_at;
COMMIT;
