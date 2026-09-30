# Row not visible to a new snapshot after its transactional logical decoding message has been streamed

**PostgreSQL version:** 18.6 (also reproduced on 16.15, 17.11, 19beta4, 14.18)
**Operating system:** Linux 6.10.14 aarch64, Debian 13 (official `postgres` Docker image)

## Description

A transaction updates a row, calls `pg_logical_emit_message(true, ...)` with the row's new version, and commits. A client streaming the slot with `pg_recvlogical` receives the message and then runs a `SELECT` on that row from a separate ordinary session (READ COMMITTED, autocommit, same server). Occasionally that `SELECT` returns the row version from before the update.

So a transaction's changes can be invisible to a new snapshot taken after the client has received that transaction's decoded output.

We hit this in production, where a service uses transactional logical messages as an outbox. The consumer re-reads the row when it gets the message, and sometimes reads stale data. Our current workaround is to sleep 100 ms before the read.

## Expected behaviour

Once `pg_recvlogical` has received the decoded message from transaction X, a new snapshot taken after that point sees X as committed. The `SELECT` should never return a version lower than the one in the message.

## Actual behaviour

SQL-only repro (`./run-docker-sql.sh`), one 30-second run per version, 32 pgbench clients rate-limited to 7000 tps:

| Version | Messages | Stale reads |
|---|---|---|
| 16.15 | 210309 | 28 |
| 17.11 | 210321 | 14 |
| 18.6 | 210108 | 21 |
| 19beta4 | 209800 | 13 |

Sample output (16.15; every stale read is exactly one version behind):

```
STALE id=9 message_version=497 select_returned=496
STALE id=10 message_version=974 select_returned=973
STALE id=9 message_version=1072 select_returned=1071
```

Go client (`main.go`, pgx + pglogrepl, pgoutput with `messages 'true'`, 8 writers, no rate limit, 16000 messages per run, 3 runs per version, `./run-docker.sh`):

| Version | Stale reads per run | Row visible within |
|---|---|---|
| 16.15 | 12-25 | 2.9 ms |
| 17.11 | 15-26 | 2.9 ms |
| 18.6 | 26-38 | 5.4 ms |
| 19beta4 | 15-21 | 2.2 ms |
| 14.18 (Homebrew, macOS) | 12-20 | 1.3 ms |

With the Go client:

- a single writer never reproduced it (16000 messages x 3 runs per version);
- reading with `SELECT ... FOR SHARE` instead of a plain `SELECT` never reproduced it (3 runs per version).

## Configuration

Default `postgresql.conf` from the official image, plus only:

```
-c wal_level=logical
```

`synchronous_commit = on` (default), `synchronous_standby_names = ''` (default). No standbys, no other replication clients.

## Steps to reproduce

```sh
docker run -d --name walrace -e POSTGRES_HOST_AUTH_METHOD=trust \
  postgres:18 -c wal_level=logical
docker cp sql walrace:/sql
docker exec walrace /sql/repro.sh
```

Or run every version in one go: `./run-docker-sql.sh` (SQL-only) and `./run-docker.sh` (Go client).

[`sql/setup.sql`](sql/setup.sql)

```sql
DROP TABLE IF EXISTS txn;
CREATE TABLE txn (id bigint PRIMARY KEY, version bigint NOT NULL);
INSERT INTO txn SELECT g, 0 FROM generate_series(1, 64) g;
SELECT pg_drop_replication_slot('wal_race') FROM pg_replication_slots WHERE slot_name = 'wal_race';
SELECT pg_create_logical_replication_slot('wal_race', 'test_decoding');
```

[`sql/writer.sql`](sql/writer.sql) (pgbench script; each client owns row `client_id + 1`)

```sql
BEGIN;
UPDATE txn SET version = version + 1 WHERE id = :client_id + 1 RETURNING version \gset
SELECT pg_logical_emit_message(true, 'wal_race', (:client_id + 1) || ':' || :version);
COMMIT;
```

[`sql/consumer.sh`](sql/consumer.sh): each streamed message becomes a `SELECT` in one long-lived psql session, which prints a row only when the version read is older than the message's.

```sh
pg_recvlogical -U postgres -d postgres -S wal_race --start -f - -F 0 \
  | sed -un 's/^message: transactional: 1 prefix: wal_race, sz: [0-9]* content:\([0-9]*\):\([0-9]*\)$/SELECT '"'"'STALE id=\1 message_version=\2 select_returned='"'"' || version FROM txn WHERE id = \1 AND version < \2;/p' \
  | psql -U postgres -d postgres -At
```

[`sql/repro.sh`](sql/repro.sh)

```sh
psql -U postgres -d postgres -q -f setup.sql >/dev/null
timeout 36 ./consumer.sh > stale.log 2>&1 &
sleep 1
pgbench -U postgres -d postgres -n -c 32 -j 8 -R 7000 -T 30 -f writer.sql | grep "actually processed"
wait || true
cat stale.log
echo "stale_reads=$(grep -c STALE stale.log || true)"
```

pgbench is rate-limited because the single psql session in `consumer.sh` cannot keep up with unthrottled pgbench. If psql falls behind, it reads each row long after the message arrives, and nothing reproduces.

## Platform

- Host: Apple M4 Pro, 24 GB RAM, macOS 27.0
- Docker Desktop 28.3.2; VM: Linux 6.10.14-linuxkit aarch64, 12 CPUs, 8 GB RAM
- glibc 2.41 (Debian 13)
- Images: `postgres:16`, `postgres:17`, `postgres:18`, `postgres:19beta4`, pulled on 2026-09-29
