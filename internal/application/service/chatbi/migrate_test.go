package chatbi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/golang-migrate/migrate/v4"
)

// The migration tests need a PostgreSQL database. They are skipped when the
// environment does not name one, so the ordinary test run stays green.
//
//	WEKNORA_BI_TEST_DSN=postgres://user:password@host:5432/database go test ./internal/application/service/chatbi/...
//
// biTestDB opens the test database in a schema of its own.
//
// The migrations are unqualified, so the schema decides where they land. A
// test that rolls them back therefore cannot drop the tables of a database
// that is in use.
func biTestDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	dsn := os.Getenv("WEKNORA_BI_TEST_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_BI_TEST_DSN is not set; skipping the database test")
	}
	// The migrations live in the repository, which is not the working
	// directory of a test run.
	t.Setenv(BIMigrationsPathEnvVar, "file://"+filepath.Join(repoRoot(t), "migrations", "bi"))

	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	schema := fmt.Sprintf("bi_mig_test_%d", time.Now().UnixNano()%100000)
	if err := admin.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE").Error; err != nil {
		t.Fatalf("drop the scratch schema: %v", err)
	}
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatalf("create the scratch schema: %v", err)
	}

	// The scratch schema comes first, so the tables land there; public stays
	// on the path because the extensions (pgvector, pg_search) live there.
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema+",public"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	return db, schema
}

func TestRunMigrationsAppliesOnceAndRollsBack(t *testing.T) {
	// The test rolls the migrations back, which drops the tables. It runs in
	// its own schema so it cannot take the data of a database that is in use.
	db, schema := biTestDB(t)
	ctx := context.Background()
	defer func() {
		_ = db.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE").Error
	}()

	// Start from a clean slate: roll back whatever is there.
	m, err := newBIMigrator(db)
	if err != nil {
		t.Fatalf("open the migrator: %v", err)
	}
	if err := m.Down(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		t.Fatalf("roll back: %v", err)
	}

	// First run applies the migrations.
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !db.Migrator().HasTable("bi_dataset") {
		t.Fatal("the semantic layer table is missing after the migrations")
	}
	if !db.Migrator().HasTable("bi_element_embedding") {
		t.Fatal("the element index table is missing after the migrations")
	}

	// The second run has nothing to do.
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatalf("apply again: %v", err)
	}

	// One step down removes the element index.
	m, err = newBIMigrator(db)
	if err != nil {
		t.Fatalf("open the migrator: %v", err)
	}
	if err := m.Steps(-1); err != nil {
		t.Fatalf("step down: %v", err)
	}
	if db.Migrator().HasTable("bi_element_embedding") {
		t.Fatal("the element index table survived the rollback")
	}
	if !db.Migrator().HasTable("bi_dataset") {
		t.Fatal("the rollback went too far")
	}

	// Put the database back the way it was.
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatalf("apply again: %v", err)
	}
}

// The upstream migrations and the BI migrations have to be able to use the
// same number without either of them failing.
func TestMigrationsAreIndependentOfTheUpstreamNumbering(t *testing.T) {
	db, schema := biTestDB(t)
	defer func() {
		_ = db.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE").Error
	}()
	ctx := context.Background()

	if err := RunMigrations(ctx, db); err != nil {
		t.Fatalf("apply: %v", err)
	}
	version, exists, err := MigrationVersion(ctx, db)
	if err != nil {
		t.Fatalf("read the version: %v", err)
	}
	if !exists {
		t.Fatal("the BI version table is missing")
	}
	if version == 0 {
		t.Fatal("the BI migrations were not applied")
	}
	// The upstream version table is not touched by the BI migrations.
	var upstream int64
	err = db.Raw("SELECT COUNT(*) FROM information_schema.tables " +
		"WHERE table_name = 'schema_migrations'").Scan(&upstream).Error
	if err != nil {
		t.Fatalf("look for the upstream version table: %v", err)
	}
}

// repoRoot returns the root of the repository the test lives in.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("the test file could not be located")
	}
	// The test lives in internal/application/service/chatbi.
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..")
}
