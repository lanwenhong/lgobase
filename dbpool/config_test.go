package dbpool

import (
	"strings"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
)

func TestParseDatabaseConfigDefaultsToMySQL(t *testing.T) {
	config, err := ParseDatabaseConfig(map[string]string{
		"host": "127.0.0.1",
		"port": "3306",
		"user": "root",
		"pswd": "",
		"dtbs": "orm_test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.Driver != DriverMySQL {
		t.Fatalf("driver = %q, want %q", config.Driver, DriverMySQL)
	}
	if config.PrepareStmt || config.PrepareCacheSize != 0 {
		t.Fatalf("prepared defaults = enabled=%v size=%d, want disabled and zero", config.PrepareStmt, config.PrepareCacheSize)
	}
	dsn, err := config.DSN()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"root@tcp(127.0.0.1:3306)/orm_test", "charset=utf8mb4", "parseTime=true"} {
		if !strings.Contains(dsn, part) {
			t.Fatalf("DSN %q does not contain %q", dsn, part)
		}
	}
}

func TestDatabaseConfigNativePasswords(t *testing.T) {
	for _, tc := range []struct {
		name, driver, key, value string
		want                     bool
	}{
		{"legacy INI", "", "", "", true},
		{"MySQL default", "mysql", "", "", true},
		{"MariaDB default", "mariadb", "", "", true},
		{"explicit enabled", "mysql", "allow_native_passwords", "true", true},
		{"legacy disabled", "", "allow_native_passwords", "false", false},
		{"MySQL disabled", "mysql", "allowNativePasswords", "false", false},
		{"MariaDB disabled", "mariadb", "allow_native_passwords", "false", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]string{"host": "127.0.0.1", "port": "3306", "dtbs": "orm_test"}
			if tc.driver != "" {
				values["driver"] = tc.driver
			}
			if tc.key != "" {
				values[tc.key] = tc.value
			}
			config, err := ParseDatabaseConfig(values)
			if err != nil {
				t.Fatal(err)
			}
			dsn, err := config.DSN()
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := mysqlDriver.ParseDSN(dsn)
			if err != nil {
				t.Fatal(err)
			}
			if config.AllowNativePasswords != tc.want || parsed.AllowNativePasswords != tc.want {
				t.Fatalf("AllowNativePasswords: config=%t driver=%t, want %t",
					config.AllowNativePasswords, parsed.AllowNativePasswords, tc.want)
			}
		})
	}
}

