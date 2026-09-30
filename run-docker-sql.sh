#!/bin/sh
# SQL-only repro (pgbench + pg_recvlogical + psql) against each Postgres image.
VERSIONS=${VERSIONS:-"16 17 18 19beta4"}
for v in $VERSIONS; do
  docker rm -f walrace-sql >/dev/null 2>&1
  docker run -d --name walrace-sql -e POSTGRES_HOST_AUTH_METHOD=trust postgres:$v -c wal_level=logical >/dev/null
  until docker exec walrace-sql pg_isready -U postgres -h 127.0.0.1 >/dev/null 2>&1; do sleep 1; done
  sleep 2
  docker cp "$(dirname "$0")/sql" walrace-sql:/sql >/dev/null
  echo "== $(docker exec walrace-sql postgres --version)"
  docker exec walrace-sql /sql/repro.sh
  docker rm -f walrace-sql >/dev/null
done
