// Package database opens PostgreSQL and applies the SQL migrations.
package database

import (
	"context"
	"fmt"
	"io/fs"
	"sort"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Connect opens the database. TranslateError turns driver errors into gorm's
// sentinel errors such as gorm.ErrDuplicatedKey. Expected "record not found"
// results are not logged as errors.
func Connect(dsn string) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return db, nil
}

// Migrate applies every *.sql file in fsys, in file-name order, that is not yet
// recorded in schema_migrations. All pending files run in one transaction under
// an advisory lock, so two API instances starting together cannot collide, and a
// failing file leaves the database exactly as it was.
func Migrate(db *gorm.DB, fsys fs.FS) error {
	files, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(727274)").Error; err != nil {
			return err
		}
		if err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`).Error; err != nil {
			return err
		}
		for _, name := range files {
			var n int64
			if err := tx.Raw("SELECT count(*) FROM schema_migrations WHERE version = ?", name).Scan(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				continue
			}
			sqlText, err := fs.ReadFile(fsys, name)
			if err != nil {
				return err
			}
			if err := tx.Exec(string(sqlText)).Error; err != nil {
				return fmt.Errorf("migration %s: %w", name, err)
			}
			if err := tx.Exec("INSERT INTO schema_migrations (version) VALUES (?)", name).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// Ping checks that the database answers; /readyz uses it.
func Ping(ctx context.Context, db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

// Close releases the connection pool at shutdown.
func Close(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
