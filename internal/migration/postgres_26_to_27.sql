-- Schema 27 adds the PostgreSQL system log store required by the V1.1 log center.
BEGIN;
DO $$ BEGIN
 IF (SELECT COALESCE(MAX(version),0) FROM schema_version) NOT IN (26,27) THEN
  RAISE EXCEPTION 'Expected schema 26 or 27';
 END IF;
END $$;
CREATE TABLE IF NOT EXISTS system_logs (
 id text PRIMARY KEY,
 source text NOT NULL,
 level text NOT NULL CHECK (level IN ('info','warn','error')),
 user_id text,
 host_id text,
 task_id text,
 message text NOT NULL,
 created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS system_logs_created ON system_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS system_logs_host_created ON system_logs(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS system_logs_source_created ON system_logs(source, created_at DESC);
INSERT INTO schema_version(version,applied_at) VALUES (27,now())
 ON CONFLICT(version) DO UPDATE SET applied_at=EXCLUDED.applied_at;
COMMIT;
