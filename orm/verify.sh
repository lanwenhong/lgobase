#!/bin/sh
# Run from any working directory. Database checks are explicit and require both DSNs.
set -eu
cd "$(dirname "$0")/.."

case "$*" in
  "") ;;
  --db)
    : "${ORM_MYSQL_DSN:?set ORM_MYSQL_DSN for an isolated MySQL database}"
    : "${ORM_POSTGRES_DSN:?set ORM_POSTGRES_DSN for an isolated PostgreSQL database}"
    ;;
  *) echo "usage: sh orm/verify.sh [--db]" >&2; exit 2 ;;
esac

go test -mod=readonly -race -count=1 ./orm/...
go vet -mod=readonly ./orm/...
go run -mod=readonly ./orm/examples/sqlbuild >/dev/null

pkg=./orm/internal/builder
listing=$(go test -mod=readonly -list '^Fuzz' "$pkg")
targets=$(printf '%s\n' "$listing" | grep '^Fuzz')
for target in $targets; do
  echo "Running $target"
  go test -mod=readonly -run '^$' -fuzz "^$target$" -fuzztime "${ORM_FUZZTIME:-2s}" -parallel 2 "$pkg"
done

if [ "${1:-}" = "--db" ]; then
  cd orm/integration
  go vet -mod=readonly ./...
  go test -mod=readonly -race -count=1 -v ./...
else
  echo "Database checks not run. Use --db for MySQL and PostgreSQL."
fi
