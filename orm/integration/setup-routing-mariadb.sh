#!/bin/sh
set -eu

COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.routing-mariadb.yml}"
PROJECT="${PROJECT:-lgobase-routing-mariadb}"

if command -v docker-compose >/dev/null 2>&1; then
  compose() { docker-compose "$@"; }
else
  compose() { docker compose "$@"; }
fi

compose -p "$PROJECT" -f "$COMPOSE_FILE" up -d

wait_for() {
  service="$1"
  i=0
  while ! compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T "$service" \
      mariadb-admin ping -h 127.0.0.1 -uroot -ppassword >/dev/null 2>&1; do
    i=$((i + 1))
    if [ "$i" -ge 60 ]; then
      echo "timed out waiting for $service" >&2
      exit 1
    fi
    sleep 2
  done
}

wait_for mariadb-route-primary
wait_for mariadb-route-replica-01
wait_for mariadb-route-replica-02

compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T mariadb-route-primary \
  mariadb -uroot -ppassword <<'SQL'
CREATE DATABASE IF NOT EXISTS orm_test;
CREATE USER IF NOT EXISTS 'orm_repl'@'%' IDENTIFIED BY 'repl_password';
GRANT REPLICATION SLAVE ON *.* TO 'orm_repl'@'%';
FLUSH PRIVILEGES;
SQL

for service in mariadb-route-replica-01 mariadb-route-replica-02; do
  compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T "$service" \
    mariadb -uroot -ppassword -e 'CREATE DATABASE IF NOT EXISTS orm_test;'
  compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T "$service" \
    mariadb -uroot -ppassword -e "
      CHANGE MASTER TO
        MASTER_HOST='mariadb-route-primary',
        MASTER_PORT=3306,
        MASTER_USER='orm_repl',
        MASTER_PASSWORD='repl_password',
        MASTER_USE_GTID=slave_pos;
      START SLAVE;
    "
done

echo "MariaDB routing topology is ready"
echo "primary  127.0.0.1:3313"
echo "replica1 127.0.0.1:3314"
echo "replica2 127.0.0.1:3315"
