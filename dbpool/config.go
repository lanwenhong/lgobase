package dbpool

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	lgorm "github.com/lanwenhong/lgobase/orm"
	ormmariadb "github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	ormmysql "github.com/lanwenhong/lgobase/orm/dialect/mysql"
	ormpostgres "github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// DatabaseDriver identifies the SQL driver selected by a dbpool INI section.
// The empty value is never used after ParseDatabaseConfig applies the legacy
// MySQL default.
type DatabaseDriver string

const (
	DriverMySQL    DatabaseDriver = "mysql"
	DriverMariaDB  DatabaseDriver = "mariadb"
	DriverPostgres DatabaseDriver = "postgres"
)

// DatabaseConfig is the database-specific part of a dbpool configuration.
// Pool sizing stays in the qfconf URL passed to Add.
type DatabaseConfig struct {
	Driver               DatabaseDriver
	Host                 string
	Port                 string
	User                 string
	Password             string
	Database             string
	Charset              string
	SSLMode              string
	AllowNativePasswords bool
	PrepareStmt          bool
	PrepareCacheSize     int
}

// ParseDatabaseConfig parses one INI section. Existing sections without a
// driver field remain MySQL configurations for backward compatibility.
func ParseDatabaseConfig(values map[string]string) (DatabaseConfig, error) {
	config := DatabaseConfig{
		Driver:   DriverMySQL,
		Host:     configValue(values, "host"),
		Port:     configValue(values, "port"),
		User:     configValue(values, "user"),
		Password: firstConfigValue(values, "pswd", "password"),
		Database: firstConfigValue(values, "dtbs", "database", "dbname"),
		Charset:  configValue(values, "charset"),
		SSLMode:  configValue(values, "sslmode"),
	}

	driverValue := firstConfigValue(values, "driver", "type")
	dialectValue := configValue(values, "dialect")
	if driverValue != "" {
		var err error
		config.Driver, err = normalizeDriver(driverValue)
		if err != nil {
			return DatabaseConfig{}, err
		}
	}
	if dialectValue != "" {
		dialectDriver, err := normalizeDriver(dialectValue)
		if err != nil {
			return DatabaseConfig{}, err
		}
		if driverValue != "" && dialectDriver != config.Driver {
			return DatabaseConfig{}, fmt.Errorf("dbpool: driver %q conflicts with dialect %q", driverValue, dialectValue)
		}
		config.Driver = dialectDriver
	}
	if value := firstConfigValue(values, "prepare_stmt", "prepared_stmt"); value != "" {
		prepareStmt, err := strconv.ParseBool(value)
		if err != nil {
			return DatabaseConfig{}, fmt.Errorf("dbpool: invalid prepare_stmt %q", value)
		}
		config.PrepareStmt = prepareStmt
	}
	if value := firstConfigValue(values, "prepare_cache_size", "prepared_cache_size"); value != "" {
		cacheSize, err := strconv.Atoi(value)
		if err != nil || cacheSize < 0 {
			return DatabaseConfig{}, fmt.Errorf("dbpool: invalid prepare_cache_size %q", value)
		}
		config.PrepareCacheSize = cacheSize
	}
	if value := firstConfigValue(values, "allow_native_passwords", "allownativepasswords"); value != "" {
		allowNativePasswords, err := strconv.ParseBool(value)
		if err != nil {
			return DatabaseConfig{}, fmt.Errorf("dbpool: invalid allow_native_passwords %q", value)
		}
		config.AllowNativePasswords = allowNativePasswords
	} else if config.Driver == DriverMariaDB {
		// MariaDB installations commonly keep users on mysql_native_password.
		// Keep the legacy dbpool configuration usable with that default while
		// allowing callers to turn it off explicitly.
		config.AllowNativePasswords = true
	}

	if config.Host == "" || config.Port == "" || config.Database == "" {
		return DatabaseConfig{}, fmt.Errorf("dbpool: host, port and database are required")
	}
	if config.Driver == DriverPostgres {
		if config.SSLMode == "" {
			config.SSLMode = "disable"
		}
	} else if config.Charset == "" {
		config.Charset = "utf8mb4"
	}
	return config, nil
}

