package database_test

import (
	"testing"
	"testing/fstest"

	"github.com/bhagyanshgarg/helpdesk-ai/internal/database"
	"github.com/bhagyanshgarg/helpdesk-ai/internal/testutil"
)

func TestMigrateAppliesOnceAndRollsBackFailures(t *testing.T) {
	db := testutil.DB(t, "database")
	if err := db.Exec("DROP TABLE IF EXISTS mig_a, mig_b; DELETE FROM schema_migrations WHERE version LIKE 'zz_%'").Error; err != nil {
		t.Fatal(err)
	}
	good := fstest.MapFS{"zz_001.sql": {Data: []byte("CREATE TABLE mig_a (id INT);")}}
	for i := 0; i < 2; i++ { // the second run must be a no-op, not "table already exists"
		if err := database.Migrate(db, good); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	bad := fstest.MapFS{
		"zz_001.sql": good["zz_001.sql"],
		"zz_002.sql": {Data: []byte("CREATE TABLE mig_b (id INT); THIS IS NOT SQL;")},
	}
	if err := database.Migrate(db, bad); err == nil {
		t.Fatal("a broken migration must return an error")
	}
	var n int64
	db.Raw("SELECT count(*) FROM information_schema.tables WHERE table_name = 'mig_b' AND table_schema = current_schema()").Scan(&n)
	if n != 0 {
		t.Error("the failed migration left mig_b behind; it must roll back")
	}
	db.Exec("DROP TABLE mig_a; DELETE FROM schema_migrations WHERE version LIKE 'zz_%'")
}

func TestPing(t *testing.T) {
	db := testutil.DB(t, "database")
	if err := database.Ping(t.Context(), db); err != nil {
		t.Fatal(err)
	}
}
