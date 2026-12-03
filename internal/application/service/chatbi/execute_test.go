package chatbi

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// The process has a ceiling on the connections it hands out.
//
// A tenant with many datasources would otherwise open a pool for each of
// them, and the database would refuse new connections long before the
// application noticed.
func TestTheConnectionBudgetIsEnforced(t *testing.T) {
	dsn := os.Getenv("WEKNORA_BI_TEST_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_BI_TEST_DSN is not set; skipping the database test")
	}
	connection, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)

	executor := NewExecutor()
	defer executor.Close()
	ctx := context.Background()

	pools := MaxTotalConns / MaxConnsPerDatasource
	for index := 0; index < pools; index++ {
		_, err := executor.poolFor(ctx, &types.BiDatasource{
			ID:                fmt.Sprintf("budget-%d", index),
			Host:              connection.Host,
			Port:              int(connection.Port),
			DbName:            connection.Database,
			Username:          connection.User,
			PasswordEncrypted: "plain",
			SSLMode:           "disable",
			Dialect:           types.BiDialectPostgres,
		})
		require.NoError(t, err, "pool %d of the budget has to open", index)
	}

	// One more does not fit.
	_, err = executor.poolFor(ctx, &types.BiDatasource{
		ID:                "budget-over",
		Host:              connection.Host,
		Port:              int(connection.Port),
		DbName:            connection.Database,
		Username:          connection.User,
		PasswordEncrypted: "plain",
		SSLMode:           "disable",
		Dialect:           types.BiDialectPostgres,
	})
	require.Error(t, err, "the pool over the budget has to be refused")
	require.Contains(t, err.Error(), "connection budget")
}