func normalizeDriver(value string) (DatabaseDriver, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "mysql":
		return DriverMySQL, nil
	case "mariadb", "maria-db":
		return DriverMariaDB, nil
	case "postgres", "postgresql", "pgx":
		return DriverPostgres, nil
	default:
		return "", fmt.Errorf("dbpool: unsupported database driver %q", value)
	}
}

// DSN builds a driver-specific DSN without interpolating user values into SQL.
func (config DatabaseConfig) DSN() (string, error) {
	switch config.Driver {
	case DriverMySQL, DriverMariaDB:
		return config.mysqlDSN(), nil
	case DriverPostgres:
		return config.postgresDSN(), nil
	default:
		return "", fmt.Errorf("dbpool: unsupported database driver %q", config.Driver)
	}
}

// ORMConfig converts the dbpool database settings into the execution-layer
// configuration used by the in-house ORM.
func (config DatabaseConfig) ORMConfig(dsn string, maxOpen, maxIdle int) lgorm.Config {
	result := lgorm.Config{
		Driver:           string(config.Driver),
		DSN:              dsn,
		MaxOpenConns:     maxOpen,
		MaxIdleConns:     maxIdle,
		PrepareStmt:      config.PrepareStmt,
		PrepareCacheSize: config.PrepareCacheSize,
	}
	if config.Driver == DriverPostgres {
		result.Driver = "pgx"
		result.Dialect = ormpostgres.Dialect{}
	} else if config.Driver == DriverMariaDB {
		result.Driver = string(DriverMySQL)
		result.Dialect = ormmariadb.Dialect{}
	} else {
		result.Dialect = ormmysql.Dialect{}
	}
	return result
}

// SQLDriver returns the database/sql driver registration name. MariaDB uses
// the MySQL wire protocol and the go-sql-driver/mysql registration.
func (config DatabaseConfig) SQLDriver() string {
	if config.Driver == DriverMariaDB {
		return string(DriverMySQL)
	}
	if config.Driver == DriverPostgres {
		return "pgx"
	}
	return string(config.Driver)
}

func (config DatabaseConfig) mysqlDSN() string {
	params := map[string]string{
		"charset":   config.Charset,
		"parseTime": "true",
		"loc":       "Local",
	}
	collation := ""
	if strings.EqualFold(config.Charset, "utf8mb4") {
		collation = "utf8mb4_unicode_ci"
	}
	return (&mysqlDriver.Config{
		User:                 config.User,
		Passwd:               config.Password,
		Net:                  "tcp",
		Addr:                 net.JoinHostPort(config.Host, config.Port),
		DBName:               config.Database,
		Params:               params,
		Collation:            collation,
		AllowNativePasswords: config.AllowNativePasswords,
	}).FormatDSN()
}

func (config DatabaseConfig) postgresDSN() string {
	dsn := url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(config.Host, config.Port),
		Path:   "/" + config.Database,
	}
	if config.User != "" {
		dsn.User = url.UserPassword(config.User, config.Password)
	}
	query := dsn.Query()
	query.Set("sslmode", config.SSLMode)
	dsn.RawQuery = query.Encode()
	return dsn.String()
}

