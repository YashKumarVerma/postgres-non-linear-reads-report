#!/bin/sh
# Server must run with wal_level=logical. Prints one STALE line per stale read.
set -e
CLIENTS=${CLIENTS:-32}
RATE=${RATE:-7000}
SECS=${SECS:-30}
cd "$(dirname "$0")"
psql -U postgres -d postgres -q -f setup.sql >/dev/null
timeout $((SECS + 6)) ./consumer.sh > stale.log 2>&1 &
sleep 1
pgbench -U postgres -d postgres -n -c "$CLIENTS" -j 8 -R "$RATE" -T "$SECS" -f writer.sql 2>&1 | grep -E "actually processed"
wait || true
cat stale.log
echo "stale_reads=$(grep -c STALE stale.log || true)"
