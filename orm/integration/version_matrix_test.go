package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// TestDatabaseVersionMatrix probes every configured server and runs the
// version-sensitive builder checks against the version returned by that
// server. A missing optional target is skipped, which lets one command run
// against the locally available services while preserving the same entry
// point for MariaDB 10.6, 11.4 and 11.8 environments.
func TestDatabaseVersionMatrix(t *testing.T) {
	targets := []struct {
		name    string
		env     string
		driver  string
		dialect func(version string) orm.Dialect
	}{
		{name: "mysql", env: "ORM_MYSQL_DSN", driver: "mysql", dialect: func(string) orm.Dialect { return mysql.Dialect{} }},
		{name: "mysql-8.0", env: "ORM_MYSQL_DSN_80", driver: "mysql", dialect: func(version string) orm.Dialect {
			return mysql.Dialect{ServerVersion: version}
		}},
		{name: "mysql-8.4", env: "ORM_MYSQL_DSN_84", driver: "mysql", dialect: func(version string) orm.Dialect {
			return mysql.Dialect{ServerVersion: version}
		}},
		{name: "postgres", env: "ORM_POSTGRES_DSN", driver: "pgx", dialect: func(version string) orm.Dialect { return postgres.Dialect{ServerVersion: version} }},
		{name: "postgres-14", env: "ORM_POSTGRES_DSN_14", driver: "pgx", dialect: func(version string) orm.Dialect { return postgres.Dialect{ServerVersion: version} }},
		{name: "postgres-16", env: "ORM_POSTGRES_DSN_16", driver: "pgx", dialect: func(version string) orm.Dialect { return postgres.Dialect{ServerVersion: version} }},
		{name: "mariadb", env: "ORM_MARIADB_DSN", driver: "mysql", dialect: func(version string) orm.Dialect {
			return mariadb.Dialect{ServerVersion: version}
		}},
		{name: "mariadb-10.6", env: "ORM_MARIADB_DSN_106", driver: "mysql", dialect: func(version string) orm.Dialect {
			return mariadb.Dialect{ServerVersion: version}
		}},
		{name: "mariadb-11.4", env: "ORM_MARIADB_DSN_114", driver: "mysql", dialect: func(version string) orm.Dialect {
			return mariadb.Dialect{ServerVersion: version}
		}},
		{name: "mariadb-11.8", env: "ORM_MARIADB_DSN_118", driver: "mysql", dialect: func(version string) orm.Dialect {
			return mariadb.Dialect{ServerVersion: version}
		}},
	}

	run := 0
	for _, target := range targets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(target.env))
			if dsn == "" {
				t.Skipf("set %s to include this target in the version matrix", target.env)
			}
			db, err := sql.Open(target.driver, dsn)
			if err != nil {
				t.Fatalf("open %s: %v", target.env, err)
			}
			defer db.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			if err := db.PingContext(ctx); err != nil {
				t.Fatalf("ping %s: %v", target.env, err)
			}
			var version string
			if err := db.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
				t.Fatalf("version %s: %v", target.env, err)
			}
			d := target.dialect(version)
			t.Logf("target=%s driver=%s dialect=%s server=%s", target.name, target.driver, d.Name(), version)
			if err := runVersionBuildChecks(d, version); err != nil {
				t.Fatal(err)
			}
			run++
		})
	}
	if run == 0 {
		t.Skip("no database DSN configured for the version matrix")
	}
}

func runVersionBuildChecks(d orm.Dialect, version string) error {
	base := orm.New(d).Table("orm_version_matrix").Select("id")
	if sqlText, args, err := base.Where(orm.Eq("id", "matrix-value")).BuildSelect(); err != nil {
		return fmt.Errorf("%s %s basic SELECT: %w", d.Name(), version, err)
	} else if len(args) != 1 || !strings.Contains(sqlText, "WHERE") {
		return fmt.Errorf("%s %s basic SELECT binding = %q %#v", d.Name(), version, sqlText, args)
	}

	set := base.Intersect(orm.New(d).Table("orm_version_matrix_other").Select("id"))
	_, _, patch := versionNumbers(version)
	if _, _, err := set.BuildSelect(); d.Name() == "mariadb" || d.Name() == "mysql" {
		major, minor, _ := versionNumbers(version)
		supported := false
		if d.Name() == "mariadb" {
			supported = major > 10 || major == 10 && minor >= 3
		} else {
			supported = major > 8 || major == 8 && (minor > 0 || patch >= 31)
		}
		if supported && err != nil {
			return fmt.Errorf("%s %s INTERSECT unexpectedly failed: %w", d.Name(), version, err)
		}
		if !supported && !errors.Is(err, orm.ErrUnsupportedClause) {
			return fmt.Errorf("%s %s INTERSECT expected unsupported error, got %v", d.Name(), version, err)
		}
	}

	if d.Name() == "mariadb" {
		q := base.ForSystemTimeAll()
		major, minor, _ := versionNumbers(version)
		supported := major > 10 || major == 10 && minor >= 3
		_, _, err := q.BuildSelect()
		if supported && err != nil {
			return fmt.Errorf("%s %s system-time unexpectedly failed: %w", d.Name(), version, err)
		}
		if !supported && !errors.Is(err, orm.ErrUnsupportedClause) {
			return fmt.Errorf("%s %s system-time expected unsupported error, got %v", d.Name(), version, err)
		}

		fetch := base.OrderBy("id", orm.Asc).Offset(1).Fetch(1)
		major, minor, _ = versionNumbers(version)
		supported = major > 10 || major == 10 && minor >= 6
		_, _, err = fetch.BuildSelect()
		if supported && err != nil {
			return fmt.Errorf("%s %s FETCH unexpectedly failed: %w", d.Name(), version, err)
		}
		if !supported && !errors.Is(err, orm.ErrUnsupportedClause) {
			return fmt.Errorf("%s %s FETCH expected unsupported error, got %v", d.Name(), version, err)
		}
	}
	return nil
}

func versionNumbers(version string) (int, int, int) {
	version = strings.TrimSpace(version)
	if i := strings.IndexByte(version, '-'); i >= 0 {
		version = version[:i]
	}
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return 0, 0, 0
	}
	major, majorErr := strconv.Atoi(parts[0])
	minor, minorErr := strconv.Atoi(parts[1])
	patch := 0
	var patchErr error
	if len(parts) > 2 {
		patch, patchErr = strconv.Atoi(parts[2])
	}
	if majorErr != nil || minorErr != nil || patchErr != nil {
		return 0, 0, 0
	}
	return major, minor, patch
}
