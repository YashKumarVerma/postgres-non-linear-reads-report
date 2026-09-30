#!/bin/sh
# Streams the slot via a walsender and re-reads each row in one long-lived psql session.
pg_recvlogical -U postgres -d postgres -S wal_race --start -f - -F 0 \
  | sed -un 's/^message: transactional: 1 prefix: wal_race, sz: [0-9]* content:\([0-9]*\):\([0-9]*\)$/SELECT '"'"'STALE id=\1 message_version=\2 select_returned='"'"' || version FROM txn WHERE id = \1 AND version < \2;/p' \
  | psql -U postgres -d postgres -At
