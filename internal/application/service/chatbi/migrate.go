package chatbi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/logger"
)

// biMigrationsTable is the version table of the Chat BI migrations.
//
// It is deliberately not the upstream `schema_migrations`: the BI migrations
// live in their own directory with their own numbering, so that an upstream
// migration that happens to use the same number cannot make the whole
// application fail to migrate.
const biMigrationsTable = "bi_schema_migrations"

// defaultBIMigrationsSource is the directory holding the BI migrations. It
// is relative to the working directory, like the upstream migration path.
const defaultBIMigrationsSource = "file://migrations/bi"

// BIMigrationsPathEnvVar overrides where the BI migrations are read from.
//
// The default path is relative to the working directory, which is the
// repository root when the server runs. A deployment that starts the server
// somewhere else can point at the directory explicitly.
const BIMigrationsPathEnvVar = "BI_MIGRATIONS_PATH"

// biMigrationsSource returns the migration source to use.
func biMigrationsSource() string {
	if path := strings.TrimSpace(os.Getenv(BIMigrationsPathEnvVar)); path != "" {
		return path
	}
	return defaultBIMigrationsSource
}

// RunMigrations applies the pending Chat BI migrations.
//
// The migrations are applied against their own version table, so the upstream
// version and the BI version never interfere. Running it twice is a no-op:
// golang-migrate reports ErrNoChange, which this function treats as success.
func RunMigrations(ctx context.Context, db *gorm.DB) error {
	m, err := newBIMigrator(db)
	if err != nil {
		return err
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("chatbi: apply migrations: %w", err)
	}
	version, dirty, err := m.Version()
	if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
		return fmt.Errorf("chatbi: read migration version: %w", err)
	}
	logger.Infof(ctx, "Chat BI migrations applied, version %d (dirty=%t)", version, dirty)
	return nil
}

// The migrator is kept for the life of the process.
//
// Closing a migrate instance closes the database handle it was given, and
// that handle is the application's own pool. The migrator is created once
// and reused, so nothing has to be closed.
var (
	biMigratorMu       sync.Mutex
	biMigratorInstance *migrate.Migrate
	biMigratorDB       *gorm.DB
)

// newBIMigrator opens the migrator of the BI migrations.
//
// The migrator uses its own version table, so the BI migrations and the
// upstream migrations never see each other.
func newBIMigrator(db *gorm.DB) (*migrate.Migrate, error) {
	if db == nil {
		return nil, errors.New("chatbi: database handle is nil")
	}
	biMigratorMu.Lock()
	existing := biMigratorInstance
	existingDB := biMigratorDB
	biMigratorMu.Unlock()
	if existing != nil && existingDB == db {
		return existing, nil
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("chatbi: get sql database: %w", err)
	}
	if err := sqlDB.PingContext(context.Background()); err != nil {
		return nil, fmt.Errorf("chatbi: ping database: %w", err)
	}

	driver, err := postgres.WithInstance(sqlDB, &postgres.Config{
		MigrationsTable: biMigrationsTable,
	})
	if err != nil {
		return nil, fmt.Errorf("chatbi: build migration driver: %w", err)
	}

	m, err := migrate.NewWithDatabaseInstance(biMigrationsSource(), "postgres", driver)
	if err != nil {
		return nil, fmt.Errorf("chatbi: open migrations: %w", err)
	}

	biMigratorMu.Lock()
	defer biMigratorMu.Unlock()
	biMigratorInstance = m
	biMigratorDB = db
	return m, nil
}

// MigrationVersion returns the version of the applied Chat BI migrations and
// whether the version table exists at all.
func MigrationVersion(ctx context.Context, db *gorm.DB) (uint, bool, error) {
	if db == nil {
		return 0, false, errors.New("chatbi: database handle is nil")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return 0, false, fmt.Errorf("chatbi: get sql database: %w", err)
	}
	var version uint
	row := sqlDB.QueryRowContext(
		ctx,
		"SELECT COALESCE(MAX(version), 0) FROM "+biMigrationsTable,
	)
	if err := row.Scan(&version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("chatbi: read migration version: %w", err)
	}
	return version, true, nil
}