func TestParsePreparedDatabaseConfigAndORMMapping(t *testing.T) {
	config, err := ParseDatabaseConfig(map[string]string{
		"driver":             "mysql",
		"host":               "127.0.0.1",
		"port":               "3306",
		"user":               "orm_test",
		"database":           "orm_test",
		"prepare_stmt":       "true",
		"prepare_cache_size": "64",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !config.PrepareStmt || config.PrepareCacheSize != 64 {
		t.Fatalf("prepared config = enabled=%v size=%d", config.PrepareStmt, config.PrepareCacheSize)
	}
	dsn, err := config.DSN()
	if err != nil {
		t.Fatal(err)
	}
	ormConfig := config.ORMConfig(dsn, 4, 2)
	if !ormConfig.PrepareStmt || ormConfig.PrepareCacheSize != 64 {
		t.Fatalf("ORM prepared config = enabled=%v size=%d", ormConfig.PrepareStmt, ormConfig.PrepareCacheSize)
	}
}

func TestParsePreparedDatabaseConfigValidation(t *testing.T) {
	base := map[string]string{
		"host":     "127.0.0.1",
		"port":     "3306",
		"database": "orm_test",
	}
	for name, values := range map[string]string{
		"invalid bool":  "prepare_stmt=maybe",
		"negative size": "prepare_cache_size=-1",
	} {
		t.Run(name, func(t *testing.T) {
			input := make(map[string]string, len(base)+1)
			for key, value := range base {
				input[key] = value
			}
			parts := strings.SplitN(values, "=", 2)
			input[parts[0]] = parts[1]
			if _, err := ParseDatabaseConfig(input); err == nil {
				t.Fatal("invalid prepared setting accepted")
			}
		})
	}
}

func TestParsePostgresDatabaseConfig(t *testing.T) {
	config, err := ParseDatabaseConfig(map[string]string{
		"driver":   "postgresql",
		"host":     "127.0.0.1",
		"port":     "5432",
		"user":     "orm_test",
		"password": "secret value",
		"database": "orm_test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.Driver != DriverPostgres {
		t.Fatalf("driver = %q, want %q", config.Driver, DriverPostgres)
	}
	dsn, err := config.DSN()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"postgres://", "127.0.0.1:5432/orm_test", "sslmode=disable"} {
		if !strings.Contains(dsn, part) {
			t.Fatalf("DSN %q does not contain %q", dsn, part)
		}
	}
	if strings.Contains(dsn, "secret value") {
		t.Fatalf("password was not URL-escaped in DSN %q", dsn)
	}
	ormConfig := config.ORMConfig(dsn, 4, 2)
	if ormConfig.Driver != "pgx" || ormConfig.Dialect.Name() != "postgres" {
		t.Fatalf("unexpected ORM config driver=%q dialect=%v", ormConfig.Driver, ormConfig.Dialect)
	}
	if config.SQLDriver() != "pgx" {
		t.Fatalf("SQL driver = %q, want pgx", config.SQLDriver())
	}
}

func TestParsePGXDatabaseConfigUsesPostgresDialectAndPGXDriver(t *testing.T) {
	config, err := ParseDatabaseConfig(map[string]string{
		"driver":   "pgx",
		"host":     "127.0.0.1",
		"port":     "5432",
		"user":     "orm_test",
		"database": "orm_test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.Driver != DriverPostgres || config.SQLDriver() != "pgx" {
		t.Fatalf("driver=%q SQL driver=%q", config.Driver, config.SQLDriver())
	}
}

func TestParseMariaDBDatabaseConfigUsesMySQLDriverAndDialect(t *testing.T) {
	config, err := ParseDatabaseConfig(map[string]string{
		"driver":   "mariadb",
		"host":     "127.0.0.1",
		"port":     "3307",
		"user":     "orm_test",
		"password": "secret",
		"database": "orm_test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.Driver != DriverMariaDB || config.SQLDriver() != "mysql" {
		t.Fatalf("driver=%q sql driver=%q", config.Driver, config.SQLDriver())
	}
	if !config.AllowNativePasswords {
		t.Fatal("MariaDB should allow the native password plugin by default")
	}
	dsn, err := config.DSN()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dsn, "orm_test:secret@tcp(127.0.0.1:3307)/orm_test") {
		t.Fatalf("DSN = %q", dsn)
	}
	ormConfig := config.ORMConfig(dsn, 4, 2)
	if ormConfig.Driver != "mysql" || ormConfig.Dialect.Name() != "mariadb" {
		t.Fatalf("unexpected ORM config driver=%q dialect=%v", ormConfig.Driver, ormConfig.Dialect)
	}
}

func TestParseDatabaseConfigRejectsUnsupportedDriver(t *testing.T) {
	_, err := ParseDatabaseConfig(map[string]string{
		"driver": "sqlite",
		"host":   "localhost",
		"port":   "1",
		"dtbs":   "db",
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported database driver") {
		t.Fatalf("error = %v, want unsupported driver", err)
	}
}

func TestParseDatabaseConfigRejectsDriverDialectConflict(t *testing.T) {
	_, err := ParseDatabaseConfig(map[string]string{
		"driver":  "mysql",
		"dialect": "postgres",
		"host":    "localhost",
		"port":    "3306",
		"dtbs":    "db",
	})
	if err == nil || !strings.Contains(err.Error(), "conflicts with dialect") {
		t.Fatalf("error = %v, want driver/dialect conflict", err)
	}
}

func TestParseDatabaseConfigRequiresEndpoint(t *testing.T) {
	_, err := ParseDatabaseConfig(map[string]string{"driver": "postgres", "dtbs": "db"})
	if err == nil || !strings.Contains(err.Error(), "host, port and database are required") {
		t.Fatalf("error = %v, want missing endpoint", err)
	}
}

func TestParseRouterConfig(t *testing.T) {
	config, err := ParseRouterConfig(map[string]string{
		"kind":                      "readwrite",
		"primary":                   "orders_primary",
		"replicas":                  "orders_replica_01, orders_replica_02",
		"read_after_write":          "250ms",
		"replica_recovery_interval": "3s",
		"maxopen":                   "40",
		"maxidle":                   "12",
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.Kind != "readwrite" || config.Primary != "orders_primary" {
		t.Fatalf("route identity = %#v", config)
	}
	if len(config.Replicas) != 2 || config.Replicas[0] != "orders_replica_01" || config.Replicas[1] != "orders_replica_02" {
		t.Fatalf("route replicas = %#v", config.Replicas)
	}
	if config.ReadAfterWrite != 250*time.Millisecond || config.ReplicaRecoveryInterval != 3*time.Second || config.MaxOpenConns != 40 || config.MaxIdleConns != 12 {
		t.Fatalf("route settings = %#v", config)
	}
}

func TestParseRouterReferenceSupportsSectionAndToken(t *testing.T) {
	group, maxOpen, maxIdle, err := parseRouterReference("orders_router")
	if err != nil {
		t.Fatal(err)
	}
	if group != "orders_router" || maxOpen != nil || maxIdle != nil {
		t.Fatalf("section reference = %q, %v, %v", group, maxOpen, maxIdle)
	}

	group, maxOpen, maxIdle, err = parseRouterReference("qfconf://orders_router?maxopen=120&maxidle=60")
	if err != nil {
		t.Fatal(err)
	}
	if group != "orders_router" || maxOpen == nil || *maxOpen != 120 || maxIdle == nil || *maxIdle != 60 {
		t.Fatalf("token reference = %q, %v, %v", group, maxOpen, maxIdle)
	}
}

func TestParseRouterReferenceRejectsUnknownTokenParameter(t *testing.T) {
	if _, _, _, err := parseRouterReference("qfconf://orders_router?timeout=1"); err == nil {
		t.Fatal("unknown router token parameter accepted")
	}
}

func TestParseRouterConfigDefaultsAndValidation(t *testing.T) {
	config, err := ParseRouterConfig(map[string]string{
		"kind":    "router",
		"primary": "orders_primary",
	})
	if err != nil {
		t.Fatal(err)
	}
	if config.ReadAfterWrite != time.Second || config.MaxOpenConns != 100 || config.MaxIdleConns != 50 {
		t.Fatalf("route defaults = %#v", config)
	}
	for name, values := range map[string]map[string]string{
		"missing kind":      {"primary": "orders_primary"},
		"missing primary":   {"kind": "readwrite"},
		"duplicate primary": {"kind": "readwrite", "primary": "orders_primary", "replicas": "orders_primary"},
		"empty replica":     {"kind": "readwrite", "primary": "orders_primary", "replicas": "orders_replica_01,"},
		"negative window":   {"kind": "readwrite", "primary": "orders_primary", "read_after_write": "-1s"},
		"invalid maxopen":   {"kind": "readwrite", "primary": "orders_primary", "maxopen": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseRouterConfig(values); err == nil {
				t.Fatal("invalid route accepted")
			}
		})
	}
}
