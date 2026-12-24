package dbpool

import (
	"context"
	"errors"
	"fmt"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"

	"strconv"
	"strings"

	"github.com/lanwenhong/lgobase/dbenc"
	"github.com/lanwenhong/lgobase/logger"
	lgorm "github.com/lanwenhong/lgobase/orm"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	dlog "gorm.io/gorm/logger"
)

const (
	USE_SQLX = iota
	USE_GORM
	USE_LGOORM
)

type Dbpool struct {
	Tset       *dbenc.DbConf
	Pools      map[string]*sqlx.DB
	OrmPools   map[string]*gorm.DB
	LgoPools   map[string]*lgorm.DB
	LgoRouters map[string]*lgorm.Router

	//Logobj   *logger.FILE
	Logobj   *logger.Glog
	GormConf *dlog.Config
}

func DbpoolNew(conf *dbenc.DbConf) *Dbpool {
	dbpool := new(Dbpool)
	dbpool.Tset = conf
	dbpool.Pools = make(map[string]*sqlx.DB)
	dbpool.OrmPools = make(map[string]*gorm.DB)
	dbpool.LgoPools = make(map[string]*lgorm.DB)
	dbpool.LgoRouters = make(map[string]*lgorm.Router)
	dbpool.Logobj = logger.Gfilelog
	dbpool.GormConf = logger.Gfilelog.LogormConf
	return dbpool
}

// DbpoolNewFromFile loads the legacy plaintext or encrypted db.ini format and
// creates a pool factory that remains compatible with qfconf:// URL tokens.
// The file is decrypted only in memory. Call Add with the historical token,
// for example qfconf://orders?maxopen=100&maxidle=50.
func DbpoolNewFromFile(ctx context.Context, filename string) (*Dbpool, error) {
	conf, err := dbenc.Load(ctx, filename)
	if err != nil {
		return nil, err
	}
	return DbpoolNew(conf), nil
}

// func (dbpool *Dbpool) SetormLog(logobj *logger.FILE, gormConf *dlog.Config) {
func (dbpool *Dbpool) SetormLog(ctx context.Context, gormConf *dlog.Config) {
	dbpool.Logobj = logger.Gfilelog
	//dbpool.GormConf = gormConf
	if gormConf != nil {
		dbpool.GormConf = gormConf
	} else {
		dbpool.GormConf = logger.Gfilelog.LogormConf
	}
}

func (dbpool *Dbpool) Add(ctx context.Context, db string, url string, model int) error {
	xdata := strings.SplitN(url, "?", 2)
	logger.Debug(ctx, "parse database connection token", "parts", xdata)

	if len(xdata) != 2 || strings.TrimSpace(xdata[0]) == "" || strings.TrimSpace(xdata[1]) == "" {
		return errors.New("url err not have ? url=" + url)
	}
	params := xdata[1]
	logger.Debug(ctx, "parse database pool parameters", "parameters", params)

	maxopen := 100
	maxidle := 50
	var err error
	err = nil
	for _, item := range strings.Split(params, "&") {
		x := strings.SplitN(item, "=", 2)
		if len(x) != 2 || strings.TrimSpace(x[0]) == "" || strings.TrimSpace(x[1]) == "" {
			return errors.New("param err pamam=" + params)
		}
		key, value := strings.TrimSpace(x[0]), strings.TrimSpace(x[1])
		if key == "maxopen" {
			maxopen, err = strconv.Atoi(value)
		} else if key == "maxidle" {
			maxidle, err = strconv.Atoi(value)
		} else {
			return errors.New("param err pamam=" + params)
		}
		if err != nil || maxopen < 0 || maxidle < 0 {
			return errors.New("param err pamam=" + params)
		}
	}
	logger.Debug(ctx, "configured database pool limits", "max_open", maxopen, "max_idle", maxidle)
	token_prefix := xdata[0]

	tdata := strings.SplitN(token_prefix, "://", 2)
	if len(tdata) != 2 {
		return errors.New("token err token=" + token_prefix)
	}
	token := strings.TrimSpace(tdata[1])
	if token == "" {
		return errors.New("token err token=" + token_prefix)
	}
	logger.Debug(ctx, "resolved database config token", "token", token)
	if dbpool.Tset == nil {
		return errors.New("database config is nil")
	}
	dbc, err := ParseDatabaseConfig(dbpool.Tset.DbConfReadGroup(token))
	if err != nil {
		return err
	}
	dburl, err := dbc.DSN()
	if err != nil {
		return err
	}
	logger.Debug(ctx, "built database connection", "driver", dbc.Driver, "host", dbc.Host, "port", dbc.Port, "database", dbc.Database)
	if model == USE_SQLX {
		dbpool.Pools[db], err = sqlx.Connect(dbc.SQLDriver(), dburl)

		if err == nil {
			dbpool.Pools[db].SetMaxOpenConns(maxopen)
			dbpool.Pools[db].SetMaxIdleConns(maxidle)
		}
	} else if model == USE_GORM {
		mylog := logger.New(dbpool.Logobj, *dbpool.GormConf)
		dialector, dialectorErr := gormDialector(dbc.Driver, dburl)
		if dialectorErr != nil {
			return dialectorErr
		}
		dbpool.OrmPools[db], err = gorm.Open(dialector, &gorm.Config{Logger: mylog})
		if err == nil {
			sqlDB, _ := dbpool.OrmPools[db].DB()
			sqlDB.SetMaxOpenConns(maxopen)
			sqlDB.SetMaxIdleConns(maxidle)
		}
	} else if model == USE_LGOORM {
		ormConfig := dbc.ORMConfig(dburl, maxopen, maxidle)
		if dbpool.Logobj != nil && dbpool.GormConf != nil {
			ormConfig.Logger = logger.New(dbpool.Logobj, *dbpool.GormConf)
		}
		dbpool.LgoPools[db], err = lgorm.Open(ctx, ormConfig)
	} else {
		return fmt.Errorf("unsupported dbpool model %d", model)
	}
	return err
}