func configValue(values map[string]string, key string) string {
	for name, value := range values {
		if strings.EqualFold(strings.TrimSpace(name), key) {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstConfigValue(values map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := configValue(values, key); value != "" {
			return value
		}
	}
	return ""
}

// RouterConfig describes a dbpool read/write route. Primary and Replicas are
// names of other INI sections containing physical database endpoints.
type RouterConfig struct {
	Kind                    string
	Primary                 string
	Replicas                []string
	ReadAfterWrite          time.Duration
	ReplicaRecoveryInterval time.Duration
	MaxOpenConns            int
	MaxIdleConns            int
}

// parseRouterReference accepts either a route section name or the legacy
// qfconf token form. When a token is used, maxopen and maxidle override the
// values in the route section, matching Add's pool sizing semantics.
func parseRouterReference(reference string) (group string, maxOpen, maxIdle *int, err error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return "", nil, nil, fmt.Errorf("dbpool: router section or token is required")
	}
	if !strings.Contains(reference, "://") {
		if !validConfigSectionName(reference) {
			return "", nil, nil, fmt.Errorf("dbpool: invalid router section %q", reference)
		}
		return reference, nil, nil, nil
	}

	parsed, parseErr := url.Parse(reference)
	if parseErr != nil || !strings.EqualFold(parsed.Scheme, "qfconf") || parsed.Host == "" || parsed.Path != "" || parsed.User != nil {
		return "", nil, nil, fmt.Errorf("dbpool: invalid router token %q", reference)
	}
	group = parsed.Host
	if !validConfigSectionName(group) {
		return "", nil, nil, fmt.Errorf("dbpool: invalid router section %q", group)
	}
	values, parseErr := url.ParseQuery(parsed.RawQuery)
	if parseErr != nil {
		return "", nil, nil, fmt.Errorf("dbpool: invalid router token query: %w", parseErr)
	}
	for key, items := range values {
		if len(items) != 1 || strings.TrimSpace(items[0]) == "" {
			return "", nil, nil, fmt.Errorf("dbpool: invalid router token parameter %q", key)
		}
		value := strings.TrimSpace(items[0])
		parsedValue, valueErr := strconv.Atoi(value)
		if valueErr != nil || parsedValue < 0 {
			return "", nil, nil, fmt.Errorf("dbpool: invalid router token parameter %q", key)
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "maxopen":
			maxOpen = &parsedValue
		case "maxidle":
			maxIdle = &parsedValue
		default:
			return "", nil, nil, fmt.Errorf("dbpool: unknown router token parameter %q", key)
		}
	}
	return group, maxOpen, maxIdle, nil
}

// ParseRouterConfig parses a read/write route section. The route section does
// not contain credentials or endpoints. It only references physical sections,
// which keeps connection secrets in one place and preserves old INI files.
func ParseRouterConfig(values map[string]string) (RouterConfig, error) {
	config := RouterConfig{
		Kind:           strings.ToLower(strings.TrimSpace(firstConfigValue(values, "kind", "type"))),
		Primary:        strings.TrimSpace(configValue(values, "primary")),
		ReadAfterWrite: time.Second,
		MaxOpenConns:   100,
		MaxIdleConns:   50,
	}
	if config.Kind != "readwrite" && config.Kind != "read_write" && config.Kind != "read-write" && config.Kind != "router" {
		return RouterConfig{}, fmt.Errorf("dbpool: router kind must be readwrite, read_write or router")
	}
	if !validConfigSectionName(config.Primary) {
		return RouterConfig{}, fmt.Errorf("dbpool: invalid router primary section %q", config.Primary)
	}
	rawReplicas := configValue(values, "replicas")
	if rawReplicas != "" {
		for _, item := range strings.Split(rawReplicas, ",") {
			name := strings.TrimSpace(item)
			if !validConfigSectionName(name) {
				return RouterConfig{}, fmt.Errorf("dbpool: invalid router replica section %q", name)
			}
			config.Replicas = append(config.Replicas, name)
		}
	}
	seen := map[string]struct{}{config.Primary: {}}
	for _, replica := range config.Replicas {
		if _, ok := seen[replica]; ok {
			return RouterConfig{}, fmt.Errorf("dbpool: router section %q is duplicated", replica)
		}
		seen[replica] = struct{}{}
	}
	if value := configValue(values, "read_after_write"); value != "" {
		window, err := time.ParseDuration(value)
		if err != nil || window < 0 {
			return RouterConfig{}, fmt.Errorf("dbpool: invalid read_after_write %q", value)
		}
		config.ReadAfterWrite = window
	}
	if value := configValue(values, "replica_recovery_interval"); value != "" {
		interval, err := time.ParseDuration(value)
		if err != nil || interval < 0 {
			return RouterConfig{}, fmt.Errorf("dbpool: invalid replica_recovery_interval %q", value)
		}
		config.ReplicaRecoveryInterval = interval
	}
	if value := configValue(values, "maxopen"); value != "" {
		maxOpen, err := strconv.Atoi(value)
		if err != nil || maxOpen < 0 {
			return RouterConfig{}, fmt.Errorf("dbpool: invalid maxopen %q", value)
		}
		config.MaxOpenConns = maxOpen
	}
	if value := configValue(values, "maxidle"); value != "" {
		maxIdle, err := strconv.Atoi(value)
		if err != nil || maxIdle < 0 {
			return RouterConfig{}, fmt.Errorf("dbpool: invalid maxidle %q", value)
		}
		config.MaxIdleConns = maxIdle
	}
	return config, nil
}

func validConfigSectionName(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}
