BEGIN;
UPDATE txn SET version = version + 1 WHERE id = :client_id + 1 RETURNING version \gset
SELECT pg_logical_emit_message(true, 'wal_race', (:client_id + 1) || ':' || :version);
COMMIT;
