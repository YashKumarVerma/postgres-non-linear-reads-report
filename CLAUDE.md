# postgres-non-linear-reads-report

Repro and bug report for PostgreSQL: a row update is not visible to a new snapshot after its transactional `pg_logical_emit_message` has been streamed to a logical replication client. `README.md` is the bug report itself; keep it in sync with fresh results.

Origin: upisvc `PostTxn` sleeps `POST_TXN_FETCH_DELAY` (100ms) before re-reading the txn because the fact emitted in `repository.updateWithFact` can arrive before the row is visible.

## Running

- `./run-docker-sql.sh`: SQL-only repro (`sql/`: pgbench + pg_recvlogical + psql) on `postgres:16 17 18 19beta4`. Override with `VERSIONS="..."`.
- `./run-docker.sh`: Go client (`main.go`) on the same versions, modes default / `-forshare` / single writer. `RUNS=N` per mode.
- `./run-pg.sh` + `go run .`: local Homebrew cluster on port 5499 (dev Postgres on 5432 is untouched).

## Gotchas

- Run the client inside the Docker network, never through the macOS port-forward; the race window is ~0.1-5 ms and proxy latency hides it.
- The SQL repro needs pgbench rate-limited (`-R 7000`, 32 clients). Unthrottled, the single psql consumer lags and reports 0 stale reads.
- `pg_logical_slot_get_changes` polling does not reproduce; only a streaming walsender (pg_recvlogical / pgoutput) does.
- Single writer never reproduces; concurrent committers are required.
- PG 19 is only available as `19betaN` images.
- Report text follows postgresql.org bug-reporting guidelines: facts only, no speculation about internals, self-contained SQL inline.

## Git

Remote is configured by Yash. Commit locally; push only with `git push` when asked. Port 22 to GitHub is blocked on this network.
