// Package testutil gives tests a clean PostgreSQL schema of their own.
package testutil

import (
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/config"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/database"
	"github.com/bhagyanshgarg/helpdesk-ai/migrations"
)

// DB connects to TEST_DATABASE_URL, creates (if needed) a schema named after
// the package, runs the real SQL migrations in it and empties every table.
// go test runs packages in parallel, so each package gets its own schema.
// Skipped with -short or when TEST_DATABASE_URL is unset.
func DB(t *testing.T, pkg string) *gorm.DB {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test: skipped with -short")
	}
	dsn := config.TestDatabaseURL()
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	schema := "test_" + strings.NewReplacer("-", "_", "/", "_").Replace(pkg)
	admin, err := database.Connect(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Exec(fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", schema)).Error; err != nil {
		t.Fatal(err)
	}
	db, err := database.Connect(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	var tables []string
	if err := db.Raw("SELECT tablename FROM pg_tables WHERE schemaname = ? AND tablename <> 'schema_migrations'", schema).Scan(&tables).Error; err != nil {
		t.Fatal(err)
	}
	if len(tables) > 0 {
		if err := db.Exec("TRUNCATE " + strings.Join(tables, ", ") + " RESTART IDENTITY CASCADE").Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = database.Close(db); _ = database.Close(admin) })
	return db
}
