#!/bin/sh
set -eu

COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.routing-mysql.yml}"
PROJECT="${PROJECT:-lgobase-routing-mysql}"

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
      mysqladmin ping -h 127.0.0.1 -uroot -ppassword >/dev/null 2>&1; do
    i=$((i + 1))
    if [ "$i" -ge 60 ]; then
      echo "timed out waiting for $service" >&2
      exit 1
    fi
    sleep 2
  done
}

wait_for mysql-route-primary
wait_for mysql-route-replica-01
wait_for mysql-route-replica-02

compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T mysql-route-primary \
  mysql -uroot -ppassword <<'SQL'
CREATE DATABASE IF NOT EXISTS orm_test;
CREATE USER IF NOT EXISTS 'orm_repl'@'%' IDENTIFIED BY 'repl_password';
GRANT REPLICATION SLAVE, REPLICATION CLIENT ON *.* TO 'orm_repl'@'%';
FLUSH PRIVILEGES;
SQL

for service in mysql-route-replica-01 mysql-route-replica-02
do
  compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T "$service" \
    mysql -uroot -ppassword -e 'CREATE DATABASE IF NOT EXISTS orm_test;'
  compose -p "$PROJECT" -f "$COMPOSE_FILE" exec -T "$service" \
    mysql -uroot -ppassword -e "
      STOP REPLICA;
      CHANGE REPLICATION SOURCE TO
        SOURCE_HOST='mysql-route-primary',
        SOURCE_PORT=3306,
        SOURCE_USER='orm_repl',
        SOURCE_PASSWORD='repl_password',
        SOURCE_AUTO_POSITION=1,
        GET_SOURCE_PUBLIC_KEY=1;
      START REPLICA;
    "
done

echo "MySQL routing topology is ready"
echo "primary  127.0.0.1:3323"
echo "replica1 127.0.0.1:3324"
echo "replica2 127.0.0.1:3325"
