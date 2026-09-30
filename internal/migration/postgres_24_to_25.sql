-- Explicit operation extension, existing VM identity and budgets are unchanged.
BEGIN;
DO $$ BEGIN
 IF (SELECT MAX(version) FROM schema_version) NOT IN (24,25) THEN
  RAISE EXCEPTION 'Expected schema 24 or 25';
 END IF;
END $$;
ALTER TABLE vmlab_operations DROP CONSTRAINT IF EXISTS vmlab_operations_operation_check;
ALTER TABLE vmlab_operations ADD CONSTRAINT vmlab_operations_operation_check
 CHECK (operation IN ('create','start','stop','restart','delete','retain-delete'));
INSERT INTO schema_version(version,applied_at) VALUES (25,now()) ON CONFLICT(version) DO NOTHING;
COMMIT;
