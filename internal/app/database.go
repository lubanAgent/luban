package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/lubanAgent/luban/internal/logging"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type mysqlConfig struct {
	Address      string `yaml:"address"`
	Database     string `yaml:"database"`
	User         string `yaml:"user"`
	PasswordFile string `yaml:"password_file"`
	PasswordEnv  string `yaml:"password_env"`
}

// Neither GORM's SQL formatter nor driver diagnostics belong in service logs.
type dbLog struct{ logger.Interface }

func (dbLog) Trace(ctx context.Context, start time.Time, _ func() (string, int64), err error) {
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		logging.Emit(ctx, slog.LevelError, "db.failed", logging.Duration(start))
	} else if time.Since(start) > 500*time.Millisecond {
		logging.Emit(ctx, slog.LevelWarn, "db.slow", logging.Duration(start))
	}
}

func platformSession(root *gorm.DB) (*gorm.DB, error) {
	if root == nil || root.Config == nil || root.Statement == nil || root.Error != nil || root.Dialector == nil || root.Dialector.Name() != "mysql" || root.DryRun || root.AllowGlobalUpdate {
		return nil, errors.New("expected a MySQL root handle")
	}
	_, tx := root.Statement.ConnPool.(gorm.TxCommitter)
	_, poolTx := root.Config.ConnPool.(gorm.TxCommitter)
	if tx || poolTx || len(root.Statement.Clauses) > 0 || root.Statement.Table != "" {
		return nil, errors.New("WithDB requires a root handle, not a transaction or scoped query")
	}
	db := root.Session(&gorm.Session{NewDB: true, Logger: dbLog{logger.Discard}})
	db.Config.TranslateError = true
	return db, nil
}

func (a *App) database(ctx context.Context) (*gorm.DB, func(), error) {
	root := a.opts.db
	release := func() {}
	if root == nil {
		c := a.cfg.MySQL
		if c == nil || c.User == "" || c.Address == "" || c.Database == "" {
			return nil, nil, errors.New("mysql.address, database and user required unless WithDB is set")
		}
		ds := driver.NewConfig()
		ds.Net = "tcp"
		if c.Address[0] == '/' {
			ds.Net = "unix"
		}
		ds.Addr, ds.DBName, ds.User = c.Address, c.Database, c.User
		pass, err := a.secret(c.PasswordFile, c.PasswordEnv)
		if err != nil {
			return nil, nil, fmt.Errorf("mysql: %w", err)
		}
		ds.Passwd = pass
		ds.ParseTime = true
		ds.Timeout = 5 * time.Second
		ds.Params = map[string]string{"charset": "utf8mb4", "time_zone": "'+00:00'"}
		root, err = gorm.Open(mysql.Open(ds.FormatDSN()), &gorm.Config{Logger: logger.Discard, TranslateError: true})
		if err != nil {
			return nil, nil, errors.New("cannot connect to platform MySQL; check address, credentials and database")
		}
	}
	db, err := platformSession(root)
	if err != nil {
		return nil, nil, err
	}
	pool, err := db.DB()
	if err != nil || pool == nil {
		return nil, nil, errors.New("MySQL connection pool unavailable")
	}
	if a.opts.db == nil {
		release = func() { _ = pool.Close() }
		pool.SetMaxOpenConns(16)
		pool.SetMaxIdleConns(4)
		pool.SetConnMaxLifetime(15 * time.Minute)
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.PingContext(check); err != nil {
		release()
		return nil, nil, errors.New("MySQL ping failed")
	}
	var ok int
	if err := pool.QueryRowContext(check, "SELECT DATABASE() IS NOT NULL AND @@character_set_connection='utf8mb4' AND TIMESTAMPDIFF(SECOND, UTC_TIMESTAMP(), NOW())=0").Scan(&ok); err != nil || ok != 1 {
		release()
		return nil, nil, errors.New("MySQL requires a selected database, utf8mb4 and UTC session time")
	}
	return db, release, nil
}