// AddRouter loads a read/write route from an INI section or a qfconf token and
// creates the referenced LGO ORM pools on demand. A token has the form
// qfconf://orders_router?maxopen=100&maxidle=50. Physical sections remain
// reusable by Dbpool.Add and legacy single-pool callers.
func (dbpool *Dbpool) AddRouter(ctx context.Context, name, reference string) error {
	if dbpool == nil || dbpool.Tset == nil {
		return errors.New("database config is nil")
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("router name is required")
	}
	group, maxOpen, maxIdle, err := parseRouterReference(reference)
	if err != nil {
		return err
	}
	config, err := ParseRouterConfig(dbpool.Tset.DbConfReadGroup(group))
	if err != nil {
		return err
	}
	if maxOpen != nil {
		config.MaxOpenConns = *maxOpen
	}
	if maxIdle != nil {
		config.MaxIdleConns = *maxIdle
	}
	groups := append([]string{config.Primary}, config.Replicas...)
	for _, physicalGroup := range groups {
		if strings.TrimSpace(physicalGroup) == "" {
			return fmt.Errorf("dbpool: empty physical section in router %q", group)
		}
		if _, err := ParseDatabaseConfig(dbpool.Tset.DbConfReadGroup(physicalGroup)); err != nil {
			return fmt.Errorf("dbpool: router %q physical section %q: %w", group, physicalGroup, err)
		}
	}
	if dbpool.LgoPools == nil {
		dbpool.LgoPools = make(map[string]*lgorm.DB)
	}
	created := make([]string, 0, len(groups))
	for _, physicalGroup := range groups {
		if dbpool.LgoPools[physicalGroup] != nil {
			continue
		}
		token := fmt.Sprintf("qfconf://%s?maxopen=%d&maxidle=%d", physicalGroup, config.MaxOpenConns, config.MaxIdleConns)
		if err := dbpool.Add(ctx, physicalGroup, token, USE_LGOORM); err != nil {
			for _, createdName := range created {
				if db := dbpool.LgoPools[createdName]; db != nil {
					_ = db.Close()
					delete(dbpool.LgoPools, createdName)
				}
			}
			return fmt.Errorf("dbpool: open router section %q physical pool %q: %w", group, physicalGroup, err)
		}
		created = append(created, physicalGroup)
	}
	primary := dbpool.LgoPools[config.Primary]
	replicas := make([]*lgorm.DB, 0, len(config.Replicas))
	for _, replicaName := range config.Replicas {
		replicas = append(replicas, dbpool.LgoPools[replicaName])
	}
	router, err := lgorm.NewRouterWithConfig(lgorm.RoutingConfig{
		Primary:                 primary,
		Replicas:                replicas,
		ReadAfterWrite:          config.ReadAfterWrite,
		ReplicaRecoveryInterval: config.ReplicaRecoveryInterval,
	})
	if err != nil {
		for _, createdName := range created {
			if db := dbpool.LgoPools[createdName]; db != nil {
				_ = db.Close()
				delete(dbpool.LgoPools, createdName)
			}
		}
		return fmt.Errorf("dbpool: create router %q: %w", name, err)
	}
	if dbpool.LgoRouters == nil {
		dbpool.LgoRouters = make(map[string]*lgorm.Router)
	}
	dbpool.LgoRouters[name] = router
	return nil
}

func gormDialector(driver DatabaseDriver, dsn string) (gorm.Dialector, error) {
	switch driver {
	case DriverMySQL:
		return mysql.Open(dsn), nil
	case DriverMariaDB:
		return mysql.Open(dsn), nil
	case DriverPostgres:
		return postgres.Open(dsn), nil
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
}
