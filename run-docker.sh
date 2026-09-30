#!/bin/sh
# Runs the repro against each Postgres image, client inside the same Docker network.
set -e
VERSIONS=${VERSIONS:-"16 17 18 19beta4"}
RUNS=${RUNS:-3}
CGO_ENABLED=0 GOOS=linux GOARCH=$(go env GOARCH) go build -o wal-race-linux .
docker network create walrace >/dev/null 2>&1 || true
for v in $VERSIONS; do
  docker pull -q postgres:$v >/dev/null
  docker rm -f walrace-pg >/dev/null 2>&1 || true
  docker run -d --name walrace-pg --network walrace -e POSTGRES_HOST_AUTH_METHOD=trust postgres:$v \
    -c wal_level=logical -c max_wal_senders=10 -c max_replication_slots=10 >/dev/null
  until docker exec walrace-pg pg_isready -U postgres -h 127.0.0.1 >/dev/null 2>&1; do sleep 1; done
  echo "== $(docker exec walrace-pg postgres --version)"
  for mode in "" "-forshare" "-writers 1 -iters 16000"; do
    for i in $(seq 1 $RUNS); do
      docker run --rm --network walrace -v "$PWD/wal-race-linux:/wal-race:ro" alpine /wal-race \
        -dsn "host=walrace-pg user=postgres dbname=postgres sslmode=disable" $mode 2>/dev/null | tail -1 | sed "s/^/[${mode:-default}] /"
    done
  done
  docker rm -f walrace-pg >/dev/null
done
rm -f wal-race-linux
