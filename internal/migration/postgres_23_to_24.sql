-- Explicit compatible operation extension; do not apply runtime DDL.
BEGIN;
DO $$ BEGIN
 IF (SELECT MAX(version) FROM schema_version) NOT IN (23,24) THEN
  RAISE EXCEPTION 'Expected schema 23 or 24';
 END IF;
END $$;
ALTER TABLE software_tasks DROP CONSTRAINT IF EXISTS software_tasks_operation_check;
ALTER TABLE software_tasks ADD CONSTRAINT software_tasks_operation_check
 CHECK (operation IN ('install','upgrade','repair','uninstall'));
INSERT INTO schema_version(version,applied_at) VALUES (24,now()) ON CONFLICT(version) DO NOTHING;
COMMIT;
