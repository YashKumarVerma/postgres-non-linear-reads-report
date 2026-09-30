#!/bin/sh
# Throwaway cluster with logical decoding on port 5499.
set -e
D=${PGDATA_DIR:-./pgdata}
[ -d "$D" ] || initdb -D "$D" -U postgres --auth=trust >/dev/null
pg_ctl -D "$D" -l "$D/log" -w -o "-p 5499 -c wal_level=logical -c max_wal_senders=10 -c max_replication_slots=10" start
