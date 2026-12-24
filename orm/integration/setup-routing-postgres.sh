#!/bin/sh
set -eu

COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.routing-postgres.yml}"
PROJECT="${PROJECT:-lgobase-routing-postgres}"

if command -v docker-compose >/dev/null 2>&1; then
  compose() { docker-compose "$@"; }
else
  compose() { docker compose "$@"; }
fi

compose -p "$PROJECT" -f "$COMPOSE_FILE" up -d postgres-route-primary

i=0
while ! compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T postgres-route-primary \
    pg_isready -U postgres -d orm_test >/dev/null 2>&1
do
  i=$((i + 1))
  if [ "$i" -ge 60 ]; then
    echo "timed out waiting for postgres primary" >&2
    exit 1
  fi
  sleep 2
done

compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T postgres-route-primary \
  psql -U postgres -d orm_test -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE replicator WITH REPLICATION LOGIN PASSWORD 'repl_password';
SQL

compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T postgres-route-primary sh -c \
  "printf '%s\\n' 'host replication replicator 0.0.0.0/0 scram-sha-256' >> \"\$PGDATA/pg_hba.conf\""
compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T postgres-route-primary \
  psql -U postgres -d orm_test -v ON_ERROR_STOP=1 -c 'SELECT pg_reload_conf();'

compose -p "$PROJECT" -f "$COMPOSE_FILE" up -d postgres-route-replica-01 postgres-route-replica-02

echo "PostgreSQL routing topology is ready"
echo "primary  127.0.0.1:55543"
echo "replica1 127.0.0.1:55544"
echo "replica2 127.0.0.1:55545"
